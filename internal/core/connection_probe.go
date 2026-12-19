package core

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

type connectionTest struct {
	proxy       *sshconn.ProxyProgram
	result      protocol.TestConnectionResult
	lc          *liveConnection
	host        protocol.Host
	jump        *protocol.Host
	secrets     map[string]string
	privateKeys map[string][]byte
	running     bool
}

func (t *connectionTest) clearSecrets() {
	clear(t.secrets)
	clearByteMap(t.privateKeys)
}

// Draft tests share the production SSH/authentication implementation, but their
// trust decisions and credentials remain isolated from saved hosts and transports.
func (c *Core) TestHostConnection(in HostInput) (protocol.TestConnectionResult, error) {
	if in.SSH != nil && strings.TrimSpace(in.SSH.PrivateKeyPath) != "" {
		expanded, err := expandLocalPath(in.SSH.PrivateKeyPath)
		if err != nil {
			return protocol.TestConnectionResult{}, err
		}
		sshCopy := *in.SSH
		sshCopy.PrivateKeyPath = expanded
		in.SSH = &sshCopy
	}
	var draftKey []byte
	if strings.TrimSpace(in.PrivateKey) != "" {
		normalized, _, err := normalizePrivateKey([]byte(in.PrivateKey))
		if err != nil {
			return protocol.TestConnectionResult{}, err
		}
		draftKey = normalized
	} else if in.ReplacePrivateKey {
		if in.ClearPrivateKey || in.SSH == nil || in.SSH.AuthMethod != "private_key" || in.SSH.PrivateKeyPath == "" {
			return protocol.TestConnectionResult{}, protocol.Fail("INVALID_ARGUMENT", "重新导入私钥需要选择文件，且不能同时清除私钥")
		}
		var err error
		draftKey, _, err = readPrivateKeyFile(in.SSH.PrivateKeyPath)
		if err != nil {
			return protocol.TestConnectionResult{}, err
		}
	}
	clearDraft := true
	defer func() {
		if clearDraft {
			clear(draftKey)
		}
	}()

	unlock := c.lockHostEdit(in.ID, in.SSH)
	defer unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return protocol.TestConnectionResult{}, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	h := protocol.Host{ID: in.ID, Name: in.Name, Address: strings.TrimSpace(in.Address), Port: in.Port, User: strings.TrimSpace(in.User)}
	old, saved := c.hostState.hosts[in.ID]
	if h.ID == "" {
		h.ID = protocol.ID("draft")
	}
	if h.Port == 0 {
		h.Port = 22
	}
	if saved {
		h.Policy = old.Policy
		h.SSHSettings = old.SSHSettings
		h.PrivateKeyStored = old.PrivateKeyStored
		h.PrivateKeyName = old.PrivateKeyName
	}
	if in.SSH != nil {
		h.SSHSettings = *in.SSH
	}
	if h.AuthMethod != "private_key" {
		h.PrivateKeyPath = ""
		h.PrivateKeyStored = false
		h.PrivateKeyName = ""
		clear(draftKey)
		draftKey = nil
	}
	if saved && h.Address == old.Address && h.Port == old.Port && h.User == old.User {
		h.TrustedKey, h.Fingerprint = old.TrustedKey, old.Fingerprint
	}
	if h.Address == "" || len(h.Address) > 255 || strings.ContainsAny(h.Address, "\x00\r\n /\\") || strings.HasPrefix(h.Address, "-") || h.User == "" || strings.ContainsAny(h.User, "\x00\r\n") || h.Port < 1 || h.Port > 65535 {
		return protocol.TestConnectionResult{}, protocol.Fail("INVALID_ARGUMENT", "测试主机地址、用户或端口无效")
	}
	c.mu.Unlock()
	data, program, err := c.prepareProxy(in, old, &h, true)
	clear(data)
	c.mu.Lock()
	if err != nil {
		return protocol.TestConnectionResult{}, err
	}
	if c.closed {
		return protocol.TestConnectionResult{}, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	hasStoredKey := len(draftKey) > 0 || (saved && old.PrivateKeyStored && !in.ClearPrivateKey && connectionConfiguration(h) == connectionConfiguration(old))
	if err := validateSSHSettings(h.SSHSettings, h.ID, c.hostState.hosts, hasStoredKey); err != nil {
		return protocol.TestConnectionResult{}, err
	}
	if len(in.Password) > 1024 || strings.ContainsRune(in.Password, 0) {
		return protocol.TestConnectionResult{}, protocol.Fail("INVALID_ARGUMENT", "测试凭据无效")
	}
	if c.connectionState.connectionTests == nil {
		c.connectionState.connectionTests = map[string]*connectionTest{}
	}
	for id, t := range c.connectionState.connectionTests {
		if !t.running && time.Now().After(t.result.ExpiresAt) {
			t.lc.cancel()
			t.clearSecrets()
			delete(c.connectionState.connectionTests, id)
		}
	}
	for len(c.connectionState.connectionTests) >= 8 {
		var oldest *connectionTest
		for _, prior := range c.connectionState.connectionTests {
			ended := prior.lc.view.State == "closed" || prior.lc.view.State == "failed" || prior.result.OK
			if !prior.running && ended && (oldest == nil || prior.result.ExpiresAt.Before(oldest.result.ExpiresAt)) {
				oldest = prior
			}
		}
		if oldest == nil {
			break
		}
		oldest.lc.cancel()
		oldest.clearSecrets()
		delete(c.connectionState.connectionTests, oldest.result.ID)
	}
	if len(c.connectionState.connectionTests) >= 8 {
		return protocol.TestConnectionResult{}, protocol.Fail("QUOTA_EXCEEDED", "最多保留 8 个连接测试，请取消旧测试")
	}
	ctx, cancel := context.WithDeadline(c.ctx, time.Now().Add(2*time.Minute))
	id := protocol.ID("ctest")
	test := &connectionTest{
		proxy:       program,
		host:        h,
		lc:          &liveConnection{view: protocol.Connection{ID: id, HostID: h.ID, State: "connecting"}, cancel: cancel},
		secrets:     map[string]string{},
		privateKeys: map[string][]byte{},
		result:      protocol.TestConnectionResult{ID: id, HostID: h.ID, State: "connecting", Stage: "connecting", ExpiresAt: time.Now().UTC().Add(2 * time.Minute)},
	}
	if len(draftKey) > 0 {
		test.privateKeys[h.ID] = draftKey
		clearDraft = false
	}
	if saved && connectionConfiguration(h) == connectionConfiguration(old) && len(draftKey) == 0 && !in.ClearPrivateKey {
		if value, ok := c.hostState.passwords[h.ID]; ok {
			test.secrets[h.ID] = value
		}
	}
	if in.Password != "" {
		test.secrets[h.ID] = in.Password
	}
	if h.JumpHostID != "" {
		jump := c.hostState.hosts[h.JumpHostID]
		test.jump = &jump
		if value, ok := c.hostState.passwords[jump.ID]; ok {
			test.secrets[jump.ID] = value
		}
	}
	c.connectionState.connectionTests[id] = test
	// Credential storage failures must be visible, never treated as an empty password.
	candidates := []protocol.Host{h}
	if test.jump != nil {
		candidates = append(candidates, *test.jump)
	}
	for _, host := range candidates {
		source, ok := c.hostState.hosts[host.ID]
		sameConfig := ok && connectionConfiguration(source) == connectionConfiguration(host)
		if host.AuthMethod == "private_key" && len(test.privateKeys[host.ID]) == 0 && sameConfig && source.PrivateKeyStored && !(host.ID == h.ID && in.ClearPrivateKey) {
			c.mu.Unlock()
			pk, err := c.db.HostPrivateKey(host.ID)
			c.mu.Lock()
			if c.closed || test.lc.view.State == "closed" || ctx.Err() != nil {
				clear(pk)
				test.lc.view.State = "closed"
				test.lc.cancel()
				test.clearSecrets()
				c.signalDomains(SnapshotDomains{Connections: true})
				return c.testResultLocked(test), nil
			}
			if err != nil && !isSecretMissing(err) {
				clear(pk)
				test.lc.view.State = "awaiting_user_action"
				test.lc.view.Error = credentialFailure(host, "credential_store_error", "无法读取 WingSH 本地保存的私钥，请检查本地数据目录")
				c.signalDomains(SnapshotDomains{Connections: true})
				return c.testResultLocked(test), nil
			}
			if err == nil {
				test.privateKeys[host.ID] = pk
			}
		}
		_, loaded := test.secrets[host.ID]
		if loaded || host.AuthMethod == "agent" || host.AuthMethod == "keyboard_interactive" {
			continue
		}
		if host.ID == h.ID && (len(draftKey) > 0 || in.ClearPrivateKey) {
			continue
		}
		if !sameConfig || source.CredentialStatus == "none" {
			continue
		}
		if source.CredentialStatus == "needs_update" {
			test.lc.view.State = "awaiting_user_action"
			test.lc.view.Error = credentialFailure(host, "rejected", "请先更新被拒绝的凭据")
			c.signalDomains(SnapshotDomains{Connections: true})
			return c.testResultLocked(test), nil
		}
		c.mu.Unlock()
		secret, err := c.getAuthenticationSecret(host.ID)
		c.mu.Lock()
		if c.closed || test.lc.view.State == "closed" || ctx.Err() != nil {
			test.lc.view.State = "closed"
			test.lc.cancel()
			test.clearSecrets()
			c.signalDomains(SnapshotDomains{Connections: true})
			return c.testResultLocked(test), nil
		}
		if err != nil && !isSecretMissing(err) {
			test.lc.view.State = "awaiting_user_action"
			test.lc.view.Error = credentialFailure(host, "credential_store_error", "无法读取 WingSH 本地保存的凭据，请检查本地数据目录")
			c.signalDomains(SnapshotDomains{Connections: true})
			return c.testResultLocked(test), nil
		}
		if err == nil {
			test.secrets[host.ID] = secret
		}
	}
	c.startConnectionTestLocked(ctx, test)
	return c.testResultLocked(test), nil
}

func (c *Core) startConnectionTestLocked(ctx context.Context, t *connectionTest) {
	if c.closed || t.lc.view.State == "closed" || ctx.Err() != nil {
		t.lc.view.State = "closed"
		t.lc.view.Error = protocol.Fail("CONNECT_TEST_EXPIRED", "连接测试已取消或超时")
		t.lc.cancel()
		t.clearSecrets()
		c.signalDomains(SnapshotDomains{Connections: true})
		return
	}
	t.lc.view.Error = nil
	t.lc.trust = nil
	t.lc.view.State = "connecting"
	for _, h := range append([]protocol.Host{t.host}, optionalJump(t.jump)...) {
		_, loaded := t.secrets[h.ID]
		if (h.AuthMethod == "" || h.AuthMethod == "password") && !loaded {
			t.lc.view.State = "awaiting_user_action"
			t.lc.view.Error = credentialFailure(h, "missing", "请提供测试连接凭据")
			c.signalDomains(SnapshotDomains{Connections: true})
			return
		}
	}
	options := c.authenticationOptions(ctx, t.lc, t.host, t.secrets[t.host.ID], t.privateKeys[t.host.ID])
	options.Proxy = t.proxy
	if t.jump != nil {
		options.Jump = &sshconn.JumpConfig{Host: *t.jump, Auth: c.authenticationOptions(ctx, t.lc, *t.jump, t.secrets[t.jump.ID], t.privateKeys[t.jump.ID])}
	}
	t.running = true
	c.workers.Add(1)
	go func() {
		defer c.workers.Done()
		remote, err := sshconn.DialWithOptions(ctx, t.host, options)
		if remote != nil {
			remote.Close()
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		t.running = false
		if t.lc.view.State == "closed" || c.closed {
			t.clearSecrets()
			return
		}
		if err == nil {
			t.lc.view.State = "ready"
			t.result.OK = true
			t.lc.cancel()
			t.clearSecrets()
		} else {
			t.lc.view.State = "failed"
			t.lc.view.Error = asError(err)
			var trust *sshconn.TrustError
			if errors.As(err, &trust) {
				t.lc.trust = trust
				t.lc.view.State = "awaiting_user_action"
				t.lc.view.Error = protocol.Fail("HOST_KEY_UNKNOWN", err.Error())
				if trust.Changed {
					t.lc.view.Error.Code = "HOST_KEY_MISMATCH"
				}
			}
			var auth *sshconn.AuthenticationError
			if errors.As(err, &auth) {
				t.lc.view.State = "awaiting_user_action"
				t.lc.view.Error = asError(auth.Err)
				t.lc.view.Error.Details["host_id"] = auth.HostID
				if t.lc.view.Error.Details["reason"] == nil {
					t.lc.view.Error.Details["reason"] = "rejected"
				}
				delete(t.secrets, auth.HostID)
			}
			if ctx.Err() != nil {
				t.lc.view.State = "closed"
				t.lc.view.Error = protocol.Fail("CONNECT_TEST_EXPIRED", "连接测试已取消或超时")
				t.clearSecrets()
			}
		}
		c.signalDomains(SnapshotDomains{Connections: true})
	}()
	c.signalDomains(SnapshotDomains{Connections: true})
}
func optionalJump(h *protocol.Host) []protocol.Host {
	if h == nil {
		return nil
	}
	return []protocol.Host{*h}
}
func (c *Core) testResultLocked(t *connectionTest) protocol.TestConnectionResult {
	r := t.result
	r.Fingerprint = t.host.Fingerprint
	key := t.host.TrustedKey
	r.State = t.lc.view.State
	r.Stage = r.State
	r.Error = t.lc.view.Error
	if time.Now().After(r.ExpiresAt) && !r.OK {
		t.lc.cancel()
		if t.lc.view.State != "closed" {
			t.lc.view.State = "closed"
			c.signalDomains(SnapshotDomains{Connections: true})
		}
		r.State = "closed"
		r.Error = protocol.Fail("CONNECT_TEST_EXPIRED", "连接测试已超时")
		t.clearSecrets()
	}
	if r.Error != nil {
		r.Code = r.Error.Code
		r.Message = r.Error.Message
	}
	if trust := t.lc.trust; trust != nil {
		r.Stage = "trust"
		r.HostID = trust.HostID
		r.Fingerprint = trust.Fingerprint
		r.Changed = trust.Changed
		key = trust.Key
	}
	if encoded, err := base64.StdEncoding.DecodeString(key); err == nil {
		if parsed, err := ssh.ParsePublicKey(encoded); err == nil {
			r.KeyType = parsed.Type()
		}
	}
	if p := t.lc.challenge; p != nil {
		r.Stage = "authentication"
		r.Challenge = &protocol.TestAuthChallenge{ID: p.view.ID, HostID: p.view.HostID, User: p.view.Name, Instruction: p.view.Instruction, Questions: append([]string{}, p.view.Questions...), Echo: append([]bool{}, p.view.Echo...)}
	}
	return r
}
func (c *Core) ConnectionTest(id string) (protocol.TestConnectionResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.connectionState.connectionTests[id]
	if t == nil {
		return protocol.TestConnectionResult{}, protocol.Fail("NOT_FOUND", "连接测试不存在")
	}
	return c.testResultLocked(t), nil
}
func (c *Core) CancelHostConnectionTest(id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.connectionState.connectionTests[id]
	if t == nil {
		return protocol.Fail("NOT_FOUND", "连接测试不存在")
	}
	t.lc.view.State = "closed"
	t.lc.cancel()
	t.clearSecrets()
	c.signalDomains(SnapshotDomains{Connections: true})
	return nil
}
func (c *Core) ContinueHostConnectionTest(id, host, secret, fingerprint string) (protocol.TestConnectionResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := c.connectionState.connectionTests[id]
	if t == nil || t.running || t.lc.view.State != "awaiting_user_action" || time.Now().After(t.result.ExpiresAt) {
		return protocol.TestConnectionResult{}, protocol.Fail("INVALID_ARGUMENT", "连接测试不可继续，请重新测试")
	}
	if len(secret) > 1024 || strings.ContainsRune(secret, 0) {
		return protocol.TestConnectionResult{}, protocol.Fail("INVALID_ARGUMENT", "凭据无效")
	}
	if fingerprint != "" {
		trust := t.lc.trust
		if trust == nil || trust.Fingerprint != fingerprint || trust.HostID != host {
			return protocol.TestConnectionResult{}, protocol.Fail("INVALID_ARGUMENT", "测试指纹确认已失效")
		}
		if host == t.host.ID {
			t.host.TrustedKey = trust.Key
			t.host.Fingerprint = trust.Fingerprint
		} else if t.jump != nil && t.jump.ID == host {
			t.jump.TrustedKey = trust.Key
			t.jump.Fingerprint = trust.Fingerprint
		} else {
			return protocol.TestConnectionResult{}, protocol.Fail("INVALID_ARGUMENT", "测试目标不匹配")
		}
	} else {
		if host != t.host.ID && (t.jump == nil || host != t.jump.ID) {
			return protocol.TestConnectionResult{}, protocol.Fail("INVALID_ARGUMENT", "测试凭据目标不匹配")
		}
		t.secrets[host] = secret
	}
	ctx, cancel := context.WithDeadline(c.ctx, t.result.ExpiresAt)
	t.lc.cancel()
	t.lc.cancel = cancel
	c.startConnectionTestLocked(ctx, t)
	return c.testResultLocked(t), nil
}

// Caller holds Core.mu so no new probe can register between cancellation and exit.
func (c *Core) cancelConnectionTestsLocked() {
	for _, test := range c.connectionState.connectionTests {
		test.lc.cancel()
	}
}

func (c *Core) expireConnectionTestsLocked() {
	for _, test := range c.connectionState.connectionTests {
		_ = c.testResultLocked(test)
	}
}
