package core

import (
	"container/heap"
	"slices"
	"time"

	"wingsh/internal/protocol"
)

func (c *Core) taskChanged(t *task) chan struct{} {
	if t.changed == nil {
		t.changed = make(chan struct{})
	}
	return t.changed
}
func (c *Core) signalTask(t *task) { close(c.taskChanged(t)); t.changed = make(chan struct{}) }

const maxPendingActivities = 1024

func (c *Core) wakeAudit() {
	select {
	case c.jobState.auditWake <- struct{}{}:
	default:
	}
}

// Running cancellation signals are delivered before slow audit storage.
// Per-task persistence requests coalesce in a map bounded by active tasks, so
// queue pressure never silently drops a task state transition.
func (c *Core) queueTaskAudit(t *task, event string) error {
	if c.closed {
		return protocol.Fail("STORAGE_UNAVAILABLE", "应用正在退出，取消信号已递送，审计未确认")
	}
	c.jobState.pendingTaskAudits[t.job.ID] = event
	c.wakeAudit()
	return nil
}

func (c *Core) queueActivityAudit(activity protocol.Activity) error {
	if c.closed {
		return protocol.Fail("STORAGE_UNAVAILABLE", "应用正在退出，取消信号已递送，审计未确认")
	}
	if len(c.jobState.pendingActivities) >= maxPendingActivities {
		c.storageError = "取消审计队列已满；取消信号已递送，审计未确认"
		c.signalDomains(SnapshotDomains{Jobs: true})
		return protocol.Fail("STORAGE_UNAVAILABLE", c.storageError)
	}
	c.jobState.pendingActivities = append(c.jobState.pendingActivities, activity)
	c.wakeAudit()
	return nil
}

func (c *Core) drainAudits() {
	for {
		c.mu.Lock()
		var jobID, event string
		for id, ev := range c.jobState.pendingTaskAudits {
			jobID, event = id, ev
			delete(c.jobState.pendingTaskAudits, id)
			break
		}
		if jobID != "" {
			if t := c.jobState.tasks[jobID]; t != nil {
				if err := c.save(t, event, nil); err != nil {
					t.cancelAuditFailed = true
					c.jobState.auditErr = err
					c.signalTask(t)
					c.signalDomains(SnapshotDomains{Jobs: true})
				}
			}
			c.mu.Unlock()
			continue
		}
		if len(c.jobState.pendingActivities) > 0 {
			activity := c.jobState.pendingActivities[0]
			c.jobState.pendingActivities = c.jobState.pendingActivities[1:]
			if len(c.jobState.pendingActivities) == 0 {
				c.jobState.pendingActivities = nil
			}
			c.mu.Unlock()
			if err := c.db.Activity(activity); err != nil {
				c.mu.Lock()
				c.storageError = err.Error()
				c.jobState.auditErr = err
				c.signalDomains(SnapshotDomains{Jobs: true})
				c.mu.Unlock()
			}
			continue
		}
		c.mu.Unlock()
		return
	}
}

func (c *Core) auditLoop() {
	defer c.workers.Done()
	for {
		select {
		case <-c.jobState.auditWake:
			c.drainAudits()
		case <-c.ctx.Done():
			c.drainAudits()
			return
		}
	}
}

type taskDeadline struct {
	task      *task
	at        time.Time
	retention bool
	index     int
}
type deadlineHeap []*taskDeadline

func (h deadlineHeap) Len() int           { return len(h) }
func (h deadlineHeap) Less(i, j int) bool { return h[i].at.Before(h[j].at) }
func (h deadlineHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i]; h[i].index = i; h[j].index = j }
func (h *deadlineHeap) Push(v any)        { d := v.(*taskDeadline); d.index = len(*h); *h = append(*h, d) }
func (h *deadlineHeap) Pop() any {
	a := *h
	d := a[len(a)-1]
	a[len(a)-1] = nil
	*h = a[:len(a)-1]
	return d
}

func (c *Core) track(t *task) {
	if t.job.Terminal() {
		c.retire(t)
		return
	}
	c.jobState.trackLocked(t)
}

func (s *jobRuntime) trackLocked(t *task) {
	s.active[t.job.ID] = t
	if !t.job.ApprovalExpiresAt.IsZero() {
		d := &taskDeadline{task: t, at: t.job.ApprovalExpiresAt}
		t.approvalDeadline = d
		heap.Push(&s.deadlines, d)
	}
	if t.job.State == "queued" {
		s.scheduler.enqueueLocked(t)
	}
}

func (c *Core) retire(t *task) {
	if t.busy || t.retired || !t.job.Terminal() {
		return
	}
	evicted := c.jobState.retireLocked(t)
	if f := t.job.FileApply; f != nil && f.UploadID != "" && !t.commitFailed {
		c.workers.Add(1)
		go func() { defer c.workers.Done(); c.releaseUploadPayload(f.UploadID) }()
	}
	if t.outputLog != nil {
		t.outputMu.Lock()
		last := t.seq
		t.outputMu.Unlock()
		complete := t.job.State != "unknown"
		t.outputLog.Finish(last, complete)
	}
	if evicted != nil {
		c.discardOutput(evicted)
	}
}

func (s *jobRuntime) retireLocked(t *task) *task {
	delete(s.active, t.job.ID)
	s.scheduler.removeLocked(t)
	t.retired = true
	t.script = ""
	t.execution.Env = nil
	if d := t.approvalDeadline; d != nil {
		heap.Remove(&s.deadlines, d.index)
		t.approvalDeadline = nil
	}
	d := &taskDeadline{task: t, at: time.Now().Add(10 * time.Minute), retention: true}
	t.retentionDeadline = d
	heap.Push(&s.deadlines, d)
	s.recent = append(s.recent, t)
	if len(s.recent) > 256 {
		old := s.recent[0]
		s.forgetLocked(old)
		return old
	}
	return nil
}

// History deletion, TTL and capacity eviction must release the same references.
func (s *jobRuntime) forgetLocked(t *task) {
	if d := t.retentionDeadline; d != nil {
		heap.Remove(&s.deadlines, d.index)
		t.retentionDeadline = nil
	}
	if i := slices.Index(s.recent, t); i == 0 {
		s.recent[0] = nil
		s.recent = s.recent[1:]
	} else if i > 0 {
		s.recent = slices.Delete(s.recent, i, i+1)
	}
	if s.tasks[t.job.ID] == t {
		delete(s.tasks, t.job.ID)
	}
}

func (c *Core) forget(t *task) {
	c.jobState.forgetLocked(t)
	c.discardOutput(t)
}

func (c *Core) expire(now time.Time) {
	for len(c.jobState.deadlines) > 0 && !c.jobState.deadlines[0].at.After(now) {
		d := heap.Pop(&c.jobState.deadlines).(*taskDeadline)
		t := d.task
		if d.retention {
			t.retentionDeadline = nil
			c.forget(t)
			continue
		}
		t.approvalDeadline = nil
		if !t.finalizing && (t.job.State == "pending_approval" || t.job.State == "queued") {
			if err := c.transitionUnstarted(t, "expired", "", nil, "approval_expired"); err != nil {
				return
			}
		}
	}
}
