package protocol

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"
)

// PrivacyReadTimeout covers a 45s cold verification/load plus bounded model
// calls. Callers add it to terminal/job waiting rather than shorten that wait.
const PrivacyReadTimeout = 70 * time.Second

const Version = "1.2"
const AppVersion = "1.1.2"
const MaxScriptBytes = 4 << 20
const MaxRequestBytes = 6 << 20

type Error struct {
	Code      string         `json:"code"`
	Message   string         `json:"message"`
	Retryable bool           `json:"retryable"`
	Details   map[string]any `json:"details"`
}

func (e *Error) Error() string { return e.Message }
func Fail(code, message string) *Error {
	return &Error{Code: code, Message: message, Details: map[string]any{}}
}

type Request struct {
	ProtocolVersion string          `json:"protocol_version"`
	RequestID       string          `json:"request_id"`
	Caller          string          `json:"caller"`
	SessionID       string          `json:"session_id,omitempty"`
	SessionToken    string          `json:"session_token,omitempty"`
	Method          string          `json:"method"`
	Params          json.RawMessage `json:"params"`
}

type Response struct {
	ModelPartial    bool   `json:"model_partial,omitempty"`
	Redacted        bool   `json:"redacted,omitempty"`
	ProtocolVersion string `json:"protocol_version"`
	RequestID       string `json:"request_id"`
	OK              bool   `json:"ok"`
	Data            any    `json:"data,omitempty"`
	Error           *Error `json:"error,omitempty"`
}

type SSHSettings struct {
	ProxyVersion     string `json:"proxy_version,omitempty"`
	ProxyTrusted     bool   `json:"proxy_trusted,omitempty"`
	AuthMethod       string `json:"auth_method,omitempty"`
	PrivateKeyPath   string `json:"private_key_path,omitempty"`
	AgentSocket      string `json:"agent_socket,omitempty"`
	AgentFingerprint string `json:"agent_fingerprint,omitempty"`
	JumpHostID       string `json:"jump_host_id,omitempty"`
	ChannelBudget    int    `json:"channel_budget,omitempty"`
}

type Host struct {
	AllowAIAutoConnect bool     `json:"allow_ai_auto_connect,omitempty"`
	CredentialStatus   string   `json:"credential_status,omitempty"`
	CredentialKind     string   `json:"credential_kind,omitempty"`
	PrivateKeyStored   bool     `json:"private_key_stored,omitempty"`
	PrivateKeyName     string   `json:"private_key_name,omitempty"`
	InspectAllow       []string `json:"inspect_allow,omitempty"`
	SSHSettings
	PrivacyMode    string `json:"privacy_mode,omitempty"`
	PrivacyEnabled bool   `json:"privacy_enabled,omitempty"`
	Redacted       bool   `json:"redacted,omitempty"`
	ID             string `json:"id"`
	Name           string `json:"name"`
	Address        string `json:"address"`
	Port           int    `json:"port"`
	User           string `json:"user"`
	Policy         string `json:"policy"`
	Production     bool   `json:"production"`
	Fingerprint    string `json:"fingerprint"`
	TrustedKey     string `json:"-"`
}

type Connection struct {
	ConnectRequestID string    `json:"connect_request_id,omitempty"`
	ActiveChannels   int       `json:"active_channels,omitempty"`
	Redacted         bool      `json:"redacted,omitempty"`
	Notice           string    `json:"notice,omitempty"`
	WaitTimedOut     bool      `json:"wait_timed_out"`
	ID               string    `json:"id"`
	HostID           string    `json:"host_id"`
	State            string    `json:"state"`
	Error            *Error    `json:"error,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
	Platform         string    `json:"platform,omitempty"`
}

type StartParams struct {
	PrivilegedFile   *FileParams       `json:"privileged_file,omitempty"`
	CredentialUse    *CredentialUse    `json:"credential_use,omitempty"`
	Sudo             *SudoExecution    `json:"sudo,omitempty"`
	ProvisionPurpose string            `json:"provision_purpose,omitempty"`
	SudoSecret       string            `json:"sudo_secret,omitempty"`
	SudoEnvironment  string            `json:"sudo_environment,omitempty"`
	WorkspaceID      string            `json:"workspace_id,omitempty"`
	ConnectRequestID string            `json:"connect_request_id,omitempty"`
	FileApply        *FileApply        `json:"file_apply,omitempty"`
	Inspection       *InspectSpec      `json:"inspection,omitempty"`
	Name             string            `json:"name,omitempty"`
	ConnectionID     string            `json:"connection_id"`
	IdempotencyKey   string            `json:"idempotency_key"`
	Mode             string            `json:"mode"`
	Script           string            `json:"script"`
	Cwd              string            `json:"cwd"`
	Interpreter      string            `json:"interpreter"`
	Env              map[string]string `json:"env"`
	RunTimeoutMS     int64             `json:"run_timeout_ms"`
}

type Job struct {
	AuditWarning   *Error        `json:"audit_warning,omitempty"`
	ExecEvidence   *ExecEvidence `json:"exec_evidence,omitempty"`
	FileEvidence   *FileEvidence `json:"file_evidence,omitempty"`
	FileApply      *FileApply    `json:"file_apply,omitempty"`
	Inspection     *InspectSpec  `json:"inspection,omitempty"`
	InspectionAuto bool          `json:"inspection_auto,omitempty"`
	// Admission intent survives a failed logs.db insert without duplicating log state.
	OutputLogExpected bool       `json:"output_log_expected,omitempty"`
	Redacted          bool       `json:"redacted,omitempty"`
	Archived          bool       `json:"archived,omitempty"`
	Purged            bool       `json:"purged,omitempty"`
	ApprovalGrantID   string     `json:"approval_grant_id,omitempty"`
	GrantExpiresAt    time.Time  `json:"grant_expires_at,omitempty"`
	Name              string     `json:"name,omitempty"`
	DeliveredThrough  uint64     `json:"delivered_through_seq"`
	ID                string     `json:"job_id"`
	HostID            string     `json:"host_id"`
	ConnectionID      string     `json:"connection_id"`
	Caller            string     `json:"caller"`
	IdempotencyKey    string     `json:"idempotency_key"`
	SubmissionDigest  string     `json:"submission_digest"`
	ExecutionDigest   string     `json:"execution_digest"`
	Cwd               string     `json:"cwd"`
	Interpreter       string     `json:"interpreter"`
	RunTimeoutMS      int64      `json:"run_timeout_ms"`
	EnvOverrides      []string   `json:"env_overrides"`
	TargetAddress     string     `json:"target_address"`
	TargetPort        int        `json:"target_port"`
	RemoteUser        string     `json:"remote_user"`
	HostFingerprint   string     `json:"host_fingerprint"`
	Mode              string     `json:"mode"`
	State             string     `json:"state"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	ApprovalExpiresAt time.Time  `json:"approval_expires_at"`
	Started           bool       `json:"started"`
	RemoteExitCode    *int       `json:"remote_exit_code"`
	TerminationReason string     `json:"termination_reason,omitempty"`
	WaitTimedOut      bool       `json:"wait_timed_out"`
	Reused            bool       `json:"reused"`
	Error             *Error     `json:"error,omitempty"`
	TaskID            string     `json:"task_instance_id,omitempty"`
	CancelDelivered   bool       `json:"cancel_delivered"`
	ResolvedManually  bool       `json:"resolved_manually,omitempty"`
	ResolutionNote    string     `json:"resolution_note,omitempty"`
	ResolvedAt        *time.Time `json:"resolved_at,omitempty"`
}

func (j Job) Terminal() bool {
	switch j.State {
	case "succeeded", "failed", "cancelled", "rejected", "expired", "unknown":
		return true
	}
	return false
}

// Unresolved reports whether a job still blocks host deletion, history purge,
// or file backup removal. Manually acknowledged unknown jobs preserve their
// truthful state while unblocking local housekeeping.
func (j Job) Unresolved() bool {
	return !j.Terminal() || (j.State == "unknown" && !j.ResolvedManually)
}

type Execution struct {
	PrivilegedFile  *FileParams    `json:"privileged_file,omitempty"`
	CredentialUse   *CredentialUse `json:"credential_use,omitempty"`
	Sudo            *SudoExecution `json:"sudo,omitempty"`
	SecretDigest    string         `json:"secret_digest,omitempty"`
	SudoSecret      string         `json:"sudo_secret,omitempty"`
	SudoEnvironment string         `json:"sudo_environment,omitempty"`
	ExecProtocol    string         `json:"exec_protocol,omitempty"`
	InterpreterArgs []string       `json:"interpreter_args,omitempty"`
	Supervision     string         `json:"supervision,omitempty"`
	// Set only by the desktop file submission path, never by StartParams/IPC.
	DesktopFile     bool         `json:"desktop_file,omitempty"`
	FileApply       *FileApply   `json:"file_apply,omitempty"`
	Inspection      *InspectSpec `json:"inspection,omitempty"`
	JumpFingerprint string       `json:"jump_fingerprint,omitempty"`
	SchemaVersion   int          `json:"schema_version"`
	JobID           string       `json:"job_id"`
	TaskID          string       `json:"task_instance_id"`
	Digest          string       `json:"execution_digest"`
	User            string       `json:"user"`
	Cwd             string       `json:"cwd"`
	Interpreter     string       `json:"interpreter"`
	Env             []string     `json:"env"`
	RunTimeoutMS    int64        `json:"run_timeout_ms"`
}

type OutputEvent struct {
	ReceivedAt  time.Time `json:"received_at,omitempty"`
	Text        string    `json:"text"`
	DecodeError bool      `json:"decode_error"`
	Seq         uint64    `json:"seq"`
	Stream      string    `json:"stream"`
	Data        []byte    `json:"data,omitempty"`
}

// MissingFrom denotes a suffix, not a silently concatenated gap. Once a writer
// loses an event it stops archiving that owner; live execution is unaffected.
type OutputLogStatus struct {
	Pending      bool   `json:"pending,omitempty"`
	State        string `json:"state"`
	LastSeq      uint64 `json:"last_seq"`
	CommittedSeq uint64 `json:"committed_seq"`
	MissingFrom  uint64 `json:"missing_from,omitempty"`
	SavedBytes   int64  `json:"saved_bytes"`
	Reason       string `json:"reason,omitempty"`
}
type OutputLogPolicy struct {
	RetentionDays  int   `json:"retention_days"`
	MaxBytes       int64 `json:"max_bytes"`
	MaxRecordBytes int64 `json:"max_record_bytes"`
}
type OutputPage struct {
	ModelPartial      bool             `json:"model_partial,omitempty"`
	Log               *OutputLogStatus `json:"log,omitempty"`
	Preparing         bool             `json:"preparing,omitempty"`
	PreparedThrough   uint64           `json:"prepared_through_seq,omitempty"`
	Redacted          bool             `json:"redacted,omitempty"`
	PrivacyRevision   int64            `json:"-"`
	PrivacyEpoch      uint64           `json:"-"`
	DeliveredThrough  uint64           `json:"delivered_through_seq"`
	Events            []OutputEvent    `json:"events"`
	FirstAvailableSeq uint64           `json:"first_available_seq"`
	LastSeq           uint64           `json:"last_seq"`
	NextAfter         uint64           `json:"next_after"`
	HasMore           bool             `json:"has_more"`
}

type ListParams struct {
	Archive        string `json:"archive,omitempty"`
	WorkspaceID    string `json:"workspace_id,omitempty"`
	ID             string `json:"id"`
	HostID         string `json:"host_id"`
	State          string `json:"state"`
	IdempotencyKey string `json:"idempotency_key"`
	Limit          int    `json:"limit"`
	PageToken      string `json:"page_token"`
	TimeoutMS      int64  `json:"timeout_ms"`
	After          uint64 `json:"after"`
	Raw            bool   `json:"raw"`
}
type Page[T any] struct {
	Redacted      bool   `json:"redacted,omitempty"`
	Items         []T    `json:"items"`
	NextPageToken string `json:"next_page_token,omitempty"`
}

func ID(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}
func Digest(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func ExitCode(r Response) int {
	if !r.OK {
		if r.Error == nil {
			return 70
		}
		switch r.Error.Code {
		case "INVALID_ARGUMENT", "IDEMPOTENCY_CONFLICT", "REDACTION_ALIAS_UNSAFE_CONTEXT":
			return 2
		case "PERMISSION_DENIED", "WORKSPACE_ACCESS_DENIED", "WORKSPACE_AUTHORIZATION_REQUIRED", "WORKSPACE_DIRECTORY_UNVERIFIED", "WORKSPACE_DIRECTORY_MISMATCH", "APPROVAL_EXPIRED", "INPUT_OWNER_MISMATCH", "TERMINAL_STATE_CHANGED", "AUTO_CONNECT_DISABLED", "CONNECT_REQUEST_INVALIDATED", "TERMINAL_LOCKED", "TERMINAL_ATTACH_REVOKED":
			return 3
		case "SESSION_AMBIGUOUS", "SESSION_REQUIRED":
			return 2
		case "CONNECT_REQUEST_EXPIRED", "TERMINAL_ATTACH_EXPIRED":
			return 124
		case "CONNECT_REQUEST_CANCELLED", "TERMINAL_ATTACH_CANCELLED", "TERMINAL_ATTACH_ALREADY_GRANTED":
			return 130
		case "APP_NOT_RUNNING", "CONNECTION_UNAVAILABLE", "SSH_CHANNEL_OPEN_REJECTED":
			return 4
		case "PROTOCOL_MISMATCH", "CAPABILITY_UNSUPPORTED", "SFTP_UNAVAILABLE", "REMOTE_PATH_INVALID":
			return 5
		case "REDACTION_ALIAS_UNKNOWN", "REDACTION_ALIAS_EXPIRED", "NOT_FOUND", "IDEMPOTENCY_EXPIRED", "CURSOR_EXPIRED", "OUTPUT_NOT_RETAINED", "JOB_PURGED", "REDACTION_CONTEXT_LOST":
			return 6
		case "REMOTE_STATE_UNKNOWN", "SUBMISSION_UNKNOWN", "TERMINAL_ATTACH_UNKNOWN":
			return 7
		case "REDACTION_ALIAS_CAPACITY", "BUSY", "QUOTA_EXCEEDED", "RESOURCE_BUSY", "CHANNEL_QUEUE_TIMEOUT":
			return 10
		default:
			return 70
		}
	}
	return 0
}

func WaitExitCode(j Job) int {
	if j.WaitTimedOut {
		return 124
	}
	switch j.State {
	case "succeeded":
		return 0
	case "cancelled":
		return 9
	case "failed":
		return 8
	case "rejected", "expired":
		return 3
	case "unknown":
		return 7
	default:
		return 70
	}
}

func Decode[T any](raw json.RawMessage) (T, error) {
	var v T
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	err := json.Unmarshal(raw, &v)
	if err != nil {
		return v, Fail("INVALID_ARGUMENT", fmt.Sprintf("参数格式错误: %v", err))
	}
	return v, nil
}

// Activity is intentionally limited to nonsecret audit metadata.
type Activity struct {
	RequestID        string `json:"request_id"`
	Caller           string `json:"caller"`
	Method           string `json:"method"`
	HostID           string `json:"host_id,omitempty"`
	ResourceID       string `json:"resource_id,omitempty"`
	After            uint64 `json:"after,omitempty"`
	DeliveredThrough uint64 `json:"delivered_through,omitempty"`
	ErrorCode        string `json:"error_code,omitempty"`
}

type TerminalView struct {
	Number             int       `json:"number,omitempty"`
	AIAccess           string    `json:"ai_access,omitempty"`
	AttachPolicy       string    `json:"attach_policy,omitempty"`
	ControlMode        string    `json:"control_mode,omitempty"`
	WriteEpoch         uint64    `json:"write_epoch,omitempty"`
	AIReadPaused       bool      `json:"ai_read_paused,omitempty"`
	AIAuthorized       bool      `json:"ai_authorized,omitempty"`
	BoundSession       string    `json:"bound_session,omitempty"`
	BoundCaller        string    `json:"bound_caller,omitempty"`
	AIHistoryProtected bool      `json:"ai_history_protected,omitempty"`
	Redacted           bool      `json:"redacted,omitempty"`
	ID                 string    `json:"id"`
	HostID             string    `json:"host_id"`
	ConnectionID       string    `json:"connection_id"`
	State              string    `json:"state"`
	InputOwner         string    `json:"input_owner"`
	InputLease         string    `json:"input_lease,omitempty"`
	CreatedByAI        bool      `json:"created_by_ai"`
	ReadAllowed        bool      `json:"read_allowed"`
	CreatedAt          time.Time `json:"created_at"`
	Error              *Error    `json:"error,omitempty"`
}
type TerminalParams struct {
	WorkspaceID      string `json:"workspace_id,omitempty"`
	ConnectRequestID string `json:"connect_request_id,omitempty"`
	WriteEpoch       uint64 `json:"write_epoch,omitempty"`
	Caller           string `json:"-"`
	SessionID        string `json:"-"`
	SessionToken     string `json:"-"`
	RequireNew       bool   `json:"require_new,omitempty"`
	ID               string `json:"id"`
	ConnectionID     string `json:"connection_id"`
	Columns          int    `json:"columns"`
	Rows             int    `json:"rows"`
	InputLease       string `json:"input_lease"`
	Data             []byte `json:"data"`
	Format           string `json:"format"`
	After            uint64 `json:"after"`
	Wait             bool   `json:"wait"`
	IdleMS           int64  `json:"idle_ms"`
	TimeoutMS        int64  `json:"timeout_ms"`
}
type TerminalWriteResult struct {
	BeforeSeq      uint64 `json:"before_seq,omitempty"`
	Status         string `json:"status"`
	AcceptedBytes  int    `json:"accepted_bytes"`
	WrittenBytes   int    `json:"written_bytes"`
	BufferedBytes  int    `json:"buffered_bytes"`
	DiscardedBytes int    `json:"discarded_bytes,omitempty"`
}

type TerminalRead struct {
	GrantedMode     string               `json:"granted_mode,omitempty"`
	Reused          bool                 `json:"reused,omitempty"`
	ModelPartial    bool                 `json:"model_partial,omitempty"`
	Log             *OutputLogStatus     `json:"log,omitempty"`
	Input           *TerminalWriteResult `json:"input,omitempty"`
	PrivacyRevision int64                `json:"-"`
	PrivacyEpoch    uint64               `json:"-"`
	Redacted        bool                 `json:"redacted,omitempty"`
	Terminal        TerminalView         `json:"terminal"`
	Screen          *TerminalScreen      `json:"screen,omitempty"`
	Raw             *TerminalPage        `json:"raw,omitempty"`
	WaitTimedOut    bool                 `json:"wait_timed_out"`
}

type TerminalEvent struct {
	Seq     uint64 `json:"seq"`
	Data    []byte `json:"data"`
	Kind    string `json:"kind,omitempty"`
	Columns int    `json:"columns,omitempty"`
	Rows    int    `json:"rows,omitempty"`
}

// Session metadata has no credentials or input lease. Historical reads never
// recreate a transport or attach to the live terminal's input path.
type TerminalSession struct {
	Terminal    TerminalView `json:"terminal"`
	HostName    string       `json:"host_name"`
	Address     string       `json:"address"`
	User        string       `json:"user"`
	Port        int          `json:"port"`
	Columns     int          `json:"columns"`
	Rows        int          `json:"rows"`
	EndedAt     *time.Time   `json:"ended_at,omitempty"`
	Interrupted bool         `json:"interrupted"`
}
type TerminalHistoryPage struct {
	Session   TerminalSession `json:"session"`
	Log       OutputLogStatus `json:"log"`
	Screen    *TerminalScreen `json:"screen,omitempty"`
	Events    []TerminalEvent `json:"events"`
	NextAfter uint64          `json:"next_after"`
	HasMore   bool            `json:"has_more"`
}
type TerminalScreen struct {
	Columns        int      `json:"columns"`
	Rows           int      `json:"rows"`
	Lines          []string `json:"lines"`
	Wrapped        []bool   `json:"wrapped,omitempty"`
	CursorX        int      `json:"cursor_x"`
	CursorY        int      `json:"cursor_y"`
	CursorHidden   bool     `json:"cursor_hidden"`
	Alternate      bool     `json:"alternate_screen"`
	AppliedThrough uint64   `json:"applied_through_seq"`
	Epoch          uint64   `json:"screen_epoch"`
	ANSI           string   `json:"ansi"`
}
type TerminalPage struct {
	Events         []TerminalEvent `json:"events"`
	NextAfter      uint64          `json:"next_after"`
	FirstAvailable uint64          `json:"first_available_seq"`
	HasMore        bool            `json:"has_more"`
	Epoch          uint64          `json:"screen_epoch"`
}

// IsSubmission identifies operations whose acknowledgement carries a durable job ID.
func IsSubmission(method string) bool {
	switch method {
	case "secrets.apply", "jobs.start", "file.change.create", "file.rollback", "file.upload.commit", "file.privileged":
		return true
	}
	return false
}
