package core

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconfig"
	"wingsh/internal/store"
)

type SSHImportCandidate struct {
	sshconfig.Candidate
	ExistingID string `json:"existing_id,omitempty"`
	Conflict   string `json:"conflict,omitempty"`
}
type SSHImportPreview struct {
	Path       string               `json:"path"`
	Digest     string               `json:"digest"`
	Candidates []SSHImportCandidate `json:"candidates"`
	Warnings   []string             `json:"warnings,omitempty"`
}
type SSHImportResult struct {
	Alias  string `json:"alias"`
	HostID string `json:"host_id,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (c *Core) SSHImportPreview(name string) (SSHImportPreview, error) {
	home, e := os.UserHomeDir()
	if e != nil {
		return SSHImportPreview{}, e
	}
	if name == "" {
		name = filepath.Join(home, ".ssh", "config")
	}
	if strings.HasPrefix(name, "~/") {
		name = filepath.Join(home, name[2:])
	}
	name, e = filepath.Abs(name)
	if e != nil {
		return SSHImportPreview{}, e
	}
	name, e = filepath.EvalSymlinks(name)
	if e != nil {
		return SSHImportPreview{}, e
	}
	b, warnings, e := sshconfig.ReadWithWarnings(name, home)
	if e != nil {
		return SSHImportPreview{}, protocol.Fail("CONFIG_UNSUPPORTED", e.Error())
	}
	current, e := user.Current()
	if e != nil {
		return SSHImportPreview{}, e
	}
	entries, e := sshconfig.Parse(string(b), home, current.Username)
	if e != nil {
		return SSHImportPreview{}, protocol.Fail("CONFIG_UNSUPPORTED", e.Error())
	}
	sources, e := c.db.SSHSources(name)
	if e != nil {
		return SSHImportPreview{}, e
	}
	sourceByAlias := map[string]store.SSHSource{}
	for _, s := range sources {
		sourceByAlias[s.Alias] = s
	}
	// Freeze both the effective configuration and the warnings reviewed by the user.
	digest, e := protocol.Digest(struct {
		Configuration string
		Warnings      []string
	}{string(b), warnings})
	if e != nil {
		return SSHImportPreview{}, e
	}
	preview := SSHImportPreview{Path: name, Digest: digest, Warnings: warnings, Candidates: []SSHImportCandidate{}}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range entries {
		v := SSHImportCandidate{Candidate: entry}
		if source, ok := sourceByAlias[entry.Alias]; ok {
			v.ExistingID = source.HostID
			if h, ok := c.hostState.hosts[source.HostID]; !ok || store.SSHConnectionDigest(h) != source.Baseline {
				v.Conflict = "主机已在 WingSH 中修改；本次不会覆盖，请手动合并"
			}
		} else {
			for _, h := range c.hostState.hosts {
				if h.Name == entry.Alias {
					v.Conflict = "已有同名主机但未与此配置绑定，不自动覆盖"
					break
				}
			}
		}
		if entry.IdentityFile == "" && entry.IdentityAgent != "" {
			v.Warnings = append(v.Warnings, "导入后需在主机表单明确选择 Agent 公钥")
		}
		preview.Candidates = append(preview.Candidates, v)
	}
	return preview, nil
}

// One import session at a time; every host and its source baseline commit in
// the same SaveHost transaction. Partial results stay explicit and retryable.
var sshImportMu sync.Mutex

func (c *Core) SSHImportApply(name, digest string, aliases []string) ([]SSHImportResult, error) {
	sshImportMu.Lock()
	defer sshImportMu.Unlock()
	preview, e := c.SSHImportPreview(name)
	if e != nil {
		return nil, e
	}
	if preview.Digest != digest {
		return nil, protocol.Fail("CONFIG_CONFLICT", "配置文件已变化，请重新预览")
	}
	if len(aliases) == 0 || len(aliases) > 200 {
		return nil, protocol.Fail("INVALID_ARGUMENT", "请选择 1–200 个主机")
	}
	candidates := map[string]SSHImportCandidate{}
	for _, v := range preview.Candidates {
		candidates[v.Alias] = v
	}
	selected := map[string]bool{}
	for _, a := range aliases {
		if selected[a] {
			return nil, protocol.Fail("INVALID_ARGUMENT", "导入别名重复")
		}
		if _, ok := candidates[a]; !ok {
			return nil, protocol.Fail("NOT_FOUND", "配置别名不存在")
		}
		selected[a] = true
	}
	sources, e := c.db.SSHSources(preview.Path)
	if e != nil {
		return nil, e
	}
	sourceByAlias := map[string]store.SSHSource{}
	for _, s := range sources {
		sourceByAlias[s.Alias] = s
	}
	results := map[string]SSHImportResult{}
	visiting := map[string]bool{}
	var apply func(string) SSHImportResult
	apply = func(alias string) SSHImportResult {
		if r, ok := results[alias]; ok {
			return r
		}
		r := SSHImportResult{Alias: alias}
		candidate := candidates[alias]
		fail := func(msg string) SSHImportResult { r.Error = msg; results[alias] = r; return r }
		if visiting[alias] {
			return fail("跳板引用形成循环")
		}
		if !candidate.Supported || candidate.Conflict != "" {
			return fail("配置不支持或存在本地冲突：" + candidate.Conflict)
		}
		visiting[alias] = true
		defer delete(visiting, alias)
		jumpID := ""
		if jump := candidate.Jump; jump != "" {
			if selected[jump] {
				dep := apply(jump)
				if dep.Error != "" {
					return fail("跳板导入失败：" + dep.Error)
				}
				jumpID = dep.HostID
			} else if source, ok := sourceByAlias[jump]; ok {
				jumpID = source.HostID
			} else {
				c.mu.Lock()
				for _, h := range c.hostState.hosts {
					if h.Name == jump {
						if jumpID != "" {
							jumpID = ""
							break
						}
						jumpID = h.ID
					}
				}
				c.mu.Unlock()
			}
			if jumpID == "" {
				return fail("请一并选择跳板别名，或先在 WingSH 配置唯一同名跳板")
			}
		}
		ssh := protocol.SSHSettings{AuthMethod: "password", AgentSocket: candidate.IdentityAgent, JumpHostID: jumpID}
		if candidate.IdentityAgent != "" {
			ssh.AuthMethod = "agent"
		}
		if candidate.IdentityFile != "" {
			ssh.AuthMethod = "private_key"
			ssh.PrivateKeyPath = candidate.IdentityFile
		}
		source := store.SSHSource{Path: preview.Path, Alias: alias}
		in := HostInput{ID: candidate.ExistingID, Name: alias, Address: candidate.Address, Port: candidate.Port, User: candidate.User, Policy: "confirm", SSH: &ssh, SSHSource: &source}
		if candidate.HasProxy {
			in.Proxy = &ProxyInput{Command: candidate.ProxyCommand, Alias: alias}
		}
		if in.ID != "" {
			c.mu.Lock()
			old, ok := c.hostState.hosts[in.ID]
			c.mu.Unlock()
			if !ok {
				return fail("已导入主机不存在")
			}
			if old.ProxyVersion != "" && !candidate.HasProxy {
				return fail("配置文件移除了代理，请先在主机表单手动确认新的连接方式")
			}
			in.Name = old.Name
			in.Policy = old.Policy
			in.Production = old.Production
			ssh.ChannelBudget = old.ChannelBudget
			if ssh.AgentSocket == old.AgentSocket && ssh.AuthMethod == old.AuthMethod {
				ssh.AgentFingerprint = old.AgentFingerprint
			}
			source.Baseline = sourceByAlias[alias].Baseline
		}
		h, e := c.SaveHost(in)
		if e != nil {
			return fail(e.Error())
		}
		r.HostID = h.ID
		results[alias] = r
		return r
	}
	out := []SSHImportResult{}
	for _, alias := range aliases {
		out = append(out, apply(alias))
	}
	return out, nil
}
