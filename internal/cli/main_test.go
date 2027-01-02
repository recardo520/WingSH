package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"wingsh/internal/ipc"
	"wingsh/internal/protocol"
)

type rpcFixture struct {
	mu            sync.Mutex
	requests      []protocol.Request
	handle        func(protocol.Request) (any, *protocol.Error)
	workspace     *protocol.Workspace
	resolveAccess func(protocol.Request) (any, *protocol.Error)
	redacted      bool
}

func (f *rpcFixture) RPC(_ context.Context, r protocol.Request) protocol.Response {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r)
	if r.Method == "workspaces.resolve" {
		var data any
		var failure *protocol.Error
		if f.resolveAccess != nil {
			data, failure = f.resolveAccess(r)
		} else {
			data = protocol.WorkspaceAccessResult{State: "approved", Workspace: f.workspace}
		}
		return protocol.Response{ProtocolVersion: protocol.Version, RequestID: r.RequestID, OK: failure == nil, Data: data, Error: failure, Redacted: f.redacted}
	}
	data, failure := f.handle(r)
	return protocol.Response{ProtocolVersion: protocol.Version, RequestID: r.RequestID, OK: failure == nil, Data: data, Error: failure, Redacted: f.redacted}
}
func fixture(t *testing.T, handle func(protocol.Request) (any, *protocol.Error)) (string, *rpcFixture) {
	t.Helper()
	dir, err := os.MkdirTemp("", "sd-cli-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &rpcFixture{handle: handle, workspace: &protocol.Workspace{ID: "ws_fixture", Name: "fixture", HostIDs: []string{"host_a", "host_b", "host_c", "first", "second"}}}
	server, err := ipc.Start(dir, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	for _, name := range []string{"WINGSH_WORKSPACE", "WINGSH_TERMINAL", "WINGSH_INPUT_LEASE", "WINGSH_HOST", "WINGSH_CONNECTION", "WINGSH_SESSION", "CODEX_THREAD_ID", "CLAUDE_SESSION_ID", "CURSOR_SESSION_ID", "OPENCODE_SESSION_ID", "ANTIGRAVITY_CONVERSATION_ID"} {
		value, ok := os.LookupEnv(name)
		os.Unsetenv(name)
		t.Cleanup(func() {
			if ok {
				os.Setenv(name, value)
			} else {
				os.Unsetenv(name)
			}
		})
	}
	// Most CLI fixtures model one known conversation. Isolation tests explicitly clear it.
	t.Setenv("WINGSH_SESSION", "default")
	return dir, f
}
func invoke(t *testing.T, dir, input string, want int, args ...string) (string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	args = append([]string{"--data-dir", dir}, args...)
	code := Run(args, strings.NewReader(input), &out, &errOut)
	if code != want {
		t.Fatalf("%v: exit=%d want=%d stdout=%q stderr=%q", args, code, want, out.String(), errOut.String())
	}
	return out.String(), errOut.String()
}
func decodeParams[T any](t *testing.T, r protocol.Request) T {
	t.Helper()
	var p T
	if err := json.Unmarshal(r.Params, &p); err != nil {
		t.Fatal(err)
	}
	return p
}
func defaultRPC(r protocol.Request) (any, *protocol.Error) {
	switch r.Method {
	case "jobs.list":
		return protocol.Page[protocol.Job]{Items: []protocol.Job{}}, nil
	case "workspaces.list":
		return protocol.Page[protocol.Workspace]{Items: []protocol.Workspace{}}, nil
	case "hosts.list":
		return protocol.Page[protocol.Host]{Items: []protocol.Host{{ID: "host_a", Name: "测试机"}}}, nil
	case "connections.list":
		return protocol.Page[protocol.Connection]{Items: []protocol.Connection{{ID: "conn_a", HostID: "host_a", State: "ready"}}}, nil
	case "connections.status":
		return protocol.Connection{ID: "conn_a", HostID: "host_a", State: "ready"}, nil
	case "terminals.list":
		return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{}}, nil
	case "status":
		return map[string]any{"app_version": "test", "capabilities": cliCapabilities(), "accepting_jobs": true, "project_authorized": true, "workspace_name": "fixture", "connection_count": 1, "active_terminal_count": 0}, nil
	}
	return nil, protocol.Fail("CAPABILITY_UNSUPPORTED", r.Method)
}
func TestRunStreamsOutputAndRemoteExit(t *testing.T) {
	for _, remoteCode := range []int{0, 17, 124, 255} {
		t.Run(fmt.Sprint(remoteCode), func(t *testing.T) {
			dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "jobs.start":
					return protocol.Job{HostID: "host_a", ID: "job_a", State: "running"}, nil
				case "jobs.wait":
					state := "failed"
					if remoteCode == 0 {
						state = "succeeded"
					}
					return protocol.Job{HostID: "host_a", ID: "job_a", State: state, RemoteExitCode: &remoteCode}, nil
				case "jobs.output":
					return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: 1, Text: "中文 stdout\n"}, {Seq: 2, Stream: "stderr", Text: "remote stderr\n"}}, LastSeq: 2, NextAfter: 2}, nil
				}
				return defaultRPC(r)
			})
			out, meta := invoke(t, dir, "", remoteCode, "run", "测试机", "printf hello", "--caller", "codex")
			if out != "中文 stdout\nremote stderr\n" || !strings.Contains(meta, "job_id=job_a") || !strings.Contains(meta, "idempotency_key=cli_") {
				t.Fatalf("output=%q meta=%q", out, meta)
			}
			found := false
			for _, r := range f.requests {
				if r.Method == "jobs.start" {
					p := decodeParams[protocol.StartParams](t, r)
					if p.Script != "printf hello" || p.Mode != "exec" || p.Interpreter != "" || r.Caller != "codex" {
						t.Fatalf("submission %+v caller=%s", p, r.Caller)
					}
					found = true
				}
			}
			if !found {
				t.Fatal("not submitted")
			}
		})
	}
}
func TestLiteralFlagValuesAndExactInput(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		input, want string
	}{
		{[]string{"run", "测试机", "--async", "--", "--json"}, "", "--json"},
		{[]string{"run", "测试机", "--stdin", "--async"}, "printf '中文'\r\n", "printf '中文'\r\n"},
		{[]string{"run", "测试机", "--file", "-", "--async"}, "echo exec\n", "echo exec\n"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				if r.Method == "jobs.start" {
					return protocol.Job{HostID: "host_a", ID: "j", State: "pending_approval"}, nil
				}
				return defaultRPC(r)
			})
			invoke(t, dir, tc.input, 0, tc.args...)
			p := decodeParams[protocol.StartParams](t, f.requests[len(f.requests)-1])
			if p.Script != tc.want {
				t.Fatalf("script changed %q", p.Script)
			}
			if p.Mode == "exec" && (p.Interpreter != "") {
				t.Fatalf("exec fields %+v", p)
			}
		})
	}
}
func TestPendingTimeoutAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		state string
		timed bool
		want  int
	}{
		{"pending_approval", false, 124}, {"running", true, 124}, {"unknown", false, 7}, {"cancelled", false, 9}, {"rejected", false, 3},
	} {
		t.Run(tc.state, func(t *testing.T) {
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "jobs.start", "jobs.wait":
					return protocol.Job{HostID: "host_a", ID: "job_a", State: tc.state, WaitTimedOut: tc.timed}, nil
				case "jobs.output":
					return protocol.OutputPage{Events: []protocol.OutputEvent{}}, nil
				}
				return defaultRPC(r)
			})
			out, _ := invoke(t, dir, "", tc.want, "run", "测试机", "true", "--json")
			var result jobResult
			if err := json.Unmarshal([]byte(out), &result); err != nil || result.Job.State != tc.state {
				t.Fatalf("%s %v", out, err)
			}
		})
	}
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "workspaces.list" {
			return defaultRPC(r)
		}
		return protocol.Job{HostID: "host_a", ID: "job_a", State: "cancelling"}, nil
	})
	invoke(t, dir, "", 0, "job", "job_a", "--cancel", "--json")
	if len(f.requests) != 3 || f.requests[2].Method != "jobs.cancel" {
		t.Fatal(f.requests)
	}
}
func TestRejectInvalidArgumentsBeforeRPC(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	for _, args := range [][]string{
		{"jobs", "start"}, {"terminals", "read"}, {"version", "--unknown"}, {"run", "h", "x", "--stdin"},
		{"run", "h", "--stdin", "--file", "-"}, {"run", "h", "x", "--mode", "invalid"},
		{"run", "h", "x", "--disconnect-timeout", "20s"}, {"run", "h", "x", "--run-timeout", "500us"},
		{"run", "h", "x", "--interpreter", "/bin/zsh"},
		{"run", "h", "x", "--wait-timeout", "121s"},
		{"term", "open", "h", "--cols", "401"}, {"job", "j", "--timeout", "1s"}, {"job", "j", "--cancel", "--wait"},
		{"jobs", "--limit", "201"}, {"term", "screen", "--session", "../escape"},
	} {
		invoke(t, dir, "", 2, args...)
	}
	if len(f.requests) != 0 {
		t.Fatalf("invalid input reached RPC: %v", f.requests)
	}
}
func TestConnectionLoadSelectionAndExplicitOverride(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "connections.list" {
			return protocol.Page[protocol.Connection]{Items: []protocol.Connection{{ID: "conn_a", HostID: "host_a", State: "ready"}, {ID: "conn_b", HostID: "host_a", State: "ready"}}}, nil
		}
		if r.Method == "jobs.start" {
			return protocol.Job{HostID: "host_a", ID: "j", State: "running"}, nil
		}
		return defaultRPC(r)
	})
	invoke(t, dir, "", 0, "run", "测试机", "true", "--async")
	p := decodeParams[protocol.StartParams](t, f.requests[len(f.requests)-1])
	if p.ConnectionID != "conn_a" {
		t.Fatal("deterministic selection failed", p.ConnectionID)
	}
	invoke(t, dir, "", 0, "run", "host_a", "true", "--connection", "conn_a", "--async")
	if f.requests[len(f.requests)-1].Method != "jobs.start" {
		t.Fatal("explicit connection not used")
	}
}
func TestOutputBudgetAndResumption(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "jobs.status" {
			return protocol.Job{HostID: "host_a", ID: "job_a", State: "succeeded"}, nil
		}
		p := decodeParams[protocol.ListParams](t, r)
		events := []protocol.OutputEvent{}
		for i := p.After + 1; i <= min(p.After+4, 20); i++ {
			events = append(events, protocol.OutputEvent{Seq: i, Text: strings.Repeat("x", 16<<10)})
		}
		next := p.After + uint64(len(events))
		return protocol.OutputPage{Events: events, NextAfter: next, LastSeq: 20, HasMore: next < 20}, nil
	})
	out, meta := invoke(t, dir, "", 0, "job", "job_a")
	if len(out) != outputLimit || !strings.Contains(meta, "--after 16") {
		t.Fatalf("bytes=%d meta=%s", len(out), meta)
	}
	out, meta = invoke(t, dir, "", 0, "job", "job_a", "--after", "16")
	if len(out) != 64<<10 || strings.Contains(meta, "truncated") {
		t.Fatalf("bytes=%d meta=%s", len(out), meta)
	}
}
func TestTerminalSessionLifecycleAndRevocation(t *testing.T) {
	revoked := false
	var written []byte
	terminal := protocol.TerminalView{ID: "term_a", HostID: "host_a", ConnectionID: "conn_a", InputOwner: "ai", InputLease: "lease_a", State: "ready"}
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "terminals.list":
			return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{terminal}}, nil
		case "terminals.open":
			return terminal, nil
		case "terminals.read":
			p := decodeParams[protocol.TerminalParams](t, r)
			if p.Format != "screen" {
				t.Fatal(p)
			}
			return protocol.TerminalRead{Terminal: terminal, Screen: &protocol.TerminalScreen{Lines: []string{"  中文    ", "          "}, ANSI: "\x1b[2J"}}, nil
		case "terminals.write":
			if revoked {
				return nil, protocol.Fail("INPUT_OWNER_MISMATCH", "revoked")
			}
			p := decodeParams[protocol.TerminalParams](t, r)
			if p.ID != terminal.ID || p.InputLease != terminal.InputLease {
				t.Fatal(p)
			}
			written = append([]byte{}, p.Data...)
			return nil, nil
		case "terminals.close":
			terminal.State = "closing"
			return terminal, nil
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 0, "term", "open", "测试机", "--json")
	if strings.Contains(out, "ansi") || strings.Contains(out, "protocol_version") {
		t.Fatal(out)
	}
	path := filepath.Join(dir, "cli-sessions", "default.json")
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("private session %v %v", info, err)
	}
	out, _ = invoke(t, dir, "", 0, "term", "send", "--line", "--json")
	if !bytes.Equal(written, []byte("--json\r")) || out != "  中文    \n          \n" {
		t.Fatalf("input=%q output=%q", written, out)
	}
	input := string([]byte{0, 1, 0xff, '\r', '\n'})
	invoke(t, dir, input, 0, "term", "send", "--stdin", "--no-wait")
	if !bytes.Equal(written, []byte(input)) {
		t.Fatalf("stdin mangled %q", written)
	}
	invoke(t, dir, "", 0, "term", "send", "--key", "ctrl-c")
	if !bytes.Equal(written, []byte{3}) {
		t.Fatal(written)
	}
	out, _ = invoke(t, dir, "", 0, "term", "screen", "--json", "--ansi")
	if !strings.Contains(out, "ansi") {
		t.Fatal(out)
	}
	revoked = true
	invoke(t, dir, "", 3, "term", "send", "--text", "x")
	saved, err := (&cli{dir: dir, session: "default"}).loadSession()
	if err != nil || saved.InputLease != "" {
		t.Fatalf("lease not cleared %+v %v", saved, err)
	}
	revoked = false
	invoke(t, dir, "", 0, "term", "use", "term_a", "lease_a")
	invoke(t, dir, "", 0, "term", "close")
	saved, err = (&cli{dir: dir, session: "default"}).loadSession()
	if err != nil || saved.Terminal != "" {
		t.Fatalf("close retained default %+v %v", saved, err)
	}
}
func TestContextPriorityAndIsolation(t *testing.T) {
	dir, _ := fixture(t, defaultRPC)
	c := &cli{dir: dir, session: "one"}
	if err := c.saveSession(sessionContext{Terminal: "saved", InputLease: "saved-lease"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WINGSH_TERMINAL", "environment")
	t.Setenv("WINGSH_INPUT_LEASE", "env-lease")
	s, err := c.terminalContext("explicit", true, "flag-lease", true)
	if err != nil || s.Terminal != "explicit" || s.InputLease != "flag-lease" {
		t.Fatalf("flag priority %+v %v", s, err)
	}
	s, err = c.terminalContext("", false, "", false)
	if err != nil || s.Terminal != "environment" || s.InputLease != "env-lease" {
		t.Fatalf("env priority %+v %v", s, err)
	}
	os.Unsetenv("WINGSH_TERMINAL")
	os.Unsetenv("WINGSH_INPUT_LEASE")
	s, err = c.terminalContext("different", true, "", false)
	if err != nil || s.InputLease != "" {
		t.Fatalf("lease crossed terminal %+v %v", s, err)
	}
	c.session = "two"
	s, err = c.loadSession()
	if err != nil || s.Terminal != "" {
		t.Fatalf("session crossed agent %+v %v", s, err)
	}
}
func TestInputLimitsAndNoUse(t *testing.T) {
	terminal := protocol.TerminalView{ID: "t", InputLease: "l", State: "ready"}
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "terminals.open":
			return terminal, nil
		case "terminals.read":
			return protocol.TerminalRead{Terminal: terminal, Screen: &protocol.TerminalScreen{Lines: []string{}}}, nil
		}
		return defaultRPC(r)
	})
	invoke(t, dir, "", 0, "term", "open", "测试机", "--no-use")
	if _, err := os.Stat(filepath.Join(dir, "cli-sessions", "default.json")); !os.IsNotExist(err) {
		t.Fatal("--no-use saved a session")
	}
	f.requests = nil
	invoke(t, dir, strings.Repeat("x", protocol.MaxScriptBytes+1), 2, "run", "测试机", "--stdin")
	if len(f.requests) != 0 {
		t.Fatal("oversize run reached IPC")
	}
	c := &cli{dir: dir, session: "default"}
	if err := c.saveSession(sessionContext{Terminal: "t", InputLease: "l"}); err != nil {
		t.Fatal(err)
	}
	invoke(t, dir, strings.Repeat("x", (64<<10)+1), 2, "term", "send", "--stdin")
	if len(f.requests) != 0 {
		t.Fatal("oversize input reached IPC")
	}
}
func TestKeysAndBoundedReader(t *testing.T) {
	if len(terminalKeys) != 11 {
		t.Fatal(terminalKeys)
	}
	b, err := readInput(strings.NewReader(strings.Repeat("x", 64<<10)), 64<<10)
	if err != nil || len(b) != 64<<10 {
		t.Fatal(len(b), err)
	}
	if _, err = readInput(errorReader{}, 64<<10); err == nil {
		t.Fatal("reader failure swallowed")
	}
	if reflect.DeepEqual(terminalKeys["enter"], "\n") {
		t.Fatal("PTY Enter must send CR")
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }
func TestConnectionWaitAndHostList(t *testing.T) {
	for _, state := range []string{"ready", "awaiting_user_action", "failed"} {
		t.Run(state, func(t *testing.T) {
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "connections.list":
					return protocol.Page[protocol.Connection]{Items: []protocol.Connection{}}, nil
				case "connections.open":
					return protocol.Connection{ID: "c", HostID: "host_a", State: "connecting"}, nil
				case "connections.ensure":
					return protocol.ConnectRequestResult{Request: protocol.ConnectRequestItem{RequestID: "request", HostID: "host_a", State: "approved_once"}, ResumeToken: "private-token", Connection: &protocol.Connection{ID: "c", HostID: "host_a", State: state}}, nil
				case "connections.cancel_request":
					return struct{}{}, nil
				case "connections.wait":
					return protocol.Connection{ID: "c", HostID: "host_a", State: state}, nil
				}
				return defaultRPC(r)
			})
			want := 0
			if state == "awaiting_user_action" {
				want = 124
			}
			if state == "failed" {
				want = 4
			}
			invoke(t, dir, "", want, "connect", "测试机", "--timeout", "30ms")
			invoke(t, dir, "", 0, "connect", "测试机", "--no-wait")
		})
	}
	dir, _ := fixture(t, defaultRPC)
	out, _ := invoke(t, dir, "", 0, "ls")
	if !strings.Contains(out, "测试机") || !strings.Contains(out, "conn_a") {
		t.Fatal(out)
	}
	out, _ = invoke(t, dir, "", 0, "status", "--json")
	if !strings.Contains(out, `"connection_count":1`) {
		t.Fatal(out)
	}
}

func TestJSONErrorsAndLiteralGlobalValues(t *testing.T) {
	dir, _ := fixture(t, defaultRPC)
	for _, args := range [][]string{
		{"status", "--unknown", "--json"},
		{"--json", "--unknown", "status"},
		{"missing-command", "--json"},
		{"version", "--unknown", "--json"},
	} {
		out, _ := invoke(t, dir, "", 2, args...)
		var failure struct {
			Error *protocol.Error `json:"error"`
		}
		if err := json.Unmarshal([]byte(out), &failure); err != nil || failure.Error == nil || failure.Error.Code != "INVALID_ARGUMENT" {
			t.Fatalf("%v -> %s %v", args, out, err)
		}
	}
	dir, _ = fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "terminals.list" {
			return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{{ID: "t", HostID: "host_a"}}}, nil
		}
		if r.Method == "terminals.write" {
			p := decodeParams[protocol.TerminalParams](t, r)
			if p.InputLease != "--json" {
				t.Fatal("lease parsed as global flag")
			}
			return nil, protocol.Fail("INPUT_OWNER_MISMATCH", "expected")
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 3, "term", "send", "--id", "t", "--input-lease", "--json", "--text", "x")
	if out != "" {
		t.Fatalf("literal lease enabled JSON: %s", out)
	}
}
func TestSessionRejectsSymlinksAndPublicFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows ACL validation and privileged symlink creation require Windows-specific fixtures")
	}
	dir, _ := fixture(t, defaultRPC)
	c := &cli{dir: dir, session: "default"}
	if err := c.saveSession(sessionContext{Terminal: "t", InputLease: "l"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(c.sessionPath(), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.loadSession(); err == nil {
		t.Fatal("public lease accepted")
	}
	if err := os.Remove(c.sessionPath()); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, c.sessionPath()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.loadSession(); err == nil {
		t.Fatal("symlink lease accepted")
	}
	if err := c.saveSession(sessionContext{Terminal: "new"}); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "untouched" {
		t.Fatalf("session write followed symlink: %s %v", content, err)
	}
}

func TestJobExplicitWaitIncludesPendingApproval(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.status":
			return protocol.Job{HostID: "host_a", ID: "job_pending", State: "pending_approval"}, nil
		case "jobs.wait":
			return protocol.Job{HostID: "host_a", ID: "job_pending", State: "succeeded"}, nil
		case "jobs.output":
			return protocol.OutputPage{Events: []protocol.OutputEvent{}}, nil
		}
		return defaultRPC(r)
	})
	invoke(t, dir, "", 0, "job", "job_pending", "--wait", "--json")
	waited := false
	for _, r := range f.requests {
		if r.Method == "jobs.wait" {
			waited = true
		}
	}
	if !waited {
		t.Fatal("explicit --wait returned before waiting for approval")
	}
}

func TestRunWaitsForApprovalWithoutResubmission(t *testing.T) {
	for _, tc := range []struct {
		name, state  string
		timed, async bool
		want         int
	}{
		{name: "approved", state: "succeeded"},
		{name: "rejected", state: "rejected", want: 3},
		{name: "still pending", state: "pending_approval", timed: true, want: 124},
		{name: "running timeout", state: "running", timed: true, want: 124},
		{name: "async", state: "pending_approval", async: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "jobs.start":
					return protocol.Job{HostID: "host_a", ID: "job_pending", State: "pending_approval"}, nil
				case "jobs.wait":
					p := decodeParams[protocol.ListParams](t, r)
					if p.ID != "job_pending" || p.TimeoutMS != 60000 {
						t.Fatalf("wait changed task or deadline: %+v", p)
					}
					return protocol.Job{HostID: "host_a", ID: "job_pending", State: tc.state, WaitTimedOut: tc.timed}, nil
				case "jobs.output":
					return protocol.OutputPage{Events: []protocol.OutputEvent{}}, nil
				}
				return defaultRPC(r)
			})
			args := []string{"run", "测试机", "true", "--json"}
			if tc.async {
				args = append(args, "--async")
			}
			_, meta := invoke(t, dir, "", tc.want, args...)
			if !tc.async && !strings.Contains(meta, "Waiting for Desktop approval") {
				t.Fatalf("expected approval wait notice in stderr, got %q", meta)
			}
			if tc.async && strings.Contains(meta, "Waiting for Desktop approval") {
				t.Fatalf("unexpected approval wait notice for --async: %q", meta)
			}
			starts, waits := 0, 0
			for _, r := range f.requests {
				switch r.Method {
				case "jobs.start":
					starts++
				case "jobs.wait":
					waits++
				}
			}
			wantWaits := 1
			if tc.async {
				wantWaits = 0
			}
			if starts != 1 || waits != wantWaits {
				t.Fatalf("starts=%d waits=%d, expected one submission and %d waits", starts, waits, wantWaits)
			}
		})
	}
}

func TestRunEnvironmentIsStringObject(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "jobs.start" {
			p := decodeParams[protocol.StartParams](t, r)
			if p.Env["LANG"] != "C.UTF-8" {
				t.Fatal(p.Env)
			}
			return protocol.Job{HostID: "host_a", ID: "j", State: "running"}, nil
		}
		return defaultRPC(r)
	})
	path := filepath.Join(dir, "env.json")
	for _, text := range []string{`null`, `[]`, `{"SECRET":null}`, `{"PORT":123}`} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		invoke(t, dir, "", 2, "run", "测试机", "true", "--env-file", path, "--async")
	}
	if len(f.requests) != 0 {
		t.Fatal("invalid environment reached IPC")
	}
	if err := os.WriteFile(path, []byte(`{"LANG":"C.UTF-8"}`), 0600); err != nil {
		t.Fatal(err)
	}
	invoke(t, dir, "", 0, "run", "测试机", "true", "--env-file", path, "--async")
}
func TestStatusTextExplainsProjectAuthorizationAndOmitsAliasInstructions(t *testing.T) {
	t.Run("authorized session", func(t *testing.T) {
		dir, _ := fixture(t, defaultRPC)
		out, diagnostic := invoke(t, dir, "", 0, "status")
		if !strings.Contains(out, "Desktop online; accepting jobs") || !strings.Contains(out, "Workspace access: authorized (fixture)") || !strings.Contains(out, "Connections: 1  Active terminals: 0") {
			t.Fatal("status omitted current access state", out)
		}
		if diagnostic != "" {
			t.Fatal("status printed unrelated diagnostics", diagnostic)
		}
	})
	t.Run("unbound session", func(t *testing.T) {
		dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
			if r.Method == "status" {
				return map[string]any{"app_version": "test", "accepting_jobs": true, "project_authorized": false}, nil
			}
			return defaultRPC(r)
		})
		out, diagnostic := invoke(t, dir, "", 0, "status")
		if !strings.Contains(out, "project directory not checked") || strings.Contains(out, "wait_for=workspace_approval") {
			t.Fatal("status omitted next step", out)
		}
		if diagnostic != "" || strings.Contains(out, "sx-") {
			t.Fatal("status included irrelevant alias guidance", out, diagnostic)
		}
	})
	t.Run("anonymous status does not claim unauthorized", func(t *testing.T) {
		dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
			if r.Method == "status" {
				return map[string]any{"app_version": "test", "accepting_jobs": true, "project_authorized": false}, nil
			}
			return defaultRPC(r)
		})
		f.redacted = true
		t.Setenv("WINGSH_SESSION", "")
		var out, errOut bytes.Buffer
		code := Run([]string{"--data-dir", dir, "status"}, strings.NewReader(""), &out, &errOut)
		if code != 0 || !strings.Contains(out.String(), "Workspace access: unchecked (no stable conversation identity)") {
			t.Fatal("anonymous status misreported authorization", code, out.String(), errOut.String())
		}
		if errOut.Len() != 0 {
			t.Fatal("status printed alias instructions", errOut.String())
		}
	})
}

func TestHostDiscoveryPaginatesAndRejectsDuplicateNames(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "hosts.list" {
			p := decodeParams[protocol.ListParams](t, r)
			if p.PageToken == "" {
				return protocol.Page[protocol.Host]{Items: []protocol.Host{{ID: "first", Name: "duplicate"}}, NextPageToken: "second"}, nil
			}
			return protocol.Page[protocol.Host]{Items: []protocol.Host{{ID: "second", Name: "duplicate"}}}, nil
		}
		return defaultRPC(r)
	})
	c := &cli{ctx: context.Background(), dir: dir, session: "default", caller: "test", errOut: io.Discard}
	if h, err := c.resolveHost("second"); err != nil || h.ID != "second" {
		t.Fatalf("later page: %+v %v", h, err)
	}
	if _, err := c.resolveHost("duplicate"); err == nil || !strings.Contains(err.Error(), "first") || !strings.Contains(err.Error(), "second") {
		t.Fatalf("duplicate silently selected: %v", err)
	}
}
func TestScreenErrorAfterSendDoesNotReplay(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "terminals.list" {
			return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{{ID: "t", HostID: "host_a"}}}, nil
		}
		if r.Method == "terminals.write" {
			return protocol.TerminalWriteResult{Status: "written", WrittenBytes: 1, AcceptedBytes: 1}, nil
		}
		if r.Method == "terminals.read" {
			return nil, protocol.Fail("PERMISSION_DENIED", "read revoked")
		}
		return defaultRPC(r)
	})
	out, meta := invoke(t, dir, "", 3, "term", "send", "--id", "t", "--input-lease", "l", "--text", "x", "--json")
	if !json.Valid([]byte(out)) || !strings.Contains(out, `"written_bytes":1`) || !strings.Contains(out, `"next_action":"read_screen"`) || !strings.Contains(meta, "Input sent") {
		t.Fatalf("ambiguous result %s %s", out, meta)
	}
	writes := 0
	for _, r := range f.requests {
		if r.Method == "terminals.write" {
			writes++
		}
	}
	if writes != 1 {
		t.Fatalf("input replayed %d times", writes)
	}
}

func TestHostFilterPriority(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "hosts.list" {
			return protocol.Page[protocol.Host]{Items: []protocol.Host{{ID: "host_a", Name: "saved"}, {ID: "host_b", Name: "environment"}, {ID: "host_c", Name: "explicit"}}}, nil
		}
		return defaultRPC(r)
	})
	c := &cli{ctx: context.Background(), dir: dir, session: "default", caller: "test", errOut: io.Discard}
	if err := c.saveSession(sessionContext{Host: "host_a"}); err != nil {
		t.Fatal(err)
	}
	if id, err := c.hostFilter("", false); err != nil || id != "" {
		t.Fatalf("saved host: %q %v", id, err)
	}
	t.Setenv("WINGSH_HOST", "environment")
	if id, err := c.hostFilter("", false); err != nil || id != "host_b" {
		t.Fatalf("environment host: %q %v", id, err)
	}
	if id, err := c.hostFilter("explicit", true); err != nil || id != "host_c" {
		t.Fatalf("explicit host: %q %v", id, err)
	}
	if id, err := c.hostFilter("", true); err != nil || id != "" {
		t.Fatalf("clear host: %q %v", id, err)
	}
}

func TestStaleSavedConnectionFallsBack(t *testing.T) {
	for _, staleState := range []string{"closed", "failed", "missing"} {
		for _, command := range []string{"connect", "run", "term open"} {
			t.Run(staleState+"/"+command, func(t *testing.T) {
				var selected string
				dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
					switch r.Method {
					case "connections.status":
						if staleState == "missing" {
							return nil, protocol.Fail("NOT_FOUND", "previous process connection")
						}
						return protocol.Connection{ID: "conn_old", HostID: "host_a", State: staleState}, nil
					case "connections.list":
						if command == "connect" {
							return protocol.Page[protocol.Connection]{Items: []protocol.Connection{}}, nil
						}
					case "connections.open":
						selected = "new connection"
						return protocol.Connection{ID: "conn_new", HostID: "host_a", State: "ready"}, nil
					case "connections.ensure":
						selected = "new connection"
						return protocol.ConnectRequestResult{Request: protocol.ConnectRequestItem{RequestID: "request", HostID: "host_a", State: "approved_once"}, ResumeToken: "private-token", Connection: &protocol.Connection{ID: "conn_new", HostID: "host_a", State: "ready"}}, nil
					case "connections.cancel_request":
						return struct{}{}, nil
					case "jobs.start":
						selected = decodeParams[protocol.StartParams](t, r).ConnectionID
						return protocol.Job{HostID: "host_a", ID: "j", State: "running"}, nil
					case "terminals.open":
						selected = decodeParams[protocol.TerminalParams](t, r).ConnectionID
						return protocol.TerminalView{ID: "t", HostID: "host_a", ConnectionID: selected, InputLease: "new-lease"}, nil
					case "terminals.read":
						return protocol.TerminalRead{Screen: &protocol.TerminalScreen{Lines: []string{}}}, nil
					}
					return defaultRPC(r)
				})
				c := &cli{dir: dir, session: "default"}
				if err := c.saveSession(sessionContext{Host: "host_a", Connection: "conn_old", Terminal: "old", InputLease: "old-lease"}); err != nil {
					t.Fatal(err)
				}
				args := []string{"connect", "测试机"}
				want := "new connection"
				if command == "run" {
					args, want = []string{"run", "测试机", "true", "--async"}, "conn_a"
				} else if command == "term open" {
					args, want = []string{"term", "open", "测试机", "--no-use"}, "conn_a"
				}
				invoke(t, dir, "", 0, args...)
				if selected != want {
					t.Fatalf("selected=%q want=%q", selected, want)
				}
				s, err := c.loadSession()
				if err != nil || s.Host != "host_a" || s.Connection != "" || s.Terminal != "" || s.InputLease != "" {
					t.Fatalf("stale context retained: %+v %v", s, err)
				}
			})
		}
	}
}

func TestExplicitStaleConnectionDoesNotSwitchTarget(t *testing.T) {
	for _, env := range []bool{false, true} {
		t.Run(fmt.Sprint(env), func(t *testing.T) {
			dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				if r.Method == "connections.status" {
					return protocol.Connection{ID: "conn_old", HostID: "host_a", State: "closed"}, nil
				}
				if r.Method == "jobs.list" {
					return protocol.Page[protocol.Job]{Items: []protocol.Job{{ID: "original-job", ConnectionID: "conn_old", HostID: "host_a", IdempotencyKey: "original"}}}, nil
				}
				if r.Method == "jobs.start" {
					p := decodeParams[protocol.StartParams](t, r)
					if p.ConnectionID != "conn_old" || p.IdempotencyKey != "original" {
						t.Fatalf("replay changed target: %+v", p)
					}
					return protocol.Job{HostID: "host_a", ID: "original-job", State: "succeeded", Reused: true}, nil
				}
				return defaultRPC(r)
			})
			args := []string{"run", "测试机", "true", "--async"}
			if env {
				t.Setenv("WINGSH_CONNECTION", "conn_old")
			} else {
				args = append(args, "--connection", "conn_old")
			}
			invoke(t, dir, "", 4, args...)
			// An explicit idempotency key can still recover the original job.
			invoke(t, dir, "", 0, append(args, "--idempotency-key", "original")...)
			for _, r := range f.requests {
				if r.Method == "connections.list" || r.Method == "connections.open" {
					t.Fatalf("explicit target fell back: %s", r.Method)
				}
			}
		})
	}
}

func TestDisconnectPendingAndClearMatchingSession(t *testing.T) {
	for _, state := range []string{"ready", "connecting", "awaiting_user_action"} {
		for _, saved := range []string{"conn_a", "conn_other"} {
			t.Run(state+"/"+saved, func(t *testing.T) {
				dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
					switch r.Method {
					case "connections.list":
						return protocol.Page[protocol.Connection]{Items: []protocol.Connection{{ID: "conn_a", HostID: "host_a", State: state}}}, nil
					case "connections.close":
						if decodeParams[protocol.ListParams](t, r).ID != "conn_a" {
							t.Fatal("wrong disconnect target")
						}
						return protocol.Connection{ID: "conn_a", HostID: "host_a", State: "closed"}, nil
					}
					return defaultRPC(r)
				})
				c := &cli{dir: dir, session: "default"}
				original := sessionContext{Host: "host_a", Connection: saved, Terminal: "t", InputLease: "l"}
				if err := c.saveSession(original); err != nil {
					t.Fatal(err)
				}
				// Disable session selection so host-based discovery covers pending states.
				t.Setenv("WINGSH_CONNECTION", "")
				invoke(t, dir, "", 0, "disconnect", "测试机")
				want := original
				if saved == "conn_a" {
					want = sessionContext{Host: "host_a"}
				}
				if got, err := c.loadSession(); err != nil || got != want {
					t.Fatalf("session=%+v want=%+v err=%v", got, want, err)
				}
			})
		}
	}
}

func TestJobStatusSurvivesUnavailableOutput(t *testing.T) {
	for _, code := range []string{"OUTPUT_NOT_RETAINED", "CURSOR_EXPIRED", "PERMISSION_DENIED", "INTERNAL_ERROR"} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%v", code, asJSON), func(t *testing.T) {
				remoteExit := 17
				dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
					if r.Method == "workspaces.list" {
						return defaultRPC(r)
					}
					if r.Method == "jobs.status" {
						return protocol.Job{HostID: "host_a", ID: "job_old", State: "failed", RemoteExitCode: &remoteExit}, nil
					}
					failure := protocol.Fail(code, "输出不可读取")
					if code == "CURSOR_EXPIRED" {
						failure.Details["first_available_seq"] = uint64(12)
					}
					return nil, failure
				})
				args, want := []string{"job", "job_old"}, remoteExit
				if asJSON {
					args = append(args, "--json")
				}
				if code == "PERMISSION_DENIED" {
					want = 3
				} else if code == "INTERNAL_ERROR" {
					want = 70
				}
				out, meta := invoke(t, dir, "", want, args...)
				if want != remoteExit {
					return // Non-retention errors remain failures, not degraded success.
				}
				if asJSON {
					var result jobResult
					if err := json.Unmarshal([]byte(out), &result); err != nil || result.Job.ID != "job_old" || result.Job.RemoteExitCode == nil || *result.Job.RemoteExitCode != remoteExit || result.Output != nil || result.OutputError == nil || result.OutputError.Code != code {
						t.Fatalf("lost job status: %s %v", out, err)
					}
				} else if out != "" || !strings.Contains(meta, code) || !strings.Contains(meta, "job_old") || code == "CURSOR_EXPIRED" && !strings.Contains(meta, "--after 11") {
					t.Fatalf("missing recovery details: out=%q meta=%q", out, meta)
				}
			})
		}
	}
}

func TestListsIgnoreSavedHostAndRunRequiresClearTarget(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.list", "terminals.list":
			if decodeParams[protocol.ListParams](t, r).HostID != "" {
				t.Fatal("list silently filtered by saved host")
			}
			if r.Method == "jobs.list" {
				return protocol.Page[protocol.Job]{Items: []protocol.Job{}}, nil
			}
		case "jobs.start":
			return protocol.Job{HostID: "host_a", ID: "j", State: "running"}, nil
		}
		return defaultRPC(r)
	})
	c := &cli{dir: dir, session: "default"}
	if err := c.saveSession(sessionContext{Host: "host_a", Connection: "conn_a"}); err != nil {
		t.Fatal(err)
	}
	invoke(t, dir, "", 0, "jobs")
	invoke(t, dir, "", 0, "term", "ls")
	f.requests = nil
	for _, args := range [][]string{{"run", "staging"}, {"run", "--stdin"}, {"run", "--file", "-"}} {
		invoke(t, dir, "true", 2, args...)
	}
	t.Setenv("WINGSH_CONNECTION", "conn_a")
	invoke(t, dir, "", 2, "run", "staging")
	if len(f.requests) != 0 {
		t.Fatal("ambiguous target reached IPC")
	}
	invoke(t, dir, "", 0, "run", "true", "--connection", "conn_a", "--async")
	t.Setenv("WINGSH_HOST", "测试机")
	invoke(t, dir, "", 0, "run", "true", "--async")
}

func TestRunLargeScriptsAndInterpreter(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "jobs.start" {
			p := decodeParams[protocol.StartParams](t, r)
			if len(p.Script) != protocol.MaxScriptBytes || p.Interpreter != "/bin/bash" {
				t.Fatalf("script len=%d interpreter=%q", len(p.Script), p.Interpreter)
			}
			return protocol.Job{HostID: "host_a", ID: "j", State: "running"}, nil
		}
		return defaultRPC(r)
	})
	script := strings.Repeat("#", protocol.MaxScriptBytes)
	path := filepath.Join(dir, "large.sh")
	if err := os.WriteFile(path, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	for _, source := range [][]string{{"--stdin"}, {"--file", path}, {script}} {
		args := append([]string{"run", "测试机", "--interpreter", "/bin/bash", "--async"}, source...)
		invoke(t, dir, script, 0, args...)
	}
}

func TestRunPreservesReceiptOnActivityFailure(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "jobs.start" {
			return protocol.Job{ID: "job_accepted", HostID: "host_a", State: "queued", IdempotencyKey: "original", AuditWarning: protocol.Fail("STORAGE_UNAVAILABLE", "勿重新提交")}, nil
		}
		return defaultRPC(r)
	})
	out, meta := invoke(t, dir, "", 70, "run", "测试机", "true", "--json", "--idempotency-key", "original")
	if !strings.Contains(out, "audit_warning") || !strings.Contains(out, "job_accepted") || !strings.Contains(out, "original") || !strings.Contains(meta, "do not resubmit") {
		t.Fatal(out, meta)
	}
	for _, r := range f.requests {
		if r.Method == "jobs.wait" || r.Method == "jobs.output" {
			t.Fatal("lost receipt to follow-up", r.Method)
		}
	}
}
