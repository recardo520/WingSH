package core

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/zalando/go-keyring"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

const secretService = "WingSH.ProjectSecrets.v1"

type secretRuntime struct {
	// Writers serialize before Core.mu. Readers on SSH output paths never
	// acquire the writer lock or talk to the OS credential service.
	mu       sync.Mutex
	account  string
	keyCheck []byte
	catalog  secretCatalog
	guard    atomic.Pointer[secretProtection]
	key      func(string, bool) (cipher.AEAD, error)
}

type secretCatalog struct {
	Entries  []secretEntry
	Requests []secretRequest
}
type secretEntry struct {
	ID, Workspace, Environment, Key, Type, Purpose string
	Policy                                         string
	Revision                                       int // Policy changes and revocation invalidate pending uses without rotating the value.
	Version                                        int
	Sealed                                         []byte
	Grants                                         []secretBinding
	// Previous material remains match-only after rotation or revocation.
	Previous []secretPast
	Hosts    []string
	Paths    []secretBinding
}
type secretPast struct {
	Version int
	Sealed  []byte
}
type secretBinding struct {
	Host, Trust, ID string
	Target          protocol.SecretTarget
}
type secretRequest struct {
	// Additional keys share the original approval and expire with its record.
	AdditionalKeys                                                                    []string `json:",omitempty"`
	Grants                                                                            []string
	ID, Workspace, Host, Environment, Trust, Caller, IdempotencyKey, Digest, Decision string
	Items                                                                             []protocol.SecretItem
}

func (r secretRequest) hasKey(key string) bool {
	return r.IdempotencyKey == key || slices.Contains(r.AdditionalKeys, key)
}

type secretProtection struct {
	projects map[string]*redact.SecretFilter
	hosts    map[string]*redact.SecretFilter
	paths    map[string]map[string]bool
	locked   bool
}

func secretDenied() error {
	return protocol.Fail("PERMISSION_DENIED", "机密未授权、目标已变化或文件受保护，请在桌面检查项目保险库")
}
func secretLocked() error {
	return protocol.Fail("SECRETS_LOCKED", "项目保险库无法解锁，请检查系统凭据服务及原始密钥")
}
func secretCapacity() error {
	return protocol.Fail("QUOTA_EXCEEDED", "项目保险库或回显保护超出容量，未保存更改")
}

func systemSecretKey(account string, create bool) (cipher.AEAD, error) {
	if create {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		defer clear(raw)
		if err := keyring.Set(secretService, account, base64.RawStdEncoding.EncodeToString(raw)); err != nil {
			return nil, secretLocked()
		}
	}
	encoded, err := keyring.Get(secretService, account)
	if err != nil {
		return nil, secretLocked()
	}
	raw, err := base64.RawStdEncoding.DecodeString(encoded)
	if err != nil || len(raw) != 32 {
		return nil, secretLocked()
	}
	defer clear(raw)
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, secretLocked()
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (e secretEntry) aad(version int) []byte {
	raw, _ := json.Marshal([]any{"project-value-v1", e.Workspace, e.Environment, e.ID, e.Key, e.Type, version})
	return raw
}
func (e secretEntry) open(a cipher.AEAD) ([]byte, error) {
	b, err := a.Open(nil, nil, e.Sealed, e.aad(e.Version))
	if err != nil {
		return nil, secretLocked()
	}
	return b, nil
}
func (s secretCatalog) find(workspace, env, key string) *secretEntry {
	for i := range s.Entries {
		v := &s.Entries[i]
		if v.Workspace == workspace && v.Environment == env && v.Key == key && v.Sealed != nil {
			return v
		}
	}
	return nil
}
func (e secretEntry) grant(host, trust string, t protocol.SecretTarget) string {
	for _, g := range e.Grants {
		if g.Host == host && g.Trust == trust && g.Target == t {
			return g.ID
		}
	}
	return ""
}
func (s secretCatalog) clone() secretCatalog {
	out := secretCatalog{Entries: slices.Clone(s.Entries), Requests: slices.Clone(s.Requests)}
	for i := range out.Entries {
		e := &out.Entries[i]
		e.Grants = slices.Clone(e.Grants)
		e.Paths = slices.Clone(e.Paths)
		e.Hosts = slices.Clone(e.Hosts)
		e.Previous = slices.Clone(e.Previous)
	}
	return out
}
func (c *Core) initSecrets() error {
	c.secrets.key = systemSecretKey
	return c.loadSecrets()
}
func (c *Core) loadSecrets() error {
	account, data, err := c.db.SecretCatalog()
	if err != nil {
		return err
	}
	if account == "" && data == nil {
		return nil
	}
	c.secrets.account = account
	c.secrets.guard.Store(&secretProtection{locked: true})
	a, err := c.secrets.key(account, false)
	if err != nil {
		return nil
	} // Keep the desktop available for explicit unlock; AI reads remain blocked.
	raw, err := a.Open(nil, nil, data, []byte(secretService+account))
	if err != nil {
		return nil
	}
	defer clear(raw)
	var next secretCatalog
	if json.Unmarshal(raw, &next) != nil {
		return secretLocked()
	}
	guard, err := next.protection(a)
	if err != nil {
		return err
	}
	c.secrets.keyCheck = a.Seal(nil, nil, nil, []byte(secretService+account))
	c.secrets.catalog = next
	c.secrets.guard.Store(guard)
	return nil
}
func (c *Core) UnlockProjectSecrets() error {
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.locked() {
		return nil
	}
	if err := c.loadSecrets(); err != nil {
		return err
	}
	if s.locked() {
		return secretLocked()
	}
	c.secretChanged()
	return nil
}
func (s *secretRuntime) locked() bool { g := s.guard.Load(); return g != nil && g.locked }
func (s *secretRuntime) filter(host string) *redact.SecretFilter {
	g := s.guard.Load()
	if g == nil {
		return nil
	}
	if g.locked {
		return redact.LockedSecretFilter()
	}
	return g.hosts[host]
}
func (s *secretRuntime) safeError(e *protocol.Error) *protocol.Error {
	g := s.guard.Load()
	if e == nil || g == nil || g.locked {
		return e
	}
	details, err := json.Marshal(e.Details)
	if err != nil {
		return protocol.Fail(e.Code, "[protected]")
	}
	for _, f := range g.hosts {
		if f.Mask(e.Message) != e.Message || f.Mask(string(details)) != string(details) {
			return protocol.Fail(e.Code, "[protected]")
		}
	}
	return e
}

func (s *secretRuntime) protected(host, path string) bool {
	g := s.guard.Load()
	return g != nil && (g.locked || g.paths[host][path])
}

func (s secretCatalog) protection(a cipher.AEAD) (*secretProtection, error) {
	g := &secretProtection{hosts: map[string]*redact.SecretFilter{}, paths: map[string]map[string]bool{}}
	g.projects = map[string]*redact.SecretFilter{}
	projectValues := map[string][]string{}
	values := map[string][]string{}
	budget := 0
	for _, e := range s.Entries {
		for _, t := range e.Paths {
			if g.paths[t.Host] == nil {
				g.paths[t.Host] = map[string]bool{}
			}
			g.paths[t.Host][t.Target.Path] = true
		}
		versions := slices.Clone(e.Previous)
		if len(e.Sealed) > 0 {
			versions = append(versions, secretPast{e.Version, e.Sealed})
		}
		for _, v := range versions {
			b, err := a.Open(nil, nil, v.Sealed, e.aad(v.Version))
			if err != nil {
				return nil, secretLocked()
			}
			lines, err := secretValueLiterals(e.Type, b)
			clear(b)
			if err != nil {
				return nil, err
			}
			projectValues[e.Workspace] = append(projectValues[e.Workspace], lines...)
			for _, h := range e.Hosts {
				for _, lit := range lines {
					budget += len(lit) + 16
				}
				if budget > 2<<20 {
					return nil, secretCapacity()
				}
				values[h] = append(values[h], lines...)
			}
		}
	}
	for workspace, items := range projectValues {
		g.projects[workspace] = redact.NewSecretFilter(items)
	}
	for host, items := range values {
		g.hosts[host] = redact.NewSecretFilter(items)
	}
	return g, nil
}

func (c *Core) secretChanged() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.signalDomains(SnapshotDomains{Workspaces: true})
}

// All catalog mutations use copy-on-write and a single SQLite transaction
// including the audit event. Failed writes cannot publish new grants.
func (c *Core) commitSecrets(next secretCatalog, a cipher.AEAD, action, id, host, caller string) error {
	s := &c.secrets
	for len(next.Requests) > 512 {
		idx := slices.IndexFunc(next.Requests, func(r secretRequest) bool { return r.Decision != "" })
		if idx < 0 {
			return secretCapacity()
		}
		next.Requests = slices.Delete(next.Requests, idx, idx+1)
	}
	if len(next.Entries) > 512 {
		return secretCapacity()
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	defer clear(raw)
	if len(raw) > 64<<20 {
		return secretCapacity()
	}
	g := s.guard.Load()
	// Requests alone do not change any bindings or literal matchers.
	if action != "pending" && action != "reject" {
		g, err = next.protection(a)
		if err != nil {
			return err
		}
	}
	body := a.Seal(nil, nil, raw, []byte(secretService+s.account))
	event := protocol.Activity{ResourceID: id, HostID: host, Caller: caller, Method: "secrets." + action, RequestID: protocol.ID("audit")}
	if err = c.db.SaveSecretCatalog(s.account, body, event); err != nil {
		return err
	}
	s.catalog = next
	s.guard.Store(g)
	c.secretChanged()
	return nil
}

func (s *secretRuntime) cipher() (cipher.AEAD, error) {
	if s.locked() {
		return nil, secretLocked()
	}
	if s.account == "" {
		id := protocol.ID("vault")
		a, err := s.key(id, true)
		if err != nil {
			return nil, err
		}
		s.account = id
		s.keyCheck = a.Seal(nil, nil, nil, []byte(secretService+id))
		return a, nil
	}
	a, err := s.key(s.account, false)
	if err == nil {
		_, err = a.Open(nil, nil, s.keyCheck, []byte(secretService+s.account))
	}
	if err != nil {
		return nil, secretLocked()
	}
	return a, nil
}
