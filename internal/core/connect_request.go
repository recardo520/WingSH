package core

import (
	"context"
	"crypto/subtle"
	"sort"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

type connectRequest struct {
	view          protocol.ConnectRequestItem
	token         string
	configuration string
	workspace     string
	authorization *store.WorkspaceSession
	connection    string
	lastPoll      time.Time
	opening       bool
	failure       *protocol.Error
}

// Credential presence and display settings do not change a connection's identity.
func connectionConfiguration(h protocol.Host) string {
	if h.AuthMethod == "" {
		h.AuthMethod = "password"
	}
	digest, _ := protocol.Digest(struct {
		Address, User, Policy, TrustedKey string
		Port                              int
		SSH                               protocol.SSHSettings
	}{h.Address, h.User, h.Policy, h.TrustedKey, h.Port, h.SSHSettings})
	return digest
}

func (c *Core) connectConfigurationLocked(host string) string {
	h := c.hostState.hosts[host]
	return connectionConfiguration(h) + ":" + connectionConfiguration(c.hostState.hosts[h.JumpHostID])
}

func connectRequestEnded(state string) bool {
	return state == "cancelled" || state == "expired" || state == "rejected"
}

func (c *Core) expireConnectRequestsLocked(now time.Time) {
	for id, r := range c.connectionState.connectRequests {
		if !connectRequestEnded(r.view.State) && approvalPollExpired(now, r.view.ExpiresAt, r.lastPoll) {
			r.view.State = "expired"
			r.failure = protocol.Fail("CONNECT_REQUEST_EXPIRED", "连接请求已过期；原操作没有被后台执行")
			c.signalDomains(SnapshotDomains{Connections: true})
		}
		if connectRequestEnded(r.view.State) && now.Sub(r.view.ExpiresAt) > 5*time.Minute {
			delete(c.connectionState.connectRequests, id)
		}
	}
}

func (c *Core) pendingConnectRequestsLocked() []protocol.ConnectRequestItem {
	c.expireConnectRequestsLocked(time.Now())
	items := []protocol.ConnectRequestItem{}
	for _, r := range c.connectionState.connectRequests {
		if !connectRequestEnded(r.view.State) && r.view.State != "approved_once" && r.view.State != "approved_auto" {
			items = append(items, r.view)
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items
}

func (c *Core) invalidateConnectRequestsLocked(host, message string) {
	for _, r := range c.connectionState.connectRequests {
		if !connectRequestEnded(r.view.State) && (r.view.HostID == host || c.hostState.hosts[r.view.HostID].JumpHostID == host) {
			r.view.State = "cancelled"
			r.failure = protocol.Fail("CONNECT_REQUEST_INVALIDATED", message+"；请重新确认目标后继续")
		}
	}
}

func (c *Core) revokeWorkspaceConnectRequestsLocked(workspace string, hosts map[string]bool) {
	changed := false
	for _, r := range c.connectionState.connectRequests {
		if connectRequestEnded(r.view.State) || r.authorization == nil || r.authorization.WorkspaceID != workspace || hosts != nil && !hosts[r.view.HostID] {
			continue
		}
		r.view.State = "cancelled"
		r.failure = protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "项目授权已撤销或目标已移出项目，连接请求已取消")
		changed = true
	}
	if changed {
		c.signalDomains(SnapshotDomains{Connections: true})
	}
}

func (c *Core) bestConnectionLocked(host string) *liveConnection {
	var best *liveConnection
	for _, lc := range c.connectionState.connections {
		if lc.view.HostID != host || lc.view.State != "ready" || lc.conn == nil {
			continue
		}
		if best == nil || c.connectionLoadLocked(lc.view.ID) < c.connectionLoadLocked(best.view.ID) || c.connectionLoadLocked(lc.view.ID) == c.connectionLoadLocked(best.view.ID) && lc.view.ID < best.view.ID {
			best = lc
		}
	}
	return best
}

func (c *Core) connectionLoadLocked(id string) int {
	return c.jobState.connectionActiveCountLocked(id) + c.terminalState.connectionActiveCountLocked(id)
}

func (c *Core) connectRequestHostLocked(id string) (string, bool) {
	r := c.connectionState.connectRequests[id]
	if r == nil {
		return "", false
	}
	return r.view.HostID, true
}

// Caller holds Core.mu and the target host gate. The host gate guarantees that
// a matching grant cannot be revoked between the caller's authorization check
// and this state transition; this function must remain free of database I/O.
func (c *Core) validateConnectRequestLocked(id, host string, authorization *store.WorkspaceSession) error {
	if id == "" {
		return nil
	}
	c.expireConnectRequestsLocked(time.Now())
	r := c.connectionState.connectRequests[id]
	if r == nil || r.view.HostID != host {
		return protocol.Fail("CONNECT_REQUEST_EXPIRED", "连接请求不存在或不属于此主机")
	}
	if r.failure != nil {
		return r.failure
	}
	if !sameWorkspaceAuthorization(r.authorization, authorization) {
		return protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "连接请求属于不同的项目授权代次")
	}
	if r.configuration != c.connectConfigurationLocked(host) || !c.allowed(host) {
		r.view.State = "cancelled"
		r.failure = protocol.Fail("CONNECT_REQUEST_INVALIDATED", "等待期间主机身份或权限已变化")
		return r.failure
	}
	if r.view.State != "approved_once" && r.view.State != "approved_auto" {
		return protocol.Fail("AUTO_CONNECT_DISABLED", "本次连接尚未获得桌面允许")
	}
	return nil
}

// EnsureConnection never executes an operation. Each caller owns a bounded,
// cancellable waiter; ready transports may be shared without sharing waiters.
func (c *Core) EnsureConnection(ctx context.Context, p protocol.ConnectParams, caller string) (protocol.ConnectRequestResult, error) {
	return c.ensureConnection(ctx, p, caller, nil)
}

func (c *Core) ensureConnection(ctx context.Context, p protocol.ConnectParams, caller string, auth *store.WorkspaceSession) (protocol.ConnectRequestResult, error) {
	if err := ctx.Err(); err != nil {
		return protocol.ConnectRequestResult{}, err
	}
	if p.TimeoutMS == 0 {
		p.TimeoutMS = 120000
	}
	if p.TimeoutMS < 1 || p.TimeoutMS > 120000 || len(p.Method) > 128 || len(p.IdempotencyKey) > 128 || len(p.RequestID) > 128 || len(p.ResumeToken) > 128 || len(p.Host) > 128 || len(p.WorkspaceID) > 128 {
		return protocol.ConnectRequestResult{}, protocol.Fail("INVALID_ARGUMENT", "连接等待最长 120 秒，方法与幂等键最多 128 字节")
	}
	if err := c.fileScope(p.Host, p.WorkspaceID); err != nil {
		return protocol.ConnectRequestResult{}, err
	}
	unlock := c.lockHostPath(p.Host)
	defer unlock()
	if auth != nil {
		if p.WorkspaceID != auth.WorkspaceID {
			return protocol.ConnectRequestResult{}, protocol.Fail("WORKSPACE_ACCESS_DENIED", "连接请求不属于当前项目授权")
		}
		if err := c.checkWorkspaceAuthorization(auth, p.Host); err != nil {
			return protocol.ConnectRequestResult{}, err
		}
	}
	c.mu.Lock()
	if c.closed || !c.allowed(p.Host) {
		c.mu.Unlock()
		return protocol.ConnectRequestResult{}, protocol.Fail("PERMISSION_DENIED", "主机不存在、禁止 AI 访问或应用正在退出")
	}
	now := time.Now().UTC()
	c.expireConnectRequestsLocked(now)
	if c.connectionState.connectRequests == nil {
		c.connectionState.connectRequests = map[string]*connectRequest{}
	}
	var r *connectRequest
	notify := false
	if p.RequestID != "" {
		r = c.connectionState.connectRequests[p.RequestID]
		if r == nil || subtle.ConstantTimeCompare([]byte(r.token), []byte(p.ResumeToken)) != 1 || r.view.HostID != p.Host || r.view.Caller != caller || r.view.Method != p.Method || r.view.IdempotencyKey != p.IdempotencyKey || r.workspace != p.WorkspaceID || !sameWorkspaceAuthorization(r.authorization, auth) {
			c.mu.Unlock()
			return protocol.ConnectRequestResult{}, protocol.Fail("CONNECT_REQUEST_EXPIRED", "连接请求、授权代次或恢复凭据无效")
		}
	} else {
		// Keep recent cancelled IDs for deterministic recovery, but never let
		// completed CLI invocations consume the active waiter quota.
		for len(c.connectionState.connectRequests) >= 128 {
			var oldest *connectRequest
			for _, prior := range c.connectionState.connectRequests {
				if connectRequestEnded(prior.view.State) && (oldest == nil || prior.view.CreatedAt.Before(oldest.view.CreatedAt)) {
					oldest = prior
				}
			}
			if oldest == nil {
				break
			}
			delete(c.connectionState.connectRequests, oldest.view.RequestID)
		}
		if len(c.connectionState.connectRequests) >= 128 {
			c.mu.Unlock()
			return protocol.ConnectRequestResult{}, protocol.Fail("QUOTA_EXCEEDED", "连接请求已达上限，请等待旧请求过期")
		}
		state := "pending"
		for _, lc := range c.connectionState.connections {
			if lc.view.HostID == p.Host && (lc.view.State == "connecting" || lc.view.State == "awaiting_user_action") {
				state = "approved_once"
				break
			}
		}
		target := c.hostState.hosts[p.Host]
		needsReview := target.ProxyVersion != "" && !target.ProxyTrusted
		if needsReview {
			state = "pending"
		} else if target.AllowAIAutoConnect && !p.NoAutoConnect || c.bestConnectionLocked(p.Host) != nil {
			state = "approved_auto"
		}
		for _, existing := range c.connectionState.connectRequests {
			if existing.view.HostID == p.Host && existing.view.State == "pending" {
				notify = true
				break
			}
		}
		notify = state == "pending" && !notify
		r = &connectRequest{view: protocol.ConnectRequestItem{RequestID: protocol.ID("creq"), HostID: p.Host, Caller: caller, Method: p.Method, IdempotencyKey: p.IdempotencyKey, State: state, CreatedAt: now, ExpiresAt: now.Add(time.Duration(p.TimeoutMS) * time.Millisecond)}, token: protocol.ID("resume"), configuration: c.connectConfigurationLocked(p.Host), workspace: p.WorkspaceID, authorization: cloneWorkspaceAuthorization(auth)}
		c.connectionState.connectRequests[r.view.RequestID] = r
	}
	r.lastPoll = now
	if !connectRequestEnded(r.view.State) && r.configuration != c.connectConfigurationLocked(p.Host) {
		r.view.State = "cancelled"
		r.failure = protocol.Fail("CONNECT_REQUEST_INVALIDATED", "等待期间主机身份或权限已变化")
	}
	if r.view.State == "pending" && c.bestConnectionLocked(p.Host) != nil {
		r.view.State = "approved_once"
	}
	start := !connectRequestEnded(r.view.State) && r.view.State != "pending" && !r.opening
	if start {
		if best := c.bestConnectionLocked(p.Host); best != nil {
			r.connection = best.view.ID
		}
		lc := c.connectionState.connections[r.connection]
		if lc != nil && lc.view.State == "closed" {
			// GUI credential/trust completion may replace its temporary transport.
			for _, next := range c.connectionState.connections {
				if next.view.HostID == p.Host && (next.view.State == "connecting" || next.view.State == "awaiting_user_action") {
					r.connection = next.view.ID
					lc = next
					break
				}
			}
		}
		start = lc == nil
		if start {
			r.opening = true
		}
	}
	c.signalDomains(SnapshotDomains{Connections: true})
	c.mu.Unlock()
	if notify && c.notify != nil {
		c.notify("AI 请求连接主机", "请在 WingSH 选择仅本次连接、开启按需连接或拒绝。")
	}
	if start {
		v, err := c.open(p.Host, true)
		c.mu.Lock()
		r.opening = false
		if err != nil {
			r.failure = asError(err)
		} else {
			r.connection = v.ID
		}
		c.signalDomains(SnapshotDomains{Connections: true})
		c.mu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connectResultLocked(r, true), nil
}

func (c *Core) connectResultLocked(r *connectRequest, includeToken bool) protocol.ConnectRequestResult {
	v := protocol.ConnectRequestResult{Request: r.view, Error: r.failure}
	if includeToken {
		v.ResumeToken = r.token
	}
	if lc := c.connectionState.connections[r.connection]; lc != nil {
		conn := lc.view
		conn.ConnectRequestID = r.view.RequestID
		conn.ActiveChannels = c.connectionLoadLocked(conn.ID)
		v.Connection = &conn
	}
	return v
}

func (c *Core) CancelConnectRequest(p protocol.ConnectParams, caller string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.connectionState.connectRequests[p.RequestID]
	if r == nil || r.view.Caller != caller || subtle.ConstantTimeCompare([]byte(r.token), []byte(p.ResumeToken)) != 1 {
		return protocol.Fail("NOT_FOUND", "连接请求不存在")
	}
	r.view.State = "cancelled"
	r.failure = protocol.Fail("CONNECT_REQUEST_CANCELLED", "请求已取消，原操作不会继续提交")
	c.signalDomains(SnapshotDomains{Connections: true})
	return nil
}

func (c *Core) RespondConnectRequest(id, decision string) (protocol.ConnectRequestResult, error) {
	if decision != "connect_once" && decision != "connect_and_enable" && decision != "reject" {
		return protocol.ConnectRequestResult{}, protocol.Fail("INVALID_ARGUMENT", "连接决定无效")
	}
	c.mu.Lock()
	r := c.connectionState.connectRequests[id]
	if r == nil {
		c.mu.Unlock()
		return protocol.ConnectRequestResult{}, protocol.Fail("NOT_FOUND", "连接请求不存在")
	}
	host := r.view.HostID
	auth := cloneWorkspaceAuthorization(r.authorization)
	c.mu.Unlock()
	unlock := c.lockHostPath(host)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(auth, host); err != nil {
		c.mu.Lock()
		if c.connectionState.connectRequests[id] == r && !connectRequestEnded(r.view.State) {
			r.view.State = "cancelled"
			r.failure = asError(err)
			c.signalDomains(SnapshotDomains{Connections: true})
		}
		c.mu.Unlock()
		return protocol.ConnectRequestResult{}, err
	}
	c.mu.Lock()
	c.expireConnectRequestsLocked(time.Now())
	if c.closed || r.view.State != "pending" || !c.allowed(host) || r.configuration != c.connectConfigurationLocked(host) {
		c.mu.Unlock()
		return protocol.ConnectRequestResult{}, protocol.Fail("CONNECT_REQUEST_EXPIRED", "请求已结束或主机配置已变化")
	}
	c.mu.Unlock()
	if decision != "reject" {
		c.mu.Lock()
		target := c.hostState.hosts[host]
		c.mu.Unlock()
		if target.ProxyVersion != "" && !target.ProxyTrusted {
			return protocol.ConnectRequestResult{}, protocol.Fail("PROXY_REVIEW_REQUIRED", "连接授权不能替代代理信任，请先在主机设置核对代理")
		}
	}
	if err := c.db.Activity(protocol.Activity{Method: "connections.respond." + decision, HostID: host, ResourceID: id}); err != nil {
		return protocol.ConnectRequestResult{}, err
	}
	if decision == "connect_and_enable" {
		c.mu.Lock()
		c.expireConnectRequestsLocked(time.Now())
		if c.closed || r.view.State != "pending" {
			c.mu.Unlock()
			return protocol.ConnectRequestResult{}, protocol.Fail("CONNECT_REQUEST_EXPIRED", "原请求已取消或过期")
		}
		h := c.hostState.hosts[host]
		h.AllowAIAutoConnect = true
		c.mu.Unlock()
		if err := c.db.SaveHost(h); err != nil {
			return protocol.ConnectRequestResult{}, err
		}
		c.mu.Lock()
		c.hostState.hosts[host] = h
		c.signalDomains(SnapshotDomains{Hosts: true, Connections: true})
		c.mu.Unlock()
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// A cancelled waiter must never be resurrected by a delayed GUI response.
	c.expireConnectRequestsLocked(time.Now())
	if c.closed && r.view.State == "pending" {
		r.view.State = "cancelled"
		r.failure = protocol.Fail("CONNECT_REQUEST_CANCELLED", "应用正在退出，原操作不会继续提交")
	}
	if r.view.State != "pending" {
		// The user's persistent preference may already have committed. Report
		// the actual ended waiter without implying that preference was rolled
		// back; never reauthorize or submit the cancelled operation.
		if decision == "connect_and_enable" {
			c.signalDomains(SnapshotDomains{Connections: true})
			return c.connectResultLocked(r, false), nil
		}
		return protocol.ConnectRequestResult{}, protocol.Fail("CONNECT_REQUEST_EXPIRED", "原请求已取消或过期")
	}
	r.view.State = "approved_once"
	if decision == "connect_and_enable" {
		r.view.State = "approved_auto"
	}
	if decision == "reject" {
		r.view.State = "rejected"
		r.failure = protocol.Fail("PERMISSION_DENIED", "用户拒绝本次连接")
	}
	c.signalDomains(SnapshotDomains{Connections: true})
	return c.connectResultLocked(r, false), nil
}

// Only trust explicitly accepted for the transport shared by these waiters may
// advance their identity snapshot. All other pending identities are invalidated.
func (c *Core) acceptRequestTrustLocked(host, connection string) {
	for _, r := range c.connectionState.connectRequests {
		if connectRequestEnded(r.view.State) || r.view.HostID != host && c.hostState.hosts[r.view.HostID].JumpHostID != host {
			continue
		}
		if r.connection == connection {
			r.configuration = c.connectConfigurationLocked(r.view.HostID)
		} else {
			r.view.State = "cancelled"
			r.failure = protocol.Fail("CONNECT_REQUEST_INVALIDATED", "主机信任已变化")
		}
	}
}

func (c *Core) appendPendingConnectionsLocked(items []protocol.PendingItem, workspace string, allowed map[string]bool, now time.Time) []protocol.PendingItem {
	for _, r := range c.connectionState.connectRequests {
		if r.workspace == workspace && allowed[r.view.HostID] && r.view.State == "pending" && !approvalPollExpired(now, r.view.ExpiresAt, r.lastPoll) {
			items = append(items, protocol.PendingItem{Kind: "connection_request", ID: r.view.RequestID, HostID: r.view.HostID, State: "pending"})
		}
	}
	return items
}

func approvalPollExpired(now, expires, lastPoll time.Time) bool {
	return now.After(expires) || now.Sub(lastPoll) > 20*time.Second
}
