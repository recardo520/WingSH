package cli

import (
	"strings"
	"unicode"

	"wingsh/internal/protocol"
)

// Desktop diagnostics can be localized. Normalize only typed control-plane
// errors at the CLI boundary. Never translate output, names, evidence or details.
func agentDiagnostic(e *protocol.Error) {
	if e == nil || !strings.ContainsFunc(e.Message, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		return
	}
	switch e.Code {
	case "APP_NOT_RUNNING":
		e.Message = "Start WingSH Desktop and check the local connection"
	case "PROTOCOL_MISMATCH", "CAPABILITY_UNSUPPORTED":
		e.Message = "Check CLI and Desktop compatibility with wingsh status --json"
	case "WORKSPACE_ACCESS_DENIED", "WORKSPACE_AUTHORIZATION_REQUIRED", "PERMISSION_DENIED":
		e.Message = "Access denied or not authorized; check the current scope in Desktop"
	case "NOT_FOUND":
		e.Message = "Resource not found in the current scope; check access in Desktop"
	case "CONNECTION_UNAVAILABLE":
		e.Message = "Connection unavailable; check Desktop and reconcile any previous submission"
	case "STORAGE_UNAVAILABLE":
		e.Message = "Storage or audit unavailable; preserve the receipt and do not resubmit"
	case "REMOTE_STATE_UNKNOWN", "SUBMISSION_UNKNOWN":
		e.Message = "Outcome unknown; verify the original operation without replaying it"
	case "FILE_CONFLICT":
		e.Message = "File conflict; compare the current remote version and keep the hash guard"
	case "TRUST_REQUIRED":
		e.Message = "Verify host trust in Desktop"
	case "SECRETS_LOCKED":
		e.Message = "Unlock project secrets in Desktop"
	case "REDACTION_MODEL_UNAVAILABLE", "REDACTION_CONTEXT_LOST":
		e.Message = "Protected output unavailable; check privacy status in Desktop"
	case "TERMINAL_LOCKED", "INPUT_OWNER_MISMATCH", "TERMINAL_STATE_CHANGED":
		e.Message = "Check terminal ownership in Desktop; do not replay input"
	case "OUTPUT_NOT_RETAINED":
		e.Message = "Output was not retained; report the gap without rerunning"
	case "CURSOR_EXPIRED":
		e.Message = "Output cursor expired; disclose the gap and follow recovery"
	case "INVALID_ARGUMENT":
		e.Message = "Invalid request; check command constraints with wingsh describe"
	default:
		e.Message = "Desktop reported " + strings.ReplaceAll(strings.ToLower(e.Code), "_", " ") + "; check Desktop for details"
	}
}

func agentReceipt(target any) {
	switch v := target.(type) {
	case *protocol.Job:
		agentDiagnostic(v.Error)
		agentDiagnostic(v.AuditWarning)
	case *protocol.Page[protocol.Job]:
		for i := range v.Items {
			agentReceipt(&v.Items[i])
		}
	case *protocol.Connection:
		if v != nil {
			agentDiagnostic(v.Error)
		}
	case *protocol.Page[protocol.Connection]:
		for i := range v.Items {
			agentReceipt(&v.Items[i])
		}
	case *protocol.ConnectRequestResult:
		agentDiagnostic(v.Error)
		agentReceipt(v.Connection)
	case *protocol.TerminalView:
		if v != nil {
			agentDiagnostic(v.Error)
		}
	case *protocol.Page[protocol.TerminalView]:
		for i := range v.Items {
			agentReceipt(&v.Items[i])
		}
	case *protocol.TerminalAttachResult:
		agentDiagnostic(v.Error)
		agentReceipt(v.Terminal)
	case *protocol.TerminalRead:
		agentReceipt(&v.Terminal)
	}
}
