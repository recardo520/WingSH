package core

import (
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var callerName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func normalize(p *protocol.StartParams) error {
	return normalizeStart(p, false)
}

func normalizeStart(p *protocol.StartParams, allowCwdAlias bool) error {
	name, err := protocol.NormalizeJobName(p.Name)
	if err != nil {
		return err
	}
	p.Name = name
	if p.Mode == "" {
		p.Mode = "exec"
	}
	if p.Mode != "exec" {
		return protocol.Fail("CAPABILITY_UNSUPPORTED", "仅支持标准 SSH exec 执行模式")
	}
	if p.IdempotencyKey == "" || len(p.IdempotencyKey) > 128 || strings.ContainsAny(p.IdempotencyKey, "\x00\r\n") {
		return protocol.Fail("INVALID_ARGUMENT", "必须提供 1–128 字节的幂等键")
	}
	if len(p.Script) == 0 || len(p.Script) > protocol.MaxScriptBytes || !utf8.ValidString(p.Script) || strings.ContainsRune(p.Script, 0) {
		return protocol.Fail("INVALID_ARGUMENT", "脚本必须为有效 UTF-8，非空且不超过 4 MiB，不含 NUL")
	}

	if p.Interpreter == "" {
		p.Interpreter = "/bin/sh"
	}
	if !path.IsAbs(p.Interpreter) || strings.ContainsAny(p.Interpreter, "\x00\r\n") {
		return protocol.Fail("INVALID_ARGUMENT", "解释器必须为绝对路径")
	}
	if _, err := protocol.ExecInterpreterArgs(p.Interpreter); err != nil {
		return err
	}
	// An opaque whole-path alias is not itself absolute. Admission still checks
	// its size/encoding here, then validates the real path after authorized
	// restoration. Plain relative paths and invalid restored paths stay rejected.
	if p.Cwd != "" && (len(p.Cwd) > 64<<10 || !utf8.ValidString(p.Cwd) || strings.ContainsAny(p.Cwd, "\x00\r\n") || !path.IsAbs(p.Cwd) && !(allowCwdAlias && redact.HasAlias(p.Cwd))) {
		return protocol.Fail("INVALID_ARGUMENT", "cwd 必须为有效 UTF-8 的远端绝对路径，最多 64 KiB，且不含 NUL 或换行")
	}
	if p.RunTimeoutMS == 0 {
		p.RunTimeoutMS = 600000
	}
	if p.RunTimeoutMS < 1 || p.RunTimeoutMS > 86400000 {
		return protocol.Fail("INVALID_ARGUMENT", "运行超时范围为 1ms–24h")
	}
	envSize := 0
	for k, v := range p.Env {
		if !envName.MatchString(k) || strings.ContainsRune(v, 0) {
			return protocol.Fail("INVALID_ARGUMENT", "环境名称或值无效")
		}
		envSize += len(k) + len(v) + 1
	}
	if envSize > 64<<10 {
		return protocol.Fail("INVALID_ARGUMENT", "环境覆盖超过 64 KiB")
	}
	return nil
}

func submission(host string, p protocol.StartParams) (string, error) {
	// Labels do not change the submitted execution or rename an existing job.
	p.Name = ""
	p.WorkspaceID = ""
	p.ConnectionID = ""
	p.ConnectRequestID = ""
	p.IdempotencyKey = ""
	return protocol.Digest(struct {
		Host    string
		Request protocol.StartParams
	}{host, p})
}

func executionDigest(h protocol.Host, x protocol.Execution, script string) (string, error) {
	// Connection convenience and read-only credential presentation grant no execution authority.
	h.CredentialStatus, h.CredentialKind, h.AllowAIAutoConnect = "", "", false
	x.Digest = ""
	return protocol.Digest(struct {
		Host       protocol.Host
		TrustedKey string
		Execution  protocol.Execution
		Script     string
	}{h, h.TrustedKey, x, script})
}

func (c *Core) Start(p protocol.StartParams, caller string) (protocol.Job, error) {
	return c.startAuthorized(p, caller, nil)
}

func (c *Core) startAuthorized(p protocol.StartParams, caller string, auth *store.WorkspaceSession) (protocol.Job, error) {
	if p.FileApply != nil {
		c.fileState.gate.Lock()
		defer c.fileState.gate.Unlock()
	}
	return c.startWithFileConsent(p, caller, false, auth)
}

func (c *Core) start(p protocol.StartParams, caller string, expected ...privacyState) (out protocol.Job, failure error) {
	return c.startWithFileConsent(p, caller, false, nil, expected...)
}

func (c *Core) startWithFileConsent(p protocol.StartParams, caller string, desktopFile bool, auth *store.WorkspaceSession, expected ...privacyState) (out protocol.Job, failure error) {
	scope, scopeErr := c.workspaceHostSet(p.WorkspaceID)
	if scopeErr != nil {
		return protocol.Job{}, scopeErr
	}
	checkScope := func(host string) error {
		if scope != nil && !scope[host] {
			return protocol.Fail("WORKSPACE_ACCESS_DENIED", "任务目标不在此 AI 会话获授权的项目内")
		}
		return nil
	}
	if desktopFile && (p.FileApply == nil || caller != "desktop") {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "桌面直接提交仅支持已冻结的文件变更")
	}
	generation := c.privacyState.privacyStats.token()
	denialHost := ""
	defer func() { c.commitPrivacyDenial(generation, denialHost, "job_start", failure) }()
	var restoredTokens []string
	if p.PrivilegedFile != nil {
		if p.CredentialUse != nil || p.Sudo != nil || p.FileApply != nil || p.Inspection != nil || p.Script != "" || p.Cwd != "" || p.Interpreter != "" || len(p.Env) != 0 || p.ProvisionPurpose != "" || p.Mode != "sudo_file" {
			return protocol.Job{}, secretDenied()
		}
		if err := p.PrivilegedFile.ValidatePrivilege(); err != nil {
			return protocol.Job{}, err
		}
		if p.SudoSecret != p.PrivilegedFile.SudoSecret || p.SudoEnvironment != p.PrivilegedFile.SudoEnvironment {
			return protocol.Job{}, secretDenied()
		}
		p.Script = p.PrivilegedFile.PrivilegedDisplay()
	}
	if p.CredentialUse != nil {
		if auth == nil || p.Sudo != nil || p.SudoSecret != "" || p.SudoEnvironment != "" || p.ProvisionPurpose != "" || p.FileApply != nil || p.Inspection != nil || p.Script != "" || p.Cwd != "" || len(p.Env) != 0 || p.Interpreter != "" || p.Mode != "" && p.Mode != "exec" {
			return protocol.Job{}, secretDenied()
		}
		if err := p.CredentialUse.Validate(); err != nil {
			return protocol.Job{}, err
		}
		p.Script, p.Name = p.CredentialUse.Display(), p.CredentialUse.Kind+" · Desktop authentication"
		if redact.HasPlaceholder(p.Script) {
			return protocol.Job{}, secretDenied()
		}
	}
	if p.Sudo != nil || p.SudoSecret != "" || p.SudoEnvironment != "" || p.ProvisionPurpose != "" || p.Mode == "sudo" {
		if p.Sudo == nil && p.PrivilegedFile == nil || p.Sudo != nil && p.Script != "" {
			return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "sudo 必须提供结构化执行参数，不能同时提交普通脚本")
		}
		if p.Mode != "sudo" && p.Mode != "sudo_file" || p.Mode == "sudo_file" && p.PrivilegedFile == nil || p.ProvisionPurpose != "" && !protocol.ValidSecretDefinition(p.SudoEnvironment, p.SudoSecret, "password", p.ProvisionPurpose) {
			return protocol.Job{}, secretDenied()
		}
		p.Mode = "exec"
		if auth == nil || p.FileApply != nil || p.Inspection != nil || p.Interpreter != "" || p.Cwd != "" || len(p.Env) != 0 || redact.HasPlaceholder(p.Script) {
			return protocol.Job{}, secretDenied()
		}
		if p.Sudo != nil {
			if err := p.Sudo.Validate(); err != nil {
				return protocol.Job{}, err
			}
			if redact.HasPlaceholder(p.Sudo.Display()) {
				return protocol.Job{}, secretDenied()
			}
			p.Script = p.Sudo.Script
			if len(p.Sudo.Argv) > 0 {
				p.Script = strings.Join(p.Sudo.Argv, " ")
			}
		}
		if err := protocol.ValidateSudo(p.SudoEnvironment, p.SudoSecret, p.Script); err != nil {
			return protocol.Job{}, err
		}
		p.Name = "sudo · " + p.SudoSecret
	}
	if err := c.normalizeFileStart(&p); err != nil {
		return protocol.Job{}, err
	}
	if err := normalizeInspectionStart(&p); err != nil {
		return protocol.Job{}, err
	}
	validated := p
	if err := normalizeStart(&validated, true); err != nil {
		return protocol.Job{}, err
	}
	p.Name = validated.Name
	if p.Mode != "" {
		p = validated
	}
	fileHost := ""
	if p.FileApply != nil {
		r, e := c.db.FileRecord(p.FileApply.ChangeID)
		if e != nil {
			return protocol.Job{}, e
		}
		if err := checkScope(r.HostID); err != nil {
			return protocol.Job{}, err
		}
		fileHost = r.HostID
	}
	keyGate := c.submissionGate(p.IdempotencyKey)
	keyGate.Lock()
	defer keyGate.Unlock()
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return protocol.Job{}, protocol.Fail("STORAGE_UNAVAILABLE", "任务受理已停止，请检查应用和审计存储状态")
	}
	c.workers.Add(1)
	defer c.workers.Done()
	var notify func()
	defer func() {
		if notify != nil {
			c.workers.Go(notify)
		}
	}()
	c.mu.Unlock()
	prior, err := c.db.ByKey(p.IdempotencyKey)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return protocol.Job{}, protocol.Fail("STORAGE_UNAVAILABLE", "任务受理已停止，请检查应用和审计存储状态")
	}
	if err == nil {
		if err := checkScope(prior.HostID); err != nil {
			return protocol.Job{}, err
		}
		if !desktopFile && !c.allowed(prior.HostID) {
			return prior, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
		}
		host := prior.HostID
		if lc := c.connectionState.connections[p.ConnectionID]; lc != nil {
			host = lc.view.HostID
		}
		if p.Mode == "" {
			p.Mode = prior.Mode
		}
		if e := normalizeStart(&p, true); e != nil {
			return prior, e
		}
		digest, e := submission(host, p)
		if e != nil {
			return prior, e
		}
		if digest != prior.SubmissionDigest {
			return prior, protocol.Fail("IDEMPOTENCY_CONFLICT", "幂等键已用于不同内容")
		}
		if t := c.jobState.tasks[prior.ID]; t != nil {
			prior = c.taskView(t)
		}
		prior.Reused = true
		if prior.Purged {
			return prior, protocol.Fail("JOB_PURGED", "任务已清理，幂等键仍保留；不会再次执行")
		}
		return prior, nil
	}
	if !store.IsNotFound(err) {
		return protocol.Job{}, err
	}
	if c.storageError != "" {
		return protocol.Job{}, protocol.Fail("STORAGE_UNAVAILABLE", "任务受理已停止，请检查审计存储状态")
	}
	lc := c.connectionState.connections[p.ConnectionID]
	if lc == nil {
		return protocol.Job{}, protocol.Fail("CONNECTION_UNAVAILABLE", "创建任务要求 ready 连接")
	}
	hostID := lc.view.HostID
	if err := checkScope(hostID); err != nil {
		return protocol.Job{}, err
	}
	denialHost = hostID
	c.mu.Unlock()
	unlock := c.lockHostPath(hostID)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(auth, hostID); err != nil {
		c.mu.Lock() // Balance the registry unlock above and the deferred unlock.
		return protocol.Job{}, err
	}
	use, forceReview, err := c.secretAdmission(p, hostID, auth)
	if err != nil {
		c.mu.Lock()
		return protocol.Job{}, err
	}
	// Serialize privacy changes through admission, without holding publication
	// or registry locks across database I/O.
	c.privacyState.privacyWrite.Lock()
	defer c.privacyState.privacyWrite.Unlock()
	privacy := c.snapshotPrivacy(hostID)
	aliasUse := privacy.engine.Map.BeginUse()
	defer aliasUse.Close()
	if len(expected) > 0 && (privacy.epoch != expected[0].epoch || privacy.config.Revision != expected[0].config.Revision) {
		c.mu.Lock()
		return protocol.Job{}, protocol.Fail("REDACTION_CONFIG_CHANGED", "文件代号还原后隐私配置已变化，请重新读取并提交")
	}
	c.mu.Lock()
	if c.closed || c.storageError != "" {
		return protocol.Job{}, protocol.Fail("STORAGE_UNAVAILABLE", "任务受理已停止")
	}
	lc = c.connectionState.connections[p.ConnectionID]
	if lc == nil || lc.view.State != "ready" || lc.conn == nil || !lc.conn.Alive() {
		return protocol.Job{}, protocol.Fail("CONNECTION_UNAVAILABLE", "创建任务要求 ready 连接")
	}
	h := c.hostState.hosts[lc.view.HostID]
	if err := c.validateConnectRequestLocked(p.ConnectRequestID, h.ID, auth); err != nil {
		return protocol.Job{}, err
	}
	if p.FileApply != nil && fileHost != h.ID {
		return protocol.Job{}, protocol.Fail("PERMISSION_DENIED", "文件变更目标主机不匹配")
	}
	if h.TrustedKey != lc.conn.Host.TrustedKey || (h.JumpHostID != "" && c.hostState.hosts[h.JumpHostID].Fingerprint != lc.jumpFingerprint) {
		return protocol.Job{}, protocol.Fail("CONNECTION_UNAVAILABLE", "连接信任已变化，请重新连接")
	}
	if !desktopFile && !c.allowed(h.ID) {
		return protocol.Job{}, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 执行")
	}
	if err := normalizeStart(&p, true); err != nil {
		return protocol.Job{}, err
	}
	digest, err := submission(h.ID, p)
	if err != nil {
		return protocol.Job{}, err
	}
	submittedCwd := p.Cwd
	submittedInspection := p.Inspection
	sources := c.privacyState.privacyMapper.Sources(p.Script + "\n" + p.Cwd)
	for _, v := range p.Env {
		sources = append(sources, c.privacyState.privacyMapper.Sources(v)...)
	}
	sort.Strings(sources)
	sources = slices.Compact(sources)
	restored := 0
	restore := func(value string, limit int, shell bool) (string, error) {
		if desktopFile || !redact.HasPlaceholder(value) {
			return value, nil
		}
		if !privacy.config.Enabled() {
			return "", redact.Denied(redact.DenyUnprotected, protocol.Fail("PERMISSION_DENIED", "目标主机当前未受隐私保护，不能使用敏感代号"))
		}
		if !redact.HasAlias(value) {
			return "", redact.Denied(redact.DenyExpired, protocol.Fail("REDACTION_ALIAS_EXPIRED", "旧占位符不可还原，请重新读取输出"))
		}
		aliasUse.Pin(value)
		outcome, e := c.privacyState.privacyMapper.RestoreWithReport(value, h.ID, limit, privacy.config, shell)
		if e == nil && outcome.Count > 0 && c.secrets.filter(h.ID).Mask(outcome.Text) != outcome.Text {
			return "", secretDenied()
		}
		restored += outcome.Count
		if e == nil {
			restoredTokens = append(restoredTokens, outcome.Aliases...)
		}
		return outcome.Text, e
	}
	if p.Inspection == nil {
		if p.Script, err = restore(p.Script, protocol.MaxScriptBytes, true); err != nil {
			return protocol.Job{}, err
		}
	}
	if p.Inspection != nil {
		spec := *p.Inspection
		if spec.Unit, err = restore(spec.Unit, 200, false); err != nil {
			return protocol.Job{}, err
		}
		if spec, err = protocol.NormalizeInspect(spec); err != nil {
			return protocol.Job{}, err
		}
		p.Inspection = &spec
		if p.Script, err = sshconn.InspectionScript(lc.conn.Platform, spec); err != nil {
			return protocol.Job{}, err
		}
	}
	if p.Cwd, err = restore(p.Cwd, 64<<10, false); err != nil {
		return protocol.Job{}, err
	}
	if p.Env != nil {
		env := make(map[string]string, len(p.Env))
		remaining := 64 << 10
		for k, v := range p.Env {
			value, e := restore(v, remaining, false)
			if e != nil {
				return protocol.Job{}, e
			}
			remaining -= len(k) + len(value) + 1
			if remaining < 0 {
				return protocol.Job{}, protocol.Fail("QUOTA_EXCEEDED", "还原后的环境变量超过 64 KiB")
			}
			env[k] = value
		}
		p.Env = env
	}
	if err = normalize(&p); err != nil {
		return protocol.Job{}, err
	}
	if err := c.jobState.checkQuotaLocked(h.ID, len(p.Script)); err != nil {
		return protocol.Job{}, err
	}
	now := time.Now().UTC()
	id := protocol.ID("job")
	taskID := protocol.ID("task")
	cwd := p.Cwd
	if cwd == "" {
		cwd = lc.conn.Home
	}
	env := map[string]string{"PATH": "/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin", "HOME": lc.conn.Home, "USER": lc.conn.User, "LOGNAME": lc.conn.User, "SHELL": p.Interpreter}
	if strings.HasPrefix(lc.conn.Platform, "darwin/") {
		env["PATH"] = "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	}
	if lc.conn.Locale != "" {
		env["LANG"] = lc.conn.Locale
	}
	for k, v := range p.Env {
		env[k] = v
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	environment := make([]string, 0, len(keys))
	for _, k := range keys {
		environment = append(environment, k+"="+env[k])
	}
	interpreterArgs, _ := protocol.ExecInterpreterArgs(p.Interpreter)
	x := protocol.Execution{
		ExecProtocol:    "stdin_v1",
		InterpreterArgs: interpreterArgs,
		Supervision:     "auto_systemd",
		DesktopFile:     desktopFile,
		FileApply:       p.FileApply,
		Inspection:      p.Inspection,
		SchemaVersion:   1,
		JobID:           id,
		TaskID:          taskID,
		JumpFingerprint: c.hostState.hosts[h.JumpHostID].Fingerprint,
		User:            lc.conn.User,
		Cwd:             cwd,
		Interpreter:     p.Interpreter,
		Env:             environment,
		RunTimeoutMS:    p.RunTimeoutMS,
	}
	if use != nil {
		x.SecretDigest, err = protocol.Digest(use)
		if err != nil {
			return protocol.Job{}, err
		}
		if use.Command != "" {
			if p.CredentialUse != nil {
				data, err := json.Marshal(p.CredentialUse)
				if err != nil {
					return protocol.Job{}, err
				}
				if err := json.Unmarshal(data, &x.CredentialUse); err != nil {
					return protocol.Job{}, err
				}
				x.ExecProtocol, x.Supervision = "credential_v1", "desktop"
			} else {
				x.SudoSecret, x.SudoEnvironment = p.SudoSecret, p.SudoEnvironment
				if p.PrivilegedFile != nil {
					data, err := json.Marshal(p.PrivilegedFile)
					if err != nil {
						return protocol.Job{}, err
					}
					if err := json.Unmarshal(data, &x.PrivilegedFile); err != nil {
						return protocol.Job{}, err
					}
				}
				if p.Sudo != nil {
					data, err := json.Marshal(p.Sudo)
					if err != nil {
						return protocol.Job{}, err
					}
					if err := json.Unmarshal(data, &x.Sudo); err != nil {
						return protocol.Job{}, err
					}
				}
				x.ExecProtocol = "sudo_v2"
				if x.PrivilegedFile != nil {
					x.ExecProtocol = "sudo_file_v1"
				}
				x.Supervision = "ssh"
				p.Script = use.Command
			}
		}
	}
	encodedExecution, err := json.Marshal(x)
	executionLimit := 1 << 20
	if x.Sudo != nil {
		executionLimit += 6 * protocol.MaxScriptBytes
	}
	if err != nil || len(encodedExecution) > executionLimit {
		return protocol.Job{}, protocol.Fail("INVALID_ARGUMENT", "冻结后的 exec 元数据超过 1 MiB 上限")
	}
	frozenDigest, err := executionDigest(h, x, p.Script)
	if err != nil {
		return protocol.Job{}, err
	}
	x.Digest = frozenDigest
	state := "pending_approval"
	if desktopFile || h.Policy == "auto" {
		state = "queued"
	}
	j := protocol.Job{Name: p.Name, ID: id, HostID: h.ID, ConnectionID: lc.view.ID, Caller: caller, IdempotencyKey: p.IdempotencyKey, SubmissionDigest: digest, ExecutionDigest: frozenDigest, Mode: p.Mode, State: state, CreatedAt: now, UpdatedAt: now, ApprovalExpiresAt: now.Add(10 * time.Minute), TaskID: taskID}
	j.FileApply = p.FileApply
	j.Inspection = submittedInspection
	if p.Inspection != nil && inspectAutoAllowed(h, p.Inspection.Kind) {
		state, j.State, j.InspectionAuto = "queued", "queued", true
	}
	if forceReview {
		state, j.State, j.InspectionAuto = "pending_approval", "pending_approval", false
	} else if state == "pending_approval" {
		// Revocation must only cancel tasks whose admission depended on the grant.
		if grant, ok := c.hostState.approvalGrants[h.ID]; ok && c.grantHostValid(h.ID, grant) && inspectionGrantAllows(grant, p.Inspection) {
			state, j.State = "queued", "queued"
			j.ApprovalGrantID, j.GrantExpiresAt = grant.ID, grant.ExpiresAt
		}
	}
	if state == "queued" {
		j.ApprovalExpiresAt = time.Time{}
	}
	j.Cwd, j.Interpreter, j.RunTimeoutMS = cwd, p.Interpreter, p.RunTimeoutMS
	if redact.HasPlaceholder(submittedCwd) {
		j.Cwd = submittedCwd
	}
	j.EnvOverrides = make([]string, 0, len(p.Env))
	for name := range p.Env {
		j.EnvOverrides = append(j.EnvOverrides, name)
	}
	sort.Strings(j.EnvOverrides)
	j.TargetAddress = h.Address
	j.TargetPort = h.Port
	j.RemoteUser = lc.conn.User
	j.HostFingerprint = h.Fingerprint
	j.OutputLogExpected = true
	c.jobState.reserveLocked(j, len(p.Script))
	c.mu.Unlock()
	j, reused, err := c.db.InsertJobExecution(j, store.ExecutionRecord{Script: p.Script, Execution: x, RestoredAliases: restored, SourceHostIDs: sources})
	var outputLog *store.OutputWriter
	if err == nil && !reused {
		outputLog = c.db.BeginOutput(j)
	}
	c.mu.Lock()
	c.jobState.releaseLocked(id)
	if err != nil {
		var failure *protocol.Error
		if errors.As(err, &failure) {
			if failure.Code == "SUBMISSION_UNKNOWN" {
				c.storageError = failure.Message
				c.signalDomains(SnapshotDomains{Jobs: true})
			}
			return protocol.Job{}, failure
		}
		c.storageError = err.Error()
		c.signalDomains(SnapshotDomains{Jobs: true})
		return protocol.Job{}, protocol.Fail("STORAGE_UNAVAILABLE", "任务与必要审计写入失败，已停止受理新任务")
	}
	if reused {
		if err := checkScope(j.HostID); err != nil {
			return protocol.Job{}, err
		}
		if t := c.jobState.tasks[j.ID]; t != nil {
			j = c.taskView(t)
		}
		j.Reused = true
		return j, nil
	}
	c.commitPrivacyRestore(generation, h.ID, "job_start", restoredTokens, privacy.engine.Map)
	t := &task{secretUse: use, workspaceAuthorization: auth, outputLog: outputLog, restoredAliases: restored, sourceHostIDs: sources, job: j, script: p.Script, execution: x, host: h, cancel: make(chan struct{}, 1), changed: make(chan struct{})}
	c.jobState.tasks[id] = t
	if requestErr := c.validateConnectRequestLocked(p.ConnectRequestID, h.ID, auth); requestErr != nil {
		if err := c.transitionUnstarted(t, "cancelled", "connect_request_invalidated", asError(requestErr), "connect_request_invalidated"); err != nil {
			return t.job, err
		}
		return t.job, requestErr
	}
	c.track(t)
	if c.closed {
		err := c.transitionUnstarted(t, "expired", "app_exit", nil, "app_exit")
		return c.taskView(t), err
	}
	c.signalDomains(SnapshotDomains{Jobs: true})
	if state == "pending_approval" && c.notify != nil {
		notify = func() {
			c.notify("WingSH · 待审批", h.Name+" 有新的受管任务，请打开应用审阅完整脚本")
		}
	}
	c.schedule()
	return c.taskView(t), nil
}
