package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/store"
)

const privacyMaxRows = 16384
const privacyMaxJobs = 2048
const privacyMaxIntervals = 16384

type privacyStatKey struct{ day, host, channel, category, engine string }
type privacyDedupKey struct {
	id       string
	revision int64
	epoch    uint64
}
type seqInterval struct{ first, last uint64 }
type privacyTelemetry struct {
	// flushMu never nests registry/publication locks. statsMu is a leaf lock;
	// it can take Mapper.mu but never perform I/O or call back into the core.
	flushMu                 sync.Mutex
	statsMu                 sync.Mutex
	process                 string
	started                 time.Time
	generation              uint64
	stopped                 bool
	pending                 map[privacyStatKey]store.PrivacyStatRow
	session                 map[privacyStatKey]store.PrivacyStatRow
	buckets                 map[time.Time]PrivacyTrendPoint
	pendingGuards           []store.PrivacyGuardRecord
	live                    []PrivacyAirlockEvent
	seq                     uint64
	hits, restored, blocked int64
	jobs                    map[privacyDedupKey][]seqInterval
	intervals               int
	screens                 map[privacyDedupKey]string
	health                  PrivacyStatsHealth
}

func newPrivacyTelemetry() *privacyTelemetry {
	t := &privacyTelemetry{process: protocol.ID("privacy"), generation: 1}
	t.reset()
	return t
}
func (t *privacyTelemetry) reset() {
	t.started = time.Now()
	t.pending = map[privacyStatKey]store.PrivacyStatRow{}
	t.session = map[privacyStatKey]store.PrivacyStatRow{}
	t.buckets = map[time.Time]PrivacyTrendPoint{}
	t.pendingGuards = nil
	t.live = nil
	t.hits = 0
	t.restored = 0
	t.blocked = 0
	t.jobs = map[privacyDedupKey][]seqInterval{}
	t.intervals = 0
	t.screens = map[privacyDedupKey]string{}
	t.health = PrivacyStatsHealth{Status: "ok"}
	// seq never goes backwards within this process, including across a clear.
}
func (t *privacyTelemetry) token() uint64 {
	if t == nil {
		return 0
	}
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	return t.generation
}
func (t *privacyTelemetry) incomplete() {
	t.health.Status = "degraded"
	t.health.Incomplete = true
	t.health.Error = "统计内存或去重容量已达上限，部分后续动作未计入；可清空统计重新开始"
}
func statKey(r store.PrivacyStatRow) privacyStatKey {
	return privacyStatKey{r.Day, r.HostID, r.Channel, r.Category, r.Engine}
}
func addStat(rows map[privacyStatKey]store.PrivacyStatRow, r store.PrivacyStatRow) {
	k := statKey(r)
	v := rows[k]
	v.Day = r.Day
	v.HostID = r.HostID
	v.Channel = r.Channel
	v.Category = r.Category
	v.Engine = r.Engine
	v.Hits += r.Hits
	v.Restored += r.Restored
	v.Blocked += r.Blocked
	rows[k] = v
}
func (t *privacyTelemetry) room(rows []store.PrivacyStatRow, at time.Time) bool {
	p, s := map[privacyStatKey]bool{}, map[privacyStatKey]bool{}
	for _, r := range rows {
		k := statKey(r)
		if _, ok := t.pending[k]; !ok {
			p[k] = true
		}
		if _, ok := t.session[k]; !ok {
			s[k] = true
		}
	}
	_, bucketExists := t.buckets[privacyBucket(at)]
	if len(t.pending)+len(p) > privacyMaxRows || len(t.session)+len(s) > privacyMaxRows || len(rows) > 0 && !bucketExists && len(t.buckets) >= 8192 {
		t.incomplete()
		return false
	}
	return true
}
func (t *privacyTelemetry) add(rows []store.PrivacyStatRow, at time.Time) {
	if len(rows) == 0 {
		return
	}
	bucket := privacyBucket(at)
	b := t.buckets[bucket]
	b.BucketStart = bucket
	for _, r := range rows {
		addStat(t.pending, r)
		addStat(t.session, r)
		t.hits += r.Hits
		t.restored += r.Restored
		t.blocked += r.Blocked
		switch r.Engine {
		case "rule":
			b.RuleHits += r.Hits
		case "model_only":
			b.ModelHits += r.Hits
			b.ModelOnlyHits += r.Hits
		case "rule+model":
			b.JointHits += r.Hits
		case "custom":
			b.CustomHits += r.Hits
		}
		b.Restored += r.Restored
		b.Blocked += r.Blocked
	}
	t.buckets[bucket] = b
}
func (t *privacyTelemetry) event(e PrivacyAirlockEvent) {
	t.seq++
	e.Seq = t.seq
	t.live = append(t.live, e)
	if len(t.live) > 20 {
		copy(t.live, t.live[len(t.live)-20:])
		t.live = t.live[:20]
	}
}
func covered(intervals []seqInterval, seq uint64) bool {
	i := sort.Search(len(intervals), func(i int) bool { return intervals[i].last >= seq })
	return i < len(intervals) && intervals[i].first <= seq
}
func mergeInterval(in []seqInterval, v seqInterval) []seqInterval {
	out := make([]seqInterval, 0, len(in)+1)
	inserted := false
	for _, p := range in {
		if p.last < v.first && v.first-p.last > 1 {
			out = append(out, p)
		} else if v.last < p.first && p.first-v.last > 1 {
			if !inserted {
				out = append(out, v)
				inserted = true
			}
			out = append(out, p)
		} else {
			v.first = min(v.first, p.first)
			v.last = max(v.last, p.last)
		}
	}
	if !inserted {
		out = append(out, v)
	}
	return out
}

type privacyDelivery struct {
	host, channel, id string
	// Final redacted display text only; staged until the response passes the
	// final permission/configuration check. Never written to statistics tables.
	contextText, contextSource string
	revision                   int64
	epoch                      uint64
	report                     redact.RedactReport
	first, last                uint64
	digest                     string
}
type privacyRequestKey struct{}
type privacyRequest struct {
	generation uint64
	staged     map[string]privacyDelivery
}

func (c *Core) privacyRequestContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, privacyRequestKey{}, &privacyRequest{generation: c.privacyState.privacyStats.token(), staged: map[string]privacyDelivery{}})
}
func (c *Core) stagePrivacy(ctx context.Context, d privacyDelivery) {
	if request, ok := ctx.Value(privacyRequestKey{}).(*privacyRequest); ok {
		request.staged[d.channel+":"+d.id] = d
	}
}

// Projection can be followed by a grant or handoff failure. Count only
// responses cleared for publication, never an earlier discarded projection.
func (c *Core) commitPrivacyResponse(ctx context.Context, success bool) {
	request, _ := ctx.Value(privacyRequestKey{}).(*privacyRequest)
	if request == nil || len(request.staged) == 0 {
		return
	}
	c.privacyState.privacyMu.RLock()
	defer c.privacyState.privacyMu.RUnlock()
	stats := c.privacyState.privacyStats
	var previous uint64
	if stats != nil {
		stats.statsMu.Lock()
		previous = stats.seq
		stats.statsMu.Unlock()
	}
	for _, d := range request.staged {
		if (success || d.channel == "metadata") && c.privacyState.matchesLocked(d.revision, d.epoch) {
			c.commitPrivacyDelivery(request.generation, d)
		}
	}
	clear(request.staged)
	if stats != nil {
		stats.statsMu.Lock()
		changed := stats.seq != previous
		stats.statsMu.Unlock()
		if changed {
			c.mu.Lock()
			c.signalDomains(SnapshotDomains{Privacy: true})
			c.mu.Unlock()
		}
	}
}

func privacyOutputContext(events []protocol.OutputEvent) string {
	streams := map[string]*strings.Builder{}
	var order []string
	for _, event := range events {
		b := streams[event.Stream]
		if b == nil {
			b = &strings.Builder{}
			streams[event.Stream] = b
			order = append(order, event.Stream)
		}
		b.WriteString(event.Text)
	}
	var out strings.Builder
	for _, stream := range order {
		out.WriteString(streams[stream].String())
		out.WriteByte('\n')
	}
	return out.String()
}

func privacyScreenContext(screen *protocol.TerminalScreen) string {
	if screen == nil {
		return ""
	}
	var out strings.Builder
	for i, line := range screen.Lines {
		out.WriteString(line)
		if i >= len(screen.Wrapped) || !screen.Wrapped[i] {
			out.WriteByte('\n')
		}
	}
	return out.String()
}
func screenDigest(s *protocol.TerminalScreen) string {
	if s == nil {
		return ""
	}
	// Sequence and cursor-only updates are not new visible screens.
	b, _ := json.Marshal(struct {
		Lines      []string
		Wrapped    []bool
		Cols, Rows int
	}{s.Lines, s.Wrapped, s.Columns, s.Rows})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func (c *Core) commitPrivacyDelivery(generation uint64, d privacyDelivery) {
	c.privacyState.privacyMapper.CommitDetections(d.report)
	t := c.privacyState.privacyStats
	if t == nil {
		return
	}
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	if generation != t.generation || t.stopped {
		return
	}
	report := d.report
	key := privacyDedupKey{d.id, d.revision, d.epoch}
	var intervals []seqInterval
	if d.channel == "job_output" {
		if d.first == 0 || d.last < d.first {
			return
		}
		prior, exists := t.jobs[key]
		if !exists && len(t.jobs) >= privacyMaxJobs {
			t.incomplete()
			return
		}
		report.Hits = nil
		for _, h := range d.report.Hits {
			if !covered(prior, h.Seq) {
				report.Hits = append(report.Hits, h)
			}
		}
		intervals = mergeInterval(prior, seqInterval{d.first, d.last})
		if t.intervals-len(prior)+len(intervals) > privacyMaxIntervals {
			t.incomplete()
			return
		}
	}
	if d.channel == "terminal" {
		if d.digest == "" || t.screens[key] == d.digest {
			return
		}
		if _, exists := t.screens[key]; !exists && len(t.screens) >= 2048 {
			t.incomplete()
			return
		}
	}
	at := time.Now()
	rows := []store.PrivacyStatRow{}
	for _, h := range report.Hits {
		if h.Count > 0 {
			rows = append(rows, store.PrivacyStatRow{Day: at.Format(time.DateOnly), HostID: d.host, Channel: d.channel, Category: h.Category, Engine: h.Engine, Hits: h.Count})
		}
	}
	if !t.room(rows, at) {
		return
	}
	if d.channel == "job_output" {
		t.intervals += len(intervals) - len(t.jobs[key])
		t.jobs[key] = intervals
	}
	if d.channel == "terminal" {
		t.screens[key] = d.digest
	}
	t.add(rows, at)
	c.privacyState.privacyMapper.RecordCommittedHits(d.host, report, at)
	source := d.contextSource
	if source == "" && d.channel != "file_read" {
		source = d.id
	}
	c.privacyState.privacyMapper.RecordCommittedContexts(d.host, d.channel, source, d.contextText, report)
	// One bounded event per dimension, not one event per sensitive value.
	counts := map[[2]string]int{}
	for _, h := range report.Hits {
		counts[[2]string{h.Category, h.Engine}] += int(h.Count)
	}
	keys := make([][2]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i][0] != keys[j][0] {
			return keys[i][0] < keys[j][0]
		}
		return keys[i][1] < keys[j][1]
	})
	for _, k := range keys {
		t.event(PrivacyAirlockEvent{At: at, HostID: d.host, Direction: "out", Category: k[0], Engine: k[1], Channel: d.channel, Count: counts[k]})
	}
}
func (c *Core) commitPrivacyRestore(generation uint64, host, channel string, aliases []string, mapper *redact.Mapper) {
	mapper.CommitRestores(aliases)
	if len(aliases) == 0 || c.privacyState.privacyStats == nil {
		return
	}
	t := c.privacyState.privacyStats
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	if generation != t.generation || t.stopped {
		return
	}
	at := time.Now()
	r := store.PrivacyStatRow{Day: at.Format(time.DateOnly), HostID: host, Channel: channel, Category: "secret", Engine: "mapper", Restored: int64(len(aliases))}
	if !t.room([]store.PrivacyStatRow{r}, at) {
		return
	}
	t.add([]store.PrivacyStatRow{r}, at)
	mapper.RecordCommittedRestores(host, aliases, at)
	t.event(PrivacyAirlockEvent{At: at, HostID: host, Direction: "in", Engine: "mapper", Channel: channel, Count: len(aliases)})
}
func (c *Core) commitPrivacyDenial(generation uint64, host, channel string, err error) {
	reason := redact.DenyReason(err)
	if reason == "" || c.privacyState.privacyStats == nil {
		return
	}
	t := c.privacyState.privacyStats
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	if generation != t.generation || t.stopped {
		return
	}
	at := time.Now()
	r := store.PrivacyStatRow{Day: at.Format(time.DateOnly), HostID: host, Channel: channel, Category: "secret", Engine: "guard", Blocked: 1}
	if len(t.pendingGuards) >= 500 || !t.room([]store.PrivacyStatRow{r}, at) {
		t.incomplete()
		return
	}
	t.add([]store.PrivacyStatRow{r}, at)
	t.pendingGuards = append(t.pendingGuards, store.PrivacyGuardRecord{CreatedAt: at, HostID: host, Reason: reason, Channel: channel})
	t.event(PrivacyAirlockEvent{At: at, HostID: host, Direction: "reject", Engine: "guard", Channel: channel, Count: 1, Reason: reason})
}
func (c *Core) flushPrivacyStats() error {
	t := c.privacyState.privacyStats
	if t == nil {
		return nil
	}
	t.flushMu.Lock()
	defer t.flushMu.Unlock()
	t.statsMu.Lock()
	batch := t.pending
	guards := t.pendingGuards
	t.pending = map[privacyStatKey]store.PrivacyStatRow{}
	t.pendingGuards = nil
	t.statsMu.Unlock()
	if len(batch) == 0 && len(guards) == 0 {
		return nil
	}
	rows := make([]store.PrivacyStatRow, 0, len(batch))
	for _, r := range batch {
		rows = append(rows, r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err := c.db.FlushPrivacyStats(ctx, rows, guards)
	t.statsMu.Lock()
	defer t.statsMu.Unlock()
	if err != nil {
		// The detached batch is always retained. New keys are bounded at commit time;
		// a failed flush can briefly retain at most two bounded batches.
		for _, r := range batch {
			addStat(t.pending, r)
		}
		t.pendingGuards = append(guards, t.pendingGuards...)
		if len(t.pendingGuards) > 500 {
			t.pendingGuards = t.pendingGuards[len(t.pendingGuards)-500:]
			t.health.Incomplete = true
		}
		t.health.Status = "degraded"
		t.health.Error = "统计持久化失败，未刷盘增量仍保留在内存中"
		return err
	}
	now := time.Now()
	t.health.LastFlushAt = &now
	if !t.health.Incomplete {
		t.health.Status = "ok"
		t.health.Error = ""
	}
	return nil
}
func (c *Core) ClearPrivacyStats() error {
	t := c.privacyState.privacyStats
	t.flushMu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := c.db.ClearPrivacyStats(ctx); err != nil {
		t.statsMu.Lock()
		t.health.Status = "degraded"
		t.health.Error = "清空统计失败，原有统计已保留"
		t.statsMu.Unlock()
		t.flushMu.Unlock()
		return protocol.Fail("STORAGE_UNAVAILABLE", "清空统计失败，原有统计已保留")
	}
	// This is the linearization point. Commits completed before it are cleared;
	// requests begun in an older generation cannot flow into the new generation.
	t.statsMu.Lock()
	t.generation++
	t.reset()
	c.privacyState.privacyMapper.ClearCommittedStats()
	t.statsMu.Unlock()
	t.flushMu.Unlock()
	c.mu.Lock()
	c.signalDomains(SnapshotDomains{Privacy: true})
	c.mu.Unlock()
	return nil
}
func (c *Core) privacyStatsLoop() {
	defer c.workers.Done()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			c.privacyState.privacyStats.statsMu.Lock()
			pending := len(c.privacyState.privacyStats.pending) > 0 || len(c.privacyState.privacyStats.pendingGuards) > 0
			c.privacyState.privacyStats.statsMu.Unlock()
			if !pending {
				continue
			}
			_ = c.flushPrivacyStats()
			c.mu.Lock()
			c.signalDomains(SnapshotDomains{Privacy: true})
			c.mu.Unlock()
		}
	}
}

func privacyBucket(at time.Time) time.Time {
	// Align to the local wall clock even in timezones with a 15/45 minute offset.
	return at.Add(-time.Duration(at.Minute()%30)*time.Minute - time.Duration(at.Second())*time.Second - time.Duration(at.Nanosecond()))
}

func (c *Core) finishPrivacyStats() error {
	if c.privacyState.privacyStats != nil {
		c.privacyState.privacyStats.statsMu.Lock()
		c.privacyState.privacyStats.stopped = true
		c.privacyState.privacyStats.statsMu.Unlock()
		return c.flushPrivacyStats()
	}
	return nil
}
