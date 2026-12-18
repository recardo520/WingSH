package core

import (
	"context"
	"sync"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

const historyCacheBytes = 2 << 20
const historyContextBytes = 128 << 10

type historyCost struct {
	seq   uint64
	bytes int
}
type historyRedaction struct {
	filter   *redact.SecretFilter
	gate     sync.Mutex
	used     time.Time // protected by historyMu
	stream   *redact.Stream
	revision int64
	epoch    uint64
	version  string
	costs    []historyCost
	bytes    int
}

// Cache ownership is separate from active tasks. Each entry has a strict byte
// budget; an evicted/invalidated entry rebuilds incrementally from sequence one.
func (c *Core) historyCache(id string) (*historyRedaction, error) {
	return c.outputState.historyCache(id)
}

func (s *outputRuntime) historyCache(id string) (*historyRedaction, error) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	if s.historyRedactions == nil {
		s.historyRedactions = map[string]*historyRedaction{}
	}
	now := time.Now()
	for key, v := range s.historyRedactions {
		if now.Sub(v.used) > 5*time.Minute && v.gate.TryLock() {
			delete(s.historyRedactions, key)
			v.gate.Unlock()
		}
	}
	if v := s.historyRedactions[id]; v != nil {
		if !v.gate.TryLock() {
			return nil, protocol.Fail("RESOURCE_BUSY", "此历史输出正在读取，请稍后继续")
		}
		v.used = now
		return v, nil
	}
	if len(s.historyRedactions) >= 8 {
		var oldest *historyRedaction
		var key string
		for k, v := range s.historyRedactions {
			if !v.gate.TryLock() {
				continue
			}
			if oldest == nil || v.used.Before(oldest.used) {
				if oldest != nil {
					oldest.gate.Unlock()
				}
				oldest = v
				key = k
			} else {
				v.gate.Unlock()
			}
		}
		if oldest == nil {
			return nil, protocol.Fail("QUOTA_EXCEEDED", "历史脱敏并发读取已达上限")
		}
		delete(s.historyRedactions, key)
		oldest.gate.Unlock()
	}
	v := &historyRedaction{used: now}
	v.gate.Lock()
	s.historyRedactions[id] = v
	return v, nil
}

func (h *historyRedaction) trim(after uint64) {
	// Keep context behind the read cursor for page-boundary rechecks, while the
	// stream retains unresolved multiline/ANSI state independently.
	drop, bytes := 0, h.bytes
	for drop < len(h.costs) && h.costs[drop].seq <= after && bytes-h.costs[drop].bytes >= historyContextBytes {
		bytes -= h.costs[drop].bytes
		drop++
	}
	if drop > 0 {
		first := h.costs[drop-1].seq + 1
		h.stream.DiscardBefore(first)
		h.costs = append([]historyCost(nil), h.costs[drop:]...)
		h.bytes = bytes
	}
}

func (c *Core) persistentOutput(ctx context.Context, p protocol.ListParams, j protocol.Job, gui bool, stamp *privacyStamp) (protocol.OutputPage, error) {
	privacy := c.requestPrivacy(ctx, j.HostID)
	stamp.host, stamp.revision, stamp.epoch = j.HostID, privacy.config.Revision, privacy.epoch
	if !gui && privacy.config.Enabled() && p.Raw {
		return protocol.OutputPage{}, protocol.Fail("PERMISSION_DENIED", "开启脱敏的任务禁止读取原始字节")
	}
	page, err := c.db.ReadOutput(ctx, j.ID, j.HostID, p.After)
	if err != nil {
		return page, err
	}
	if !gui && privacy.config.Enabled() && page.Log.State != "pruned" && page.Log.State != "unretained" {
		h, e := c.historyCache(j.ID)
		if e != nil {
			return protocol.OutputPage{}, e
		}
		defer h.gate.Unlock()
		filter := c.secrets.filter(j.HostID)
		if h.filter != filter || h.stream == nil || h.revision != privacy.config.Revision || h.epoch != privacy.epoch || h.version != privacy.engine.CacheVersion() || p.After+1 < h.stream.First {
			h.filter = filter
			h.stream = redact.NewStream(privacy.engine)
			h.costs = nil
			h.bytes = 0
			h.revision = privacy.config.Revision
			h.epoch = privacy.epoch
			h.version = privacy.engine.CacheVersion()
		}
		h.stream.Engine = privacy.engine
		bounded, cancel := context.WithTimeout(ctx, protocol.PrivacyReadTimeout)
		defer cancel()
		// Never attempt a whole-history replay in a single model request. A caller
		// receives an explicit preparation state when its cursor is still ahead.
		modelCalls := h.stream.ModelCalls
		for attempt := 0; attempt < 4 && h.stream.Safe <= p.After; attempt++ {
			more, e := c.db.ReadOutput(bounded, j.ID, j.HostID, h.stream.Last)
			if e != nil {
				return protocol.OutputPage{}, e
			}
			h.trim(min(p.After, h.stream.Safe))
			for _, ev := range more.Events {
				cost := len(ev.Text) + 128
				if h.bytes+cost > historyCacheBytes {
					return protocol.OutputPage{}, protocol.Fail("QUOTA_EXCEEDED", "历史脱敏缓存达到上限，未返回未经校验的输出")
				}
				h.costs = append(h.costs, historyCost{ev.Seq, cost})
				h.bytes += cost
			}
			// A missing suffix is not a logical EOF: an unfinished secret must remain
			// masked/pending instead of being finalized across an unknown gap.
			final := more.Log.State == "complete" && more.NextAfter == more.Log.CommittedSeq
			maskSecretEvents(filter, more.Events)
			if e = h.stream.AppendContext(bounded, more.Events, h.stream.First, final); e != nil {
				// Processing can mutate stream state before reporting a model
				// failure. A retry must reconstruct verified context from disk.
				h.stream, h.costs, h.bytes = nil, nil, 0
				return protocol.OutputPage{}, e
			}
			if h.stream.Safe > p.After || !more.HasMore {
				break
			}
		}
		if p.After > h.stream.Last {
			if privacy.config.Mode == "rules+model" && h.stream.ModelCalls == modelCalls {
				if err := c.checkPrivacyModel(bounded); err != nil {
					return protocol.OutputPage{}, err
				}
			}
			page.Events = []protocol.OutputEvent{}
			page.NextAfter = p.After
			page.HasMore = false
			page.Preparing = true
		} else {
			redacted, e := c.privateOutputPage(bounded, h.stream, modelCalls, h.stream.First, j, p.After, privacy)
			if e != nil {
				if asError(e).Code == "REDACTION_ALIAS_EXPIRED" {
					h.stream, h.costs, h.bytes = nil, nil, 0
				}
				return protocol.OutputPage{}, e
			}
			page.Events, page.NextAfter = redacted.Events, redacted.NextAfter
			page.ModelPartial = redacted.ModelPartial
			page.HasMore = redacted.HasMore || page.NextAfter < page.Log.CommittedSeq && len(page.Events) > 0
			page.Preparing = len(page.Events) == 0 && (h.stream.Safe < page.Log.CommittedSeq || page.Log.Pending)
		}
		page.PreparedThrough = h.stream.Safe
		page.Redacted = true
		h.trim(min(page.NextAfter, h.stream.Safe))
	} else if !p.Raw {
		for i := range page.Events {
			page.Events[i].Data = nil
		}
	}
	page.PrivacyRevision = privacy.config.Revision
	page.PrivacyEpoch = privacy.epoch
	// Purge authorization belongs to the main database, including during the
	// short interval before asynchronous physical cleanup has completed.
	current, e := c.db.JobContext(ctx, j.ID)
	c.mu.Lock()
	e = c.jobAccessError(current, e, gui, nil)
	if t := c.jobState.tasks[j.ID]; t != nil && e == nil {
		t.outputMu.Lock()
		page.DeliveredThrough = t.delivered
		if !gui {
			page.DeliveredThrough = recordOutputDelivery(t, &page)
		}
		t.outputMu.Unlock()
	} else if !gui {
		page.DeliveredThrough = recordOutputDelivery(nil, &page)
	} else {
		page.DeliveredThrough = current.DeliveredThrough
	}
	c.mu.Unlock()
	if e != nil {
		return protocol.OutputPage{}, e
	}
	return page, nil
}

func (c *Core) OutputLogPolicy() protocol.OutputLogPolicy { return c.db.OutputLogPolicy() }
func (c *Core) SaveOutputLogPolicy(p protocol.OutputLogPolicy) error {
	return c.db.SaveOutputLogPolicy(p)
}
