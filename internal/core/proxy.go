package core

import (
	"encoding/json"
	"strings"

	"wingsh/internal/protocol"
	"wingsh/internal/sshconfig"
	"wingsh/internal/sshconn"
)

// Only the Desktop host editor can supply these fields. A review is valid
// for a draft test; persisting trust requires a separate explicit choice.
type ProxyInput struct {
	Command string `json:"command"`
	Alias   string `json:"alias,omitempty"`
	Review  string `json:"review,omitempty"`
	Trust   bool   `json:"trust,omitempty"`
}

type ProxyReview struct {
	Path   string   `json:"path"`
	Args   []string `json:"args"`
	Digest string   `json:"digest"`
}

func proxyArgs(h protocol.Host, input ProxyInput) ([]string, error) {
	args, err := sshconfig.ProxyArgs(input.Command, h.Address, h.Port, h.User, input.Alias)
	if err != nil {
		return nil, protocol.Fail("INVALID_ARGUMENT", err.Error())
	}
	return args, nil
}

func inspectProxy(h protocol.Host, input ProxyInput) (*sshconn.ProxyProgram, error) {
	args, err := proxyArgs(h, input)
	if err != nil {
		return nil, err
	}
	return sshconn.InspectProxy(h, input.Command, input.Alias, args)
}

func (c *Core) InspectProxy(input ProxyInput, address string, port int, user string) (ProxyReview, error) {
	h := protocol.Host{Address: strings.TrimSpace(address), Port: port, User: strings.TrimSpace(user)}
	if h.Address == "" || h.User == "" || port < 1 || port > 65535 {
		return ProxyReview{}, protocol.Fail("INVALID_ARGUMENT", "请先填写目标地址、端口和用户")
	}
	p, err := inspectProxy(h, input)
	if err != nil {
		return ProxyReview{}, err
	}
	return ProxyReview{Path: p.Path, Args: p.Args, Digest: p.Review}, nil
}

func (c *Core) proxyConfig(h protocol.Host) (ProxyInput, error) {
	var input ProxyInput
	data, err := c.db.HostProxy(h.ID, h.ProxyVersion)
	defer clear(data)
	if err != nil || json.Unmarshal(data, &input) != nil || input.Trust != h.ProxyTrusted {
		return ProxyInput{}, protocol.Fail("CONFIG_CONFLICT", "代理配置缺失或无法解密，请在主机设置中重新配置")
	}
	return input, nil
}

func (c *Core) EditProxy(id, version string) (ProxyInput, error) {
	c.mu.Lock()
	h, ok := c.hostState.hosts[id]
	c.mu.Unlock()
	if !ok || version == "" || h.ProxyVersion != version {
		return ProxyInput{}, protocol.Fail("CONFIG_CONFLICT", "主机配置已变化，请重新打开")
	}
	return c.proxyConfig(h)
}

func checkedProxy(h protocol.Host, input ProxyInput) (*sshconn.ProxyProgram, error) {
	if input.Review == "" {
		return nil, protocol.Fail("PROXY_REVIEW_REQUIRED", "请在主机设置中核对本机代理程序及参数")
	}
	p, err := inspectProxy(h, input)
	if err != nil {
		return nil, err
	}
	if input.Review != p.Review {
		return nil, protocol.Fail("PROXY_REVIEW_REQUIRED", "代理程序或目标已变化，请在主机设置中重新确认")
	}
	return p, nil
}

func (c *Core) savedProxy(h protocol.Host) (*sshconn.ProxyProgram, error) {
	if h.ProxyVersion == "" && !h.ProxyTrusted {
		return nil, nil
	}
	if !h.ProxyTrusted || h.JumpHostID != "" || !strings.HasPrefix(h.ProxyVersion, "proxy1_") {
		return nil, protocol.Fail("PROXY_REVIEW_REQUIRED", "请在主机设置中核对并信任本机代理程序")
	}
	input, err := c.proxyConfig(h)
	if err != nil {
		return nil, err
	}
	return checkedProxy(h, input)
}

// Called while the host gate (not Core.mu) freezes the previous revision.
// A stale editor must never silently replace a proxy with a direct route.
func (c *Core) prepareProxy(in HostInput, old protocol.Host, h *protocol.Host, test bool) ([]byte, *sshconn.ProxyProgram, error) {
	h.ProxyVersion, h.ProxyTrusted = old.ProxyVersion, old.ProxyTrusted
	if in.SSHSource == nil && in.SSH != nil && in.SSH.ProxyVersion != old.ProxyVersion {
		return nil, nil, protocol.Fail("CONFIG_CONFLICT", "代理版本已变化，请重新打开主机设置")
	}
	if in.RemoveProxy {
		if in.Proxy != nil || in.SSHSource != nil || in.SSH == nil || old.ProxyVersion == "" {
			return nil, nil, protocol.Fail("INVALID_ARGUMENT", "代理配置冲突")
		}
		h.ProxyVersion, h.ProxyTrusted = "", false
		return nil, nil, nil
	}
	if in.Proxy == nil {
		if old.ProxyVersion != "" && (old.Address != h.Address || old.Port != h.Port || old.User != h.User || test) {
			return nil, nil, protocol.Fail("PROXY_REVIEW_REQUIRED", "请先核对代理配置")
		}
		return nil, nil, nil
	}
	input := *in.Proxy
	if in.SSHSource != nil {
		input.Trust = false
		input.Review = ""
	}
	if h.JumpHostID != "" {
		return nil, nil, protocol.Fail("INVALID_ARGUMENT", "跳板机和代理命令不能同时使用")
	}
	var program *sshconn.ProxyProgram
	var err error
	if test || input.Trust {
		program, err = checkedProxy(*h, input)
	} else {
		input.Review = ""
		_, err = proxyArgs(*h, input)
	}
	if err != nil {
		return nil, nil, err
	}
	if old.ProxyVersion != "" && old.Address == h.Address && old.Port == h.Port && old.User == h.User {
		prior, e := c.proxyConfig(old)
		if e != nil {
			return nil, nil, e
		}
		if prior == input || (test && prior.Command == input.Command && prior.Alias == input.Alias) {
			return nil, program, nil
		}
	}
	h.ProxyVersion = protocol.ID("proxy1")
	h.ProxyTrusted = input.Trust
	data, err := json.Marshal(input)
	return data, program, err
}
