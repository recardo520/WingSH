package desktop

import (
	"wingsh/internal/core"
	"wingsh/internal/protocol"
)

type SnapshotResponse struct {
	AppVersion         string        `json:"app_version,omitempty"`
	UpdateRepository   string        `json:"update_repository,omitempty"`
	Snapshot           core.Snapshot `json:"snapshot"`
	NotificationNotice string        `json:"notification_notice"`
}

func (s *Service) Snapshot() (SnapshotResponse, error) {
	return s.SnapshotDomains(core.SnapshotDomains{})
}

func (s *Service) SnapshotDomains(domains core.SnapshotDomains) (SnapshotResponse, error) {
	full := domains == (core.SnapshotDomains{})
	var snapshot core.Snapshot
	var err error
	if full {
		snapshot, err = s.core.Snapshot()
	} else {
		snapshot, err = s.core.SnapshotDomains(domains)
	}
	if err != nil {
		return SnapshotResponse{}, err
	}
	pending := len(snapshot.PendingApprovals)
	s.mu.Lock()
	if full || domains.Jobs {
		s.lastPending = pending
	}
	notice := s.notice
	s.mu.Unlock()
	if (full || domains.Jobs) && s.badge != nil {
		s.badge(pending)
	}
	result := SnapshotResponse{Snapshot: snapshot, NotificationNotice: notice}
	if full {
		result.AppVersion = protocol.AppVersion
		if s.updates.client != nil {
			result.UpdateRepository = updateRepository
		}
	}
	return result, nil
}
