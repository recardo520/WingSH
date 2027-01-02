package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"

	"wingsh/internal/buildinfo"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

// RPC is the complete AI surface. GUI administration deliberately has no method
// in this dispatcher, regardless of caller labels or request parameters.
func (c *Core) RPC(ctx context.Context, req protocol.Request) (r protocol.Response) {
	done, ok := c.BeginRequest()
	if !ok {
		return protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID, Error: protocol.Fail("RESOURCE_BUSY", "应用正在退出")}
	}
	defer done()
	ctx, releaseAliases := privacyAliasContext(ctx)
	defer releaseAliases()
	ctx = c.privacyRequestContext(ctx)
	r = protocol.Response{ProtocolVersion: protocol.Version, RequestID: req.RequestID}
	protection := c.secrets.guard.Load()
	defer func() { r.Error = c.secrets.safeError(r.Error) }()
	defer func() {
		if r.OK && req.Method == "workspaces.resolve" {
			if result, ok := r.Data.(protocol.WorkspaceAccessResult); ok && result.Workspace != nil {
				current, err := c.workspaceForSession(req)
				if err != nil {
					r.OK, r.Data, r.Error = false, nil, asError(err)
				} else if current.ID != result.Workspace.ID {
					r.OK, r.Data, r.Error = false, nil, protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "项目授权已变化，请重新确认")
				} else {
					result.Workspace = c.visibleWorkspace(current)
					r.Data = result
				}
			}
		}
		if r.OK && workspaceRPCRead(req.Method) {
			scoped, _, err := c.scopeWorkspaceRPC(ctx, req)
			if err != nil {
				r.OK, r.Data, r.Error = false, nil, asError(err)
			} else {
				req = scoped
			}
		}
		r.Error = c.secrets.safeError(r.Error)
		c.redactResponse(ctx, &r, req)
		if r.OK && workspaceRPCRead(req.Method) && c.secrets.guard.Load() != protection {
			r.OK, r.Data, r.Error = false, nil, protocol.Fail("REDACTION_CONFIG_CHANGED", "机密保护已变化，请重新读取")
		}
		if !r.OK {
			c.commitPrivacyResponse(ctx, false)
			return
		}
		if workspaceRPCRead(req.Method) {
			if err := c.checkWorkspaceResponse(ctx, req, r.Data); err != nil {
				r.OK, r.Data, r.Error = false, nil, asError(err)
			}
		}
		if job, ok := r.Data.(protocol.Job); r.OK && ok && protocol.IsSubmission(req.Method) {
			// Recheck the receipt owner, not a possibly retired input connection.
			c.mu.Lock()
			allowed := c.allowed(job.HostID)
			c.mu.Unlock()
			if !allowed {
				r.OK, r.Data, r.Error = false, nil, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
			} else if err := c.checkWorkspaceAuthorization(workspaceAuthorization(ctx), job.HostID); err != nil {
				r.OK, r.Data, r.Error = false, nil, asError(err)
			}
		}
		if r.OK {
			if err := c.checkWorkspaceGrant(workspaceAuthorization(ctx)); err != nil {
				r.OK, r.Data, r.Error = false, nil, asError(err)
			}
		}
		if read, ok := r.Data.(protocol.TerminalRead); r.OK && ok {
			// Only the screen actually released to this session can satisfy the
			// post-handoff read barrier. Recheck even if projection was a cache hit.
			p := protocol.TerminalParams{SessionToken: req.SessionToken, Caller: req.Caller}
			state := privacyState{epoch: read.PrivacyEpoch}
			state.config.Revision = read.PrivacyRevision
			valid, err := c.confirmTerminalRead(ctx, p, read, state, read.Screen != nil)
			if err != nil {
				r.OK, r.Data, r.Error = false, nil, asError(err)
			} else if !valid {
				r.OK, r.Data, r.Error = false, nil, protocol.Fail("REDACTION_CONFIG_CHANGED", "终端隐私配置已变化，请重新读取屏幕")
			}
		}
		if r.OK {
			c.commitPrivacyResponse(ctx, true)
		}
	}()
	if req.ProtocolVersion != protocol.Version {
		r.Error = protocol.Fail("PROTOCOL_MISMATCH", "IPC 协议版本不匹配，请同步更新 Desktop 和 CLI")
		return r
	}
	if req.RequestID == "" || len(req.RequestID) > 128 {
		r.Error = protocol.Fail("INVALID_ARGUMENT", "缺少或无效的 request_id")
		return r
	}
	if req.Caller == "" {
		req.Caller = "unspecified"
	}
	if !callerName.MatchString(req.Caller) {
		r.Error = protocol.Fail("INVALID_ARGUMENT", "caller 只允许 1–64 位字母、数字、下划线、点和连字符")
		return r
	}
	if len(req.Method) > 128 {
		r.Error = protocol.Fail("INVALID_ARGUMENT", "method 过长")
		return r
	}
	data, err := c.dispatchWithAuthorizationCapture(ctx, req, &ctx)
	if req.Method != "status" {
		var params protocol.ListParams
		_ = json.Unmarshal(req.Params, &params)
		activity := protocol.Activity{RequestID: req.RequestID, Caller: req.Caller, Method: req.Method, ResourceID: params.ID, HostID: params.HostID}
		if strings.HasPrefix(req.Method, "k8s.") {
			activity.ResourceID, activity.HostID = "", ""
			if auth := workspaceAuthorization(ctx); auth != nil {
				activity.ResourceID = auth.WorkspaceID
			}
		}
		if req.Method == "connections.open" {
			var target struct {
				Host string `json:"host"`
			}
			if json.Unmarshal(req.Params, &target) == nil {
				activity.HostID = target.Host
			}
		}
		switch v := data.(type) {
		case protocol.TerminalView:
			activity.ResourceID, activity.HostID = v.ID, v.HostID
		case protocol.TerminalAttachResult:
			if v.Terminal != nil {
				activity.ResourceID, activity.HostID = v.Terminal.ID, v.Terminal.HostID
			} else if v.Request != nil {
				activity.ResourceID, activity.HostID = v.Request.TerminalID, v.Request.HostID
			}
		case protocol.TerminalRead:
			activity.ResourceID, activity.HostID = v.Terminal.ID, v.Terminal.HostID
			if v.Raw != nil {
				activity.After, activity.DeliveredThrough = params.After, v.Raw.NextAfter
			}
			if v.Screen != nil {
				activity.DeliveredThrough = v.Screen.AppliedThrough
			}
		case protocol.Job:
			activity.ResourceID, activity.HostID = v.ID, v.HostID
		case protocol.Connection:
			activity.ResourceID, activity.HostID = v.ID, v.HostID
		case protocol.OutputPage:
			activity.After = params.After
			if v.Redacted {
				// A caller may jump ahead of the classified prefix. Its cursor
				// is not evidence that undetected output has been delivered.
				if len(v.Events) > 0 {
					activity.DeliveredThrough = v.Events[len(v.Events)-1].Seq
				}
			} else {
				activity.DeliveredThrough = v.NextAfter
			}
		}
		if err != nil {
			activity.ErrorCode = asError(err).Code
		}
		var auditErr error
		if req.Method == "jobs.cancel" || req.Method == "terminals.close" {
			c.mu.Lock()
			auditErr = c.queueActivityAudit(activity)
			c.mu.Unlock()
		} else {
			auditErr = c.db.Activity(activity)
		}
		if auditErr != nil {
			c.mu.Lock()
			c.storageError = auditErr.Error()
			c.signal()
			c.mu.Unlock()
			// The admission audit is atomic with the job. This separate activity
			// failure must not overwrite a committed receipt or a business error.
			if err == nil {
				warning := protocol.Fail("STORAGE_UNAVAILABLE", "任务已受理，但调用审计写入失败，已停止受理新任务。请按原任务 ID 或幂等键查询，勿重新提交")
				switch v := data.(type) {
				case protocol.Job:
					if v.ID != "" && (protocol.IsSubmission(req.Method) || req.Method == "jobs.status" || req.Method == "jobs.wait") {
						v.AuditWarning = warning
						r.OK, r.Data = true, v
						return r
					}
				case protocol.Page[protocol.Job]:
					if req.Method == "jobs.list" && params.IdempotencyKey != "" && len(v.Items) == 1 && v.Items[0].IdempotencyKey == params.IdempotencyKey {
						v.Items[0].AuditWarning = warning
						r.OK, r.Data = true, v
						return r
					}
				}
				err = protocol.Fail("STORAGE_UNAVAILABLE", "无法记录调用审计，已停止受理新任务")
			}
		}
	}
	if err != nil {
		r.Error = asError(err)
	} else {
		r.OK = true
		r.Data = data
	}
	return r
}
func (c *Core) dispatch(ctx context.Context, req protocol.Request) (any, error) {
	return c.dispatchWithAuthorizationCapture(ctx, req, nil)
}

func (c *Core) dispatchWithAuthorizationCapture(ctx context.Context, req protocol.Request, captured *context.Context) (any, error) {
	if err := c.registerCLISession(req); err != nil {
		return nil, err
	}
	if req.Method == "workspaces.resolve" {
		p, err := protocol.Decode[protocol.WorkspaceAccessParams](req.Params)
		if err != nil {
			return nil, err
		}
		return c.ResolveWorkspaceAccess(ctx, req, p)
	}
	var workspace protocol.Workspace
	if c.secrets.locked() && req.Method != "status" {
		return nil, secretLocked()
	}
	if req.Method != "status" {
		if !workspaceRPCMethod(req.Method) {
			return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "不提供此 AI 方法: "+req.Method)
		}
		var err error
		req, workspace, err = c.scopeWorkspaceRPC(ctx, req)
		if err != nil {
			return nil, err
		}
		ctx, err = c.authorizeWorkspaceRequest(ctx, req, workspace.ID)
		if err != nil {
			return nil, err
		}
		if captured != nil {
			*captured = ctx
		}
	}
	if req.Method == "connections.ensure" || req.Method == "connections.cancel_request" {
		p, err := protocol.Decode[protocol.ConnectParams](req.Params)
		if err != nil {
			return nil, err
		}
		if req.Method == "connections.cancel_request" {
			return struct{}{}, c.CancelConnectRequest(p, req.Caller)
		}
		return c.ensureConnection(ctx, p, req.Caller, workspaceAuthorization(ctx))
	}
	if req.Method == "k8s.clusters" {
		bindings, err := c.db.KubeBindings(workspace.ID)
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(bindings, func(b protocol.KubeBinding) bool {
			return b.ReadPolicy == "deny" && b.LogPolicy == "deny" && b.TerminalPolicy == "deny" && b.ScalePolicy == "deny" && b.MutationPolicy == "deny"
		}), nil
	}
	switch req.Method {
	case "k8s.mutate":
		p, err := protocol.Decode[protocol.KubeMutationRequest](req.Params)
		if err != nil {
			return nil, err
		}
		if p.Query.WorkspaceID != "" && p.Query.WorkspaceID != workspace.ID {
			return nil, protocol.Fail("WORKSPACE_ACCESS_DENIED", "Resource is outside this project")
		}
		p.Query.WorkspaceID = workspace.ID
		return c.mutateKube(ctx, p, req.Caller)
	case "k8s.mutation_receipt":
		p, err := protocol.Decode[struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		}](req.Params)
		if err != nil {
			return nil, err
		}
		if p.Key != "" {
			p.ID = mutationID(workspace.ID, p.Key)
		}
		return c.kubeMutationStatus(workspace.ID, p.ID)
	case "k8s.scale":
		p, err := protocol.Decode[protocol.KubeScaleRequest](req.Params)
		if err != nil {
			return nil, err
		}
		p.WorkspaceID = workspace.ID
		return c.scaleKube(ctx, p, req.Caller, "")
	case "k8s.receipt":
		p, err := protocol.Decode[struct {
			ID  string `json:"id"`
			Key string `json:"key"`
		}](req.Params)
		if err != nil {
			return nil, err
		}
		if p.Key != "" {
			p.ID = receiptID(workspace.ID, p.Key)
		}
		return c.scaleStatus(workspace.ID, p.ID)
	case "k8s.open":
		q, err := protocol.Decode[protocol.KubeQuery](req.Params)
		if err != nil {
			return nil, err
		}
		q.WorkspaceID = workspace.ID
		return c.openClusterStream(ctx, q, req.Caller, true)
	case "k8s.stream":
		p, err := protocol.Decode[protocol.KubeStreamRequest](req.Params)
		if err != nil {
			return nil, err
		}
		p.WorkspaceID = workspace.ID
		return c.clusterAction(ctx, p, true)
	case "k8s.read":
		q, err := protocol.Decode[protocol.KubeQuery](req.Params)
		if err != nil {
			return nil, err
		}
		q.WorkspaceID = workspace.ID
		return c.readKube(ctx, q, req.Caller, true)
	}
	if strings.HasPrefix(req.Method, "secrets.") {
		return c.secretRPC(ctx, req)
	}
	if strings.HasPrefix(req.Method, "file.upload.") {
		p, e := protocol.Decode[protocol.UploadParams](req.Params)
		if e != nil {
			return nil, e
		}
		if req.SessionToken != "" {
			ctx = context.WithValue(ctx, uploadSessionKey{}, sessionKey(req.SessionToken))
		}
		return c.FileUpload(ctx, req.Method, p, req.Caller, false)
	}
	if strings.HasPrefix(req.Method, "file.") {
		p, e := protocol.Decode[protocol.FileParams](req.Params)
		if e != nil {
			return nil, e
		}
		switch req.Method {
		case "file.privileged":
			return c.startPrivilegedFile(ctx, p, req.Caller)
		case "file.read":
			return c.FileRead(ctx, p, false)
		case "file.change.create":
			return c.FileCreate(ctx, p, req.Caller, false)
		case "file.rollback":
			return c.FileRollback(ctx, p, req.Caller, false)
		}
		return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "未知文件操作")
	}

	if strings.HasPrefix(req.Method, "reports.") {
		p, err := protocol.Decode[protocol.ReportParams](req.Params)
		if err != nil {
			return nil, err
		}
		switch req.Method {
		case "reports.start":
			return c.ReportStart(ctx, p, false)
		case "reports.read":
			return c.ReportRead(ctx, p, false)
		case "reports.close":
			c.ReportClose(p.ID, false)
			return struct{}{}, nil
		default:
			return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "不提供此导出操作")
		}
	}
	switch req.Method {
	case "inspect.pulse":
		p, e := protocol.Decode[protocol.PulseParams](req.Params)
		if e != nil {
			return nil, e
		}
		return c.Pulse(ctx, p, false)
	case "status":
		w, accessErr := c.workspaceForSession(req)
		c.mu.Lock()
		defer c.mu.Unlock()
		health := map[string]any{"build_id": buildinfo.ID, "app_version": protocol.AppVersion, "protocol_major": 1, "protocol_minor": 2, "capabilities": []string{"exec-stdin-v1", "terminals-screen", "terminals-raw", "terminal-leases", "terminal-history-screen", "terminal-collaboration", "terminal-attach", "connection-requests", "ssh-auth", "ssh-jump", "password-session", "jobs-idempotency", "jobs-wait", "jobs-output", "jobs-cancel", "gui-approval", "workspaces", "structured-inspection", "script-risk-hints", "redacted-reports", "project-secrets", "secret-request-lookup", "secret-target-grants", "secrets-saved-only", "agent-recovery-v2", "terminal-open-review", "k8s-auth-review-v1", protocol.SudoCapability, protocol.FilePrivilegeCapability, protocol.CredentialUseCapability, protocol.PendingCapability, protocol.KubeCapability, protocol.KubeOpsCapability, protocol.KubePolicyCapability, protocol.KubeResourceCapability}, "sleep_inhibited": c.sleepState.sleepHeld, "sleep_error": c.sleepState.sleepError, "prune_error": c.pruneError, "storage_error": c.storageError, "accepting_jobs": !c.closed && c.storageError == ""}
		// Health only observes an existing binding. Directory matching belongs
		// to workspaces.resolve and may create an approval request.
		health["directory_checked"] = false
		health["project_authorized"] = accessErr == nil
		if accessErr == nil {
			connections, terminals := 0, 0
			for _, lc := range c.connectionState.connections {
				if slices.Contains(w.HostIDs, lc.view.HostID) && c.allowed(lc.view.HostID) {
					connections++
				}
			}
			for _, t := range c.terminalState.terminals {
				if slices.Contains(w.HostIDs, t.view.HostID) && c.terminalDiscoverable(t, false) && t.view.State != "closed" {
					terminals++
				}
			}
			health["workspace_id"], health["workspace_name"] = w.ID, w.Name
			health["connection_count"], health["active_terminal_count"] = connections, terminals
		}
		return health, nil
	case "jobs.start":
		p, e := protocol.Decode[protocol.StartParams](req.Params)
		if e != nil {
			return nil, e
		}
		if p.FileApply != nil && p.FileApply.ProjectSecret {
			return nil, secretDenied()
		}
		return c.startAuthorized(p, req.Caller, workspaceAuthorization(ctx))
	case "connections.open":
		var p struct {
			Host string `json:"host"`
		}
		if e := json.Unmarshal(req.Params, &p); e != nil {
			return nil, protocol.Fail("INVALID_ARGUMENT", "参数格式错误")
		}
		return c.openAuthorized(p.Host, false, workspaceAuthorization(ctx))
	}
	if req.Method == "terminals.attach" || req.Method == "terminals.cancel_attach" {
		p, err := protocol.Decode[protocol.TerminalAttachParams](req.Params)
		if err != nil {
			return nil, err
		}
		p.Caller, p.SessionID, p.SessionToken = req.Caller, req.SessionID, req.SessionToken
		if req.Method == "terminals.cancel_attach" {
			return c.CancelTerminalAttachResult(p)
		}
		return c.TerminalAttach(ctx, p)
	}
	if strings.HasPrefix(req.Method, "terminals.") && req.Method != "terminals.list" {
		p, err := protocol.Decode[protocol.TerminalParams](req.Params)
		if err != nil {
			return nil, err
		}
		p.Caller, p.SessionID, p.SessionToken = req.Caller, req.SessionID, req.SessionToken
		switch req.Method {
		case "terminals.session":
			return c.TerminalSession(p)
		case "terminals.open":
			if p.SessionToken == "" {
				return nil, protocol.Fail("SESSION_REQUIRED", "创建 AI 终端需要独立的对话身份，请沿用本次对话的 --session")
			}
			return c.terminalOpen(p, false, workspaceAuthorization(ctx))
		case "terminals.read":
			return c.TerminalRead(ctx, p, false)
		case "terminals.write":
			return c.terminalInput(p, false, workspaceAuthorization(ctx))
		case "terminals.close":
			return c.terminalCloseFor(p, false, workspaceAuthorization(ctx))
		default:
			return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "不提供此终端操作")
		}
	}
	p, e := protocol.Decode[protocol.ListParams](req.Params)
	if e != nil {
		return nil, e
	}
	if p.TimeoutMS == 0 {
		p.TimeoutMS = 60000
	}
	if p.TimeoutMS < 0 || p.TimeoutMS > 120000 {
		return nil, protocol.Fail("INVALID_ARGUMENT", "等待超时范围为 1ms–120s")
	}
	switch req.Method {
	case "pending.list":
		return c.pendingPage(ctx, workspace, p)
	case "workspaces.list":
		items, err := c.Workspaces(false)
		if err != nil {
			return nil, err
		}
		items = slices.DeleteFunc(items, func(w protocol.Workspace) bool { return w.ID != workspace.ID })
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		return paginate(items, p, func(w protocol.Workspace) string { return w.ID })
	case "hosts.list":
		c.mu.Lock()
		defer c.mu.Unlock()
		hosts := []protocol.Host{}
		for _, h := range c.hostState.hosts {
			if slices.Contains(workspace.HostIDs, h.ID) && c.allowed(h.ID) {
				hosts = append(hosts, c.credentialViewLocked(h))
			}
		}
		sort.Slice(hosts, func(i, j int) bool { return hosts[i].ID < hosts[j].ID })
		return paginate(hosts, p, func(h protocol.Host) string { return h.ID })
	case "terminals.list":
		return c.TerminalList(p, false)
	case "connections.list":
		c.mu.Lock()
		defer c.mu.Unlock()
		items := []protocol.Connection{}
		for _, lc := range c.connectionState.connections {
			if slices.Contains(workspace.HostIDs, lc.view.HostID) && c.allowed(lc.view.HostID) && (p.HostID == "" || p.HostID == lc.view.HostID) {
				v := lc.view
				v.ActiveChannels = c.connectionLoadLocked(v.ID)
				items = append(items, v)
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
		return paginate(items, p, func(v protocol.Connection) string { return v.ID })
	case "connections.status", "connections.wait":
		waitCtx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutMS)*time.Millisecond)
		defer cancel()
		return c.Connection(waitCtx, p, req.Method == "connections.wait")
	case "connections.close":
		return c.CloseConnection(p.ID, false)
	case "jobs.list":
		scope, err := c.workspaceHostSet(p.WorkspaceID)
		if err != nil {
			return nil, err
		}
		c.mu.Lock()
		allowed := c.hostsAllowed()
		c.mu.Unlock()
		if scope != nil {
			filtered := []string{}
			for _, id := range allowed {
				if scope[id] {
					filtered = append(filtered, id)
				}
			}
			allowed = filtered
		}
		page, err := c.db.JobsContext(ctx, p, allowed)
		if err == nil && len(page.Items) == 0 && p.IdempotencyKey != "" && p.PageToken == "" && p.State == "" {
			prior, lookupErr := c.db.ByKey(p.IdempotencyKey)
			if lookupErr != nil && !store.IsNotFound(lookupErr) {
				return nil, lookupErr
			}
			if lookupErr == nil && prior.Purged && slices.Contains(allowed, prior.HostID) && (p.HostID == "" || p.HostID == prior.HostID) {
				return nil, protocol.Fail("JOB_PURGED", "任务已清理，幂等键仍保留；请勿换键重跑")
			}
		}
		return page, err
	case "jobs.status", "jobs.wait":
		waitCtx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutMS)*time.Millisecond)
		defer cancel()
		return c.Job(waitCtx, p, req.Method == "jobs.wait", false)
	case "jobs.cancel":
		if p.WorkspaceID != "" {
			if _, err := c.Job(ctx, p, false, false); err != nil {
				return nil, err
			}
		}
		return c.Cancel(p.ID, false)
	case "jobs.output":
		return c.outputContext(ctx, p, false)
	default:
		return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", "当前阶段未提供此方法: "+req.Method)
	}
}
func paginate[T any](items []T, p protocol.ListParams, id func(T) string) (protocol.Page[T], error) {
	result := protocol.Page[T]{Items: []T{}}
	if p.Limit == 0 {
		p.Limit = 50
	}
	if p.Limit < 1 || p.Limit > 200 {
		return result, protocol.Fail("INVALID_ARGUMENT", "limit 必须在 1–200 之间")
	}
	cursor := ""
	if p.PageToken != "" {
		b, e := base64.RawURLEncoding.DecodeString(p.PageToken)
		if e != nil {
			return result, protocol.Fail("INVALID_ARGUMENT", "分页游标无效")
		}
		cursor = string(b)
	}
	for _, item := range items {
		if id(item) <= cursor {
			continue
		}
		if len(result.Items) == p.Limit {
			last := result.Items[len(result.Items)-1]
			result.NextPageToken = base64.RawURLEncoding.EncodeToString([]byte(id(last)))
			break
		}
		result.Items = append(result.Items, item)
	}
	return result, nil
}
