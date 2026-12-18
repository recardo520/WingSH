package core

import (
	"container/heap"
	"context"
	"slices"
	"sync"
	"time"

	"wingsh/internal/output"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

// outputRuntime guards output capacity and eviction with bufferMu, and history
// reader caches with historyMu. Tasks own their output locks.
type outputRuntime struct {
	outputBytes       int
	bufferMu          sync.Mutex
	outputOrder       uint64
	outputHeap        outputHeap
	historyMu         sync.Mutex
	historyRedactions map[string]*historyRedaction
}

// Events are immutable after insertion. Readers may retain snapshots after the
// buffer lock is released; discarded slots must never be reused as byte storage.
type bufferedEvent struct {
	event protocol.OutputEvent
	order uint64
}

type eventRing struct {
	slots       []bufferedEvent
	head, count int
}

func (r *eventRing) at(i int) bufferedEvent { return r.slots[(r.head+i)%len(r.slots)] }
func (r *eventRing) push(e bufferedEvent) {
	if r.count == len(r.slots) {
		slots := make([]bufferedEvent, max(16, 2*r.count))
		for i := 0; i < r.count; i++ {
			slots[i] = r.at(i)
		}
		r.slots, r.head = slots, 0
	}
	r.slots[(r.head+r.count)%len(r.slots)] = e
	r.count++
}
func (r *eventRing) pop() protocol.OutputEvent {
	e := r.slots[r.head].event
	r.slots[r.head] = bufferedEvent{}
	r.head = (r.head + 1) % len(r.slots)
	r.count--
	if r.count == 0 {
		r.slots, r.head = nil, 0
	}
	return e
}

type outputHeap []*task

func (h outputHeap) Len() int           { return len(h) }
func (h outputHeap) Less(i, j int) bool { return h[i].oldestOrder < h[j].oldestOrder }
func (h outputHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].heapIndex = i; h[j].heapIndex = j }
func (h *outputHeap) Push(v any) {
	t := v.(*task)
	t.heapIndex = len(*h)
	t.inHeap = true
	*h = append(*h, t)
}
func (h *outputHeap) Pop() any {
	a := *h
	t := a[len(a)-1]
	a[len(a)-1] = nil
	*h = a[:len(a)-1]
	t.inHeap = false
	return t
}

type privacyStamp struct {
	host     string
	revision int64
	epoch    uint64
}

func (c *Core) Output(p protocol.ListParams, gui bool) (protocol.OutputPage, error) {
	return c.outputContext(c.ctx, p, gui)
}
func (c *Core) outputContext(ctx context.Context, p protocol.ListParams, gui bool) (protocol.OutputPage, error) {
	ctx, releaseAliases := privacyAliasContext(ctx)
	defer releaseAliases()
	if gui {
		return c.outputSnapshot(ctx, p, true, &privacyStamp{})
	}
	for attempt := 0; attempt < 3; attempt++ {
		var stamp privacyStamp
		page, err := c.outputSnapshot(ctx, p, gui, &stamp)
		if err != nil && asError(err).Code == "REDACTION_ALIAS_EXPIRED" {
			continue
		}
		c.privacyState.privacyMu.RLock()
		valid := stamp.host == "" || c.privacyState.matchesLocked(stamp.revision, stamp.epoch)
		if valid {
			defer c.privacyState.privacyMu.RUnlock()
			c.mu.Lock()
			allowed := gui || stamp.host == "" || c.allowed(stamp.host)
			c.mu.Unlock()
			if !allowed {
				return protocol.OutputPage{}, protocol.Fail("PERMISSION_DENIED", "此主机禁止 AI 访问")
			}
			return page, err
		}
		c.privacyState.privacyMu.RUnlock()
	}
	return protocol.OutputPage{}, protocol.Fail("REDACTION_CONFIG_CHANGED", "隐私配置或映射持续变化，请重试读取")
}

// Live output is already masked before buffering. Recheck archived and
// cached text against newly enrolled literals as well, before delivery.
func maskSecretEvents(f *redact.SecretFilter, events []protocol.OutputEvent) {
	if f == nil {
		return
	}
	streams := map[string]*redact.SecretStream{}
	last := map[string]int{}
	for i, e := range events {
		last[e.Stream] = i
	}
	for i, e := range events {
		stream := streams[e.Stream]
		if stream == nil {
			stream = &redact.SecretStream{}
			streams[e.Stream] = stream
		}
		events[i].Text = string(stream.Push(f, []byte(e.Text), last[e.Stream] == i))
		events[i].Data = nil
	}
}

func (c *Core) outputSnapshot(ctx context.Context, p protocol.ListParams, gui bool, stamp *privacyStamp) (page protocol.OutputPage, failure error) {
	defer func() {
		if f := c.secrets.filter(stamp.host); f != nil && failure == nil {
			page.Events = slices.Clone(page.Events)
			maskSecretEvents(f, page.Events)
		}
	}()
	return c.readOutputSnapshot(ctx, p, gui, stamp)
}

func (c *Core) readOutputSnapshot(ctx context.Context, p protocol.ListParams, gui bool, stamp *privacyStamp) (protocol.OutputPage, error) {
	scope, err := c.workspaceHostSet(p.WorkspaceID)
	if err != nil {
		return protocol.OutputPage{}, err
	}
	c.mu.Lock()
	j, err := c.job(p.ID)
	err = c.jobAccessError(j, err, gui, scope)
	t := c.jobState.tasks[p.ID]
	c.mu.Unlock()
	if err != nil {
		return protocol.OutputPage{}, err
	}
	if p.Raw && c.secrets.filter(j.HostID) != nil {
		return protocol.OutputPage{}, secretDenied()
	}
	initialPrivacy := c.requestPrivacy(ctx, j.HostID)
	stamp.host, stamp.revision, stamp.epoch = j.HostID, initialPrivacy.config.Revision, initialPrivacy.epoch

	var logStatus *protocol.OutputLogStatus
	if c.db != nil {
		status, e := c.db.OutputLogStatus(ctx, p.ID)
		if e != nil {
			return protocol.OutputPage{}, e
		}
		if status.State != "unretained" || t == nil {
			// A final job state can precede the archive's final commit. Keep
			// using the complete live buffer until persistence catches up.
			if t == nil || j.Terminal() && !status.Pending && status.State != "recording" {
				return c.persistentOutput(ctx, p, j, gui, stamp)
			}
			t.outputMu.Lock()
			first := t.seq + 1
			if t.output.count > 0 {
				first = t.output.at(0).event.Seq
			}
			t.outputMu.Unlock()
			if p.After < first-1 {
				if status.MissingFrom != 0 && p.After >= status.CommittedSeq && !status.Pending {
					e := protocol.Fail("CURSOR_EXPIRED", "此段输出未保存且已离开内存窗口")
					e.Details["first_available_seq"] = first
					return protocol.OutputPage{}, e
				}
				return c.persistentOutput(ctx, p, j, gui, stamp)
			}
			// Live reads remain available when persistence fails. Disk pages
			// serve only older cursors and finished jobs.
			logStatus = &status
		}
	}
	if t == nil {
		return protocol.OutputPage{}, protocol.Fail("OUTPUT_NOT_RETAINED", "输出已超出内存保留窗口或应用已重启")
	}
	privacy := c.requestPrivacy(ctx, j.HostID)
	stamp.host, stamp.revision, stamp.epoch = j.HostID, privacy.config.Revision, privacy.epoch
	if !gui && privacy.config.Enabled() {
		if p.Raw {
			return protocol.OutputPage{}, protocol.Fail("PERMISSION_DENIED", "开启脱敏的任务禁止读取原始字节")
		}
		page, e := c.redactedOutput(ctx, t, j, p, privacy)
		if e != nil && logStatus != nil && asError(e).Code == "REDACTION_CONTEXT_LOST" {
			// A reader arriving after memory rollover can reconstruct verified
			// context from disk instead of starting redaction in the middle.
			return c.persistentOutput(ctx, p, j, gui, stamp)
		}
		page.Log = logStatus
		return page, e
	}
	t.outputMu.Lock()
	defer t.outputMu.Unlock()
	page := protocol.OutputPage{Log: logStatus, PrivacyRevision: privacy.config.Revision, PrivacyEpoch: privacy.epoch, Events: []protocol.OutputEvent{}, LastSeq: t.seq, NextAfter: p.After, FirstAvailableSeq: t.seq + 1}
	if t.output.count > 0 {
		page.FirstAvailableSeq = t.output.at(0).event.Seq
	}
	if p.After > t.seq {
		return page, protocol.Fail("INVALID_ARGUMENT", "游标超过当前输出末尾")
	}
	if p.After < page.FirstAvailableSeq-1 {
		e := protocol.Fail("CURSOR_EXPIRED", "输出已超出内存保留窗口")
		e.Details["first_available_seq"] = page.FirstAvailableSeq
		return page, e
	}
	size := 0
	// Retained event sequences are contiguous: cursor lookup needs no scan.
	start := int(p.After + 1 - page.FirstAvailableSeq)
	for i := start; i < t.output.count; i++ {
		ev := t.output.at(i).event
		if size+len(ev.Data) > 64<<10 || len(page.Events) >= 128 {
			page.HasMore = true
			break
		}
		copy := ev
		if !p.Raw {
			copy.Data = nil
		}
		page.Events = append(page.Events, copy)
		size += len(ev.Data)
		page.NextAfter = ev.Seq
	}
	if !gui {
		t.delivered = max(t.delivered, page.NextAfter)
	}
	page.DeliveredThrough = t.delivered
	return page, nil
}

func (c *Core) redactedOutput(ctx context.Context, t *task, j protocol.Job, p protocol.ListParams, privacy privacyState) (protocol.OutputPage, error) {
	t.redactMu.Lock()
	defer t.redactMu.Unlock()
	filter := c.secrets.filter(j.HostID)
	if t.secretProjection != filter || t.redactStream == nil || t.redactRevision != privacy.config.Revision || t.redactEpoch != privacy.epoch || t.redactVersion != privacy.engine.CacheVersion() {
		t.secretProjection = filter
		t.redactStream = redact.NewStream(privacy.engine)
		t.redactRevision = privacy.config.Revision
		t.redactEpoch = privacy.epoch
		t.redactVersion = privacy.engine.CacheVersion()
	}
	cache := t.redactStream
	cache.Engine = privacy.engine
	t.outputMu.Lock()
	first := t.seq + 1
	if t.output.count > 0 {
		first = t.output.at(0).event.Seq
	}
	events := make([]protocol.OutputEvent, 0, t.output.count)
	for i := 0; i < t.output.count; i++ {
		ev := t.output.at(i).event
		if ev.Seq > cache.Last {
			events = append(events, ev)
		}
	}
	t.outputMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, protocol.PrivacyReadTimeout)
	defer cancel()
	maskSecretEvents(filter, events)
	modelCalls := cache.ModelCalls
	if err := cache.AppendContext(ctx, events, first, j.Terminal()); err != nil {
		// Append may already have consumed bytes before inference failed. As
		// with an archive reader, rebuild only from verified contiguous input.
		t.redactStream = nil
		return protocol.OutputPage{}, err
	}
	page, err := c.privateOutputPage(ctx, cache, modelCalls, first, j, p.After, privacy)
	if err != nil {
		if asError(err).Code == "REDACTION_ALIAS_EXPIRED" {
			t.redactStream = nil
		}
		return protocol.OutputPage{}, err
	}
	t.outputMu.Lock()
	page.DeliveredThrough = recordOutputDelivery(t, &page)
	t.outputMu.Unlock()
	return page, nil
}

// A client-supplied cursor is not delivery evidence. A preparation response
// may point beyond the classified prefix, but cannot acknowledge that suffix.
// Caller holds t.outputMu when a live task exists.
func recordOutputDelivery(t *task, page *protocol.OutputPage) uint64 {
	delivered := page.NextAfter
	if page.Redacted && len(page.Events) == 0 {
		delivered = 0
	}
	if t != nil {
		t.delivered = max(t.delivered, delivered)
		delivered = t.delivered
	}
	if page.Redacted {
		delivered = min(delivered, page.PreparedThrough)
	}
	return delivered
}

// Live and archived readers differ in how they rebuild context, not in what
// can be disclosed or counted. A cache hit must still check model health.
func (c *Core) privateOutputPage(ctx context.Context, stream *redact.Stream, before, first uint64, j protocol.Job, after uint64, privacy privacyState) (protocol.OutputPage, error) {
	if privacy.config.Mode == "rules+model" && stream.ModelCalls == before {
		if err := c.checkPrivacyModel(ctx); err != nil {
			return protocol.OutputPage{}, err
		}
	}
	page, report, err := stream.PageWithReport(after, first)
	if err != nil {
		return protocol.OutputPage{}, err
	}
	page.PrivacyRevision, page.PrivacyEpoch = privacy.config.Revision, privacy.epoch
	if len(page.Events) > 0 {
		c.stagePrivacy(ctx, privacyDelivery{host: j.HostID, channel: "job_output", id: j.ID, revision: privacy.config.Revision, epoch: privacy.epoch, report: report, contextText: privacyOutputContext(page.Events), first: after + 1, last: page.NextAfter})
	}
	return page, nil
}

// Serialize the last decoder flush with late SSH writes, without holding
// Core.mu or taking the global output budget lock during decoding.
func (c *Core) sealOutput(t *task, complete bool) {
	t.decodeMu.Lock()
	defer t.decodeMu.Unlock()
	t.outputSealed = true
	for stream, mask := range t.secretStreams {
		if b := mask.Finish(c.secrets.filter(t.host.ID), complete); len(b) > 0 {
			c.appendFilteredOutput(t, stream, b)
		}
	}
	t.secretStreams = nil
	for stream, decoder := range t.decoders {
		text, invalid := decoder.Finish()
		if text != "" || invalid {
			c.outputState.appendEvent(t, protocol.OutputEvent{Stream: stream, Text: text, DecodeError: invalid})
		}
	}
	t.decoders = nil
}

func (c *Core) appendOutput(t *task, stream string, b []byte) {
	// Decoding is per task, outside the global buffer budget lock.
	t.decodeMu.Lock()
	defer t.decodeMu.Unlock()
	if t.outputSealed {
		return
	}
	filter := c.secrets.filter(t.host.ID)
	if filter != nil || t.secretStreams != nil {
		if t.secretStreams == nil {
			t.secretStreams = map[string]*redact.SecretStream{}
		}
		if t.secretStreams[stream] == nil {
			t.secretStreams[stream] = &redact.SecretStream{}
		}
		b = t.secretStreams[stream].Push(filter, b, false)
		if len(b) == 0 {
			return
		}
	}
	c.appendFilteredOutput(t, stream, b)
}
func (c *Core) appendFilteredOutput(t *task, stream string, b []byte) {
	if t.decoders == nil {
		t.decoders = map[string]*output.Decoder{}
	}
	decoder := t.decoders[stream]
	if decoder == nil {
		decoder = &output.Decoder{}
		t.decoders[stream] = decoder
	}
	text, invalid := decoder.Write(b)
	c.outputState.appendEvent(t, protocol.OutputEvent{Stream: stream, Data: append([]byte(nil), b...), Text: text, DecodeError: invalid})
}

func (c *Core) appendEvent(t *task, event protocol.OutputEvent) {
	t.decodeMu.Lock()
	defer t.decodeMu.Unlock()
	if !t.outputSealed {
		c.outputState.appendEvent(t, event)
	}
}

func (s *outputRuntime) appendEvent(t *task, event protocol.OutputEvent) {
	s.bufferMu.Lock()
	defer s.bufferMu.Unlock()
	t.outputMu.Lock()
	t.seq++
	event.Seq = t.seq
	if event.ReceivedAt.IsZero() {
		event.ReceivedAt = time.Now().UTC()
	}
	if t.outputLog != nil {
		t.outputLog.Append(event)
	}
	s.outputOrder++
	t.output.push(bufferedEvent{event: event, order: s.outputOrder})
	cost := outputCost(event)
	t.bytes += cost
	s.outputBytes += cost
	if !t.inHeap {
		t.oldestOrder = t.output.at(0).order
		heap.Push(&s.outputHeap, t)
	}
	for t.bytes > 32<<20 || t.output.count > 32768 {
		s.dropOldestLocked(t)
	}
	t.outputMu.Unlock()
	for s.outputBytes > 256<<20 && len(s.outputHeap) > 0 {
		oldest := s.outputHeap[0]
		oldest.outputMu.Lock()
		s.dropOldestLocked(oldest)
		oldest.outputMu.Unlock()
	}
}

func outputCost(e protocol.OutputEvent) int { return len(e.Data) + len(e.Text) + 128 }

// Requires bufferMu and this task's outputMu, in that order.
func (s *outputRuntime) dropOldestLocked(t *task) {
	cost := outputCost(t.output.pop())
	t.bytes -= cost
	s.outputBytes -= cost
	if t.output.count == 0 {
		heap.Remove(&s.outputHeap, t.heapIndex)
	} else {
		t.oldestOrder = t.output.at(0).order
		heap.Fix(&s.outputHeap, t.heapIndex)
	}
}

func (c *Core) discardOutput(t *task) { c.outputState.discard(t) }

func (s *outputRuntime) discard(t *task) {
	s.bufferMu.Lock()
	defer s.bufferMu.Unlock()
	t.outputMu.Lock()
	defer t.outputMu.Unlock()
	if t.inHeap {
		heap.Remove(&s.outputHeap, t.heapIndex)
	}
	s.outputBytes -= t.bytes
	t.bytes = 0
	t.output = eventRing{}
}
