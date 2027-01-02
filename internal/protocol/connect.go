package protocol

import "time"

// A connection request authorizes connection preparation, never execution.
// ResumeToken is a bearer secret returned only to its initiating CLI, not Snapshot.
type ConnectRequestItem struct {
	RequestID      string    `json:"request_id"`
	HostID         string    `json:"host_id"`
	Caller         string    `json:"caller"`
	Method         string    `json:"method"`
	IdempotencyKey string    `json:"idempotency_key,omitempty"`
	State          string    `json:"state"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

type ConnectParams struct {
	Host           string `json:"host"`
	RequestID      string `json:"request_id,omitempty"`
	ResumeToken    string `json:"resume_token,omitempty"`
	Method         string `json:"method,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	WorkspaceID    string `json:"workspace_id,omitempty"`
	TimeoutMS      int64  `json:"timeout_ms,omitempty"`
	NoAutoConnect  bool   `json:"no_auto_connect,omitempty"`
}

type ConnectRequestResult struct {
	Request     ConnectRequestItem `json:"request"`
	ResumeToken string             `json:"resume_token,omitempty"`
	Connection  *Connection        `json:"connection,omitempty"`
	Error       *Error             `json:"error,omitempty"`
}

type TestConnectionResult struct {
	ID          string             `json:"id"`
	OK          bool               `json:"ok"`
	Stage       string             `json:"stage"`
	State       string             `json:"state"`
	Fingerprint string             `json:"fingerprint,omitempty"`
	KeyType     string             `json:"key_type,omitempty"`
	Changed     bool               `json:"changed"`
	Code        string             `json:"code,omitempty"`
	Message     string             `json:"message,omitempty"`
	HostID      string             `json:"host_id,omitempty"`
	Challenge   *TestAuthChallenge `json:"challenge,omitempty"`
	ExpiresAt   time.Time          `json:"expires_at"`
	Error       *Error             `json:"error,omitempty"`
}

type TestAuthChallenge struct {
	ID          string   `json:"id"`
	HostID      string   `json:"host_id"`
	User        string   `json:"user"`
	Instruction string   `json:"instruction"`
	Questions   []string `json:"questions"`
	Echo        []bool   `json:"echo"`
}

// TerminalAttachRequestItem tracks an AI request to attach to an existing
// terminal on a confirm host. ResumeToken is returned only to the caller, never
// placed in Snapshot.
type TerminalAttachRequestItem struct {
	Operation      string    `json:"operation,omitempty"`
	ConnectionID   string    `json:"connection_id,omitempty"`
	Columns        int       `json:"columns,omitempty"`
	Rows           int       `json:"rows,omitempty"`
	RequestID      string    `json:"request_id"`
	TerminalID     string    `json:"terminal_id"`
	TerminalNumber int       `json:"terminal_number,omitempty"`
	HostID         string    `json:"host_id"`
	Caller         string    `json:"caller"`
	SessionID      string    `json:"session_id,omitempty"`
	RequestedMode  string    `json:"requested_mode"`
	State          string    `json:"state"`
	CreatedAt      time.Time `json:"created_at"`
	ExpiresAt      time.Time `json:"expires_at"`
}

type TerminalAttachParams struct {
	ID           string `json:"id,omitempty"`
	HostID       string `json:"host_id,omitempty"`
	Number       int    `json:"number,omitempty"`
	Mode         string `json:"mode,omitempty"`
	RequestID    string `json:"request_id,omitempty"`
	ResumeToken  string `json:"resume_token,omitempty"`
	WorkspaceID  string `json:"workspace_id,omitempty"`
	TimeoutMS    int64  `json:"timeout_ms,omitempty"`
	Caller       string `json:"-"`
	SessionID    string `json:"-"`
	SessionToken string `json:"-"`
}

type TerminalAttachResult struct {
	Request     *TerminalAttachRequestItem `json:"request,omitempty"`
	ResumeToken string                     `json:"resume_token,omitempty"`
	Terminal    *TerminalView              `json:"terminal,omitempty"`
	GrantedMode string                     `json:"granted_mode,omitempty"`
	Reused      bool                       `json:"reused,omitempty"`
	Error       *Error                     `json:"error,omitempty"`
}
