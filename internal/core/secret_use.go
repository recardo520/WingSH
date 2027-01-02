package core

import (
	"slices"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func (v secretChange) target(ref secretReference) protocol.SecretTarget {
	if v.Command != "" {
		if v.Kind == "http" || v.Kind == "postgres" {
			digest, _ := protocol.Digest(v.Command)
			return protocol.SecretTarget{Kind: v.Kind, Path: digest}
		}
		digest, _ := protocol.Digest(v.Command)
		return protocol.SecretTarget{Kind: "sudo", Path: "sudo/v2 " + digest}
	}
	if ref.Field != "" {
		return protocol.SecretTarget{Kind: "env", Path: v.Spec.Path, Field: ref.Field}
	}
	return protocol.SecretTarget{Kind: "file", Path: v.Spec.Path}
}

func (v secretChange) newScope() bool {
	return slices.ContainsFunc(v.Refs, func(r secretReference) bool { return r.Grant == "" })
}

func (v secretChange) missing() []protocol.SecretItem {
	var items []protocol.SecretItem
	for _, ref := range v.Refs {
		if ref.CreateType != "" && !slices.ContainsFunc(items, func(it protocol.SecretItem) bool { return it.Key == ref.Key }) {
			items = append(items, protocol.SecretItem{Key: ref.Key, Type: ref.CreateType, Purpose: ref.Purpose})
		}
	}
	return items
}

// Follow inherits the job's host authorization, including temporary grants.
// New targets are frozen and checked, but do not add a separate approval gate.
func (v secretChange) requiresReview(cat secretCatalog, host string, allowMissing bool) (bool, error) {
	if err := v.check(cat, host, allowMissing); err != nil {
		return false, err
	}
	review := false
	for _, ref := range v.Refs {
		e := cat.find(v.Workspace, v.Environment, ref.Key)
		if e == nil {
			review = true
			continue
		}
		if e.Policy == "confirm" {
			review = true
		}
		if e.Policy != "" && e.Policy != "follow" && e.Policy != "confirm" {
			return false, secretDenied()
		}
	}
	return review, nil
}

// Freeze the exact use under the host gate before host auto-run and temporary
// approvals are evaluated. Never keep file plaintext in the scheduled task.
func (c *Core) secretAdmission(p protocol.StartParams, host string, auth *store.WorkspaceSession) (*secretChange, bool, error) {
	if p.SudoSecret == "" && p.CredentialUse == nil && (p.FileApply == nil || !p.FileApply.ProjectSecret) {
		return nil, false, nil
	}
	if auth == nil || auth.WorkspaceID != p.WorkspaceID {
		return nil, false, secretDenied()
	}
	trust, err := c.secretTrust(p.WorkspaceID, host)
	if err != nil {
		return nil, false, err
	}
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked() {
		return nil, false, secretLocked()
	}
	var v secretChange
	if p.SudoSecret != "" || p.CredentialUse != nil {
		key, environment := p.SudoSecret, p.SudoEnvironment
		if p.CredentialUse != nil {
			key, environment = p.CredentialUse.Key, p.CredentialUse.Environment
		}
		e := s.catalog.find(p.WorkspaceID, environment, key)
		v = secretChange{Workspace: p.WorkspaceID, Environment: environment, Trust: trust}
		switch {
		case p.Sudo != nil:
			v.Command = p.Sudo.Display()
		case p.PrivilegedFile != nil:
			v.Command = p.PrivilegedFile.PrivilegedDisplay()
		case p.CredentialUse != nil:
			v.Kind, v.Command = p.CredentialUse.Kind, p.CredentialUse.Display()
		default:
			return nil, false, secretDenied()
		}
		if e == nil && p.ProvisionPurpose != "" {
			v.Refs = []secretReference{{ID: protocol.ID("sec"), Key: p.SudoSecret, Version: 1, CreateType: "password", Purpose: p.ProvisionPurpose}}
		} else {
			if e == nil {
				return nil, false, secretDenied()
			}
			if p.CredentialUse != nil {
				if e.Type != "account_password" && e.Type != "password" && e.Type != "text" && e.Type != "token" && e.Type != "api_key" {
					return nil, false, secretDenied()
				}
				needsAccount := p.CredentialUse.Kind == "postgres" || p.CredentialUse.Auth == "basic"
				if e.Type == "account_password" {
					if !needsAccount || p.CredentialUse.User != "" {
						return nil, false, protocol.Fail("INVALID_ARGUMENT", "账号密码条目用于 HTTPS Basic 或 PostgreSQL，账号从条目读取，请省略 --user")
					}
				} else if needsAccount && p.CredentialUse.User == "" {
					return nil, false, protocol.Fail("INVALID_ARGUMENT", "单值密码认证需要提供 --user，或改为引用账号密码条目")
				}
			} else if e.Type != "password" && e.Type != "text" {
				return nil, false, secretDenied()
			}
			ref := secretReference{ID: e.ID, Key: e.Key, Version: e.Version, Revision: e.Revision}
			ref.Grant = e.grant(host, trust, v.target(ref))
			v.Refs = []secretReference{ref}
		}
	} else {
		r, err := c.db.FileRecord(p.FileApply.ChangeID)
		if err != nil {
			return nil, false, err
		}
		v, _, err = s.change(r)
		if err != nil {
			return nil, false, err
		}
		clear(v.Before)
		v.Before = nil
		if r.HostID != host || v.Workspace != p.WorkspaceID || v.Trust != trust || v.Command != "" {
			return nil, false, secretDenied()
		}
	}
	review, err := v.requiresReview(s.catalog, host, true)
	return &v, review, err
}

func (v secretChange) verifyTask(t *task) error {
	digest, err := protocol.Digest(v)
	if err != nil || digest != t.execution.SecretDigest || !t.authorizedWorkspace(v.Workspace) {
		return secretDenied()
	}
	return nil
}

// Enrol protection before SFTP staging or sudo authentication, including for
// one-shot approvals. Only the desktop can ask us to retain a new binding.
func (c *Core) activateSecretUse(t *task) error {
	v := t.secretUse
	if v == nil {
		if t.execution.SecretDigest != "" || t.execution.SudoSecret != "" || t.execution.CredentialUse != nil || t.execution.FileApply != nil && t.execution.FileApply.ProjectSecret {
			return secretDenied()
		}
		return nil
	}
	if err := v.verifyTask(t); err != nil {
		return err
	}
	if digest, err := executionDigest(t.host, t.execution, t.script); err != nil || digest != t.job.ExecutionDigest {
		return secretDenied()
	}
	host := t.job.HostID
	unlock := c.lockHostPath(host)
	defer unlock()
	if err := c.checkTaskWorkspace(t); err != nil {
		return err
	}
	trust, err := c.secretTrust(v.Workspace, host)
	if err != nil || trust != v.Trust {
		return secretDenied()
	}
	c.mu.Lock()
	hostPolicy := c.hostState.hosts[host].Policy
	valid := !c.closed && t.job.State == "preparing" && c.trustMatches(t) && c.grantAllows(t) && (t.secretApproved || hostPolicy == "auto" || t.job.ApprovalGrantID != "")
	c.mu.Unlock()
	if !valid {
		return secretDenied()
	}
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locked() {
		return secretLocked()
	}
	review, err := v.requiresReview(s.catalog, host, false)
	if err != nil || review && !t.secretApproved {
		return secretDenied()
	}
	if !v.newScope() {
		return nil
	}
	next := s.catalog.clone()
	changed := false
	for _, ref := range v.Refs {
		if ref.Grant != "" {
			continue
		}
		e := next.find(v.Workspace, v.Environment, ref.Key)
		target := v.target(ref)
		isFile := target.Kind == "env" || target.Kind == "file"
		if isFile && next.conflicts(host, target) {
			return protocol.Fail("FILE_CONFLICT", "目标已有其他写入授权，请先撤销旧绑定")
		}
		if !slices.Contains(e.Hosts, host) {
			e.Hosts = append(e.Hosts, host)
			changed = true
		}
		binding := secretBinding{Host: host, Trust: trust, Target: target}
		if isFile && !slices.ContainsFunc(e.Paths, func(loc secretBinding) bool { return loc.Host == host && loc.Target == target }) {
			e.Paths = append(e.Paths, binding)
			changed = true
		}
		if t.rememberScope && e.grant(host, trust, target) == "" {
			binding.ID = protocol.ID("binding")
			e.Grants = append(e.Grants, binding)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	a, err := s.cipher()
	if err != nil {
		return err
	}
	action, caller := "auto", t.job.Caller
	if t.secretApproved {
		action, caller = "once", "desktop"
	}
	if t.rememberScope {
		action = "remember"
	}
	return c.commitSecrets(next, a, action, t.job.ID, host, caller)
}

func (cat secretCatalog) conflicts(host string, target protocol.SecretTarget) bool {
	for _, e := range cat.Entries {
		for _, g := range e.Grants {
			if g.Host == host && g.Target.Path == target.Path && (g.Target.Kind != target.Kind || g.Target.Field == target.Field) {
				return true
			}
		}
	}
	return false
}

// Bind newly filled values to the IDs frozen in this particular approval.
// A concurrent create, import or replacement must never silently win.
func (c *Core) provisionJob(t *task, d SecretDecision, files map[string][]byte) error {
	v := t.secretUse
	host := t.job.HostID
	if err := v.verifyTask(t); err != nil {
		return err
	}
	if err := c.checkTaskWorkspace(t); err != nil {
		return err
	}
	trust, err := c.secretTrust(v.Workspace, host)
	if err != nil || trust != v.Trust {
		return secretDenied()
	}
	s := &c.secrets
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := v.check(s.catalog, host, true); err != nil {
		return err
	}
	a, err := s.cipher()
	if err != nil {
		return err
	}
	next := s.catalog.clone()
	count := 0
	for _, ref := range v.Refs {
		if ref.CreateType == "" || next.find(v.Workspace, v.Environment, ref.Key) != nil {
			continue
		}
		for _, pending := range next.Requests {
			if pending.Decision == "" && pending.Workspace == v.Workspace && pending.Environment == v.Environment && slices.ContainsFunc(pending.Items, func(i protocol.SecretItem) bool { return i.Key == ref.Key }) {
				return protocol.Fail("FILE_CONFLICT", "已有同名待处理申请，请先处理原申请")
			}
		}
		item := protocol.SecretItem{Key: ref.Key, Type: ref.CreateType, Purpose: ref.Purpose}
		if _, err = d.provision(&next, a, files, v.Workspace, v.Environment, ref.ID, item); err != nil {
			return err
		}
		count++
	}
	if count == 0 || len(d.Values)+len(d.Credentials)+len(files) != count {
		return secretDenied()
	}
	return c.commitSecrets(next, a, "save", t.job.ID, host, "desktop")
}
