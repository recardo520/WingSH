package core

import (
	"context"
	"math"
	"sync"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

const uploadIdleTimeout = 120 * time.Second

type uploadSessionKey struct{}

// Returned only to FileUpload when admission needs an unlocked remote probe.
type uploadPreparation struct{ record store.UploadRecord }

// Progress advances only on completed I/O or a phase transition. Polling status
// cannot keep a stalled transfer alive. Cancellation closes its SSH sessions.
func uploadContext(parent context.Context, idle time.Duration) (context.Context, func(string, int64, int64), func()) {
	ctx, cancel := context.WithCancelCause(parent)
	var mu sync.Mutex
	var phase string
	var completed int64
	timer := time.AfterFunc(idle, func() {
		cancel(protocol.Fail("UPLOAD_STALLED", "上传连续 120 秒无进度，已停止；请查看文件提交状态"))
	})
	pulse := func(next string, n, total int64) {
		mu.Lock()
		defer mu.Unlock()
		if next != phase || n > completed {
			phase, completed = next, n
			timer.Reset(idle)
		}
	}
	return ctx, pulse, func() { mu.Lock(); defer mu.Unlock(); timer.Stop(); cancel(context.Canceled) }
}

func (c *Core) checkUploadAccess(r store.UploadRecord, gui bool) error {
	if err := c.fileScope(r.View.HostID, r.Params.WorkspaceID); err != nil {
		return err
	}
	if !gui && r.SessionHash != "" {
		session, err := c.db.WorkspaceSession(r.SessionHash)
		if err != nil {
			return err
		}
		if session.Revoked || session.TokenHash == "" || session.WorkspaceID != r.Params.WorkspaceID || session.Generation != r.GrantGeneration {
			return protocol.Fail("WORKSPACE_ACCESS_DENIED", "上传会话的项目授权已撤销或变化")
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.storageError != "" {
		return protocol.Fail("STORAGE_UNAVAILABLE", "核心或审计存储不可用")
	}
	if !gui && !c.allowed(r.View.HostID) {
		return protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
	}
	return nil
}

func (c *Core) fileUpload(ctx context.Context, method string, p protocol.UploadParams, caller string, gui bool, prepared *store.FileRecord) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if method == "file.upload.init" {
		_, host, err := c.fileConnection(p.FileParams, gui, workspaceAuthorization(ctx))
		if err != nil {
			return nil, err
		}
		if err = c.fileScope(host, p.WorkspaceID); err != nil {
			return nil, err
		}
		if p.IdempotencyKey == "" || len(p.IdempotencyKey) > 128 || p.TotalSize < 0 || p.TotalSize == math.MaxInt64 || !protocol.ValidSHA256(p.SHA256) || !protocol.ValidRemoteFile(p.Path) || p.Mode > 0777 || p.ExpectedSHA256 != "" && !protocol.ValidSHA256(p.ExpectedSHA256) {
			return nil, protocol.Fail("INVALID_ARGUMENT", "上传大小、SHA-256、路径、权限或幂等键无效")
		}
		p.FileParams.Binary = true
		p.FileParams.ConnectRequestID = ""
		session, _ := ctx.Value(uploadSessionKey{}).(string)
		var generation int64
		if auth := workspaceAuthorization(ctx); auth != nil {
			generation = auth.Generation
		}
		r, err := c.db.InitUpload(store.UploadRecord{SessionHash: session, GrantGeneration: generation, View: protocol.UploadView{ID: protocol.ID("upload"), HostID: host, TotalSize: p.TotalSize, SHA256: p.SHA256}, Params: p.FileParams, ExpiresAt: time.Now().UTC().Add(time.Hour)})
		if err == nil {
			err = c.checkUploadAccess(r, gui)
		}
		return r.View, err
	}
	r, err := c.db.Upload(p.UploadID)
	if err != nil {
		return nil, err
	}
	if err = c.checkUploadAccess(r, gui); err != nil {
		return nil, err
	}
	if err = c.fileScope(r.View.HostID, p.WorkspaceID); err != nil {
		return nil, err
	}
	if method == "file.upload.commit" {
		if r.CommittedJobID != "" {
			job, lookup := c.Job(ctx, protocol.ListParams{ID: r.CommittedJobID, WorkspaceID: p.WorkspaceID}, false, gui)
			if lookup != nil {
				return nil, lookup
			}
			if job.HostID != r.View.HostID {
				return nil, protocol.Fail("PERMISSION_DENIED", "上传回执与目标主机不匹配")
			}
			return job, nil
		}
		prior, lookup := c.db.ByKey(r.Params.IdempotencyKey)
		if lookup == nil {
			if prior.FileApply == nil || prior.FileApply.UploadID != r.View.ID {
				return nil, protocol.Fail("IDEMPOTENCY_CONFLICT", "上传幂等键已绑定其他任务")
			}
			if err = c.db.CompleteUpload(r, prior.ID); err != nil {
				return nil, err
			}
			return c.Job(ctx, protocol.ListParams{ID: prior.ID, WorkspaceID: p.WorkspaceID}, false, gui)
		}
		if !store.IsNotFound(lookup) {
			return nil, lookup
		}
	}
	if r.CommittedJobID != "" {
		if method == "file.upload.status" {
			return r.View, nil
		}
		return nil, protocol.Fail("RESOURCE_BUSY", "上传已绑定任务，请查看或取消原任务")
	}
	if len(r.RecordCipher) == 0 && time.Now().After(r.ExpiresAt) {
		return nil, protocol.Fail("NOT_FOUND", "上传已过期")
	}
	if p.ConnectionID != "" {
		r.Params.ConnectionID = p.ConnectionID
	}
	r.Params.ConnectRequestID = p.ConnectRequestID
	_, host, err := c.fileConnection(r.Params, gui, workspaceAuthorization(ctx))
	if err != nil {
		return nil, err
	}
	if host != r.View.HostID {
		return nil, protocol.Fail("PERMISSION_DENIED", "上传目标不匹配")
	}
	switch method {
	case "file.upload.chunk":
		r, err = c.db.AppendUpload(p.UploadID, p.Offset, p.Data)
		return r.View, err
	case "file.upload.status":
		return r.View, nil
	case "file.upload.abort":
		return struct{}{}, c.db.DeleteUpload(p.UploadID)
	case "file.upload.commit":
		if r.View.Received != r.View.TotalSize {
			return nil, protocol.Fail("INVALID_ARGUMENT", "上传未完成")
		}
		record, lookup := c.db.FileRecord(r.View.ID)
		if store.IsNotFound(lookup) {
			if prepared == nil {
				return uploadPreparation{record: r}, nil
			}
			record = *prepared
			if err = ctx.Err(); err != nil {
				return nil, err
			}
			if err = c.db.SaveFileRecord(record); err != nil {
				return nil, err
			}
		} else if lookup != nil {
			return nil, lookup
		}
		return c.startFileRecord(ctx, record, r.Params.ConnectionID, p.ConnectRequestID, caller, gui)
	}
	return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "未知上传操作")
}

func (c *Core) prepareUpload(ctx context.Context, r store.UploadRecord, gui bool) (store.FileRecord, error) {
	remote, host, err := c.fileConnection(r.Params, gui, workspaceAuthorization(ctx))
	if err != nil {
		return store.FileRecord{}, err
	}
	name, err := c.restoreFile(r.Params.Path, host, 2048, gui)
	if err != nil {
		return store.FileRecord{}, err
	}
	if c.secrets.protected(host, name) {
		return store.FileRecord{}, secretDenied()
	}
	bounded, pulse, closeMonitor := uploadContext(ctx, uploadIdleTimeout)
	defer closeMonitor()
	before, metadata, err := remote.UploadSnapshot(bounded, name, "checking_target", func(phase string, n, total int64) error { pulse(phase, n, total); return c.checkUploadAccess(r, gui) })
	if err != nil {
		if cause := context.Cause(bounded); cause != nil {
			err = cause
		}
		return store.FileRecord{}, err
	}
	if r.Params.ExpectedSHA256 != "" && r.Params.ExpectedSHA256 != before.SHA256 {
		return store.FileRecord{}, protocol.Fail("FILE_CONFLICT", "原文件哈希已变化")
	}
	mode := r.Params.Mode
	if before.Exists {
		if mode != 0 && mode != before.Mode {
			return store.FileRecord{}, protocol.Fail("INVALID_ARGUMENT", "已有文件必须保留原权限")
		}
		mode = before.Mode
	} else if mode == 0 {
		mode = 0600
	}
	submitted := r.Params
	submitted.ConnectionID, submitted.ConnectRequestID, submitted.WorkspaceID = "", "", ""
	digest, err := protocol.Digest(struct {
		Host   string
		Params protocol.FileParams
		Size   int64
		SHA256 string
	}{host, submitted, r.View.TotalSize, r.View.SHA256})
	if err != nil {
		return store.FileRecord{}, err
	}
	record := store.FileRecord{HostID: host, ConnectionID: r.Params.ConnectionID, Key: r.Params.IdempotencyKey, Submission: digest, CreatedAt: time.Now().UTC(), Spec: protocol.FileApply{UploadID: r.View.ID, ChangeID: r.View.ID, Path: name, BeforeSHA256: before.SHA256, AfterSHA256: r.View.SHA256, Size: r.View.TotalSize, Mode: mode, Binary: true, Metadata: metadata}}
	_, err = protocol.FileScript(record.Spec)
	return record, err
}

func uploadFailure(ctx context.Context, err error) error {
	if err != nil && context.Cause(ctx) != nil {
		return context.Cause(ctx)
	}
	return err
}

func (c *Core) releaseUploadPayload(id string) {
	if err := c.db.ReleaseUpload(id); err != nil {
		c.mu.Lock()
		c.pruneError = "上传暂存清理失败：" + err.Error()
		c.signal()
		c.mu.Unlock()
	}
}
