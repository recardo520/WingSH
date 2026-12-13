package core

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/sshconn"
	"wingsh/internal/store"
)

func restoreConnection(t *testing.T, c *Core, h protocol.Host) string {
	t.Helper()
	id := protocol.ID("conn")
	c.mu.Lock()
	c.connectionState.connections[id] = &liveConnection{view: protocol.Connection{ID: id, HostID: h.ID, State: "ready"}, conn: &sshconn.Connection{Host: h, Home: "/tmp", User: "tester", Platform: "linux/amd64"}, cancel: func() {}}
	c.mu.Unlock()
	t.Cleanup(func() { c.mu.Lock(); delete(c.connectionState.connections, id); c.mu.Unlock() })
	return id
}

func TestLiteralAliasPrefixAdmissionAndTerminalInput(t *testing.T) {
	for _, mode := range []string{"off", "rules"} {
		t.Run(mode, func(t *testing.T) {
			c := securityCore(t)
			h := managedHost(t, c)
			cfg := store.DefaultPrivacy()
			cfg.Mode = mode
			if _, err := c.SaveAppPrivacy(cfg); err != nil {
				t.Fatal(err)
			}
			script := `printf '%s\n' 'sx-'`
			j, err := c.Start(protocol.StartParams{ConnectionID: restoreConnection(t, c, h), IdempotencyKey: "literal-prefix", Script: script, Env: map[string]string{"PREFIX": redact.AliasPrefix}}, "test")
			if err != nil {
				t.Fatal("literal diagnostic script rejected", err)
			}
			details, err := c.Details(j.ID)
			if err != nil || details.Script != script || details.RestoredAliases != 0 {
				t.Fatal("literal script was restored or changed", details, err)
			}
			if _, err = c.Cancel(j.ID, false); err != nil {
				t.Fatal(err)
			}
			term, host := attachTestTerminal(t, c, "auto", false)
			token := strings.Repeat("l", 64)
			attached, err := c.TerminalAttach(t.Context(), protocol.TerminalAttachParams{ID: term.view.ID, Mode: "control", Caller: "test", SessionID: "literal", SessionToken: token})
			if err != nil || attached.Terminal == nil {
				t.Fatal(err)
			}
			p := protocol.TerminalParams{ID: term.view.ID, SessionToken: token, Caller: "test", InputLease: attached.Terminal.InputLease, WriteEpoch: attached.Terminal.WriteEpoch, Data: []byte(script + "\n")}
			if _, err := c.TerminalRead(t.Context(), p, false); err != nil {
				t.Fatal(err)
			}
			written, err := c.TerminalInput(p, false)
			if err != nil || written.BufferedBytes != 0 || term.stdin.(*privacyInput).String() != script+"\n" {
				t.Fatal("literal terminal command was blocked or buffered", written, err)
			}
			if mode == "rules" {
				alias := c.snapshotPrivacy(host.ID).engine.Text("PASSWORD=FixtureLiteralPassword72")
				alias = strings.TrimPrefix(alias, "PASSWORD=")
				p.Data = []byte(redact.AliasPrefix)
				written, err = c.TerminalInput(p, false)
				if err != nil || written.BufferedBytes != len(redact.AliasPrefix) || written.WrittenBytes != 0 {
					t.Fatal("partial alias prefix reached PTY", written, err)
				}
				p.Data = []byte(strings.TrimPrefix(alias, redact.AliasPrefix) + "\n")
				if _, err = c.TerminalInput(p, false); err != nil {
					t.Fatal("split alias no longer restores", err)
				}
				if term.stdin.(*privacyInput).String() != script+"\nFixtureLiteralPassword72\n" {
					t.Fatal("split input changed literal or restored bytes")
				}
			}
		})
	}
}
func TestRestoreAdmissionFreezesExecutionAndEncryptsCwd(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	config := c.snapshotPrivacy(h.ID)
	alias := config.engine.Text("fixture-private-term")
	p := protocol.StartParams{ConnectionID: restoreConnection(t, c, h), IdempotencyKey: "restore-admission", Script: "printf '%s' " + alias, Cwd: "/tmp/" + alias, Env: map[string]string{"VALUE": alias}}
	j, err := c.Start(p, "test")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(j.Cwd, "fixture-private-term") || j.State != "pending_approval" {
		t.Fatal("public cwd leaked", j)
	}
	detail, err := c.Details(j.ID)
	if err != nil || detail.RestoredAliases != 3 || detail.Execution.Cwd != "/tmp/fixture-private-term" || !strings.Contains(detail.Script, "fixture-private-term") {
		t.Fatal("GUI lost real execution", detail, err)
	}
	stored, err := c.db.Job(j.ID)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(stored)
	if strings.Contains(string(body), "fixture-private-term") {
		t.Fatal("plaintext jobs.body leaked")
	}
	record, err := c.db.ExecutionRecord(j.ID)
	if err != nil || record.Execution.Cwd != detail.Execution.Cwd || record.Execution.Digest != j.ExecutionDigest {
		t.Fatal("frozen audit lost", record, err)
	}
	if !strings.Contains(strings.Join(detail.Execution.Env, "\n"), "VALUE=fixture-private-term") || len(record.Execution.Env) != 0 {
		t.Fatal("environment must remain in active memory only")
	}
	// Retained encrypted records and tombstones both preserve original-key
	// behavior independently of the in-memory reverse map.
	if _, err = c.Cancel(j.ID, false); err != nil {
		t.Fatal(err)
	}
	finished, err := c.Details(j.ID)
	if err != nil || len(finished.Execution.Env) != 0 || finished.Script == "" {
		t.Fatal("finished details restored a cleared environment or lost audit script", err)
	}
	// Forget all mappings and disable privacy; same-key replay must never restore
	// or resubmit the original request, including after loss of the connection.
	c.privacyState.privacyMapper = &redact.Mapper{}
	if _, err = c.SaveAppPrivacy(store.DefaultPrivacy()); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	delete(c.connectionState.connections, p.ConnectionID)
	c.mu.Unlock()
	again, err := c.Start(p, "test")
	if err != nil || !again.Reused || again.ID != j.ID {
		t.Fatal("idempotency depended on mapper", again, err)
	}
	p.IdempotencyKey = "new-request"
	if _, err = c.Start(p, "test"); err == nil {
		t.Fatal("missing transport admitted request")
	}
	// Disk-only GUI lookup still decrypts the real cwd after the task leaves RAM.
	c.mu.Lock()
	delete(c.jobState.tasks, j.ID)
	c.mu.Unlock()
	recovered, err := c.Details(j.ID)
	if err != nil || recovered.Execution.Cwd != detail.Execution.Cwd || recovered.RestoredAliases != 3 || len(recovered.Execution.Env) != 0 {
		t.Fatal("historical details lost", recovered, err)
	}
	if err = c.ChangeHistory(j.ID, false, true); err != nil {
		t.Fatal(err)
	}
	p.IdempotencyKey = "restore-admission"
	if _, err = c.Start(p, "test"); err == nil || asError(err).Code != "JOB_PURGED" {
		t.Fatal("purged alias task replayed", err)
	}
}
func TestRestoreRejectsUnprotectedTargetAndOtherSecretSource(t *testing.T) {
	c := securityCore(t)
	a := managedHost(t, c)
	b := managedHost(t, c)
	enablePrivacy(t, c, a, false)
	secret := c.snapshotPrivacy(a.ID).engine.Text("fixture-private-term")
	conn := restoreConnection(t, c, b)
	submit := func(script, cwd string) error {
		_, err := c.Start(protocol.StartParams{ConnectionID: conn, IdempotencyKey: protocol.ID("key"), Script: script, Cwd: cwd}, "test")
		return err
	}
	if err := submit("true", "/tmp/"+secret); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("unprotected target oracle", err)
	}
	config := store.DefaultPrivacy()
	config.Mode = "rules"
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	if err := submit("echo "+secret, ""); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("cross-host credential injection", err)
	}
	ip := c.snapshotPrivacy(a.ID).engine.Text("10.22.33.44")
	if err := submit("echo "+ip, ""); err != nil {
		t.Fatal("network reference rejected", err)
	}
}

func TestRestoreWholeCwdValidatesRealPathAndRetainsIdempotency(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	engine := c.snapshotPrivacy(h.ID).engine
	p := protocol.StartParams{ConnectionID: restoreConnection(t, c, h), IdempotencyKey: "whole-cwd", Script: "pwd"}
	for i, raw := range []string{"/tmp/fictional directory", "relative/path", "/tmp/invalid\npath", "/tmp/invalid\x00path", strings.Repeat("/x", (64<<10)/2+1)} {
		p.IdempotencyKey = protocol.ID("cwd")
		p.Cwd = engine.Replace(raw, []redact.Span{{Start: 0, End: len(raw), Kind: "CUSTOM"}})
		if p.Cwd == redact.AliasCapacity {
			t.Fatal("fixture exceeded mapper budget before testing cwd validation", i)
		}
		j, err := c.Start(p, "test")
		if i != 0 {
			if err == nil {
				t.Fatalf("invalid restored cwd accepted: index=%d", i)
			}
			if _, err := c.db.ByKey(p.IdempotencyKey); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("invalid cwd persisted a job", err)
			}
			continue
		}
		if err != nil || j.Cwd != p.Cwd || j.State != "pending_approval" {
			t.Fatal("whole cwd alias rejected or exposed", j, err)
		}
		detail, err := c.Details(j.ID)
		if err != nil || detail.Execution.Cwd != raw {
			t.Fatal("approval did not contain real cwd", detail, err)
		}
		// A replay must resolve its original request before consulting a mapper
		// that may have been lost on process restart.
		mapper := c.privacyState.privacyMapper
		c.privacyState.privacyMapper = &redact.Mapper{}
		again, err := c.Start(p, "test")
		c.privacyState.privacyMapper = mapper
		if err != nil || !again.Reused || again.ID != j.ID {
			t.Fatal("whole cwd replay depended on mapper", again, err)
		}
	}
}

func TestRestoreShellRejectsBeforeTaskOrTerminalWrite(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	config := store.DefaultPrivacy()
	config.Mode = "rules"
	payload := "$(printf fixture-extra-command)"
	config.CustomTerms = []string{payload}
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	alias := c.snapshotPrivacy(h.ID).engine.Text(payload)
	conn := restoreConnection(t, c, h)
	p := protocol.StartParams{ConnectionID: conn, IdempotencyKey: "unsafe-script", Script: `printf '%s' "` + alias + `"`}
	if _, err := c.Start(p, "test"); err == nil || asError(err).Code != "REDACTION_ALIAS_UNSAFE_CONTEXT" {
		t.Fatal("executable reference admitted", err)
	}
	if _, err := c.db.ByKey(p.IdempotencyKey); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("rejected request persisted a task", err)
	}
	p.IdempotencyKey = "safe-data"
	p.Script, p.Env = `printf '%s' "$VALUE"`, map[string]string{"VALUE": alias}
	j, err := c.Start(p, "test")
	if err != nil {
		t.Fatal(err)
	}
	detail, err := c.Details(j.ID)
	if err != nil || detail.Script != p.Script {
		t.Fatal("data channel changed script", detail, err)
	}
	found := false
	for _, entry := range detail.Execution.Env {
		if entry == "VALUE="+payload {
			found = true
		}
	}
	if !found {
		t.Fatal("data channel lost literal value", detail.Execution.Env)
	}

	h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	sink := &privacyInput{}
	term := &liveTerminal{view: protocol.TerminalView{ID: "unsafe-shell-term", HostID: h.ID, InputOwner: "ai", InputLease: "fixture-lease", State: "ready"}, stdin: sink, cancel: func() {}}
	c.mu.Lock()
	if c.terminalState.terminals == nil {
		c.terminalState.terminals = make(map[string]*liveTerminal)
	}
	c.terminalState.terminals[term.view.ID] = term
	c.mu.Unlock()
	send := func(data string) error {
		_, err := c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, InputLease: "fixture-lease", Data: []byte(data)}, false)
		return err
	}
	for _, split := range []int{0, 15} {
		if split > 0 {
			if err := send(alias[:split]); err != nil {
				t.Fatal(err)
			}
		}
		if err := send(alias[split:] + "\n"); err == nil || asError(err).Code != "REDACTION_ALIAS_UNSAFE_CONTEXT" {
			t.Fatal("unsafe terminal value admitted", split, err)
		}
		if sink.Len() != 0 || term.inputTail != "" || term.view.InputLease != "fixture-lease" || term.view.State != "ready" {
			t.Fatal("rejected write changed terminal", sink.String(), term.view)
		}
	}
	if err := send("printf safe\n"); err != nil || sink.String() != "printf safe\n" {
		t.Fatal("rejected write broke ordinary input", sink.String(), err)
	}
}
func TestTerminalRestorePartialControlKeysAndRevocation(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "terminal", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	enablePrivacy(t, c, h, false)
	alias := c.snapshotPrivacy(h.ID).engine.Text("10.22.33.44")
	sink := &privacyInput{}
	term := &liveTerminal{view: protocol.TerminalView{ID: "restore-term", HostID: h.ID, InputOwner: "ai", InputLease: "lease", State: "ready"}, stdin: sink, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{term.view.ID: term}
	c.mu.Unlock()
	send := func(s string) (protocol.TerminalWriteResult, error) {
		return c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte(s)}, false)
	}
	r, err := send("curl http://" + alias[:15])
	if err != nil || r.Status != "partial_buffered" || r.WrittenBytes != len("curl http://") || sink.String() != "curl http://" {
		t.Fatal(r, err)
	}
	r, err = send(alias[15:] + "\n")
	if err != nil || r.BufferedBytes != 0 || sink.String() != "curl http://10.22.33.44\n" {
		t.Fatal(r, err, sink.String())
	}
	r, err = send(alias[:15])
	if err != nil || r.Status != "buffered" || r.WrittenBytes != 0 {
		t.Fatal(r, err)
	}
	r, err = send("\x03")
	if err != nil || r.DiscardedBytes == 0 || term.inputTail != "" || !strings.HasSuffix(sink.String(), "\x03") {
		t.Fatal("ctrl-c blocked", r, err)
	}
	_, _ = send(alias[:15])
	if _, err = send("!invalid"); err == nil || term.inputTail != "" {
		t.Fatal("invalid tail stuck", err)
	}
	if _, err = send("ls\n"); err != nil {
		t.Fatal("recovery failed", err)
	}
	_, _ = send(alias[:15])
	if _, err = c.TerminalRevokeAI(term.view.ID); err != nil || term.inputTail != "" {
		t.Fatal("takeover retained pending input", err)
	}
	before := sink.Len()
	if _, err = send(alias); err == nil || asError(err).Code != "INPUT_OWNER_MISMATCH" || sink.Len() != before {
		t.Fatal("revoked writer sent input", err)
	}
}
