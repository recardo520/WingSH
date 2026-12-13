package store

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"wingsh/internal/platform"
	"wingsh/internal/protocol"
)

const outputQueueBytes = 8 << 20
const outputBatchBytes = 256 << 10
const outputEncodedLimit = 256 << 10

// The control database never participates in high-frequency log transactions.
// All pending payloads share a byte budget; losing one event stops that owner's
// archive so later output can never conceal a hole in the recorded prefix.
type outputLogs struct {
	db, read  *sql.DB
	cipher    cipher.AEAD
	dir       string
	mu        sync.Mutex
	flushMu   sync.Mutex
	writers   map[string]*OutputWriter
	pending   int
	policy    protocol.OutputLogPolicy
	wake      chan struct{}
	stop      chan struct{}
	done      chan struct{}
	closed    bool
	lastError error
}

type OutputWriter struct {
	logs          *outputLogs
	id, host      string
	created       string
	view          protocol.OutputLogStatus
	pending       []protocol.OutputEvent
	pendingBytes  int
	acceptedBytes int64
	dirty, final  bool
	flushing      bool
}

func openOutputLogs(dir string, aead cipher.AEAD) (*outputLogs, error) {
	file := filepath.Join(dir, "logs.db")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = platform.RestrictPrivatePath(file, false); err != nil {
		f.Close()
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	ok := false
	defer func() {
		if !ok {
			db.Close()
		}
	}()
	// Set auto_vacuum before creating the first table. No full VACUUM is needed.
	_, err = db.Exec(`PRAGMA auto_vacuum=INCREMENTAL;
 PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=1000;
 PRAGMA journal_size_limit=16777216; PRAGMA wal_autocheckpoint=256;
 CREATE TABLE IF NOT EXISTS output_schema(version INTEGER NOT NULL);
 INSERT INTO output_schema SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM output_schema);
 CREATE TABLE IF NOT EXISTS output_logs(
 owner_id TEXT PRIMARY KEY, host_id TEXT NOT NULL, created_at TEXT NOT NULL,
 ended_at TEXT, state TEXT NOT NULL, last_seq INTEGER NOT NULL DEFAULT 0,
 committed_seq INTEGER NOT NULL DEFAULT 0, saved_bytes INTEGER NOT NULL DEFAULT 0,
 missing_from INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS output_ended ON output_logs(ended_at,owner_id);
 CREATE TABLE IF NOT EXISTS output_chunks(
 owner_id TEXT NOT NULL, seq INTEGER NOT NULL, stream TEXT NOT NULL,
 payload BLOB NOT NULL, PRIMARY KEY(owner_id,seq));
 CREATE TABLE IF NOT EXISTS output_policy(
 id INTEGER PRIMARY KEY CHECK(id=1), retention_days INTEGER NOT NULL,
 max_bytes INTEGER NOT NULL, max_record_bytes INTEGER NOT NULL);
 INSERT OR IGNORE INTO output_policy VALUES(1,30,2147483648,104857600);`)
	if err != nil {
		return nil, err
	}
	var version, versions int
	if err = db.QueryRow("SELECT COUNT(*),MIN(version) FROM output_schema").Scan(&versions, &version); err != nil {
		return nil, err
	}
	if versions != 1 || version != 1 {
		return nil, fmt.Errorf("日志数据库版本不支持: %d", version)
	}
	// Only committed prefixes are promised after an unclean exit. A remote job's
	// execution state is recovered separately by the control database.
	_, err = db.Exec(`UPDATE output_logs SET state='partial',
 missing_from=CASE WHEN missing_from=0 THEN committed_seq+1 ELSE missing_from END,
 reason=CASE WHEN reason='' THEN 'app_interrupted' ELSE reason END,
 ended_at=COALESCE(ended_at,?) WHERE ended_at IS NULL`, time.Now().UTC().Format(timestampFormat))
	if err != nil {
		return nil, err
	}
	l := &outputLogs{db: db, cipher: aead, dir: dir, writers: map[string]*OutputWriter{}, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	if err = db.QueryRow("SELECT retention_days,max_bytes,max_record_bytes FROM output_policy WHERE id=1").Scan(&l.policy.RetentionDays, &l.policy.MaxBytes, &l.policy.MaxRecordBytes); err != nil {
		return nil, err
	}
	l.read, err = sql.Open("sqlite", file)
	if err != nil {
		return nil, err
	}
	l.read.SetMaxOpenConns(1)
	if _, err = l.read.Exec("PRAGMA query_only=ON; PRAGMA busy_timeout=1000"); err != nil {
		l.read.Close()
		return nil, err
	}
	ok = true
	go l.loop()
	return l, nil
}

func (s *Store) BeginOutput(j protocol.Job) *OutputWriter {
	return s.beginOutput(j.ID, j.HostID, j.CreatedAt)
}
func (s *Store) beginOutput(id, host string, created time.Time) *OutputWriter {
	l := s.logs
	w := &OutputWriter{logs: l, id: id, host: host, created: created.UTC().Format(timestampFormat), view: protocol.OutputLogStatus{State: "recording"}}
	// Admission creates the recovery marker before the command can be dispatched.
	// A failed log store does not pretend the remote job failed or resubmit it.
	_, err := l.db.Exec("INSERT INTO output_logs(owner_id,host_id,created_at,state) VALUES(?,?,?,'recording')", w.id, w.host, w.created)
	l.mu.Lock()
	defer l.mu.Unlock()
	if err != nil {
		w.view.State = "partial"
		w.view.MissingFrom = 1
		w.view.Reason = "storage_error"
		l.lastError = err
	}
	l.writers[w.id] = w
	return w
}

func (w *OutputWriter) Append(ev protocol.OutputEvent) {
	l := w.logs
	l.mu.Lock()
	defer l.mu.Unlock()
	if w.final || l.closed {
		return
	}
	if ev.Seq != w.view.LastSeq+1 && w.view.MissingFrom == 0 {
		w.failLocked("sequence_gap", w.view.LastSeq+1)
	}
	w.view.LastSeq = ev.Seq
	w.dirty = true
	cost := len(ev.Data) + len(ev.Text) + 128
	if w.view.MissingFrom != 0 {
		return
	}
	if cost > outputEncodedLimit/2 || l.pending+cost > outputQueueBytes || len(w.pending) >= 32768 {
		w.failLocked("queue_full", ev.Seq)
		return
	}
	sourceBytes := int64(max(len(ev.Data), len(ev.Text)))
	if w.acceptedBytes+sourceBytes > l.policy.MaxRecordBytes {
		w.failLocked("record_limit", ev.Seq)
		return
	}
	ev.Data = append([]byte(nil), ev.Data...)
	w.pending = append(w.pending, ev)
	w.pendingBytes += cost
	w.acceptedBytes += sourceBytes
	l.pending += cost
	if l.pending >= outputBatchBytes {
		l.signal()
	}
}
func (w *OutputWriter) failLocked(reason string, from uint64) {
	if w.view.MissingFrom == 0 || from < w.view.MissingFrom {
		w.view.MissingFrom = from
		w.view.Reason = reason
	}
	w.view.State = "partial"
}
func (w *OutputWriter) Finish(last uint64, complete bool) {
	l := w.logs
	l.mu.Lock()
	defer l.mu.Unlock()
	if w.final {
		return
	}
	w.final = true
	w.view.LastSeq = last
	if !complete {
		w.failLocked("remote_output_incomplete", last+1)
	}
	w.dirty = true
	l.signal()
}
func (l *outputLogs) signal() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}
func (l *outputLogs) loop() {
	defer close(l.done)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			l.flush()
		case <-l.wake:
			l.flush()
		case <-l.stop:
			l.flushAll()
			return
		}
	}
}

func outputAAD(id, host string, seq uint64, stream string) []byte {
	kind := "job"
	if strings.HasPrefix(stream, "terminal:") {
		kind = "terminal"
	}
	return []byte(fmt.Sprintf("wingsh-output-v1\x00%s\x00%s\x00%s\x00%d\x00%s", kind, id, host, seq, stream))
}
func (l *outputLogs) seal(w *OutputWriter, ev protocol.OutputEvent) ([]byte, error) {
	b, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	if len(b) > outputEncodedLimit {
		return nil, errors.New("日志事件超出加密块上限")
	}
	var zipped bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&zipped, gzip.BestSpeed)
	if _, err = gz.Write(b); err != nil {
		return nil, err
	}
	if err = gz.Close(); err != nil {
		return nil, err
	}
	return l.cipher.Seal(nil, nil, zipped.Bytes(), outputAAD(w.id, w.host, ev.Seq, ev.Stream)), nil
}
func (l *outputLogs) unseal(id, host string, seq uint64, stream string, payload []byte) (protocol.OutputEvent, error) {
	var ev protocol.OutputEvent
	b, err := l.cipher.Open(nil, nil, payload, outputAAD(id, host, seq, stream))
	if err != nil {
		return ev, errors.New("日志完整性校验失败")
	}
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return ev, err
	}
	defer gz.Close()
	b, err = io.ReadAll(io.LimitReader(gz, outputEncodedLimit+1))
	if err != nil {
		return ev, err
	}
	if len(b) > outputEncodedLimit {
		return ev, errors.New("日志解压大小超过上限")
	}
	if err = json.Unmarshal(b, &ev); err != nil {
		return ev, err
	}
	if ev.Seq != seq || ev.Stream != stream {
		return ev, errors.New("日志事件身份不一致")
	}
	return ev, nil
}

func (l *outputLogs) flush() error {
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	var failure error
	// Bound worker turns so continuous remote output cannot starve deletion.
	for batch := 0; batch < 128; batch++ {
		l.mu.Lock()
		var w *OutputWriter
		for _, v := range l.writers {
			if v.dirty {
				w = v
				break
			}
		}
		if w == nil {
			l.mu.Unlock()
			return errors.Join(failure, l.reclaim())
		}
		n, cost := 0, 0
		for n < len(w.pending) && cost < outputBatchBytes {
			cost += len(w.pending[n].Data) + len(w.pending[n].Text) + 128
			n++
		}
		events := append([]protocol.OutputEvent(nil), w.pending[:n]...)
		w.pending = append([]protocol.OutputEvent(nil), w.pending[n:]...)
		w.pendingBytes -= cost
		l.pending -= cost
		view := w.view
		final := w.final && len(w.pending) == 0
		w.dirty = len(w.pending) > 0
		w.flushing = true
		policy := l.policy
		l.mu.Unlock()
		payloads := make([][]byte, len(events))
		var delta int64
		var err error
		for i, ev := range events {
			payloads[i], err = l.seal(w, ev)
			if err != nil {
				break
			}
			delta += int64(len(payloads[i]))
		}
		if err == nil {
			err = l.makeRoom(policy, delta)
		}
		if err == nil {
			err = l.commit(w, events, payloads, view, final, delta)
		}
		l.mu.Lock()
		w.flushing = false
		failedFinal := false
		if err != nil {
			l.lastError = err
			failure = errors.Join(failure, err)
			w.failLocked("storage_error", w.view.CommittedSeq+1)
			l.pending -= w.pendingBytes
			w.pending = nil
			w.pendingBytes = 0
			w.dirty = false
			if w.final {
				// The durable unfinished marker (or admission intent in jobs)
				// reports partial output without an unbounded failed-writer cache.
				delete(l.writers, w.id)
				failedFinal = true
			}
		} else {
			if len(events) > 0 {
				w.view.CommittedSeq = events[len(events)-1].Seq
			}
			w.view.SavedBytes += delta
			if final && w.view.MissingFrom == 0 {
				w.view.State = "complete"
			}
			if final && !w.dirty {
				delete(l.writers, w.id)
			}
		}
		failedView := w.view
		l.mu.Unlock()
		if failedFinal {
			// A chunk insertion can fail while metadata remains writable. Seal
			// the failed prefix for accurate status and normal retention cleanup.
			if e := l.commit(w, nil, nil, failedView, true, 0); e != nil {
				failure = errors.Join(failure, e)
				l.mu.Lock()
				l.lastError = e
				l.mu.Unlock()
			}
		}
	}
	l.signal()
	return failure
}
func (l *outputLogs) commit(w *OutputWriter, events []protocol.OutputEvent, payloads [][]byte, view protocol.OutputLogStatus, final bool, delta int64) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var state string
	var committed uint64
	var saved int64
	err = tx.QueryRow("SELECT state,committed_seq,saved_bytes FROM output_logs WHERE owner_id=?", w.id).Scan(&state, &committed, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = tx.Exec("INSERT INTO output_logs(owner_id,host_id,created_at,state) VALUES(?,?,?,'recording')", w.id, w.host, w.created)
	} else if state == "pruned" {
		return errors.New("日志已经清理")
	}
	if err != nil {
		return err
	}
	for i, ev := range events {
		if ev.Seq != committed+1 {
			return errors.New("日志提交序列不连续")
		}
		if _, err = tx.Exec("INSERT INTO output_chunks(owner_id,seq,stream,payload) VALUES(?,?,?,?)", w.id, ev.Seq, ev.Stream, payloads[i]); err != nil {
			return err
		}
		committed = ev.Seq
	}
	state = "recording"
	var ended any
	if final {
		ended = time.Now().UTC().Format(timestampFormat)
		state = "complete"
	}
	if view.MissingFrom != 0 {
		state = "partial"
	}
	_, err = tx.Exec(`UPDATE output_logs SET state=?,last_seq=?,committed_seq=?,saved_bytes=?,missing_from=?,reason=?,ended_at=? WHERE owner_id=?`, state, view.LastSeq, committed, saved+delta, view.MissingFrom, view.Reason, ended, w.id)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) OutputLogStatus(ctx context.Context, id string) (protocol.OutputLogStatus, error) {
	l := s.logs
	l.mu.Lock()
	if w := l.writers[id]; w != nil {
		v := w.view
		v.Pending = w.dirty || w.flushing
		l.mu.Unlock()
		return v, nil
	}
	l.mu.Unlock()
	var v protocol.OutputLogStatus
	var ended sql.NullString
	readStatus := func() error {
		return l.read.QueryRowContext(ctx, "SELECT state,last_seq,committed_seq,saved_bytes,missing_from,reason,ended_at FROM output_logs WHERE owner_id=?", id).Scan(&v.State, &v.LastSeq, &v.CommittedSeq, &v.SavedBytes, &v.MissingFrom, &v.Reason, &ended)
	}
	err := readStatus()
	// Admission can race this database snapshot. Prefer the current writer if
	// it appeared while the read was in flight.
	l.mu.Lock()
	if w := l.writers[id]; w != nil {
		v = w.view
		v.Pending = w.dirty || w.flushing
		l.mu.Unlock()
		return v, nil
	}
	l.mu.Unlock()
	if errors.Is(err, sql.ErrNoRows) || err == nil && !ended.Valid {
		// A flush may have committed and removed its writer after the first
		// database snapshot. Do not mislabel that successful final commit.
		err = readStatus()
	}
	if errors.Is(err, sql.ErrNoRows) {
		if strings.HasPrefix(id, "term_") {
			if _, e := s.TerminalSession(ctx, id); e != nil {
				return v, e
			}
			return protocol.OutputLogStatus{State: "partial", MissingFrom: 1, Reason: "storage_error"}, nil
		}
		j, jobErr := s.JobContext(ctx, id)
		if jobErr != nil {
			return v, jobErr
		}
		if j.OutputLogExpected {
			return protocol.OutputLogStatus{State: "partial", MissingFrom: 1, Reason: "storage_error"}, nil
		}
		return protocol.OutputLogStatus{State: "unretained"}, nil
	}
	if err == nil && !ended.Valid {
		// A finalized writer whose last commit failed is no longer kept in
		// memory. Its unfinished durable marker still prevents false success.
		v.State = "partial"
		v.MissingFrom = v.CommittedSeq + 1
		v.Reason = "storage_error"
	}

	return v, err
}

func (s *Store) ReadOutput(ctx context.Context, id, host string, after uint64) (protocol.OutputPage, error) {
	status, err := s.OutputLogStatus(ctx, id)
	page := protocol.OutputPage{Log: &status, Events: []protocol.OutputEvent{}, FirstAvailableSeq: 1, LastSeq: status.LastSeq, NextAfter: after}
	if err != nil {
		return page, err
	}
	if status.State == "unretained" || status.State == "pruned" {
		return page, nil
	}
	if after > status.LastSeq {
		return page, protocol.Fail("INVALID_ARGUMENT", "游标超过当前输出末尾")
	}
	// Pin a WAL read snapshot before consulting chunks. Concurrent retention
	// cannot turn a complete page into an unexplained missing sequence range.
	tx, err := s.logs.read.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	var stored protocol.OutputLogStatus
	err = tx.QueryRowContext(ctx, "SELECT state,last_seq,committed_seq,saved_bytes,missing_from,reason FROM output_logs WHERE owner_id=?", id).Scan(&stored.State, &stored.LastSeq, &stored.CommittedSeq, &stored.SavedBytes, &stored.MissingFrom, &stored.Reason)
	if errors.Is(err, sql.ErrNoRows) && status.CommittedSeq == 0 {
		return page, nil
	}
	if err != nil {
		return page, err
	}
	if stored.State == "pruned" {
		page.Log = &stored
		return page, nil
	}
	status.CommittedSeq = min(status.CommittedSeq, stored.CommittedSeq)
	rows, err := tx.QueryContext(ctx, "SELECT seq,stream,payload FROM output_chunks WHERE owner_id=? AND seq>? AND seq<=? ORDER BY seq LIMIT 128", id, after, status.CommittedSeq)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		var seq uint64
		var stream string
		var payload []byte
		if err = rows.Scan(&seq, &stream, &payload); err != nil {
			return page, err
		}
		ev, e := s.logs.unseal(id, host, seq, stream, payload)
		if e != nil {
			return page, e
		}
		if seq != page.NextAfter+1 {
			return page, errors.New("已保存的日志序列不连续")
		}
		cost := len(ev.Text) + len(ev.Data)
		if len(page.Events) > 0 && size+cost > 64<<10 {
			break
		}
		page.Events = append(page.Events, ev)
		page.NextAfter = seq
		size += cost
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if len(page.Events) == 0 && page.NextAfter < status.CommittedSeq {
		return page, errors.New("已保存的日志块缺失")
	}
	page.HasMore = page.NextAfter < status.CommittedSeq
	return page, nil
}

func (l *outputLogs) flushAll() error {
	var failure error
	for {
		failure = errors.Join(failure, l.flush())
		l.mu.Lock()
		dirty := false
		for _, w := range l.writers {
			if w.dirty {
				dirty = true
				break
			}
		}
		l.mu.Unlock()
		if !dirty {
			// A background turn may have consumed the failed batch before this
			// barrier acquired flushMu. Report that failure once to the caller.
			l.mu.Lock()
			failure = errors.Join(failure, l.lastError)
			l.lastError = nil
			l.mu.Unlock()
			return failure
		}
	}
}
func (s *Store) FlushOutput() error { return s.logs.flushAll() }
func (s *Store) OutputLogPolicy() protocol.OutputLogPolicy {
	s.logs.mu.Lock()
	defer s.logs.mu.Unlock()
	return s.logs.policy
}
func (s *Store) SaveOutputLogPolicy(p protocol.OutputLogPolicy) error {
	if p.RetentionDays < 1 || p.RetentionDays > 3650 || p.MaxBytes < 16<<20 || p.MaxBytes > 64<<30 || p.MaxRecordBytes < 1<<20 || p.MaxRecordBytes > p.MaxBytes {
		return protocol.Fail("INVALID_ARGUMENT", "日志保留期为 1–3650 天，总容量为 16 MiB–64 GiB，单任务上限须在 1 MiB 与总容量之间")
	}
	l := s.logs
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	if _, err := l.db.Exec("UPDATE output_policy SET retention_days=?,max_bytes=?,max_record_bytes=? WHERE id=1", p.RetentionDays, p.MaxBytes, p.MaxRecordBytes); err != nil {
		return err
	}
	l.mu.Lock()
	l.policy = p
	l.mu.Unlock()
	if err := l.makeRoom(p, 0); err != nil {
		return fmt.Errorf("保留设置已保存，但历史清理或空间回收未完成: %w", err)
	}
	return nil
}

// Reclamation continues while idle, even after all old rows were deleted. One
// incremental vacuum after a deletion is not sufficient to return a large
// freelist, and a full VACUUM is unsuitable for a nearly full disk.
func (l *outputLogs) reclaim() error {
	var pages int
	if err := l.db.QueryRow("PRAGMA freelist_count").Scan(&pages); err != nil {
		return err
	}
	if pages == 0 {
		return nil
	}
	if _, err := l.db.Exec("PRAGMA incremental_vacuum(256)"); err != nil {
		return err
	}
	_, err := l.db.Exec("PRAGMA wal_checkpoint(PASSIVE)")
	return err
}

func (l *outputLogs) makeRoom(p protocol.OutputLogPolicy, required int64) error {
	var total int64
	if err := l.db.QueryRow("SELECT COALESCE(SUM(saved_bytes),0) FROM output_logs").Scan(&total); err != nil {
		return err
	}
	cutoff := time.Now().UTC().Add(-time.Duration(p.RetentionDays) * 24 * time.Hour).Format(timestampFormat)
	rows, err := l.db.Query("SELECT owner_id,saved_bytes,ended_at FROM output_logs WHERE ended_at IS NOT NULL AND state!='pruned' ORDER BY ended_at,owner_id")
	if err != nil {
		return err
	}
	type candidate struct {
		id    string
		bytes int64
		ended string
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err = rows.Scan(&c.id, &c.bytes, &c.ended); err != nil {
			break
		}
		if c.ended < cutoff || total+required > p.MaxBytes {
			candidates = append(candidates, c)
			total -= c.bytes
		}
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	for _, c := range candidates {
		tx, e := l.db.Begin()
		if e != nil {
			return e
		}
		_, e = tx.Exec("DELETE FROM output_chunks WHERE owner_id=?", c.id)
		if e == nil {
			_, e = tx.Exec("UPDATE output_logs SET state='pruned',saved_bytes=0,reason='retention_policy' WHERE owner_id=?", c.id)
		}
		if e == nil {
			e = tx.Commit()
		} else {
			tx.Rollback()
		}
		if e != nil {
			return e
		}
	}
	if len(candidates) > 0 {
		if _, err = l.db.Exec("PRAGMA incremental_vacuum(128)"); err != nil {
			return err
		}
		if _, err = l.db.Exec("PRAGMA wal_checkpoint(PASSIVE)"); err != nil {
			return err
		}
	}
	if total+required > p.MaxBytes {
		return errors.New("日志容量预算已用尽")
	}
	// Include SQLite overhead and WAL in the physical guard. The content budget
	// is separate; neither DELETing rows nor journal_size_limit is a hard disk cap.
	var physical int64
	for _, name := range []string{"logs.db", "logs.db-wal"} {
		info, e := os.Stat(filepath.Join(l.dir, name))
		if e == nil {
			physical += info.Size()
		} else if !os.IsNotExist(e) {
			return e
		}
	}
	if physical+required > p.MaxBytes+(64<<20) {
		return errors.New("日志数据库及 WAL 已达到磁盘占用保护上限")
	}
	return nil
}

func (s *Store) PruneOutput() error {
	l := s.logs
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	return l.makeRoom(s.OutputLogPolicy(), 0)
}
func (s *Store) deleteOutput(id string) error {
	l := s.logs
	l.flushMu.Lock()
	defer l.flushMu.Unlock()
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM output_chunks WHERE owner_id=?", id); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM output_logs WHERE owner_id=?", id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	l.mu.Lock()
	if w := l.writers[id]; w != nil {
		l.pending -= w.pendingBytes
		w.pending = nil
		w.pendingBytes = 0
		w.final = true
		delete(l.writers, id)
	}
	l.mu.Unlock()
	return nil
}
func (l *outputLogs) close() error {
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		return nil
	}
	l.closed = true
	close(l.stop)
	l.mu.Unlock()
	<-l.done
	l.mu.Lock()
	failure := l.lastError
	l.mu.Unlock()
	return errors.Join(failure, l.read.Close(), l.db.Close())
}
