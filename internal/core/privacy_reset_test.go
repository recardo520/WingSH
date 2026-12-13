package core

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
	vtmodel "wingsh/internal/terminal"
)

func TestPrivacyMappingResetInvalidatesCachedOutputsWithoutErasingStats(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	w := privateTask(t, c, h)
	c.appendOutput(w, "stdout", []byte("TOKEN=fictional-reset-A93\n"))
	read := func() string {
		t.Helper()
		r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID})
		if !r.OK {
			t.Fatal(r.Error)
		}
		return outputText(r.Data.(protocol.OutputPage))
	}
	old := strings.TrimSpace(strings.TrimPrefix(read(), "TOKEN="))
	before := dashboard(t, c, "session")
	if before.TotalHits != 1 {
		t.Fatal(before)
	}
	if err := c.replaceMappingsForTest(); err != nil {
		t.Fatal(err)
	}
	after := dashboard(t, c, "session")
	if after.TotalHits != before.TotalHits || after.StatsGeneration != before.StatsGeneration || after.MappingEpoch != before.MappingEpoch+1 {
		t.Fatal("reset erased stats or missed epoch", before, after)
	}
	mappings, err := c.PrivacyMappings(PrivacyMappingQuery{})
	if err != nil || mappings.Total != 0 || mappings.MappingEpoch != after.MappingEpoch {
		t.Fatal(mappings, err)
	}
	if _, _, err := c.privacyState.privacyMapper.Restore(old, h.ID, 4096); err == nil {
		t.Fatal("old alias survived reset")
	}
	next := strings.TrimSpace(strings.TrimPrefix(read(), "TOKEN="))
	if next == old || !redact.HasAlias(next) {
		t.Fatal("cache returned old alias", old, next)
	}
	if err := c.ClearPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	if text, _, err := c.privacyState.privacyMapper.Restore(next, h.ID, 4096); err != nil || text != "fictional-reset-A93" {
		t.Fatal("clear stats destroyed mapping", text, err)
	}
}

func TestPrivacyResetDuringInferenceReprojectsAndDoesNotDeadlock(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.privacyState.privacyModel.Close()
	model := &stalledPrivacyModel{entered: make(chan struct{}), release: make(chan struct{})}
	c.privacyState.privacyModel = model
	enablePrivacy(t, c, h, true)
	w := privateTask(t, c, h)
	c.appendOutput(w, "stdout", []byte("TOKEN=fictional-stalled-A93\n"))
	response := make(chan protocol.Response, 1)
	go func() { response <- rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID}) }()
	select {
	case <-model.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("inference not entered")
	}
	if err := c.replaceMappingsForTest(); err != nil {
		t.Fatal(err)
	}
	close(model.release)
	select {
	case r := <-response:
		if !r.OK {
			t.Fatal(r.Error)
		}
		alias := strings.TrimSpace(strings.TrimPrefix(outputText(r.Data.(protocol.OutputPage)), "TOKEN="))
		if raw, _, err := c.privacyState.privacyMapper.Restore(alias, h.ID, 4096); err != nil || raw != "fictional-stalled-A93" {
			t.Fatal("in-flight response published revoked alias", alias, err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reset/inference deadlocked")
	}
}

func TestPrivacyResetClearsTerminalTailAndConcurrentReaders(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	h, err := c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	enablePrivacy(t, c, h, false)
	model, err := vtmodel.New(80, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	if err = model.Append([]byte("TOKEN=fictional-terminal-A93")); err != nil {
		t.Fatal(err)
	}
	input := &privacyInput{}
	term := &liveTerminal{view: protocol.TerminalView{ID: "reset-term", HostID: h.ID, State: "ready", ReadAllowed: true, CreatedByAI: true, InputOwner: "ai", InputLease: "lease"}, model: model, stdin: input, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{term.view.ID: term}
	c.mu.Unlock()
	term.inputTail = "sx-sec-"
	term.inputLease = "lease"
	term.inputPrivacyEpoch = c.privacyState.privacyEpoch
	if err = c.replaceMappingsForTest(); err != nil {
		t.Fatal(err)
	}
	err = c.TerminalWrite(protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte("old-tail")}, false)
	if err == nil || asError(err).Code != "REDACTION_CONFIG_CHANGED" || term.inputTail != "" {
		t.Fatal("revoked tail transmitted", err)
	}
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			for range 12 {
				if _, err := c.TerminalRead(context.Background(), protocol.TerminalParams{ID: term.view.ID}, false); err != nil && asError(err).Code != "REDACTION_CONFIG_CHANGED" {
					t.Error(err)
				}
				if _, err := c.PrivacyMappings(PrivacyMappingQuery{}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	group.Go(func() {
		for range 12 {
			if err := c.replaceMappingsForTest(); err != nil {
				t.Error(err)
			}
		}
	})
	group.Wait()
}

func TestPrivacyLearningSurvivesTelemetryCapacityLimit(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	w := privateTask(t, c, h)
	c.appendOutput(w, "stdout", []byte("TOKEN=fictional-capacity-A93\n"))
	telemetry := c.privacyState.privacyStats
	telemetry.statsMu.Lock()
	for i := 0; i < privacyMaxJobs; i++ {
		telemetry.jobs[privacyDedupKey{id: strings.Repeat("x", i%8) + time.Unix(int64(i), 0).Format(time.RFC3339)}] = nil
	}
	telemetry.statsMu.Unlock()
	r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID})
	if !r.OK {
		t.Fatal(r.Error)
	}
	state := c.snapshotPrivacy(h.ID)
	if safe := state.engine.Text("fictional-capacity-A93"); safe == "fictional-capacity-A93" {
		t.Fatal("telemetry limit disabled security learning")
	}
	if d := dashboard(t, c, "session"); !d.Health.Incomplete || d.TotalHits != 0 {
		t.Fatal("telemetry limit not reported", d)
	}
}

func TestPrivacyAttributionSourcesConserve(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	now := time.Now()
	day := now.Format(time.DateOnly)
	rows := []store.PrivacyStatRow{}
	for _, engine := range []string{"rule", "model_only", "rule+model", "custom"} {
		category := "secret"
		if engine == "custom" {
			category = "custom"
		}
		rows = append(rows, store.PrivacyStatRow{Day: day, HostID: h.ID, Channel: "file_read", Category: category, Engine: engine, Hits: 1})
	}
	if err := c.db.FlushPrivacyStats(t.Context(), rows, nil); err != nil {
		t.Fatal(err)
	}
	d := dashboard(t, c, "7d")
	if d.TotalHits != 4 || d.RuleHits != 1 || d.ModelHits != 1 || d.ModelOnlyHits != 1 || d.JointHits != 1 || d.CustomHits != 1 {
		t.Fatal("historical attribution conflated", d)
	}
	assertPrivacyConservation(t, d)
}

// Reset revokes old aliases without stopping remote work or erasing aggregate
// statistics. Never acquire terminal gates here: writes take gate before
// privacyWrite. Streams/tails invalidate lazily using the published epoch.
func (c *Core) replaceMappingsForTest() error {
	c.privacyState.privacyWrite.Lock()
	defer c.privacyState.privacyWrite.Unlock()
	c.privacyState.privacyMu.Lock()
	defer c.privacyState.privacyMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	t := c.privacyState.privacyStats
	if t != nil {
		t.statsMu.Lock()
		defer t.statsMu.Unlock()
	}
	c.privacyState.privacyMapper = redact.NewMapper()
	c.privacyState.privacyMapper.SetIdleTTL(time.Duration(c.privacyState.privacy.AliasTTLHours) * time.Hour)
	c.privacyState.privacyMapperEpoch++
	c.privacyState.privacyEngineState = c.privacyEngine(c.privacyState.privacy.Config, c.privacyState.privacyMapper)
	c.privacyState.privacyEpoch++
	c.signal()
	return nil
}
