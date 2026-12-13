package core

import (
	"slices"
	"time"

	"wingsh/internal/protocol"
)

const (
	maxRunningJobs        = 8
	maxRunningPerEndpoint = 2
)

// Core.mu protects the entire scheduler. Only non-empty queues have an entry
// in hosts, so there is no second membership index to keep in sync.
type jobScheduler struct {
	ready      map[string][]*task
	hosts      []string
	scheduling bool
	reschedule bool
}

func (s *jobScheduler) enqueueLocked(t *task) {
	if t.queued {
		return
	}
	key := endpoint(t.host)
	if len(s.ready[key]) == 0 {
		s.hosts = append(s.hosts, key)
	}
	s.ready[key] = append(s.ready[key], t)
	t.queued = true
}

func (s *jobScheduler) removeLocked(t *task) {
	if !t.queued {
		return
	}
	key := endpoint(t.host)
	q := s.ready[key]
	i := slices.Index(q, t)
	q = slices.Delete(q, i, i+1)
	t.queued = false
	if len(q) > 0 {
		s.ready[key] = q
		return
	}
	delete(s.ready, key)
	i = slices.Index(s.hosts, key)
	s.hosts = slices.Delete(s.hosts, i, i+1)
}

// A pass-local budget is valid only while Core.mu remains held. Busy workers
// still consume capacity during cancellation and final persistence.
type jobSlots struct {
	total       int
	perEndpoint map[string]int
}

func (s *jobRuntime) slotsLocked() jobSlots {
	slots := jobSlots{perEndpoint: make(map[string]int)}
	for _, t := range s.active {
		if t.busy {
			slots.total++
			slots.perEndpoint[endpoint(t.host)]++
		}
	}
	return slots
}

// Round robin across endpoints, FIFO within each endpoint. A rejected slot
// ends the pass because recording its outcome releases the registry lock.
func (s *jobScheduler) nextLocked(slots *jobSlots) *task {
	if slots.total >= maxRunningJobs {
		return nil
	}
	for remaining := len(s.hosts); remaining > 0; remaining-- {
		key := s.hosts[0]
		s.hosts[0] = ""
		s.hosts = s.hosts[1:]
		q := s.ready[key]
		var selected *task
		for len(q) > 0 {
			t := q[0]
			if t.job.State == "queued" && slots.perEndpoint[key] >= maxRunningPerEndpoint {
				break
			}
			t.queued = false
			q[0] = nil
			q = q[1:]
			if t.job.State == "queued" {
				selected = t
				slots.total++
				slots.perEndpoint[key]++
				break
			}
		}
		if len(q) > 0 {
			s.ready[key] = q
			s.hosts = append(s.hosts, key)
		} else {
			delete(s.ready, key)
		}
		if selected != nil {
			return selected
		}
	}
	return nil
}

// Platform sleep hooks and durable rejections can release Core.mu. Nested
// calls request another pass instead of running a second dispatcher.
func (c *Core) schedule() {
	s := &c.jobState.scheduler
	if s.scheduling {
		s.reschedule = true
		return
	}
	s.scheduling = true
	defer func() { s.scheduling, s.reschedule = false, false }()
pass:
	for {
		s.reschedule = false
		slots := c.jobState.slotsLocked()
		c.updateSleep(slots.total != 0)
		if s.reschedule {
			continue
		}
		if c.closed || c.storageError != "" {
			return
		}
		for {
			t := s.nextLocked(&slots)
			if t == nil {
				break
			}
			if err := c.startQueuedLocked(t); err != nil {
				return
			}
			if !t.busy {
				continue pass
			}
		}
		c.updateSleep(slots.total != 0)
		if !s.reschedule {
			return
		}
	}
}

func (c *Core) startQueuedLocked(t *task) error {
	lc := c.connectionState.connections[t.job.ConnectionID]
	switch {
	case !c.grantAllows(t):
		return c.transitionUnstarted(t, "cancelled", "approval_grant_expired", nil, "approval_grant_expired")
	case (!c.allowed(t.job.HostID) && !desktopFileTask(t)) || lc == nil || lc.conn == nil || !lc.conn.Alive() || !c.trustMatches(t):
		failure := protocol.Fail("CONNECTION_UNAVAILABLE", "执行前权限、指纹或连接已失效")
		return c.transitionUnstarted(t, "failed", "", failure, "start_precondition_failed")
	case !t.job.ApprovalExpiresAt.IsZero() && time.Now().After(t.job.ApprovalExpiresAt):
		return c.transitionUnstarted(t, "expired", "", nil, "approval_expired")
	}
	t.prepareLocked()
	c.workers.Add(1)
	go c.run(t, lc.conn)
	return nil
}
