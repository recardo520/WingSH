package cli

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"wingsh/internal/buildinfo"
	"wingsh/internal/protocol"
)

func (c *cli) resolveHost(target string) (protocol.Host, error) {
	if err := c.ensureWorkspace(); err != nil {
		return protocol.Host{}, err
	}
	// The current invocation's workspace already contains the authorized IDs.
	// Names still require discovery, including duplicate-name detection.
	if c.workspace != nil && strings.HasPrefix(target, "host_") && c.hostInScope(target) {
		return protocol.Host{ID: target}, nil
	}
	if c.discoveredHosts == nil {
		hosts, err := listAll[protocol.Host](c, "hosts.list", protocol.ListParams{WorkspaceID: c.workspaceID()})
		if err != nil {
			return protocol.Host{}, err
		}
		c.discoveredHosts = hosts
	}
	hosts := c.discoveredHosts
	for _, h := range hosts {
		if h.ID == target {
			if err := c.checkHostScope(h.ID); err != nil {
				return protocol.Host{}, err
			}
			return h, nil
		}
	}
	var matches []protocol.Host
	for _, h := range hosts {
		if h.Name == target && c.hostInScope(h.ID) {
			matches = append(matches, h)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		ids := []string{}
		for _, h := range matches {
			ids = append(ids, h.ID)
		}
		return protocol.Host{}, invalid("主机名重复，请使用 Host ID: " + strings.Join(ids, ", "))
	}
	if c.workspace != nil {
		return protocol.Host{}, c.scopeError()
	}
	return protocol.Host{}, protocol.Fail("NOT_FOUND", "找不到主机: "+target)
}
func (c *cli) hostFilter(value string, explicit bool) (string, error) {
	if err := c.ensureWorkspace(); err != nil {
		return "", err
	}
	// Discovery must not silently hide other hosts because of a saved terminal.
	target := contextValue(value, explicit, "WINGSH_HOST", "")
	if target == "" {
		return "", nil
	}
	host, err := c.resolveHost(target)
	if err != nil {
		return "", err
	}
	return host.ID, nil
}

type connectionOptions struct {
	method, key                                      string
	explicit, requireReady, allowMissing, disconnect bool
}

func (c *cli) selectConnection(target, connection string, opts connectionOptions) (protocol.Connection, error) {
	if err := c.ensureWorkspace(); err != nil {
		return protocol.Connection{}, err
	}
	s, err := c.loadSession()
	if err != nil {
		return protocol.Connection{}, err
	}
	host := contextValue(target, target != "", "WINGSH_HOST", s.Host)
	selected := contextValue(connection, opts.explicit, "WINGSH_CONNECTION", "")
	if _, hostSet := os.LookupEnv("WINGSH_HOST"); target == "" && !hostSet && selected != "" {
		host = ""
	}
	var h protocol.Host
	if host != "" {
		h, err = c.resolveHost(host)
		if err != nil {
			return protocol.Connection{}, err
		}
	}
	fromSession := false
	if !opts.explicit {
		if _, set := os.LookupEnv("WINGSH_CONNECTION"); !set && (h.ID == s.Host || host == "") {
			selected = s.Connection
			fromSession = selected != ""
		}
	}
	if selected != "" {
		var v protocol.Connection
		err = c.call("connections.status", protocol.ListParams{ID: selected}, &v, 10*time.Second)
		var failure *protocol.Error
		stale := err == nil && (v.State == "closed" || v.State == "failed") || errors.As(err, &failure) && failure.Code == "NOT_FOUND"
		// Scope rejection must not clear a saved lease, including stale targets.
		if err == nil {
			if scopeErr := c.checkHostScope(v.HostID); scopeErr != nil {
				return v, scopeErr
			}
		}
		if err == nil && v.ID != selected {
			return v, protocol.Fail("PROTOCOL_MISMATCH", "连接回执与指定 ID 不一致")
		}
		if fromSession && stale {
			if c.workspace != nil && !c.hostInScope(s.Host) {
				return v, c.scopeError()
			}
			if err = c.clearConnection(selected); err != nil {
				return protocol.Connection{}, err
			}
		} else {
			if err != nil {
				return v, err
			}
			if h.ID != "" && v.HostID != h.ID {
				return v, invalid("所选连接不属于指定主机")
			}
			if opts.requireReady && v.State != "ready" {
				if fromSession {
					return c.ensureConnection(v.HostID, opts.method, opts.key)
				}
				return v, protocol.Fail("CONNECTION_UNAVAILABLE", "连接尚未 ready: "+v.ID+" ("+v.State+")")
			}
			return v, nil
		}
	}
	if h.ID == "" {
		return protocol.Connection{}, invalid("必须指定主机，或提供 --connection")
	}
	connections, err := listAll[protocol.Connection](c, "connections.list", protocol.ListParams{HostID: h.ID})
	if err != nil {
		return protocol.Connection{}, err
	}
	candidates := []protocol.Connection{}
	for _, v := range connections {
		if v.State == "ready" || opts.disconnect && (v.State == "connecting" || v.State == "awaiting_user_action") {
			if v.HostID != h.ID || v.ID == "" {
				return protocol.Connection{}, protocol.Fail("PROTOCOL_MISMATCH", "候选连接与目标主机不一致")
			}
			candidates = append(candidates, v)
		}
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	if len(candidates) > 1 {
		if !opts.disconnect {
			sort.Slice(candidates, func(i, j int) bool {
				if candidates[i].ActiveChannels != candidates[j].ActiveChannels {
					return candidates[i].ActiveChannels < candidates[j].ActiveChannels
				}
				return candidates[i].ID < candidates[j].ID
			})
			return candidates[0], nil
		}
		return protocol.Connection{}, invalid("存在多个活动连接，请用 --connection 指定要断开的连接")
	}
	if opts.allowMissing {
		return protocol.Connection{HostID: h.ID}, nil
	}
	if opts.disconnect {
		return protocol.Connection{}, protocol.Fail("CONNECTION_UNAVAILABLE", "主机没有可断开的活动连接")
	}
	return c.ensureConnection(h.ID, opts.method, opts.key)
}

type hostRow struct {
	protocol.Host
	Connections     []protocol.Connection `json:"connections"`
	ActiveTerminals int                   `json:"active_terminals"`
}

func (c *cli) hostCommand(fs *flag.FlagSet, command string) func([]string) error {
	var connection string
	timeout := 30 * time.Second
	noWait := false
	if command == "connect" || command == "disconnect" {
		fs.StringVar(&connection, "connection", "", "连接 ID")
	}
	if command == "connect" {
		fs.DurationVar(&timeout, "timeout", timeout, "等待连接就绪")
		fs.BoolVar(&noWait, "no-wait", false, "仅申请连接")
	}
	return func(args []string) error {
		switch command {
		case "status", "ls":
			if len(args) != 0 {
				return invalid(command + " 不接受位置参数")
			}
			if command == "ls" {
				if err := c.ensureWorkspace(); err != nil {
					return err
				}
			}
			if command == "status" {
				var health map[string]any
				if err := c.call("status", nil, &health, 10*time.Second); err != nil {
					return err
				}
				health["cli_build_id"], health["cli_capabilities"] = buildinfo.ID, cliCapabilities()
				desktopID, _ := health["build_id"].(string)
				if desktopID != "" && desktopID != "development" && buildinfo.ID != "" && buildinfo.ID != "development" {
					health["build_match"] = desktopID == buildinfo.ID
				}
				return c.emit(health, func() error {
					if health["build_match"] == false {
						fmt.Fprintln(c.errOut, "CLI 与桌面构建不一致，请在 WingSH 桌面「AI 接入」中更新 CLI 和 Skill")
					}
					if _, err := fmt.Fprintf(c.out, "WingSH %v\n", health["app_version"]); err != nil {
						return err
					}
					switch health["accepting_jobs"] {
					case true:
						if _, err := fmt.Fprintln(c.out, "桌面核心：在线，可接受任务"); err != nil {
							return err
						}
					case false:
						if _, err := fmt.Fprintln(c.out, "桌面核心：在线，暂不接受任务"); err != nil {
							return err
						}
					default:
						if _, err := fmt.Fprintln(c.out, "桌面核心：在线，任务状态未知"); err != nil {
							return err
						}
					}
					authorized, hasAuthorization := health["project_authorized"].(bool)
					if !hasAuthorization {
						if _, err := fmt.Fprintln(c.out, "项目授权：核心未提供状态"); err != nil {
							return err
						}
					} else if authorized {
						if _, err := fmt.Fprintf(c.out, "项目授权：已授权（%v）\n", health["workspace_name"]); err != nil {
							return err
						}
						if count, ok := health["connection_count"]; ok {
							if _, err := fmt.Fprintf(c.out, "连接：%v  活跃终端：%v\n", count, health["active_terminal_count"]); err != nil {
								return err
							}
						}
					} else if c.anonymousSession {
						if _, err := fmt.Fprintln(c.out, "项目授权：未检查（当前调用没有稳定 AI 会话身份）"); err != nil {
							return err
						}
						if _, err := fmt.Fprintln(c.out, "提示：在 AI 对话中运行，或用 --session 指定本次对话名称。"); err != nil {
							return err
						}
					} else {
						if _, err := fmt.Fprintln(c.out, "项目授权：当前会话无可用绑定，尚未检查项目目录"); err != nil {
							return err
						}
						if _, err := fmt.Fprintln(c.out, "提示：请在项目目录直接执行目标操作，或用 wingsh workspaces 查看范围；仅在提示等待授权时处理。"); err != nil {
							return err
						}
					}
					for _, key := range []string{"storage_error", "sleep_error", "prune_error"} {
						if value, ok := health[key].(string); ok && value != "" {
							fmt.Fprintf(c.errOut, "%s: %s\n", key, value)
						}
					}
					return nil
				})
			}
			connections, err := listAll[protocol.Connection](c, "connections.list", protocol.ListParams{})
			if err != nil {
				return err
			}
			terminals, err := listAll[protocol.TerminalView](c, "terminals.list", protocol.ListParams{})
			if err != nil {
				return err
			}
			hosts, err := listAll[protocol.Host](c, "hosts.list", protocol.ListParams{})
			if err != nil {
				return err
			}
			rows := make([]hostRow, 0, len(hosts))
			index := make(map[string]int, len(hosts))
			for _, h := range hosts {
				if !c.hostInScope(h.ID) {
					continue
				}
				index[h.ID] = len(rows)
				rows = append(rows, hostRow{Host: h, Connections: []protocol.Connection{}})
			}
			for _, v := range connections {
				if i, ok := index[v.HostID]; ok {
					rows[i].Connections = append(rows[i].Connections, v)
				}
			}
			for _, t := range terminals {
				if i, ok := index[t.HostID]; ok && t.State != "closed" {
					rows[i].ActiveTerminals++
				}
			}
			return c.emit(rows, func() error { return c.hostRows(rows) })
		case "connect":
			if noWait && present(fs, "timeout") {
				return invalid("--no-wait 不能与 --timeout 同时使用")
			}
			if len(args) > 1 || len(args) == 1 && strings.TrimSpace(args[0]) == "" {
				return invalid("connect 只接受一个主机")
			}
			if _, err := durationMS(timeout, 2*time.Minute); err != nil {
				return err
			}
			target := ""
			if len(args) == 1 {
				target = args[0]
			}
			v, err := c.selectConnection(target, connection, connectionOptions{explicit: present(fs, "connection"), allowMissing: true})
			if err != nil {
				return err
			}
			hostID, selectedID := v.HostID, v.ID
			if !noWait && v.ID == "" {
				v, err = c.ensureConnectionFor(v.HostID, "connections.open", "", timeout)
				if err != nil {
					return err
				}
			} else if v.ID == "" {
				if err = c.call("connections.open", map[string]string{"host": v.HostID}, &v, 10*time.Second); err != nil {
					return err
				}
			}
			if !noWait && v.State == "connecting" {
				if err = c.call("connections.wait", protocol.ListParams{ID: v.ID, TimeoutMS: timeout.Milliseconds()}, &v, timeout); err != nil {
					return err
				}
			}
			if v.ID == "" || v.HostID != hostID || selectedID != "" && v.ID != selectedID {
				return protocol.Fail("PROTOCOL_MISMATCH", "连接回执与指定目标不一致")
			}
			if err = c.emit(v, func() error { return c.connectionText(v) }); err != nil {
				return err
			}
			if noWait {
				return nil
			}
			if v.State == "awaiting_user_action" {
				fmt.Fprintln(c.errOut, "wait_for=connection_auth 请在桌面处理连接信任或认证；connection_id="+v.ID)
				return exit(124)
			}
			if v.WaitTimedOut {
				fmt.Fprintln(c.errOut, "连接等待超时；connection_id="+v.ID)
				return exit(124)
			}
			if v.State != "ready" {
				return exit(4)
			}
			return nil
		case "disconnect":
			if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
				return invalid("disconnect 需要一个主机名、Host ID 或 Connection ID")
			}
			var v protocol.Connection
			var err error
			if strings.HasPrefix(args[0], "conn_") {
				if present(fs, "connection") && connection != args[0] {
					return invalid("位置连接与 --connection 冲突")
				}
				if err = c.ensureWorkspace(); err != nil {
					return err
				}
				err = c.call("connections.status", protocol.ListParams{ID: args[0]}, &v, 10*time.Second)
				if err == nil && v.ID != args[0] {
					return protocol.Fail("PROTOCOL_MISMATCH", "断开目标与指定连接不一致")
				}
			} else {
				v, err = c.selectConnection(args[0], connection, connectionOptions{explicit: present(fs, "connection"), disconnect: true})
			}
			if err != nil {
				return err
			}
			if err = c.checkHostScope(v.HostID); err != nil {
				return err
			}
			closedID := v.ID
			if err = c.call("connections.close", protocol.ListParams{ID: v.ID}, &v, 10*time.Second); err != nil {
				return err
			}
			if v.ID != closedID {
				return protocol.Fail("PROTOCOL_MISMATCH", "断开回执与指定连接不一致")
			}
			if err = c.clearConnection(v.ID); err != nil {
				return fmt.Errorf("连接 %s 已断开，但清理本地会话失败: %w", v.ID, err)
			}
			return c.emit(v, func() error { return c.connectionText(v) })
		}
		return nil
	}
}
