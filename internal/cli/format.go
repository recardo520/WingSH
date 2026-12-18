package cli

import (
	"encoding/json"
	"fmt"
	"text/tabwriter"
	"time"

	"wingsh/internal/protocol"
)

// Override only the inactive grant date in CLI output. The desktop/IPC Job
// contract and all other fields, including false flags and exit codes, stay intact.
type jobView struct {
	protocol.Job
	GrantExpiresAt time.Time `json:"grant_expires_at,omitzero"`
}

func viewJob(j protocol.Job) jobView { return jobView{j, j.GrantExpiresAt} }

// Leases belong to IPC and the private session, never to a CLI receipt.
func publicTerminal(t protocol.TerminalView) protocol.TerminalView {
	t.InputLease = ""
	return t
}

// Preserve legacy evidence paths. Only project the already filtered receipt;
// no evidence is synthesized from a successful exit or an accepted submission.
type jobEvidence struct {
	File *protocol.FileEvidence `json:"file,omitempty"`
	Exec *protocol.ExecEvidence `json:"exec,omitempty"`
}

func evidenceFor(job protocol.Job) *jobEvidence {
	if job.FileEvidence == nil && job.ExecEvidence == nil {
		return nil
	}
	return &jobEvidence{File: job.FileEvidence, Exec: job.ExecEvidence}
}

func (c *cli) emitJobReceipt(job protocol.Job, text func() error) error {
	job.Redacted = job.Redacted || c.redacted
	return c.emit(struct {
		jobView
		Evidence *jobEvidence  `json:"evidence,omitempty"`
		Recovery *recoveryInfo `json:"recovery,omitempty"`
	}{viewJob(job), evidenceFor(job), c.jobRecovery(job)}, text)
}

func (c *cli) emit(data any, text func() error) error {
	if !c.json {
		if text != nil {
			return text()
		}
		return nil
	}
	encoder := json.NewEncoder(c.out)
	encoder.SetEscapeHTML(false)
	// Project typed values once. In particular, do not decode a full output
	// page into map[string]any just to omit a single presentation field.
	switch v := data.(type) {
	case jobResult:
		data = struct {
			jobResult
			Evidence *jobEvidence `json:"evidence,omitempty"`
			Job      jobView      `json:"job"`
			JobID    string       `json:"job_id"`
			State    string       `json:"state"`
			Redacted bool         `json:"redacted,omitempty"`
		}{v, evidenceFor(v.Job), viewJob(v.Job), v.Job.ID, v.Job.State, c.redacted}
	case protocol.Page[protocol.Job]:
		page := protocol.Page[jobView]{Redacted: v.Redacted || c.redacted, NextPageToken: v.NextPageToken}
		if v.Items != nil {
			page.Items = make([]jobView, len(v.Items))
			for i, j := range v.Items {
				page.Items[i] = viewJob(j)
			}
		}
		data = page
	case protocol.FilePage:
		v.Redacted = v.Redacted || c.redacted
		data = struct {
			protocol.FilePage
			RemoteSHA256 string `json:"remote_sha256"`
		}{v, v.SHA256}
	case protocol.Connection:
		v.Redacted = v.Redacted || c.redacted
		data = v
	case protocol.TerminalView:
		v.Redacted = v.Redacted || c.redacted
		data = publicTerminal(v)
	case protocol.TerminalWriteResult:
		data = struct {
			protocol.TerminalWriteResult
			Redacted bool `json:"redacted,omitempty"`
		}{v, c.redacted}
	case map[string]any:
		if c.redacted {
			v["redacted"] = true
		}
	}
	return encoder.Encode(data)
}

func (c *cli) screenText(snap protocol.TerminalRead) error {
	if snap.Log != nil && snap.Log.State == "partial" {
		fmt.Fprintf(c.errOut, "Partial terminal history (%s); persistence unconfirmed from sequence %d\n", snap.Log.Reason, snap.Log.MissingFrom)
	}
	if snap.Screen == nil {
		return fmt.Errorf("Missing screen in Desktop response")
	}
	if c.ansi && !snap.Redacted {
		_, err := fmt.Fprint(c.out, snap.Screen.ANSI)
		return err
	}
	for _, line := range snap.Screen.Lines {
		if _, err := fmt.Fprintln(c.out, line); err != nil {
			return err
		}
	}
	return nil
}
func (c *cli) connectionText(v protocol.Connection) error {
	_, err := fmt.Fprintf(c.out, "%s\t%s\t%s\n", v.HostID, v.ID, v.State)
	if v.Error != nil {
		fmt.Fprintf(c.errOut, "%s: %s\n", v.Error.Code, v.Error.Message)
	}
	if v.Notice != "" {
		fmt.Fprintln(c.errOut, v.Notice)
	}
	return err
}
func (c *cli) hostRows(rows []hostRow) error {
	w := tabwriter.NewWriter(c.out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "HOST\tHOST_ID\tTARGET\tPOLICY\tSTATE\tCONNECTION_ID\tTERMINALS")
	for _, row := range rows {
		target := fmt.Sprintf("%s@%s:%d", row.User, row.Address, row.Port)
		if row.PrivacyEnabled && row.Address == "" {
			target = "<hidden>"
		}
		if len(row.Connections) == 0 {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\tdisconnected\t-\t%d\n", row.Name, row.ID, target, row.Policy, row.ActiveTerminals)
		}
		for _, v := range row.Connections {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%d\n", row.Name, row.ID, target, row.Policy, v.State, v.ID, row.ActiveTerminals)
		}
	}
	return w.Flush()
}
func (c *cli) jobRows(jobs []protocol.Job) error {
	w := tabwriter.NewWriter(c.out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "JOB_ID\tHOST_ID\tSTATE\tMODE\tNAME")
	for _, j := range jobs {
		name := j.Name
		if name == "" {
			name = "Job #" + j.ID[max(0, len(j.ID)-8):]
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", j.ID, j.HostID, j.State, j.Mode, name)
	}
	return w.Flush()
}
func (c *cli) terminalRows(items []protocol.TerminalView) error {
	w := tabwriter.NewWriter(c.out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NUMBER\tTERMINAL_ID\tHOST_ID\tSTATE\tOWNER\tATTACH\tREAD")
	for _, t := range items {
		num := "-"
		if t.Number > 0 {
			num = fmt.Sprintf("#%d", t.Number)
		}
		attach := t.AttachPolicy
		if attach == "" {
			if t.AIAccess == "locked" {
				attach = "locked"
			} else if t.InputOwner == "ai" || t.ControlMode == "ai_active" || t.ControlMode == "human_assisting" {
				attach = "busy"
			} else {
				attach = "-"
			}
		}
		owner := t.InputOwner
		if t.ControlMode == "human_assisting" {
			owner = "human_assisting"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%t\n", num, t.ID, t.HostID, t.State, owner, attach, t.ReadAllowed && !t.AIReadPaused)
	}
	return w.Flush()
}
func (c *cli) jobMeta(j protocol.Job) error {
	_, err := fmt.Fprintf(c.errOut, "job_id=%s state=%s", j.ID, j.State)
	if err != nil {
		return err
	}
	if j.TerminationReason == "secrets_saved_only" {
		if _, err = fmt.Fprint(c.errOut, " termination_reason=secrets_saved_only; saved locally, not executed; do not resubmit"); err != nil {
			return err
		}
	}
	if needsRemoteVerification(j) {
		if _, err = fmt.Fprint(c.errOut, "; unknown outcome; verify remotely before proceeding, do not rerun"); err != nil {
			return err
		}
	}
	if j.RemoteExitCode != nil {
		if _, err = fmt.Fprintf(c.errOut, " remote_exit_code=%d", *j.RemoteExitCode); err != nil {
			return err
		}
	}
	if j.Error != nil {
		if _, err = fmt.Fprintf(c.errOut, " error=%s: %s", j.Error.Code, j.Error.Message); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintln(c.errOut)
	return err
}
