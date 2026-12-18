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
		return protocol.Host{}, invalid("Ambiguous host name; use a host ID: " + strings.Join(ids, ", "))
	}
	if c.workspace != nil {
		return protocol.Host{}, c.scopeError()
	}
	return protocol.Host{}, protocol.Fail("NOT_FOUND", "Host not found: "+target)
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
			return v, protocol.Fail("PROTOCOL_MISMATCH", "Connection receipt does not match the requested ID")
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
				return v, invalid("Selected connection does not belong to the target host")
			}
			if opts.requireReady && v.State != "ready" {
				if fromSession {
					return c.ensureConnection(v.HostID, opts.method, opts.key)
				}
				return v, protocol.Fail("CONNECTION_UNAVAILABLE", "Connection not ready: "+v.ID+" ("+v.State+")")
			}
			return v, nil
		}
	}
	if h.ID == "" {
		return protocol.Connection{}, invalid("Specify a host or --connection")
	}
	connections, err := listAll[protocol.Connection](c, "connections.list", protocol.ListParams{HostID: h.ID})
	if err != nil {
		return protocol.Connection{}, err
	}
	candidates := []protocol.Connection{}
	for _, v := range connections {
		if v.State == "ready" || opts.disconnect && (v.State == "connecting" || v.State == "awaiting_user_action") {
			if v.HostID != h.ID || v.ID == "" {
				return protocol.Connection{}, protocol.Fail("PROTOCOL_MISMATCH", "Candidate connection does not match target host")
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
		return protocol.Connection{}, invalid("Multiple active connections; specify --connection to disconnect")
	}
	if opts.allowMissing {
		return protocol.Connection{HostID: h.ID}, nil
	}
	if opts.disconnect {
		return protocol.Connection{}, protocol.Fail("CONNECTION_UNAVAILABLE", "Host has no active connection to disconnect")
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
		fs.StringVar(&connection, "connection", "", "Connection ID")
	}
	if command == "connect" {
		fs.DurationVar(&timeout, "timeout", timeout, "Wait for connection readiness")
		fs.BoolVar(&noWait, "no-wait", false, "Request a connection without waiting")
	}
	return func(args []string) error {
		switch command {
		case "status", "ls":
			if len(args) != 0 {
				return invalid(command + " takes no positional arguments")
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
						fmt.Fprintln(c.errOut, "CLI and Desktop builds differ; update the CLI and Skill in WingSH Desktop > AI Setup")
					}
					if _, err := fmt.Fprintf(c.out, "WingSH %v\n", health["app_version"]); err != nil {
						return err
					}
					switch health["accepting_jobs"] {
					case true:
						if _, err := fmt.Fprintln(c.out, "Desktop online; accepting jobs"); err != nil {
							return err
						}
					case false:
						if _, err := fmt.Fprintln(c.out, "Desktop online; not accepting jobs"); err != nil {
							return err
						}
					default:
						if _, err := fmt.Fprintln(c.out, "Desktop online; job admission unknown"); err != nil {
							return err
						}
					}
					authorized, hasAuthorization := health["project_authorized"].(bool)
					if !hasAuthorization {
						if _, err := fmt.Fprintln(c.out, "Workspace access: unavailable"); err != nil {
							return err
						}
					} else if authorized {
						if _, err := fmt.Fprintf(c.out, "Workspace access: authorized (%v)\n", health["workspace_name"]); err != nil {
							return err
						}
						if count, ok := health["connection_count"]; ok {
							if _, err := fmt.Fprintf(c.out, "Connections: %v  Active terminals: %v\n", count, health["active_terminal_count"]); err != nil {
								return err
							}
						}
					} else if c.anonymousSession {
						if _, err := fmt.Fprintln(c.out, "Workspace access: unchecked (no stable conversation identity)"); err != nil {
							return err
						}
						if _, err := fmt.Fprintln(c.out, "Run in an agent conversation or specify its --session name"); err != nil {
							return err
						}
					} else {
						if _, err := fmt.Fprintln(c.out, "Workspace access: no active binding; project directory not checked"); err != nil {
							return err
						}
						if _, err := fmt.Fprintln(c.out, "Run the intended command in the project directory or check wingsh workspaces; act only on an approval prompt"); err != nil {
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
				return invalid("--no-wait conflicts with --timeout")
			}
			if len(args) > 1 || len(args) == 1 && strings.TrimSpace(args[0]) == "" {
				return invalid("connect requires one host")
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
				return protocol.Fail("PROTOCOL_MISMATCH", "Connection receipt does not match target")
			}
			if err = c.emit(v, func() error { return c.connectionText(v) }); err != nil {
				return err
			}
			if noWait {
				return nil
			}
			if v.State == "awaiting_user_action" {
				fmt.Fprintln(c.errOut, "wait_for=connection_auth Complete trust verification or authentication in Desktop; connection_id="+v.ID)
				return exit(124)
			}
			if v.WaitTimedOut {
				fmt.Fprintln(c.errOut, "Connection wait timed out; connection_id="+v.ID)
				return exit(124)
			}
			if v.State != "ready" {
				return exit(4)
			}
			return nil
		case "disconnect":
			if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
				return invalid("disconnect requires a hostname, host ID or connection ID")
			}
			var v protocol.Connection
			var err error
			if strings.HasPrefix(args[0], "conn_") {
				if present(fs, "connection") && connection != args[0] {
					return invalid("Positional connection conflicts with --connection")
				}
				if err = c.ensureWorkspace(); err != nil {
					return err
				}
				err = c.call("connections.status", protocol.ListParams{ID: args[0]}, &v, 10*time.Second)
				if err == nil && v.ID != args[0] {
					return protocol.Fail("PROTOCOL_MISMATCH", "Disconnect target does not match the specified connection")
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
				return protocol.Fail("PROTOCOL_MISMATCH", "Disconnect receipt does not match the specified connection")
			}
			if err = c.clearConnection(v.ID); err != nil {
				return fmt.Errorf("Disconnected %s but failed to clean up the local session: %w", v.ID, err)
			}
			return c.emit(v, func() error { return c.connectionText(v) })
		}
		return nil
	}
}
