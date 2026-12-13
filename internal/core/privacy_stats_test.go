package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
	vtmodel "wingsh/internal/terminal"
)

func dashboard(t *testing.T, c *Core, window string) PrivacyDashboard {
	t.Helper()
	d, err := c.PrivacyStats(window)
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func channelHits(d PrivacyDashboard, channel string) int64 {
	for _, c := range d.Channels {
		if c.Channel == channel {
			return c.Hits
		}
	}
	return 0
}
func assertPrivacyConservation(t *testing.T, d PrivacyDashboard) {
	t.Helper()
	var categories, channels, series int64
	for _, v := range d.Categories {
		if v.TotalHits != v.RuleHits+v.ModelHits+v.JointHits+v.CustomHits {
			t.Fatal("category attribution mismatch", v)
		}
		categories += v.TotalHits
	}
	for _, v := range d.Channels {
		channels += v.Hits
	}
	for _, v := range d.Series {
		series += v.RuleHits + v.ModelHits + v.JointHits + v.CustomHits
	}
	if d.TotalHits != d.RuleHits+d.ModelHits+d.JointHits+d.CustomHits || d.TotalHits != categories || d.TotalHits != channels || d.TotalHits != series {
		t.Fatalf("nonconserving statistics: total=%d engines=%d categories=%d channels=%d series=%d", d.TotalHits, d.RuleHits+d.ModelHits+d.JointHits+d.CustomHits, categories, channels, series)
	}
}
func statsSQL(t *testing.T, c *Core) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(c.db.Directory(), "wingsh.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
func TestPrivacyStatsPersistentFirstReadAndOutOfOrderIntervals(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	texts := make([]string, 260)
	for i := range texts {
		texts[i] = fmt.Sprintf("TOKEN=fixture-%03d\n", i)
	}
	w := recordedTask(t, c, h, texts)
	read := func(after uint64) {
		t.Helper()
		r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID, After: after})
		if !r.OK {
			t.Fatal(r.Error)
		}
	}
	read(128)
	if got := channelHits(dashboard(t, c, "session"), "job_output"); got != 128 {
		t.Fatal("disk output first read not counted", got)
	}
	read(0)
	read(0)
	read(128)
	read(256)
	d := dashboard(t, c, "session")
	if channelHits(d, "job_output") != 260 {
		t.Fatal("out-of-order/repeated read", d.TotalHits)
	}
	assertPrivacyConservation(t, d)
	if err := c.flushPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	for _, window := range []string{"session", "7d", "30d"} {
		d = dashboard(t, c, window)
		if d.TotalHits != 260 {
			t.Fatal("flush doubled or lost counters", window, d.TotalHits)
		}
		assertPrivacyConservation(t, d)
	}
	mappings, err := c.PrivacyMappings(PrivacyMappingQuery{})
	if err != nil || mappings.Total != 260 || len(mappings.Items) != 50 || !mappings.HasMore {
		t.Fatal("mapping pagination", mappings, err)
	}
	raw, _ := json.Marshal(mappings)
	if strings.Contains(string(raw), "fixture-000") {
		t.Fatal("list exposed original")
	}
	reveal, err := c.RevealPrivacyMapping(mappings.Items[0].Alias)
	if err != nil || !strings.HasPrefix(reveal.Value, "fixture-") {
		t.Fatal("reveal", err)
	}
	if _, err = c.RevealPrivacyMapping("unknown"); err == nil || asError(err).Code != "NOT_FOUND" {
		t.Fatal("unknown reveal", err)
	}
	before := d.TotalHits
	if _, err = c.Output(protocol.ListParams{ID: w.job.ID}, true); err != nil {
		t.Fatal(err)
	}
	if _, err = c.PreviewPrivacy(c.AppPrivacy().Config, "TOKEN=preview-only"); err != nil {
		t.Fatal(err)
	}
	if dashboard(t, c, "session").TotalHits != before {
		t.Fatal("GUI/preview counted")
	}
	snap, err := c.Snapshot()
	if err != nil || snap.Privacy.SessionHits != before || snap.Privacy.ProcessID != d.ProcessID {
		t.Fatal("snapshot summary", err)
	}
}

func TestPrivacyMappingContextFromPublishedOutput(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	w := recordedTask(t, c, h, []string{"context-marker AppSecret=fixture-secret\n"})
	r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID})
	if !r.OK {
		t.Fatal(r.Error)
	}
	page, err := c.PrivacyMappings(PrivacyMappingQuery{})
	if err != nil || len(page.Items) != 1 {
		t.Fatal("mapping missing", page, err)
	}
	for _, query := range []PrivacyMappingQuery{
		{Alias: page.Items[0].Alias, HostID: h.ID},
		{Alias: page.Items[0].Alias + "x", HostID: h.ID},
		{Alias: page.Items[0].Alias, HostID: "other-host"},
	} {
		result, err := c.PrivacyMappings(query)
		want := 0
		if query.Alias == page.Items[0].Alias && query.HostID == h.ID {
			want = 1
		}
		if err != nil || result.Total != want || len(result.Items) != want {
			t.Fatal("exact alias query lost its scope", query, result, err)
		}
	}
	context := page.Items[0].Context
	if context == nil || context.Before != "context-marker AppSecret=" || context.SourceID != w.job.ID || context.Channel != "job_output" || context.HostID != h.ID {
		t.Fatal("published output context missing", context)
	}
	if err = c.flushPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	rows, err := statsSQL(t, c).Query("SELECT * FROM privacy_stats_daily")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		values, ptrs := make([]any, len(columns)), make([]any, len(columns))
		for i := range values {
			ptrs[i] = &values[i]
		}
		if err = rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(fmt.Sprint(values), "context-marker") || strings.Contains(fmt.Sprint(values), "fixture-secret") {
			t.Fatal("context was persisted in statistics")
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func TestPrivacyMappingContextFromProjectedMetadata(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	h.Name = "AppSecret=fixture-host-secret"
	if err := c.db.SaveHost(h); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.hostState.hosts[h.ID] = h
	c.mu.Unlock()
	enablePrivacy(t, c, h, false)
	response := rpcPrivacy(c, "hosts.list", protocol.ListParams{})
	if !response.OK {
		t.Fatal(response.Error)
	}
	page, err := c.PrivacyMappings(PrivacyMappingQuery{})
	if err != nil || len(page.Items) == 0 {
		t.Fatal("host mappings missing", err)
	}
	for _, item := range page.Items {
		if item.Context == nil || item.Context.HostID != h.ID || item.Context.Channel != "metadata" {
			t.Fatal("projected metadata context missing", item.Context)
		}
		value, _, _, ok := c.privacyState.privacyMapper.Reveal(item.Alias)
		if ok && len(value) >= 8 && strings.Contains(item.Context.Before+item.Context.After, value) {
			t.Fatal("metadata context used an original value")
		}
	}
}

func TestHostMetadataHasIndependentMappingAndStatisticsCategory(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	w := recordedTask(t, c, h, []string{"User " + h.User + " may run approved commands:\n"})
	response := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID})
	if !response.OK {
		t.Fatal(response.Error)
	}
	page, err := c.PrivacyMappings(PrivacyMappingQuery{Category: "host"})
	if err != nil || page.Total != 1 || len(page.Items) != 1 || !page.Items[0].Restricted || !strings.HasPrefix(page.Items[0].Alias, redact.AliasPrefix+"meta-") {
		t.Fatal("host category lost mapping or source restriction", page, err)
	}
	secrets, err := c.PrivacyMappings(PrivacyMappingQuery{Category: "secret"})
	if err != nil || secrets.Total != 0 {
		t.Fatal("host metadata counted as a credential", secrets, err)
	}
	if err := c.flushPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	for _, window := range []string{"session", "7d"} {
		d := dashboard(t, c, window)
		var hostHits int64
		for _, category := range d.Categories {
			if category.Category == "host" {
				hostHits = category.TotalHits
			}
		}
		if d.TotalHits != 1 || hostHits != 1 {
			t.Fatal("host classification lost during statistics flush", window, d)
		}
	}
}

func TestPrivacyContextReassemblesStreamsAndWrappedScreens(t *testing.T) {
	text := privacyOutputContext([]protocol.OutputEvent{
		{Stream: "stdout", Text: "App"},
		{Stream: "stderr", Text: "unrelated error"},
		{Stream: "stdout", Text: "Secret=alias"},
	})
	if text != "AppSecret=alias\nunrelated error\n" {
		t.Fatal("interleaved streams mixed in context", text)
	}
	screen := &protocol.TerminalScreen{Lines: []string{"AppSecret=alias-", "continuation", "next line"}, Wrapped: []bool{true, false, false}}
	if text = privacyScreenContext(screen); text != "AppSecret=alias-continuation\nnext line\n" {
		t.Fatal("soft wrapping lost context", text)
	}
}
func TestPrivacyStatsLiveFragmentsAndPostDispatchAuditFailure(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	w := privateTask(t, c, h)
	c.appendOutput(w, "stdout", []byte("TOKEN=split-"))
	c.appendOutput(w, "stderr", []byte("ordinary\n"))
	r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID})
	if !r.OK {
		t.Fatal(r.Error)
	}
	if dashboard(t, c, "session").TotalHits != 0 {
		t.Fatal("counted unclassified fragment")
	}
	c.appendOutput(w, "stdout", []byte("secret\n"))
	db := statsSQL(t, c)
	if _, err := db.Exec(`CREATE TRIGGER stats_audit_failure BEFORE INSERT ON activity BEGIN SELECT RAISE(ABORT,'audit unavailable'); END`); err != nil {
		t.Fatal(err)
	}
	r = rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID})
	if r.OK || r.Error.Code != "STORAGE_UNAVAILABLE" {
		t.Fatal("audit failure not reproduced", r)
	}
	if dashboard(t, c, "session").TotalHits != 0 {
		t.Fatal("counted content suppressed after audit failure")
	}
	if m, err := c.PrivacyMappings(PrivacyMappingQuery{}); err != nil || m.Total != 0 {
		t.Fatal("uncommitted mappings visible", err)
	}
	if _, err := db.Exec(`DROP TRIGGER stats_audit_failure`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r = rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID, After: 2})
		if !r.OK {
			t.Fatal(r.Error)
		}
	}
	if dashboard(t, c, "session").TotalHits != 1 {
		t.Fatal("split secret not counted once")
	}
}
func TestPrivacyStatsModelFailureAndClearDuringInference(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	c.privacyState.privacyModel.Close()
	model := &countedPrivacyModel{unhealthy: true}
	c.privacyState.privacyModel = model
	enablePrivacy(t, c, h, true)
	w := privateTask(t, c, h)
	c.appendOutput(w, "stdout", []byte("TOKEN=never-delivered\n"))
	if r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID}); r.OK {
		t.Fatal("model error accepted")
	}
	if dashboard(t, c, "session").TotalHits != 0 {
		t.Fatal("failed model counted rule candidates")
	}
	if m, _ := c.PrivacyMappings(PrivacyMappingQuery{}); m.Total != 0 {
		t.Fatal("failed model mapping published")
	}
	stalled := &stalledPrivacyModel{entered: make(chan struct{}), release: make(chan struct{})}
	c.privacyState.privacyModel = stalled
	enablePrivacy(t, c, h, true)
	done := make(chan protocol.Response, 1)
	go func() { done <- rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID}) }()
	select {
	case <-stalled.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("inference not reached")
	}
	if err := c.ClearPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	close(stalled.release)
	select {
	case r := <-done:
		if !r.OK {
			t.Fatal(r.Error)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("inference stuck")
	}
	if dashboard(t, c, "session").TotalHits != 0 {
		t.Fatal("pre-clear request flowed into new generation")
	}
	if r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID}); !r.OK {
		t.Fatal(r.Error)
	}
	if dashboard(t, c, "session").TotalHits != 1 {
		t.Fatal("new-generation read not counted")
	}
}
func TestPrivacyStatsTerminalCountsVisibleChangesAndFullInputOnly(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	var err error
	h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	enablePrivacy(t, c, h, false)
	m, err := vtmodel.New(100, 6)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if err = m.Append([]byte("TOKEN=terminal-secret")); err != nil {
		t.Fatal(err)
	}
	input := &privacyInput{}
	term := &liveTerminal{view: protocol.TerminalView{ID: "stats-terminal", HostID: h.ID, State: "ready", InputOwner: "ai", InputLease: "lease", ReadAllowed: true, CreatedByAI: true}, model: m, stdin: input, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{term.view.ID: term}
	c.mu.Unlock()
	read := func() {
		t.Helper()
		r := rpcPrivacy(c, "terminals.read", protocol.TerminalParams{ID: term.view.ID, Format: "screen"})
		if !r.OK {
			t.Fatal(r.Error)
		}
	}
	read()
	read()
	if dashboard(t, c, "session").TotalHits != 1 {
		t.Fatal("static screen counted twice")
	}
	if err = m.Append([]byte("\x1b[?25l")); err != nil {
		t.Fatal(err)
	}
	read()
	if dashboard(t, c, "session").TotalHits != 1 {
		t.Fatal("cursor/control-only update counted")
	}
	if err = m.Append([]byte("\r\nnew visible line")); err != nil {
		t.Fatal(err)
	}
	read()
	if dashboard(t, c, "session").TotalHits != 2 {
		t.Fatal("changed screen not counted")
	}
	mappings, _ := c.PrivacyMappings(PrivacyMappingQuery{Category: "secret"})
	if len(mappings.Items) != 1 {
		t.Fatal("terminal mapping")
	}
	alias := mappings.Items[0].Alias
	params := protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte("echo " + alias + "\n")}
	result, err := c.TerminalInput(params, false)
	if err != nil || result.Status != "written" || !strings.Contains(input.String(), "terminal-secret") {
		t.Fatal(result, err)
	}
	if dashboard(t, c, "session").TotalRestored != 1 {
		t.Fatal("full terminal write not counted")
	}
	term.stdin = &statsFailingInput{}
	if _, err = c.TerminalInput(params, false); err == nil {
		t.Fatal("partial failure not reproduced")
	}
	if dashboard(t, c, "session").TotalRestored != 1 {
		t.Fatal("partial terminal write counted")
	}
	if err = c.ClearPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	if got, _, err := c.privacyState.privacyMapper.Restore(alias, h.ID, 4096); err != nil || got != "terminal-secret" {
		t.Fatal("clear destroyed active alias", err)
	}
	if p, _ := c.PrivacyMappings(PrivacyMappingQuery{}); p.Total != 0 {
		t.Fatal("clear left stale mapping counts")
	}
}

type statsFailingInput struct{}

func (*statsFailingInput) Write(p []byte) (int, error) { return min(1, len(p)), io.ErrClosedPipe }
func (*statsFailingInput) Close() error                { return nil }
func TestPrivacyStatsRestoreAdmissionAndAllDenials(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	conn := restoreConnection(t, c, h)
	e := c.snapshotPrivacy(h.ID).engine
	alias := e.Text("fixture-private-term")
	p := protocol.StartParams{ConnectionID: conn, IdempotencyKey: "stats-admit", Script: "echo " + alias, Cwd: "/tmp/" + alias, Env: map[string]string{"VALUE": alias}}
	if _, err := c.Start(p, "stats"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(p, "stats"); err != nil {
		t.Fatal(err)
	}
	if dashboard(t, c, "session").TotalRestored != 3 {
		t.Fatal("reused job counted")
	}
	p.IdempotencyKey = "stats-env-failed"
	p.Env = map[string]string{"VALUE": redact.AliasCapacity}
	if _, err := c.Start(p, "stats"); err == nil {
		t.Fatal("invalid env accepted")
	}
	if dashboard(t, c, "session").TotalRestored != 3 {
		t.Fatal("partial restoration counted")
	}
	if err := c.ClearPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	config := c.AppPrivacy()
	config.Scope = "all"
	config.HideHostMeta = false
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	shellAlias := e.Replace("unsafe value", []redact.Span{{Start: 0, End: 12, Kind: "SECRET"}})
	sourceAlias := e.Text("TOKEN=host-secret")
	sourceAlias = strings.TrimPrefix(sourceAlias, "TOKEN=")
	other := managedHost(t, c)
	otherConn := restoreConnection(t, c, other)
	cases := []struct{ token, connection, reason string }{
		{shellAlias, conn, redact.DenyUnsafeShell}, {sourceAlias, otherConn, redact.DenyCrossHost},
		{"sx-sec-r6mrojdofkuh", conn, redact.DenyExpired}, {redact.AliasPrefix + "invalid", conn, redact.DenyUnknown}, {redact.AliasCapacity, conn, redact.DenyCapacity},
	}
	for _, tc := range cases {
		_, err := c.Start(protocol.StartParams{ConnectionID: tc.connection, IdempotencyKey: protocol.ID("denial"), Script: "echo " + tc.token}, "stats")
		if redact.DenyReason(err) != tc.reason {
			t.Fatalf("wrong denial: want %s got %v", tc.reason, err)
		}
	}
	config = c.AppPrivacy()
	config.Secrets = false
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	_, err := c.Start(protocol.StartParams{ConnectionID: conn, IdempotencyKey: "stats-disabled", Script: "echo " + sourceAlias}, "stats")
	if redact.DenyReason(err) != redact.DenyCategory {
		t.Fatal(err)
	}
	config.Mode = "off"
	if _, err = c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	_, err = c.Start(protocol.StartParams{ConnectionID: conn, IdempotencyKey: "stats-unprotected", Script: "echo " + sourceAlias}, "stats")
	if redact.DenyReason(err) != redact.DenyUnprotected {
		t.Fatal(err)
	}
	d := dashboard(t, c, "session")
	if d.TotalBlocked != 7 || d.TotalRestored != 0 || len(d.GuardEvents) != 7 {
		t.Fatal("denial totals", d.TotalBlocked, len(d.GuardEvents))
	}
	seen := map[string]bool{}
	for _, g := range d.GuardEvents {
		seen[g.Reason] = true
	}
	if len(seen) != 7 {
		t.Fatal("missing structured reasons", seen)
	}
}
func TestPrivacyStatsClearFailureFlushRecoveryAndMergedReads(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	w := recordedTask(t, c, h, []string{"TOKEN=preserve-stats\n"})
	if r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID}); !r.OK {
		t.Fatal(r.Error)
	}
	db := statsSQL(t, c)
	if _, err := db.Exec(`CREATE TRIGGER stats_flush_failure BEFORE INSERT ON privacy_stats_daily BEGIN SELECT RAISE(ABORT,'synthetic-storage-failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := c.flushPrivacyStats(); err == nil {
		t.Fatal("flush failure not reproduced")
	}
	d := dashboard(t, c, "7d")
	if d.TotalHits != 1 || d.Health.Status != "degraded" {
		t.Fatal("pending stats lost or failure hidden", d)
	}
	if _, err := db.Exec(`DROP TRIGGER stats_flush_failure`); err != nil {
		t.Fatal(err)
	}
	if err := c.flushPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	if d = dashboard(t, c, "7d"); d.TotalHits != 1 || d.Health.Status != "ok" {
		t.Fatal("retry doubled counters or stayed unhealthy", d)
	}
	if _, err := db.Exec(`CREATE TRIGGER stats_clear_failure BEFORE DELETE ON privacy_stats_daily BEGIN SELECT RAISE(ABORT,'synthetic-storage-failure'); END`); err != nil {
		t.Fatal(err)
	}
	oldGeneration := d.StatsGeneration
	if err := c.ClearPrivacyStats(); err == nil {
		t.Fatal("clear failure not reproduced")
	}
	d = dashboard(t, c, "session")
	if d.TotalHits != 1 || d.StatsGeneration != oldGeneration {
		t.Fatal("failed clear modified in-memory state")
	}
	if _, err := db.Exec(`DROP TRIGGER stats_clear_failure`); err != nil {
		t.Fatal(err)
	}
	if err := c.ClearPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	d = dashboard(t, c, "7d")
	if d.TotalHits != 0 || d.StatsGeneration <= oldGeneration {
		t.Fatal("successful clear not published")
	}
	if r := rpcPrivacy(c, "jobs.output", protocol.ListParams{ID: w.job.ID}); !r.OK {
		t.Fatal(r.Error)
	}
	if dashboard(t, c, "session").TotalHits != 1 {
		t.Fatal("clear did not reset dedup")
	}
}
func TestPrivacyStatsBoundedDedupNeverForgetsOldJobs(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	generation := c.privacyState.privacyStats.token()
	delivery := privacyDelivery{host: h.ID, channel: "job_output", first: 1, last: 1, report: redact.RedactReport{Hits: []redact.Hit{{Category: "secret", Engine: "rule", Count: 1, Seq: 1}}}}
	for i := 0; i < privacyMaxJobs; i++ {
		delivery.id = fmt.Sprint(i)
		c.commitPrivacyDelivery(generation, delivery)
	}
	delivery.id = "overflow"
	c.commitPrivacyDelivery(generation, delivery)
	delivery.id = "0"
	c.commitPrivacyDelivery(generation, delivery)
	d := dashboard(t, c, "session")
	if d.TotalHits != privacyMaxJobs || d.Health.Status != "degraded" || !d.Health.Incomplete {
		t.Fatal("capacity caused replay or silent undercount", d.TotalHits, d.Health)
	}
}
func TestPrivacyStatsConcurrentClearFlushReadAndOldRequestRejection(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	generation := c.privacyState.privacyStats.token()
	report := redact.RedactReport{Hits: []redact.Hit{{Category: "secret", Engine: "rule", Count: 1}}}
	var wg sync.WaitGroup
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 80 {
				c.commitPrivacyDelivery(generation, privacyDelivery{host: h.ID, channel: "metadata", report: report})
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 5 {
			if err := c.flushPrivacyStats(); err != nil {
				t.Error(err)
			}
		}
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 5 {
			assertPrivacyConservation(t, dashboard(t, c, "7d"))
		}
	}()
	if err := c.ClearPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if err := c.flushPrivacyStats(); err != nil {
		t.Fatal(err)
	}
	if d := dashboard(t, c, "7d"); d.TotalHits != 0 {
		t.Fatal("old generation flowed back after clear", d.TotalHits)
	}
	c.commitPrivacyDelivery(c.privacyState.privacyStats.token(), privacyDelivery{host: h.ID, channel: "metadata", report: report})
	if dashboard(t, c, "7d").TotalHits != 1 {
		t.Fatal("new-generation commit dropped")
	}
}
func TestPrivacyStatsDesktopOnlyAndAllOutboundDimensions(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	config := enablePrivacy(t, c, h, false)
	for _, method := range []string{"PrivacyStats", "ClearPrivacyStats", "PrivacyMappings", "RevealPrivacyMapping", "privacy.stats", "privacy.mappings", "privacy.reveal", "privacy.clear"} {
		if r := rpcPrivacy(c, method, map[string]any{}); r.OK || r.Error.Code != "CAPABILITY_UNSUPPORTED" {
			t.Fatal("desktop-only endpoint exposed", method)
		}
	}
	// Exercise report construction through the real RPC path; GUI report reads
	// and later pagination must not produce a second batch of protection events.
	w := recordedTask(t, c, h, []string{"TOKEN=report-protected\n"})
	r := rpcPrivacy(c, "reports.start", protocol.ReportParams{JobIDs: []string{w.job.ID}})
	if !r.OK {
		t.Fatal(r.Error)
	}
	before := dashboard(t, c, "session").TotalHits
	if before == 0 {
		t.Fatal("report construction not counted")
	}
	rp := r.Data.(protocol.ReportPage)
	r = rpcPrivacy(c, "reports.read", protocol.ReportParams{ID: rp.ID})
	if !r.OK {
		t.Fatal(r.Error)
	}
	if dashboard(t, c, "session").TotalHits != before {
		t.Fatal("report reread counted")
	}
	state := c.snapshotPrivacy(h.ID)
	for _, ch := range []string{"file_read", "pulse"} {
		ctx := c.privacyRequestContext(context.Background())
		safe, report, err := state.engine.FilterWithReport(ctx, "TOKEN=structured-output\n")
		if err != nil {
			t.Fatal(err)
		}
		c.stagePrivacy(ctx, privacyDelivery{host: h.ID, channel: ch, id: ch, revision: config.Revision, epoch: state.epoch, report: report})
		response := protocol.Response{OK: true}
		if ch == "file_read" {
			response.Data = protocol.FilePage{HostID: h.ID, Text: safe, Redacted: true, PrivacyRevision: config.Revision, PrivacyEpoch: state.epoch}
		} else {
			response.Data = protocol.Pulse{HostID: h.ID, Text: safe, Redacted: true, PrivacyRevision: config.Revision, PrivacyEpoch: state.epoch}
		}
		c.redactResponse(ctx, &response, protocol.Request{})
		c.commitPrivacyResponse(ctx, response.OK)
	}
	r = rpcPrivacy(c, "hosts.list", protocol.ListParams{})
	if !r.OK {
		t.Fatal(r.Error)
	}
	d := dashboard(t, c, "session")
	if channelHits(d, "file_read") != 1 || channelHits(d, "pulse") != 1 || channelHits(d, "metadata") == 0 || channelHits(d, "report") == 0 {
		t.Fatal("outbound dimensions missing", d.Channels)
	}
	assertPrivacyConservation(t, d)
}

func TestPrivacyStatsPreviousWindowsDeletedHostsAndSessionRestart(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	now := time.Now()
	day := now.Format(time.DateOnly)
	rows := []store.PrivacyStatRow{
		{Day: now.AddDate(0, 0, -7).Format(time.DateOnly), HostID: h.ID, Channel: "metadata", Category: "network", Engine: "rule", Hits: 4},
		{Day: now.AddDate(0, 0, -14).Format(time.DateOnly), HostID: h.ID, Channel: "metadata", Category: "network", Engine: "rule", Hits: 100},
		{Day: day, HostID: h.ID, Channel: "metadata", Category: "network", Engine: "rule", Hits: 0},
	}
	if err := c.db.FlushPrivacyStats(context.Background(), rows, nil); err != nil {
		t.Fatal(err)
	}
	d := dashboard(t, c, "7d")
	if d.TotalHits != 0 || d.PreviousHits != 4 || d.PreviousStatus != "available" {
		t.Fatal("previous window boundaries", d.TotalHits, d.PreviousHits, d.PreviousStatus)
	}
	if err := c.DeleteHost(h.ID); err != nil {
		t.Fatal(err)
	}
	d = dashboard(t, c, "30d")
	if len(d.Hosts) != 1 || !d.Hosts[0].Deleted || d.Hosts[0].HostName != h.Name || d.TotalHits != 104 {
		t.Fatal("deleted host stats became invisible", d.Hosts)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := New(c.db, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	restarted := dashboard(t, next, "session")
	if restarted.ProcessID == d.ProcessID || restarted.TotalHits != 0 {
		t.Fatal("process identity/session counters survived restart")
	}
	if dashboard(t, next, "30d").TotalHits != 104 {
		t.Fatal("persisted totals lost on restart")
	}
}
func TestPrivacyStatsModelCustomMetadataAndHealthConserve(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	config := enablePrivacy(t, c, h, false)
	config.Mode = "rules+model"
	e := redact.New(config, c.privacyState.privacyMapper)
	e.HostID = h.ID
	e.Detector = statsPersonDetector{}
	text, report, err := e.FilterWithReport(context.Background(), "TOKEN=combined-test\nfixture-private-term 张三\n")
	if err != nil || strings.Contains(text, "张三") {
		t.Fatal(err)
	}
	state := c.snapshotPrivacy(h.ID)
	ctx := c.privacyRequestContext(context.Background())
	c.stagePrivacy(ctx, privacyDelivery{host: h.ID, channel: "file_read", id: "fixture", revision: state.config.Revision, epoch: state.epoch, report: report})
	r := protocol.Response{OK: true, Data: protocol.FilePage{HostID: h.ID, Text: text, Redacted: true, PrivacyRevision: state.config.Revision, PrivacyEpoch: state.epoch}}
	c.redactResponse(ctx, &r, protocol.Request{})
	if dashboard(t, c, "session").TotalHits != 0 {
		t.Fatal("projected but not authorized response counted as delivered")
	}
	c.commitPrivacyResponse(ctx, r.OK)
	d := dashboard(t, c, "session")
	if d.RuleHits != 1 || d.CustomHits != 1 || d.ModelHits != 1 {
		t.Fatal("engine dimensions", d.RuleHits, d.ModelHits, d.CustomHits)
	}
	assertPrivacyConservation(t, d)
}

type statsPersonDetector struct{}

func (statsPersonDetector) Version() string { return "stats-fixture" }
func (statsPersonDetector) Detect(_ context.Context, text string) ([]redact.Span, error) {
	if at := strings.Index(text, "张三"); at >= 0 {
		return []redact.Span{{Start: at, End: at + len("张三"), Kind: "private_person", Score: 1}}, nil
	}
	return nil, nil
}

func TestPrivacyStatsTerminalMixedPartialBufferedRestore(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	var err error
	h, err = c.SaveHost(HostInput{ID: h.ID, Name: h.Name, Address: h.Address, User: h.User, Policy: "auto"})
	if err != nil {
		t.Fatal(err)
	}
	enablePrivacy(t, c, h, false)
	e := c.snapshotPrivacy(h.ID).engine
	aliasA := strings.TrimPrefix(e.Text("TOKEN=terminal-alpha"), "TOKEN=")
	aliasB := strings.TrimPrefix(e.Text("TOKEN=terminal-beta"), "TOKEN=")
	splitAt := len(aliasB) / 2
	prefixB, suffixB := aliasB[:splitAt], aliasB[splitAt:]

	m, err := vtmodel.New(100, 6)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	input := &privacyInput{}
	term := &liveTerminal{view: protocol.TerminalView{ID: "stats-mixed-terminal", HostID: h.ID, State: "ready", InputOwner: "ai", InputLease: "lease", ReadAllowed: true, CreatedByAI: true}, model: m, stdin: input, cancel: func() {}}
	c.mu.Lock()
	c.terminalState.terminals = map[string]*liveTerminal{term.view.ID: term}
	c.mu.Unlock()

	res, err := c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte("echo " + aliasA + " " + prefixB)}, false)
	if err != nil || res.Status != "partial_buffered" {
		t.Fatalf("expected partial_buffered write, got res=%+v err=%v", res, err)
	}
	if !strings.Contains(input.String(), "terminal-alpha") || strings.Contains(input.String(), "terminal-beta") {
		t.Fatalf("unexpected PTY input after mixed write: %q", input.String())
	}
	if d := dashboard(t, c, "session"); d.TotalRestored != 1 {
		t.Fatalf("completed alias in partial_buffered write not counted: got %d", d.TotalRestored)
	}

	res, err = c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte(suffixB + "\n")}, false)
	if err != nil || res.Status != "written" || !strings.Contains(input.String(), "terminal-beta") {
		t.Fatalf("expected completion write, got res=%+v err=%v", res, err)
	}
	if d := dashboard(t, c, "session"); d.TotalRestored != 2 {
		t.Fatalf("expected 2 total restored aliases after completing split alias, got %d", d.TotalRestored)
	}

	// Purely buffered prefix must not count until completed.
	res, err = c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte(prefixB)}, false)
	if err != nil || res.Status != "buffered" {
		t.Fatalf("expected pure buffered status, got res=%+v err=%v", res, err)
	}
	if d := dashboard(t, c, "session"); d.TotalRestored != 2 {
		t.Fatalf("pure buffered prefix was counted: %d", d.TotalRestored)
	}
	// Flush buffered tail cleanly before testing partial write failure.
	if _, err = c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte(suffixB + "\n")}, false); err != nil {
		t.Fatal(err)
	}
	if d := dashboard(t, c, "session"); d.TotalRestored != 3 {
		t.Fatalf("expected 3 total restored aliases, got %d", d.TotalRestored)
	}

	// Actual partial PTY write failure on mixed input must still not be counted.
	term.stdin = &statsFailingInput{}
	if _, err = c.TerminalInput(protocol.TerminalParams{ID: term.view.ID, InputLease: "lease", Data: []byte("echo " + aliasA + " " + prefixB)}, false); err == nil {
		t.Fatal("expected partial write failure")
	}
	if d := dashboard(t, c, "session"); d.TotalRestored != 3 {
		t.Fatalf("failed partial PTY write was counted: %d", d.TotalRestored)
	}
}

func TestPrivacyStatsFileReadDenialsAndFlush(t *testing.T) {
	c := securityCore(t)
	h := managedHost(t, c)
	other := managedHost(t, c)
	unprotected := managedHost(t, c)
	enablePrivacy(t, c, h, false)
	config := c.AppPrivacy()
	config.Scope = "selected"
	config.HostIDs = []string{h.ID, other.ID}
	if _, err := c.SaveAppPrivacy(config); err != nil {
		t.Fatal(err)
	}
	conn := restoreConnection(t, c, h)
	otherConn := restoreConnection(t, c, other)
	unprotectedConn := restoreConnection(t, c, unprotected)

	alias := strings.TrimPrefix(c.snapshotPrivacy(h.ID).engine.Text("TOKEN=file-read-secret"), "TOKEN=")
	cases := []struct {
		connID, path, want string
	}{
		{otherConn, "/tmp/" + alias, redact.DenyCrossHost},
		{conn, "/tmp/sx-sec-r6mrojdofkuh", redact.DenyExpired},
		{unprotectedConn, "/tmp/" + alias, redact.DenyUnprotected},
	}
	for _, tc := range cases {
		_, err := c.FileRead(context.Background(), protocol.FileParams{ConnectionID: tc.connID, Path: tc.path}, false)
		if redact.DenyReason(err) != tc.want {
			t.Fatalf("file_read denial %s: got %v", tc.want, err)
		}
	}
	// GUI file reads must never record privacy denials.
	if _, err := c.FileRead(context.Background(), protocol.FileParams{ConnectionID: otherConn, Path: "relative/" + alias}, true); err == nil {
		t.Fatal("expected invalid path error for GUI read")
	}
	d := dashboard(t, c, "session")
	if d.TotalBlocked != 3 || d.TotalHits != 0 || d.TotalRestored != 0 || len(d.GuardEvents) != 3 {
		t.Fatalf("unexpected file_read denial stats: blocked=%d hits=%d restored=%d guards=%+v", d.TotalBlocked, d.TotalHits, d.TotalRestored, d.GuardEvents)
	}
	seenReasons := map[string]bool{}
	for _, g := range d.GuardEvents {
		if g.Channel != "file_read" {
			t.Fatalf("expected guard channel file_read, got %+v", g)
		}
		seenReasons[g.Reason] = true
	}
	if len(seenReasons) != 3 {
		t.Fatalf("missing file_read guard reasons: %+v", seenReasons)
	}
	rejectLive := 0
	for _, ev := range d.LiveEvents {
		if ev.Direction == "reject" && ev.Channel == "file_read" {
			rejectLive++
		}
	}
	if rejectLive != 3 {
		t.Fatalf("expected 3 file_read reject live events, got %d (%+v)", rejectLive, d.LiveEvents)
	}
	assertPrivacyConservation(t, d)

	if err := c.flushPrivacyStats(); err != nil {
		t.Fatalf("flush file_read denial stats failed: %v", err)
	}
	persisted := dashboard(t, c, "7d")
	if persisted.TotalBlocked != 3 || len(persisted.GuardEvents) != 3 || persisted.Health.Status != "ok" {
		t.Fatalf("persisted file_read denial stats mismatch: %+v", persisted)
	}
	assertPrivacyConservation(t, persisted)
}
