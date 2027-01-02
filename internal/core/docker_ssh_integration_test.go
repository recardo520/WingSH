package core

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
)

func dockerSSHHost(t *testing.T, c *Core, platform string) (protocol.Host, protocol.Connection, string, string) {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	image := "wingsh-ssh-integration-" + strings.ReplaceAll(platform, "/", "-") + ":local"
	docker(t, "build", "--platform", platform, "-t", image, filepath.Join(root, "tests/sshd"))
	container := docker(t, "run", "--rm", "--init", "--platform", platform, "-d", "-p", "127.0.0.1::22", image)
	t.Cleanup(func() { docker(t, "rm", "-f", container) })
	secret := protocol.ID("fixture")
	cmd := exec.Command("docker", "exec", "-i", container, "chpasswd")
	cmd.Stdin = strings.NewReader("tester:" + secret + "\n")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("password: %v %s", err, b)
	}
	address := docker(t, "port", container, "22/tcp")
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portText)
	allowAutoConnect := true
	h, err := c.SaveHost(HostInput{Name: platform, Address: host, Port: port, User: "tester", Policy: "auto", Password: secret, AllowAIAutoConnect: &allowAutoConnect})
	if err != nil {
		t.Fatal(err)
	}
	opened, err := c.Open(h.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	awaitConnection(t, c, opened.ID, "awaiting_user_action")
	c.mu.Lock()
	fp := c.connectionState.connections[opened.ID].trust.Fingerprint
	c.mu.Unlock()
	opened, err = c.AcceptTrust(opened.ID, fp)
	if err != nil {
		t.Fatal(err)
	}
	awaitConnection(t, c, opened.ID, "ready")
	c.mu.Lock()
	h = c.hostState.hosts[h.ID]
	c.mu.Unlock()
	return h, opened, container, secret
}
func awaitTerminal(t *testing.T, c *Core, id string) protocol.TerminalView {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		v := c.terminalState.terminals[id].view
		c.mu.Unlock()
		if v.State == "ready" {
			return v
		}
		if v.State == "closed" {
			t.Fatalf("terminal closed: %+v", v)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("terminal timeout")
	return protocol.TerminalView{}
}
func TestDockerSSHIntegration(t *testing.T) {
	if os.Getenv("WINGSH_INTEGRATION") != "1" {
		t.Skip("set WINGSH_INTEGRATION=1")
	}
	cli := filepath.Join(t.TempDir(), "wingsh")
	build := exec.Command("go", "build", "-o", cli, "./cmd/wingsh")
	build.Dir = "../.."
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v %s", err, output)
	}
	for _, platform := range []string{"linux/amd64", "linux/arm64"} {
		t.Run(platform, func(t *testing.T) {
			c := securityCore(t)
			h, conn, container, secret := dockerSSHHost(t, c, platform)
			// Core must close before Docker teardown even if a subtest fails.
			t.Cleanup(func() {
				if err := c.Close(); err != nil {
					t.Error(err)
				}
			})
			start := func(t *testing.T, script, mode string) protocol.Job {
				t.Helper()
				j, err := c.Start(protocol.StartParams{ConnectionID: conn.ID, IdempotencyKey: protocol.ID("key"), Script: script, Mode: mode}, "codex")
				if err != nil {
					t.Fatal(err)
				}
				return j
			}
			t.Run("native architecture exec output", func(t *testing.T) {
				j := start(t, "printf '中文'; printf 'err' >&2", "exec")
				done := waitJob(t, c, j.ID)
				if done.State != "succeeded" {
					t.Fatalf("exec: %+v", done)
				}
				p, err := c.Output(protocol.ListParams{ID: j.ID}, false)
				if err != nil {
					t.Fatal(err)
				}
				text := ""
				for _, e := range p.Events {
					text += e.Text
				}
				if !strings.Contains(text, "中文") || !strings.Contains(text, "err") {
					t.Fatalf("output: %q", text)
				}
			})
			t.Run("exec exit code and cancellation unknown", func(t *testing.T) {
				j := start(t, "printf direct; exit 17", "exec")
				done := waitJob(t, c, j.ID)
				if done.State != "failed" || done.RemoteExitCode == nil || *done.RemoteExitCode != 17 {
					t.Fatalf("exec: %+v", done)
				}
				j = start(t, "sleep 15", "exec")
				deadline := time.Now().Add(10 * time.Second)
				for {
					c.mu.Lock()
					started := c.jobState.tasks[j.ID].job.Started
					c.mu.Unlock()
					if started {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("exec not started")
					}
					time.Sleep(10 * time.Millisecond)
				}
				if _, err := c.Cancel(j.ID, false); err != nil {
					t.Fatal(err)
				}
				if done := waitJob(t, c, j.ID); done.State != "unknown" {
					t.Fatalf("exec fabricated cancellation: %+v", done)
				}
			})
			t.Run("CLI terminal IPC round trip", func(t *testing.T) {
				dir, err := os.MkdirTemp("/tmp", "wingsh-cli-")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(dir) })
				server, err := ipc.Start(dir, authorizedProjectCLI(t, c, h.ID))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { server.Close() })
				waitClosed := func(id string) {
					t.Helper()
					deadline := time.NewTimer(5 * time.Second)
					defer deadline.Stop()
					for {
						c.mu.Lock()
						closed, changed := c.terminalState.terminals[id].view.State == "closed", c.changed
						c.mu.Unlock()
						if closed {
							return
						}
						select {
						case <-changed:
						case <-deadline.C:
							t.Fatalf("terminal %s did not close", id)
						}
					}
				}
				call := func(args ...string) json.RawMessage {
					t.Helper()
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					command := exec.CommandContext(ctx, cli, append([]string{"--data-dir", dir, "--caller", "codex", "--session", "default", "--json"}, args...)...)
					output, err := command.Output()
					if err != nil {
						t.Fatalf("CLI %v: %v %s", args, err, output)
					}
					if !json.Valid(output) {
						t.Fatalf("CLI response: %s", output)
					}
					return json.RawMessage(output)
				}
				call("status")
				call("ls")
				call("connect", h.ID)
				var runResult struct {
					Job    protocol.Job        `json:"job"`
					Output protocol.OutputPage `json:"output"`
				}
				if err := json.Unmarshal(call("run", h.ID, "printf 'CLI run 中文\\n'"), &runResult); err != nil || runResult.Job.State != "succeeded" || len(runResult.Output.Events) == 0 {
					t.Fatalf("CLI run: %+v %v", runResult, err)
				}
				type sessionState struct {
					Host, Connection, Terminal string
					InputLease                 string `json:"input_lease"`
				}
				readSession := func() sessionState {
					t.Helper()
					data, err := os.ReadFile(filepath.Join(dir, "cli-sessions", "default.json"))
					if err != nil {
						t.Fatal(err)
					}
					var s sessionState
					if err := json.Unmarshal(data, &s); err != nil {
						t.Fatal(err)
					}
					return s
				}
				var initial protocol.TerminalRead
				receipt := call("term", "open", h.ID, "--connection", conn.ID)
				if err := json.Unmarshal(receipt, &initial); err != nil {
					t.Fatal(err)
				}
				terminal := initial.Terminal
				t.Cleanup(func() { _, _ = c.TerminalClose(terminal.ID, true) })
				ready := awaitTerminal(t, c, terminal.ID)
				binding := readSession()
				if binding.Terminal != terminal.ID || binding.InputLease == "" || binding.InputLease != ready.InputLease {
					t.Fatal("terminal binding missing from private CLI session")
				}
				if strings.Contains(string(receipt), `"input_lease"`) || strings.Contains(string(receipt), binding.InputLease) {
					t.Fatal("terminal receipt exposed the private input lease")
				}
				input := filepath.Join(dir, "input")
				if err := os.WriteFile(input, []byte("printf 'CLI_%s\\n' 中文\n"), 0600); err != nil {
					t.Fatal(err)
				}
				call("term", "send", "--id", terminal.ID, "--file", input)
				deadline := time.Now().Add(5 * time.Second)
				for {
					var result protocol.TerminalRead
					if err := json.Unmarshal(call("term", "screen", "--id", terminal.ID), &result); err != nil {
						t.Fatal(err)
					}
					if result.Screen != nil && strings.Contains(strings.Join(result.Screen.Lines, "\n"), "CLI_中文") {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("CLI screen output missing")
					}
					time.Sleep(10 * time.Millisecond)
				}
				var items []protocol.TerminalView
				if err := json.Unmarshal(call("term", "ls", "--host", h.ID), &items); err != nil || len(items) != 1 || items[0].ID != terminal.ID {
					t.Fatalf("CLI terminal list: %+v %v", items, err)
				}
				call("term", "screen", "--id", terminal.ID, "--wait", "--idle", "30ms", "--timeout", "1s")
				// Invoke the same GUI-only operation as the desktop takeover button.
				if _, err := c.TerminalHumanTakeover(terminal.ID, true); err != nil {
					t.Fatal(err)
				}
				attempt := exec.Command(cli, "--data-dir", dir, "--caller", "codex", "--session", "default", "term", "send", "--text", "must-not-send", "--json")
				rejected, err := attempt.Output()
				if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 3 || !strings.Contains(string(rejected), "TERMINAL_STATE_CHANGED") {
					t.Fatalf("takeover did not reject CLI: %s %v", rejected, err)
				}
				if readSession() != binding {
					t.Fatal("pause unexpectedly changed the private session binding")
				}
				_, err = c.TerminalResumeAI(terminal.ID)
				if err != nil {
					t.Fatal(err)
				}
				call("term", "screen")
				call("term", "send", "--line", "printf 'resumed\\n'")
				call("term", "close", "--id", terminal.ID)
				waitClosed(terminal.ID)

				// Simulate desktop disconnect while CLI still remembers its connection.
				if err := json.Unmarshal(call("term", "open", h.ID), &initial); err != nil {
					t.Fatal(err)
				}
				if _, err := c.TerminalClose(initial.Terminal.ID, true); err != nil {
					t.Fatal(err)
				}
				waitClosed(initial.Terminal.ID)
				if _, err := c.CloseConnection(conn.ID, true); err != nil {
					t.Fatal(err)
				}
				previous := conn.ID
				if err := json.Unmarshal(call("connect", h.ID), &conn); err != nil || conn.ID == previous || conn.State != "ready" {
					t.Fatalf("CLI reconnect: %+v %v", conn, err)
				}
				call("run", h.ID, "printf reconnected")
				if err := json.Unmarshal(call("term", "open", h.ID), &initial); err != nil {
					t.Fatal(err)
				}
				if _, err := c.TerminalClose(initial.Terminal.ID, true); err != nil {
					t.Fatal(err)
				}
				waitClosed(initial.Terminal.ID)
				call("disconnect", h.ID)
				if readSession() != (sessionState{Host: h.ID}) {
					t.Fatal("disconnect did not clear the connection and terminal binding")
				}
				// Restore the shared ready connection for the remaining SSH scenarios.
				if err := json.Unmarshal(call("connect", h.ID), &conn); err != nil || conn.State != "ready" {
					t.Fatalf("CLI connect after disconnect: %+v %v", conn, err)
				}
			})
			t.Run("PTY ownership read revocation and expansion", func(t *testing.T) {
				ai, err := c.TerminalOpen(protocol.TerminalParams{ConnectionID: conn.ID}, false)
				if err != nil {
					t.Fatal(err)
				}
				ai = awaitTerminal(t, c, ai.ID)
				t.Cleanup(func() { _, _ = c.TerminalClose(ai.ID, true) })
				if err = c.TerminalWrite(protocol.TerminalParams{ID: ai.ID, InputLease: "stale", Data: []byte("false\n")}, false); err == nil {
					t.Fatal("stale lease accepted")
				}
				if err = c.TerminalWrite(protocol.TerminalParams{ID: ai.ID, InputLease: ai.InputLease, Data: []byte("printf '终端完成\\n'\n")}, false); err != nil {
					t.Fatal(err)
				}
				deadline := time.Now().Add(5 * time.Second)
				for {
					r, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: ai.ID}, false)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(strings.Join(r.Screen.Lines, "\n"), "终端完成") {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("PTY output missing")
					}
					time.Sleep(10 * time.Millisecond)
				}
				// Actual full-screen applications, not only synthetic ANSI fixtures.
				write := func(data string) {
					t.Helper()
					if err := c.TerminalWrite(protocol.TerminalParams{ID: ai.ID, InputLease: ai.InputLease, Data: []byte(data)}, false); err != nil {
						t.Fatal(err)
					}
				}
				awaitScreen := func(wantAlt bool, text string) {
					t.Helper()
					deadline := time.Now().Add(8 * time.Second)
					for {
						r, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: ai.ID}, false)
						if err != nil {
							t.Fatal(err)
						}
						if r.Screen.Alternate == wantAlt && (text == "" || strings.Contains(strings.Join(r.Screen.Lines, "\n"), text)) {
							return
						}
						if time.Now().After(deadline) {
							t.Fatalf("full-screen state not observed alt=%v text=%q screen=%+v", wantAlt, text, r.Screen)
						}
						time.Sleep(20 * time.Millisecond)
					}
				}
				write("printf '测试文件\\n' > /home/tester/vim-fixture; vim -Nu NONE -n /home/tester/vim-fixture\n")
				awaitScreen(true, "测试文件")
				write(":q!\r")
				awaitScreen(false, "")
				// procps top redraws the primary screen; unlike vim it need not
				// enter the alternate buffer.
				write("top -d 0.2; printf '\\nTOP_%s\\n' RETURNED\n")
				awaitScreen(false, "PID")
				write("q")
				awaitScreen(false, "TOP_RETURNED")

				human, err := c.TerminalOpen(protocol.TerminalParams{ConnectionID: conn.ID}, true)
				if err != nil {
					t.Fatal(err)
				}
				awaitTerminal(t, c, human.ID)
				t.Cleanup(func() { _, _ = c.TerminalClose(human.ID, true) })
				// Unlocked human terminals expose the screen, while input remains human-owned.
				if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: human.ID}, false); err != nil {
					t.Fatal("unlocked human screen unavailable", err)
				}
				if err = c.TerminalWrite(protocol.TerminalParams{ID: human.ID, Data: []byte("must-not-send\n")}, false); err == nil {
					t.Fatal("AI wrote to a human terminal without input authority")
				}
				if _, err = c.TerminalSetAIAccess(human.ID, "locked"); err != nil {
					t.Fatal(err)
				}
				if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: human.ID}, false); err == nil {
					t.Fatal("locked human screen leaked")
				}
				if _, err = c.TerminalSetAIAccess(human.ID, "default"); err != nil {
					t.Fatal(err)
				}
				if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: human.ID}, false); err != nil {
					t.Fatal(err)
				}
				h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "confirm"})
				if err != nil {
					t.Fatal(err)
				}
				c.mu.Lock()
				revoked := c.terminalView(c.terminalState.terminals[ai.ID], false)
				c.mu.Unlock()
				if revoked.AIAuthorized || revoked.InputOwner != "human" || revoked.InputLease != "" || revoked.ControlMode != "human" {
					t.Fatalf("policy downgrade retained AI input authority: %+v", revoked)
				}
				if err = c.TerminalWrite(protocol.TerminalParams{ID: ai.ID, InputLease: ai.InputLease, Data: []byte("true\n")}, false); err == nil {
					t.Fatal("revoked lease accepted")
				}
				pending, err := c.TerminalOpen(protocol.TerminalParams{ConnectionID: conn.ID}, false)
				if err != nil || pending.State != "pending_approval" || pending.AIAuthorized {
					t.Fatalf("terminal creation did not wait for approval: %s %v", pending.State, err)
				}
				t.Cleanup(func() { _, _ = c.TerminalClose(pending.ID, true) })
				if err = c.TerminalWrite(protocol.TerminalParams{ID: pending.ID, InputLease: pending.InputLease, Data: []byte("true\n")}, false); err == nil {
					t.Fatal("unapproved terminal accepted input")
				}
				c.mu.Lock()
				requests := c.pendingTerminalRequestsLocked()
				c.mu.Unlock()
				if len(requests) != 1 || requests[0].TerminalID != pending.ID || requests[0].Operation != "open" {
					t.Fatal("missing terminal creation request")
				}
				approved, err := c.RespondTerminalRequest(requests[0].RequestID, "allow")
				if err != nil || approved.Error != nil || approved.Request == nil || approved.Request.State != "approved" {
					t.Fatalf("terminal approval failed: %v %v", err, approved.Error)
				}
				if ready := awaitTerminal(t, c, pending.ID); !ready.AIAuthorized {
					t.Fatal("approved terminal did not receive input authority")
				}
				if _, err = c.TerminalClose(human.ID, false); err == nil {
					t.Fatal("confirm closed terminal")
				}
				// Confirm policy retains unlocked human-screen visibility; an explicit lock blocks it.
				if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: human.ID}, false); err != nil {
					t.Fatal("confirm policy hid an unlocked human screen", err)
				}
				if _, err = c.TerminalSetAIAccess(human.ID, "locked"); err != nil {
					t.Fatal(err)
				}
				if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: human.ID}, false); err == nil {
					t.Fatal("locked human screen readable under confirm policy")
				}
				if _, err = c.TerminalSetAIAccess(human.ID, "default"); err != nil {
					t.Fatal(err)
				}
				if _, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: human.ID}, false); err != nil {
					t.Fatal(err)
				}
				if err = c.TerminalResize(human.ID, 100, 30); err != nil {
					t.Fatal(err)
				}
				expanded, err := c.ExpandTerminalConnection(h.ID)
				if err != nil || expanded.ID == conn.ID {
					t.Fatalf("expansion: %+v %v", expanded, err)
				}
				awaitConnection(t, c, expanded.ID, "ready")
				if _, err = c.CloseConnection(expanded.ID, true); err != nil {
					t.Fatal(err)
				}
				for _, id := range []string{ai.ID, human.ID} {
					if _, err = c.TerminalClose(id, true); err != nil {
						t.Fatal(err)
					}
				}
				deadline = time.Now().Add(5 * time.Second)
				for {
					c.mu.Lock()
					closed := c.terminalState.terminals[ai.ID].view.State == "closed" && c.terminalState.terminals[human.ID].view.State == "closed"
					c.mu.Unlock()
					if closed {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("terminal close timeout")
					}
					time.Sleep(10 * time.Millisecond)
				}
				h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "auto"})
				if err != nil {
					t.Fatal(err)
				}
			})
			t.Run("jump has independent identity and deny policy", func(t *testing.T) {
				target, err := c.SaveHost(HostInput{Name: "via jump", Address: "127.0.0.1", Port: 22, User: "tester", Policy: "auto", Password: secret, SSH: &protocol.SSHSettings{JumpHostID: h.ID}})
				if err != nil {
					t.Fatal(err)
				}
				h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "deny"})
				if err != nil {
					t.Fatal(err)
				}
				opened, err := c.Open(target.ID, true)
				if err != nil {
					t.Fatal(err)
				}
				awaitConnection(t, c, opened.ID, "awaiting_user_action")
				c.mu.Lock()
				trust := c.connectionState.connections[opened.ID].trust
				c.mu.Unlock()
				if trust.HostID != target.ID {
					t.Fatal("target and jump trust conflated")
				}
				opened, err = c.AcceptTrust(opened.ID, trust.Fingerprint)
				if err != nil {
					t.Fatal(err)
				}
				awaitConnection(t, c, opened.ID, "ready")
				j, err := c.Start(protocol.StartParams{ConnectionID: opened.ID, IdempotencyKey: protocol.ID("key"), Script: "printf jumped"}, "codex")
				if err != nil {
					t.Fatal(err)
				}
				if done := waitJob(t, c, j.ID); done.State != "succeeded" {
					t.Fatalf("jump job: %+v", done)
				}
				if _, err = c.CloseConnection(opened.ID, true); err != nil {
					t.Fatal(err)
				}
				h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "auto"})
				if err != nil {
					t.Fatal(err)
				}
			})
			t.Run("noexec SFTP disabled and low MaxSessions", func(t *testing.T) {
				connect := func(name string, port int, settings protocol.SSHSettings) protocol.Connection {
					t.Helper()
					settings.JumpHostID = h.ID
					target, err := c.SaveHost(HostInput{Name: name, Address: "127.0.0.1", Port: port, User: "tester", Policy: "auto", Password: secret, SSH: &settings})
					if err != nil {
						t.Fatal(err)
					}
					x, err := c.Open(target.ID, true)
					if err != nil {
						t.Fatal(err)
					}
					awaitConnection(t, c, x.ID, "awaiting_user_action")
					c.mu.Lock()
					fp := c.connectionState.connections[x.ID].trust.Fingerprint
					c.mu.Unlock()
					x, err = c.AcceptTrust(x.ID, fp)
					if err != nil {
						t.Fatal(err)
					}
					awaitConnection(t, c, x.ID, "ready")
					return x
				}
				job := func(x protocol.Connection, mode string) protocol.Job {
					t.Helper()
					j, err := c.Start(protocol.StartParams{ConnectionID: x.ID, IdempotencyKey: protocol.ID("key"), Script: "printf fixture", Mode: mode}, "codex")
					if err != nil {
						t.Fatal(err)
					}
					return j
				}
				docker(t, "exec", container, "sh", "-c", `sed '/^Subsystem/d' /etc/ssh/sshd_config > /tmp/sshd-no-sftp; /usr/sbin/sshd -f /tmp/sshd-no-sftp -p 2222 -o PidFile=/tmp/no-sftp.pid`)
				nosftp := connect("no SFTP", 2222, protocol.SSHSettings{})
				j := job(nosftp, "exec")
				if done := waitJob(t, c, j.ID); done.State != "succeeded" {
					t.Fatalf("no SFTP exec: %+v", done)
				}
				docker(t, "exec", container, "sh", "-c", `sed 's/^MaxSessions 6/MaxSessions 2/' /etc/ssh/sshd_config > /tmp/sshd-low; /usr/sbin/sshd -f /tmp/sshd-low -p 2223 -o PidFile=/tmp/low.pid`)
				low := connect("low budget", 2223, protocol.SSHSettings{ChannelBudget: 2})
				x, err := c.TerminalOpen(protocol.TerminalParams{ConnectionID: low.ID}, true)
				if err != nil {
					t.Fatal(err)
				}
				awaitTerminal(t, c, x.ID)
				j = job(low, "exec")
				ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
				waiting, err := c.Job(ctx, protocol.ListParams{ID: j.ID}, true, true)
				cancel()
				if err != nil || !waiting.WaitTimedOut {
					t.Fatalf("busy transport did not queue: %+v %v", waiting, err)
				}
				if _, err = c.TerminalClose(x.ID, true); err != nil {
					t.Fatal(err)
				}
				if done := waitJob(t, c, j.ID); done.State != "succeeded" {
					t.Fatalf("queued channel did not resume: %+v", done)
				}
			})
		})
	}
}
