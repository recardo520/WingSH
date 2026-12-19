package core

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

// hostRuntime holds host configuration, credentials, grants and pulse targets under Core.mu.
// Host gates serialize edits with dispatch and are acquired before Core.mu.
type hostRuntime struct {
	deleteSecret   func(string) error
	secretSaved    map[string]bool
	readSecret     func(string) (string, error)
	writeSecret    func(string, string) error
	approvalGrants map[string]ApprovalGrant
	hosts          map[string]protocol.Host
	passwords      map[string]string
	hostGates      map[string]*sync.Mutex
	pulseHosts     map[string]*pulseSample
}

type HostInput struct {
	Proxy              *ProxyInput           `json:"proxy,omitempty"`
	RemoveProxy        bool                  `json:"remove_proxy,omitempty"`
	AllowAIAutoConnect *bool                 `json:"allow_ai_auto_connect,omitempty"`
	SSHSource          *store.SSHSource      `json:"-"`
	InspectAllow       *[]string             `json:"inspect_allow,omitempty"`
	WorkspaceIDs       *[]string             `json:"workspace_ids,omitempty"`
	SSH                *protocol.SSHSettings `json:"ssh,omitempty"`
	ID                 string                `json:"id"`
	Name               string                `json:"name"`
	Address            string                `json:"address"`
	Port               int                   `json:"port"`
	User               string                `json:"user"`
	Policy             string                `json:"policy"`
	Production         bool                  `json:"production"`
	Password           string                `json:"password"`
	PrivateKey         string                `json:"private_key,omitempty"`
	PrivateKeyName     string                `json:"private_key_name,omitempty"`
	ClearPrivateKey    bool                  `json:"clear_private_key,omitempty"`
	ReplacePrivateKey  bool                  `json:"replace_private_key,omitempty"`
}

func (c *Core) allowed(host string) bool {
	h, ok := c.hostState.hosts[host]
	return ok && h.Policy != "deny"
}

func (c *Core) hostsAllowed() []string {
	ids := []string{}
	for id := range c.hostState.hosts {
		if c.allowed(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func (c *Core) SaveHost(in HostInput) (protocol.Host, error) {
	var removedWorkspaces []string
	if in.WorkspaceIDs != nil {
		unlockChanges := c.lockWorkspaceChanges()
		defer unlockChanges()
		workspaces, err := c.db.Workspaces()
		if err != nil {
			return protocol.Host{}, err
		}
		for _, workspace := range workspaces {
			if slices.Contains(workspace.HostIDs, in.ID) && !slices.Contains(*in.WorkspaceIDs, workspace.ID) {
				removedWorkspaces = append(removedWorkspaces, workspace.ID)
			}
		}
	}
	if in.ID == "" {
		in.ID = protocol.ID("host")
	}
	if in.SSH != nil && strings.TrimSpace(in.SSH.PrivateKeyPath) != "" {
		expanded, err := expandLocalPath(in.SSH.PrivateKeyPath)
		if err != nil {
			return protocol.Host{}, err
		}
		sshCopy := *in.SSH
		sshCopy.PrivateKeyPath = expanded
		in.SSH = &sshCopy
	}
	unlock := c.lockHostEdit(in.ID, in.SSH)
	defer unlock()
	for _, workspace := range removedWorkspaces {
		if err := c.secrets.allowRemoval(workspace, in.ID); err != nil {
			return protocol.Host{}, err
		}
	}
	c.privacyState.privacyWrite.Lock()
	defer c.privacyState.privacyWrite.Unlock()
	deleted, err := c.db.WasHostDeleted(in.ID)
	if err != nil {
		return protocol.Host{}, err
	}
	if deleted {
		return protocol.Host{}, protocol.Fail("NOT_FOUND", "主机已经删除；如需重新添加请创建新主机")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	h := protocol.Host{CredentialStatus: "none", ID: in.ID, Name: strings.TrimSpace(in.Name), Address: strings.TrimSpace(in.Address), Port: in.Port, User: strings.TrimSpace(in.User), Policy: in.Policy, Production: in.Production}
	old, exists := c.hostState.hosts[in.ID]
	if exists {
		h.SSHSettings = old.SSHSettings
		h.AllowAIAutoConnect = old.AllowAIAutoConnect
		h.CredentialStatus = old.CredentialStatus
		h.PrivateKeyStored = old.PrivateKeyStored
		h.PrivateKeyName = old.PrivateKeyName
		if in.SSHSource != nil && in.SSHSource.Baseline != "" && store.SSHConnectionDigest(old) != in.SSHSource.Baseline {
			return protocol.Host{}, protocol.Fail("CONFIG_CONFLICT", "主机已在 WingSH 中修改，请重新预览同步")
		}
		h.InspectAllow = slices.Clone(old.InspectAllow)
	}
	if in.AllowAIAutoConnect != nil {
		h.AllowAIAutoConnect = *in.AllowAIAutoConnect
	} else if !exists || h.Policy == "auto" && old.Policy != "auto" {
		h.AllowAIAutoConnect = true
	}
	if in.InspectAllow != nil {
		var err error
		h.InspectAllow, err = normalizeInspectAllow(*in.InspectAllow)
		if err != nil {
			return h, err
		}
	} else if h.Policy == "auto" && (!exists || old.Policy != "auto") {
		var err error
		h.InspectAllow, err = normalizeInspectAllow(protocol.InspectKinds)
		if err != nil {
			return h, err
		}
	}
	if in.SSH != nil {
		h.SSHSettings = *in.SSH
	}
	if h.AuthMethod != "private_key" {
		h.PrivateKeyPath = ""
		h.PrivateKeyStored = false
		h.PrivateKeyName = ""
	}
	if h.ID == "" {
		h.ID = protocol.ID("host")
	}
	if h.Port == 0 {
		h.Port = 22
	}
	if h.Policy == "" {
		h.Policy = "deny"
		if h.Production {
			h.Policy = "confirm"
		}
	}
	privateKeyInput := ""
	if h.AuthMethod == "private_key" {
		privateKeyInput = strings.TrimSpace(in.PrivateKey)
	}
	targetChanged := exists && (old.Address != h.Address || old.Port != h.Port || old.User != h.User)
	pathChanged := !exists || old.AuthMethod != h.AuthMethod || old.PrivateKeyPath != h.PrivateKeyPath
	privateKeyChanging := privateKeyInput != "" || (h.AuthMethod == "private_key" && (in.ClearPrivateKey || in.ReplacePrivateKey))
	if h.AuthMethod == "private_key" && in.ReplacePrivateKey && (in.ClearPrivateKey || (privateKeyInput == "" && h.PrivateKeyPath == "")) {
		return h, protocol.Fail("INVALID_ARGUMENT", "重新导入私钥需要选择文件，且不能同时清除私钥")
	}
	if h.AuthMethod == "private_key" && targetChanged && exists && old.PrivateKeyStored && privateKeyInput == "" && h.PrivateKeyPath == "" && !in.ClearPrivateKey {
		return h, protocol.Fail("INVALID_ARGUMENT", "修改连接目标（地址、端口或用户）会清除旧凭据，请重新选择私钥文件或粘贴私钥内容")
	}
	willHaveStoredKey := h.AuthMethod == "private_key" && (privateKeyInput != "" || (!in.ClearPrivateKey && !targetChanged && exists && old.PrivateKeyStored && !pathChanged))
	c.mu.Unlock()
	proxyData, _, err := c.prepareProxy(in, old, &h, false)
	c.mu.Lock()
	defer clear(proxyData)
	if err != nil {
		return h, err
	}
	if err := validateSSHSettings(h.SSHSettings, h.ID, c.hostState.hosts, willHaveStoredKey); err != nil {
		return h, err
	}
	resetPassword := false
	if h.Name == "" || len(h.Name) > 100 || h.Address == "" || len(h.Address) > 255 || strings.ContainsAny(h.Address, "\x00\r\n /\\") || strings.HasPrefix(h.Address, "-") || h.User == "" || strings.ContainsAny(h.User, "\x00\r\n") || h.Port < 1 || h.Port > 65535 || (h.Policy != "deny" && h.Policy != "confirm" && h.Policy != "auto") {
		return h, protocol.Fail("INVALID_ARGUMENT", "主机名称、地址、用户、端口或策略无效")
	}
	if exists {
		if old.AuthMethod != h.AuthMethod || old.PrivateKeyPath != h.PrivateKeyPath || privateKeyChanging || old.AgentSocket != h.AgentSocket || old.AgentFingerprint != h.AgentFingerprint {
			resetPassword = true
		}
		if targetChanged || privateKeyChanging || !sameConnectionSettings(old.SSHSettings, h.SSHSettings) {
			if c.connectionEndpointChangeBlockedLocked(h.ID) {
				return h, protocol.Fail("RESOURCE_BUSY", "修改连接目标前请先关闭连接")
			}
			if c.jobState.endpointChangeBlockedLocked(h.ID) {
				return h, protocol.Fail("RESOURCE_BUSY", "修改连接目标前请先结束任务")
			}
		}
		if !targetChanged {
			h.TrustedKey = old.TrustedKey
			h.Fingerprint = old.Fingerprint
		} else {
			resetPassword = true
		}
	}
	c.mu.Unlock()

	var pkMutation *store.HostPrivateKeyMutation
	var keyBytes []byte
	defer func() { clear(keyBytes) }()
	if h.AuthMethod != "private_key" {
		if exists && old.PrivateKeyStored {
			pkMutation = &store.HostPrivateKeyMutation{Clear: true}
		}
	} else if privateKeyInput != "" {
		var err error
		keyBytes, _, err = normalizePrivateKey([]byte(in.PrivateKey))
		if err != nil {
			c.mu.Lock()
			return h, err
		}
		pkMutation = &store.HostPrivateKeyMutation{Set: keyBytes}
		h.PrivateKeyStored = true
		h.PrivateKeyName = strings.TrimSpace(in.PrivateKeyName)
		if h.PrivateKeyName == "" {
			if h.PrivateKeyPath != "" {
				h.PrivateKeyName = filepath.Base(h.PrivateKeyPath)
			} else {
				h.PrivateKeyName = "已粘贴私钥"
			}
		}
	} else if in.ClearPrivateKey {
		h.PrivateKeyStored = false
		h.PrivateKeyName = ""
		pkMutation = &store.HostPrivateKeyMutation{Clear: true}
	} else if h.PrivateKeyPath != "" && (!exists || !old.PrivateKeyStored || pathChanged || targetChanged || in.ReplacePrivateKey) {
		var info PrivateKeyInspection
		var err error
		keyBytes, info, err = readPrivateKeyFile(h.PrivateKeyPath)
		if err == nil {
			pkMutation = &store.HostPrivateKeyMutation{Set: keyBytes}
			h.PrivateKeyStored = true
			h.PrivateKeyName = strings.TrimSpace(in.PrivateKeyName)
			if h.PrivateKeyName == "" {
				h.PrivateKeyName = info.Name
			}
		} else if errors.Is(err, os.ErrNotExist) {
			if in.ReplacePrivateKey {
				c.mu.Lock()
				return h, fmt.Errorf("重新导入私钥失败，原凭据未修改: %w", err)
			}
			h.PrivateKeyStored = false
			h.PrivateKeyName = ""
			if exists && old.PrivateKeyStored {
				pkMutation = &store.HostPrivateKeyMutation{Clear: true}
			}
		} else {
			c.mu.Lock()
			return h, err
		}
	} else if exists && old.PrivateKeyStored {
		h.PrivateKeyStored = true
		h.PrivateKeyName = old.PrivateKeyName
		if name := strings.TrimSpace(in.PrivateKeyName); name != "" {
			h.PrivateKeyName = name
		}
	}

	// SQLite owns both records: failed host edits must preserve old credentials.
	if resetPassword {
		h.CredentialStatus = "none"
	}
	err = c.db.SaveHostWithCredentials(h, in.WorkspaceIDs, in.SSHSource, &store.HostCredentialMutation{
		PrivateKey: pkMutation, ClearSecret: resetPassword,
		ProxyConfig: proxyData, ProxyVersion: h.ProxyVersion, ClearProxy: in.RemoveProxy,
	})
	c.mu.Lock()
	if err != nil {
		return h, workspaceConstraint(err)
	}
	c.mu.Unlock()
	c.privacyState.privacyMu.Lock()
	c.mu.Lock()
	old = c.hostState.hosts[h.ID]
	c.hostState.hosts[h.ID] = h
	if old.ID != "" && (connectionConfiguration(old) != connectionConfiguration(h) || privateKeyChanging || old.AllowAIAutoConnect != h.AllowAIAutoConnect) {
		c.invalidateConnectRequestsLocked(h.ID, "主机配置或权限已变化")
	}
	// Publish scope membership and network targets with their generation. Renames
	// and policy edits retain stream caches whose prefixes may have been evicted.
	if old.ID == "" || old.Production != h.Production || old.Address != h.Address || old.JumpHostID != h.JumpHostID {
		c.privacyState.privacyEpoch++
	}
	c.privacyState.privacyMu.Unlock()
	var updateErr error
	for _, workspace := range removedWorkspaces {
		updateErr = errors.Join(updateErr, c.revokeWorkspaceResourcesLocked(workspace, map[string]bool{h.ID: true}))
	}
	if old.Policy != h.Policy || old.Address != h.Address || old.Port != h.Port || old.User != h.User || privateKeyChanging || !sameConnectionSettings(old.SSHSettings, h.SSHSettings) {
		if err := c.revokeApprovalGrantLocked(h.ID, "configuration_changed"); err != nil {
			updateErr = errors.Join(updateErr, err)
		}
	}
	if old.ChannelBudget != h.ChannelBudget {
		budget := h.ChannelBudget
		if budget == 0 {
			budget = 6
		}
		remotes := c.connectionState.remotesLocked(h.ID)
		c.mu.Unlock()
		for _, remote := range remotes {
			if err := remote.SetChannelBudget(budget); err != nil {
				updateErr = errors.Join(updateErr, err)
			}
		}
		c.mu.Lock()
		sftpBudgetEvents := c.sftpState.ScheduleLocked()
		sftpBudgetNotifications := c.sftpState.NotificationsLocked(sftpBudgetEvents)
		if sftpBudgetNotifications.Pending() {
			c.mu.Unlock()
			sftpBudgetNotifications.Emit()
			c.mu.Lock()
		}
	}

	if err := c.revokeTerminalsForHostPolicyLocked(old, h); err != nil {
		updateErr = errors.Join(updateErr, err)
	}
	if err := c.revokeJobsForHostPolicyLocked(old, h); err != nil {
		updateErr = errors.Join(updateErr, err)
	}

	if resetPassword {
		delete(c.hostState.passwords, h.ID)
		delete(c.hostState.secretSaved, h.ID)
	}
	if in.Password != "" {
		c.hostState.passwords[h.ID] = in.Password
		if c.hostState.secretSaved == nil {
			c.hostState.secretSaved = map[string]bool{}
		}
		c.hostState.secretSaved[h.ID] = false
	}
	// Saving a host may also change workspace membership, permissions and live sessions.
	c.signal()
	return c.credentialViewLocked(h), updateErr
}

func (c *Core) SetPassword(host, password string) error {
	gate := c.hostGate(host)
	gate.Lock()
	defer gate.Unlock()
	return c.setPassword(host, password, false)
}

func (c *Core) setPassword(host, password string, saved bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.hostState.hosts[host]; !ok {
		return protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if c.closed {
		return protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	c.hostState.passwords[host] = password
	if c.hostState.secretSaved == nil {
		c.hostState.secretSaved = map[string]bool{}
	}
	c.hostState.secretSaved[host] = saved
	c.signalDomains(SnapshotDomains{Hosts: true})
	return nil
}

func endpoint(h protocol.Host) string {
	return net.JoinHostPort(strings.ToLower(h.Address), fmt.Sprint(h.Port)) + "/" + h.User
}

func newHostRuntime(hosts []protocol.Host, storedKeys map[string]bool) hostRuntime {
	state := hostRuntime{
		hosts:       map[string]protocol.Host{},
		passwords:   map[string]string{},
		secretSaved: map[string]bool{},
		hostGates:   map[string]*sync.Mutex{},
	}
	for _, h := range hosts {
		h.PrivateKeyStored = storedKeys[h.ID]
		if !h.PrivateKeyStored {
			h.PrivateKeyName = ""
		}
		state.hosts[h.ID] = h
	}
	return state
}

// Gates are stable for a host's lifetime. Never wait on one while holding mu.
// They serialize policy/target edits with audited start-frame dispatch, without
// putting other hosts or read-only calls behind remote or storage I/O.
func (c *Core) hostGate(id string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	gate := c.hostState.hostGates[id]
	if gate == nil {
		gate = &sync.Mutex{}
		c.hostState.hostGates[id] = gate
	}
	return gate
}

func (c *Core) DeleteHost(id string) error {
	unlock := c.lockHostPath(id)
	defer unlock()
	if err := c.secrets.allowRemoval("", id); err != nil {
		return err
	}
	c.privacyState.privacyWrite.Lock()
	defer c.privacyState.privacyWrite.Unlock()
	c.mu.Lock()
	h, ok := c.hostState.hosts[id]
	if !ok {
		c.mu.Unlock()
		return protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if c.closed {
		c.mu.Unlock()
		return protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	for _, other := range c.hostState.hosts {
		if other.JumpHostID == id {
			c.mu.Unlock()
			return protocol.Fail("RESOURCE_BUSY", "主机仍被用作跳板: "+other.Name)
		}
	}
	if c.connectionState.hostHasOpenLocked(id) {
		c.mu.Unlock()
		return protocol.Fail("RESOURCE_BUSY", "请先关闭该主机的全部连接（含连接中和待人工处理的连接）")
	}
	if c.terminalState.hostHasActiveLocked(id) {
		c.mu.Unlock()
		return protocol.Fail("RESOURCE_BUSY", "请先关闭该主机的全部终端")
	}
	if c.sftpState.HostHasActiveLocked(id) {
		c.mu.Unlock()
		return protocol.Fail("RESOURCE_BUSY", "请先取消该主机上的活动或待处理文件传输")
	}
	if c.jobState.hostHasUnresolvedLocked(id) {
		c.mu.Unlock()
		return protocol.Fail("RESOURCE_BUSY", "该主机仍有活动或未知状态任务，请先完成处理")
	}
	c.mu.Unlock()
	busy, err := c.db.HostHasUnresolvedJobs(id)
	if err != nil {
		return err
	}
	if busy {
		return protocol.Fail("RESOURCE_BUSY", "历史中仍有未决任务，请先等待结束或人工确认已核实")
	}
	// Clear cached/stored secret first; deleting the host cascades host_credentials.
	if err = c.forgetAuthenticationSecret(id); err != nil {
		return fmt.Errorf("清除本地凭据失败，主机未删除: %w", err)
	}
	privacy, err := c.db.DeleteHost(h)
	if err != nil {
		return fmt.Errorf("凭据已清除，删除数据库记录失败；主机配置仍保留，请重试: %w", err)
	}
	c.privacyState.privacyMu.Lock()
	c.publishPrivacy(privacy)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateConnectRequestsLocked(id, "主机已删除")
	c.invalidateTerminalRequestsLocked(id, "", "主机已删除")
	delete(c.hostState.hosts, id)
	c.privacyState.privacyEpoch++
	c.privacyState.privacyMu.Unlock()
	delete(c.hostState.approvalGrants, id)
	c.connectionState.forgetHostLocked(id)
	c.terminalState.forgetHostLocked(id)
	c.sftpState.PurgeHostLocked(id)
	c.signal()
	return nil
}
