package store

import (
	"context"
	"database/sql"

	"wingsh/internal/protocol"
)

// SnapshotRows contains the persisted portion of the desktop snapshot. Core
// overlays live task state after releasing the database transaction.
type SnapshotRows struct {
	KubeBindings     []protocol.KubeBinding
	Jobs             []protocol.Job
	DeletedHosts     []DeletedHost
	PendingApprovals []protocol.Job
	Workspaces       []protocol.Workspace
}

type snapshotReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) ReadSnapshot(ctx context.Context) (SnapshotRows, error) {
	return s.ReadSnapshotDomains(ctx, SnapshotDomains{Jobs: true, Hosts: true, Workspaces: true})
}

type SnapshotDomains struct{ Jobs, Hosts, Workspaces bool }

func (s *Store) ReadSnapshotDomains(ctx context.Context, d SnapshotDomains) (SnapshotRows, error) {
	if d == (SnapshotDomains{}) {
		return SnapshotRows{}, nil
	}
	tx, err := s.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return SnapshotRows{}, err
	}
	defer tx.Rollback()
	result, err := readSnapshotDomains(ctx, tx, d)
	if err != nil {
		return SnapshotRows{}, err
	}
	if err := tx.Commit(); err != nil {
		return SnapshotRows{}, err
	}
	return result, nil
}

func readSnapshotDomains(ctx context.Context, q snapshotReader, d SnapshotDomains) (SnapshotRows, error) {
	var result SnapshotRows
	var err error
	if d.Jobs {
		// The trusted desktop already includes every historical host. Avoid scanning
		// all jobs to construct a redundant IN list; scoped callers use JobsContext.
		page, err := jobPage(ctx, q, protocol.ListParams{Limit: 200, Archive: "active"}, "1=1", nil)
		if err != nil {
			return result, err
		}
		result.Jobs = page.Items
		if result.PendingApprovals, err = pendingJobs(ctx, q); err != nil {
			return result, err
		}
	}
	if d.Hosts {
		if result.DeletedHosts, err = deletedHosts(ctx, q); err != nil {
			return result, err
		}
	}
	if d.Workspaces {
		result.Workspaces, err = workspaces(ctx, q, &result.KubeBindings)
	}
	return result, err
}
