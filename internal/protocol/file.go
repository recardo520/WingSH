package protocol

import (
	"encoding/hex"
	"encoding/json"
	"path"
	"strings"
)

const MaxFileBytes = 16 << 20
const MaxTextFileBytes = 256 << 10
const UploadChunkBytes = 512 << 10
const FilePrivilegeCapability = "file-sudo-v1"

// FileApply is frozen in the execution digest. Content stays encrypted locally
// in the configuration record or the upload spool until the file task runs.
type FileApply struct {
	ProjectSecret bool          `json:"project_secret,omitempty"`
	UploadID      string        `json:"upload_id,omitempty"`
	Metadata      *FileMetadata `json:"metadata,omitempty"`
	ChangeID      string        `json:"change_id"`
	Path          string        `json:"path"`
	BeforeSHA256  string        `json:"before_sha256,omitempty"`
	AfterSHA256   string        `json:"after_sha256,omitempty"`
	Size          int64         `json:"size"`
	Mode          uint32        `json:"mode"`
	Delete        bool          `json:"delete,omitempty"`
	Binary        bool          `json:"binary,omitempty"`
}

// Only files with fully detected, reproducible metadata may use SFTP editing.
type FileMetadata struct {
	Attributes string `json:"attributes,omitempty"`
	UID        uint32 `json:"uid"`
	GID        uint32 `json:"gid"`
	Mode       uint32 `json:"mode"`
}
type FileEvidence struct {
	SpeedBPS     int64  `json:"speed_bps,omitempty"`
	Phase        string `json:"phase,omitempty"`
	Transferred  int64  `json:"transferred_bytes,omitempty"`
	Total        int64  `json:"total_bytes,omitempty"`
	ChangeID     string `json:"change_id"`
	State        string `json:"state"`
	BeforeSHA256 string `json:"before_sha256,omitempty"`
	AfterSHA256  string `json:"after_sha256,omitempty"`
	Message      string `json:"message,omitempty"`
}
type FileParams struct {
	SudoSecret       string `json:"sudo_secret,omitempty"`
	SudoEnvironment  string `json:"sudo_environment,omitempty"`
	RunAs            string `json:"run_as,omitempty"`
	Action           string `json:"action,omitempty"`
	ConnectRequestID string `json:"connect_request_id,omitempty"`
	ID               string `json:"id,omitempty"`
	ConnectionID     string `json:"connection_id,omitempty"`
	WorkspaceID      string `json:"workspace_id,omitempty"`
	IdempotencyKey   string `json:"idempotency_key,omitempty"`
	Path             string `json:"path,omitempty"`
	Text             string `json:"text,omitempty"`
	Patch            string `json:"patch,omitempty"`
	Binary           bool   `json:"binary,omitempty"`
	After            int64  `json:"after,omitempty"`
	ExpectedSHA256   string `json:"expected_sha256,omitempty"`
	Mode             uint32 `json:"mode,omitempty"`
}
type FilePage struct {
	ModelPartial    bool   `json:"model_partial,omitempty"`
	HostID          string `json:"host_id"`
	Path            string `json:"path"`
	SHA256          string `json:"sha256"`
	Size            int64  `json:"size"`
	Mode            uint32 `json:"mode"`
	Text            string `json:"text,omitempty"`
	Data            []byte `json:"data,omitempty"`
	NextAfter       int64  `json:"next_after"`
	HasMore         bool   `json:"has_more"`
	Redacted        bool   `json:"redacted,omitempty"`
	PrivacyRevision int64  `json:"-"`
	PrivacyEpoch    uint64 `json:"-"`
}

func (p FileParams) PrivilegedDisplay() string {
	p.ConnectionID, p.ConnectRequestID, p.WorkspaceID, p.IdempotencyKey = "", "", "", ""
	b, _ := json.Marshal(p)
	return "file/v1 " + string(b)
}

func (p *FileParams) ValidatePrivilege() error {
	bad := Fail("INVALID_ARGUMENT", "Privileged text files require an explicit path, identity, vault reference and guarded operation")
	if !ValidRemoteFile(p.Path) || p.Binary || p.After != 0 || p.Mode&^0777 != 0 || len(p.Text)+len(p.Patch) > MaxTextFileBytes || p.Text != "" && p.Patch != "" || p.ExpectedSHA256 != "" && !ValidSHA256(p.ExpectedSHA256) {
		return bad
	}
	probe := SudoExecution{User: p.RunAs, Argv: []string{"/bin/true"}}
	if err := probe.Validate(); err != nil {
		return err
	}
	p.RunAs = probe.User
	if err := ValidateSudo(p.SudoEnvironment, p.SudoSecret, p.Path); err != nil {
		return err
	}
	switch p.Action {
	case "get":
		if p.Text != "" || p.Patch != "" || p.ID != "" {
			return bad
		}
	case "put":
		if p.Patch != "" || p.ID != "" {
			return bad
		}
	case "patch":
		if p.Patch == "" || p.Text != "" || !ValidSHA256(p.ExpectedSHA256) || p.ID != "" {
			return bad
		}
	case "rollback":
		if p.ID == "" || p.Text != "" || p.Patch != "" {
			return bad
		}
	default:
		return bad
	}
	return nil
}

type UploadParams struct {
	FileParams
	UploadID  string `json:"upload_id,omitempty"`
	TotalSize int64  `json:"total_size,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Offset    int64  `json:"offset,omitempty"`
	Data      []byte `json:"data,omitempty"`
}
type UploadView struct {
	ID        string `json:"upload_id"`
	HostID    string `json:"host_id"`
	Received  int64  `json:"received"`
	TotalSize int64  `json:"total_size"`
	SHA256    string `json:"sha256"`
}

func ValidSHA256(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && s == strings.ToLower(s)
}
func ValidRemoteFile(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && p != "/" && len(p) < 2048 && !strings.ContainsAny(p, "\x00\r\n")
}
func FileScript(s FileApply) (string, error) {
	if s.ProjectSecret {
		if s.ChangeID == "" || s != (FileApply{ProjectSecret: true, ChangeID: s.ChangeID}) {
			return "", Fail("INVALID_ARGUMENT", "机密任务仅允许引用已冻结的变更")
		}
		b, e := json.Marshal(s)
		return string(b), e
	}
	if !ValidRemoteFile(s.Path) || s.ChangeID == "" || s.Size < 0 || s.UploadID == "" && s.Size > MaxFileBytes || s.UploadID != "" && (!s.Binary || s.Delete || s.UploadID != s.ChangeID) || s.Mode&^0777 != 0 || s.Mode == 0 || s.BeforeSHA256 != "" && !ValidSHA256(s.BeforeSHA256) || !s.Delete && !ValidSHA256(s.AfterSHA256) || s.Delete && (s.BeforeSHA256 == "" || s.Size != 0 || s.AfterSHA256 != "") {
		return "", Fail("INVALID_ARGUMENT", "文件变更参数无效")
	}
	b, e := json.Marshal(s)
	return string(b), e
}

// FileSnapshot is a bounded remote file read result with verified SHA-256.
type FileSnapshot struct {
	Data   []byte `json:"data"`
	Mode   uint32 `json:"mode"`
	Exists bool   `json:"exists"`
	SHA256 string `json:"sha256"`
}
