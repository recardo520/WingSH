package cli

import (
	"fmt"

	"wingsh/internal/protocol"
)

// Recovery describes the original operation, not the last transport attempt.
// Never copy request bodies, connection resume tokens or leases into diagnostics.
type recoveryInfo struct {
	WaitFor    string  `json:"wait_for,omitempty"`
	RequestID  string  `json:"request_id,omitempty"`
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
	case "TRUST_REQUIRED", "SECRETS_LOCKED", "WORKSPACE_DIRECTORY_UNVERIFIED", "WORKSPACE_DIRECTORY_MISMATCH",
		"WORKSPACE_AUTHORIZATION_REQUIRED", "WORKSPACE_ACCESS_DENIED", "PERMISSION_DENIED",
		"CONNECT_REQUEST_EXPIRED", "CONNECT_REQUEST_CANCELLED", "CONNECT_REQUEST_INVALIDATED", "AUTO_CONNECT_DISABLED",
		"TERMINAL_ATTACH_EXPIRED", "TERMINAL_ATTACH_CANCELLED", "TERMINAL_ATTACH_REVOKED",
		"APP_NOT_RUNNING", "REDACTION_MODEL_UNAVAILABLE", "TERMINAL_LOCKED", "INPUT_OWNER_MISMATCH", "STORAGE_UNAVAILABLE":
		r.Manual, r.Next = true, "check_desktop"
	case "REDACTION_ALIAS_EXPIRED", "REDACTION_ALIAS_UNKNOWN":
		r.Next = "refresh_alias"
	case "TERMINAL_STATE_CHANGED":
		r.Next = "read_screen"
	case "IDEMPOTENCY_CONFLICT", "IDEMPOTENCY_EXPIRED":
		r.Next = "lookup_key"
	case "JOB_PURGED", "REMOTE_STATE_UNKNOWN":
		r.Next = "verify_remote"
	}
	switch {
	case c.stage == "k8s.input":
		// A lost receipt may follow a successful write. Only explicit
		// pre-dispatch failures allow us to assert non-delivery.
		switch e.Code {
		case "INVALID_ARGUMENT", "APP_NOT_RUNNING", "CONFIG_CONFLICT", "REDACTION_CONFIG_CHANGED":
		default:
			r.Admission, r.Next = "unknown", "check_terminal"
			r.Manual = r.Manual || e.Code == "PROTOCOL_MISMATCH" || e.Code == "CAPABILITY_UNSUPPORTED"
		}
	case c.stage == "k8s.scale" || c.stage == "k8s.mutate":
		r.Admission, r.Next = "unknown", "k8s_receipt"
		if c.stage == "k8s.mutate" {
			r.Next = "k8s_mutation_receipt"
		}
		if id, ok := e.Details["receipt_id"].(string); ok && id != "" {
			r.RequestID, r.Admission = id, "accepted"
		}
	case c.stage == "pending.list":
		r.Admission = "unknown"
		if e.Code == "INVALID_ARGUMENT" {
			r.Next, r.Manual = "check_request", false
		} else if transientQueryError(e.Code) {
			r.Next, r.Manual = "query_pending", false
		} else {
			r.Next, r.Manual = "check_desktop", true
		}
	case c.secretAccepted:
		// A failed poll cannot undo the original pending receipt.
		r.RequestID, r.Admission = c.secretRequestID, "accepted"
		if e.Code == "INVALID_ARGUMENT" {
			r.Next, r.Manual = "check_request", false
		} else if transientQueryError(e.Code) {
			r.Next, r.Manual = "query_secret_request", false
		} else {
			r.Next, r.Manual = "check_desktop", true
		}
	case c.secretLookup:
		// A failed read cannot establish whether the original request committed.
		r.RequestID, r.Admission = c.secretRequestID, "unknown"
		if r.Stage != "validation" {
			if e.Code == "INVALID_ARGUMENT" {
				r.Next, r.Manual = "check_request", false
			} else if transientQueryError(e.Code) {
				r.Next, r.Manual = "lookup_secret_request", false
			} else {
				r.Next, r.Manual = "check_desktop", true
			}
		}
	case c.stage == "secrets.request":
		// Secret requests are durable, but never yield a job ID. A lost
		// response must be reconciled by read-only manifest lookup.
		switch e.Code {
		case "INVALID_ARGUMENT", "APP_NOT_RUNNING", "TRUST_REQUIRED", "SECRETS_LOCKED":
		case "IDEMPOTENCY_CONFLICT", "IDEMPOTENCY_EXPIRED":
			r.Admission, r.Next, r.Manual = "unknown", "check_desktop", true
		default:
			r.Admission = "unknown"
			if !r.Manual {
				r.Next = "lookup_secret_request"
			}
		}
	case c.inputReceipt != nil || c.attachOutcome != nil || (c.terminalID != "" && (c.stage == "terminals.open" || c.stage == "terminals.read")):
		r.Admission, r.Next = "accepted", "read_screen"
	case c.stage == "terminals.write":
		if e.Details["input_may_have_been_sent"] == true || e.Code == "CONNECTION_UNAVAILABLE" || e.Code == "PROTOCOL_MISMATCH" || e.Code == "STORAGE_UNAVAILABLE" || e.Code == "WORKSPACE_AUTHORIZATION_REQUIRED" {
			r.Admission, r.Next = "unknown", "read_screen"
		}
	case c.jobID != "" || c.lookupJobID != "":
		if c.jobID == "" {
			r.JobID = c.lookupJobID
			r.failedLookup(e.Code, "query_job")
		} else {
			r.Admission = "accepted"
			if e.Code == "NOT_FOUND" || e.Code == "REMOTE_STATE_UNKNOWN" || e.Code == "JOB_PURGED" {
				r.Next = "verify_remote"
			} else if !r.Manual {
				r.Next = "query_job"
			}
		}
	case protocol.IsSubmission(c.stage):
		// Even a denied response can follow a committed job if authorization
		// changed before publication. Only explicit pre-admission errors are safe.
		switch e.Code {
		case "TRUST_REQUIRED", "SECRETS_LOCKED", "INVALID_ARGUMENT", "REDACTION_ALIAS_UNSAFE_CONTEXT", "REDACTION_ALIAS_UNKNOWN", "REDACTION_ALIAS_EXPIRED", "REDACTION_ALIAS_CAPACITY", "APP_NOT_RUNNING":
		default:
			r.Admission = "unknown"
			if !r.Manual {
				r.Next = "lookup_key"
			}
		}
	case c.lookupByKey || c.stage == "jobs.list" && c.operationKey != "":
		r.failedLookup(e.Code, "lookup_key")
	case c.stage == "terminals.open" || c.stage == "terminals.attach":
		if e.Code == "TERMINAL_ATTACH_UNKNOWN" || e.Code == "CONNECTION_UNAVAILABLE" || e.Code == "PROTOCOL_MISMATCH" {
			r.Admission, r.Next = "unknown", "check_terminal"
		}
	case c.stage == "connections.ensure" && r.Next == "check_request":
		r.Manual, r.Next = true, "check_desktop"
	}
	return r
}

// A failed lookup is never evidence of non-execution. Only transient
// errors warrant repeating the read, never a submission or cancellation.
func (r *recoveryInfo) failedLookup(code, read string) {
	r.Admission = "unknown"
	switch code {
	case "JOB_PURGED", "NOT_FOUND", "IDEMPOTENCY_EXPIRED", "IDEMPOTENCY_CONFLICT":
		r.Manual, r.Next = false, "verify_remote"
	case "CONNECTION_UNAVAILABLE", "CORE_UNAVAILABLE", "BUSY", "RESOURCE_BUSY", "SUBMISSION_UNKNOWN":
		r.Next = read
	case "PROTOCOL_MISMATCH", "CAPABILITY_UNSUPPORTED":
		r.Manual, r.Next = true, "check_desktop"
	}
}

func transientQueryError(code string) bool {
	switch code {
	case "CONNECTION_UNAVAILABLE", "CORE_UNAVAILABLE", "BUSY", "RESOURCE_BUSY", "SUBMISSION_UNKNOWN", "TIMEOUT":
		return true
	}
	return false
}

func needsRemoteVerification(job protocol.Job) bool {
	return job.State == "unknown" || job.Error != nil && job.Error.Code == "REMOTE_STATE_UNKNOWN"
}

func (c *cli) jobRecovery(job protocol.Job) *recoveryInfo {
	r := &recoveryInfo{Stage: c.stage, Admission: "accepted", JobID: job.ID, Next: "query_job"}
	switch {
	case needsRemoteVerification(job):
		r.Next = "verify_remote"
	case job.AuditWarning != nil:
		r.Stage, r.Manual = "audit", true
	case job.Error != nil && (job.Error.Code == "TRUST_REQUIRED" || job.Error.Code == "SECRETS_LOCKED"):
		r.Next, r.Manual = "check_desktop", true
	case job.State == "pending_approval":
		r.Manual, r.WaitFor = true, "job_approval"
	case !job.WaitTimedOut && (job.Terminal() || c.stage == "jobs.status"):
		return nil
	}
	return r
}

func outputRecovery(job protocol.Job, e *protocol.Error, cursor uint64) recoveryInfo {
	r := recoveryInfo{Stage: "jobs.output", Admission: "accepted", JobID: job.ID, After: &cursor, Next: "read_output"}
	switch e.Code {
	case "CURSOR_EXPIRED":
		first, ok := e.Details["first_available_seq"].(float64)
		if ok && first >= 1 && first < 1<<64 && float64(uint64(first)) == first && uint64(first)-1 > cursor {
			cursor = uint64(first) - 1
		} else {
			r.Next, r.After = "report_unavailable", nil
		}
	case "OUTPUT_NOT_RETAINED", "REDACTION_CONTEXT_LOST", "INVALID_ARGUMENT", "QUOTA_EXCEEDED":
		r.Next, r.After = "report_unavailable", nil
	case "JOB_PURGED", "NOT_FOUND":
		r.Next, r.Manual, r.After = "verify_remote", false, nil
	case "SECRETS_LOCKED", "TRUST_REQUIRED", "REDACTION_MODEL_UNAVAILABLE", "WORKSPACE_AUTHORIZATION_REQUIRED", "WORKSPACE_ACCESS_DENIED", "PERMISSION_DENIED", "STORAGE_UNAVAILABLE":
		r.Manual, r.Next = true, "check_desktop"
	}
	if needsRemoteVerification(job) || e.Code == "REMOTE_STATE_UNKNOWN" {
		r.After = nil
		if !r.Manual {
			r.Next = "verify_remote"
		}
	} else if job.State == "pending_approval" && !r.Manual {
		r.Manual, r.WaitFor = true, "job_approval"
	}
	return r
}

func (r recoveryInfo) hint() string {
	s := fmt.Sprintf("stage=%s admission=%s next_action=%s", r.Stage, r.Admission, r.Next)
	if r.WaitFor != "" {
		s += " wait_for=" + r.WaitFor
	}
	if r.Manual {
		s += "; manual action required"
	}
	switch r.Next {
	case "verify_remote":
		s += "; unknown outcome; verify remotely before proceeding, do not rerun"
	case "query_job":
		s += "; query wingsh job " + r.JobID + "; do not rerun"
	case "report_unavailable":
		s += "; output unavailable; report missing output, do not rerun"
	case "read_output":
		s += fmt.Sprintf("; continue with wingsh job %s --after %d; do not rerun", r.JobID, *r.After)
	case "query_secret_request":
		s += "; review in Desktop > AI Approvals > Pending, then query the same scope using wingsh secrets list --request-id " + r.RequestID
	case "lookup_secret_request":
		s += "; use wingsh secrets list with the original --idempotency-key and --file in the same scope; do not resubmit"
	case "k8s_receipt":
		s += "; use wingsh k8s receipt --key with the original key; do not replay"
	case "k8s_mutation_receipt":
		s += "; read wingsh k8s mutation-receipt --key with the original key; do not replay"
	case "k8s_poll":
		s += ". Read the original stream with wingsh k8s poll and the original cursor. Do not replay input"
	case "query_pending":
		s += "; repeat the read-only pending query with the original scope and a bounded wait"
	case "lookup_key":
		s += "; check the original key with wingsh jobs --idempotency-key; do not rerun"
	case "check_terminal":
		if r.Stage == "k8s.input" {
			s += "; check the Pod terminal in Desktop or with wingsh k8s poll; do not replay input"
		}
	case "read_screen":
		s += "; check term screen first; do not replay input"
	}
	return s
}
