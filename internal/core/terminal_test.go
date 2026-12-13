package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/store"
	vtmodel "wingsh/internal/terminal"
)

type blockedTerminalInput struct {
	started chan struct{}
	release chan struct{}
}

func (w *blockedTerminalInput) Write(p []byte) (int, error) {
	close(w.started)
	<-w.release
	return len(p), nil
}
func (w *blockedTerminalInput) Close() error { return nil }

func TestTerminalNumbersReuseRemovedTabsWithinEachHost(t *testing.T) {
	c := &Core{changed: make(chan struct{})}
	c.terminalState.terminals = map[string]*liveTerminal{}
	add := func(id, host, state string) int {
		c.mu.Lock()
		defer c.mu.Unlock()
		number := c.terminalState.nextNumber(host)
		c.terminalState.terminals[id] = &liveTerminal{view: protocol.TerminalView{ID: id, HostID: host, Number: number, State: state}}
		return number
	}
	if add("a1", "a", "ready") != 1 || add("a2", "a", "closing") != 2 || add("a3", "a", "closed") != 3 || add("b1", "b", "ready") != 1 {
		t.Fatal("numbers must start at 1 within each host and include retained tabs")
	}
	if err := c.TerminalForget("a1"); err == nil {
		t.Fatal("a live terminal released its number")
	}
	if got := add("a4", "a", "opening"); got != 4 {
		t.Fatalf("retained closed tab lost its number: %d", got)
	}
	if err := c.TerminalForget("a3"); err != nil {
		t.Fatal(err)
	}
	if got := add("a5", "a", "ready"); got != 3 {
		t.Fatalf("removed tab number not reused: %d", got)
	}
	c.mu.Lock()
	_, err := c.resolveTerminalForAttachLocked(protocol.TerminalAttachParams{ID: "a3", HostID: "a", Number: 3}, nil)
	c.mu.Unlock()
	if err == nil || asError(err).Code != "NOT_FOUND" {
		t.Fatal("old terminal ID resolved to a replacement with the same number", err)
	}
	if c.terminalState.terminals["a4"].view.Number != 4 {
		t.Fatal("reusing a number renumbered an existing terminal")
	}
	for id, terminal := range c.terminalState.terminals {
		if terminal.view.HostID == "a" {
			terminal.view.State = "closed"
			if err := c.TerminalForget(id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got := add("a6", "a", "ready"); got != 1 {
		t.Fatalf("empty host did not restart at 1: %d", got)
	}
	if got := add("b2", "b", "ready"); got != 2 {
		t.Fatalf("another host's numbering changed: %d", got)
	}
}

func TestTerminalNetworkWriteDoesNotHoldGlobalPrivacyLock(t *testing.T) {
	for _, gui := range []bool{false, true} {
		t.Run(map[bool]string{false: "ai", true: "human"}[gui], func(t *testing.T) {
			c := securityCore(t)
			h, err := c.SaveHost(HostInput{Name: "slow", Address: "localhost", User: "tester", Policy: "auto"})
			if err != nil {
				t.Fatal(err)
			}
			other := managedHost(t, c)
			conn := restoreConnection(t, c, other)
			blocked := &blockedTerminalInput{started: make(chan struct{}), release: make(chan struct{})}
			owner := "ai"
			if gui {
				owner = "human"
			}
			fast := &privacyInput{}
			c.mu.Lock()
			c.terminalState.terminals = map[string]*liveTerminal{
				"slow": {view: protocol.TerminalView{ID: "slow", HostID: h.ID, State: "ready", InputOwner: owner, InputLease: "lease"}, stdin: blocked, cancel: func() {}},
				"fast": {view: protocol.TerminalView{ID: "fast", HostID: other.ID, State: "ready", InputOwner: "human"}, stdin: fast, cancel: func() {}},
			}
			c.mu.Unlock()
			done := make(chan error, 1)
			defer func() {
				close(blocked.release)
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(3 * time.Second):
					t.Error("simulated network write did not finish")
				}
			}()
			go func() {
				_, err := c.TerminalInput(protocol.TerminalParams{ID: "slow", InputLease: "lease", Data: []byte("x")}, gui)
				done <- err
			}()
			select {
			case <-blocked.started:
			case <-time.After(time.Second):
				t.Fatal("write did not reach the simulated network")
			}
			check := func(name string, action func() error) {
				t.Helper()
				result := make(chan error, 1)
				go func() { result <- action() }()
				select {
				case err := <-result:
					if err != nil {
						t.Fatal(name, err)
					}
				case <-time.After(time.Second):
					t.Fatal(name, "blocked behind another host's network write")
				}
			}
			check("privacy save", func() error { _, err := c.SaveAppPrivacy(store.DefaultPrivacy()); return err })
			check("job submission", func() error {
				_, err := c.Start(protocol.StartParams{ConnectionID: conn, Script: "true", IdempotencyKey: "unrelated-write"}, "test")
				return err
			})
			// A human keystroke must also bypass a held privacy configuration lock.
			c.privacyState.privacyWrite.Lock()
			func() {
				defer c.privacyState.privacyWrite.Unlock()
				check("human input", func() error { return c.TerminalWrite(protocol.TerminalParams{ID: "fast", Data: []byte("y")}, true) })
			}()
			select {
			case err := <-done:
				t.Fatal("slow write completed before release", err)
			default:
			}
		})
	}
}

func TestTerminalReadRevocationWakesWaiter(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := vtmodel.New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{"t": {view: protocol.TerminalView{ID: "t", HostID: h.ID, State: "ready", InputOwner: "human", ReadAllowed: true}, model: m, cancel: func() {}}}
	c.mu.Unlock()
	if count := c.ActiveCount(); count != 1 {
		t.Fatalf("exit confirmation ignores open terminal: %d", count)
	}
	done := make(chan error, 1)
	go func() {
		_, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: "t", Format: "raw", Wait: true, TimeoutMS: 120000}, false)
		done <- err
	}()
	if _, err = c.TerminalRevokeAI("t"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || asError(err).Code != "PERMISSION_DENIED" {
			t.Fatalf("revoke: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("read retained revoked subscription")
	}
	if p, err := c.TerminalList(protocol.ListParams{}, false); err != nil || len(p.Items) != 1 || p.Items[0].ReadAllowed || p.Items[0].InputLease != "" || p.Items[0].AttachPolicy != "locked" {
		t.Fatalf("list exposed revoked terminal permissions: %+v %v", p, err)
	}
	if _, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: "t", Format: "screen"}, false); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatalf("revoked terminal still readable: %v", err)
	}
}
func TestAuthenticationChallengeIsGUIOnlyAndSingleUse(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	c.mu.Lock()
	lc := &liveConnection{view: protocol.Connection{ID: "conn", HostID: h.ID, State: "connecting"}, cancel: cancel}
	c.connectionState.connections["conn"] = lc
	options := c.authenticationOptions(ctx, lc, h, c.hostState.passwords[h.ID], nil)
	c.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		answers, err := options.Challenge("tester", "code", []string{"OTP"}, []bool{false})
		if err == nil && (len(answers) != 1 || answers[0] != "123456") {
			err = protocol.Fail("INVALID_ARGUMENT", "wrong answer")
		}
		done <- err
	}()
	var challenge string
	for {
		c.mu.Lock()
		if lc.challenge != nil {
			challenge = lc.challenge.view.ID
		}
		changed := c.changed
		c.mu.Unlock()
		if challenge != "" {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("challenge timeout")
		}
	}
	if err = c.AnswerAuthentication("conn", challenge, []string{"123456"}); err != nil {
		t.Fatal(err)
	}
	if err = c.AnswerAuthentication("conn", challenge, []string{"123456"}); err == nil {
		t.Fatal("replayed answer accepted")
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"AnswerAuthentication", "ConfigureSSH", "TerminalAccess", "ExpandTerminalConnection"} {
		r := c.RPC(ctx, protocol.Request{ProtocolVersion: protocol.Version, RequestID: protocol.ID("req"), Caller: "gui", Method: method, Params: []byte("{}")})
		if r.OK {
			t.Fatalf("management exposed over AI IPC: %s", method)
		}
	}
}

func TestTerminalIdleIgnoresUnrelatedCoreSignals(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := vtmodel.New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if err := m.Append([]byte("already quiet")); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{"t": {view: protocol.TerminalView{ID: "t", HostID: h.ID, State: "ready", InputOwner: "ai"}, model: m, cancel: func() {}}}
	c.mu.Unlock()
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				c.mu.Lock()
				c.signal()
				c.mu.Unlock()
			}
		}
	}()
	defer func() { close(stop); <-stopped }()
	start := time.Now()
	r, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: "t", Format: "raw", Wait: true, IdleMS: 100, TimeoutMS: 1000}, false)
	if err != nil || r.WaitTimedOut || r.Raw == nil || len(r.Raw.Events) != 1 || time.Since(start) >= 750*time.Millisecond {
		t.Fatalf("unrelated broadcasts extended idle: elapsed=%s read=%+v error=%v", time.Since(start), r, err)
	}
}

func TestTerminalOwnershipErrorIsDistinctFromPolicyDenial(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{"t": {view: protocol.TerminalView{ID: "t", HostID: h.ID, State: "ready", InputOwner: "ai", InputLease: "current"}, cancel: func() {}}}
	c.mu.Unlock()
	for _, gui := range []bool{false, true} {
		err := c.TerminalWrite(protocol.TerminalParams{ID: "t", InputLease: "old", Data: []byte("x")}, gui)
		if err == nil || asError(err).Code != "INPUT_OWNER_MISMATCH" {
			t.Fatalf("gui=%v ownership error: %v", gui, err)
		}
	}
	if _, err := c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "confirm"}); err != nil {
		t.Fatal(err)
	}
	err = c.TerminalWrite(protocol.TerminalParams{ID: "t", Data: []byte("x")}, false)
	if err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatalf("policy denial error: %v", err)
	}
}

func screenFixture(t *testing.T) (*Core, *vtmodel.Model) {
	t.Helper()
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "screen fixture", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := vtmodel.New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{"screen": {view: protocol.TerminalView{ID: "screen", HostID: h.ID, State: "ready", InputOwner: "ai", ReadAllowed: true}, model: m, cancel: func() {}}}
	c.mu.Unlock()
	return c, m
}
func TestScreenWaitUsesLatestScreenBeyondRawPage(t *testing.T) {
	c, m := screenFixture(t)
	// More than a raw page and a full ring; screen waits must not depend on
	// raw cursor zero or stop early when the raw page reaches its size limit.
	if err := m.Append([]byte(strings.Repeat("x", (4<<20)+1) + "\r\nlatest")); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	snap, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: "screen", Format: "screen", Wait: true, IdleMS: 80, TimeoutMS: 1000}, false)
	if err != nil || snap.Screen == nil || snap.WaitTimedOut || !strings.Contains(strings.Join(snap.Screen.Lines, "\n"), "latest") || time.Since(start) < 70*time.Millisecond || time.Since(start) > 800*time.Millisecond {
		t.Fatalf("screen wait: elapsed=%s result=%+v error=%v", time.Since(start), snap, err)
	}
}
func TestScreenWaitCollectsBurstsAndReturnsFreshSnapshot(t *testing.T) {
	c, m := screenFixture(t)
	done := make(chan error, 1)
	go func() {
		time.Sleep(20 * time.Millisecond)
		if err := m.Append([]byte("first\r\n")); err != nil {
			done <- err
			return
		}
		time.Sleep(40 * time.Millisecond)
		done <- m.Append([]byte("second"))
	}()
	start := time.Now()
	snap, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: "screen", Format: "screen", Wait: true, IdleMS: 100, TimeoutMS: 1000}, false)
	if appendErr := <-done; appendErr != nil {
		t.Fatal(appendErr)
	}
	if err != nil || snap.Screen == nil || snap.WaitTimedOut || !strings.Contains(strings.Join(snap.Screen.Lines, "\n"), "second") || time.Since(start) < 140*time.Millisecond {
		t.Fatalf("burst: elapsed=%s result=%+v error=%v", time.Since(start), snap, err)
	}
}
func TestScreenWaitTimeoutRevocationAndValidation(t *testing.T) {
	t.Run("wait for change timeout", func(t *testing.T) {
		c, _ := screenFixture(t)
		snap, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: "screen", Format: "screen", Wait: true, TimeoutMS: 20}, false)
		if err != nil || !snap.WaitTimedOut || snap.Screen == nil {
			t.Fatalf("%+v %v", snap, err)
		}
	})
	t.Run("revocation", func(t *testing.T) {
		c, _ := screenFixture(t)
		done := make(chan error, 1)
		go func() {
			_, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: "screen", Format: "screen", Wait: true, TimeoutMS: 120000}, false)
			done <- err
		}()
		if _, err := c.TerminalRevokeAI("screen"); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err == nil || asError(err).Code != "PERMISSION_DENIED" {
				t.Fatalf("revocation: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("screen read retained revoked access")
		}
	})
	t.Run("reject raw cursor", func(t *testing.T) {
		c, _ := screenFixture(t)
		if _, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: "screen", Format: "screen", After: 1}, false); err == nil || asError(err).Code != "INVALID_ARGUMENT" {
			t.Fatal(err)
		}
	})
}
