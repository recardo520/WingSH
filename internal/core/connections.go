package core

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

// connectionRuntime holds connection registration, requests and probes under Core.mu.
// Admission and shutdown share that lock; SSH I/O runs after releasing it.
type connectionRuntime struct {
	connectRequests map[string]*connectRequest
	connectionTests map[string]*connectionTest
	connections     map[string]*liveConnection
}

type liveConnection struct {
	challenge       *pendingChallenge
	jumpFingerprint string
	view            protocol.Connection
	conn            *sshconn.Connection
	trust           *sshconn.TrustError
	cancel          context.CancelFunc
}

type TrustView struct {
	ConnectionID string `json:"connection_id"`
	HostID       string `json:"host_id"`
	Fingerprint  string `json:"fingerprint"`
	Changed      bool   `json:"changed"`
	TypeChanged  bool   `json:"type_changed"`
}

func (c *Core) Open(host string, gui bool) (protocol.Connection, error) {
	return c.openAuthorized(host, gui, nil)
}

func (c *Core) openAuthorized(host string, gui bool, auth *store.WorkspaceSession) (protocol.Connection, error) {
	unlock := c.lockHostPath(host)
	defer unlock()
	if err := c.checkWorkspaceAuthorization(auth, host); err != nil {
		return protocol.Connection{}, err
	}
	if !gui {
		c.mu.Lock()
		h, ok := c.hostState.hosts[host]
		ready := c.bestConnectionLocked(host)
		c.mu.Unlock()
		if ok && h.Policy != "deny" && !h.AllowAIAutoConnect && ready == nil {
			return protocol.Connection{}, protocol.Fail("AUTO_CONNECT_DISABLED", "请等待桌面允许本次连接，或开启主机按需连接")
		}
	}
	return c.open(host, gui)
}

// open requires the host gate; it never waits for SSH while holding that gate.
func (c *Core) open(host string, gui bool) (protocol.Connection, error) {
	return c.openNew(host, gui, false)
}

func (c *Core) openNew(host string, gui, force bool) (protocol.Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	h, ok := c.hostState.hosts[host]
	if !ok {
		return protocol.Connection{}, protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if !gui && !c.allowed(host) {
		return protocol.Connection{}, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
	}
	if c.closed {
		return protocol.Connection{}, errors.New("应用正在退出")
	}
	// Reuse by default. Only an explicit GUI expansion creates another transport.
	for _, conn := range c.connectionState.connections {
		if !force && conn.view.HostID == host && (conn.view.State == "ready" || conn.view.State == "connecting" || conn.view.State == "awaiting_user_action") {
			return conn.view, nil
		}
	}
	// Gates freeze endpoints; local credential decryption occurs only after access/reuse checks.
	c.mu.Unlock()
	program, proxyErr := c.savedProxy(h)
	if proxyErr != nil {
		c.mu.Lock()
		return protocol.Connection{}, proxyErr
	}
	credentialErrors := c.loadConnectionCredentials(host)
	privateKeys, privateKeyErrors := c.loadConnectionPrivateKeys(host)
	for id, pkErr := range privateKeyErrors {
		if credentialErrors[id] == nil {
			credentialErrors[id] = pkErr
		}
	}
	c.mu.Lock()
	// Close may finish while credential loading is in flight. Never add a
	// worker after shutdown starts, or revive a transport during application exit.
	if c.closed {
		clearByteMap(privateKeys)
		return protocol.Connection{}, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	for _, conn := range c.connectionState.connections {
		if !force && conn.view.HostID == host && (conn.view.State == "ready" || conn.view.State == "connecting" || conn.view.State == "awaiting_user_action") {
			clearByteMap(privateKeys)
			return conn.view, nil
		}
	}
	ctx, cancel := context.WithTimeout(c.ctx, 3*time.Minute)
	lc := &liveConnection{jumpFingerprint: c.hostState.hosts[h.JumpHostID].Fingerprint, view: protocol.Connection{ID: protocol.ID("conn"), HostID: host, State: "connecting", CreatedAt: time.Now().UTC()}, cancel: cancel}
	if err := c.connectionState.registerLocked(lc, c.connectionBusyLocked); err != nil {
		cancel()
		clearByteMap(privateKeys)
		return protocol.Connection{}, err
	}
	password := c.hostState.passwords[host]
	authHosts := []protocol.Host{h}
	if h.JumpHostID != "" {
		authHosts = append([]protocol.Host{c.hostState.hosts[h.JumpHostID]}, authHosts...)
	}
	for _, authHost := range authHosts {
		if failure := credentialErrors[authHost.ID]; failure != nil {
			cancel()
			clearByteMap(privateKeys)
			lc.view.State = "awaiting_user_action"
			lc.view.Error = failure
			c.signalDomains(SnapshotDomains{Connections: true})
			return lc.view, nil
		}
		if _, has := c.hostState.passwords[authHost.ID]; !has && (authHost.AuthMethod == "" || authHost.AuthMethod == "password") {
			cancel()
			clearByteMap(privateKeys)
			lc.view.State = "awaiting_user_action"
			message := "请在桌面输入本次连接密码"
			if authHost.ID != h.ID {
				message = fmt.Sprintf("请输入跳板主机「%s」的密码", authHost.Name)
			}
			lc.view.Error = protocol.Fail("AUTH_USER_ACTION_REQUIRED", message)
			lc.view.Error.Details["host_id"] = authHost.ID
			lc.view.Error.Details["reason"] = "missing"
			c.signalDomains(SnapshotDomains{Connections: true})
			return lc.view, nil
		}
	}
	options := c.authenticationOptions(ctx, lc, h, c.hostState.passwords[h.ID], privateKeys[h.ID])
	options.Proxy = program
	if h.JumpHostID != "" {
		jump := c.hostState.hosts[h.JumpHostID]
		options.Jump = &sshconn.JumpConfig{Host: jump, Auth: c.authenticationOptions(ctx, lc, jump, c.hostState.passwords[jump.ID], privateKeys[jump.ID])}
	}
	c.workers.Add(1)
	go func() {
		defer c.workers.Done()
		defer cancel()
		defer clearByteMap(privateKeys)
		remote, err := sshconn.DialWithOptions(ctx, h, options)
		unlock := c.lockHostPath(host)
		defer unlock()
		c.mu.Lock()
		defer c.mu.Unlock()
		if lc.view.State == "closed" || c.closed {
			if remote != nil {
				c.mu.Unlock()
				remote.Close()
				c.mu.Lock()
			}
			return
		}
		if err != nil {
			if sshconn.IsAuthenticationError(err) {
				authHost, rejectedSecret := host, password
				var rejected *sshconn.AuthenticationError
				if errors.As(err, &rejected) && rejected.HostID != host && options.Jump != nil {
					authHost, rejectedSecret = rejected.HostID, options.Jump.Auth.Password
				}
				c.rejectAuthenticationSecretLocked(authHost, rejectedSecret)
			}
			lc.view.State = "failed"
			var typed *protocol.Error
			if errors.As(err, &typed) {
				errCopy := *typed
				if errCopy.Details == nil {
					errCopy.Details = map[string]any{}
				}
				lc.view.Error = &errCopy
				if errCopy.Code == "AUTH_USER_ACTION_REQUIRED" {
					lc.view.State = "awaiting_user_action"
					var rejected *sshconn.AuthenticationError
					if errors.As(err, &rejected) {
						lc.view.Error.Details["host_id"] = rejected.HostID
						if lc.view.Error.Details["reason"] == nil {
							lc.view.Error.Details["reason"] = "rejected"
						}
						if rejected.HostID != host {
							if jumpName := c.hostState.hosts[rejected.HostID].Name; jumpName != "" && !strings.Contains(lc.view.Error.Message, jumpName) {
								lc.view.Error.Message = fmt.Sprintf("跳板主机「%s」认证需要处理：%s", jumpName, lc.view.Error.Message)
							}
						}
					}
				}
			} else {
				lc.view.Error = protocol.Fail("CONNECTION_UNAVAILABLE", err.Error())
			}
			var trust *sshconn.TrustError
			if errors.As(err, &trust) {
				lc.trust = trust
				lc.view.State = "awaiting_user_action"
				code := "HOST_KEY_UNKNOWN"
				if trust.Changed {
					code = "HOST_KEY_MISMATCH"
				}
				lc.view.Error = protocol.Fail(code, err.Error())
			}
		} else {
			lc.conn = remote
			lc.view.State = "ready"
			lc.view.Platform = remote.Platform
			lc.view.Notice = remote.ProbeNotice
			lc.view.Error = nil
		}
		c.signalDomains(SnapshotDomains{Connections: true})
	}()
	c.signalDomains(SnapshotDomains{Connections: true})
	return lc.view, nil
}

func (c *Core) connectionBusyLocked(id string) bool {
	return c.jobState.connectionHasActiveLocked(id) || c.terminalState.connectionHasActiveLocked(id) || c.sftpState.ConnectionHasActiveLocked(id)
}

// The busy predicate only inspects registries protected by the same Core.mu.
func (s *connectionRuntime) registerLocked(next *liveConnection, busy func(string) bool) error {
	for len(s.connections) >= 128 {
		var oldest *liveConnection
		for _, lc := range s.connections {
			if (lc.view.State == "closed" || lc.view.State == "failed") && !busy(lc.view.ID) && (oldest == nil || lc.view.CreatedAt.Before(oldest.view.CreatedAt)) {
				oldest = lc
			}
		}
		if oldest == nil {
			return protocol.Fail("QUOTA_EXCEEDED", "活动连接记录已达上限，请关闭不用的连接")
		}
		delete(s.connections, oldest.view.ID)
	}
	s.connections[next.view.ID] = next
	return nil
}

func (c *Core) Reconnect(host string) (protocol.Connection, error) {
	c.mu.Lock()
	for _, lc := range c.connectionState.connections {
		if lc.view.HostID == host && lc.view.State == "awaiting_user_action" && lc.trust == nil {
			lc.cancel()
			lc.view.State = "closed"
		}
	}
	c.mu.Unlock()
	return c.Open(host, true)
}

func (c *Core) AcceptTrust(id, fingerprint string) (protocol.Connection, error) {
	c.mu.Lock()
	lc0 := c.connectionState.connections[id]
	hostID := ""
	if lc0 != nil {
		hostID = lc0.view.HostID
	}
	c.mu.Unlock()
	unlock := c.lockHostPath(hostID)
	defer unlock()
	c.mu.Lock()
	lc := c.connectionState.connections[id]
	if lc == nil || lc.trust == nil || lc.view.State != "awaiting_user_action" || lc.trust.Fingerprint != fingerprint {
		c.mu.Unlock()
		return protocol.Connection{}, protocol.Fail("INVALID_ARGUMENT", "指纹确认已失效，请重新连接")
	}
	trustHost := lc.trust.HostID
	if trustHost == "" {
		trustHost = lc.view.HostID
	}
	h := c.hostState.hosts[trustHost]
	previousKey := h.TrustedKey
	h.TrustedKey = lc.trust.Key
	h.Fingerprint = lc.trust.Fingerprint
	c.mu.Unlock()
	err := c.db.SaveHost(h)
	c.mu.Lock()
	if err != nil {
		c.mu.Unlock()
		return protocol.Connection{}, err
	}
	c.hostState.hosts[h.ID] = h
	if previousKey == "" {
		c.acceptRequestTrustLocked(h.ID, id)
	} else {
		c.invalidateConnectRequestsLocked(h.ID, "主机指纹已变化")
	}
	lc.view.State = "closed"
	lc.trust = nil
	var auditErr error
	if previousKey != h.TrustedKey {
		// The target/jump trust gate also serializes dependent starts and grant
		// creation. Revoke every affected grant before reconnecting.
		affected := []string{}
		for host := range c.hostState.approvalGrants {
			if host == h.ID || c.hostState.hosts[host].JumpHostID == h.ID {
				affected = append(affected, host)
			}
		}
		for _, host := range affected {
			if e := c.revokeApprovalGrantLocked(host, "host_key_changed"); e != nil {
				auditErr = errors.Join(auditErr, e)
			}
		}
	}
	if previousKey != "" && previousKey != h.TrustedKey {
		if e := c.expireJobsForHostTrustLocked(h.ID); e != nil {
			auditErr = errors.Join(auditErr, e)
		}
	}
	var sftpTrustEvents []protocol.SFTPTransferEvent
	if previousKey != "" && previousKey != h.TrustedKey {
		sftpTrustEvents = c.sftpState.InvalidateHostTrustLocked(h.ID, "主机密钥已变化，文件传输已中止")
	}
	sftpTrustNotifications := c.sftpState.NotificationsLocked(sftpTrustEvents)
	c.signal()
	view := lc.view
	c.mu.Unlock()
	sftpTrustNotifications.Emit()
	if auditErr != nil {
		return view, auditErr
	}
	return c.open(lc.view.HostID, true)
}

func (c *Core) CloseConnection(id string, gui bool) (protocol.Connection, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	lc := c.connectionState.connections[id]
	if lc == nil {
		return protocol.Connection{}, protocol.Fail("NOT_FOUND", "连接不存在")
	}
	if !gui && !c.allowed(lc.view.HostID) {
		return lc.view, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
	}
	if c.jobState.connectionHasActiveLocked(id) {
		return lc.view, protocol.Fail("RESOURCE_BUSY", "连接上有活动或待审批任务，请先结束任务")
	}
	if c.terminalState.connectionHasActiveLocked(id) {
		return lc.view, protocol.Fail("RESOURCE_BUSY", "连接上有活动终端，请先关闭终端")
	}
	if c.sftpState.ConnectionHasActiveLocked(id) {
		return lc.view, protocol.Fail("RESOURCE_BUSY", "连接上有活动或待处理的文件传输，请先取消传输")
	}
	c.sftpState.CancelOpsForConnectionLocked(id)
	lc.cancel()
	lc.view.State = "closed"
	lc.trust = nil
	view, remote := lc.view, lc.conn
	c.signal()
	c.mu.Unlock()
	if remote != nil {
		remote.Close()
	}
	c.mu.Lock()
	return view, nil
}

func (c *Core) Connection(ctx context.Context, p protocol.ListParams, wait bool) (protocol.Connection, error) {
	for {
		c.mu.Lock()
		lc := c.connectionState.connections[p.ID]
		if lc == nil {
			c.mu.Unlock()
			return protocol.Connection{}, protocol.Fail("NOT_FOUND", "连接不存在")
		}
		if !c.allowed(lc.view.HostID) {
			c.mu.Unlock()
			return protocol.Connection{}, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
		}
		v := lc.view
		changed := c.changed
		c.mu.Unlock()
		if !wait || v.State != "connecting" {
			return v, nil
		}
		select {
		case <-ctx.Done():
			v.WaitTimedOut = true
			return v, nil
		case <-changed:
		}
	}
}

func newConnectionRuntime() connectionRuntime {
	return connectionRuntime{connections: map[string]*liveConnection{}}
}

// Core.mu protects these registry queries and the connection admission they guard.
func (s *connectionRuntime) hostHasOpenLocked(id string) bool {
	for _, lc := range s.connections {
		if lc.view.HostID == id && lc.view.State != "closed" && lc.view.State != "failed" {
			return true
		}
	}
	return false
}
func (s *connectionRuntime) forgetHostLocked(id string) {
	for key, lc := range s.connections {
		if lc.view.HostID == id {
			delete(s.connections, key)
		}
	}
}
func (c *Core) connectionEndpointChangeBlockedLocked(id string) bool {
	for _, lc := range c.connectionState.connections {
		if (lc.view.HostID == id || c.hostState.hosts[lc.view.HostID].JumpHostID == id) && lc.view.State != "closed" && lc.view.State != "failed" {
			return true
		}
	}
	return false
}

// The returned handles remain borrowed from the connection registry. Call remote I/O
// after releasing Core.mu; an empty host selects all registered transports.
func (s *connectionRuntime) remotesLocked(host string) []*sshconn.Connection {
	remotes := []*sshconn.Connection{}
	for _, lc := range s.connections {
		if (host == "" || lc.view.HostID == host) && lc.conn != nil {
			remotes = append(remotes, lc.conn)
		}
	}
	return remotes
}

// cancelLocked returns transport handles for closing after Core.mu is released.
func (s *connectionRuntime) cancelLocked() []*sshconn.Connection {
	remotes := []*sshconn.Connection{}
	for _, lc := range s.connections {
		lc.cancel()
		if lc.conn != nil {
			remotes = append(remotes, lc.conn)
		}
	}
	return remotes
}

// Caller holds Core.mu; connection failure and dependent SFTP cancellation publish together.
func (c *Core) failDisconnectedConnectionsLocked() []protocol.SFTPTransferEvent {
	var deadSFTPEvents []protocol.SFTPTransferEvent
	for _, lc := range c.connectionState.connections {
		if lc.view.State == "ready" && lc.conn != nil && !lc.conn.Alive() {
			lc.view.State = "failed"
			lc.view.Error = protocol.Fail("CONNECTION_UNAVAILABLE", "SSH 已断开")
			deadSFTPEvents = append(deadSFTPEvents, c.sftpState.FailConnectionLocked(lc.view.ID, "SSH 连接已断开")...)
			c.signal()
		}
	}
	return deadSFTPEvents
}

type ConnectionSummary struct {
	protocol.Connection
	Jobs      int `json:"jobs"`
	Terminals int `json:"terminals"`
	Transfers int `json:"transfers,omitempty"`
}

func (c *Core) ConnectionSummaries(host string) []ConnectionSummary {
	c.mu.Lock()
	defer c.mu.Unlock()
	items := []ConnectionSummary{}
	for _, lc := range c.connectionState.connections {
		if lc.view.HostID != host {
			continue
		}
		v := ConnectionSummary{Connection: lc.view}
		v.Jobs = c.jobState.connectionActiveCountLocked(v.ID)
		v.Terminals = c.terminalState.connectionActiveCountLocked(v.ID)
		v.Transfers = c.sftpState.ConnectionTransferCountLocked(v.ID)
		items = append(items, v)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.Before(items[j].CreatedAt) })
	return items
}
