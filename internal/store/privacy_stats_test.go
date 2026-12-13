package store

import (
	"bytes"
	"context"

	"encoding/json"
	"os"
	"path/filepath"

	"testing"
	"time"
)

func TestPrivacyStatsAtomicFlushPruneAndNoSensitiveStorage(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	now := time.Now()
	day := now.Format(time.DateOnly)
	rows := []PrivacyStatRow{{Day: day, HostID: "host-fixture", Channel: "job_output", Category: "secret", Engine: "rule", Hits: 2}, {Day: day, HostID: "host-fixture", Channel: "terminal_write", Category: "secret", Engine: "guard", Blocked: 1}}
	guard := PrivacyGuardRecord{CreatedAt: now, HostID: "host-fixture", Reason: "alias_unknown", Channel: "terminal_write"}
	if _, err := s.db.Exec(`CREATE TRIGGER stats_reject_guard BEFORE INSERT ON privacy_guard_events BEGIN SELECT RAISE(ABORT,'fixture failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushPrivacyStats(ctx, rows, []PrivacyGuardRecord{guard}); err == nil {
		t.Fatal("partial statistics transaction accepted")
	}
	var count int
	if err := s.read.QueryRow(`SELECT COUNT(*) FROM privacy_stats_daily`).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed batch was not atomic", count, err)
	}
	if _, err := s.db.Exec(`DROP TRIGGER stats_reject_guard`); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushPrivacyStats(ctx, rows, []PrivacyGuardRecord{guard}); err != nil {
		t.Fatal(err)
	}
	stored, guards, err := s.ReadPrivacyStats(ctx, day, day)
	if err != nil || len(stored) != 2 || len(guards) != 1 {
		t.Fatal(stored, guards, err)
	}
	invalid := rows[0]
	invalid.Engine = "fictional-sensitive-original"
	if err = s.FlushPrivacyStats(ctx, []PrivacyStatRow{invalid}, nil); err == nil {
		t.Fatal("free-form dimension persisted")
	}
	invalidGuard := guard
	invalidGuard.Reason = "sx-sec-private-sample"
	if err = s.FlushPrivacyStats(ctx, nil, []PrivacyGuardRecord{invalidGuard}); err == nil {
		t.Fatal("free-form refusal persisted")
	}
	for _, table := range []string{"privacy_stats_daily", "privacy_guard_events"} {
		rs, e := s.read.Query("SELECT * FROM " + table)
		if e != nil {
			t.Fatal(e)
		}
		columns, e := rs.Columns()
		if e != nil {
			t.Fatal(e)
		}
		for rs.Next() {
			values := make([]any, len(columns))
			ptrs := make([]any, len(columns))
			for i := range ptrs {
				ptrs[i] = &values[i]
			}
			if e = rs.Scan(ptrs...); e != nil {
				t.Fatal(e)
			}
			b, _ := json.Marshal(values)
			if bytes.Contains(b, []byte("fictional-sensitive-original")) || bytes.Contains(b, []byte("sx-")) {
				t.Fatal("sensitive statistics row")
			}
		}
		if e = rs.Err(); e != nil {
			t.Fatal(e)
		}
		rs.Close()
	}
	// This is a dedicated statistics fixture, not a scan of legitimate application
	// host metadata or encrypted audit/log records.
	for _, suffix := range []string{"", "-wal"} {
		raw, e := os.ReadFile(filepath.Join(s.Directory(), "wingsh.db") + suffix)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			t.Fatal(e)
		}
		for _, secret := range []string{"fictional-sensitive-original", "sx-sec-private-sample"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatal("forbidden payload reached SQLite bytes")
			}
		}
	}
	old := rows[0]
	old.Day = now.AddDate(0, 0, -90).Format(time.DateOnly)
	if err = s.FlushPrivacyStats(ctx, []PrivacyStatRow{old}, []PrivacyGuardRecord{{CreatedAt: now.AddDate(0, 0, -91), HostID: guard.HostID, Reason: guard.Reason, Channel: guard.Channel}}); err != nil {
		t.Fatal(err)
	}
	if err = s.prunePrivacyStats(now); err != nil {
		t.Fatal(err)
	}
	if err = s.read.QueryRow(`SELECT COUNT(*) FROM privacy_stats_daily WHERE day=?`, old.Day).Scan(&count); err != nil || count != 0 {
		t.Fatal("expired row retained", count, err)
	}
	stored, guards, err = s.ReadPrivacyStats(ctx, day, day)
	if err != nil || len(stored) != 2 || len(guards) != 1 {
		t.Fatal("prune damaged recent stats", err)
	}
	if err = s.ClearPrivacyStats(ctx); err != nil {
		t.Fatal(err)
	}
	stored, guards, err = s.ReadPrivacyStats(ctx, day, day)
	if err != nil || len(stored) != 0 || len(guards) != 0 {
		t.Fatal("clear incomplete", err)
	}
}

func TestPrivacyStatsFileReadGuardDimension(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	now := time.Now()
	day := now.Format(time.DateOnly)
	validRow := PrivacyStatRow{Day: day, HostID: "host-fixture", Channel: "file_read", Category: "secret", Engine: "guard", Blocked: 1}
	validGuard := PrivacyGuardRecord{CreatedAt: now, HostID: "host-fixture", Reason: "cross_host_denied", Channel: "file_read"}
	if err := s.FlushPrivacyStats(ctx, []PrivacyStatRow{validRow}, []PrivacyGuardRecord{validGuard}); err != nil {
		t.Fatalf("expected file_read guard flush to succeed: %v", err)
	}
	for _, bad := range []PrivacyStatRow{
		{Day: day, HostID: "host-fixture", Channel: "file_read", Category: "secret", Engine: "mapper", Restored: 1},
		{Day: day, HostID: "host-fixture", Channel: "file_read", Category: "secret", Engine: "guard", Hits: 1, Blocked: 1},
		{Day: day, HostID: "host-fixture", Channel: "job_output", Category: "secret", Engine: "guard", Blocked: 1},
	} {
		if err := s.FlushPrivacyStats(ctx, []PrivacyStatRow{bad}, nil); err == nil {
			t.Fatalf("invalid dimension unexpectedly accepted: %+v", bad)
		}
	}
	if err := s.FlushPrivacyStats(ctx, nil, []PrivacyGuardRecord{{CreatedAt: now, HostID: "host-fixture", Reason: "cross_host_denied", Channel: "job_output"}}); err == nil {
		t.Fatal("invalid guard channel unexpectedly accepted")
	}
}
