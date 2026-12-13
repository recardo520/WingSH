//go:build darwin

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

// Runs a freshly built CLI against an isolated core and loopback SSH server.
// No user daemon, database, credentials, terminals or network hosts are used.
func testConversionCLI(t *testing.T, c *Core, connection, host, home string) {
	// Bash reports the physical cwd on macOS (/var resolves to /private/var).
	home, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("/tmp", "sd-conversion-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	server, err := ipc.Start(dir, authorizedProjectCLI(t, c, host))
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	cli := filepath.Join(dir, "wingsh")
	build := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", cli, "./cmd/wingsh")
	build.Dir = "../.."
	if b, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v %s", err, b)
	}
	type response struct {
		Job         protocol.Job                  `json:"job"`
		Output      protocol.OutputPage           `json:"output"`
		OutputError *protocol.Error               `json:"output_error"`
		Error       *protocol.Error               `json:"error"`
		Terminal    protocol.TerminalView         `json:"terminal"`
		Screen      *protocol.TerminalScreen      `json:"screen"`
		Input       *protocol.TerminalWriteResult `json:"input"`
		protocol.TerminalWriteResult
	}
	call := func(t *testing.T, want int, input string, args ...string) response {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, cli, append([]string{"--data-dir", dir, "--all", "--session", "isolated-conversion", "--json"}, args...)...)
		// Inherited WingSH selection/lease variables must never steer fixtures.
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "WINGSH_") {
				cmd.Env = append(cmd.Env, entry)
			}
		}
		cmd.Stdin = strings.NewReader(input)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		code := 0
		if err != nil {
			if exit, ok := err.(*exec.ExitError); ok {
				code = exit.ExitCode()
			} else {
				t.Fatal(err)
			}
		}
		if code != want {
			t.Fatalf("CLI %s exit=%d want=%d stdout=%s stderr=%s", args[0], code, want, stdout.String(), stderr.String())
		}
		var r response
		if err := json.Unmarshal(stdout.Bytes(), &r); err != nil {
			t.Fatalf("CLI JSON: %v %s", err, stdout.String())
		}
		return r
	}
	privacy := store.DefaultPrivacy()
	privacy.Mode = "rules"
	values := []string{"fixture-simple-7319", "fictional password with spaces", "张三与虚构地址", "line one\nline two\n", "quoted 'value' and \"double\"", "-----BEGIN PRIVATE KEY-----\nRmljdGlvbmFsRml4dHVyZQ==\n-----END PRIVATE KEY-----"}
	privateDir := filepath.Join(home, "fictional project directory")
	if err := os.Mkdir(privateDir, 0700); err != nil {
		t.Fatal(err)
	}
	privacy.CustomTerms = append(append([]string{}, values...), privateDir)
	if _, err := c.SaveAppPrivacy(privacy); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := c.SaveAppPrivacy(store.DefaultPrivacy()); err != nil {
			t.Error(err)
		}
	}()
	aliases := make([]string, len(values))
	for i, value := range values {
		t.Run("env-byte-roundtrip-"+string(rune('a'+i)), func(t *testing.T) {
			file := filepath.Join(dir, "env.json")
			writeEnv := func(value string) {
				data, err := json.Marshal(map[string]string{"VALUE": value})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			writeEnv(value)
			seed := call(t, 0, `printf '%s' "$VALUE"`, "run", host, "--stdin", "--env-file", file)
			aliases[i] = outputText(seed.Output)
			if !strings.HasPrefix(aliases[i], "sx-") || strings.Contains(aliases[i], value) {
				t.Fatal("seed was not protected", aliases[i])
			}
			writeEnv(aliases[i])
			r := call(t, 0, "", "run", host, `printf '%s' "$VALUE"`, "--env-file", file)
			gui, err := c.Output(protocol.ListParams{ID: r.Job.ID}, true)
			if err != nil || outputText(gui) != value || outputText(r.Output) != aliases[i] {
				t.Fatalf("data changed across CLI/IPC/SSH exec: gui=%q ai=%q err=%v", outputText(gui), outputText(r.Output), err)
			}
		})
	}
	file := filepath.Join(dir, "script.sh")
	if err := os.WriteFile(file, []byte("items=(one two); printf '%s\\n' \"${items[1]}\"; pwd"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Run("file-and-bash", func(t *testing.T) {
		r := call(t, 0, "", "run", host, "--file", file, "--interpreter", "/bin/bash", "--cwd", home)
		gui, err := c.Output(protocol.ListParams{ID: r.Job.ID}, true)
		if err != nil || outputText(gui) != "two\n"+home+"\n" {
			t.Fatal("file/interpreter regression", r, err)
		}
	})
	t.Run("cwd-spaces-file-and-bash", func(t *testing.T) {
		alias := c.snapshotPrivacy(host).engine.Text(privateDir)
		if !strings.HasPrefix(alias, "sx-") {
			t.Fatal("private directory was not mapped", alias)
		}
		r := call(t, 0, "", "run", host, "--file", file, "--interpreter", "/bin/bash", "--cwd", alias)
		gui, err := c.Output(protocol.ListParams{ID: r.Job.ID}, true)
		if err != nil || outputText(gui) != "two\n"+privateDir+"\n" || strings.Contains(outputText(r.Output), privateDir) {
			t.Fatal("cwd/interpreter/file regression", r, err)
		}
	})
	t.Run("nonzero-and-stderr", func(t *testing.T) {
		r := call(t, 23, "", "run", host, "printf '%s\\n' "+aliases[0]+"; printf ERR_MARKER >&2; exit 23")
		if r.Job.State != "failed" || r.Job.RemoteExitCode == nil || *r.Job.RemoteExitCode != 23 || !strings.Contains(outputText(r.Output), "ERR_MARKER") || !strings.Contains(outputText(r.Output), aliases[0]) {
			t.Fatal("exit/output evidence lost", r)
		}
	})
	t.Run("wait-timeout-and-idempotency", func(t *testing.T) {
		key := protocol.ID("conversion")
		script := "sleep 1; printf 'once\\n' >> \"$HOME/once\"; printf ASYNC_DONE"
		r := call(t, 0, "", "run", host, script, "--async", "--idempotency-key", key)
		// Async emits the Job directly, so resolve it by the original key.
		prior, err := c.db.ByKey(key)
		if err != nil {
			t.Fatal(err, r)
		}
		r = call(t, 124, "", "job", prior.ID, "--wait", "--timeout", "1ms")
		if !r.Job.WaitTimedOut {
			t.Fatal("wait timeout cancelled or obscured job", r)
		}
		r = call(t, 0, "", "job", prior.ID, "--wait", "--timeout", "10s")
		again := call(t, 0, "", "run", host, script, "--idempotency-key", key)
		data, err := os.ReadFile(filepath.Join(home, "once"))
		if err != nil || string(data) != "once\n" || again.Job.ID != prior.ID || !again.Job.Reused || !strings.Contains(outputText(r.Output), "ASYNC_DONE") {
			t.Fatal("idempotency replayed or changed job", again, string(data), err)
		}
	})
	t.Run("unsafe-script-no-task", func(t *testing.T) {
		key := protocol.ID("rejected")
		r := call(t, 2, "", "run", host, "printf '%s' "+aliases[1], "--idempotency-key", key)
		if r.Error == nil || r.Error.Code != "REDACTION_ALIAS_UNSAFE_CONTEXT" {
			t.Fatal("unsafe source accepted", r)
		}
		if _, err := c.db.ByKey(key); err == nil {
			t.Fatal("rejected task persisted")
		}
	})
	opened := call(t, 0, "", "term", "open", host, "--connection", connection)
	terminal := opened.Terminal.ID
	if terminal == "" {
		t.Fatal("no isolated terminal")
	}
	// Only this fixture-owned terminal is closed. User terminals stay untouched.
	defer func() {
		if _, err := c.TerminalClose(terminal, true); err != nil {
			t.Error(err)
		}
	}()
	screen := func(r response) string {
		if r.Screen == nil {
			return ""
		}
		return strings.Join(r.Screen.Lines, "\n")
	}
	await := func(t *testing.T, r response, marker string) response {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !strings.Contains(screen(r), marker) && time.Now().Before(deadline) {
			r = call(t, 0, "", "term", "screen", "--wait", "--idle", "100ms", "--timeout", "2s")
		}
		if !strings.Contains(screen(r), marker) {
			t.Fatalf("PTY marker missing: %s screen=%s", marker, screen(r))
		}
		return r
	}
	t.Run("task-alias-to-PTY", func(t *testing.T) {
		r := call(t, 0, "", "term", "send", "--line", "test "+aliases[0]+" = fixture-simple-7319 && printf '\\nPTY_RESTORED\\n'", "--idle", "100ms")
		r = await(t, r, "PTY_RESTORED")
		if strings.Contains(screen(r), values[0]) {
			t.Fatal("restored secret leaked in terminal")
		}
	})
	t.Run("PTY-alias-to-task", func(t *testing.T) {
		r := call(t, 0, "", "term", "send", "--line", "printf '\\nPASSWORD=FixtureTerminalBadger92\\n'", "--idle", "100ms")
		r = await(t, r, "PASSWORD=sx-")
		line := strings.Split(strings.Split(screen(r), "PASSWORD=")[1], "\n")[0]
		alias := strings.TrimSpace(line)
		j := call(t, 0, "", "run", host, "test "+alias+" = FixtureTerminalBadger92 && printf TERM_TO_TASK_OK")
		if !strings.Contains(outputText(j.Output), "TERM_TO_TASK_OK") || strings.Contains(screen(r), "FixtureTerminalBadger92") {
			t.Fatal("terminal to task conversion failed", j)
		}
	})
	t.Run("PTY-fragment-and-ctrl-c", func(t *testing.T) {
		r := call(t, 0, "", "term", "send", "--text", aliases[0][:18])
		if r.Status != "buffered" || r.WrittenBytes != 0 || r.BufferedBytes != 18 {
			t.Fatal("incomplete alias reached PTY", r)
		}
		r = call(t, 0, "", "term", "send", "--key", "ctrl-c", "--idle", "100ms")
		if r.Input == nil || r.Input.DiscardedBytes != 18 || r.Input.WrittenBytes != 1 {
			t.Fatal("ctrl-c did not clear buffer", r)
		}
		r = call(t, 0, "", "term", "send", "--text", "printf '%s\\n' "+aliases[0][:18], "--idle", "100ms")
		if r.Input == nil || r.Input.Status != "partial_buffered" {
			t.Fatal("partial input accounting lost", r)
		}
		r = call(t, 0, aliases[0][18:]+"\rprintf '\\nFRAGMENT_DONE\\n'\r", "term", "send", "--stdin", "--idle", "100ms")
		r = await(t, r, "FRAGMENT_DONE")
		if !strings.Contains(screen(r), aliases[0]) || strings.Contains(screen(r), values[0]) {
			t.Fatal("fragment restored incorrectly", r)
		}
	})
	t.Run("PTY-unsafe-recovery-and-lease", func(t *testing.T) {
		r := call(t, 2, "", "term", "send", "--line", "printf '%s' "+aliases[1])
		if r.Error == nil || r.Error.Code != "REDACTION_ALIAS_UNSAFE_CONTEXT" {
			t.Fatal(r)
		}
		call(t, 0, "", "term", "send", "--key", "ctrl-c", "--idle", "100ms")
		await(t, call(t, 0, "", "term", "send", "--line", "printf '\\nRECOVERED\\n'", "--idle", "100ms"), "RECOVERED")
		if _, err := c.TerminalRevokeAI(terminal); err != nil {
			t.Fatal(err)
		}
		r = call(t, 3, "", "term", "send", "--line", "printf NEVER_SENT")
		if r.Error == nil || r.Error.Code != "INPUT_OWNER_MISMATCH" {
			t.Fatal("stale lease accepted", r)
		}
	})
}
