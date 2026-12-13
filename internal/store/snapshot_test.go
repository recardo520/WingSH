package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func TestReadPoolConnectionsAreReadOnly(t *testing.T) {
	s := testStore(t)
	if got := s.read.Stats().MaxOpenConnections; got != max(4, runtime.NumCPU()) {
		t.Fatal("read pool remains serialized", got)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conns := []*sql.Conn{}
	defer func() {
		for _, conn := range conns {
			conn.Close()
		}
	}()
	for range 4 {
		conn, err := s.read.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, conn)
		for pragma, expected := range map[string]int{"query_only": 1, "busy_timeout": 5000} {
			var actual int
			if err := conn.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&actual); err != nil || actual != expected {
				t.Fatalf("new connection %s=%d: %v", pragma, actual, err)
			}
		}
		if _, err := conn.ExecContext(ctx, "CREATE TABLE unsafe_write(id INTEGER)"); err == nil {
			t.Fatal("read connection accepted a write")
		}
	}
	// A held reader must not stall another reader or the WAL writer.
	if err := s.SaveWorkspace(protocol.Workspace{ID: "pool", Name: "pool"}); err != nil {
		t.Fatal(err)
	}
	if s.read.Stats().InUse != 4 {
		t.Fatal("connections were not concurrent")
	}
}

func snapshotGeneration(t *testing.T, s *Store, generation string) {
	t.Helper()
	tx, err := s.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, table := range []string{"jobs", "deleted_hosts", "workspaces"} {
		if _, err := tx.Exec("DELETE FROM " + table); err != nil {
			t.Fatal(err)
		}
	}
	j := protocol.Job{ID: generation, HostID: generation, IdempotencyKey: generation, State: "pending_approval", CreatedAt: time.Now().UTC()}
	jb, _ := json.Marshal(j)
	if _, err := tx.Exec("INSERT INTO jobs(id,host_id,idem_key,submission_digest,state,body,created_at,archived) VALUES(?,?,?,'fixture',?,?,?,0)", j.ID, j.HostID, j.IdempotencyKey, j.State, jb, j.CreatedAt.Format(timestampFormat)); err != nil {
		t.Fatal(err)
	}
	d, _ := json.Marshal(DeletedHost{ID: generation, Name: generation})
	if _, err := tx.Exec("INSERT INTO deleted_hosts(id,body) VALUES(?,?)", generation, d); err != nil {
		t.Fatal(err)
	}
	w, _ := json.Marshal(protocol.Workspace{ID: generation, Name: generation})
	if _, err := tx.Exec("INSERT INTO workspaces(id,name,local_path,body) VALUES(?,?,?,?)", generation, generation, "", w); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func assertSnapshotGeneration(t *testing.T, v SnapshotRows, expected string) {
	t.Helper()
	if len(v.Jobs) != 1 || len(v.PendingApprovals) != 1 || len(v.DeletedHosts) != 1 || len(v.Workspaces) != 1 {
		t.Fatal("snapshot lost a table", v)
	}
	if expected == "" {
		expected = v.Jobs[0].ID
	}
	if v.Jobs[0].ID != expected || v.PendingApprovals[0].ID != expected || v.DeletedHosts[0].ID != expected || v.Workspaces[0].ID != expected {
		t.Fatal("snapshot mixed database generations", v)
	}
}

func TestSnapshotTransactionSurvivesConcurrentCommit(t *testing.T) {
	s := testStore(t)
	snapshotGeneration(t, s, "before")
	tx, err := s.read.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := jobHostIDs(t.Context(), tx); err != nil {
		t.Fatal(err)
	}
	snapshotGeneration(t, s, "after")
	old, err := readSnapshotDomains(t.Context(), tx, SnapshotDomains{Jobs: true, Hosts: true, Workspaces: true})
	if err != nil {
		t.Fatal(err)
	}
	assertSnapshotGeneration(t, old, "before")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	fresh, err := s.ReadSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	assertSnapshotGeneration(t, fresh, "after")
}

func TestSnapshotConcurrentReadersAndWriter(t *testing.T) {
	s := testStore(t)
	snapshotGeneration(t, s, "initial")
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 60 {
				snapshot, err := s.ReadSnapshot(t.Context())
				if err != nil {
					t.Error(err)
					return
				}
				assertSnapshotGeneration(t, snapshot, "")
			}
		})
	}
	for n := 0; n < 60; n++ {
		snapshotGeneration(t, s, fmt.Sprint(n))
	}
	wg.Wait()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.ReadSnapshot(ctx); err == nil {
		t.Fatal("cancelled read reported success")
	}
	// A decode failure must release its transaction and read connection.
	if _, err := s.db.Exec("UPDATE jobs SET body='malformed'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReadSnapshot(t.Context()); err == nil {
		t.Fatal("corrupt row reported success")
	}
	if got := s.read.Stats().InUse; got != 0 {
		t.Fatal("snapshot leaked a transaction", got)
	}
}

type queryCounter struct {
	snapshotReader
	count int
}

func (q *queryCounter) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	q.count++
	return q.snapshotReader.QueryContext(ctx, query, args...)
}

func TestDesktopSnapshotQueryBudgetAndScope(t *testing.T) {
	s := testStore(t)
	snapshotGeneration(t, s, "deleted-host")
	// A desktop history optimization must never turn an empty CLI scope into all jobs.
	for _, allowed := range [][]string{nil, {}, {"unrelated"}} {
		page, err := s.Jobs(protocol.ListParams{}, allowed)
		if err != nil || len(page.Items) != 0 {
			t.Fatal("out of scope job", page, err)
		}
	}
	for _, tc := range []struct {
		domains SnapshotDomains
		count   int
	}{
		{SnapshotDomains{}, 0}, {SnapshotDomains{Jobs: true}, 2}, {SnapshotDomains{Workspaces: true}, 1},
		{SnapshotDomains{Hosts: true}, 1}, {SnapshotDomains{Hosts: true, Jobs: true, Workspaces: true}, 4},
	} {
		q := &queryCounter{snapshotReader: s.read}
		v, err := readSnapshotDomains(t.Context(), q, tc.domains)
		if err != nil || q.count != tc.count || (len(v.Jobs) == 1) != tc.domains.Jobs || (len(v.PendingApprovals) == 1) != tc.domains.Jobs || (len(v.DeletedHosts) == 1) != tc.domains.Hosts || (len(v.Workspaces) == 1) != tc.domains.Workspaces {
			t.Fatalf("%+v: %d queries, %+v: %v", tc, q.count, v, err)
		}
	}
}
