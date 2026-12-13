package core

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wingsh/internal/privacymodel"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
	vtmodel "wingsh/internal/terminal"
)

func enablePrivacy(t *testing.T, c *Core, h protocol.Host, model bool) redact.Config {
	t.Helper()
	p := redact.DefaultConfig()
	p.Mode = "rules"
	if model {
		p.Mode = "rules+model"
	}
	p.HideHostMeta = true
	p.CustomTerms = []string{"fixture-private-term"}
	got, err := c.SaveAppPrivacy(store.AppPrivacy{Config: p, Scope: "selected", HostIDs: []string{h.ID}})
	if err != nil {
		t.Fatal(err)
	}
	return got.Config
}
func privateTask(t *testing.T, c *Core, h protocol.Host) *task {
	t.Helper()
	j := protocol.Job{ID: protocol.ID("job"), HostID: h.ID, IdempotencyKey: protocol.ID("idem"), State: "running", CreatedAt: time.Now()}
	if _, _, err := c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
		t.Fatal(err)
	}
	worker := &task{job: j, host: h, cancel: make(chan struct{}, 1)}
	c.mu.Lock()
	c.jobState.tasks[j.ID] = worker
	c.mu.Unlock()
	return worker
}
func outputText(p protocol.OutputPage) string {
	var s strings.Builder
	for _, ev := range p.Events {
		if len(ev.Data) > 0 {
			panic("raw data leaked")
		}
		s.WriteString(ev.Text)
	}
	return s.String()
}
func rpcPrivacy(c *Core, method string, p any) protocol.Response {
	b, _ := json.Marshal(p)
	return projectRPC(c, protocol.Request{ProtocolVersion: protocol.Version, RequestID: protocol.ID("req"), Caller: "privacy-test", Method: method, Params: b})
}

func TestHostListProtectsStructuredAddressWithNetworkOnly(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "network-fixture", Address: "app.run", User: "root", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	config := store.DefaultPrivacy()
	config.Mode, config.Network, config.HideHostMeta = "rules", true, false
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	response := rpcPrivacy(c, "hosts.list", protocol.ListParams{})
	if !response.OK {
		t.Fatal(response.Error)
	}
	page := response.Data.(protocol.Page[protocol.Host])
	if len(page.Items) != 1 || page.Items[0].Address == h.Address || page.Items[0].User != "root" {
		t.Fatal("host list leaked address or hid unrelated identity", page)
	}
	state := c.snapshotPrivacy(h.ID)
	restored, err := state.engine.Map.RestoreWithReport(page.Items[0].Address, h.ID, 4096, state.config, false)
	if err != nil || restored.Text != h.Address {
		t.Fatal("host address alias cannot be used", restored, err)
	}
	config.Network = false
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	response = rpcPrivacy(c, "hosts.list", protocol.ListParams{})
	if !response.OK || response.Data.(protocol.Page[protocol.Host]).Items[0].Address != h.Address {
		t.Fatal("network switch did not restore host list semantics", response)
	}
}

func TestPrivacyOutputStreamingCurrentPolicyAndGUI(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	worker := privateTask(t, c, h)
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Data: []byte("PASSWORD=fixture-"), Text: "PASSWORD=fixture-"})
	plain, err := c.Output(protocol.ListParams{ID: worker.job.ID}, true)
	if err != nil || plain.Events[0].Text != "PASSWORD=fixture-" {
		t.Fatal("GUI changed", plain, err)
	}
	enablePrivacy(t, c, h, false)
	p, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || len(p.Events) > 0 || p.NextAfter != 0 || p.DeliveredThrough != 0 {
		t.Fatal("pending tail published", p, err)
	}
	if _, err = c.Output(protocol.ListParams{ID: worker.job.ID, Raw: true}, false); err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("raw bypass", err)
	}
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Data: []byte("password\n"), Text: "password\n"})
	p, err = c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || !p.Redacted || p.NextAfter != 2 || p.DeliveredThrough != 2 || strings.Contains(outputText(p), "fixture") {
		t.Fatal("unsafe stream", p, err)
	}
	again, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || outputText(p) != outputText(again) {
		t.Fatal("inconsistent readers", err)
	}
	plain, err = c.Output(protocol.ListParams{ID: worker.job.ID, Raw: true}, true)
	if err != nil || !strings.Contains(plain.Events[0].Text, "fixture") || len(plain.Events[0].Data) == 0 {
		t.Fatal("shared output mutated", plain, err)
	}
	c.mu.Lock()
	worker.job.State = "succeeded"
	c.mu.Unlock()
	// All tasks on a host share aliases, including terminal/model revisions.
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Data: []byte("10.1.2.3\n"), Text: "10.1.2.3\n"})
	p, err = c.Output(protocol.ListParams{ID: worker.job.ID, After: 2}, false)
	if err != nil || !strings.Contains(outputText(p), redact.AliasPrefix+"ip4p-") {
		t.Fatal("host alias", p, err)
	}
}
func TestPrivacyContextLossAndRevisionRebuild(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	worker := privateTask(t, c, h)
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: "fixture-private-term\n", Data: []byte("fixture-private-term\n")})
	enablePrivacy(t, c, h, false)
	p, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || strings.Contains(outputText(p), "fixture-private-term") {
		t.Fatal(p, err)
	}
	c.outputState.bufferMu.Lock()
	worker.outputMu.Lock()
	c.outputState.dropOldestLocked(worker)
	worker.outputMu.Unlock()
	c.outputState.bufferMu.Unlock()
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: "next\n", Data: []byte("next\n")})
	if _, err = c.SaveHost(HostInput{ID: h.ID, Name: "renamed fixture", Address: h.Address, Port: h.Port, User: h.User, Policy: h.Policy, Production: h.Production}); err != nil {
		t.Fatal(err)
	}
	p, err = c.Output(protocol.ListParams{ID: worker.job.ID, After: 1}, false)
	if err != nil || outputText(p) != "next\n" {
		t.Fatal("valid cache continuity failed", p, err)
	}
	enablePrivacy(t, c, h, false)
	_, err = c.Output(protocol.ListParams{ID: worker.job.ID, After: 1}, false)
	if err == nil || asError(err).Code != "REDACTION_CONTEXT_LOST" {
		t.Fatal("rebuilt from fragment", err)
	}
}
func TestPrivacyTerminalANSIAndPlaceholderWrites(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	if _, err := c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "auto"}); err != nil {
		t.Fatal(err)
	}
	model, err := vtmodel.New(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.Close)
	if err = model.Append([]byte("TOKEN=fixture-private-credential")); err != nil {
		t.Fatal(err)
	}
	terminal := &liveTerminal{view: protocol.TerminalView{ID: "term_fixture", HostID: h.ID, State: "ready", InputOwner: "ai", InputLease: "fixture-lease", CreatedByAI: true, ReadAllowed: true}, model: model, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{terminal.view.ID: terminal}
	c.mu.Unlock()
	enablePrivacy(t, c, h, false)
	p, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: terminal.view.ID}, false)
	if err != nil || !p.Redacted || p.Screen.ANSI != "" || strings.Contains(strings.Join(p.Screen.Lines, ""), "fixture-private") {
		t.Fatal("screen leak", p, err)
	}
	gui, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: terminal.view.ID}, true)
	if err != nil || gui.Screen.ANSI == "" || !strings.Contains(strings.Join(gui.Screen.Lines, ""), "fixture-private") {
		t.Fatal("GUI screen changed", gui, err)
	}
	_, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: terminal.view.ID, Format: "raw"}, false)
	if err == nil || asError(err).Code != "PERMISSION_DENIED" {
		t.Fatal("terminal raw bypass", err)
	}
	terminal.inputPrivacyEpoch = c.privacyState.privacyEpoch
	terminal.inputTail = "echo <SEC"
	terminal.inputLease = "fixture-lease"
	err = c.TerminalWrite(protocol.TerminalParams{ID: terminal.view.ID, InputLease: "fixture-lease", Data: []byte("RET_1>")}, false)
	if err == nil || asError(err).Code != "INVALID_ARGUMENT" || terminal.inputTail != "" {
		t.Fatal("split placeholder sent", err)
	}
	for _, params := range []protocol.StartParams{{Script: "echo <IP_1>"}, {Script: "true", Cwd: "/<DOMAIN_1>"}, {Script: "true", Env: map[string]string{"VALUE": "<SECRET_1>"}}} {
		if _, err = c.Start(params, "privacy-test"); err == nil || asError(err).Code != "INVALID_ARGUMENT" {
			t.Fatal("job placeholder allowed", err)
		}
	}
}
func TestPrivacyRPCProjectionPostAuditErrorsAndModelControls(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	response := rpcPrivacy(c, "hosts.list", protocol.ListParams{})
	b, _ := json.Marshal(response)
	if !response.OK || !response.Redacted || strings.Contains(string(b), "fixture-private-term") {
		t.Fatal("host summary", string(b))
	}
	page := response.Data.(protocol.Page[protocol.Host])
	if len(page.Items) != 1 || page.Items[0].Address != "" || page.Items[0].Port != 0 || page.Items[0].User != "" || !page.Items[0].PrivacyEnabled {
		t.Fatal("host metadata exposed", page)
	}
	for _, method := range []string{"privacy.save", "privacy.get", "Privacy", "SavePrivacy", "AppPrivacy", "SaveAppPrivacy", "PrivacyModelStatus", "InstallPrivacyModel"} {
		r := rpcPrivacy(c, method, map[string]any{})
		if r.OK || r.Error.Code != "CAPABILITY_UNSUPPORTED" {
			t.Fatal("AI privacy admin exposed", method, r)
		}
	}
	worker := privateTask(t, c, h)
	enablePrivacy(t, c, h, true)
	r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: worker.job.ID})
	if r.OK || r.Error.Code != "REDACTION_MODEL_UNAVAILABLE" {
		t.Fatal("model failure open", r)
	}
	r = rpcPrivacy(c, "jobs.cancel", protocol.ListParams{ID: worker.job.ID})
	if !r.OK {
		t.Fatal("model blocked cancellation", r.Error)
	}
	db, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`CREATE TRIGGER privacy_audit_failure BEFORE INSERT ON activity BEGIN SELECT RAISE(ABORT,'fixture-private-term'); END`); err != nil {
		t.Fatal(err)
	}
	r = rpcPrivacy(c, "hosts.list", protocol.ListParams{})
	b, _ = json.Marshal(r)
	if r.OK || r.Error.Code != "STORAGE_UNAVAILABLE" || strings.Contains(string(b), "fixture-private-term") {
		t.Fatal("post-dispatch error leaked", string(b))
	}
}
func TestPrivacyConcurrentReadsAndConfigurationPreserveDigest(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	worker := privateTask(t, c, h)
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: "PASSWORD=fixture-password\n", Data: []byte("PASSWORD=fixture-password\n")})
	before, err := executionDigest(h, protocol.Execution{}, "true")
	if err != nil {
		t.Fatal(err)
	}
	enablePrivacy(t, c, h, false)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 8 {
				p, e := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
				if e != nil {
					// Repeated configuration changes may exhaust the bounded
					// projection attempts. Refusal is safe only with no output.
					if asError(e).Code != "REDACTION_CONFIG_CHANGED" || len(p.Events) != 0 {
						t.Errorf("unexpected concurrent read failure: %v", e)
						return
					}
					continue
				}
				if strings.Contains(outputText(p), "fixture-password") {
					t.Error("concurrent read released a credential")
					return
				}
			}
		}()
	}
	for range 8 {
		enablePrivacy(t, c, h, false)
	}
	wg.Wait()
	page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
	if err != nil || len(page.Events) == 0 || strings.Contains(outputText(page), "fixture-password") {
		t.Fatal("stable configuration did not resume protected reads", err)
	}
	if _, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "confirm"}); err != nil {
		t.Fatal(err)
	}
	privacy := c.AppPrivacy()
	if privacy.Mode != "rules" || len(privacy.CustomTerms) != 1 {
		t.Fatal("quick policy save cleared privacy", privacy, err)
	}
	c.mu.Lock()
	current := c.hostState.hosts[h.ID]
	c.mu.Unlock()
	after, err := executionDigest(current, protocol.Execution{}, "true")
	if err != nil || before != after {
		t.Fatal("privacy changed approval digest", before, after, err)
	}
}

type stalledPrivacyModel struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (m *stalledPrivacyModel) Version() string             { return "test-model-v1" }
func (m *stalledPrivacyModel) Check(context.Context) error { return nil }
func (m *stalledPrivacyModel) Status() privacymodel.Status {
	return privacymodel.Status{State: "ready"}
}
func (m *stalledPrivacyModel) StartInstall() (privacymodel.Status, error) { return m.Status(), nil }
func (m *stalledPrivacyModel) Close()                                     {}
func (m *stalledPrivacyModel) Detect(ctx context.Context, _ string) ([]redact.Span, error) {
	m.once.Do(func() { close(m.entered) })
	select {
	case <-m.release:
		return nil, nil
	case <-ctx.Done():
		return nil, modelUnavailable()
	}
}

func TestPrivacyModelDoesNotBlockControlsOrConfiguration(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	var err error
	h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	c.privacyState.privacyModel.Close()
	model := &stalledPrivacyModel{entered: make(chan struct{}), release: make(chan struct{})}
	c.privacyState.privacyModel = model
	defer close(model.release)
	enablePrivacy(t, c, h, true)
	worker := privateTask(t, c, h)
	c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: "phase-private-value\n"})
	c.mu.Lock()
	c.connectionState.connections["spare"] = &liveConnection{view: protocol.Connection{ID: "spare", HostID: h.ID, State: "ready"}, cancel: func() {}}
	if c.terminalState.terminals == nil {
		c.terminalState.terminals = map[string]*liveTerminal{}
	}
	c.terminalState.terminals["private-term"] = &liveTerminal{view: protocol.TerminalView{ID: "private-term", HostID: h.ID, State: "ready", InputOwner: "ai", CreatedByAI: true, ReadAllowed: true}, cancel: func() {}}
	c.mu.Unlock()
	type readResult struct {
		page protocol.OutputPage
		err  error
	}
	result := make(chan readResult, 1)
	go func() {
		page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
		result <- readResult{page, err}
	}()
	select {
	case <-model.entered:
	case <-time.After(time.Second):
		t.Fatal("model was not called")
	}
	// A pending writer on privacyMu must never hold up control RPC projections.
	changed := make(chan error, 1)
	go func() {
		p := redact.DefaultConfig()
		p.Mode = "rules"
		p.CustomTerms = []string{"phase-private-value"}
		_, err := c.SaveAppPrivacy(store.AppPrivacy{Config: p, Scope: "selected", HostIDs: []string{h.ID}})
		changed <- err
	}()
	select {
	case err = <-changed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("model blocked configuration commit")
	}
	for method, id := range map[string]string{"jobs.cancel": worker.job.ID, "connections.close": "spare", "terminals.close": "private-term"} {
		done := make(chan protocol.Response, 1)
		go func() { done <- rpcPrivacy(c, method, protocol.ListParams{ID: id}) }()
		select {
		case r := <-done:
			if !r.OK {
				t.Fatal(method, r.Error)
			}
		case <-time.After(time.Second):
			t.Fatal("model blocked control", method)
		}
	}
	// Complete the old inference only after the new policy is committed. Its old
	// output must be discarded and reprocessed using the new custom term.
	model.release <- struct{}{}
	select {
	case r := <-result:
		if r.err != nil || strings.Contains(outputText(r.page), "phase-private-value") {
			t.Fatal("stale policy escaped", r)
		}
	case <-time.After(time.Second):
		t.Fatal("reprojection did not finish")
	}
}

type privacyInput struct{ bytes.Buffer }

func (*privacyInput) Close() error { return nil }

func TestPrivacyInputGuardDisabledTagsAndCrossHostAliases(t *testing.T) {
	c := securityCore(t)
	h, err := c.SaveHost(HostInput{Name: "target", Address: "localhost", User: "tester", Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	sink := &privacyInput{}
	terminal := &liveTerminal{view: protocol.TerminalView{ID: "input-fixture", HostID: h.ID, State: "ready", InputOwner: "ai", InputLease: "lease", CreatedByAI: true, ReadAllowed: true}, stdin: sink, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{terminal.view.ID: terminal}
	c.mu.Unlock()
	write := func(text string) error {
		return c.TerminalWrite(protocol.TerminalParams{ID: terminal.view.ID, InputLease: "lease", Data: []byte(text)}, false)
	}
	start := func(text string) error {
		_, err := c.Start(protocol.StartParams{IdempotencyKey: protocol.ID("key"), Script: text, ConnectionID: "missing"}, "test")
		return err
	}
	for _, sample := range []string{"echo '<URL><ID><IP><DATE><ACCOUNT>'", "echo '<IP_1><REDACTED_IP>'"} {
		if err = write(sample); err != nil {
			t.Fatal("default off altered input", err)
		}
		if err = start(sample); err == nil || asError(err).Code != "CONNECTION_UNAVAILABLE" {
			t.Fatal("default off altered script validation", err)
		}
	}
	source, err := c.SaveHost(HostInput{Name: "source", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	enablePrivacy(t, c, source, false)
	terminal.inputTail = ""
	if err = write("echo '<URL><ID><IP><DATE>'"); err != nil {
		t.Fatal("generic tags rejected with privacy enabled", err)
	}
	if err = start("echo '<URL><ID><IP><DATE>'"); err == nil || asError(err).Code != "CONNECTION_UNAVAILABLE" {
		t.Fatal("generic script tags rejected", err)
	}
	for _, alias := range []string{"<IP_1>", "<REDACTED_IP>", "<SECRET_1>"} {
		previous := sink.Len()
		if err = write(alias); err == nil || asError(err).Code != "INVALID_ARGUMENT" || sink.Len() != previous {
			t.Fatal("cross-host alias written", alias, err)
		}
		if err = start("echo '" + alias + "'"); err == nil || asError(err).Code != "CONNECTION_UNAVAILABLE" {
			t.Fatal("cross-host alias submitted", alias, err)
		}
	}
	if _, err = c.SaveAppPrivacy(store.DefaultPrivacy()); err != nil {
		t.Fatal(err)
	}
	terminal.inputTail = ""
	if err = write("echo '<IP_1>'"); err != nil {
		t.Fatal("all-off guard still active", err)
	}
}

func TestPrivacyTerminalReadHidesJumpMetadata(t *testing.T) {
	c := securityCore(t)
	hop, err := c.SaveHost(HostInput{Name: "hop", Address: "hop.fixture", User: "hop-user", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	hop = c.hostState.hosts[hop.ID]
	hop.Fingerprint = "fixture-hop-fingerprint"
	c.hostState.hosts[hop.ID] = hop
	c.mu.Unlock()
	h, err := c.SaveHost(HostInput{Name: "target", Address: "target.fixture", User: "tester", SSH: &protocol.SSHSettings{JumpHostID: hop.ID}, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	enablePrivacy(t, c, h, false)
	model, err := vtmodel.New(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.Close)
	terminal := &liveTerminal{view: protocol.TerminalView{ID: "hop-term", HostID: h.ID, State: "ready", ReadAllowed: true, InputOwner: "ai", Error: protocol.Fail("FIXTURE", hop.Address+" "+hop.Fingerprint)}, model: model, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{terminal.view.ID: terminal}
	c.mu.Unlock()
	for _, rpc := range []bool{false, true} {
		var result protocol.TerminalRead
		if rpc {
			r := rpcPrivacy(c, "terminals.read", protocol.TerminalParams{ID: terminal.view.ID})
			if !r.OK {
				t.Fatal(r.Error)
			}
			result = r.Data.(protocol.TerminalRead)
		} else {
			result, err = c.TerminalRead(context.Background(), protocol.TerminalParams{ID: terminal.view.ID}, false)
			if err != nil {
				t.Fatal(err)
			}
		}
		b, _ := json.Marshal(result)
		if strings.Contains(string(b), hop.Address) || strings.Contains(string(b), hop.Fingerprint) || result.Terminal.Error.Code != "FIXTURE" {
			t.Fatal("hop metadata exposed", string(b))
		}
	}
	original, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: terminal.view.ID}, true)
	if err != nil || !strings.Contains(original.Terminal.Error.Message, hop.Fingerprint) {
		t.Fatal("GUI error changed", original, err)
	}
}

type countedPrivacyModel struct {
	checks, calls int
	unhealthy     bool
}

func (*countedPrivacyModel) Version() string { return "counted-fixture" }
func (m *countedPrivacyModel) Check(context.Context) error {
	m.checks++
	if m.unhealthy {
		return modelUnavailable()
	}
	return nil
}
func (m *countedPrivacyModel) Detect(context.Context, string) ([]redact.Span, error) {
	m.calls++
	if m.unhealthy {
		return nil, modelUnavailable()
	}
	return []redact.Span{}, nil
}
func (*countedPrivacyModel) Status() privacymodel.Status                  { return privacymodel.Status{State: "ready"} }
func (m *countedPrivacyModel) StartInstall() (privacymodel.Status, error) { return m.Status(), nil }
func (*countedPrivacyModel) Close()                                       {}

func TestPrivacyModelCacheChecksHealthWithoutDuplicatePings(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.privacyState.privacyModel.Close()
	model := &countedPrivacyModel{}
	c.privacyState.privacyModel = model
	enablePrivacy(t, c, h, true)
	worker := privateTask(t, c, h)
	for i := 0; i < 300; i++ {
		c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: "normal diagnostic output\n"})
	}
	read := func(after uint64) protocol.Response {
		return rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: worker.job.ID, After: after})
	}
	r := read(250)
	if !r.OK || model.calls != 1 || model.checks != 0 {
		t.Fatal("fresh inference redundantly pinged", r.Error, model.calls, model.checks)
	}
	page := r.Data.(protocol.OutputPage)
	if page.NextAfter != 250 || page.DeliveredThrough > 128 || len(page.Events) != 0 {
		t.Fatal("undetected cursor acknowledged", page)
	}
	auditDB, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer auditDB.Close()
	var body []byte
	if err = auditDB.QueryRow("SELECT body FROM activity ORDER BY id DESC LIMIT 1").Scan(&body); err != nil {
		t.Fatal(err)
	}
	var activity protocol.Activity
	if err = json.Unmarshal(body, &activity); err != nil || activity.Method != "jobs.output" || activity.After != 250 || activity.DeliveredThrough != 0 {
		t.Fatal("audit acknowledged undetected output", activity, err)
	}
	for range 2 {
		if r = read(250); !r.OK {
			t.Fatal(r.Error)
		}
	}
	calls := model.calls
	if r = read(0); !r.OK || model.calls != calls || model.checks != 1 {
		t.Fatal("cache hit not checked once", r.Error, model.calls, model.checks)
	}
	model.unhealthy = true
	if r = read(0); r.OK || r.Error.Code != "REDACTION_MODEL_UNAVAILABLE" || r.Data != nil {
		t.Fatal("cached output escaped dead worker", r)
	}
}

func TestPrivacyScreenInferenceAvoidsPings(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.privacyState.privacyModel.Close()
	detector := &countedPrivacyModel{}
	c.privacyState.privacyModel = detector
	enablePrivacy(t, c, h, true)
	model, err := vtmodel.New(20, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.Close)
	terminal := &liveTerminal{view: protocol.TerminalView{ID: "counted-term", HostID: h.ID, State: "ready", ReadAllowed: true}, model: model, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{terminal.view.ID: terminal}
	c.mu.Unlock()
	r := rpcPrivacy(c, "terminals.read", protocol.TerminalParams{ID: terminal.view.ID})
	if !r.OK || detector.calls != 1 || detector.checks != 0 {
		t.Fatal("screen inference redundantly pinged", r.Error, detector.calls, detector.checks)
	}
}

func TestAppPrivacyScopesAndNewHosts(t *testing.T) {
	c := securityCore(t)
	dev := managedHost(t, c)
	prod, err := c.SaveHost(HostInput{Name: "production", Address: "localhost", User: "tester", Policy: "confirm", Production: true})
	if err != nil {
		t.Fatal(err)
	}
	p := store.DefaultPrivacy()
	p.Mode = "rules"
	p.Scope = "production"
	saved, err := c.SaveAppPrivacy(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.snapshotPrivacy(dev.ID).config.Enabled() || !c.snapshotPrivacy(prod.ID).config.Enabled() {
		t.Fatal("production scope")
	}
	another, err := c.SaveHost(HostInput{Name: "new production", Address: "localhost", User: "tester", Policy: "confirm", Production: true})
	if err != nil {
		t.Fatal(err)
	}
	if !c.snapshotPrivacy(another.ID).config.Enabled() {
		t.Fatal("new production host unprotected")
	}
	if c.AppPrivacy().Revision != saved.Revision {
		t.Fatal("host edit changed global configuration revision")
	}
	p.Scope = "selected"
	p.HostIDs = nil
	if _, err = c.SaveAppPrivacy(p); err != nil {
		t.Fatal(err)
	}
	if c.privateAliasesEnabled() {
		t.Fatal("empty selection enabled input guard")
	}
	p.HostIDs = []string{dev.ID}
	if _, err = c.SaveAppPrivacy(p); err != nil {
		t.Fatal(err)
	}
	if !c.snapshotPrivacy(dev.ID).config.Enabled() || c.snapshotPrivacy(prod.ID).config.Enabled() || !c.privateAliasesEnabled() {
		t.Fatal("selected scope")
	}
	p.Scope = "all"
	if _, err = c.SaveAppPrivacy(p); err != nil {
		t.Fatal(err)
	}
	added := managedHost(t, c)
	if !c.snapshotPrivacy(added.ID).config.Enabled() {
		t.Fatal("new all-scope host unprotected")
	}
	snapshot, err := c.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range snapshot.Hosts {
		if !h.PrivacyEnabled || h.PrivacyMode != "rules" {
			t.Fatal("desktop status", h)
		}
	}
	serialized, _ := json.Marshal(snapshot)
	if strings.Contains(string(serialized), "custom_terms") || strings.Contains(string(serialized), "host_ids\":null") {
		t.Fatal("private config in snapshot", string(serialized))
	}
	p.Scope = "production"
	if _, err = c.SaveAppPrivacy(p); err != nil {
		t.Fatal(err)
	}
	for _, h := range []protocol.Host{prod, another} {
		if _, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: h.Policy, Production: false}); err != nil {
			t.Fatal(err)
		}
	}
	if c.privateAliasesEnabled() {
		t.Fatal("empty production scope enabled input guard")
	}
}

func TestAppPrivacySharesMapperAcrossHostsAndIsolatesPreview(t *testing.T) {
	c := securityCore(t)
	a, b := managedHost(t, c), managedHost(t, c)
	p := store.DefaultPrivacy()
	p.Mode, p.Network = "rules", true
	if _, err := c.SaveAppPrivacy(p); err != nil {
		t.Fatal(err)
	}
	if _, err := c.PreviewPrivacy(p.Config, "10.99.88.77"); err != nil {
		t.Fatal(err)
	}
	read := func(h protocol.Host, text string) string {
		worker := privateTask(t, c, h)
		c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: text + "\n"})
		page, err := c.Output(protocol.ListParams{ID: worker.job.ID}, false)
		if err != nil {
			t.Fatal(err)
		}
		return outputText(page)
	}
	first := read(a, "10.42.1.2")
	if !strings.HasPrefix(first, redact.AliasPrefix+"ip4p-") || read(b, "10.42.1.2") != first {
		t.Fatal("mapper not shared or preview consumed aliases", first)
	}
	if _, err := c.SaveAppPrivacy(p); err != nil {
		t.Fatal(err)
	}
	if read(b, "10.42.1.2") != first || read(a, "10.42.1.3") == first {
		t.Fatal("aliases recycled across revision")
	}
	terminalModel, err := vtmodel.New(40, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(terminalModel.Close)
	if err = terminalModel.Append([]byte("10.42.1.2\r\n")); err != nil {
		t.Fatal(err)
	}
	terminal := &liveTerminal{view: protocol.TerminalView{ID: "shared-mapper-term", HostID: b.ID, State: "ready", ReadAllowed: true}, model: terminalModel, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{terminal.view.ID: terminal}
	c.mu.Unlock()
	screen, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: terminal.view.ID}, false)
	if err != nil || !strings.Contains(strings.Join(screen.Screen.Lines, "\n"), strings.TrimSpace(first)) {
		t.Fatal("terminal mapper differs", screen, err)
	}
}

func TestAppPrivacyProductionChangeReprojectsPlainResponse(t *testing.T) {
	for _, kind := range []string{"output", "terminal"} {
		t.Run(kind, func(t *testing.T) {
			c := securityCore(t)
			h := managedHost(t, c)
			p := store.DefaultPrivacy()
			p.Mode = "rules"
			p.Scope = "production"
			if _, err := c.SaveAppPrivacy(p); err != nil {
				t.Fatal(err)
			}
			var data any
			var params any
			method := "jobs.output"
			if kind == "output" {
				worker := privateTask(t, c, h)
				c.appendEvent(worker, protocol.OutputEvent{Stream: "stdout", Text: "PASSWORD=production-secret\n"})
				params = protocol.ListParams{ID: worker.job.ID}
				page, err := c.Output(params.(protocol.ListParams), false)
				if err != nil {
					t.Fatal(err)
				}
				if page.Redacted || !strings.Contains(outputText(page), "production-secret") {
					t.Fatal("fixture was not plain", page)
				}
				data = page
			} else {
				model, err := vtmodel.New(60, 4)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(model.Close)
				if err = model.Append([]byte("PASSWORD=production-secret\r\n")); err != nil {
					t.Fatal(err)
				}
				terminal := &liveTerminal{view: protocol.TerminalView{ID: "production-term", HostID: h.ID, State: "ready", ReadAllowed: true}, model: model, cancel: func() {}}
				c.mu.Lock()
				c.terminalState.terminals = map[string]*liveTerminal{terminal.view.ID: terminal}
				c.mu.Unlock()
				params = protocol.TerminalParams{ID: terminal.view.ID}
				method = "terminals.read"
				screen, err := c.TerminalRead(context.Background(), params.(protocol.TerminalParams), false)
				if err != nil {
					t.Fatal(err)
				}
				if screen.Redacted {
					t.Fatal("fixture was not plain")
				}
				data = screen
			}
			before := c.AppPrivacy().Revision
			if _, err := c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: h.Policy, Production: true}); err != nil {
				t.Fatal(err)
			}
			if c.AppPrivacy().Revision != before {
				t.Fatal("test must change epoch without changing revision")
			}
			body, _ := json.Marshal(params)
			response := protocol.Response{OK: true, Data: data}
			c.redactResponse(context.Background(), &response, protocol.Request{Method: method, Params: body})
			serialized, _ := json.Marshal(response)
			if !response.OK || !response.Redacted || strings.Contains(string(serialized), "production-secret") {
				t.Fatal("stale plaintext escaped final boundary", string(serialized))
			}
			// The same output becomes plain again after the host leaves production;
			// a stream cache built under the prior scope must not dictate current policy.
			if _, err := c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, Port: h.Port, User: h.User, Policy: h.Policy, Production: false}); err != nil {
				t.Fatal(err)
			}
			next := rpcPrivacy(c, method, params)
			serialized, _ = json.Marshal(next)
			if !next.OK || next.Redacted || !strings.Contains(string(serialized), "production-secret") {
				t.Fatal("stale protected cache", string(serialized))
			}
		})
	}
}

func TestAppPrivacyConcurrentSaveAndDeletePublishesLatest(t *testing.T) {
	c := securityCore(t)
	keep := managedHost(t, c)
	for range 12 {
		removed := managedHost(t, c)
		p := store.DefaultPrivacy()
		p.Mode = "rules"
		p.Scope = "selected"
		p.HostIDs = []string{keep.ID, removed.ID}
		if _, err := c.SaveAppPrivacy(p); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		results := make(chan error, 2)
		go func() { <-start; _, err := c.SaveAppPrivacy(p); results <- err }()
		go func() { <-start; results <- c.DeleteHost(removed.ID) }()
		close(start)
		for range 2 {
			select {
			case err := <-results:
				if err != nil && asError(err).Code != "NOT_FOUND" {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("privacy save/delete lock deadlock")
			}
		}
		persisted, err := c.db.AppPrivacy()
		if err != nil {
			t.Fatal(err)
		}
		memory := c.AppPrivacy()
		a, _ := json.Marshal(persisted)
		b, _ := json.Marshal(memory)
		if !bytes.Equal(a, b) || len(memory.HostIDs) != 1 || memory.HostIDs[0] != keep.ID {
			t.Fatal("stale snapshot resurrected deleted host", memory, persisted)
		}
	}
}

func TestAppPrivacyFailedSaveKeepsPublishedConfig(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	before := c.AppPrivacy()
	db, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER reject_privacy_write BEFORE INSERT ON activity BEGIN SELECT RAISE(ABORT,'fixture-write-failure'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err = c.SaveAppPrivacy(store.DefaultPrivacy()); err == nil {
		t.Fatal("save succeeded despite audit failure")
	}
	if c.AppPrivacy().Revision != before.Revision || !c.snapshotPrivacy(h.ID).config.Enabled() {
		t.Fatal("failed save changed memory")
	}
	persisted, err := c.db.AppPrivacy()
	if err != nil || persisted.Revision != before.Revision {
		t.Fatal("failed save changed database", persisted, err)
	}
}
