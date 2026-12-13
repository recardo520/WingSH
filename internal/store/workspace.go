package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"wingsh/internal/protocol"
)

// Membership is stored only in workspace_hosts; body contains no host IDs.
func (s *Store) SaveWorkspace(w protocol.Workspace) error {
	b, err := json.Marshal(struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		LocalPath string `json:"local_path,omitempty"`
	}{w.ID, w.Name, w.LocalPath})
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT INTO workspaces(id,name,local_path,body) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,local_path=excluded.local_path,body=excluded.body`, w.ID, w.Name, w.LocalPath, b); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM workspace_hosts WHERE workspace_id=?", w.ID); err != nil {
		return err
	}
	for _, id := range w.HostIDs {
		if _, err = tx.Exec("INSERT INTO workspace_hosts(workspace_id,host_id) VALUES(?,?) ON CONFLICT DO NOTHING", w.ID, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) Workspaces() ([]protocol.Workspace, error) {
	return workspaces(context.Background(), s.read)
}

func workspaces(ctx context.Context, q snapshotReader) ([]protocol.Workspace, error) {
	rows, err := q.QueryContext(ctx, `SELECT w.id,w.name,w.local_path,h.host_id FROM workspaces w LEFT JOIN workspace_hosts h ON h.workspace_id=w.id ORDER BY w.name,w.id,h.host_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []protocol.Workspace{}
	for rows.Next() {
		var id, name, path string
		var host sql.NullString
		if err = rows.Scan(&id, &name, &path, &host); err != nil {
			return nil, err
		}
		if len(items) == 0 || items[len(items)-1].ID != id {
			items = append(items, protocol.Workspace{ID: id, Name: name, LocalPath: path, HostIDs: []string{}})
		}
		if host.Valid {
			items[len(items)-1].HostIDs = append(items[len(items)-1].HostIDs, host.String)
		}
	}
	return items, rows.Err()
}

func (s *Store) Workspace(id string) (protocol.Workspace, error) {
	items, err := s.Workspaces()
	if err != nil {
		return protocol.Workspace{}, err
	}
	for _, w := range items {
		if w.ID == id {
			return w, nil
		}
	}
	return protocol.Workspace{}, protocol.Fail("NOT_FOUND", "工作区不存在")
}

func (s *Store) DeleteWorkspace(id string) error {
	result, err := s.db.Exec("DELETE FROM workspaces WHERE id=?", id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return protocol.Fail("NOT_FOUND", "工作区不存在")
	}
	return err
}

func (s *Store) SaveHostWithWorkspaces(h protocol.Host, ids *[]string) error {
	return s.SaveHostWithSource(h, ids, nil)
}
func (s *Store) SaveHostWithSource(h protocol.Host, ids *[]string, source *SSHSource) error {
	return s.SaveHostWithCredentials(h, ids, source, nil)
}
func (s *Store) SaveHostWithCredentials(h protocol.Host, ids *[]string, source *SSHSource, credentials *HostCredentialMutation) error {
	b, err := json.Marshal(h)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Acquire the write transaction before reading the previous policy. A read-
	// first deferred transaction cannot upgrade while another WAL writer is active.
	// Revocation and the host update commit together; later policy elevation does
	// not resurrect an earlier terminal grant.
	if _, err = tx.Exec(`UPDATE terminal_sessions SET access_revoked=1 WHERE host_id=?
 AND (?='deny' OR (? != 'auto' AND EXISTS(SELECT 1 FROM hosts WHERE id=? AND json_extract(CAST(body AS TEXT),'$.policy')='auto')))`, h.ID, h.Policy, h.Policy, h.ID); err != nil {
		return err
	}

	if _, err = tx.Exec(`INSERT INTO hosts(id,body,trusted_key) VALUES(?,?,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body,trusted_key=excluded.trusted_key`, h.ID, b, h.TrustedKey); err != nil {
		return err
	}
	if err = s.applyCredentialMutationTx(tx, h.ID, credentials); err != nil {
		return err
	}
	if ids != nil {
		if _, err = tx.Exec("DELETE FROM workspace_hosts WHERE host_id=?", h.ID); err != nil {
			return err
		}
		for _, id := range *ids {
			if _, err = tx.Exec("INSERT INTO workspace_hosts(workspace_id,host_id) VALUES(?,?) ON CONFLICT DO NOTHING", id, h.ID); err != nil {
				return err
			}
		}
	}
	if source != nil {
		saved := *source
		saved.HostID = h.ID
		saved.Baseline = SSHConnectionDigest(h)
		b, e := json.Marshal(saved)
		if e != nil {
			return e
		}
		if _, e = tx.Exec("INSERT INTO ssh_imports(host_id,source_path,alias,body) VALUES(?,?,?,?) ON CONFLICT(host_id) DO UPDATE SET source_path=excluded.source_path,alias=excluded.alias,body=excluded.body", h.ID, saved.Path, saved.Alias, b); e != nil {
			return e
		}
	}

	return tx.Commit()
}

// PendingJobs is independent of the recent-history pagination window.
func (s *Store) PendingJobs() ([]protocol.Job, error) {
	return pendingJobs(context.Background(), s.read)
}

func pendingJobs(ctx context.Context, q snapshotReader) ([]protocol.Job, error) {
	rows, err := q.QueryContext(ctx, "SELECT body FROM jobs WHERE state='pending_approval' ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []protocol.Job{}
	for rows.Next() {
		var b []byte
		var j protocol.Job
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &j); err != nil {
			return nil, err
		}
		items = append(items, j)
	}
	return items, rows.Err()
}
