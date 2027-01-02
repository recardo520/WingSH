package core

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"

	"wingsh/internal/protocol"
)

// Enumerating the AI surface here makes new methods fail closed until their
// project targets have been reviewed. GUI calls do not pass through this gate.
func workspaceRPCMethod(method string) bool {
	switch method {
	case "file.privileged", "k8s.mutate", "k8s.mutation_receipt":
		return true
	case "k8s.scale", "k8s.receipt", "k8s.open", "k8s.stream", "k8s.clusters", "k8s.read", "pending.list", "workspaces.list", "hosts.list", "connections.list", "connections.open", "connections.ensure", "connections.cancel_request", "connections.status", "connections.wait", "connections.close",
		"jobs.start", "jobs.list", "jobs.status", "jobs.wait", "jobs.cancel", "jobs.output",
		"terminals.list", "terminals.attach", "terminals.cancel_attach", "terminals.session", "terminals.open", "terminals.read", "terminals.write", "terminals.close",
		"secrets.request", "secrets.list", "secrets.apply", "file.read", "file.change.create", "file.rollback", "file.upload.init", "file.upload.status", "file.upload.chunk", "file.upload.abort", "file.upload.commit",
		"inspect.pulse", "reports.start", "reports.read", "reports.close":
		return true
	}
	return false
}

func workspaceRPCRead(method string) bool {
	switch method {
	case "k8s.mutate", "k8s.mutation_receipt":
		return true
	case "k8s.scale", "k8s.receipt", "k8s.open", "k8s.stream", "k8s.clusters", "k8s.read", "pending.list", "secrets.list", "secrets.request", "workspaces.list", "hosts.list", "connections.list", "connections.status", "connections.wait", "jobs.list", "jobs.status", "jobs.wait", "jobs.output", "terminals.list", "terminals.session", "terminals.read", "file.read", "file.upload.status", "inspect.pulse", "reports.start", "reports.read":
		return true
	}
	return false
}

func (c *Core) scopeWorkspaceRPC(ctx context.Context, req protocol.Request) (protocol.Request, protocol.Workspace, error) {
	w, err := c.workspaceForSession(req)
	if err != nil {
		return req, w, err
	}
	p, err := protocol.Decode[struct {
		WorkspaceID  string `json:"workspace_id"`
		HostID       string `json:"host_id"`
		Host         string `json:"host"`
		ConnectionID string `json:"connection_id"`
		ID           string `json:"id"`
		UploadID     string `json:"upload_id"`
		RequestID    string `json:"request_id"`
	}](req.Params)
	if err != nil {
		return req, w, err
	}
	denied := func() error {
		return protocol.Fail("WORKSPACE_ACCESS_DENIED", "目标不在此 AI 会话获授权的项目内；跨项目访问须在 WingSH 桌面授权")
	}
	if p.WorkspaceID != "" && p.WorkspaceID != w.ID {
		return req, w, denied()
	}
	checkHost := func(host string) error {
		if !slices.Contains(w.HostIDs, host) {
			return denied()
		}
		return nil
	}
	if p.HostID != "" {
		if err = checkHost(p.HostID); err != nil {
			return req, w, err
		}
	}
	if p.Host != "" {
		if err = checkHost(p.Host); err != nil {
			return req, w, err
		}
	}
	connectionID := p.ConnectionID
	switch req.Method {
	case "connections.status", "connections.wait", "connections.close":
		connectionID = p.ID
	}
	if connectionID != "" {
		c.mu.Lock()
		lc := c.connectionState.connections[connectionID]
		host := ""
		if lc != nil {
			host = lc.view.HostID
		}
		c.mu.Unlock()
		if lc == nil {
			return req, w, protocol.Fail("NOT_FOUND", "连接不存在或已移除")
		}
		if err = checkHost(host); err != nil {
			return req, w, err
		}
	}
	switch req.Method {
	case "jobs.status", "jobs.wait", "jobs.cancel", "jobs.output":
		if _, err = c.Job(ctx, protocol.ListParams{ID: p.ID, WorkspaceID: w.ID}, false, false); err != nil {
			return req, w, err
		}
	case "connections.cancel_request":
		c.mu.Lock()
		host, exists := c.connectRequestHostLocked(p.RequestID)
		c.mu.Unlock()
		if !exists {
			return req, w, protocol.Fail("NOT_FOUND", "连接请求不存在或已移除")
		}
		if err = checkHost(host); err != nil {
			return req, w, err
		}
	case "terminals.read", "terminals.write", "terminals.close", "terminals.session", "terminals.attach":
		if p.ID != "" {
			c.mu.Lock()
			t := c.terminalState.terminals[p.ID]
			host := ""
			if t != nil {
				host = t.view.HostID
			}
			c.mu.Unlock()
			if t == nil {
				saved, e := c.db.TerminalSession(ctx, p.ID)
				if e != nil {
					return req, w, e
				}
				host = saved.Terminal.HostID
			}
			if err = checkHost(host); err != nil {
				return req, w, err
			}
		}
	case "terminals.cancel_attach":
		c.mu.Lock()
		r := c.terminalState.terminalAttachRequests[p.RequestID]
		host := ""
		if r != nil {
			host = r.view.HostID
		}
		c.mu.Unlock()
		if r == nil {
			return req, w, protocol.Fail("NOT_FOUND", "终端接管请求不存在或已移除")
		}
		if err = checkHost(host); err != nil {
			return req, w, err
		}
	case "file.rollback":
		r, e := c.db.FileRecord(p.ID)
		if e != nil {
			return req, w, e
		}
		if err = checkHost(r.HostID); err != nil {
			return req, w, err
		}
	case "file.upload.status", "file.upload.chunk", "file.upload.abort", "file.upload.commit":
		r, e := c.db.Upload(p.UploadID)
		if e != nil {
			return req, w, e
		}
		if err = checkHost(r.View.HostID); err != nil {
			return req, w, err
		}
	case "reports.read", "reports.close":
		r := c.reportState.get(p.ID)
		if r == nil || r.gui || r.workspace != w.ID {
			return req, w, denied()
		}
		if _, e := c.reportJobs(ctx, r.jobs, w.ID, false); e != nil {
			return req, w, e
		}
	}
	// All existing resource checks receive the server's binding. Omitting or
	// forging workspace_id therefore cannot broaden a request's scope.
	raw := bytes.TrimSpace(req.Params)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}
	if raw[0] != '{' {
		return req, w, protocol.Fail("INVALID_ARGUMENT", "参数必须为 JSON 对象")
	}
	// Preserve member order: sorting an arbitrary JSON map could change which
	// duplicate/case-insensitive resource field wins between validation and use.
	params := append([]byte(nil), raw[:len(raw)-1]...)
	if len(bytes.TrimSpace(raw[1:len(raw)-1])) > 0 {
		params = append(params, ',')
	}
	encoded, _ := json.Marshal(w.ID)
	params = append(params, `"workspace_id":`...)
	params = append(params, encoded...)
	req.Params = append(params, '}')
	return req, w, nil
}

// This runs after privacy projection, which can involve slow model inference.
// A revoked grant or removed host cannot publish a stale in-flight read.
func (c *Core) checkWorkspaceResponse(ctx context.Context, req protocol.Request, data any) error {
	if err := c.checkWorkspaceGrant(workspaceAuthorization(ctx)); err != nil {
		return err
	}
	_, w, err := c.scopeWorkspaceRPC(ctx, req)
	if err != nil {
		return err
	}
	hosts := []string{}
	switch v := data.(type) {
	case protocol.KubeScale:
		_, e := c.scaleStatus(w.ID, v.ID)
		return e
	case protocol.KubeStream:
		if v.State == "closed" {
			return nil
		}
		op, e := c.clusterLookup(ctx, protocol.KubeStreamRequest{WorkspaceID: w.ID, ID: v.ID}, true)
		if e != nil {
			return e
		}
		if !c.clusterPrivacyValid(op.stream) {
			return protocol.Fail("REDACTION_CONFIG_CHANGED", "Protection settings changed")
		}
		return c.checkKube(op)
	case protocol.KubeResult:
		q, e := protocol.Decode[protocol.KubeQuery](req.Params)
		if e != nil {
			return e
		}
		q.WorkspaceID = w.ID
		_, _, e = c.kubeTarget(q, true)
		return e
	case []protocol.KubeBinding:
		current, e := c.db.KubeBindings(w.ID)
		if e != nil {
			return e
		}
		for _, b := range v {
			if !slices.ContainsFunc(current, func(other protocol.KubeBinding) bool { return sameKubeBinding(b, other) }) {
				return protocol.Fail("PERMISSION_DENIED", "Cluster bindings changed")
			}
		}
	case protocol.Page[protocol.PendingItem]:
		for _, item := range v.Items {
			if item.HostID != "" {
				hosts = append(hosts, item.HostID)
			}
		}
	case protocol.Page[protocol.Host]:
		for _, h := range v.Items {
			hosts = append(hosts, h.ID)
		}
	case protocol.Page[protocol.Connection]:
		for _, item := range v.Items {
			hosts = append(hosts, item.HostID)
		}
	case protocol.Page[protocol.TerminalView]:
		for _, item := range v.Items {
			hosts = append(hosts, item.HostID)
		}
	case protocol.Page[protocol.Job]:
		for _, item := range v.Items {
			hosts = append(hosts, item.HostID)
		}
	case protocol.Page[protocol.Workspace]:
		for _, item := range v.Items {
			if item.ID != w.ID {
				return protocol.Fail("WORKSPACE_ACCESS_DENIED", "项目授权已变化，请重新读取")
			}
			hosts = append(hosts, item.HostIDs...)
		}
	case protocol.Connection:
		hosts = append(hosts, v.HostID)
	case protocol.Job:
		hosts = append(hosts, v.HostID)
	case protocol.TerminalRead:
		hosts = append(hosts, v.Terminal.HostID)
	case protocol.TerminalView:
		hosts = append(hosts, v.HostID)
	case protocol.SecretStatus:
		if v.HostID != "" {
			hosts = append(hosts, v.HostID)
		}
	case protocol.FilePage:
		hosts = append(hosts, v.HostID)
	case protocol.Pulse:
		hosts = append(hosts, v.HostID)
	case protocol.UploadView:
		hosts = append(hosts, v.HostID)
	}
	// A host can become deny while a projection is in flight. Project
	// membership alone is not sufficient for any resource, including lists.
	if len(hosts) > 0 {
		c.mu.Lock()
		defer c.mu.Unlock()
		for _, host := range hosts {
			if !c.allowed(host) {
				return protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
			}
		}
	}
	for _, host := range hosts {
		if !slices.Contains(w.HostIDs, host) {
			return protocol.Fail("WORKSPACE_ACCESS_DENIED", "项目关联主机已变化，请重新读取")
		}
	}
	return nil
}
