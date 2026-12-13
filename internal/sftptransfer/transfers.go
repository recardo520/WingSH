package sftptransfer

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"wingsh/internal/protocol"
)

func validSFTPConflictPolicy(policy string) (string, error) {
	switch strings.TrimSpace(policy) {
	case "", "ask":
		return "ask", nil
	case "overwrite", "skip", "rename":
		return strings.TrimSpace(policy), nil
	default:
		return "", protocol.Fail("INVALID_ARGUMENT", "不支持的冲突策略: "+policy)
	}
}

func (c *Manager) Upload(p protocol.SFTPUploadParams) (protocol.SFTPTransferView, error) {
	policy, err := validSFTPConflictPolicy(p.ConflictPolicy)
	if err != nil {
		return protocol.SFTPTransferView{}, err
	}
	localPath := p.LocalPath
	if localPath == "" || !filepath.IsAbs(localPath) {
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "本地上传路径须为绝对路径")
	}
	info, err := os.Lstat(localPath)
	if err != nil {
		if os.IsNotExist(err) {
			return protocol.SFTPTransferView{}, protocol.Fail("NOT_FOUND", "本地文件不存在")
		}
		return protocol.SFTPTransferView{}, err
	}
	if !info.Mode().IsRegular() {
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "单文件上传仅支持普通本地文件（不支持目录、符号链接或特殊文件）")
	}
	remoteDir := p.RemoteDir
	if !protocol.ValidSFTPPath(remoteDir) {
		return protocol.SFTPTransferView{}, protocol.Fail("REMOTE_PATH_INVALID", "远端目标目录路径无效")
	}
	fileName := p.RemoteName
	if fileName == "" {
		fileName = filepath.Base(localPath)
	}
	if !protocol.ValidSFTPName(fileName) {
		return protocol.SFTPTransferView{}, protocol.Fail("REMOTE_PATH_INVALID", "文件名包含非法字符")
	}
	remotePath := path.Join(remoteDir, fileName)
	if !protocol.ValidRemoteFile(remotePath) {
		return protocol.SFTPTransferView{}, protocol.Fail("REMOTE_PATH_INVALID", "远端目标文件路径无效")
	}

	now := time.Now().UTC()
	var created protocol.SFTPTransferView
	var events []protocol.SFTPTransferEvent

	c.mu.Lock()
	c.initSFTPLocked()
	_, _, h, err := c.validateSFTPConnectionLocked(p.ConnectionID)
	if err != nil {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, err
	}
	c.pruneSFTPTransfersLocked()
	tr := &sftpTransfer{
		initialPolicy: policy,
		policy:        policy,
		view: protocol.SFTPTransferView{
			ID:           protocol.ID("xfer"),
			HostID:       h.ID,
			ConnectionID: p.ConnectionID,
			Direction:    "upload",
			Scope:        "file",
			LocalPath:    localPath,
			RemotePath:   remotePath,
			FileName:     fileName,
			State:        "queued",
			TotalBytes:   info.Size(),
			CreatedAt:    now,
			UpdatedAt:    now,
		},
	}
	c.transfers[tr.view.ID] = tr
	c.transferOrder = append(c.transferOrder, tr.view.ID)
	events = append(events, c.bumpTransferLocked(tr))
	created = c.cloneTransferViewLocked(tr)
	events = append(events, c.ScheduleLocked()...)
	if cur, ok := c.transfers[tr.view.ID]; ok {
		created = c.cloneTransferViewLocked(cur)
	}
	sink := c.sink
	c.mu.Unlock()

	c.emitSFTPEvents(sink, events)
	return created, nil
}

func (c *Manager) Download(p protocol.SFTPDownloadParams) (protocol.SFTPTransferView, error) {
	policy, err := validSFTPConflictPolicy(p.ConflictPolicy)
	if err != nil {
		return protocol.SFTPTransferView{}, err
	}
	remotePath := p.RemotePath
	if !protocol.ValidRemoteFile(remotePath) {
		return protocol.SFTPTransferView{}, protocol.Fail("REMOTE_PATH_INVALID", "远端文件路径无效")
	}
	localPath := p.LocalPath
	if localPath == "" || !filepath.IsAbs(localPath) {
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "本地保存路径须为绝对路径")
	}
	localPath = filepath.Clean(localPath)
	baseName := filepath.Base(localPath)
	if err := validateLocalFileName(baseName); err != nil {
		return protocol.SFTPTransferView{}, err
	}
	parentInfo, err := os.Stat(filepath.Dir(localPath))
	if err != nil || !parentInfo.IsDir() {
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "本地保存目录不存在")
	}
	if linfo, err := os.Lstat(localPath); err == nil && linfo.IsDir() {
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "本地目标路径是目录")
	}

	now := time.Now().UTC()
	var created protocol.SFTPTransferView
	var events []protocol.SFTPTransferEvent

	c.mu.Lock()
	c.initSFTPLocked()
	_, _, h, err := c.validateSFTPConnectionLocked(p.ConnectionID)
	if err != nil {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, err
	}
	c.pruneSFTPTransfersLocked()
	tr := &sftpTransfer{
		initialPolicy: policy,
		policy:        policy,
		view: protocol.SFTPTransferView{
			ID:           protocol.ID("xfer"),
			HostID:       h.ID,
			ConnectionID: p.ConnectionID,
			Direction:    "download",
			Scope:        "file",
			LocalPath:    localPath,
			RemotePath:   remotePath,
			FileName:     baseName,
			State:        "queued",
			CreatedAt:    now,
			UpdatedAt:    now,
		},
	}
	c.transfers[tr.view.ID] = tr
	c.transferOrder = append(c.transferOrder, tr.view.ID)
	events = append(events, c.bumpTransferLocked(tr))
	created = c.cloneTransferViewLocked(tr)
	events = append(events, c.ScheduleLocked()...)
	if cur, ok := c.transfers[tr.view.ID]; ok {
		created = c.cloneTransferViewLocked(cur)
	}
	sink := c.sink
	c.mu.Unlock()

	c.emitSFTPEvents(sink, events)
	return created, nil
}

func (c *Manager) Transfers(hostID string) protocol.SFTPTransferSnapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	items := make([]protocol.SFTPTransferView, 0, len(c.transferOrder))
	for i := len(c.transferOrder) - 1; i >= 0; i-- {
		tr, ok := c.transfers[c.transferOrder[i]]
		if !ok {
			continue
		}
		if hostID != "" && tr.view.HostID != hostID {
			continue
		}
		items = append(items, c.cloneTransferViewLocked(tr))
	}
	return protocol.SFTPTransferSnapshot{Seq: c.seq, Items: items}
}

func (c *Manager) CancelTransfer(id string) (protocol.SFTPTransferView, error) {
	var out protocol.SFTPTransferView
	var events []protocol.SFTPTransferEvent
	var cancelFn context.CancelFunc

	c.mu.Lock()
	tr := c.transfers[id]
	if tr == nil {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, protocol.Fail("NOT_FOUND", "传输任务不存在")
	}
	switch tr.view.State {
	case "completed", "skipped", "failed", "canceled", "canceling":
		out = c.cloneTransferViewLocked(tr)
	case "queued", "awaiting_conflict":
		now := time.Now().UTC()
		tr.view.State = "canceled"
		tr.view.Conflict = nil
		tr.view.SpeedBPS = 0
		tr.view.EndedAt = &now
		events = append(events, c.bumpTransferLocked(tr))
		out = c.cloneTransferViewLocked(tr)
		events = append(events, c.ScheduleLocked()...)
	case "running":
		if tr.committing {
			out = c.cloneTransferViewLocked(tr)
			c.mu.Unlock()
			return out, protocol.Fail("RESOURCE_BUSY", "传输已进入最终提交阶段，无法取消")
		}
		tr.view.State = "canceling"
		tr.view.SpeedBPS = 0
		cancelFn = tr.cancel
		events = append(events, c.bumpTransferLocked(tr))
		out = c.cloneTransferViewLocked(tr)
	}
	sink := c.sink
	c.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	c.emitSFTPEvents(sink, events)
	return out, nil
}

func (c *Manager) ResolveConflict(p protocol.SFTPResolveConflictParams) (protocol.SFTPTransferView, error) {
	var out protocol.SFTPTransferView
	var events []protocol.SFTPTransferEvent

	c.mu.Lock()
	tr := c.transfers[p.TransferID]
	if tr == nil {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, protocol.Fail("NOT_FOUND", "传输任务不存在")
	}
	if tr.view.State != "awaiting_conflict" || tr.view.Conflict == nil {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "当前传输任务未处于冲突等待状态")
	}
	if p.Version != 0 && tr.view.Version != p.Version {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, protocol.Fail("FILE_CONFLICT", "冲突状态已变更，请刷新后重试")
	}
	kind := tr.view.Conflict.Kind
	switch p.Action {
	case "cancel":
		now := time.Now().UTC()
		tr.view.State = "canceled"
		tr.view.Conflict = nil
		tr.view.EndedAt = &now
		events = append(events, c.bumpTransferLocked(tr))
		out = c.cloneTransferViewLocked(tr)
	case "skip":
		if tr.view.Scope == "directory" && tr.dirState != nil {
			if _, _, _, err := c.validateSFTPConnectionLocked(tr.view.ConnectionID); err != nil {
				now := time.Now().UTC()
				tr.view.State = "failed"
				tr.view.Conflict = nil
				tr.view.Error = protocol.AsError(err)
				tr.view.EndedAt = &now
				events = append(events, c.bumpTransferLocked(tr))
				out = c.cloneTransferViewLocked(tr)
				sink := c.sink
				c.mu.Unlock()
				c.emitSFTPEvents(sink, events)
				return out, err
			}
			tr.dirState.nextFilePolicy = "skip"
			if p.ApplyToBatch {
				tr.dirState.batchPolicy = "skip"
			}
			tr.view.Conflict = nil
			tr.view.Error = nil
			tr.view.State = "queued"
			events = append(events, c.bumpTransferLocked(tr))
			events = append(events, c.ScheduleLocked()...)
			out = c.cloneTransferViewLocked(tr)
		} else {
			now := time.Now().UTC()
			tr.view.State = "skipped"
			tr.view.Conflict = nil
			tr.view.EndedAt = &now
			events = append(events, c.bumpTransferLocked(tr))
			out = c.cloneTransferViewLocked(tr)
		}
	case "overwrite":
		if kind == "non_atomic_overwrite" {
			c.mu.Unlock()
			return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "服务端不支持原子替换，须显式确认非原子覆盖")
		}
		if _, _, _, err := c.validateSFTPConnectionLocked(tr.view.ConnectionID); err != nil {
			now := time.Now().UTC()
			tr.view.State = "failed"
			tr.view.Conflict = nil
			tr.view.Error = protocol.AsError(err)
			tr.view.EndedAt = &now
			events = append(events, c.bumpTransferLocked(tr))
			out = c.cloneTransferViewLocked(tr)
			sink := c.sink
			c.mu.Unlock()
			c.emitSFTPEvents(sink, events)
			return out, err
		}
		if tr.view.Scope == "directory" && tr.dirState != nil {
			tr.dirState.nextFilePolicy = "overwrite"
			if p.ApplyToBatch {
				tr.dirState.batchPolicy = "overwrite"
			}
		} else {
			tr.policy = "overwrite"
			tr.view.TransferredBytes = 0
		}
		tr.view.Conflict = nil
		tr.view.Error = nil
		tr.view.State = "queued"
		events = append(events, c.bumpTransferLocked(tr))
		events = append(events, c.ScheduleLocked()...)
		out = c.cloneTransferViewLocked(tr)
	case "overwrite_non_atomic":
		if kind != "non_atomic_overwrite" {
			c.mu.Unlock()
			return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "当前冲突不要求非原子覆盖确认")
		}
		if _, _, _, err := c.validateSFTPConnectionLocked(tr.view.ConnectionID); err != nil {
			now := time.Now().UTC()
			tr.view.State = "failed"
			tr.view.Conflict = nil
			tr.view.Error = protocol.AsError(err)
			tr.view.EndedAt = &now
			events = append(events, c.bumpTransferLocked(tr))
			out = c.cloneTransferViewLocked(tr)
			sink := c.sink
			c.mu.Unlock()
			c.emitSFTPEvents(sink, events)
			return out, err
		}
		if tr.view.Scope == "directory" && tr.dirState != nil {
			tr.dirState.nextFilePolicy = "overwrite_non_atomic"
			if p.ApplyToBatch {
				tr.dirState.batchPolicy = "overwrite_non_atomic"
			}
		} else {
			tr.policy = "overwrite_non_atomic"
			tr.view.TransferredBytes = 0
		}
		tr.view.Conflict = nil
		tr.view.Error = nil
		tr.view.State = "queued"
		events = append(events, c.bumpTransferLocked(tr))
		events = append(events, c.ScheduleLocked()...)
		out = c.cloneTransferViewLocked(tr)
	case "rename":
		if kind != "exists" {
			c.mu.Unlock()
			return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "当前冲突不支持自动重命名")
		}
		if _, _, _, err := c.validateSFTPConnectionLocked(tr.view.ConnectionID); err != nil {
			now := time.Now().UTC()
			tr.view.State = "failed"
			tr.view.Conflict = nil
			tr.view.Error = protocol.AsError(err)
			tr.view.EndedAt = &now
			events = append(events, c.bumpTransferLocked(tr))
			out = c.cloneTransferViewLocked(tr)
			sink := c.sink
			c.mu.Unlock()
			c.emitSFTPEvents(sink, events)
			return out, err
		}
		if tr.view.Scope == "directory" && tr.dirState != nil {
			tr.dirState.nextFilePolicy = "rename"
			if p.ApplyToBatch {
				tr.dirState.batchPolicy = "rename"
			}
		} else {
			tr.policy = "rename"
			tr.view.TransferredBytes = 0
		}
		tr.view.Conflict = nil
		tr.view.Error = nil
		tr.view.State = "queued"
		events = append(events, c.bumpTransferLocked(tr))
		events = append(events, c.ScheduleLocked()...)
		out = c.cloneTransferViewLocked(tr)
	default:
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "未知冲突处理操作: "+p.Action)
	}
	sink := c.sink
	c.mu.Unlock()

	c.emitSFTPEvents(sink, events)
	return out, nil
}

func (c *Manager) RetryTransfer(id string) (protocol.SFTPTransferView, error) {
	var (
		scope          string
		direction      string
		localPath      string
		destParentDir  string
		destFolderName string
	)
	c.mu.Lock()
	tr := c.transfers[id]
	if tr == nil {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, protocol.Fail("NOT_FOUND", "传输任务不存在")
	}
	if tr.view.State != "failed" && tr.view.State != "canceled" {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "仅失败或已取消的传输支持重试")
	}
	if _, _, _, err := c.validateSFTPConnectionLocked(tr.view.ConnectionID); err != nil {
		c.mu.Unlock()
		return protocol.SFTPTransferView{}, err
	}
	scope = tr.view.Scope
	direction = tr.view.Direction
	localPath = tr.view.LocalPath
	destParentDir = tr.destParentDir
	destFolderName = tr.destFolderName
	c.mu.Unlock()

	var reopenedRoot *os.Root
	if scope == "directory" {
		var err error
		if direction == "upload" {
			reopenedRoot, err = openNoSymlinkRootDir(localPath)
			if err != nil {
				return protocol.SFTPTransferView{}, err
			}
		} else {
			parentDir := destParentDir
			folderName := destFolderName
			if parentDir == "" {
				parentDir = filepath.Dir(localPath)
			}
			if folderName == "" {
				folderName = filepath.Base(localPath)
			}
			reopenedRoot, err = openNoSymlinkRootDir(parentDir)
			if err != nil {
				return protocol.SFTPTransferView{}, err
			}
			if existing, lerr := reopenedRoot.Lstat(folderName); lerr == nil {
				if existing.Mode()&os.ModeSymlink != 0 || !existing.IsDir() {
					_ = reopenedRoot.Close()
					return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "本地目标路径已存在且不是真实目录")
				}
			} else if !os.IsNotExist(lerr) {
				_ = reopenedRoot.Close()
				return protocol.SFTPTransferView{}, lerr
			}
		}
	}

	var out protocol.SFTPTransferView
	var events []protocol.SFTPTransferEvent

	c.mu.Lock()
	tr = c.transfers[id]
	if tr == nil {
		c.mu.Unlock()
		if reopenedRoot != nil {
			_ = reopenedRoot.Close()
		}
		return protocol.SFTPTransferView{}, protocol.Fail("NOT_FOUND", "传输任务不存在")
	}
	if tr.view.State != "failed" && tr.view.State != "canceled" {
		c.mu.Unlock()
		if reopenedRoot != nil {
			_ = reopenedRoot.Close()
		}
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "仅失败或已取消的传输支持重试")
	}
	if _, _, _, err := c.validateSFTPConnectionLocked(tr.view.ConnectionID); err != nil {
		c.mu.Unlock()
		if reopenedRoot != nil {
			_ = reopenedRoot.Close()
		}
		return protocol.SFTPTransferView{}, err
	}
	tr.closePinnedRootsLocked()
	tr.pinnedRoot = reopenedRoot
	tr.policy = tr.initialPolicy
	tr.abortErr = nil
	tr.committing = false
	var retryDirState *sftpDirState
	if tr.view.Scope == "directory" && tr.view.Direction == "upload" && tr.dirState != nil && len(tr.dirState.pendingDirModes) > 0 {
		// Reset progress and scanning while retaining permission repairs owed
		// for directories created by this transfer.
		retryDirState = &sftpDirState{
			pendingDirModes: tr.dirState.pendingDirModes,
			batchPolicy:     tr.initialPolicy,
		}
	}
	tr.dirState = retryDirState
	tr.view.State = "queued"
	tr.view.CurrentFile = ""
	tr.view.TransferredBytes = 0
	tr.view.SpeedBPS = 0
	tr.view.TotalFiles = 0
	tr.view.CompletedFiles = 0
	tr.view.SkippedFiles = 0
	tr.view.FailedFiles = 0
	tr.view.SkippedEntries = nil
	tr.view.FailedEntries = nil
	tr.view.Error = nil
	tr.view.Conflict = nil
	tr.view.EndedAt = nil
	events = append(events, c.bumpTransferLocked(tr))
	events = append(events, c.ScheduleLocked()...)
	out = c.cloneTransferViewLocked(tr)
	sink := c.sink
	c.mu.Unlock()

	c.emitSFTPEvents(sink, events)
	return out, nil
}

func (c *Manager) ClearTransfers(hostID string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	kept := make([]string, 0, len(c.transferOrder))
	for _, id := range c.transferOrder {
		tr := c.transfers[id]
		if tr == nil {
			continue
		}
		if tr.view.Terminal() && (hostID == "" || tr.view.HostID == hostID) {
			delete(c.transfers, id)
			removed++
			continue
		}
		kept = append(kept, id)
	}
	c.transferOrder = kept
	if removed > 0 {
		c.seq++
	}
	return removed
}

func (c *Manager) pruneSFTPTransfersLocked() {
	for len(c.transfers) >= sftpMaxRetainedRecords {
		evicted := false
		for i, id := range c.transferOrder {
			tr := c.transfers[id]
			if tr != nil && tr.view.Terminal() {
				delete(c.transfers, id)
				c.transferOrder = append(c.transferOrder[:i], c.transferOrder[i+1:]...)
				evicted = true
				break
			}
		}
		if !evicted {
			return
		}
	}
}
