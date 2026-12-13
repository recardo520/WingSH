package core

import "wingsh/internal/protocol"

type SnapshotDomains struct {
	Hosts       bool `json:"hosts,omitempty"`
	Connections bool `json:"connections,omitempty"`
	Jobs        bool `json:"jobs,omitempty"`
	Workspaces  bool `json:"workspaces,omitempty"`
	Terminals   bool `json:"terminals,omitempty"`
	Privacy     bool `json:"privacy,omitempty"`
}

type DesktopChanges struct {
	Seq      uint64                           `json:"seq"`
	Full     bool                             `json:"full,omitempty"`
	Domains  SnapshotDomains                  `json:"domains"`
	Progress map[string]protocol.FileEvidence `json:"progress,omitempty"`
}

// All producers hold c.mu. Unknown/cross-domain changes supersede narrower reads.
func (c *Core) signal() {
	c.desktopChanges = DesktopChanges{Full: true}
	c.wakeObservers()
}

func (c *Core) signalDomains(d SnapshotDomains) {
	p := &c.desktopChanges.Domains
	p.Hosts = p.Hosts || d.Hosts
	p.Connections = p.Connections || d.Connections
	p.Jobs = p.Jobs || d.Jobs
	p.Workspaces = p.Workspaces || d.Workspaces
	p.Terminals = p.Terminals || d.Terminals
	p.Privacy = p.Privacy || d.Privacy
	if d.Jobs {
		c.desktopChanges.Progress = nil
	}
	c.wakeObservers()
}

func (c *Core) signalProgress(id string, evidence protocol.FileEvidence) {
	p := &c.desktopChanges
	if !p.Full && !p.Domains.Jobs {
		// Bound memory even without an attached desktop. Overflow reads the job page once.
		if _, exists := p.Progress[id]; !exists && len(p.Progress) >= 200 {
			c.signalDomains(SnapshotDomains{Jobs: true})
			return
		}
		if p.Progress == nil {
			p.Progress = make(map[string]protocol.FileEvidence)
		}
		p.Progress[id] = evidence
	}
	c.wakeObservers()
}

func (c *Core) wakeObservers() {
	close(c.changed)
	c.changed = make(chan struct{})
	select {
	case c.desktopReady <- struct{}{}:
	default:
	}
}

// DesktopReady is a level-triggered wakeup for the single desktop consumer.
func (c *Core) DesktopReady() <-chan struct{} { return c.desktopReady }

func (c *Core) TakeDesktopChanges() DesktopChanges {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Drain a second wakeup from the coalescing window, never one after the cut.
	select {
	case <-c.desktopReady:
	default:
	}
	c.desktopSeq++
	changes := c.desktopChanges
	changes.Seq = c.desktopSeq
	c.desktopChanges = DesktopChanges{}
	return changes
}
