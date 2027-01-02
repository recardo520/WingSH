package core

import (
	"context"
	"crypto/cipher"
	"encoding/json"
	"slices"
	"unicode/utf8"

	"wingsh/internal/protocol"
)

type SecretOverview struct {
	Locked   bool            `json:"locked"`
	Requests []SecretPrompt  `json:"requests,omitempty"`
	Entries  []SecretSummary `json:"entries,omitempty"`
}
type SecretPrompt struct {
	ID          string                `json:"id"`
	Caller      string                `json:"caller"`
	Workspace   string                `json:"workspace"`
	Host        string                `json:"host"`
	Environment string                `json:"environment"`
	Items       []protocol.SecretItem `json:"items"`
}
type SecretLocation struct {
	Host   string                `json:"host"`
	Target protocol.SecretTarget `json:"target"`
}
type SecretSummary struct {
	Policy      string           `json:"policy,omitempty"`
	ID          string           `json:"id"`
	Workspace   string           `json:"workspace"`
	Environment string           `json:"environment"`
	Key         string           `json:"key"`
	Type        string           `json:"type"`
	Purpose     string           `json:"purpose"`
	Version     int              `json:"version"`
	Locations   []SecretLocation `json:"locations,omitempty"`
}
type SecretDecision struct {
	Digest      string                           `json:"digest,omitempty"`
	Policy      string                           `json:"policy,omitempty"`
	Environment string                           `json:"environment,omitempty"`
	Key         string                           `json:"key,omitempty"`
	Type        string                           `json:"type,omitempty"`
	Purpose     string                           `json:"purpose,omitempty"`
	ID          string                           `json:"id"`
	Action      string                           `json:"action"`
	Version     int                              `json:"version,omitempty"`
	Values      map[string]string                `json:"values,omitempty"`
	Credentials map[string]SecretAccountPassword `json:"credentials,omitempty"`
	Files       []string                         `json:"files,omitempty"`
}

func (c *Core) secretOverview() SecretOverview {
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	out := SecretOverview{Locked: s.locked()}
	for _, r := range s.catalog.Requests {
		if r.Decision == "" {
			out.Requests = append(out.Requests, SecretPrompt{r.ID, r.Caller, r.Workspace, r.Host, r.Environment, slices.Clone(r.Items)})
		}
	}
	for _, e := range s.catalog.Entries {
		if e.Sealed == nil {
			continue
		}
		row := SecretSummary{Policy: e.Policy, ID: e.ID, Workspace: e.Workspace, Environment: e.Environment, Key: e.Key, Type: e.Type, Purpose: e.Purpose, Version: e.Version}
		for _, g := range e.Grants {
			row.Locations = append(row.Locations, SecretLocation{g.Host, g.Target})
		}
		out.Entries = append(out.Entries, row)
	}
	return out
}

// Callers hold the relevant host gates. A removed project association
// must not silently turn into an active grant when the host is added again.
func (s *secretRuntime) allowRemoval(workspace, host string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked() {
		return secretLocked()
	}
	busy := protocol.Fail("RESOURCE_BUSY", "请先在「隐私 → 项目保险库」撤销主机授权或删除相关机密")
	for _, r := range s.catalog.Requests {
		if r.Decision == "" && (workspace == "" || workspace == r.Workspace) && (host == "" || host == r.Host) {
			return protocol.Fail("RESOURCE_BUSY", "请先在「AI 审批」处理待审批的机密申请")
		}
	}
	for _, e := range s.catalog.Entries {
		if e.Sealed == nil || workspace != "" && workspace != e.Workspace {
			continue
		}
		if host == "" {
			return busy
		}
		for _, g := range e.Grants {
			if g.Host == host {
				return busy
			}
		}
	}
	return nil
}

func (c *Core) secretTrust(workspace, host string) (string, error) {
	if workspace == "" || host == "" {
		return "", secretDenied()
	}
	if err := c.fileScope(host, workspace); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.secretTrustLocked(host)
}

// Caller has already checked workspace membership and holds c.mu.
func (c *Core) secretTrustLocked(host string) (string, error) {
	h := c.hostState.hosts[host]
	if !c.allowed(host) || c.closed || c.storageError != "" {
		return "", secretDenied()
	}
	if h.TrustedKey == "" || h.Fingerprint == "" {
		return "", protocol.Fail("TRUST_REQUIRED", "请先在 WingSH 核验目标主机的 SSH 指纹")
	}
	return c.connectConfigurationLocked(host), nil
}

// Only a specific request can attest to the entire target set. A host
// summary may contain grants for unrelated paths or fields.
func scopedSecretStatus(out protocol.SecretStatus) protocol.SecretStatus {
	switch {
	case out.HostID == "":
		out.Scope = "local"
	case out.State == "":
		out.Scope = "host_summary"
	default:
		out.Scope = "exact_target"
		granted := out.State == "ready" && len(out.Items) > 0
		out.TargetGranted = &granted
	}
	return out
}

func (s secretCatalog) status(p protocol.SecretParams, trust string) protocol.SecretStatus {
	out := protocol.SecretStatus{HostID: p.HostID, Environment: p.Environment, Items: []protocol.SecretInfo{}}
	for _, e := range s.Entries {
		if e.Workspace != p.WorkspaceID || e.Environment != p.Environment || e.Sealed == nil {
			continue
		}
		st := "configured"
		for _, g := range e.Grants {
			if p.HostID != "" && e.Policy != "deny" && g.Host == p.HostID && g.Trust == trust {
				st = "ready"
				break
			}
		}
		out.Items = append(out.Items, protocol.SecretInfo{Key: e.Key, Type: e.Type, Purpose: e.Purpose, Status: st})
	}
	for _, r := range s.Requests {
		if r.Workspace != p.WorkspaceID || r.Environment != p.Environment || r.Host != p.HostID || r.Trust != trust {
			continue
		}
		if r.Decision != "" {
			continue
		}
		for _, i := range r.Items {
			if !slices.ContainsFunc(out.Items, func(x protocol.SecretInfo) bool { return x.Key == i.Key }) {
				out.Items = append(out.Items, protocol.SecretInfo{Key: i.Key, Type: i.Type, Purpose: i.Purpose, Status: "pending"})
			}
		}
	}
	return scopedSecretStatus(out)
}

func (s secretCatalog) requestStatus(r secretRequest) protocol.SecretStatus {
	out := protocol.SecretStatus{HostID: r.Host, Environment: r.Environment, RequestID: r.ID, State: r.Decision, Items: []protocol.SecretInfo{}}
	switch r.Decision {
	case "":
		out.State = "pending"
	case "allow":
		out.State = "ready"
	case "reject":
		out.State = "rejected"
	case "save":
		out.State = "configured"
	}
	for i, item := range r.Items {
		st := "missing"
		if e := s.find(r.Workspace, r.Environment, item.Key); e != nil && e.Type == item.Type {
			st = "configured"
			if e.Policy != "deny" && i < len(r.Grants) && r.Grants[i] != "" && e.grant(r.Host, r.Trust, item.Target) == r.Grants[i] {
				st = "ready"
			}
		} else if r.Decision == "" {
			st = "pending"
		}
		if st != "ready" && r.Decision == "allow" {
			out.State = "revoked"
		}
		if st == "missing" && r.Decision == "save" {
			out.State = "missing"
		}
		out.Items = append(out.Items, protocol.SecretInfo{Key: item.Key, Type: item.Type, Purpose: item.Purpose, Status: st})
	}
	return scopedSecretStatus(out)
}

func (c *Core) secretRPC(ctx context.Context, req protocol.Request) (any, error) {
	var p protocol.SecretParams
	if err := protocol.DecodeSecretJSON(req.Params, &p); err != nil {
		return nil, err
	}
	if err := p.Validate(req.Method); err != nil {
		return nil, err
	}
	auth := workspaceAuthorization(ctx)
	if auth == nil || auth.WorkspaceID != p.WorkspaceID {
		return nil, secretDenied()
	}
	if req.Method == "secrets.apply" {
		return c.applySecrets(ctx, p, req.Caller)
	}
	var trust string
	if p.HostID == "" {
		unlock := c.lockWorkspaceChanges()
		defer unlock()
		if err := c.checkWorkspaceGrant(auth); err != nil {
			return nil, err
		}
	} else {
		unlock := c.lockHostPath(p.HostID)
		defer unlock()
		if err := c.checkWorkspaceAuthorization(auth, p.HostID); err != nil {
			return nil, err
		}
		var err error
		trust, err = c.secretTrust(p.WorkspaceID, p.HostID)
		if err != nil {
			return nil, err
		}
	}
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked() {
		return nil, secretLocked()
	}
	if req.Method == "secrets.list" && p.RequestID == "" && p.IdempotencyKey == "" {
		return s.catalog.status(p, trust), nil
	}
	digest, err := protocol.Digest(p.Items)
	if err != nil {
		return nil, err
	}
	if req.Method == "secrets.list" {
		// An unmatched key is not proof that a previous request failed.
		// Never fall through to request creation or disclose other scopes.
		for _, r := range s.catalog.Requests {
			if r.Workspace != p.WorkspaceID || r.Environment != p.Environment || r.Host != p.HostID || r.Trust != trust {
				continue
			}
			byID := p.RequestID != "" && r.ID == p.RequestID
			byKey := p.IdempotencyKey != "" && r.hasKey(p.IdempotencyKey) && r.Digest == digest
			if byID || byKey {
				return s.catalog.requestStatus(r), nil
			}
		}
		return nil, protocol.Fail("NOT_FOUND", "无法核实原申请，请在桌面核对，勿重复提交")
	}
	next := s.catalog.clone()
	out := protocol.SecretStatus{HostID: p.HostID, Environment: p.Environment}
	ready := true
	for _, i := range p.Items {
		e := next.find(p.WorkspaceID, p.Environment, i.Key)
		if e != nil && e.Type != i.Type {
			return nil, protocol.Fail("INVALID_ARGUMENT", "键名已配置为其他类型")
		}
		if p.HostID != "" && e != nil && e.Policy == "deny" {
			return nil, secretDenied()
		}
		if e == nil || p.HostID != "" && e.grant(p.HostID, trust, i.Target) == "" {
			ready = false
		} else {
			status := "ready"
			if p.HostID == "" {
				status = "configured"
			}
			out.Items = append(out.Items, protocol.SecretInfo{Key: e.Key, Type: e.Type, Purpose: e.Purpose, Status: status})
		}
	}
	// Check every existing key before merging: a later record may already
	// own this key for a different manifest or target.
	var pending *secretRequest
	for i := range next.Requests {
		r := &next.Requests[i]
		if r.Workspace != p.WorkspaceID {
			continue
		}
		same := r.Host == p.HostID && r.Environment == p.Environment && r.Digest == digest && r.Trust == trust
		if r.hasKey(p.IdempotencyKey) {
			if !same {
				return nil, protocol.Fail("IDEMPOTENCY_CONFLICT", "幂等键已用于不同申请")
			}
			return next.requestStatus(*r), nil
		}
		if same && r.Decision == "" {
			pending = r
		}
	}
	if pending != nil {
		// Bound key growth and persist the association before returning the
		// shared receipt. Never mutate the live catalog on a failed commit.
		if len(pending.AdditionalKeys) >= 64 {
			return nil, secretCapacity()
		}
		a, err := s.cipher()
		if err != nil {
			return nil, err
		}
		pending.AdditionalKeys = append(slices.Clip(pending.AdditionalKeys), p.IdempotencyKey)
		if err = c.commitSecrets(next, a, "pending", pending.ID, p.HostID, req.Caller); err != nil {
			return nil, err
		}
		return next.requestStatus(*pending), nil
	}
	if ready {
		out.State = out.Items[0].Status
		return scopedSecretStatus(out), nil
	}
	for _, r := range next.Requests {
		if r.Workspace != p.WorkspaceID || r.Environment != p.Environment || r.Decision != "" {
			continue
		}
		for _, i := range p.Items {
			for _, prev := range r.Items {
				if i.Key == prev.Key && i.Type != prev.Type {
					return nil, protocol.Fail("INVALID_ARGUMENT", "待处理申请中有同名不同类型的机密")
				}
			}
		}
	}
	a, err := s.cipher()
	if err != nil {
		return nil, err
	}
	id := protocol.ID("sreq")
	next.Requests = append(next.Requests, secretRequest{ID: id, Workspace: p.WorkspaceID, Host: p.HostID, Environment: p.Environment, Caller: req.Caller, Trust: trust, IdempotencyKey: p.IdempotencyKey, Digest: digest, Items: p.Items})
	if err = c.commitSecrets(next, a, "pending", id, p.HostID, req.Caller); err != nil {
		return nil, err
	}
	return next.requestStatus(next.Requests[len(next.Requests)-1]), nil
}

// Retire the current version without losing masks for previously granted targets.
func (e *secretEntry) retireValue() {
	if len(e.Hosts) > 0 {
		e.Previous = append(e.Previous, secretPast{e.Version, e.Sealed})
	}
	e.Version++
	e.Sealed = nil
}

func validSecretValue(kind string, b []byte) bool {
	if len(b) == 0 {
		return false
	}
	if protocol.SecretFileType(kind) {
		return len(b) <= protocol.MaxFileBytes
	}
	if kind == "account_password" {
		_, err := decodeAccountPassword(b)
		return err == nil
	}
	return len(b) <= protocol.MaxTextFileBytes && utf8.Valid(b) && !slices.Contains(b, byte(0))
}

func (d SecretDecision) value(key, kind string, files map[string][]byte) ([]byte, error) {
	_, text := d.Values[key]
	credential, account := d.Credentials[key]
	_, file := files[key]
	bad := protocol.Fail("INVALID_ARGUMENT", "请填写与机密类型匹配的完整内容")
	if protocol.SecretFileType(kind) {
		if text || account || !validSecretValue(kind, files[key]) {
			return nil, bad
		}
		return files[key], nil
	}
	var b []byte
	if kind == "account_password" {
		if !account || text || file || !credential.valid() {
			return nil, bad
		}
		var err error
		b, err = json.Marshal(credential)
		if err != nil {
			return nil, bad
		}
	} else {
		if !text || account || file {
			return nil, bad
		}
		b = []byte(d.Values[key])
	}
	if !validSecretValue(kind, b) {
		clear(b)
		return nil, bad
	}
	return b, nil
}

func (d SecretDecision) provision(cat *secretCatalog, a cipher.AEAD, files map[string][]byte, workspace, env, id string, item protocol.SecretItem) (*secretEntry, error) {
	b, err := d.value(item.Key, item.Type, files)
	if err != nil {
		return nil, err
	}
	if !protocol.SecretFileType(item.Type) {
		defer clear(b)
	}
	entry := secretEntry{ID: id, Workspace: workspace, Environment: env, Key: item.Key, Type: item.Type, Purpose: item.Purpose, Version: 1}
	entry.Sealed = a.Seal(nil, nil, b, entry.aad(1))
	cat.Entries = append(cat.Entries, entry)
	return &cat.Entries[len(cat.Entries)-1], nil
}

// Desktop decisions are serialized with file preparation. Remembered scopes
// require a desktop decision. Follow-host execution does not create such grants.
func (c *Core) DecideProjectSecrets(d SecretDecision, files map[string][]byte) error {
	switch d.Action {
	case "job_save", "job_once", "job_remember":
		unlock := c.lockFileAdmission()
		defer unlock()
		_, err := c.approve(d.ID, d.Digest, d.Action != "job_save", d, files)
		return err
	}
	if d.Action == "create" {
		unlock := c.lockWorkspaceChanges()
		defer unlock()
		if _, err := c.db.Workspace(d.ID); err != nil {
			return err
		}
		if len(d.Values)+len(d.Credentials)+len(files) != 1 || !protocol.ValidSecretDefinition(d.Environment, d.Key, d.Type, d.Purpose) {
			return protocol.Fail("INVALID_ARGUMENT", "请检查环境、键名、机密类型和用途")
		}
	}
	unlockFiles := c.lockFileAdmission()
	defer unlockFiles()
	s := &c.secrets
	s.mu.Lock()
	host := ""
	for _, r := range s.catalog.Requests {
		if r.ID == d.ID {
			host = r.Host
			break
		}
	}
	var affected []string
	for _, e := range s.catalog.Entries {
		if e.ID == d.ID {
			affected = slices.Clone(e.Hosts)
			break
		}
	}
	s.mu.Unlock()
	if len(affected) > 0 {
		// Serialize replacement and revocation with the host commit boundary,
		// without holding the catalog lock during remote I/O.
		unlock := c.lockWorkspaceHostGates(affected)
		defer unlock()
	}
	if host != "" {
		unlock := c.lockHostPath(host)
		defer unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked() {
		return secretLocked()
	}
	next := s.catalog.clone()
	a, err := s.cipher()
	if err != nil {
		return err
	}
	switch d.Action {
	case "create":
		if next.find(d.ID, d.Environment, d.Key) != nil {
			return protocol.Fail("FILE_CONFLICT", "该环境中已存在同名机密")
		}
		for _, r := range next.Requests {
			if r.Decision == "" && r.Workspace == d.ID && r.Environment == d.Environment {
				for _, i := range r.Items {
					if i.Key == d.Key {
						return protocol.Fail("FILE_CONFLICT", "已有同名待处理申请，请在申请卡中填写")
					}
				}
			}
		}
		entry, err := d.provision(&next, a, files, d.ID, d.Environment, protocol.ID("sec"), protocol.SecretItem{Key: d.Key, Type: d.Type, Purpose: d.Purpose})
		if err != nil {
			return err
		}
		return c.commitSecrets(next, a, d.Action, entry.ID, "", "desktop")
	case "reject", "save", "allow":
		for i := range next.Requests {
			r := &next.Requests[i]
			if r.ID != d.ID || r.Decision != "" {
				continue
			}
			r.Decision = d.Action
			if d.Action != "reject" {
				trust := r.Trust
				if r.Host != "" {
					if current, e := c.secretTrust(r.Workspace, r.Host); e != nil || current != trust {
						return secretDenied()
					}
				} else if d.Action != "save" {
					return secretDenied()
				}
				used := 0
				for _, item := range r.Items {
					v := next.find(r.Workspace, r.Environment, item.Key)
					if v == nil {
						v, err = d.provision(&next, a, files, r.Workspace, r.Environment, protocol.ID("sec"), item)
						if err != nil {
							return err
						}
						used++
					}
					if v.Type != item.Type {
						return secretDenied()
					}
					if d.Action != "allow" {
						continue
					}
					if v.Policy == "deny" {
						return secretDenied()
					}
					if !slices.Contains(v.Hosts, r.Host) {
						v.Hosts = append(v.Hosts, r.Host)
					}
					if v.grant(host, trust, item.Target) == "" {
						if next.conflicts(host, item.Target) {
							return protocol.Fail("FILE_CONFLICT", "该位置已有授权，请先撤销旧绑定")
						}
						binding := secretBinding{Host: host, Trust: trust, ID: protocol.ID("binding"), Target: item.Target}
						v.Grants = append(v.Grants, binding)
						v.Paths = append(v.Paths, binding)
					}
					r.Grants = append(r.Grants, v.grant(host, trust, item.Target))
				}
				if used != len(d.Values)+len(d.Credentials)+len(files) {
					return protocol.Fail("FILE_CONFLICT", "配置已变化，请刷新后确认")
				}
			}
			return c.commitSecrets(next, a, d.Action, d.ID, host, "desktop")
		}
	case "policy", "replace", "revoke", "delete":
		for i := range next.Entries {
			e := &next.Entries[i]
			if e.ID != d.ID || e.Sealed == nil || e.Version != d.Version {
				continue
			}
			e.Revision++
			if d.Action == "policy" {
				if d.Policy != "follow" && d.Policy != "confirm" && d.Policy != "deny" {
					return protocol.Fail("INVALID_ARGUMENT", "无效的机密审批策略")
				}
				e.Policy = d.Policy
				if e.Policy == "deny" {
					e.Grants = nil
				}
				return c.commitSecrets(next, a, d.Action, d.ID, "", "desktop")
			}
			if d.Action != "revoke" {
				e.retireValue()
				if d.Action == "replace" {
					if len(d.Values)+len(d.Credentials)+len(files) != 1 {
						return protocol.Fail("INVALID_ARGUMENT", "请只提交当前条目的完整内容")
					}
					b, err := d.value(e.Key, e.Type, files)
					if err != nil {
						return err
					}
					if !protocol.SecretFileType(e.Type) {
						defer clear(b)
					}
					e.Sealed = a.Seal(nil, nil, b, e.aad(e.Version))
				}
			}
			if d.Action != "replace" {
				e.Grants = nil
			}
			if e.Sealed == nil && len(e.Previous) == 0 {
				next.Entries = slices.Delete(next.Entries, i, i+1)
			}
			return c.commitSecrets(next, a, d.Action, d.ID, "", "desktop")
		}
	}
	return protocol.Fail("NOT_FOUND", "申请或机密已变化，请刷新")
}
