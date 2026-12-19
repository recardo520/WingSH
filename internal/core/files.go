package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"wingsh/internal/filepatch"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

// fileRuntime serializes controlled-file admission, upload staging and backup
// deletion. Its gate precedes host gates and Core.mu across every entry point.
type fileRuntime struct{ gate sync.Mutex }

func (c *Core) lockFileAdmission() func() {
	c.fileState.gate.Lock()
	return c.fileState.gate.Unlock
}

func (c *Core) FileUpload(ctx context.Context, method string, p protocol.UploadParams, caller string, gui bool) (any, error) {
	admit := func(prepared *store.FileRecord) (any, error) {
		c.fileState.gate.Lock()
		defer c.fileState.gate.Unlock()
		return c.fileUpload(ctx, method, p, caller, gui, prepared)
	}
	result, err := admit(nil)
	preparation, needsPrepare := result.(uploadPreparation)
	if err != nil || !needsPrepare {
		return result, err
	}
	// The remote snapshot is read-only and may be slow. Re-enter admission with
	// fresh upload/access/receipt checks before freezing any prepared metadata.
	record, err := c.prepareUpload(ctx, preparation.record, gui)
	if err != nil {
		return nil, err
	}
	return admit(&record)
}

func fileHash(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
func (c *Core) fileConnection(p protocol.FileParams, gui bool, authorization *store.WorkspaceSession) (*sshconn.Connection, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	lc := c.connectionState.connections[p.ConnectionID]
	if lc == nil || lc.conn == nil || lc.view.State != "ready" {
		return nil, "", protocol.Fail("CONNECTION_UNAVAILABLE", "文件操作需要 ready 连接")
	}
	host := lc.view.HostID
	if !gui && !c.allowed(host) {
		return nil, host, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
	}
	if c.closed || c.storageError != "" {
		return nil, host, protocol.Fail("STORAGE_UNAVAILABLE", "核心或审计存储不可用")
	}
	if !gui {
		if err := c.validateConnectRequestLocked(p.ConnectRequestID, host, authorization); err != nil {
			return nil, host, err
		}
	}
	h := c.hostState.hosts[host]
	if h.TrustedKey != lc.conn.Host.TrustedKey || h.JumpHostID != "" && c.hostState.hosts[h.JumpHostID].Fingerprint != lc.jumpFingerprint {
		return nil, host, protocol.Fail("CONNECTION_UNAVAILABLE", "连接信任已变化")
	}
	return lc.conn, host, nil
}
func (c *Core) fileScope(host, workspace string) error {
	if workspace == "" {
		return nil
	}
	ws, e := c.db.Workspace(workspace)
	if e != nil {
		return e
	}
	if !slices.Contains(ws.HostIDs, host) {
		return protocol.Fail("PERMISSION_DENIED", "文件目标不在当前授权项目；跨项目访问须在 WingSH 桌面授权")
	}
	return nil
}
func (c *Core) restoreFile(value, host string, limit int, gui bool) (string, error) {
	outcome, err := c.restoreFileOutcome(value, host, limit, gui)
	return outcome.Text, err
}
func (c *Core) restoreFileOutcome(value, host string, limit int, gui bool) (redact.RestoreOutcome, error) {
	if gui || !redact.HasPlaceholder(value) {
		return redact.RestoreOutcome{Text: value}, nil
	}
	state := c.snapshotPrivacy(host)
	return restorePrivateFile(state, value, host, limit)
}
func restorePrivateFile(state privacyState, value, host string, limit int) (redact.RestoreOutcome, error) {
	if !redact.HasPlaceholder(value) {
		return redact.RestoreOutcome{Text: value}, nil
	}
	if !state.config.Enabled() {
		return redact.RestoreOutcome{}, redact.Denied(redact.DenyUnprotected, protocol.Fail("PERMISSION_DENIED", "当前目标未受隐私保护，不能引用敏感代号"))
	}
	return state.engine.Map.RestoreWithReport(value, host, limit, state.config, false)
}
func (c *Core) FileRead(ctx context.Context, p protocol.FileParams, gui bool) (protocol.FilePage, error) {
	ctx, releaseAliases := privacyAliasContext(ctx)
	defer releaseAliases()
	generation := c.privacyState.privacyStats.token()
	var page protocol.FilePage
	remote, host, e := c.fileConnection(p, gui, workspaceAuthorization(ctx))
	if e != nil {
		return page, e
	}
	if e = c.fileScope(host, p.WorkspaceID); e != nil {
		return page, e
	}
	name, e := c.restoreFile(p.Path, host, 2048, gui)
	if e != nil {
		if !gui {
			c.commitPrivacyDenial(generation, host, "file_read", e)
		}
		return page, e
	}
	if c.secrets.protected(host, name) || !gui && p.Binary && c.secrets.filter(host) != nil {
		return page, secretDenied()
	}
	state := c.requestPrivacy(ctx, host)
	if !gui && p.Binary && state.config.Enabled() {
		return page, protocol.Fail("PERMISSION_DENIED", "隐私保护主机禁止向 AI 下载二进制原始内容")
	}
	var data sshconn.FileSnapshot
	if p.Binary {
		data, e = remote.ReadFilePage(ctx, name, p.ExpectedSHA256, p.After)
	} else {
		data, e = remote.ReadTextFile(ctx, name)
	}
	if e != nil {
		return page, e
	}
	if !data.Exists {
		return page, protocol.Fail("NOT_FOUND", "远端文件不存在")
	}
	if p.ExpectedSHA256 != "" && data.SHA256 != p.ExpectedSHA256 {
		return page, protocol.Fail("FILE_CONFLICT", "文件已变化，请从头读取")
	}
	page = protocol.FilePage{HostID: host, Path: name, SHA256: data.SHA256, Size: int64(len(data.Data)), Mode: data.Mode, PrivacyRevision: state.config.Revision, PrivacyEpoch: state.epoch}
	if !p.Binary {
		if len(data.Data) > protocol.MaxTextFileBytes || !utf8.Valid(data.Data) || strings.ContainsRune(string(data.Data), 0) {
			return page, protocol.Fail("INVALID_ARGUMENT", "文本读取只支持 256 KiB 内的 UTF-8 文件；二进制请显式使用 --binary")
		}
		if p.After != 0 {
			return page, protocol.Fail("INVALID_ARGUMENT", "文本文件不使用分片偏移")
		}
		page.Text = c.secrets.filter(host).Mask(string(data.Data))
		if page.Text != string(data.Data) {
			return protocol.FilePage{}, secretDenied()
		}
		if !gui && state.config.Enabled() {
			var report redact.RedactReport
			engine := state.engine.WithReport(&report)
			page.Text, e = engine.FilterFile(ctx, page.Text)
			if e != nil {
				return protocol.FilePage{}, e
			}
			page.Path, e = engine.Filter(ctx, name)
			if e != nil {
				return protocol.FilePage{}, e
			}
			page.Redacted = true
			page.ModelPartial = report.ModelPartial
			c.stagePrivacy(ctx, privacyDelivery{host: host, channel: "file_read", id: name, revision: state.config.Revision, epoch: state.epoch, report: report, contextText: "path=" + page.Path + "\n" + page.Text, contextSource: page.Path})
		}
		return c.fileReadResult(page, state, host, p, gui)
	}
	if p.After < 0 || p.After > int64(len(data.Data)) {
		return page, protocol.Fail("INVALID_ARGUMENT", "文件读取偏移越界")
	}
	end := min(int64(len(data.Data)), p.After+(128<<10))
	page.Data = data.Data[p.After:end]
	page.NextAfter = end
	page.HasMore = end < int64(len(data.Data))
	return c.fileReadResult(page, state, host, p, gui)
}

func (c *Core) fileReadResult(page protocol.FilePage, state privacyState, host string, p protocol.FileParams, gui bool) (protocol.FilePage, error) {
	if e := c.fileScope(host, p.WorkspaceID); e != nil {
		return protocol.FilePage{}, e
	}
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !gui && !c.allowed(host) {
		return protocol.FilePage{}, protocol.Fail("PERMISSION_DENIED", "读取期间主机权限已收回")
	}
	if c.closed {
		return protocol.FilePage{}, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	if !gui && (state.config.Revision != c.privacyState.privacy.Revision || state.epoch != c.privacyState.privacyEpoch || state.config.Enabled() != c.privacyEffective(host)) {
		return protocol.FilePage{}, protocol.Fail("REDACTION_CONFIG_CHANGED", "读取期间隐私配置已变化，请重读")
	}
	return page, nil
}
func (c *Core) normalizeFileStart(p *protocol.StartParams) error {
	if p.FileApply == nil {
		return nil
	}
	r, e := c.db.FileRecord(p.FileApply.ChangeID)
	if e != nil {
		return e
	}
	canonical, e := protocol.FileScript(r.Spec)
	if e != nil {
		return e
	}
	given, e := protocol.FileScript(*p.FileApply)
	if e != nil {
		return e
	}
	if given != canonical || p.IdempotencyKey != r.Key || p.Inspection != nil || p.Mode != "" && p.Mode != "exec" || p.Script != "" && p.Script != canonical || len(p.Env) != 0 || p.Cwd != "" || p.Interpreter != "" && p.Interpreter != "/bin/sh" {
		return protocol.Fail("INVALID_ARGUMENT", "文件任务仅接受已冻结的变更，不能混入脚本或环境")
	}
	p.FileApply = &r.Spec
	p.Script = canonical
	p.Interpreter = "/bin/sh"
	p.RunTimeoutMS = 30000
	if r.Spec.UploadID != "" {
		p.RunTimeoutMS = int64(uploadIdleTimeout / time.Millisecond)
	}
	return nil
}
func (c *Core) fileStart(ctx context.Context, r store.FileRecord, connection, requestID, caller string, gui bool, expected ...privacyState) (protocol.Job, error) {
	name := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, "文件变更 · "+path.Base(r.Spec.Path)))
	if len(name) > 100 {
		name = append(name[:99], '…')
	}
	workspace := ""
	if r.Spec.ProjectSecret {
		auth := workspaceAuthorization(ctx)
		if auth == nil {
			return protocol.Job{}, secretDenied()
		}
		workspace = auth.WorkspaceID
		name = []rune("项目保险库 · 受控写入")
	}
	if r.Spec.UploadID != "" {
		up, err := c.db.Upload(r.Spec.UploadID)
		if err != nil {
			return protocol.Job{}, err
		}
		workspace = up.Params.WorkspaceID
	}
	return c.startWithFileConsent(protocol.StartParams{WorkspaceID: workspace, ConnectionID: connection, ConnectRequestID: requestID, IdempotencyKey: r.Key, Name: string(name), FileApply: &r.Spec}, caller, gui, workspaceAuthorization(ctx), expected...)
}
func (c *Core) FileCreate(ctx context.Context, p protocol.FileParams, caller string, gui bool) (protocol.Job, error) {
	c.fileState.gate.Lock()
	defer c.fileState.gate.Unlock()
	return c.fileCreate(ctx, p, caller, gui)
}
func (c *Core) fileCreate(ctx context.Context, p protocol.FileParams, caller string, gui bool) (out protocol.Job, failure error) {
	generation := c.privacyState.privacyStats.token()
	denialHost := ""
	defer func() {
		if !gui {
			c.commitPrivacyDenial(generation, denialHost, "file_write", failure)
		}
	}()
	if err := ctx.Err(); err != nil {
		return protocol.Job{}, err
	}
	if job, found, err := c.existingFileJob(ctx, p, gui, false); found || err != nil {
		return job, err
	}
	var restoredTokens []string
	var privacy privacyState
	var aliasUse *redact.AliasUse
	restore := func(value, host string, limit int) (string, error) {
		if gui {
			return value, nil
		}
		aliasUse.Pin(value)
		outcome, e := restorePrivateFile(privacy, value, host, limit)
		if e == nil {
			restoredTokens = append(restoredTokens, outcome.Aliases...)
		}
		return outcome.Text, e
	}
	if len(p.IdempotencyKey) < 1 || len(p.IdempotencyKey) > 128 {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "文件变更须有 1–128 字节幂等键")
	}
	remote, host, e := c.fileConnection(p, gui, workspaceAuthorization(ctx))
	if e != nil {
		return protocol.Job{}, e
	}
	denialHost = host
	privacy = c.snapshotPrivacy(host)
	aliasUse = privacy.engine.Map.BeginUse()
	defer aliasUse.Close()
	if e = c.fileScope(host, p.WorkspaceID); e != nil {
		return protocol.Job{}, e
	}
	submitted := p
	submitted.ConnectRequestID = ""
	submitted.ConnectionID = ""
	submitted.WorkspaceID = ""
	digest, e := protocol.Digest(struct {
		Host       string
		Params     protocol.FileParams
		ContentSHA string
	}{host, submitted, fileHash(nil)})
	if e != nil {
		return protocol.Job{}, e
	}
	prior, e := c.db.FileRecordByKey(p.IdempotencyKey)
	if e == nil {
		if prior.HostID != host || prior.Submission != digest {
			return protocol.Job{}, protocol.Fail("IDEMPOTENCY_CONFLICT", "幂等键已绑定其他文件变更")
		}
		return c.fileStart(ctx, prior, p.ConnectionID, p.ConnectRequestID, caller, gui)
	}
	if !store.IsNotFound(e) {
		return protocol.Job{}, e
	}
	if p.Binary {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "二进制变更必须使用分块上传")
	}
	if p.Patch != "" && p.Text != "" {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "补丁和完整内容互斥")
	}
	name, e := restore(p.Path, host, 2048)
	if e != nil {
		return protocol.Job{}, e
	}
	if c.secrets.protected(host, name) {
		return protocol.Job{}, secretDenied()
	}
	before, metadata, e := remote.ReadEditableFile(ctx, name)
	if e != nil {
		return protocol.Job{}, e
	}
	if f := c.secrets.filter(host); f != nil && f.Mask(string(before.Data)) != string(before.Data) {
		return protocol.Job{}, secretDenied()
	}
	if p.ExpectedSHA256 != "" && before.SHA256 != p.ExpectedSHA256 {
		return protocol.Job{}, protocol.Fail("FILE_CONFLICT", "原文件哈希已变化")
	}
	if len(before.Data) > protocol.MaxTextFileBytes || !utf8.Valid(before.Data) {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "原文件不是 256 KiB 内的 UTF-8 文本")
	}
	text := p.Text
	if p.Patch != "" {
		patch, e := restore(p.Patch, host, protocol.MaxTextFileBytes)
		if e != nil {
			return protocol.Job{}, e
		}
		text, e = filepatch.Apply(string(before.Data), patch)
		if e != nil {
			return protocol.Job{}, protocol.Fail("FILE_CONFLICT", e.Error())
		}
	} else {
		text, e = restore(text, host, protocol.MaxTextFileBytes)
		if e != nil {
			return protocol.Job{}, e
		}
	}
	if len(text) > protocol.MaxTextFileBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "候选文本必须为 256 KiB 内的 UTF-8")
	}
	if c.secrets.filter(host).Mask(text) != text {
		return protocol.Job{}, secretDenied()
	}
	content := []byte(text)
	mode := p.Mode
	if before.Exists {
		if mode != 0 && mode != before.Mode {
			return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "已有文件必须保留原权限")
		}
		mode = before.Mode
	} else if mode == 0 {
		mode = 0600
	}
	r := store.FileRecord{HostID: host, ConnectionID: p.ConnectionID, Key: p.IdempotencyKey, Submission: digest, Before: before.Data, Candidate: content, CreatedAt: time.Now().UTC(), Spec: protocol.FileApply{Metadata: metadata, ChangeID: protocol.ID("change"), Path: name, BeforeSHA256: before.SHA256, AfterSHA256: fileHash(content), Size: int64(len(content)), Mode: mode, Binary: p.Binary}}
	if _, e = protocol.FileScript(r.Spec); e != nil {
		return protocol.Job{}, e
	}
	if e = ctx.Err(); e != nil {
		return protocol.Job{}, e
	}
	if e = c.db.SaveFileRecord(r); e != nil {
		return protocol.Job{}, e
	}
	var expected []privacyState
	if len(restoredTokens) > 0 {
		expected = append(expected, privacy)
	}
	j, e := c.startFileRecord(ctx, r, p.ConnectionID, p.ConnectRequestID, caller, gui, expected...)
	if e == nil && !j.Reused && !gui {
		c.commitPrivacyRestore(generation, host, "file_write", restoredTokens, privacy.engine.Map)
	}
	return j, e
}
func (c *Core) FileRollback(ctx context.Context, p protocol.FileParams, caller string, gui bool) (protocol.Job, error) {
	c.fileState.gate.Lock()
	defer c.fileState.gate.Unlock()
	if err := ctx.Err(); err != nil {
		return protocol.Job{}, err
	}
	if job, found, err := c.existingFileJob(ctx, p, gui, true); found || err != nil {
		return job, err
	}
	remote, host, e := c.fileConnection(p, gui, workspaceAuthorization(ctx))
	if e != nil {
		return protocol.Job{}, e
	}
	if e = c.fileScope(host, p.WorkspaceID); e != nil {
		return protocol.Job{}, e
	}
	original, e := c.db.FileRecord(p.ID)
	if e != nil {
		return protocol.Job{}, e
	}
	if original.Spec.ProjectSecret || c.secrets.protected(host, original.Spec.Path) {
		return protocol.Job{}, secretDenied()
	}
	if original.Spec.UploadID != "" {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "普通上传不提供配置备份回滚")
	}
	if host != original.HostID {
		return protocol.Job{}, protocol.Fail("PERMISSION_DENIED", "备份不属于当前主机")
	}
	if p.IdempotencyKey == "" || len(p.IdempotencyKey) > 128 {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "回滚须携带幂等键")
	}
	digest, _ := protocol.Digest(struct{ Original, Host string }{p.ID, host})
	prior, e := c.db.FileRecordByKey(p.IdempotencyKey)
	if e == nil {
		if prior.HostID != host || prior.Submission != digest {
			return protocol.Job{}, protocol.Fail("IDEMPOTENCY_CONFLICT", "幂等键已使用")
		}
		return c.fileStart(ctx, prior, p.ConnectionID, p.ConnectRequestID, caller, gui)
	}
	if !store.IsNotFound(e) {
		return protocol.Job{}, e
	}
	if e = c.db.CheckFileRollback(original.Spec); e != nil {
		return protocol.Job{}, e
	}
	current, metadata, e := remote.ReadEditableFile(ctx, original.Spec.Path)
	if e != nil {
		return protocol.Job{}, e
	}
	if f := c.secrets.filter(host); f != nil && (f.Mask(string(current.Data)) != string(current.Data) || f.Mask(string(original.Before)) != string(original.Before)) {
		return protocol.Job{}, secretDenied()
	}
	if !current.Exists || current.SHA256 != original.Spec.AfterSHA256 {
		return protocol.Job{}, protocol.Fail("FILE_CONFLICT", "当前文件不匹配该变更的写后哈希，拒绝覆盖后续修改")
	}
	spec := protocol.FileApply{Metadata: metadata, ChangeID: protocol.ID("change"), Path: original.Spec.Path, BeforeSHA256: current.SHA256, Mode: current.Mode, Binary: original.Spec.Binary}
	if original.Spec.BeforeSHA256 == "" {
		spec.Delete = true
	} else {
		spec.AfterSHA256 = fileHash(original.Before)
		spec.Size = int64(len(original.Before))
	}
	r := store.FileRecord{HostID: host, ConnectionID: p.ConnectionID, Key: p.IdempotencyKey, Submission: digest, Spec: spec, Before: current.Data, Candidate: original.Before, CreatedAt: time.Now().UTC()}
	if e = ctx.Err(); e != nil {
		return protocol.Job{}, e
	}
	if e = c.db.SaveFileRecord(r); e != nil {
		return protocol.Job{}, e
	}
	return c.startFileRecord(ctx, r, p.ConnectionID, p.ConnectRequestID, caller, gui)
}

// Start may fail after its durable insert (for example, audit failure). Only
// remove a newly prepared backup when the job is provably absent.
func (c *Core) startFileRecord(ctx context.Context, r store.FileRecord, connection, requestID, caller string, gui bool, expected ...privacyState) (protocol.Job, error) {
	j, e := c.fileStart(ctx, r, connection, requestID, caller, gui, expected...)
	if e == nil {
		return j, nil
	}
	prior, lookup := c.db.ByKey(r.Key)
	if store.IsNotFound(lookup) || lookup == nil && (prior.FileApply == nil || prior.FileApply.ChangeID != r.Spec.ChangeID) {
		e = errors.Join(e, c.db.DeleteFileBackup(r.Spec.ChangeID))
	} else if lookup != nil {
		e = errors.Join(e, lookup)
	}
	return j, e
}

func desktopFileTask(t *task) bool {
	return t.execution.DesktopFile && t.execution.FileApply != nil && t.job.FileApply != nil
}
func (c *Core) DeleteFileBackup(id string) error {
	c.fileState.gate.Lock()
	defer c.fileState.gate.Unlock()
	r, e := c.db.FileRecord(id)
	if e != nil {
		return e
	}
	c.mu.Lock()
	for _, t := range c.jobState.tasks {
		if t.job.FileApply != nil && t.job.FileApply.ChangeID == id && t.job.Unresolved() {
			c.mu.Unlock()
			return protocol.Fail("RESOURCE_BUSY", "未决文件任务仍需此备份")
		}
	}
	c.mu.Unlock()
	if unresolved, e := c.db.HostHasUnresolvedJobs(r.HostID); e != nil {
		return e
	} else if unresolved {
		return protocol.Fail("RESOURCE_BUSY", "该主机仍有未决任务，暂不可清理文件备份")
	}
	return c.db.DeleteFileBackup(id)
}

func (c *Core) FileBackups(q store.FileBackupQuery) (store.FileBackupPage, error) {
	return c.db.FileBackups(q)
}

func (c *Core) FileBackupUsage() (store.FileBackupUsage, error) { return c.db.FileBackupUsage() }

// Accepted changes are recoverable without a ready transport. Checking the
// original frozen submission still prevents reusing a key for different bytes.
func (c *Core) existingFileJob(ctx context.Context, p protocol.FileParams, gui, rollback bool) (protocol.Job, bool, error) {
	if p.IdempotencyKey == "" {
		return protocol.Job{}, false, nil
	}
	record, err := c.db.FileRecordByKey(p.IdempotencyKey)
	if store.IsNotFound(err) {
		return protocol.Job{}, false, nil
	}
	if err != nil {
		return protocol.Job{}, false, err
	}
	c.mu.Lock()
	allowed := gui || c.allowed(record.HostID)
	lc := c.connectionState.connections[p.ConnectionID]
	mismatch := lc != nil && lc.view.HostID != record.HostID
	c.mu.Unlock()
	if !allowed || mismatch {
		return protocol.Job{}, false, protocol.Fail("PERMISSION_DENIED", "文件任务不可从当前主机或权限访问")
	}
	if err = c.fileScope(record.HostID, p.WorkspaceID); err != nil {
		return protocol.Job{}, false, err
	}
	job, err := c.db.ByKey(p.IdempotencyKey)
	if store.IsNotFound(err) {
		return protocol.Job{}, false, nil
	}
	if err != nil {
		return protocol.Job{}, false, err
	}
	var digest string
	if rollback {
		digest, err = protocol.Digest(struct{ Original, Host string }{p.ID, record.HostID})
	} else {
		submitted := p
		submitted.ConnectionID = ""
		submitted.ConnectRequestID = ""
		submitted.WorkspaceID = ""
		digest, err = protocol.Digest(struct {
			Host       string
			Params     protocol.FileParams
			ContentSHA string
		}{record.HostID, submitted, fileHash(nil)})
	}
	if err != nil {
		return protocol.Job{}, false, err
	}
	if digest != record.Submission {
		return protocol.Job{}, false, protocol.Fail("IDEMPOTENCY_CONFLICT", "幂等键已用于不同文件内容")
	}
	if job.Purged {
		return protocol.Job{}, false, protocol.Fail("JOB_PURGED", "任务已清理；请勿更换幂等键重放")
	}
	job, err = c.Job(ctx, protocol.ListParams{ID: job.ID, WorkspaceID: p.WorkspaceID}, false, gui)
	job.Reused = true
	return job, true, err
}

func (c *Core) FileBackupIDs(q store.FileBackupQuery) ([]string, error) { return c.db.FileBackupIDs(q) }
