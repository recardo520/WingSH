package store

import (
	"context"
	"fmt"
	"time"
)

// This storage contract intentionally has no free-form text, original values,
// aliases or sample fields. Host names are joined by the core at display time.
type PrivacyStatRow struct {
	Day, HostID, Channel, Category, Engine string
	Hits, Restored, Blocked                int64
}
type PrivacyGuardRecord struct {
	ID                      int64
	CreatedAt               time.Time
	HostID, Reason, Channel string
}

func validPrivacyRow(r PrivacyStatRow) bool {
	if _, err := time.Parse(time.DateOnly, r.Day); err != nil {
		return false
	}
	if r.Hits < 0 || r.Restored < 0 || r.Blocked < 0 {
		return false
	}
	cat := r.Category == "secret" || r.Category == "host" || r.Category == "network" || r.Category == "pii" || r.Category == "custom"
	switch r.Channel {
	case "job_output", "terminal", "pulse", "report", "metadata":
		return cat && (r.Engine == "rule" || r.Engine == "model_only" || r.Engine == "rule+model" || r.Engine == "custom") && r.Restored == 0 && r.Blocked == 0
	case "file_read":
		return cat && ((r.Engine == "rule" || r.Engine == "model_only" || r.Engine == "rule+model" || r.Engine == "custom") && r.Restored == 0 && r.Blocked == 0 || r.Engine == "guard" && r.Hits == 0 && r.Restored == 0)
	case "job_start", "terminal_write", "file_write":
		return cat && (r.Engine == "mapper" && r.Hits == 0 && r.Blocked == 0 || r.Engine == "guard" && r.Hits == 0 && r.Restored == 0)
	}
	return false
}
func validPrivacyGuard(g PrivacyGuardRecord) bool {
	if g.CreatedAt.IsZero() {
		return false
	}
	switch g.Channel {
	case "job_start", "terminal_write", "file_write", "file_read":
	default:
		return false
	}
	switch g.Reason {
	case "unsafe_shell_context", "cross_host_denied", "target_unprotected", "category_disabled", "alias_unknown", "alias_expired", "alias_capacity":
		return true
	}
	return false
}
func (s *Store) FlushPrivacyStats(ctx context.Context, rows []PrivacyStatRow, guards []PrivacyGuardRecord) error {
	for _, r := range rows {
		if !validPrivacyRow(r) {
			return fmt.Errorf("invalid privacy statistics dimensions")
		}
	}
	for _, g := range guards {
		if !validPrivacyGuard(g) {
			return fmt.Errorf("invalid privacy guard dimensions")
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range rows {
		_, err = tx.ExecContext(ctx, `INSERT INTO privacy_stats_daily(day,host_id,channel,category,engine,hits,restored,blocked) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(day,host_id,channel,category,engine) DO UPDATE SET hits=hits+excluded.hits,restored=restored+excluded.restored,blocked=blocked+excluded.blocked`, r.Day, r.HostID, r.Channel, r.Category, r.Engine, r.Hits, r.Restored, r.Blocked)
		if err != nil {
			return err
		}
	}
	for _, g := range guards {
		if _, err = tx.ExecContext(ctx, `INSERT INTO privacy_guard_events(created_at,host_id,reason,channel) VALUES(?,?,?,?)`, g.CreatedAt.UTC().Format(timestampFormat), g.HostID, g.Reason, g.Channel); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM privacy_guard_events WHERE id NOT IN (SELECT id FROM privacy_guard_events ORDER BY id DESC LIMIT 500)`); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) ReadPrivacyStats(ctx context.Context, firstDay, lastDay string) ([]PrivacyStatRow, []PrivacyGuardRecord, error) {
	tx, err := s.read.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	result := []PrivacyStatRow{}
	rows, err := tx.QueryContext(ctx, `SELECT day,host_id,channel,category,engine,hits,restored,blocked FROM privacy_stats_daily WHERE day>=? AND day<=? ORDER BY day,host_id,channel,category,engine`, firstDay, lastDay)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var r PrivacyStatRow
		if err = rows.Scan(&r.Day, &r.HostID, &r.Channel, &r.Category, &r.Engine, &r.Hits, &r.Restored, &r.Blocked); err != nil {
			rows.Close()
			return nil, nil, err
		}
		result = append(result, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	guards := []PrivacyGuardRecord{}
	rows, err = tx.QueryContext(ctx, `SELECT id,created_at,host_id,reason,channel FROM privacy_guard_events ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var r PrivacyGuardRecord
		var at string
		if err = rows.Scan(&r.ID, &at, &r.HostID, &r.Reason, &r.Channel); err != nil {
			rows.Close()
			return nil, nil, err
		}
		r.CreatedAt, err = time.Parse(timestampFormat, at)
		if err != nil {
			rows.Close()
			return nil, nil, err
		}
		guards = append(guards, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, nil, err
	}
	return result, guards, nil
}
func (s *Store) ClearPrivacyStats(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM privacy_stats_daily`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM privacy_guard_events`); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) prunePrivacyStats(now time.Time) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM privacy_stats_daily WHERE day<?`, now.In(time.Local).AddDate(0, 0, -89).Format(time.DateOnly)); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM privacy_guard_events WHERE created_at<? OR id NOT IN (SELECT id FROM privacy_guard_events ORDER BY id DESC LIMIT 500)`, now.AddDate(0, 0, -90).UTC().Format(timestampFormat)); err != nil {
		return err
	}
	return tx.Commit()
}
