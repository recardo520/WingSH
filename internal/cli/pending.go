package cli

import (
	"flag"
	"fmt"
	"time"

	"wingsh/internal/protocol"
)

type pendingRow struct {
	protocol.PendingItem
	Recovery recoveryInfo `json:"recovery"`
}

func secretReview(stage, id string) recoveryInfo {
	return recoveryInfo{Stage: stage, Admission: "accepted", Next: "query_secret_request", Manual: true, WaitFor: "secret_review", RequestID: id}
}

func (c *cli) pendingRecovery(v protocol.PendingItem) (recoveryInfo, error) {
	r := recoveryInfo{Stage: "pending.list", Admission: "accepted", Next: "check_desktop", Manual: true}
	if v.ID == "" || v.State == "" || (v.HostID == "" && v.Kind != "secret_request" && v.Kind != "kube_review" && v.Kind != "kube_stream" && v.Kind != "kube_scale" && v.Kind != "kube_mutation") || (v.HostID != "" && !c.hostInScope(v.HostID)) {
		return recoveryInfo{}, protocol.Fail("PROTOCOL_MISMATCH", "Pending item lacks an ID or is outside the current scope")
	}
	switch v.Kind {
	case "job":
		job := protocol.Job{ID: v.ID, State: v.State}
		if j := c.jobRecovery(job); j != nil && job.Unresolved() {
			return *j, nil
		}
	case "kube_mutation":
		r.Next, r.RequestID, r.Manual = "k8s_mutation_receipt", v.ID, false
		return r, nil
	case "kube_scale":
		r.Next, r.RequestID, r.Manual = "k8s_receipt", v.ID, false
		return r, nil
	case "kube_stream":
		r.Next, r.RequestID, r.Manual = "k8s_poll", v.ID, false
		return r, nil
	case "kube_review":
		if v.HostID == "" && v.State == "pending" {
			r.RequestID, r.WaitFor = v.ID, "kube_review"
			return r, nil
		}
	case "secret_request":
		if v.Environment != "" && v.State == "pending" {
			return secretReview(r.Stage, v.ID), nil
		}
	case "terminal":
		r.TerminalID, r.Next, r.Manual = v.ID, "check_terminal", false
		return r, nil
	case "connection_request":
		r.RequestID, r.WaitFor = v.ID, "connection_approval"
		return r, nil
	case "connection":
		r.WaitFor = "connection_auth"
		return r, nil
	case "terminal_request":
		r.RequestID, r.WaitFor = v.ID, "terminal_approval"
		return r, nil
	}
	return recoveryInfo{}, protocol.Fail("PROTOCOL_MISMATCH", "Unrecognized pending item; check Desktop version")
}

func (c *cli) pendingCommand(fs *flag.FlagSet) func([]string) error {
	limit := fs.Int("limit", 50, "Items per page (1-200)")
	token := fs.String("page-token", "", "next_page_token from the previous page")
	return func(args []string) error {
		if len(args) != 0 || *limit < 1 || *limit > 200 {
			return invalid("pending takes no positional arguments; limit must be 1-200")
		}
		if err := c.ensureWorkspace(); err != nil {
			return err
		}
		var page protocol.Page[protocol.PendingItem]
		if err := c.call("pending.list", protocol.ListParams{WorkspaceID: c.workspaceID(), Limit: *limit, PageToken: *token}, &page, 10*time.Second); err != nil {
			return err
		}
		if page.Items == nil || len(page.Items) > *limit || page.NextPageToken != "" && (len(page.Items) == 0 || page.NextPageToken == *token) {
			return protocol.Fail("PROTOCOL_MISMATCH", "Invalid pending page; operation status unconfirmed")
		}
		out := protocol.Page[pendingRow]{Items: make([]pendingRow, 0, len(page.Items)), NextPageToken: page.NextPageToken, Redacted: c.redacted || page.Redacted}
		for _, v := range page.Items {
			r, err := c.pendingRecovery(v)
			if err != nil {
				return err
			}
			out.Items = append(out.Items, pendingRow{v, r})
		}
		return c.emit(out, func() error {
			fmt.Fprintln(c.errOut, "Discovery only. No control transfer; absence does not prove non-execution.")
			for _, v := range out.Items {
				if _, err := fmt.Fprintln(c.out, v.Kind, v.ID, v.State, v.HostID, v.Environment, v.Recovery.hint()); err != nil {
					return err
				}
			}
			if out.NextPageToken != "" {
				_, err := fmt.Fprintln(c.errOut, "next_page_token="+out.NextPageToken)
				return err
			}
			return nil
		})
	}
}
