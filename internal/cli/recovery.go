package cli

import (
	"fmt"

	"wingsh/internal/protocol"
)

// Recovery describes the original operation, not the last transport attempt.
// Never copy request bodies, connection resume tokens or leases into diagnostics.
type recoveryInfo struct {
	Stage      string  `json:"stage"`
	Admission  string  `json:"admission"`
	Next       string  `json:"next_action"`
	Manual     bool    `json:"manual_required"`
	JobID      string  `json:"job_id,omitempty"`
	Key        string  `json:"idempotency_key,omitempty"`
	TerminalID string  `json:"terminal_id,omitempty"`
	After      *uint64 `json:"next_after,omitempty"`
}

func (c *cli) recovery(e *protocol.Error) recoveryInfo {
	r := recoveryInfo{Stage: c.stage, Admission: "not_submitted", Next: "check_request", Key: c.operationKey, JobID: c.jobID, TerminalID: c.terminalID}
	if r.Stage == "" {
		r.Stage = "validation"
	}
	switch e.Code {
	case "WORKSPACE_AUTHORIZATION_REQUIRED", "WORKSPACE_ACCESS_DENIED", "PERMISSION_DENIED", "CONNECT_REQUEST_EXPIRED", "CONNECT_REQUEST_CANCELLED", "CONNECT_REQUEST_INVALIDATED", "AUTO_CONNECT_DISABLED", "APP_NOT_RUNNING", "REDACTION_MODEL_UNAVAILABLE", "TERMINAL_LOCKED", "INPUT_OWNER_MISMATCH", "STORAGE_UNAVAILABLE":
		r.Manual, r.Next = true, "check_desktop"
	case "REDACTION_ALIAS_EXPIRED", "REDACTION_ALIAS_UNKNOWN":
		r.Next = "refresh_alias"
	case "TERMINAL_STATE_CHANGED":
		r.Next = "read_screen"
	case "JOB_PURGED", "IDEMPOTENCY_CONFLICT", "IDEMPOTENCY_EXPIRED":
		r.Manual, r.Next = true, "lookup_key"
	case "REMOTE_STATE_UNKNOWN":
		r.Manual, r.Next = true, "verify_remote"
	}
	switch {
	case c.inputReceipt != nil || c.attachOutcome != nil || (c.terminalID != "" && (c.stage == "terminals.open" || c.stage == "terminals.read")):
		r.Admission, r.Next = "accepted", "read_screen"
	case c.stage == "terminals.write":
		if e.Details["input_may_have_been_sent"] == true || e.Code == "CONNECTION_UNAVAILABLE" || e.Code == "PROTOCOL_MISMATCH" || e.Code == "STORAGE_UNAVAILABLE" || e.Code == "WORKSPACE_AUTHORIZATION_REQUIRED" {
			r.Admission, r.Next = "unknown", "read_screen"
		}
	case c.jobID != "":
		r.Admission, r.Next = "accepted", "query_job"
	case protocol.IsSubmission(c.stage):
		// Even a denied response can follow a committed job if authorization
		// changed before publication. Only explicit pre-admission errors are safe.
		switch e.Code {
		case "REMOTE_STATE_UNKNOWN":
			r.Admission = "unknown"
		case "INVALID_ARGUMENT", "REDACTION_ALIAS_UNSAFE_CONTEXT", "REDACTION_ALIAS_UNKNOWN", "REDACTION_ALIAS_EXPIRED", "REDACTION_ALIAS_CAPACITY", "APP_NOT_RUNNING":
		default:
			r.Admission, r.Next = "unknown", "lookup_key"
		}
	case c.stage == "jobs.list" && c.operationKey != "":
		r.Admission, r.Next = "unknown", "lookup_key"
	case c.stage == "terminals.open" || c.stage == "terminals.attach":
		if e.Code == "TERMINAL_ATTACH_UNKNOWN" || e.Code == "CONNECTION_UNAVAILABLE" || e.Code == "PROTOCOL_MISMATCH" {
			r.Admission, r.Next = "unknown", "check_terminal"
		}
	case c.stage == "connections.ensure" && r.Next == "check_request":
		r.Manual, r.Next = true, "check_desktop"
	}
	return r
}

func (c *cli) jobRecovery(job protocol.Job) *recoveryInfo {
	r := &recoveryInfo{Stage: c.stage, Admission: "accepted", JobID: job.ID, Next: "query_job"}
	switch {
	case job.State == "unknown":
		r.Next, r.Manual = "verify_remote", true
	case job.AuditWarning != nil:
		r.Stage, r.Manual = "audit", true
	case job.State == "pending_approval":
		r.Manual = true
	case !job.WaitTimedOut && (job.Terminal() || c.stage == "jobs.status"):
		return nil
	}
	return r
}

func outputRecovery(job protocol.Job, e *protocol.Error, cursor uint64) recoveryInfo {
	r := recoveryInfo{Stage: "jobs.output", Admission: "accepted", JobID: job.ID, After: &cursor, Next: "read_output"}
	switch e.Code {
	case "CURSOR_EXPIRED":
		if first, ok := e.Details["first_available_seq"].(float64); ok && first >= 1 && first < 1<<64 {
			cursor = uint64(first) - 1
		} else {
			r.Next = "query_job"
		}
	case "OUTPUT_NOT_RETAINED", "REDACTION_CONTEXT_LOST", "JOB_PURGED", "INVALID_ARGUMENT", "QUOTA_EXCEEDED":
		r.Next = "query_job"
	case "REDACTION_MODEL_UNAVAILABLE", "WORKSPACE_AUTHORIZATION_REQUIRED", "WORKSPACE_ACCESS_DENIED", "PERMISSION_DENIED", "STORAGE_UNAVAILABLE":
		r.Manual, r.Next = true, "check_desktop"
	}
	if job.State == "unknown" {
		r.Manual, r.Next = true, "verify_remote"
	}
	return r
}

func (r recoveryInfo) hint() string {
	s := fmt.Sprintf("stage=%s admission=%s next_action=%s", r.Stage, r.Admission, r.Next)
	if r.Manual {
		s += "；需要人工处理"
	}
	switch r.Next {
	case "verify_remote":
		s += "；结果未知，请先核验远端，勿重跑"
	case "query_job":
		s += "；查询 wingsh job " + r.JobID + "，勿重跑"
	case "read_output":
		s += fmt.Sprintf("；续读 wingsh job %s --after %d，勿重跑", r.JobID, *r.After)
	case "lookup_key":
		s += "；用 wingsh jobs --idempotency-key 查询原键，勿重跑"
	case "read_screen":
		s += "；先用 term screen 读取状态，勿重发旧输入"
	}
	return s
}
