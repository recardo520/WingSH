package sftptransfer

import (
	"time"
	"wingsh/internal/protocol"
)

// Resource queries require Core.mu, shared with admission and shutdown.
// Blocking operations protect lifecycle changes even without a queued transfer.
func (s *Manager) ActiveCountLocked() int {
	n := 0
	for _, tr := range s.transfers {
		if tr != nil && !tr.view.Terminal() {
			n++
		}
	}
	for _, op := range s.ops {
		if op != nil && op.blocking {
			n++
		}
	}
	return n
}

func (s *Manager) ConnectionHasActiveLocked(connID string) bool {
	for _, tr := range s.transfers {
		if tr != nil && tr.view.ConnectionID == connID && !tr.view.Terminal() {
			return true
		}
	}
	for _, op := range s.ops {
		if op != nil && op.blocking && op.connectionID == connID {
			return true
		}
	}
	return false
}

func (s *Manager) HostHasActiveLocked(hostID string) bool {
	for _, tr := range s.transfers {
		if tr != nil && tr.view.HostID == hostID && !tr.view.Terminal() {
			return true
		}
	}
	for _, op := range s.ops {
		if op != nil && op.blocking && op.hostID == hostID {
			return true
		}
	}
	return false
}

func (c *Manager) CancelOpsForConnectionLocked(connID string) {
	for _, op := range c.ops {
		if op != nil && op.connectionID == connID {
			op.cancel()
		}
	}
}

func (c *Manager) FailConnectionLocked(connID, reason string) []protocol.SFTPTransferEvent {
	c.CancelOpsForConnectionLocked(connID)
	var events []protocol.SFTPTransferEvent
	now := time.Now().UTC()
	for _, tr := range c.transfers {
		if tr == nil || tr.view.ConnectionID != connID || tr.view.Terminal() {
			continue
		}
		switch tr.view.State {
		case "queued", "awaiting_conflict":
			tr.view.State = "failed"
			tr.view.Conflict = nil
			tr.view.Error = protocol.Fail("CONNECTION_UNAVAILABLE", reason)
			tr.view.SpeedBPS = 0
			tr.view.EndedAt = &now
			events = append(events, c.bumpTransferLocked(tr))
		case "running", "canceling":
			if tr.view.State == "running" {
				tr.abortErr = protocol.Fail("CONNECTION_UNAVAILABLE", reason)
			}
			if tr.cancel != nil {
				tr.cancel()
			}
		}
	}
	return events
}

func (c *Manager) InvalidateHostTrustLocked(hostID, reason string) []protocol.SFTPTransferEvent {
	var events []protocol.SFTPTransferEvent
	affectedHosts := c.deps.AffectedHostsLocked(hostID)
	for _, op := range c.ops {
		if op != nil && affectedHosts[op.hostID] {
			op.cancel()
		}
	}
	now := time.Now().UTC()
	for _, tr := range c.transfers {
		if tr == nil || !affectedHosts[tr.view.HostID] || tr.view.Terminal() {
			continue
		}
		stillValid := c.deps.TrustMatchesLocked(tr.view.ConnectionID, tr.view.HostID)
		if stillValid {
			continue
		}
		switch tr.view.State {
		case "queued", "awaiting_conflict":
			tr.view.State = "failed"
			tr.view.Conflict = nil
			tr.view.Error = protocol.Fail("CONNECTION_UNAVAILABLE", reason)
			tr.view.SpeedBPS = 0
			tr.view.EndedAt = &now
			events = append(events, c.bumpTransferLocked(tr))
		case "running", "canceling":
			if tr.view.State == "running" {
				tr.abortErr = protocol.Fail("CONNECTION_UNAVAILABLE", reason)
			}
			if tr.cancel != nil {
				tr.cancel()
			}
		}
	}
	return events
}

func (c *Manager) AbortAllLocked() []protocol.SFTPTransferEvent {
	for _, op := range c.ops {
		if op != nil {
			op.cancel()
		}
	}
	var events []protocol.SFTPTransferEvent
	now := time.Now().UTC()
	for _, tr := range c.transfers {
		if tr == nil || tr.view.Terminal() {
			continue
		}
		switch tr.view.State {
		case "queued", "awaiting_conflict":
			tr.view.State = "canceled"
			tr.view.Conflict = nil
			tr.view.SpeedBPS = 0
			tr.view.EndedAt = &now
			events = append(events, c.bumpTransferLocked(tr))
		case "running", "canceling":
			if tr.cancel != nil {
				tr.cancel()
			}
		}
	}
	return events
}

func (c *Manager) PurgeHostLocked(hostID string) {
	removed := 0
	kept := make([]string, 0, len(c.transferOrder))
	for _, id := range c.transferOrder {
		tr := c.transfers[id]
		if tr == nil || tr.view.HostID == hostID {
			if tr != nil {
				tr.closePinnedRootsLocked()
				removed++
			}
			delete(c.transfers, id)
			continue
		}
		kept = append(kept, id)
	}
	c.transferOrder = kept
	if removed > 0 {
		c.seq++
	}
}

// ConnectionTransferCountLocked counts only queued or active transfers for display.
// Lifecycle guards also include blocking operations via ConnectionHasActiveLocked.
// Caller holds Core.mu.
func (s *Manager) ConnectionTransferCountLocked(id string) int {
	n := 0
	for _, tr := range s.transfers {
		if tr != nil && tr.view.ConnectionID == id && !tr.view.Terminal() {
			n++
		}
	}
	return n
}
