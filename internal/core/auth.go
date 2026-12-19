package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

type AuthChallenge struct {
	ID           string   `json:"id"`
	ConnectionID string   `json:"connection_id"`
	HostID       string   `json:"host_id"`
	Name         string   `json:"name"`
	Instruction  string   `json:"instruction"`
	Questions    []string `json:"questions"`
	Echo         []bool   `json:"echo"`
}
type pendingChallenge struct {
	view    AuthChallenge
	answers chan []string
}

type PrivateKeyInspection struct {
	Name        string `json:"name,omitempty"`
	Encrypted   bool   `json:"encrypted"`
	KeyType     string `json:"key_type,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

func (c *Core) authenticationOptions(ctx context.Context, lc *liveConnection, h protocol.Host, secret string, privateKey []byte) sshconn.AuthOptions {
	return sshconn.AuthOptions{Password: secret, Passphrase: secret, PrivateKey: privateKey, Challenge: func(user, instruction string, questions []string, echo []bool) ([]string, error) {
		if len(questions) > 32 || len(echo) != len(questions) || len(instruction) > 16<<10 {
			return nil, errors.New("MFA 挑战超过限制")
		}
		for _, question := range questions {
			if len(question) > 4096 {
				return nil, errors.New("MFA 问题超过限制")
			}
		}
		p := &pendingChallenge{view: AuthChallenge{protocol.ID("challenge"), lc.view.ID, h.ID, user, instruction, append([]string(nil), questions...), append([]bool(nil), echo...)}, answers: make(chan []string, 1)}
		c.mu.Lock()
		if c.closed || lc.view.State == "closed" {
			c.mu.Unlock()
			return nil, context.Canceled
		}
		lc.challenge = p
		lc.view.State = "awaiting_user_action"
		c.signalDomains(SnapshotDomains{Connections: true})
		c.mu.Unlock()
		defer func() {
			c.mu.Lock()
			if lc.challenge == p {
				lc.challenge = nil
				if lc.view.State == "awaiting_user_action" {
					lc.view.State = "connecting"
				}
				c.signalDomains(SnapshotDomains{Connections: true})
			}
			c.mu.Unlock()
		}()
		select {
		case answer := <-p.answers:
			if answer == nil {
				return nil, context.Canceled
			}
			return answer, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
}

// Answers are GUI-only and are neither logged nor exposed through AI RPC.
func (c *Core) AnswerAuthentication(connection, challenge string, answers []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	lc := c.connectionState.connections[connection]
	if test := c.connectionState.connectionTests[connection]; test != nil {
		lc = test.lc
	}
	if lc == nil || lc.challenge == nil || lc.challenge.view.ID != challenge {
		return protocol.Fail("INVALID_ARGUMENT", "认证挑战已失效")
	}
	if answers != nil && len(answers) != len(lc.challenge.view.Questions) {
		return protocol.Fail("INVALID_ARGUMENT", "答案数量与挑战不匹配")
	}
	for _, answer := range answers {
		if len(answer) > 4096 || strings.ContainsRune(answer, 0) {
			return protocol.Fail("INVALID_ARGUMENT", "认证答案无效")
		}
	}
	var reply []string
	if answers != nil {
		reply = append(make([]string, 0, len(answers)), answers...)
	}
	select {
	case lc.challenge.answers <- reply:
		lc.challenge = nil
		lc.view.State = "connecting"
		c.signalDomains(SnapshotDomains{Connections: true})
		return nil
	default:
		return protocol.Fail("RESOURCE_BUSY", "认证挑战已经提交")
	}
}

func (c *Core) trustMatches(t *task) bool {
	if c.hostState.hosts[t.job.HostID].TrustedKey != t.host.TrustedKey {
		return false
	}
	if t.host.JumpHostID != "" && c.hostState.hosts[t.host.JumpHostID].Fingerprint != t.execution.JumpFingerprint {
		return false
	}
	return true
}

func sameConnectionSettings(a, b protocol.SSHSettings) bool {
	a.ChannelBudget, b.ChannelBudget = 0, 0
	return a == b
}

// Acquire the target and jump gates in a single stable order. Trust review on
// either hop cannot race the audited dispatch boundary.
func (c *Core) lockHostPath(host string) func() {
	for {
		c.mu.Lock()
		jump := c.hostState.hosts[host].JumpHostID
		c.mu.Unlock()
		ids := []string{host}
		if jump != "" && jump != host {
			ids = append(ids, jump)
		}
		sort.Strings(ids)
		gates := make([]*sync.Mutex, len(ids))
		for i, id := range ids {
			gates[i] = c.hostGate(id)
		}
		for _, gate := range gates {
			gate.Lock()
		}
		c.mu.Lock()
		stable := c.hostState.hosts[host].JumpHostID == jump
		c.mu.Unlock()
		unlock := func() {
			for i := len(gates) - 1; i >= 0; i-- {
				gates[i].Unlock()
			}
		}
		if stable {
			return unlock
		}
		unlock()
	}
}

func (c *Core) ConfigureSSH(host string, settings protocol.SSHSettings) (protocol.Host, error) {
	c.mu.Lock()
	h, ok := c.hostState.hosts[host]
	c.mu.Unlock()
	if !ok {
		return h, protocol.Fail("NOT_FOUND", "主机不存在")
	}
	return c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: h.Policy, Production: h.Production, SSH: &settings})
}

// Also lock the proposed jump so adding a dependency cannot race its deletion.
func (c *Core) lockHostEdit(host string, settings *protocol.SSHSettings) func() {
	for {
		c.mu.Lock()
		oldJump := c.hostState.hosts[host].JumpHostID
		c.mu.Unlock()
		ids := []string{host, oldJump}
		if settings != nil {
			ids = append(ids, settings.JumpHostID)
		}
		sort.Strings(ids)
		gates := []*sync.Mutex{}
		for i, id := range ids {
			if id == "" || i > 0 && ids[i-1] == id {
				continue
			}
			gates = append(gates, c.hostGate(id))
		}
		for _, gate := range gates {
			gate.Lock()
		}
		unlock := func() {
			for i := len(gates) - 1; i >= 0; i-- {
				gates[i].Unlock()
			}
		}
		c.mu.Lock()
		stable := c.hostState.hosts[host].JumpHostID == oldJump
		c.mu.Unlock()
		if stable {
			return unlock
		}
		unlock()
	}
}

func (c *Core) StoreAuthenticationSecret(host, secret string, remember bool) error {
	gate := c.hostGate(host)
	gate.Lock()
	defer gate.Unlock()
	if len(secret) > 1024 || strings.ContainsRune(secret, 0) {
		return protocol.Fail("INVALID_ARGUMENT", "凭据超过长度限制或含 NUL")
	}
	c.mu.Lock()
	h, ok := c.hostState.hosts[host]
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	if !ok {
		return protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if remember {
		if c.hostState.writeSecret != nil {
			if err := c.hostState.writeSecret(host, secret); err != nil {
				return fmt.Errorf("无法记住凭据到 WingSH 本地加密库；也可取消勾选「记住」仅用于本次运行: %w", err)
			}
		}
		h.CredentialStatus = "saved"
		if err := c.db.SaveHostWithCredentials(h, nil, nil, &store.HostCredentialMutation{Secret: &secret}); err != nil {
			return fmt.Errorf("无法记住凭据到 WingSH 本地加密库: %w", err)
		}
		c.mu.Lock()
		c.hostState.hosts[host] = h
		c.hostState.passwords[host] = secret
		c.hostState.secretSaved[host] = true
		c.signalDomains(SnapshotDomains{Hosts: true})
		c.mu.Unlock()
		return nil
	}
	return c.setPassword(host, secret, remember)
}

func (c *Core) LoadAuthenticationSecret(host string) error {
	gate := c.hostGate(host)
	gate.Lock()
	defer gate.Unlock()
	secret, err := c.getAuthenticationSecret(host)
	if err != nil {
		return err
	}
	if err := c.saveCredentialStatus(host, "saved"); err != nil {
		return err
	}
	return c.setPassword(host, secret, true)
}

func (c *Core) ForgetAuthenticationSecret(host string) error {
	gate := c.hostGate(host)
	gate.Lock()
	defer gate.Unlock()
	return c.forgetAuthenticationSecret(host)
}
func (c *Core) forgetAuthenticationSecret(host string) error {
	c.mu.Lock()
	h, ok := c.hostState.hosts[host]
	closed := c.closed
	c.mu.Unlock()
	if !ok {
		return protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if closed {
		return protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	if c.hostState.deleteSecret != nil {
		if err := c.hostState.deleteSecret(host); err != nil && !isSecretMissing(err) {
			return err
		}
	}
	h.CredentialStatus = "none"
	if err := c.db.SaveHostWithCredentials(h, nil, nil, &store.HostCredentialMutation{ClearSecret: true}); err != nil {
		return err
	}
	c.mu.Lock()
	c.hostState.hosts[host] = h
	delete(c.hostState.passwords, host)
	delete(c.hostState.secretSaved, host)
	c.signalDomains(SnapshotDomains{Hosts: true})
	c.mu.Unlock()
	return nil
}

func (c *Core) ForgetAuthenticationPrivateKey(host string) error {
	gate := c.hostGate(host)
	gate.Lock()
	defer gate.Unlock()
	c.mu.Lock()
	h, ok := c.hostState.hosts[host]
	if !ok {
		c.mu.Unlock()
		return protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if c.closed {
		c.mu.Unlock()
		return protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	c.mu.Unlock()
	h.PrivateKeyStored = false
	h.PrivateKeyName = ""
	h.PrivateKeyPath = ""
	if err := c.db.SaveHostWithCredentials(h, nil, nil, &store.HostCredentialMutation{PrivateKey: &store.HostPrivateKeyMutation{Clear: true}}); err != nil {
		return err
	}
	c.mu.Lock()
	c.hostState.hosts[host] = h
	c.signalDomains(SnapshotDomains{Hosts: true})
	c.mu.Unlock()
	return nil
}

func (c *Core) InspectPrivateKeyFile(path string) (PrivateKeyInspection, error) {
	expanded, err := expandLocalPath(path)
	if err != nil {
		return PrivateKeyInspection{}, err
	}
	if !filepath.IsAbs(expanded) || len(expanded) > 4096 {
		return PrivateKeyInspection{}, protocol.Fail("INVALID_ARGUMENT", "私钥需要本地绝对路径")
	}
	data, info, err := readPrivateKeyFile(expanded)
	clear(data)
	return info, err
}

func (c *Core) InspectPrivateKeyContent(content string) (PrivateKeyInspection, error) {
	data, info, err := normalizePrivateKey([]byte(content))
	clear(data)
	return info, err
}

func expandLocalPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "~\\") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("无法解析用户主目录: %w", err)
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

func readPrivateKeyFile(path string) ([]byte, PrivateKeyInspection, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, PrivateKeyInspection{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, PrivateKeyInspection{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, PrivateKeyInspection{}, protocol.Fail("INVALID_ARGUMENT", "私钥必须是不超过 1 MiB 的普通文件")
	}
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return nil, PrivateKeyInspection{}, err
	}
	if len(raw) > 1<<20 {
		clear(raw)
		return nil, PrivateKeyInspection{}, protocol.Fail("INVALID_ARGUMENT", "私钥文件超过 1 MiB")
	}
	data, parsed, err := normalizePrivateKey(raw)
	clear(raw)
	if err != nil {
		return nil, PrivateKeyInspection{}, err
	}
	parsed.Name = filepath.Base(path)
	return data, parsed, nil
}

func normalizePrivateKey(raw []byte) ([]byte, PrivateKeyInspection, error) {
	if len(raw) > 1<<20 {
		return nil, PrivateKeyInspection{}, protocol.Fail("INVALID_ARGUMENT", "私钥内容超过 1 MiB")
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return nil, PrivateKeyInspection{}, protocol.Fail("INVALID_ARGUMENT", "私钥内容包含非法二进制字符")
	}
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	trimmed := strings.TrimSpace(normalized)
	if trimmed == "" {
		return nil, PrivateKeyInspection{}, protocol.Fail("INVALID_ARGUMENT", "私钥内容为空")
	}
	if strings.HasPrefix(trimmed, "ssh-rsa ") ||
		strings.HasPrefix(trimmed, "ssh-ed25519 ") ||
		strings.HasPrefix(trimmed, "ecdsa-sha2-") ||
		strings.HasPrefix(trimmed, "sk-ssh-") ||
		strings.HasPrefix(trimmed, "sk-ecdsa-") ||
		strings.Contains(trimmed, "BEGIN PUBLIC KEY") ||
		strings.Contains(trimmed, "BEGIN SSH2 PUBLIC KEY") {
		return nil, PrivateKeyInspection{}, protocol.Fail("INVALID_ARGUMENT", "检测到这是公钥内容，请提供对应的私钥文件或私钥内容")
	}
	data := []byte(trimmed + "\n")
	signer, err := ssh.ParsePrivateKey(data)
	if err == nil {
		pub := signer.PublicKey()
		return data, PrivateKeyInspection{
			Encrypted:   false,
			KeyType:     pub.Type(),
			Fingerprint: ssh.FingerprintSHA256(pub),
		}, nil
	}
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		info := PrivateKeyInspection{Encrypted: true}
		if missing.PublicKey != nil {
			info.KeyType = missing.PublicKey.Type()
			info.Fingerprint = ssh.FingerprintSHA256(missing.PublicKey)
		}
		return data, info, nil
	}
	clear(data)
	return nil, PrivateKeyInspection{}, protocol.Fail("INVALID_ARGUMENT", fmt.Sprintf("私钥格式无效或不受支持：%v", err))
}

// Caller holds the host gate and mu. Persist needs_update only for a rejected
// credential loaded from local storage; temporary credentials affect the cache.
func (c *Core) rejectAuthenticationSecretLocked(id, rejected string) {
	cached, present := c.hostState.passwords[id]
	if !present || cached != rejected {
		return
	}
	saved := c.hostState.secretSaved[id]
	delete(c.hostState.passwords, id)
	delete(c.hostState.secretSaved, id)
	if !saved {
		return
	}
	h := c.hostState.hosts[id]
	h.CredentialStatus = "needs_update"
	c.mu.Unlock()
	err := c.db.SaveHost(h)
	c.mu.Lock()
	c.hostState.hosts[id] = h
	if err != nil {
		c.storageError = err.Error()
	}
}

func (c *Core) getAuthenticationSecret(host string) (string, error) {
	if c.hostState.readSecret != nil {
		return c.hostState.readSecret(host)
	}
	return c.db.HostSecret(host)
}

// Credentials reside in encrypted host_credentials; the host body holds status metadata.
// Caller holds the host gate and releases c.mu for database work.
func (c *Core) saveCredentialStatus(id, status string) error {
	c.mu.Lock()
	h, ok := c.hostState.hosts[id]
	c.mu.Unlock()
	if !ok {
		return protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if h.CredentialStatus == status {
		return nil
	}
	h.CredentialStatus = status
	if err := c.db.SaveHost(h); err != nil {
		return err
	}
	c.mu.Lock()
	c.hostState.hosts[id] = h
	c.signalDomains(SnapshotDomains{Hosts: true})
	c.mu.Unlock()
	return nil
}

func (c *Core) credentialViewLocked(h protocol.Host) protocol.Host {
	switch h.AuthMethod {
	case "private_key":
		h.CredentialKind = "private_key"
		if h.CredentialStatus == "saved" || h.CredentialStatus == "needs_update" || c.hostState.passwords[h.ID] != "" {
			h.CredentialKind = "passphrase"
		}
	case "agent":
		h.CredentialKind = "agent"
	case "keyboard_interactive":
		h.CredentialKind = "mfa"
	default:
		h.CredentialKind = "password"
	}
	if _, has := c.hostState.passwords[h.ID]; has && !c.hostState.secretSaved[h.ID] {
		h.CredentialStatus = "session"
	} else if h.CredentialStatus == "" {
		h.CredentialStatus = "none"
	}
	return h
}

func (c *Core) loadConnectionCredentials(id string) map[string]*protocol.Error {
	c.mu.Lock()
	h := c.hostState.hosts[id]
	hosts := []protocol.Host{h}
	if h.JumpHostID != "" {
		hosts = append([]protocol.Host{c.hostState.hosts[h.JumpHostID]}, hosts...)
	}
	c.mu.Unlock()
	failures := map[string]*protocol.Error{}
	for _, host := range hosts {
		c.mu.Lock()
		_, loaded := c.hostState.passwords[host.ID]
		closed := c.closed
		c.mu.Unlock()
		if closed {
			return failures
		}
		if loaded || host.ID == "" || host.AuthMethod == "agent" || host.AuthMethod == "keyboard_interactive" {
			continue
		}
		if host.CredentialStatus == "needs_update" {
			failures[host.ID] = credentialFailure(host, "rejected", "已保存的凭据被拒绝，请更新凭据")
			continue
		}
		if host.CredentialStatus == "none" {
			continue
		}
		secret, err := c.getAuthenticationSecret(host.ID)
		c.mu.Lock()
		closed = c.closed
		c.mu.Unlock()
		if closed {
			return failures
		}
		if isSecretMissing(err) {
			if err = c.saveCredentialStatus(host.ID, "none"); err != nil {
				failures[host.ID] = credentialFailure(host, "credential_store_error", "无法更新本地凭据状态")
			}
			continue
		}
		if err != nil {
			failures[host.ID] = credentialFailure(host, "credential_store_error", "无法读取 WingSH 本地保存的凭据，请检查本地数据目录后重试")
			continue
		}
		if err = c.saveCredentialStatus(host.ID, "saved"); err != nil {
			failures[host.ID] = credentialFailure(host, "credential_store_error", "无法保存本地凭据状态")
			continue
		}
		c.mu.Lock()
		if c.closed {
			c.mu.Unlock()
			return failures
		}
		c.hostState.passwords[host.ID] = secret
		if c.hostState.secretSaved == nil {
			c.hostState.secretSaved = map[string]bool{}
		}
		c.hostState.secretSaved[host.ID] = true
		c.signalDomains(SnapshotDomains{Hosts: true})
		c.mu.Unlock()
	}
	return failures
}

func (c *Core) loadConnectionPrivateKeys(id string) (map[string][]byte, map[string]*protocol.Error) {
	c.mu.Lock()
	h := c.hostState.hosts[id]
	hosts := []protocol.Host{h}
	if h.JumpHostID != "" {
		hosts = append([]protocol.Host{c.hostState.hosts[h.JumpHostID]}, hosts...)
	}
	c.mu.Unlock()
	keys := map[string][]byte{}
	failures := map[string]*protocol.Error{}
	for _, host := range hosts {
		c.mu.Lock()
		closed := c.closed
		c.mu.Unlock()
		if closed {
			clearByteMap(keys)
			return nil, failures
		}
		if host.ID == "" || host.AuthMethod != "private_key" || !host.PrivateKeyStored {
			continue
		}
		data, err := c.db.HostPrivateKey(host.ID)
		if isSecretMissing(err) {
			if host.PrivateKeyPath == "" {
				failures[host.ID] = credentialFailure(host, "missing_key", "未找到已保存的私钥，请在主机配置中重新导入或粘贴私钥")
			}
			continue
		}
		if err != nil {
			failures[host.ID] = credentialFailure(host, "credential_store_error", "无法读取 WingSH 本地保存的私钥，请检查本地数据目录后重试")
			continue
		}
		keys[host.ID] = data
	}
	return keys, failures
}

func clearByteMap(m map[string][]byte) {
	for k, v := range m {
		clear(v)
		delete(m, k)
	}
}

func credentialFailure(h protocol.Host, reason, message string) *protocol.Error {
	err := protocol.Fail("AUTH_USER_ACTION_REQUIRED", message)
	err.Details["host_id"], err.Details["reason"] = h.ID, reason
	return err
}

func validateSSHSettings(s protocol.SSHSettings, id string, hosts map[string]protocol.Host, hasStoredKey bool) error {
	switch s.AuthMethod {
	case "", "password", "private_key", "agent", "keyboard_interactive":
	default:
		return protocol.Fail("INVALID_ARGUMENT", "认证方式无效")
	}
	if s.AuthMethod == "private_key" {
		if s.PrivateKeyPath != "" && (!filepath.IsAbs(s.PrivateKeyPath) || len(s.PrivateKeyPath) > 4096) {
			return protocol.Fail("INVALID_ARGUMENT", "私钥需要本地绝对路径")
		}
		if s.PrivateKeyPath == "" && !hasStoredKey {
			return protocol.Fail("INVALID_ARGUMENT", "请选择私钥文件或粘贴私钥内容")
		}
	}
	if s.ChannelBudget != 0 && (s.ChannelBudget < 2 || s.ChannelBudget > 64) {
		return protocol.Fail("INVALID_ARGUMENT", "通道预算必须为 2–64")
	}
	if (s.ProxyVersion != "" && (!strings.HasPrefix(s.ProxyVersion, "proxy1_") || s.JumpHostID != "")) || (s.ProxyTrusted && s.ProxyVersion == "") {
		return protocol.Fail("INVALID_ARGUMENT", "代理连接配置无效或与跳板机冲突")
	}
	if s.JumpHostID != "" {
		jump, ok := hosts[s.JumpHostID]
		if !ok || jump.ID == id || jump.JumpHostID != "" || jump.ProxyVersion != "" {
			return protocol.Fail("INVALID_ARGUMENT", "跳板必须是已配置的另一台主机，仅支持单跳")
		}
	}
	for _, h := range hosts {
		if h.JumpHostID == id && (s.JumpHostID != "" || s.ProxyVersion != "") {
			return protocol.Fail("INVALID_ARGUMENT", "被用作跳板的主机不能再配置跳板")
		}
	}
	return nil
}

// Import freezes a selected matching key into application-owned trust storage.
// knownhosts performs wildcard/hashed-host/revocation matching; the source is read-only.
func (c *Core) ImportKnownHost(host, filename, fingerprint string) (protocol.Host, error) {
	c.mu.Lock()
	h, ok := c.hostState.hosts[host]
	c.mu.Unlock()
	if !ok {
		return h, protocol.Fail("NOT_FOUND", "主机不存在")
	}
	f, err := os.Open(filename)
	if err != nil {
		return h, err
	}
	data, err := io.ReadAll(io.LimitReader(f, (8<<20)+1))
	f.Close()
	if err != nil {
		return h, err
	}
	if len(data) > 8<<20 {
		return h, protocol.Fail("INVALID_ARGUMENT", "known_hosts 超过 8 MiB")
	}
	// Parse and check one frozen copy so replacement of the source cannot alter approval.
	tmp, err := os.CreateTemp("", "wingsh-knownhosts-")
	if err != nil {
		return h, err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(data); err != nil {
		tmp.Close()
		return h, err
	}
	if err = tmp.Close(); err != nil {
		return h, err
	}
	check, err := knownhosts.New(tmp.Name())
	if err != nil {
		return h, err
	}
	address := net.JoinHostPort(h.Address, strconv.Itoa(h.Port))
	for len(data) > 0 {
		_, _, key, _, rest, parseErr := ssh.ParseKnownHosts(data)
		if parseErr != nil {
			break
		}
		data = rest
		if ssh.FingerprintSHA256(key) != fingerprint {
			continue
		}
		if err = check(address, &net.TCPAddr{IP: net.ParseIP(h.Address), Port: h.Port}, key); err != nil {
			return h, err
		}
		gate := c.hostGate(host)
		gate.Lock()
		defer gate.Unlock()
		c.mu.Lock()
		defer c.mu.Unlock()
		current := c.hostState.hosts[host]
		if current.Address != h.Address || current.Port != h.Port || current.User != h.User {
			return current, protocol.Fail("RESOURCE_BUSY", "导入期间主机配置已变化")
		}
		for _, lc := range c.connectionState.connections {
			if (lc.view.HostID == host || c.hostState.hosts[lc.view.HostID].JumpHostID == host) && lc.view.State != "closed" && lc.view.State != "failed" {
				return h, protocol.Fail("RESOURCE_BUSY", "导入信任前请关闭使用该主机的连接")
			}
		}
		for _, t := range c.jobState.tasks {
			if (t.job.HostID == host || t.host.JumpHostID == host) && !t.job.Terminal() {
				return h, protocol.Fail("RESOURCE_BUSY", "导入信任前请结束该主机的任务")
			}
		}
		current.TrustedKey = base64.StdEncoding.EncodeToString(key.Marshal())
		current.Fingerprint = fingerprint
		c.mu.Unlock()
		err = c.db.SaveHost(current)
		c.mu.Lock()
		if err != nil {
			return h, err
		}
		c.hostState.hosts[host] = current
		c.signalDomains(SnapshotDomains{Hosts: true})
		return current, nil
	}
	return h, protocol.Fail("INVALID_ARGUMENT", "没有找到匹配目标和所选指纹的 known_hosts 密钥")
}

func isSecretMissing(err error) bool { return errors.Is(err, store.ErrCredentialNotFound) }
