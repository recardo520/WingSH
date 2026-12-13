package store

import (
	"bytes"
	"context"

	"strings"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	vtmodel "wingsh/internal/terminal"
)

func terminalFixture(t *testing.T, s *Store) (protocol.TerminalSession, *TerminalRecorder, *vtmodel.Model) {
	t.Helper()
	v := protocol.TerminalSession{Terminal: protocol.TerminalView{ID: protocol.ID("term"), HostID: "history-host", State: "ready", InputOwner: "ai", InputLease: "never-store-this-lease", CreatedByAI: true, CreatedAt: time.Now().UTC()}, HostName: "encrypted-host-name", Address: "192.0.2.19", User: "fixture", Port: 22, Columns: 40, Rows: 8}
	if err := s.SaveTerminalSession(v); err != nil {
		t.Fatal(err)
	}
	m, err := vtmodel.NewReplay(v.Columns, v.Rows)
	if err != nil {
		t.Fatal(err)
	}
	r := s.BeginTerminal(v)
	m.SetRecorder(r.Record)
	t.Cleanup(m.Close)
	return v, r, m
}
func finishTerminal(t *testing.T, s *Store, v protocol.TerminalSession, r *TerminalRecorder, m *vtmodel.Model) {
	t.Helper()
	m.Close()
	r.Finish(true)
	now := time.Now().UTC()
	v.EndedAt = &now
	v.Terminal.State = "closed"
	if err := s.SaveTerminalSession(v); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushOutput(); err != nil {
		t.Fatal(err)
	}
}
func TestTerminalArchiveReplayResizeUnicodeEncryptedRestart(t *testing.T) {
	dir := t.TempDir()
	key, _ := credential.Cipher(bytes.Repeat([]byte{31}, 32))
	s, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	v, r, m := terminalFixture(t, s)
	text := strings.Repeat("line 中文\r\n", 30000)
	if err = m.Append([]byte(text)); err != nil {
		t.Fatal(err)
	}
	if err = m.Resize(60, 12); err != nil {
		t.Fatal(err)
	}
	// Preserve split UTF-8 and control sequences, and end inside a full-screen app.
	for _, part := range [][]byte{[]byte("primary-screen\x1b[?1049h\x1b[2J\x1b["), []byte("2;3H\x1b[31m"), {0xe4, 0xb8}, {0xad}, []byte("文\x1b[0m\x1b[6n")} {
		if err = m.Append(part); err != nil {
			t.Fatal(err)
		}
	}
	expected := m.Snapshot()
	finishTerminal(t, s, v, r, m)
	// Neither the session metadata nor log ciphertext may expose user-facing data.
	var body []byte
	if err = s.read.QueryRow("SELECT body FROM terminal_sessions WHERE id=?", v.Terminal.ID).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(body, []byte(v.HostName)) || bytes.Contains(body, []byte("never-store-this-lease")) {
		t.Fatal("plaintext metadata")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	page, err := s.ReadTerminalHistory(context.Background(), v.Terminal.ID, 0, true)
	if err != nil || page.Log.State != "complete" || page.Screen == nil || page.Session.Terminal.InputLease != "" || page.Session.EndedAt == nil {
		t.Fatalf("tail: %+v %v", page, err)
	}
	if strings.Join(page.Screen.Lines, "\n") != strings.Join(expected.Lines, "\n") || page.Screen.Columns != 60 || !page.Screen.Alternate {
		t.Fatal("tail screen changed")
	}
	// Replay from the first event must reach exactly the same display and geometry.
	replay, e := vtmodel.NewReplay(v.Columns, v.Rows)
	if e != nil {
		t.Fatal(e)
	}
	defer replay.Close()
	cursor := uint64(0)
	var raw bytes.Buffer
	resized := false
	pages := 0
	for {
		part, e := s.ReadTerminalHistory(context.Background(), v.Terminal.ID, cursor, false)
		if e != nil {
			t.Fatal(e)
		}
		for _, ev := range part.Events {
			if ev.Kind == "resize" {
				e = replay.Resize(ev.Columns, ev.Rows)
				resized = true
			} else {
				raw.Write(ev.Data)
				e = replay.Append(ev.Data)
			}
			if e != nil {
				t.Fatal(e)
			}
		}
		pages++
		if !part.HasMore {
			break
		}
		if part.NextAfter <= cursor {
			t.Fatal("cursor stuck")
		}
		cursor = part.NextAfter
	}
	got := replay.Snapshot()
	if pages < 2 || !resized || !strings.HasPrefix(raw.String(), text) || strings.Join(got.Lines, "\n") != strings.Join(expected.Lines, "\n") || got.Columns != 60 {
		t.Fatalf("replay mismatch: pages=%d resized=%v %+v", pages, resized, got)
	}
	// Swapping the encrypted stream type or host cannot produce plausible output.
	var seq uint64
	var stream string
	var payload []byte
	if err = s.logs.read.QueryRow("SELECT seq,stream,payload FROM output_chunks WHERE owner_id=? LIMIT 1", v.Terminal.ID).Scan(&seq, &stream, &payload); err != nil {
		t.Fatal(err)
	}
	if _, err = s.logs.unseal(v.Terminal.ID, "other-host", seq, stream, payload); err == nil {
		t.Fatal("host AAD bypass")
	}
	if _, err = s.logs.unseal(v.Terminal.ID, v.Terminal.HostID, seq, "stdout", payload); err == nil {
		t.Fatal("kind AAD bypass")
	}
}
func TestTerminalArchiveInterruptedRetentionAndPurgeRecovery(t *testing.T) {
	dir := t.TempDir()
	key, _ := credential.Cipher(bytes.Repeat([]byte{32}, 32))
	s, err := Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	v, _, m := terminalFixture(t, s)
	if err = m.Append([]byte("durable prefix\r\n")); err != nil {
		t.Fatal(err)
	}
	m.Close() // no Finish: emulate loss of lifecycle finalization after a process exit.
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir, key)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	page, err := s.ReadTerminalHistory(context.Background(), v.Terminal.ID, 0, true)
	if err != nil || !page.Session.Interrupted || page.Session.Terminal.State != "closed" || page.Log.State != "partial" || page.Log.Reason != "app_interrupted" {
		t.Fatalf("recovery: %+v %v", page, err)
	}
	if _, err = s.logs.db.Exec("UPDATE output_logs SET ended_at=? WHERE owner_id=?", time.Now().Add(-31*24*time.Hour).UTC().Format(timestampFormat), v.Terminal.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.PruneOutput(); err != nil {
		t.Fatal(err)
	}
	page, err = s.ReadTerminalHistory(context.Background(), v.Terminal.ID, 0, true)
	if err != nil || page.Log.State != "pruned" || page.Screen != nil || len(page.Events) != 0 {
		t.Fatalf("retention: %+v %v", page, err)
	}
	if _, err = s.TerminalSession(context.Background(), v.Terminal.ID); err != nil {
		t.Fatal("retention deleted metadata", err)
	}
	// Inject a cross-database deletion failure. Authorization disappears with the
	// main commit and the durable outbox completes cleanup after storage recovers.
	if _, err = s.logs.db.Exec("CREATE TRIGGER block_terminal_delete BEFORE DELETE ON output_logs BEGIN SELECT RAISE(FAIL,'fixture storage error'); END"); err != nil {
		t.Fatal(err)
	}
	committed, err := s.PurgeTerminalSession(v.Terminal.ID)
	if err == nil || !committed {
		t.Fatal("deletion outcome hidden", committed, err)
	}
	if _, err = s.TerminalSession(context.Background(), v.Terminal.ID); err == nil {
		t.Fatal("purged session still readable")
	}
	if _, err = s.logs.db.Exec("DROP TRIGGER block_terminal_delete"); err != nil {
		t.Fatal(err)
	}
	if err = s.DrainOutputCleanup(); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.logs.read.QueryRow("SELECT COUNT(*) FROM output_logs WHERE owner_id=?", v.Terminal.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal(count, err)
	}
}
func TestTerminalArchiveCapacityKeepsContiguousPrefix(t *testing.T) {
	s := testStore(t)
	if err := s.SaveOutputLogPolicy(protocol.OutputLogPolicy{RetentionDays: 30, MaxBytes: 16 << 20, MaxRecordBytes: 1 << 20}); err != nil {
		t.Fatal(err)
	}
	v, r, m := terminalFixture(t, s)
	if err := m.Append([]byte(strings.Repeat("x", 1200<<10))); err != nil {
		t.Fatal(err)
	}
	finishTerminal(t, s, v, r, m)
	status, err := s.OutputLogStatus(context.Background(), v.Terminal.ID)
	if err != nil || status.State != "partial" || status.Reason != "record_limit" || status.CommittedSeq+1 != status.MissingFrom {
		t.Fatalf("capacity: %+v %v", status, err)
	}
	page, err := s.ReadTerminalHistory(context.Background(), v.Terminal.ID, 0, true)
	if err != nil || page.Log.State != "partial" {
		t.Fatal("partial prefix unreadable", err)
	}
}

func TestTerminalHistoryKeepsReusedNumbersSeparateAfterRestart(t *testing.T) {
	s := testStore(t)
	dir := s.Directory()
	hostID := "host-seq-1"
	now := time.Now().UTC()
	ids := []string{protocol.ID("term"), protocol.ID("term")}
	for _, id := range ids {
		sess := protocol.TerminalSession{
			Terminal: protocol.TerminalView{ID: id, Number: 1, HostID: hostID, State: "closed", InputOwner: "human", CreatedAt: now},
			EndedAt:  &now,
			Columns:  80,
			Rows:     24,
		}
		if err := s.SaveTerminalSession(sess); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, s.cipher)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, id := range ids {
		got, err := reopened.TerminalSession(t.Context(), id)
		if err != nil || got.Terminal.ID != id || got.Terminal.Number != 1 {
			t.Fatalf("history identity changed: %+v (%v)", got, err)
		}
	}
	if _, err := reopened.PurgeTerminalSession(ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.TerminalSession(t.Context(), ids[1]); err != nil {
		t.Fatal("purging history with the same number removed another session", err)
	}
}
