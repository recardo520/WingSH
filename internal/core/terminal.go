package core

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
	vtmodel "wingsh/internal/terminal"
)

// terminalRuntime holds terminal registration, attach requests and CLI sessions
// under Core.mu. Each live terminal owns its I/O and collaboration locks.
type terminalRuntime struct {
	terminalAttachRequests map[string]*terminalAttachRequest
	cliSessions            map[string]*cliSession
	terminals              map[string]*liveTerminal
}

// Called under Core.mu; closed tabs reserve their number until removed.
func (r *terminalRuntime) nextNumber(host string) int {
	used := make(map[int]bool, len(r.terminals))
	for _, terminal := range r.terminals {
		if terminal.view.HostID == host {
			used[terminal.view.Number] = true
		}
	}
	for number := 1; ; number++ {
		if !used[number] {
			return number
		}
	}
}

func (r *terminalRuntime) removeLocked(id string) { delete(r.terminals, id) }

func (r *terminalRuntime) registerLocked(next *liveTerminal) error {
	if r.terminals == nil {
		r.terminals = map[string]*liveTerminal{}
	}
	if len(r.terminals) >= 16 {
		var oldest *liveTerminal
		for _, t := range r.terminals {
			if t.view.State == "closed" && (oldest == nil || t.view.CreatedAt.Before(oldest.view.CreatedAt)) {
				oldest = t
			}
		}
		if oldest == nil {
			return protocol.Fail("QUOTA_EXCEEDED", "终端总量已达 16 个")
		}
		r.removeLocked(oldest.view.ID)
	}
	next.view.Number = r.nextNumber(next.view.HostID)
	r.terminals[next.view.ID] = next
	return nil
}

type liveTerminal struct {
	openRequest            *terminalAttachRequest
	openPolicy             string
	secretRuntime          *secretRuntime
	secretStream           redact.SecretStream
	workspaceAuthorization *store.WorkspaceSession
	protectionFailed       bool
	outputMu               sync.Mutex
	aiModel                *vtmodel.Model
	shield                 atomic.Bool
	observedEpoch          uint64
	boundToken             string
	boundCaller            string
	persistMu              sync.Mutex
	archive                *store.TerminalRecorder
	history                protocol.TerminalSession
	inputTail              string
	inputPrivacyEpoch      uint64
	inputLease             string
	view                   protocol.TerminalView
	model                  *vtmodel.Model
	resizeMu               sync.Mutex
	gate                   sync.Mutex
	stdin                  io.WriteCloser
	session                *ssh.Session
	cancel                 context.CancelFunc
}

func (c *Core) terminalReadable(t *liveTerminal, gui bool, sessionToken, caller string) bool {
	if gui {
		return true
	}
	policy := c.hostState.hosts[t.view.HostID].Policy
	if policy == "deny" || policy == "" {
		return false
	}
	if t.view.AIAccess == "locked" || t.view.AIReadPaused {
		return false
	}
	if t.boundToken != "" {
		if sessionToken == "" || t.boundToken != sessionKey(sessionToken) {
			return false
		}
		if t.boundCaller != "" && caller != "" && t.boundCaller != caller {
			return false
		}
	}
	return t.view.ReadAllowed || isHumanControlMode(t.view) || (!t.view.AIAuthorized && policy == "auto" && t.view.InputOwner == "ai")
}
func (c *Core) terminalDiscoverable(t *liveTerminal, gui bool) bool {
	if gui {
		return true
	}
	// AI discovery lists live terminals. Archived records are available only
	// through the explicit history path, while the desktop retains closed tabs.
	return t.view.State != "closed" && c.allowed(t.view.HostID)
}
func (c *Core) terminalAttachPolicyLocked(t *liveTerminal) string {
	h, ok := c.hostState.hosts[t.view.HostID]
	if !ok || h.Policy == "deny" || h.Policy == "" {
		return "denied"
	}
	if t.view.State != "ready" {
		return "unavailable"
	}
	if t.view.AIAccess == "locked" {
		return "locked"
	}
	if t.view.ControlMode == "ai_active" || t.view.ControlMode == "human_assisting" || t.view.InputOwner == "ai" {
		return "busy"
	}
	if h.Policy == "auto" || t.view.AIAccess == "open" {
		return "auto"
	}
	return "confirm"
}
func (c *Core) terminalView(t *liveTerminal, gui bool) protocol.TerminalView {
	v := t.view
	if v.AIAccess == "" {
		v.AIAccess = "default"
	}
	v.AttachPolicy = c.terminalAttachPolicyLocked(t)
	if isHumanControlMode(v) && v.AIAccess != "locked" && !v.AIReadPaused && c.allowed(v.HostID) {
		v.ReadAllowed = true
	}
	if !gui && (t.boundToken != "" || c.hostState.hosts[v.HostID].Policy != "auto" || v.InputOwner != "ai") {
		v.InputLease = ""
	}
	return v
}

func (c *Core) TerminalOpen(p protocol.TerminalParams, gui bool) (protocol.TerminalView, error) {
	return c.terminalOpen(p, gui, nil)
}

func (c *Core) terminalOpen(p protocol.TerminalParams, gui bool, auth *store.WorkspaceSession) (protocol.TerminalView, error) {
	if p.Columns == 0 {
		p.Columns = 80
	}
	if p.Rows == 0 {
		p.Rows = 24
	}
	if !vtmodel.ValidSize(p.Columns, p.Rows) {
		return protocol.TerminalView{}, protocol.Fail("INVALID_ARGUMENT", "终端尺寸无效")
	}
	c.mu.Lock()
	lc := c.connectionState.connections[p.ConnectionID]
	host := ""
	if lc != nil {
		host = lc.view.HostID
	}
	c.mu.Unlock()
	unlock := c.lockHostPath(host)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(auth, host); err != nil {
		return protocol.TerminalView{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	lc = c.connectionState.connections[p.ConnectionID]
	if c.closed || lc == nil || lc.conn == nil || lc.view.State != "ready" {
		return protocol.TerminalView{}, protocol.Fail("CONNECTION_UNAVAILABLE", "创建终端需要 ready 连接")
	}
	policy := c.hostState.hosts[host].Policy
	if !gui && policy != "auto" && policy != "confirm" {
		return protocol.TerminalView{}, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 创建终端")
	}
	if !gui {
		if err := c.validateConnectRequestLocked(p.ConnectRequestID, host, auth); err != nil {
			return protocol.TerminalView{}, err
		}
	}
	if c.storageError != "" {
		return protocol.TerminalView{}, protocol.Fail("STORAGE_UNAVAILABLE", c.storageError)
	}
	model, err := vtmodel.New(p.Columns, p.Rows)
	if err != nil {
		return protocol.TerminalView{}, err
	}
	ctx, cancel := context.WithCancel(c.ctx)
	owner, lease := "human", ""
	if !gui {
		owner, lease = "ai", protocol.ID("lease")
	}
	t := &liveTerminal{secretRuntime: &c.secrets, view: protocol.TerminalView{ID: protocol.ID("term"), AIAccess: "default", HostID: host, ConnectionID: p.ConnectionID, State: "opening", ReadAllowed: true, InputOwner: owner, InputLease: lease, CreatedByAI: !gui, CreatedAt: time.Now().UTC()}, model: model, cancel: cancel}
	t.view.ControlMode = "human"
	if !gui {
		t.boundToken = sessionKey(p.SessionToken)
		t.boundCaller = p.Caller
		t.view.BoundSession = p.SessionID
		t.view.BoundCaller = p.Caller
		t.view.AIAuthorized = true
		t.view.ReadAllowed = true
		t.view.ControlMode = "ai_active"
		t.view.WriteEpoch = 1
	}
	t.workspaceAuthorization = auth
	t.openPolicy = policy
	// Reserve the slot and shutdown worker before releasing the registry lock.
	// Metadata admission performs no network action and must not stall queries.
	if err := c.terminalState.registerLocked(t); err != nil {
		cancel()
		model.Close()
		return protocol.TerminalView{}, err
	}
	if !gui && policy == "confirm" {
		c.expireTerminalRequestsLocked(time.Now())
		if len(c.terminalState.terminalAttachRequests) >= 128 {
			c.terminalState.removeLocked(t.view.ID)
			cancel()
			model.Close()
			return protocol.TerminalView{}, protocol.Fail("QUOTA_EXCEEDED", "终端审批数量已达上限")
		}
		t.view.State, t.view.AIAuthorized = "pending_approval", false
		identity, _ := executionDigest(c.hostState.hosts[host], protocol.Execution{}, p.ConnectionID)
		r := &terminalAttachRequest{open: t, identity: identity, authorization: auth, workspace: p.WorkspaceID, hostPolicy: policy, tokenKey: t.boundToken, token: protocol.ID("resume"), lastPoll: time.Now(), view: protocol.TerminalAttachRequestItem{
			RequestID: protocol.ID("termreq"), Operation: "open", ConnectionID: p.ConnectionID, Columns: p.Columns, Rows: p.Rows,
			TerminalID: t.view.ID, TerminalNumber: t.view.Number, HostID: host, Caller: p.Caller, SessionID: p.SessionID, RequestedMode: "control", State: "pending", CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().UTC().Add(2 * time.Minute),
		}}
		if c.terminalState.terminalAttachRequests == nil {
			c.terminalState.terminalAttachRequests = map[string]*terminalAttachRequest{}
		}
		c.terminalState.terminalAttachRequests[r.view.RequestID], t.openRequest = r, r
	}
	t.history = protocol.TerminalSession{Terminal: t.view, HostName: c.hostState.hosts[host].Name, Address: c.hostState.hosts[host].Address, User: c.hostState.hosts[host].User, Port: c.hostState.hosts[host].Port, Columns: p.Columns, Rows: p.Rows}
	c.workers.Add(1)
	t.persistMu.Lock()
	c.mu.Unlock()
	history := t.history
	err = c.db.SaveTerminalSession(history)
	var archive *store.TerminalRecorder
	if err == nil {
		archive = c.db.BeginTerminal(history)
		model.SetRecorder(archive.Record)
	}
	c.mu.Lock()
	t.archive = archive
	t.persistMu.Unlock()
	if err != nil {
		c.terminalState.removeLocked(t.view.ID)
		t.view.State = "closed"
		cancel()
		model.Close()
		c.workers.Done()
		c.signalDomains(SnapshotDomains{Terminals: true})
		return protocol.TerminalView{}, err
	}
	go c.runTerminal(ctx, t, lc, p.Columns, p.Rows)
	c.signalDomains(SnapshotDomains{Terminals: true})
	v := c.terminalView(t, gui)
	if !gui {
		v.InputLease = t.view.InputLease
	}
	return v, nil
}

type terminalOutput struct{ terminal *liveTerminal }

func (w terminalOutput) Write(p []byte) (int, error) {
	t := w.terminal
	t.outputMu.Lock()
	defer t.outputMu.Unlock()
	n := len(p)
	if t.secretRuntime != nil {
		p = t.secretStream.Push(t.secretRuntime.filter(t.view.HostID), p, false)
		if len(p) == 0 {
			return n, nil
		}
	}
	if err := t.appendVisible(p); err != nil {
		return 0, err
	}
	return n, nil
}

func (t *liveTerminal) appendVisible(p []byte) error {
	if err := t.model.Append(p); err != nil {
		return err
	}
	if t.aiModel != nil && !t.shield.Load() {
		return t.aiModel.Append(p)
	}
	return nil
}

func (c *Core) runTerminal(ctx context.Context, t *liveTerminal, lc *liveConnection, columns, rows int) {
	defer c.workers.Done()
	var runErr error
	outputComplete := false
	defer func() { c.finishTerminal(t, runErr, outputComplete) }()
	if runErr = c.waitTerminalOpen(ctx, t); runErr != nil {
		return
	}
	prepare, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	session, release, err := lc.conn.Session(prepare)
	if err != nil {
		runErr = err
		return
	}
	defer release()
	defer session.Close()
	stopPrepare := context.AfterFunc(prepare, func() { session.Close() })
	defer stopPrepare()
	stdin, err := session.StdinPipe()
	if err != nil {
		runErr = err
		return
	}
	session.Stdout, session.Stderr = terminalOutput{t}, terminalOutput{t}
	if err = session.RequestPty("xterm-256color", rows, columns, ssh.TerminalModes{ssh.ECHO: 1, ssh.TTY_OP_ISPEED: 14400, ssh.TTY_OP_OSPEED: 14400}); err != nil {
		runErr = err
		return
	}
	// Recheck authorization at the shell dispatch boundary under the host gate.
	unlock := c.lockHostPath(t.view.HostID)
	if runErr = c.checkWorkspaceAuthorization(t.workspaceAuthorization, t.view.HostID); runErr != nil {
		unlock()
		return
	}
	c.mu.Lock()
	allowed := !c.closed && ctx.Err() == nil && t.view.State == "opening" && (!t.view.CreatedByAI || c.hostState.hosts[t.view.HostID].Policy == t.openPolicy && t.view.AIAuthorized && t.view.InputOwner == "ai") && lc.conn.Host.TrustedKey == c.hostState.hosts[t.view.HostID].TrustedKey && (lc.conn.Host.JumpHostID == "" || lc.jumpFingerprint == c.hostState.hosts[lc.conn.Host.JumpHostID].Fingerprint)
	c.mu.Unlock()
	if !allowed {
		unlock()
		runErr = protocol.Fail("PERMISSION_DENIED", "终端启动授权已失效")
		return
	}
	runErr = c.db.Activity(protocol.Activity{Method: "terminals.shell", ResourceID: t.view.ID, HostID: t.view.HostID})
	if runErr == nil {
		runErr = sessionAction(prepare, session, session.Shell)
	}
	unlock()
	if runErr != nil {
		return
	}
	if !stopPrepare() || prepare.Err() != nil || ctx.Err() != nil {
		runErr = prepare.Err()
		return
	}
	c.mu.Lock()
	t.stdin, t.session = stdin, session
	t.view.State = "ready"
	c.signalDomains(SnapshotDomains{Terminals: true})
	c.mu.Unlock()
	stop := context.AfterFunc(ctx, func() { session.Close() })
	defer stop()
	done := make(chan error, 1)
	go func() { done <- session.Wait() }()
	waited := false
	defer func() {
		if !waited {
			session.Close()
			select {
			case exitErr := <-done:
				var exit *ssh.ExitError
				outputComplete = exitErr == nil || errors.As(exitErr, &exit)
			case <-time.After(2 * time.Second):
			}
		}
	}()
	for {
		select {
		case data := <-t.model.Replies:
			t.gate.Lock()
			err := terminalWrite(stdin, session, data)
			t.gate.Unlock()
			if err != nil {
				runErr = err
				return
			}
		case runErr = <-t.model.Errors:
			return
		case runErr = <-done:
			var exit *ssh.ExitError
			outputComplete = runErr == nil || errors.As(runErr, &exit)
			waited = true
			return
		case <-ctx.Done():
			runErr = ctx.Err()
			return
		}
	}
}

func terminalWrite(stdin io.Writer, session *ssh.Session, data []byte) error {
	_, err := terminalWriteBytes(stdin, session, data)
	return err
}
func terminalWriteBytes(stdin io.Writer, session *ssh.Session, data []byte) (int, error) {
	type outcome struct {
		n   int
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		n, err := stdin.Write(data)
		if err == nil && n != len(data) {
			err = io.ErrShortWrite
		}
		done <- outcome{n, err}
	}()
	select {
	case result := <-done:
		return result.n, result.err
	case <-time.After(2 * time.Second):
		if session != nil {
			go session.Close()
		}
		return -1, protocol.Fail("CONNECTION_UNAVAILABLE", "终端输入写入超时，已请求关闭通道，送达状态未知")
	}
}
func (c *Core) TerminalWrite(p protocol.TerminalParams, gui bool) error {
	_, err := c.TerminalInput(p, gui)
	return err
}
func (c *Core) TerminalInput(p protocol.TerminalParams, gui bool) (out protocol.TerminalWriteResult, failure error) {
	return c.terminalInput(p, gui, nil)
}

func (c *Core) terminalInput(p protocol.TerminalParams, gui bool, auth *store.WorkspaceSession) (out protocol.TerminalWriteResult, failure error) {
	generation := c.privacyState.privacyStats.token()
	host := ""
	defer func() {
		if !gui {
			c.commitPrivacyDenial(generation, host, "terminal_write", failure)
		}
	}()
	var restoreAliases []string
	result := protocol.TerminalWriteResult{Status: "written"}
	if len(p.Data) == 0 || len(p.Data) > 64<<10 {
		return result, protocol.Fail("INVALID_ARGUMENT", "终端输入必须为 1–65536 字节")
	}
	c.mu.Lock()
	t := c.terminalState.terminals[p.ID]
	var writeEpoch uint64
	if t != nil {
		writeEpoch = t.view.WriteEpoch
	}
	c.mu.Unlock()
	if t == nil {
		return result, protocol.Fail("NOT_FOUND", "终端不存在")
	}
	host = t.view.HostID
	unlock := c.lockHostPath(t.view.HostID)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(auth, t.view.HostID); err != nil {
		return result, err
	}
	if !gui {
		c.mu.Lock()
		seqModel := t.model
		if t.aiModel != nil {
			seqModel = t.aiModel
		}
		c.mu.Unlock()
		if seqModel != nil {
			result.BeforeSeq = seqModel.Seq()
		}
	}
	t.gate.Lock()
	defer t.gate.Unlock()
	// Never wait for a terminal gate or network I/O with the application-wide
	// privacy lock. Human input does not use the alias conversion layer.
	privacyLocked := !gui
	var state privacyState
	if privacyLocked {
		c.privacyState.privacyWrite.Lock()
		defer func() {
			if privacyLocked {
				c.privacyState.privacyWrite.Unlock()
			}
		}()
		state = c.snapshotPrivacy(t.view.HostID)
	}
	c.mu.Lock()
	if !gui && (!c.allowed(t.view.HostID) || (c.hostState.hosts[t.view.HostID].Policy != "auto" && !t.view.AIAuthorized)) {
		c.mu.Unlock()
		return result, protocol.Fail("PERMISSION_DENIED", "此终端未授予 AI 输入控制权")
	}
	if !gui && (writeEpoch != t.view.WriteEpoch || t.boundToken != "" && (t.boundToken != sessionKey(p.SessionToken) || (t.boundCaller != "" && p.Caller != "" && t.boundCaller != p.Caller) || p.WriteEpoch != t.view.WriteEpoch || t.observedEpoch != t.view.WriteEpoch)) {
		c.mu.Unlock()
		return result, protocol.Fail("TERMINAL_STATE_CHANGED", "终端控制权已变化；请先重新读取屏幕，禁止重发旧输入")
	}
	if t.protectionFailed {
		c.mu.Unlock()
		return result, protocol.Fail("STORAGE_UNAVAILABLE", "终端历史读取保护未能保存；请修复存储并重新交接后输入")
	}
	owned := gui && t.view.InputOwner == "human" || !gui && t.view.InputOwner == "ai" && (t.view.ControlMode == "" || t.view.ControlMode == "ai_active") && p.InputLease != "" && p.InputLease == t.view.InputLease
	if !owned {
		c.mu.Unlock()
		return result, protocol.Fail("INPUT_OWNER_MISMATCH", "终端输入租约无效或已收回，请重新接管终端")
	}
	if !gui && t.view.AIAccess == "locked" {
		c.mu.Unlock()
		return result, protocol.Fail("TERMINAL_LOCKED", "此终端已人工锁定，禁止 AI 输入")
	}
	if t.view.State != "ready" {
		c.mu.Unlock()
		return result, protocol.Fail("CONNECTION_UNAVAILABLE", "终端未就绪或已关闭")
	}
	stdin, session := t.stdin, t.session
	lease := t.view.InputLease
	c.mu.Unlock()
	if !gui && t.inputPrivacyEpoch != state.epoch {
		discarded := len(t.inputTail)
		t.inputTail = ""
		t.inputPrivacyEpoch = state.epoch
		if discarded > 0 {
			return result, protocol.Fail("REDACTION_CONFIG_CHANGED", "隐私代次已变化，未发送的半截代号已丢弃；请重新读取后发送完整输入")
		}
	}
	if t.inputLease != lease {
		t.inputTail = ""
		t.inputLease = lease
	}
	data := string(p.Data)
	tail := ""
	if !gui {
		if strings.ContainsAny(data, "\x03\x04\x1b\x7f\b") {
			result.DiscardedBytes = len(t.inputTail)
			t.inputTail = ""
			// A backspace editing only the local pending token must not delete already
			// delivered remote text. Other control keys are forwarded normally.
			if len(data) == 1 && (data[0] == 127 || data[0] == '\b') && result.DiscardedBytes > 0 {
				result.AcceptedBytes = len(data)
				result.Status = "buffered"
				return result, nil
			}
		}
		input := t.inputTail + data
		// A trailing bare prefix can still be the first fragment of an alias;
		// complete commands containing a delimited literal prefix pass through.
		if redact.HasAlias(input) || strings.HasSuffix(input, redact.AliasPrefix) {
			if !state.config.Enabled() {
				t.inputTail = ""
				return result, redact.Denied(redact.DenyUnprotected, protocol.Fail("PERMISSION_DENIED", "目标主机当前未受隐私保护，不能使用敏感代号"))
			}
			data, tail = redact.SplitInput(input)
			var err error
			var restored redact.RestoreOutcome
			aliasUse := state.engine.Map.BeginUse()
			defer aliasUse.Close()
			aliasUse.Pin(data)
			restored, err = c.privacyState.privacyMapper.RestoreWithReport(data, t.view.HostID, 64<<10, state.config, true)
			if err == nil && restored.Count > 0 && c.secrets.filter(t.view.HostID).Mask(restored.Text) != restored.Text {
				t.inputTail = ""
				return result, secretDenied()
			}
			data = restored.Text
			restoreAliases = restored.Aliases
			if err != nil {
				t.inputTail = ""
				return result, err
			}
		} else {
			data = input
			if redact.HasPlaceholder(data) && c.privateAliasesEnabled() {
				t.inputTail = ""
				return result, redact.Denied(redact.DenyExpired, protocol.Fail("INVALID_ARGUMENT", "旧占位符不可还原，请重新读取输出"))
			}
		}
	}
	t.inputTail = tail
	result.AcceptedBytes = len(p.Data)
	result.BufferedBytes = len(tail)
	if len(data) == 0 {
		result.Status = "buffered"
		return result, nil
	}
	if len(tail) > 0 {
		result.Status = "partial_buffered"
	}
	if privacyLocked {
		c.privacyState.privacyWrite.Unlock()
		privacyLocked = false
	}
	if !gui {
		// A terminal may echo before Write returns, including on partial failure.
		// Protection evidence is independent of successful-delivery statistics.
		state.engine.Map.CommitRestores(restoreAliases)
	}
	written, err := terminalWriteBytes(stdin, session, []byte(data))
	result.WrittenBytes = written
	if err != nil {
		t.inputTail = ""
		result.BufferedBytes = 0
		result.Status = "partial_failed"
		failure := asError(err)
		if written != 0 {
			failure = protocol.Fail("REMOTE_STATE_UNKNOWN", "终端输入可能已部分送达；请先查看屏幕，勿盲目重发")
		}
		if failure.Details == nil {
			failure.Details = map[string]any{}
		}
		failure.Details["written_bytes"] = written
		failure.Details["delivery_unknown"] = written < 0
		failure.Details["input_may_have_been_sent"] = written != 0
		return result, failure
	}
	if !gui && (result.Status == "written" || result.Status == "partial_buffered") && written == len(data) {
		c.commitPrivacyRestore(generation, host, "terminal_write", restoreAliases, state.engine.Map)
	}
	return result, nil
}

func (c *Core) TerminalList(p protocol.ListParams, gui bool) (protocol.Page[protocol.TerminalView], error) {
	if p.Archive == "all" {
		return c.terminalHistoryList(p, gui)
	}
	var scope map[string]bool
	if !gui && p.WorkspaceID != "" {
		var err error
		scope, err = c.workspaceHostSet(p.WorkspaceID)
		if err != nil {
			return protocol.Page[protocol.TerminalView]{}, err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	items := []protocol.TerminalView{}
	for _, t := range c.terminalState.terminals {
		if !c.terminalDiscoverable(t, gui) {
			continue
		}
		if p.HostID != "" && p.HostID != t.view.HostID {
			continue
		}
		if scope != nil && !scope[t.view.HostID] {
			continue
		}
		v := c.terminalView(t, gui)
		if !gui {
			v.InputLease = ""
		}
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return paginate(items, p, func(t protocol.TerminalView) string { return t.ID })
}

func (c *Core) TerminalRead(ctx context.Context, p protocol.TerminalParams, gui bool) (protocol.TerminalRead, error) {
	ctx, releaseAliases := privacyAliasContext(ctx)
	defer releaseAliases()
	result, err := c.terminalRead(ctx, p, gui)
	if gui || err != nil {
		return result, err
	}
	for attempt := 0; attempt < 3; attempt++ {
		state := c.requestPrivacy(ctx, result.Terminal.HostID)
		projected, err := c.privateTerminal(ctx, result, state)
		// RPC reads still have to pass activity audit, privacy re-projection
		// and final grant checks. A failed or raw read cannot unlock input.
		observed := err == nil && result.Screen != nil && workspaceAuthorization(ctx) == nil
		valid, checkErr := c.confirmTerminalRead(ctx, p, result, state, observed)
		if checkErr != nil {
			return protocol.TerminalRead{}, checkErr
		}
		if valid {
			return projected, err
		}
	}
	return protocol.TerminalRead{}, protocol.Fail("REDACTION_CONFIG_CHANGED", "隐私配置持续变化，请重试读取")
}

// Archive purge and policy changes use the same host path gate. Never load
// SQLite while holding the privacy or registry lock, or substitute an archive
// grant for a live lease that disappeared during filtering.
func (c *Core) confirmTerminalRead(ctx context.Context, p protocol.TerminalParams, result protocol.TerminalRead, state privacyState, observed bool) (bool, error) {
	view := result.Terminal
	var saved protocol.TerminalSession
	if result.Log != nil {
		unlock := c.lockHostPath(view.HostID)
		defer unlock()
		var err error
		saved, err = c.db.TerminalSession(ctx, view.ID)
		if err != nil {
			return false, err
		}
	}
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	if !c.privacyState.matchesLocked(state.config.Revision, state.epoch) {
		return false, nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	terminal := c.terminalState.terminals[view.ID]
	if result.Log != nil {
		if terminal == nil && saved.Terminal.HostID == view.HostID && saved.Terminal.WriteEpoch == view.WriteEpoch && c.archivedTerminalAllowed(saved.Terminal) {
			return true, nil
		}
	} else if terminal != nil && terminal.view.WriteEpoch == view.WriteEpoch && c.terminalReadable(terminal, false, p.SessionToken, p.Caller) {
		if observed && terminal.boundToken != "" && terminal.boundToken == sessionKey(p.SessionToken) {
			terminal.observedEpoch = terminal.view.WriteEpoch
		}
		return true, nil
	}
	return false, protocol.Fail("PERMISSION_DENIED", "读取期间终端授权已撤销")
}

func (c *Core) privateTerminal(ctx context.Context, result protocol.TerminalRead, state privacyState) (protocol.TerminalRead, error) {
	if f := c.secrets.filter(result.Terminal.HostID); f != nil {
		if result.Raw != nil {
			return protocol.TerminalRead{}, secretDenied()
		}
		if result.Screen != nil {
			screen := *result.Screen
			screen.Lines = append([]string(nil), screen.Lines...)
			for i, line := range screen.Lines {
				screen.Lines[i] = f.Mask(line)
			}
			screen.ANSI = f.Mask(screen.ANSI)
			result.Screen = &screen
		}
	}
	result.PrivacyRevision = state.config.Revision
	result.PrivacyEpoch = state.epoch
	if !state.config.Enabled() {
		return result, nil
	}
	if result.Raw != nil {
		return protocol.TerminalRead{}, protocol.Fail("PERMISSION_DENIED", "开启脱敏的终端仅允许 screen 格式")
	}
	if state.config.Mode == "rules+model" && result.Screen == nil {
		if err := c.checkPrivacyModel(ctx); err != nil {
			return protocol.TerminalRead{}, err
		}
	}
	c.mu.Lock()
	h := c.hostState.hosts[result.Terminal.HostID]
	engine := c.privacyProjection(state.engine, h.ID)
	c.mu.Unlock()
	var report redact.RedactReport
	engine = engine.WithReport(&report)
	result.Redacted = true
	result.Terminal = engine.Terminal(result.Terminal, h)
	if result.Screen != nil {
		budget, cancel := context.WithTimeout(ctx, protocol.PrivacyReadTimeout)
		defer cancel()
		screen, screenReport, err := state.engine.FilterScreenWithReport(budget, *result.Screen)
		if err != nil {
			return protocol.TerminalRead{}, err
		}
		result.Screen = &screen
		report.Add(screenReport)
	}
	result.ModelPartial = report.ModelPartial
	c.stagePrivacy(ctx, privacyDelivery{host: h.ID, channel: "terminal", id: result.Terminal.ID, revision: state.config.Revision, epoch: state.epoch, report: report, contextText: privacyScreenContext(result.Screen), digest: screenDigest(result.Screen)})
	return result, nil
}

func (c *Core) terminalRead(ctx context.Context, p protocol.TerminalParams, gui bool) (protocol.TerminalRead, error) {
	if p.Format == "" {
		p.Format = "screen"
	}
	if p.Format == "screen" && p.After != 0 && !p.RequireNew {
		return protocol.TerminalRead{}, protocol.Fail("INVALID_ARGUMENT", "screen 格式不接受 after")
	}
	if p.Format != "screen" && p.Format != "raw" {
		return protocol.TerminalRead{}, protocol.Fail("INVALID_ARGUMENT", "终端格式必须为 screen 或 raw")
	}
	if p.TimeoutMS == 0 {
		p.TimeoutMS = 10000
	}
	if p.TimeoutMS < 1 || p.TimeoutMS > 120000 || p.IdleMS < 0 || p.IdleMS > 5000 {
		return protocol.TerminalRead{}, protocol.Fail("INVALID_ARGUMENT", "终端等待参数无效")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutMS)*time.Millisecond)
	defer cancel()
	var quiet *time.Timer
	var quietUntil time.Time
	var observedSeq uint64
	var screenStart *uint64
	defer func() {
		if quiet != nil {
			quiet.Stop()
		}
	}()
	for {
		c.mu.Lock()
		t := c.terminalState.terminals[p.ID]
		if t == nil {
			c.mu.Unlock()
			return c.readArchivedTerminal(ctx, p, gui)
		}
		if !c.terminalReadable(t, gui, p.SessionToken, p.Caller) {
			c.mu.Unlock()
			return protocol.TerminalRead{}, protocol.Fail("PERMISSION_DENIED", "未授予此终端的 AI 读取权")
		}
		view := c.terminalView(t, gui)
		if !gui && t.boundToken != "" && t.boundToken == sessionKey(p.SessionToken) && (t.boundCaller == "" || p.Caller == "" || t.boundCaller == p.Caller) && view.InputOwner == "ai" {
			view.InputLease = t.view.InputLease
		}
		if !gui && t.view.AIHistoryProtected && p.Format == "raw" {
			c.mu.Unlock()
			return protocol.TerminalRead{}, protocol.Fail("PERMISSION_DENIED", "人工敏感协助终端仅开放安全屏幕，禁止原始历史补读")
		}
		model := t.model
		if !gui && t.aiModel != nil {
			model = t.aiModel
		}
		accessChanged := c.changed
		c.mu.Unlock()
		result := protocol.TerminalRead{Terminal: view}
		var page protocol.TerminalPage
		var changed <-chan struct{}
		var hasData bool
		if p.Format == "screen" {
			screen := model.Snapshot()
			result.Screen = &screen
			// Subscribe at the screen cursor, independent of old raw pages.
			var err error
			page, changed, err = model.Read(screen.AppliedThrough)
			if err != nil {
				// Output may overrun the ring between snapshot and subscription.
				if asError(err).Code != "CURSOR_EXPIRED" {
					return result, err
				}
				if ctx.Err() == nil {
					continue
				}
				result.WaitTimedOut = true
			}
			page.HasMore = false
			page.NextAfter = max(page.NextAfter, screen.AppliedThrough)
			if screenStart == nil {
				seq := screen.AppliedThrough
				if p.RequireNew {
					seq = p.After
				}
				screenStart = &seq
			}
			hasData = page.NextAfter > *screenStart || (!p.RequireNew && p.IdleMS > 0 && view.State != "opening")
		} else {
			var err error
			page, changed, err = model.Read(p.After)
			if err != nil {
				return result, err
			}
			result.Raw = &page
			hasData = len(page.Events) > 0
		}
		if p.Wait && !page.HasMore && view.State != "closed" {
			var silence <-chan time.Time
			if hasData && p.IdleMS > 0 {
				if quietUntil.IsZero() || page.NextAfter != observedSeq {
					quietUntil = time.Now().Add(time.Duration(p.IdleMS) * time.Millisecond)
					observedSeq = page.NextAfter
				}
				remaining := time.Until(quietUntil)
				if remaining > 0 {
					if quiet == nil {
						quiet = time.NewTimer(remaining)
					} else {
						if !quiet.Stop() {
							select {
							case <-quiet.C:
							default:
							}
						}
						quiet.Reset(remaining)
					}
					silence = quiet.C
				}
			}
			if !hasData || silence != nil {
				select {
				case <-changed:
					continue
				case <-accessChanged:
					continue
				case <-silence:
				case <-c.ctx.Done():
					return protocol.TerminalRead{}, c.ctx.Err()
				case <-ctx.Done():
					result.WaitTimedOut = true
				}
			}
		}
		if p.Format == "screen" {
			screen := model.Snapshot()
			result.Screen = &screen
		}
		c.mu.Lock()
		allowed := c.terminalReadable(t, gui, p.SessionToken, p.Caller) && (gui || t.view.WriteEpoch == view.WriteEpoch)
		c.mu.Unlock()
		if !allowed {
			return protocol.TerminalRead{}, protocol.Fail("PERMISSION_DENIED", "读取期间终端授权已撤销")
		}
		return result, nil
	}
}

func (c *Core) TerminalClose(id string, gui bool) (protocol.TerminalView, error) {
	return c.TerminalCloseFor(protocol.TerminalParams{ID: id}, gui)
}

func (c *Core) TerminalCloseFor(p protocol.TerminalParams, gui bool) (protocol.TerminalView, error) {
	return c.terminalCloseFor(p, gui, nil)
}

func (c *Core) terminalCloseFor(p protocol.TerminalParams, gui bool, auth *store.WorkspaceSession) (protocol.TerminalView, error) {
	c.mu.Lock()
	t := c.terminalState.terminals[p.ID]
	c.mu.Unlock()
	if t == nil {
		return protocol.TerminalView{}, protocol.Fail("NOT_FOUND", "终端不存在")
	}
	unlock := c.lockHostPath(t.view.HostID)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(auth, t.view.HostID); err != nil {
		return protocol.TerminalView{}, err
	}
	// Closing revokes future writes under mu/host gate and cancels I/O. It
	// must not wait for a resize or query reply holding the terminal gate.
	c.mu.Lock()
	if !gui {
		sameOwner := t.boundToken == "" || (p.SessionToken != "" && t.boundToken == sessionKey(p.SessionToken) && (t.boundCaller == "" || p.Caller == "" || t.boundCaller == p.Caller))
		if c.hostState.hosts[t.view.HostID].Policy != "auto" || !t.view.CreatedByAI || t.view.InputOwner != "ai" || t.view.AIAccess == "locked" || !sameOwner {
			c.mu.Unlock()
			return protocol.TerminalView{}, protocol.Fail("PERMISSION_DENIED", "此终端只能由人工或创建它的原 AI 会话关闭")
		}
	}
	if t.view.State == "closed" {
		view := c.terminalView(t, gui)
		c.mu.Unlock()
		return view, nil
	}
	t.view.State = "closing"
	t.view.AIAuthorized = false
	t.view.AIReadPaused = false
	t.shield.Store(false)
	t.view.BoundSession = ""
	t.view.BoundCaller = ""
	t.view.WriteEpoch++
	t.boundToken = ""
	t.boundCaller = ""
	t.view.InputLease = ""
	t.inputTail = ""
	c.invalidateTerminalRequestsLocked("", t.view.ID, "终端正在关闭，接管请求已取消")
	view := c.terminalView(t, gui)
	t.cancel()
	c.signalDomains(SnapshotDomains{Terminals: true})
	c.mu.Unlock()
	return view, nil
}

func (c *Core) TerminalResize(id string, columns, rows int) error {
	if !vtmodel.ValidSize(columns, rows) {
		return protocol.Fail("INVALID_ARGUMENT", "终端尺寸无效")
	}
	c.mu.Lock()
	t := c.terminalState.terminals[id]
	c.mu.Unlock()
	if t == nil {
		return protocol.Fail("NOT_FOUND", "终端不存在")
	}
	// Serialize WindowChange + model.Resize via resizeMu while keeping t.gate as
	// a strict leaf lock (never held across t.model.Resize -> t.model.mu), so a
	// query-reply burst in Append cannot ABBA-deadlock with runTerminal -> t.gate.
	t.resizeMu.Lock()
	defer t.resizeMu.Unlock()
	t.gate.Lock()
	c.mu.Lock()
	session, ready := t.session, t.view.State == "ready"
	c.mu.Unlock()
	if !ready {
		t.gate.Unlock()
		return protocol.Fail("CONNECTION_UNAVAILABLE", "终端未就绪")
	}
	err := sessionAction(c.ctx, session, func() error { return session.WindowChange(rows, columns) })
	t.gate.Unlock()
	if err != nil {
		c.mu.Lock()
		if t.view.State != "closed" {
			t.view.State, t.view.InputLease = "closing", ""
			c.signalDomains(SnapshotDomains{Terminals: true})
		}
		t.cancel()
		c.mu.Unlock()
		return err
	}
	c.mu.Lock()
	ready = t.view.State == "ready"
	c.mu.Unlock()
	if !ready {
		return protocol.Fail("CONNECTION_UNAVAILABLE", "终端已关闭或正在关闭")
	}
	t.outputMu.Lock()
	defer t.outputMu.Unlock()
	if err := t.model.Resize(columns, rows); err != nil {
		return err
	}
	if t.aiModel != nil {
		return t.aiModel.Resize(columns, rows)
	}
	return nil
}

// Explicit GUI action only: a new physical transport is used for future human
// terminals; existing jobs and terminals remain on their original connection.
func (c *Core) ExpandTerminalConnection(host string) (protocol.Connection, error) {
	unlock := c.lockHostPath(host)
	defer unlock()
	return c.openNew(host, true, true)
}

func (c *Core) finishTerminal(t *liveTerminal, runErr error, complete bool) {
	t.cancel()
	t.outputMu.Lock()
	if t.secretRuntime != nil {
		if b := t.secretStream.Finish(t.secretRuntime.filter(t.view.HostID), complete); len(b) > 0 {
			if err := t.appendVisible(b); err != nil {
				runErr = errors.Join(runErr, err)
				complete = false
			}
		}
	}
	t.outputMu.Unlock()
	t.model.Close()
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	t.outputMu.Lock()
	if t.aiModel != nil {
		t.aiModel.Close()
	}
	t.outputMu.Unlock()
	c.mu.Lock()
	t.view.AIAuthorized = false
	t.view.ControlMode = "human"
	t.view.BoundSession = ""
	t.view.BoundCaller = ""
	t.boundToken = ""
	t.boundCaller = ""
	t.view.WriteEpoch++
	t.view.State = "closed"
	t.view.InputLease = ""
	c.invalidateTerminalRequestsLocked("", t.view.ID, "终端已结束，接管请求已取消")
	if runErr != nil && !errors.Is(runErr, context.Canceled) {
		t.view.Error = c.secrets.safeError(asError(runErr))
	}
	history := t.history
	history.Terminal = t.view
	now := time.Now().UTC()
	history.EndedAt = &now
	c.signalDomains(SnapshotDomains{Terminals: true})
	c.mu.Unlock()
	if t.archive != nil {
		t.archive.Finish(complete)
	}
	err := c.db.SaveTerminalSession(history)
	c.mu.Lock()
	if err != nil {
		c.pruneError = "终端历史结束状态保存失败: " + err.Error()
	} else {
		t.history = history
	}
	c.signalDomains(SnapshotDomains{Terminals: true})
	c.mu.Unlock()
}

// These queries share Core.mu with terminal admission and completion.
func (s *terminalRuntime) activeCountLocked() int {
	n := 0
	for _, t := range s.terminals {
		if t.view.State != "closed" {
			n++
		}
	}
	return n
}
func (s *terminalRuntime) connectionActiveCountLocked(id string) int {
	n := 0
	for _, t := range s.terminals {
		if t.view.ConnectionID == id && t.view.State != "closed" {
			n++
		}
	}
	return n
}
func (s *terminalRuntime) connectionHasActiveLocked(id string) bool {
	for _, t := range s.terminals {
		if t.view.ConnectionID == id && t.view.State != "closed" {
			return true
		}
	}
	return false
}
func (s *terminalRuntime) hostHasActiveLocked(id string) bool {
	for _, t := range s.terminals {
		if t.view.HostID == id && t.view.State != "closed" {
			return true
		}
	}
	return false
}
func (s *terminalRuntime) forgetHostLocked(id string) {
	for key, t := range s.terminals {
		if t.view.HostID == id {
			delete(s.terminals, key)
		}
	}
}
