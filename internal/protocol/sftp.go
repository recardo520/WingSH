package protocol

import (
	"path"
	"strings"
	"time"
)

const MaxSFTPListEntries = 20000
const MaxSFTPRecursiveDepth = 64
const MaxSFTPRecursiveEntries = 50000
const MaxSFTPReportEntries = 100

// ValidSFTPPath validates a normalized POSIX absolute path, including "/".
func ValidSFTPPath(p string) bool {
	return path.IsAbs(p) && path.Clean(p) == p && len(p) < 2048 && !strings.ContainsAny(p, "\x00\r\n")
}

// ValidSFTPName validates a single path segment (no slashes, traversal, or control bytes).
func ValidSFTPName(name string) bool {
	if name == "" || name == "." || name == ".." || len(name) > 255 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c == '/' || c == '\\' || c == 0 || c < 0x20 || c == 0x7f {
			return false
		}
	}
	return true
}

type SFTPEntry struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	Type       string    `json:"type"` // file | dir | symlink | other
	Target     string    `json:"target,omitempty"`
	TargetType string    `json:"target_type,omitempty"` // file | dir | broken | other
	Size       int64     `json:"size"`
	Mode       uint32    `json:"mode"`
	ModeText   string    `json:"mode_text"`
	PermText   string    `json:"perm_text"`
	ModTime    time.Time `json:"mod_time"`
	UID        uint32    `json:"uid,omitempty"`
	GID        uint32    `json:"gid,omitempty"`
}

type SFTPListResult struct {
	Path      string      `json:"path"`
	Home      string      `json:"home"`
	Entries   []SFTPEntry `json:"entries"`
	Truncated bool        `json:"truncated,omitempty"`
	TotalSeen int         `json:"total_seen"`
}

type SFTPListParams struct {
	ConnectionID string `json:"connection_id"`
	Path         string `json:"path,omitempty"`
}

type SFTPMkdirParams struct {
	ConnectionID string `json:"connection_id"`
	Path         string `json:"path"`
}

type SFTPRenameParams struct {
	ConnectionID string `json:"connection_id"`
	OldPath      string `json:"old_path"`
	NewPath      string `json:"new_path"`
}

type SFTPRemoveParams struct {
	ConnectionID string `json:"connection_id"`
	Path         string `json:"path"`
	Recursive    bool   `json:"recursive,omitempty"`
}

type SFTPChmodParams struct {
	ConnectionID string `json:"connection_id"`
	Path         string `json:"path"`
	Mode         uint32 `json:"mode"`
}

type SFTPUploadParams struct {
	ConnectionID   string `json:"connection_id"`
	LocalPath      string `json:"local_path"`
	RemoteDir      string `json:"remote_dir"`
	RemoteName     string `json:"remote_name,omitempty"`
	ConflictPolicy string `json:"conflict_policy,omitempty"` // "" | ask | overwrite | skip | rename
}

type SFTPUploadDirParams struct {
	ConnectionID   string `json:"connection_id"`
	LocalPath      string `json:"local_path"`
	RemoteDir      string `json:"remote_dir"`
	RemoteName     string `json:"remote_name,omitempty"`
	ConflictPolicy string `json:"conflict_policy,omitempty"` // "" | ask | overwrite | skip | rename
}

type SFTPDownloadParams struct {
	ConnectionID   string `json:"connection_id"`
	RemotePath     string `json:"remote_path"`
	LocalPath      string `json:"local_path"`
	ConflictPolicy string `json:"conflict_policy,omitempty"` // "" | ask | overwrite | skip | rename
}

type SFTPDownloadDirParams struct {
	ConnectionID   string `json:"connection_id"`
	RemotePath     string `json:"remote_path"`
	LocalDir       string `json:"local_dir"`
	LocalName      string `json:"local_name,omitempty"`
	ConflictPolicy string `json:"conflict_policy,omitempty"` // "" | ask | overwrite | skip | rename
}

type SFTPResolveConflictParams struct {
	TransferID   string `json:"transfer_id"`
	Version      uint64 `json:"version"`
	Action       string `json:"action"` // overwrite | overwrite_non_atomic | skip | rename | cancel
	ApplyToBatch bool   `json:"apply_to_batch,omitempty"`
}

type SFTPTransferConflict struct {
	Kind                string     `json:"kind"` // exists | non_atomic_overwrite | case_collision
	TargetPath          string     `json:"target_path"`
	RelativePath        string     `json:"relative_path,omitempty"`
	ExistingSize        int64      `json:"existing_size,omitempty"`
	ExistingModTime     *time.Time `json:"existing_mod_time,omitempty"`
	ExistingMode        string     `json:"existing_mode,omitempty"`
	ExistingType        string     `json:"existing_type,omitempty"` // file | dir | symlink | other
	SymlinkTarget       string     `json:"symlink_target,omitempty"`
	SupportsPosixRename bool       `json:"supports_posix_rename"`
	SupportsApplyAll    bool       `json:"supports_apply_all,omitempty"`
}

type SFTPTransferFileError struct {
	Path    string `json:"path"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

type SFTPTransferView struct {
	ID               string                  `json:"id"`
	Version          uint64                  `json:"version"`
	Seq              uint64                  `json:"seq,omitempty"`
	HostID           string                  `json:"host_id"`
	ConnectionID     string                  `json:"connection_id"`
	Direction        string                  `json:"direction"` // upload | download
	Scope            string                  `json:"scope"`     // file | directory
	LocalPath        string                  `json:"local_path"`
	RemotePath       string                  `json:"remote_path"`
	FileName         string                  `json:"file_name"`
	CurrentFile      string                  `json:"current_file,omitempty"`
	State            string                  `json:"state"` // queued | awaiting_conflict | running | canceling | completed | skipped | failed | canceled
	TransferredBytes int64                   `json:"transferred_bytes"`
	TotalBytes       int64                   `json:"total_bytes"`
	SpeedBPS         int64                   `json:"speed_bps"`
	TotalFiles       int                     `json:"total_files,omitempty"`
	CompletedFiles   int                     `json:"completed_files,omitempty"`
	SkippedFiles     int                     `json:"skipped_files,omitempty"`
	FailedFiles      int                     `json:"failed_files,omitempty"`
	SkippedEntries   []string                `json:"skipped_entries,omitempty"`
	FailedEntries    []SFTPTransferFileError `json:"failed_entries,omitempty"`
	Conflict         *SFTPTransferConflict   `json:"conflict,omitempty"`
	Error            *Error                  `json:"error,omitempty"`
	CreatedAt        time.Time               `json:"created_at"`
	UpdatedAt        time.Time               `json:"updated_at"`
	EndedAt          *time.Time              `json:"ended_at,omitempty"`
}

type SFTPDropItem struct {
	LocalPath string `json:"local_path"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // file | dir | symlink | other
	Size      int64  `json:"size"`
	Supported bool   `json:"supported"`
	Reason    string `json:"reason,omitempty"`
}

type SFTPDropBatch struct {
	DropID       string         `json:"drop_id"`
	WindowName   string         `json:"window_name"`
	HostID       string         `json:"host_id"`
	ConnectionID string         `json:"connection_id"`
	RemoteDir    string         `json:"remote_dir"`
	Items        []SFTPDropItem `json:"items"`
	CreatedAt    time.Time      `json:"created_at"`
}

type SFTPDropCommitResult struct {
	Transfers []SFTPTransferView `json:"transfers"`
	Errors    []string           `json:"errors,omitempty"`
}

func (v SFTPTransferView) Terminal() bool {
	switch v.State {
	case "completed", "skipped", "failed", "canceled":
		return true
	default:
		return false
	}
}

type SFTPTransferSnapshot struct {
	Seq   uint64             `json:"seq"`
	Items []SFTPTransferView `json:"items"`
}

type SFTPTransferEvent struct {
	Seq      uint64           `json:"seq"`
	Transfer SFTPTransferView `json:"transfer"`
}
