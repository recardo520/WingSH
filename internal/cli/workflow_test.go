package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func TestCLIAutomaticConnectionAndEnvironment(t *testing.T) {
	polls, writes, cancels := 0, 0, 0
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if len(r.SessionToken) != 64 || r.SessionID != "default" {
			t.Fatal("request missing stable session identity")
		}
		switch r.Method {
		case "connections.list":
			return protocol.Page[protocol.Connection]{Items: []protocol.Connection{}}, nil
		case "connections.ensure":
			p := decodeParams[protocol.ConnectParams](t, r)
			polls++
			if p.IdempotencyKey == "" || p.Method != "jobs.start" {
				t.Fatal("connection request not bound to original operation", p)
			}
			item := protocol.ConnectRequestItem{RequestID: "request", HostID: "host_a", State: "pending"}
			result := protocol.ConnectRequestResult{Request: item, ResumeToken: "private-waiter-token"}
			if polls > 1 {
				if p.RequestID != "request" || p.ResumeToken != result.ResumeToken {
					t.Fatal("CLI recreated waiter", p)
				}
				result.Request.State = "approved_once"
				result.Connection = &protocol.Connection{ID: "ready", HostID: "host_a", State: "ready", ConnectRequestID: "request"}
			}
			return result, nil
		case "connections.cancel_request":
			cancels++
			return struct{}{}, nil
		case "jobs.start":
			p := decodeParams[protocol.StartParams](t, r)
			writes++
			if p.ConnectionID != "ready" || p.ConnectRequestID != "request" || p.Env["VALUE"] != "sx-placeholder" || p.Env["EMPTY"] != "" {
				t.Fatal(p)
			}
			return protocol.Job{ID: "accepted", State: "pending_approval"}, nil
		}
		return defaultRPC(r)
	})
	_, diagnostic := invoke(t, dir, "", 0, "run", "host_a", "printf '%s' \"$VALUE\"", "--env", "VALUE=sx-placeholder", "--env", "EMPTY=", "--async")
	if polls != 2 || writes != 1 || cancels != 0 || strings.Contains(diagnostic, "private-waiter-token") {
		t.Fatal("connection continuation or secrecy failed", polls, writes, cancels, diagnostic)
	}
}

func TestCLIConnectionCancellationNeverSubmits(t *testing.T) {
	cancelCount, submitCount, polls := 0, 0, 0
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "connections.ensure":
			polls++
			if polls > 1 {
				cancel()
			}
			return protocol.ConnectRequestResult{Request: protocol.ConnectRequestItem{RequestID: "pending", HostID: "host_a", State: "pending"}, ResumeToken: "private-token"}, nil
		case "connections.cancel_request":
			cancelCount++
			return struct{}{}, nil
		case "jobs.start":
			submitCount++
			return protocol.Job{}, nil
		}
		return defaultRPC(r)
	})
	c := &cli{ctx: ctx, dir: dir, caller: "test", session: "default", out: io.Discard, errOut: io.Discard}
	if _, err := c.ensureConnection("host_a", "jobs.start", "same-key"); err == nil {
		t.Fatal("cancelled connection returned success")
	}
	c.cancelPreparedConnection()
	if cancelCount != 1 || submitCount != 0 {
		t.Fatal("cancelled CLI submitted an operation", cancelCount, submitCount)
	}
}

func TestCLIResumedTerminalMustObserveNewEpoch(t *testing.T) {
	epoch := uint64(1)
	writes := 0
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		view := protocol.TerminalView{ID: "term", HostID: "host_a", ConnectionID: "conn_a", State: "ready", InputOwner: "ai", InputLease: "stable", WriteEpoch: epoch, AIAuthorized: true, ControlMode: "ai_active"}
		switch r.Method {
		case "terminals.list":
			return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{view}}, nil
		case "terminals.session":
			return view, nil
		case "terminals.read":
			return protocol.TerminalRead{Terminal: view, Screen: &protocol.TerminalScreen{Lines: []string{"current state"}}}, nil
		case "terminals.write":
			p := decodeParams[protocol.TerminalParams](t, r)
			if p.WriteEpoch != epoch {
				t.Fatal("sent obsolete authorization", p)
			}
			writes++
			return protocol.TerminalWriteResult{Status: "written", WrittenBytes: len(p.Data)}, nil
		}
		return defaultRPC(r)
	})
	invoke(t, dir, "", 0, "term", "screen", "--id", "term")
	epoch = 3
	var out, errOut bytes.Buffer
	code := Run([]string{"--data-dir", dir, "term", "send", "--line", "must-not-send"}, strings.NewReader(""), &out, &errOut)
	if code == 0 || writes != 0 || !strings.Contains(errOut.String(), "TERMINAL_STATE_CHANGED") {
		t.Fatal("resumed blindly", code, writes, errOut.String())
	}
	invoke(t, dir, "", 0, "term", "screen")
	invoke(t, dir, "", 0, "term", "send", "--line", "new-operation", "--no-wait")
	if writes != 1 {
		t.Fatal("fresh observation did not restore input", writes)
	}
}

func TestConcurrentCLIIdentityIsPublishedAtomically(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	tokens := make(chan string, 16)
	errs := make(chan error, 16)
	for range 16 {
		wg.Go(func() {
			c := &cli{dir: dir, session: "parallel"}
			if err := c.ensureSessionIdentity(); err != nil {
				errs <- err
				return
			}
			tokens <- c.sessionToken
		})
	}
	wg.Wait()
	close(tokens)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	var first string
	for token := range tokens {
		if first == "" {
			first = token
		}
		if token != first || len(token) != 64 {
			t.Fatal("concurrent invocations split session identity")
		}
	}
}

func TestCLIDiscoversDesktopGrantedTerminalWithoutCopyingIDs(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		view := protocol.TerminalView{ID: "desktop-terminal", HostID: "host_a", ConnectionID: "conn_a", InputOwner: "ai", AIAuthorized: true, ReadAllowed: true, WriteEpoch: 2, InputLease: "private-lease", State: "ready"}
		switch r.Method {
		case "terminals.list":
			return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{view}}, nil
		case "terminals.session":
			if p := decodeParams[protocol.TerminalParams](t, r); p.ID != "" {
				t.Fatal("discovery unexpectedly required a terminal ID", p)
			}
			return view, nil
		case "terminals.read":
			return protocol.TerminalRead{Terminal: view, Screen: &protocol.TerminalScreen{Lines: []string{"ready"}}}, nil
		}
		return defaultRPC(r)
	})
	invoke(t, dir, "", 0, "term", "screen")
	c := &cli{dir: dir, session: "default"}
	s, err := c.loadSession()
	if err != nil || s.Terminal != "desktop-terminal" || s.WriteEpoch != 2 || s.InputLease != "private-lease" {
		t.Fatal("desktop grant was not selected automatically", s, err)
	}
}

func TestEnvironmentErrorsAreExplicit(t *testing.T) {
	dir, _ := fixture(t, defaultRPC)
	for _, args := range [][]string{{"run", "host_a", "true", "--env", "invalid"}, {"run", "host_a", "true", "--env", "A=1", "--env", "A=2"}, {"run", "host_a", "true", "--env", "1BAD=value"}, {"run", "host_a", "true", "--env", "A=bad\x00value"}} {
		var out, errOut bytes.Buffer
		if code := Run(append([]string{"--data-dir", dir}, args...), strings.NewReader(""), &out, &errOut); code != 2 {
			t.Fatal(code, errOut.String())
		}
	}
}

func TestCLIIdempotentRecoveryCannotIgnoreDifferentExplicitHost(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.list":
			return protocol.Page[protocol.Job]{Items: []protocol.Job{{ID: "prior", HostID: "host_a", ConnectionID: "original"}}}, nil
		case "connections.status":
			return protocol.Connection{ID: "different", HostID: "host_b", State: "ready"}, nil
		}
		return defaultRPC(r)
	})
	invoke(t, dir, "", 2, "run", "host_a", "true", "--connection", "different", "--idempotency-key", "prior-key", "--async")
	for _, r := range f.requests {
		if r.Method == "jobs.start" || r.Method == "connections.ensure" {
			t.Fatal("conflicting explicit target reached submission", r.Method)
		}
	}
}

func TestFinalOperationsConsumeOnlyAcceptedConnectionPreparation(t *testing.T) {
	for _, method := range []string{"jobs.start", "file.read", "file.change.create", "file.rollback", "file.upload.commit", "terminals.open", "file.upload.init", "file.upload.chunk"} {
		for _, accepted := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%t", method, accepted), func(t *testing.T) {
				cancels := 0
				dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
					if r.Method == "connections.cancel_request" {
						cancels++
						return struct{}{}, nil
					}
					if !accepted {
						return nil, protocol.Fail("PERMISSION_DENIED", "not accepted")
					}
					return struct{}{}, nil
				})
				c := &cli{dir: dir, caller: "test", session: "default", out: io.Discard, errOut: io.Discard, connectRequest: &protocol.ConnectParams{RequestID: "pending"}}
				err := c.call(method, struct{}{}, nil, time.Second)
				if (err == nil) != accepted {
					t.Fatal(err)
				}
				c.cancelPreparedConnection()
				want := 0
				if !accepted || method == "file.upload.init" || method == "file.upload.chunk" {
					want = 1
				}
				if cancels != want {
					t.Fatal("incorrect waiter cleanup", cancels, want)
				}
			})
		}
	}
}

func TestCLIAutoCaller(t *testing.T) {
	for _, tc := range []struct{ key, caller string }{
		{"CODEX_THREAD_ID", "codex"},
		{"CLAUDE_SESSION_ID", "claude-code"},
		{"CURSOR_SESSION_ID", "cursor"},
		{"OPENCODE_SESSION_ID", "opencode"},
		{"ANTIGRAVITY_CONVERSATION_ID", "antigravity"},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			dir, f := fixture(t, defaultRPC)
			t.Setenv(tc.key, "  agent-private-id  ")
			t.Setenv("WINGSH_SESSION", "custom")
			invoke(t, dir, "", 0, "ls")
			for _, r := range f.requests {
				if r.Caller != tc.caller || r.SessionID != "custom" {
					t.Fatalf("%s: unexpected caller or session", r.Method)
				}
			}
			invoke(t, dir, "", 0, "status", "--session", "chosen")
			if r := f.requests[len(f.requests)-1]; r.Caller != tc.caller || r.SessionID != "chosen" {
				t.Fatal("explicit session changed caller")
			}
			invoke(t, dir, "", 0, "status", "--caller", "my-tool", "--session", "separate")
			if f.requests[len(f.requests)-1].Caller != "my-tool" {
				t.Fatal("explicit audit label was lost")
			}
		})
	}
}

func TestCLIAmbiguousCaller(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	t.Setenv("CODEX_THREAD_ID", "  ")
	invoke(t, dir, "", 0, "status")
	t.Setenv("CODEX_THREAD_ID", "thread")
	t.Setenv("CURSOR_SESSION_ID", "other")
	invoke(t, dir, "", 0, "status")
	for _, r := range f.requests {
		if r.Caller != "unspecified" {
			t.Fatalf("misattributed caller %q", r.Caller)
		}
	}
}

func TestCLISessionAutoIsolationByEnvAndCaller(t *testing.T) {
	var seen []protocol.Request
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "status" {
			seen = append(seen, r)
		}
		return defaultRPC(r)
	})
	t.Setenv("WINGSH_SESSION", "")
	invoke(t, dir, "", 0, "--caller", "codex", "status")
	invoke(t, dir, "", 0, "--caller", "codex", "status")
	if seen[0].SessionID != "" || seen[1].SessionID != "" || seen[0].SessionToken != "" || seen[1].SessionToken != "" {
		t.Fatal("queries without a conversation must not register a shared control identity")
	}
	t.Setenv("WINGSH_SESSION", "custom-agent-7")
	invoke(t, dir, "", 0, "status")
	t.Setenv("WINGSH_SESSION", "")
	t.Setenv("CODEX_THREAD_ID", "thread-abc")
	invoke(t, dir, "", 0, "status")
	invoke(t, dir, "", 0, "status")
	if seen[2].SessionID != "custom-agent-7" || seen[3].Caller != "codex" || !strings.HasPrefix(seen[3].SessionID, "agent-") || seen[3].SessionToken != seen[4].SessionToken {
		t.Fatal("conversation identity is not stable", seen)
	}
	t.Setenv("CODEX_THREAD_ID", "thread-other")
	invoke(t, dir, "", 0, "status")
	if seen[5].SessionToken == seen[3].SessionToken {
		t.Fatal("distinct conversations shared token")
	}
	t.Setenv("CODEX_THREAD_ID", "")
	for _, args := range [][]string{
		{"--caller", "codex", "term", "attach", "host_a", "5"},
		{"--caller", "codex", "term", "attach", "host_a", "5", "--read-only"},
	} {
		_, diagnostic := invoke(t, dir, "", 2, args...)
		if !strings.Contains(diagnostic, "SESSION_REQUIRED") {
			t.Fatal(diagnostic)
		}
	}
}

func TestCLITermAttachWaitReadOnlyAndCancel(t *testing.T) {
	t.Run("confirm wait then control attach", func(t *testing.T) {
		polls, cancels := 0, 0
		dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
			view := protocol.TerminalView{
				ID: "term_5", Number: 5, HostID: "host_a", ConnectionID: "conn_a",
				State: "ready", InputOwner: "ai", ControlMode: "ai_active",
				AIAuthorized: true, ReadAllowed: true, WriteEpoch: 2, InputLease: "lease-5",
			}
			switch r.Method {
			case "terminals.attach":
				p := decodeParams[protocol.TerminalAttachParams](t, r)
				polls++
				if polls == 1 {
					if p.HostID != "host_a" || p.Number != 5 || p.Mode != "control" {
						t.Fatalf("unexpected initial attach params: %+v", p)
					}
					return protocol.TerminalAttachResult{
						Request:     &protocol.TerminalAttachRequestItem{RequestID: "treq_1", TerminalID: "term_5", TerminalNumber: 5, HostID: "host_a", State: "pending", RequestedMode: "control"},
						ResumeToken: "secret-attach-token",
					}, nil
				}
				if p.RequestID != "treq_1" || p.ResumeToken != "secret-attach-token" {
					t.Fatalf("poll lost attach waiter token: %+v", p)
				}
				return protocol.TerminalAttachResult{
					Request:     &protocol.TerminalAttachRequestItem{RequestID: "treq_1", TerminalID: "term_5", TerminalNumber: 5, HostID: "host_a", State: "approved", RequestedMode: "control"},
					Terminal:    &view,
					GrantedMode: "control",
				}, nil
			case "terminals.cancel_attach":
				cancels++
				return struct{}{}, nil
			case "terminals.read":
				return protocol.TerminalRead{Terminal: view, Screen: &protocol.TerminalScreen{Lines: []string{"attached #5"}}}, nil
			}
			return defaultRPC(r)
		})
		out, errOut := invoke(t, dir, "", 0, "--json", "--caller", "codex", "term", "attach", "host_a#5")
		if polls != 2 || cancels != 0 || strings.Count(errOut, "wait_for=terminal_approval") != 1 || strings.Contains(out+errOut, "secret-attach-token") || strings.Contains(out+errOut, "lease-5") || !strings.Contains(out, `"granted_mode":"control"`) || !strings.Contains(out, `"attached #5"`) {
			t.Fatalf("attach flow mismatch: polls=%d cancels=%d out=%q err=%q", polls, cancels, out, errOut)
		}
		c := &cli{dir: dir, session: "default"}
		saved, err := c.loadSession()
		if err != nil || saved.Terminal != "term_5" || saved.InputLease != "lease-5" || saved.WriteEpoch != 2 {
			t.Fatalf("saved session mismatch: %+v %v", saved, err)
		}
	})

	t.Run("read_only approval never saves input lease", func(t *testing.T) {
		dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
			view := protocol.TerminalView{
				ID: "term_6", Number: 6, HostID: "host_a", ConnectionID: "conn_a",
				State: "ready", InputOwner: "human", ControlMode: "human",
				AIAuthorized: false, ReadAllowed: true, WriteEpoch: 1,
			}
			switch r.Method {
			case "terminals.attach":
				return protocol.TerminalAttachResult{Terminal: &view, GrantedMode: "read_only"}, nil
			case "terminals.read":
				return protocol.TerminalRead{Terminal: view, Screen: &protocol.TerminalScreen{Lines: []string{"readonly view"}}}, nil
			}
			return defaultRPC(r)
		})
		out, errOut := invoke(t, dir, "", 0, "--json", "--caller", "codex", "term", "attach", "host_a", "6")
		if !strings.Contains(out, `"granted_mode":"read_only"`) || !strings.Contains(errOut, "input control not acquired") {
			t.Fatalf("read_only attach output mismatch: out=%q err=%q", out, errOut)
		}
		c := &cli{dir: dir, session: "default"}
		saved, err := c.loadSession()
		if err != nil || saved.Terminal != "term_6" || saved.InputLease != "" {
			t.Fatalf("read_only saved an input lease: %+v %v", saved, err)
		}
	})

	t.Run("cancelled attach sends cancel_attach", func(t *testing.T) {
		polls, cancels := 0, 0
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
			switch r.Method {
			case "terminals.attach":
				polls++
				if polls > 1 {
					cancel()
				}
				return protocol.TerminalAttachResult{
					Request:     &protocol.TerminalAttachRequestItem{RequestID: "treq_cancel", TerminalID: "term_7", TerminalNumber: 7, HostID: "host_a", State: "pending", RequestedMode: "control"},
					ResumeToken: "cancel-token",
				}, nil
			case "terminals.cancel_attach":
				cancels++
				return struct{}{}, nil
			}
			return defaultRPC(r)
		})
		c := &cli{ctx: ctx, dir: dir, caller: "codex", session: "default", sessionToken: strings.Repeat("a", 64), out: io.Discard, errOut: io.Discard}
		err := c.attachTerminal([]string{"host_a", "7"}, "", false, false, false, 10*time.Second)
		c.cancelPendingTerminalAttach()
		if err == nil || cancels != 1 {
			t.Fatalf("cancelled attach did not clean up: err=%v cancels=%d", err, cancels)
		}
	})
}

func TestCLIAttachFirstScreenFailureStillReportsGrantedControl(t *testing.T) {
	attaches := 0
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "terminals.attach":
			attaches++
			return protocol.TerminalAttachResult{Terminal: &protocol.TerminalView{ID: "attached", Number: 5, HostID: "host_a", State: "ready", InputOwner: "ai", InputLease: "bound-lease", WriteEpoch: 2}, GrantedMode: "control"}, nil
		case "terminals.read":
			return nil, protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "fixture model not ready")
		}
		return defaultRPC(r)
	})
	var out, diagnostic bytes.Buffer
	code := Run([]string{"--data-dir", dir, "--json", "term", "attach", "host_a", "5"}, strings.NewReader(""), &out, &diagnostic)
	var result struct {
		Terminal protocol.TerminalView `json:"terminal"`
		Mode     string                `json:"granted_mode"`
		Error    *protocol.Error       `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err, out.String())
	}
	if strings.Contains(out.String()+diagnostic.String(), "bound-lease") || strings.Contains(diagnostic.String(), "wait_for=terminal_approval") {
		t.Fatal("exposed a lease or announced non-pending approval")
	}
	if code == 0 || attaches != 1 || result.Terminal.ID != "attached" || result.Mode != "control" || result.Error == nil || result.Error.Code != "REDACTION_MODEL_UNAVAILABLE" || !strings.Contains(result.Error.Message, "initial screen read failed") {
		t.Fatal("lost successful grant on failed screen", code, attaches, out.String())
	}
	saved, err := (&cli{dir: dir, session: "default"}).loadSession()
	if err != nil || saved.Terminal != "attached" || saved.InputLease != "bound-lease" {
		t.Fatal("failed screen lost reusable session", saved, err)
	}
}

func TestCLICancelAfterApprovalReportsAndRetainsOriginalGrant(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	polls, cancels := 0, 0
	view := protocol.TerminalView{ID: "won-race", HostID: "host_a", Number: 9, InputOwner: "ai", InputLease: "original-lease", WriteEpoch: 2, State: "ready"}
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "terminals.attach":
			polls++
			if polls > 1 {
				cancel()
			}
			return protocol.TerminalAttachResult{Request: &protocol.TerminalAttachRequestItem{RequestID: "race", State: "pending"}, ResumeToken: "private-resume"}, nil
		case "terminals.cancel_attach":
			cancels++
			return protocol.TerminalAttachResult{Request: &protocol.TerminalAttachRequestItem{RequestID: "race", State: "approved"}, Terminal: &view, GrantedMode: "control"}, nil
		}
		return defaultRPC(r)
	})
	c := &cli{ctx: ctx, dir: dir, session: "conversation", caller: "codex", sessionToken: strings.Repeat("a", 64), out: io.Discard, errOut: io.Discard}
	err := c.attachTerminal([]string{"host_a", "9"}, "", false, false, false, time.Minute)
	var failure *protocol.Error
	if !errors.As(err, &failure) || failure.Code != "TERMINAL_ATTACH_ALREADY_GRANTED" || cancels != 1 || c.attachOutcome == nil || c.attachOutcome.Terminal.ID != view.ID || c.terminalAttachRequest != nil {
		t.Fatal("cancel misreported completed approval", err, cancels)
	}
	saved, err := c.loadSession()
	if err != nil || saved.Terminal != view.ID || saved.InputLease != view.InputLease {
		t.Fatal("cancel discarded approved session", saved, err)
	}
}

func TestConnectionWaitOnlyReportsRealBlocks(t *testing.T) {
	for _, mode := range []string{"automatic", "authentication", "approval", "batch"} {
		t.Run(mode, func(t *testing.T) {
			polls, writes := 0, 0
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "connections.list":
					return protocol.Page[protocol.Connection]{}, nil
				case "connections.ensure":
					polls++
					v := protocol.ConnectRequestResult{Request: protocol.ConnectRequestItem{RequestID: "creq", State: "approved_auto"}, ResumeToken: "hidden-token"}
					conn := &protocol.Connection{HostID: "host_a", ID: "conn_a", State: "ready"}
					v.Connection = conn
					if polls <= 2 {
						switch mode {
						case "automatic":
							conn.State = "connecting"
						case "authentication":
							conn.State = "awaiting_user_action"
						default:
							v.Request.State = "pending"
							v.Connection = nil
						}
					}
					return v, nil
				case "jobs.start":
					writes++
					return protocol.Job{ID: "j", HostID: "host_a", State: "running"}, nil
				}
				return defaultRPC(r)
			})
			args := []string{"run", "host_a", "true", "--async", "--json"}
			if mode == "batch" {
				args = []string{"inspect", "host_a", "disk", "--async", "--json"}
			}
			out, meta := invoke(t, dir, "", 0, args...)
			if !json.Valid([]byte(out)) || strings.Contains(out+meta, "hidden-token") || writes != 1 || polls != 3 {
				t.Fatal(out, meta)
			}
			switch mode {
			case "automatic":
				if strings.Contains(meta, "manual action required") || strings.Contains(meta, "wait_for=") {
					t.Fatal(meta)
				}
			case "authentication":
				if strings.Count(meta, "wait_for=connection_auth") != 1 || strings.Contains(meta, "connection_approval") {
					t.Fatal(meta)
				}
			default:
				if strings.Count(meta, "wait_for=connection_approval") != 1 || strings.Contains(meta, "connection_auth") {
					t.Fatal(meta)
				}
			}
		})
	}
}
