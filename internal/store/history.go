package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"wingsh/internal/protocol"
)

// Deleted hosts retain display metadata only: never trust keys or credentials.
type DeletedHost struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Address   string    `json:"address"`
	Port      int       `json:"port"`
	User      string    `json:"user"`
	DeletedAt time.Time `json:"deleted_at"`
}

func (s *Store) WasHostDeleted(id string) (bool, error) {
	var count int
	err := s.read.QueryRow("SELECT COUNT(*) FROM deleted_hosts WHERE id=?", id).Scan(&count)
	return count != 0, err
}

func (s *Store) DeletedHosts() ([]DeletedHost, error) {
	return deletedHosts(context.Background(), s.read)
}

func deletedHosts(ctx context.Context, q snapshotReader) ([]DeletedHost, error) {
	rows, err := q.QueryContext(ctx, "SELECT body FROM deleted_hosts ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []DeletedHost{}
	for rows.Next() {
		var b []byte
		var h DeletedHost
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &h); err != nil {
			return nil, err
		}
		items = append(items, h)
	}
	return items, rows.Err()
}

func (s *Store) JobHostIDs() ([]string, error) {
	return jobHostIDs(context.Background(), s.read)
}

func jobHostIDs(ctx context.Context, q snapshotReader) ([]string, error) {
	rows, err := q.QueryContext(ctx, "SELECT DISTINCT host_id FROM jobs")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) HostHasUnresolvedJobs(host string) (bool, error) {
	rows, err := s.read.Query("SELECT body FROM jobs WHERE host_id=?", host)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		var j protocol.Job
		if err = rows.Scan(&b); err != nil {
			return false, err
		}
		if err = json.Unmarshal(b, &j); err != nil {
			return false, err
		}
		if j.Unresolved() {
			return true, nil
		}
	}
	return false, rows.Err()
}

// The caller holds the host configuration and creation gates. Jobs and audits
// intentionally have no cascading foreign key to the host configuration.
func (s *Store) DeleteHost(h protocol.Host) (AppPrivacy, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AppPrivacy{}, err
	}
	defer tx.Rollback()
	b, err := json.Marshal(DeletedHost{h.ID, h.Name, h.Address, h.Port, h.User, time.Now().UTC()})
	if err != nil {
		return AppPrivacy{}, err
	}
	if _, err = tx.Exec("INSERT INTO deleted_hosts(id,body) VALUES(?,?)", h.ID, b); err != nil {
		return AppPrivacy{}, err
	}
	result, err := tx.Exec("DELETE FROM hosts WHERE id=?", h.ID)
	if err != nil {
		return AppPrivacy{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return AppPrivacy{}, err
	}
	if n != 1 {
		return AppPrivacy{}, protocol.Fail("NOT_FOUND", "主机不存在")
	}
	// Selected IDs and the host deletion commit together. Keep the global terms.
	privacy, err := decodePrivacy(tx.QueryRow("SELECT "+privacyColumns+" FROM app_privacy WHERE id=1"), s.cipher)
	if err != nil {
		return AppPrivacy{}, err
	}
	changed := false
	for i, id := range privacy.HostIDs {
		if id == h.ID {
			privacy.HostIDs = append(privacy.HostIDs[:i], privacy.HostIDs[i+1:]...)
			changed = true
			break
		}
	}
	terms := privacy.AllowTerms[:0]
	for _, term := range privacy.AllowTerms {
		if term.HostID == h.ID {
			changed = true
		} else {
			terms = append(terms, term)
		}
	}
	privacy.AllowTerms = terms
	if changed {
		if privacy, err = writePrivacy(tx, s.cipher, privacy); err != nil {
			return AppPrivacy{}, err
		}
	}

	return privacy, tx.Commit()
}

func (s *Store) tombstone(ctx context.Context, key string) (protocol.Job, error) {
	var j protocol.Job
	err := s.read.QueryRowContext(ctx, "SELECT job_id,host_id,submission_digest FROM job_tombstones WHERE idem_key=?", key).Scan(&j.ID, &j.HostID, &j.SubmissionDigest)
	j.IdempotencyKey, j.Purged = key, true
	return j, err
}

func historyMutable(j protocol.Job) bool {
	return j.Terminal() && !j.Unresolved()
}

// ResolveUnresolvedJob records an explicit desktop operator acknowledgement
// for an unrecoverable unknown job without fabricating remote execution evidence.
func (s *Store) ResolveUnresolvedJob(id, note string) (protocol.Job, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return protocol.Job{}, err
	}
	defer tx.Rollback()
	var b []byte
	if err = tx.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&b); err != nil {
		if err == sql.ErrNoRows {
			return protocol.Job{}, protocol.Fail("NOT_FOUND", "任务不存在")
		}
		return protocol.Job{}, err
	}
	var j protocol.Job
	if err = json.Unmarshal(b, &j); err != nil {
		return protocol.Job{}, err
	}
	if !j.Terminal() {
		return protocol.Job{}, protocol.Fail("RESOURCE_BUSY", "只能人工结项已停止调度且处于未知状态的任务")
	}
	if !j.Unresolved() {
		return j, nil
	}
	now := time.Now().UTC()
	j.ResolvedManually = true
	j.ResolutionNote = note
	j.ResolvedAt = &now

	j.UpdatedAt = now
	encoded, err := json.Marshal(j)
	if err != nil {
		return protocol.Job{}, err
	}
	if _, err = tx.Exec("UPDATE jobs SET body=? WHERE id=?", encoded, id); err != nil {
		return protocol.Job{}, err
	}
	if _, err = tx.Exec("INSERT INTO audit(job_id,event,created_at) VALUES(?,?,?)", id, "manual_resolve", now.Format(timestampFormat)); err != nil {
		return protocol.Job{}, err
	}
	return j, tx.Commit()
}

// Purge and its permanent minimal tombstone commit atomically. Even callers
// bypassing Core cannot delete unresolved work or reopen an idempotency key.
func (s *Store) ChangeHistory(id string, archived, purge bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var b []byte
	if err = tx.QueryRow("SELECT body FROM jobs WHERE id=?", id).Scan(&b); err != nil {
		if err == sql.ErrNoRows {
			return protocol.Fail("NOT_FOUND", "任务不存在")
		}
		return err
	}
	var j protocol.Job
	if err = json.Unmarshal(b, &j); err != nil {
		return err
	}
	if !historyMutable(j) {
		return protocol.Fail("RESOURCE_BUSY", "只能处理已结束、状态明确且远端清理完成的任务")
	}
	event := "history_archived"
	if purge {
		if _, err = tx.Exec("INSERT INTO job_tombstones(job_id,host_id,idem_key,submission_digest,deleted_at) VALUES(?,?,?,?,?)", j.ID, j.HostID, j.IdempotencyKey, j.SubmissionDigest, time.Now().UTC().Format(timestampFormat)); err != nil {
			return err
		}
		if _, err = tx.Exec("DELETE FROM jobs WHERE id=?", id); err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO output_cleanup(owner_id) VALUES(?)", id); err != nil {
			return err
		}
		event = "history_purged"
	} else {
		if _, err = tx.Exec("UPDATE jobs SET archived=? WHERE id=?", archived, id); err != nil {
			return err
		}
		if !archived {
			event = "history_restored"
		}
	}
	if _, err = tx.Exec("INSERT INTO audit(job_id,event,created_at) VALUES(?,?,?)", id, event, time.Now().UTC().Format(timestampFormat)); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if purge {
		if err = s.DrainOutputCleanup(); err != nil {
			return fmt.Errorf("历史已删除，日志清理尚未完成，将在维护或重启时继续: %w", err)
		}
	}
	return nil
}

// The main WAL database atomically tombstones a job and records deletion intent.
// A separate log database cannot join that atomic commit. Cleanup is idempotent,
// and output reads must authorize against the main database before reading logs.
func (s *Store) DrainOutputCleanup() error {
	rows, err := s.read.Query("SELECT owner_id FROM output_cleanup LIMIT 256")
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err = s.deleteOutput(id); err != nil {
			return err
		}
		if _, err = s.db.Exec("DELETE FROM output_cleanup WHERE owner_id=?", id); err != nil {
			return err
		}
	}
	return nil
}
