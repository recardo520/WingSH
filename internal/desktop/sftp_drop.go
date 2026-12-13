package desktop

import (
	"os"
	"path/filepath"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"wingsh/internal/protocol"
)

const (
	sftpDropTargetAttrValue = "sftp-dir"
	sftpDropTTL             = 10 * time.Minute
	sftpMaxPendingDrops     = 16
)

type frozenSFTPDrop struct {
	batch     protocol.SFTPDropBatch
	expiresAt time.Time
}

// HandleWindowFilesDropped captures and freezes the exact drop target tuple
// (window, host, connection, remoteDir, dropped local paths) at the moment of
// OS drop. Drops onto terminals, editors, modals, hidden tabs, or any element
// without data-file-drop-target="sftp-dir" are ignored.
func HandleWindowFilesDropped(s *Service, windowName string, files []string, details *application.DropTargetDetails) (protocol.SFTPDropBatch, bool) {
	if s.core == nil || len(files) == 0 || details == nil || len(details.Attributes) == 0 {
		return protocol.SFTPDropBatch{}, false
	}
	if details.Attributes["data-file-drop-target"] != sftpDropTargetAttrValue {
		return protocol.SFTPDropBatch{}, false
	}
	hostID := details.Attributes["data-sftp-host-id"]
	connID := details.Attributes["data-sftp-connection-id"]
	remoteDir := details.Attributes["data-sftp-remote-dir"]
	if hostID == "" || connID == "" || remoteDir == "" {
		return protocol.SFTPDropBatch{}, false
	}
	if err := s.core.ValidateSFTPDropTarget(hostID, connID, remoteDir); err != nil {
		return protocol.SFTPDropBatch{}, false
	}

	items := make([]protocol.SFTPDropItem, 0, len(files))
	seen := map[string]bool{}
	for _, raw := range files {
		if raw == "" || !filepath.IsAbs(raw) {
			continue
		}
		clean := filepath.Clean(raw)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		item := protocol.SFTPDropItem{
			LocalPath: clean,
			Name:      filepath.Base(clean),
		}
		info, err := os.Lstat(clean)
		if err != nil {
			item.Kind = "other"
			item.Supported = false
			item.Reason = "无法读取本地路径: " + err.Error()
			items = append(items, item)
			continue
		}
		mode := info.Mode()
		switch {
		case mode&os.ModeSymlink != 0:
			item.Kind = "symlink"
			item.Supported = false
			item.Reason = "跳过符号链接（不跟随上传）"
		case mode.IsDir():
			item.Kind = "dir"
			item.Supported = true
		case mode.IsRegular():
			item.Kind = "file"
			item.Size = info.Size()
			item.Supported = true
		default:
			item.Kind = "other"
			item.Supported = false
			item.Reason = "不支持上传特殊文件（FIFO/Socket/设备）"
		}
		items = append(items, item)
	}
	if len(items) == 0 {
		return protocol.SFTPDropBatch{}, false
	}

	now := time.Now().UTC()
	batch := protocol.SFTPDropBatch{
		DropID:       protocol.ID("drop"),
		WindowName:   windowName,
		HostID:       hostID,
		ConnectionID: connID,
		RemoteDir:    remoteDir,
		Items:        items,
		CreatedAt:    now,
	}

	s.mu.Lock()
	if s.sftpDrops == nil {
		s.sftpDrops = map[string]*frozenSFTPDrop{}
	}
	s.pruneExpiredDropsLocked(now)
	for len(s.sftpDrops) >= sftpMaxPendingDrops {
		var oldestID string
		var oldestAt time.Time
		for id, d := range s.sftpDrops {
			if oldestID == "" || d.batch.CreatedAt.Before(oldestAt) {
				oldestID = id
				oldestAt = d.batch.CreatedAt
			}
		}
		if oldestID == "" {
			break
		}
		delete(s.sftpDrops, oldestID)
	}
	s.sftpDrops[batch.DropID] = &frozenSFTPDrop{
		batch:     batch,
		expiresAt: now.Add(sftpDropTTL),
	}
	sink := s.dropSink
	s.mu.Unlock()

	if sink != nil {
		sink(batch)
	} else if app := application.Get(); app != nil {
		app.Event.Emit("wingsh:sftp:dropped", batch)
	}
	return batch, true
}

func (s *Service) pruneExpiredDropsLocked(now time.Time) {
	for id, d := range s.sftpDrops {
		if now.After(d.expiresAt) {
			delete(s.sftpDrops, id)
		}
	}
}

// SFTPCommitDrop enqueues uploads strictly against the frozen target captured
// at OS drop time, regardless of which host or directory is currently active.
func (s *Service) SFTPCommitDrop(dropID, conflictPolicy string) (protocol.SFTPDropCommitResult, error) {
	now := time.Now().UTC()
	s.mu.Lock()
	s.pruneExpiredDropsLocked(now)
	drop, ok := s.sftpDrops[dropID]
	if !ok {
		s.mu.Unlock()
		return protocol.SFTPDropCommitResult{}, protocol.Fail("NOT_FOUND", "拖放批次已过期或已处理")
	}
	delete(s.sftpDrops, dropID)
	s.mu.Unlock()

	b := drop.batch
	if err := s.core.ValidateSFTPDropTarget(b.HostID, b.ConnectionID, b.RemoteDir); err != nil {
		return protocol.SFTPDropCommitResult{}, err
	}

	res := protocol.SFTPDropCommitResult{
		Transfers: make([]protocol.SFTPTransferView, 0, len(b.Items)),
	}
	for _, item := range b.Items {
		if !item.Supported {
			continue
		}
		var (
			view protocol.SFTPTransferView
			err  error
		)
		if item.Kind == "dir" {
			view, err = s.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
				ConnectionID:   b.ConnectionID,
				LocalPath:      item.LocalPath,
				RemoteDir:      b.RemoteDir,
				ConflictPolicy: conflictPolicy,
			})
		} else {
			view, err = s.core.SFTPUpload(protocol.SFTPUploadParams{
				ConnectionID:   b.ConnectionID,
				LocalPath:      item.LocalPath,
				RemoteDir:      b.RemoteDir,
				ConflictPolicy: conflictPolicy,
			})
		}
		if err != nil {
			res.Errors = append(res.Errors, item.Name+": "+err.Error())
			continue
		}
		res.Transfers = append(res.Transfers, view)
	}
	return res, nil
}

func (s *Service) SFTPDismissDrop(dropID string) {
	s.mu.Lock()
	delete(s.sftpDrops, dropID)
	s.mu.Unlock()
}
