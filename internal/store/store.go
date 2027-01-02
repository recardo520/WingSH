package store

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
	"wingsh/internal/platform"
	"wingsh/internal/protocol"
)

const timestampFormat = "2006-01-02T15:04:05.000000000Z07:00"

type Store struct {
	uploadMu sync.Mutex
	logs     *outputLogs
	dir      string
	db       *sql.DB
	read     *sql.DB
	cipher   cipher.AEAD
}

func Open(dir string, aead cipher.AEAD) (*Store, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	if err := platform.RestrictPrivatePath(dir, true); err != nil {
		return nil, err
	}
	// Existing files can carry explicit Windows ACEs independent of their parent.
	// Protect them before SQLite reads the database or reuses a WAL/SHM file.
	for _, name := range []string{"wingsh.db", "wingsh.db-wal", "wingsh.db-shm", "wingsh.db-journal", "logs.db", "logs.db-wal", "logs.db-shm", "logs.db-journal"} {
		if err := platform.RestrictPrivatePath(filepath.Join(dir, name), false); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	file := filepath.Join(dir, "wingsh.db")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = platform.RestrictPrivatePath(file, false); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{dir: dir, db: db, cipher: aead}
	_, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`)
	if err != nil {
		db.Close()
		return nil, err
	}
	if err = initializeSchema(db, aead); err != nil {
		db.Close()
		return nil, err
	}
	readURI := url.URL{Scheme: "file", Path: filepath.ToSlash(file)}
	if !strings.HasPrefix(readURI.Path, "/") {
		readURI.Path = "/" + readURI.Path
	}
	readURI.RawQuery = url.Values{"mode": {"ro"}, "_pragma": {"query_only=ON", "busy_timeout=5000"}}.Encode()
	s.read, err = sql.Open("sqlite", readURI.String())
	if err != nil {
		db.Close()
		return nil, err
	}
	// DSN pragmas apply to every pooled connection, including replacements.
	s.read.SetMaxOpenConns(max(4, runtime.NumCPU()))
	if err = s.read.Ping(); err != nil {
		s.read.Close()
		db.Close()
		return nil, err
	}
	s.logs, err = openOutputLogs(dir, aead)
	if err != nil {
		s.read.Close()
		db.Close()
		return nil, err
	}
	if err = s.recoverTerminalSessions(); err != nil {
		s.logs.close()
		s.read.Close()
		s.db.Close()
		return nil, err
	}
	if err = s.DrainOutputCleanup(); err != nil {
		s.logs.close()
		s.read.Close()
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return errors.Join(s.logs.close(), s.read.Close(), s.db.Close()) }

// Directory is the canonical data directory, stable across relative/symlink aliases.
func (s *Store) Directory() string { return s.dir }

func (s *Store) SaveHost(h protocol.Host) error {
	return s.SaveHostWithWorkspaces(h, nil)
}
func (s *Store) Hosts() ([]protocol.Host, error) {
	rows, err := s.read.Query("SELECT body,trusted_key FROM hosts ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.Host{}
	for rows.Next() {
		var b []byte
		var h protocol.Host
		var key string
		if err = rows.Scan(&b, &key); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &h); err != nil {
			return nil, err
		}
		h.TrustedKey = key
		out = append(out, h)
	}
	return out, rows.Err()
}
func (s *Store) Host(id string) (protocol.Host, error) {
	var b []byte
	var key string
	var h protocol.Host
	err := s.read.QueryRow("SELECT body,trusted_key FROM hosts WHERE id=?", id).Scan(&b, &key)
	if err != nil {
		return h, err
	}
	err = json.Unmarshal(b, &h)
	h.TrustedKey = key
	return h, err
}

func (s *Store) insertJob(j protocol.Job, execution *string) (protocol.Job, bool, error) {
	upload := j.FileApply != nil && j.FileApply.UploadID != ""
	if upload {
		// Match prune/abort lock order; admission owns the spool until commit.
		s.uploadMu.Lock()
		defer s.uploadMu.Unlock()
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return j, false, err
	}
	defer tx.Rollback()
	var tombstone string
	err = tx.QueryRow("SELECT submission_digest FROM job_tombstones WHERE idem_key=?", j.IdempotencyKey).Scan(&tombstone)
	if err == nil {
		if tombstone != j.SubmissionDigest {
			return j, false, protocol.Fail("IDEMPOTENCY_CONFLICT", "幂等键已用于已清理的不同内容")
		}
		return j, false, protocol.Fail("JOB_PURGED", "任务已清理，幂等键仍保留；不会再次执行")
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return j, false, err
	}
	b, err := json.Marshal(j)
	if err != nil {
		return j, false, err
	}
	result, err := tx.Exec(`INSERT INTO jobs(id,host_id,idem_key,submission_digest,state,created_at,body) VALUES(?,?,?,?,?,?,?) ON CONFLICT(idem_key) DO NOTHING`, j.ID, j.HostID, j.IdempotencyKey, j.SubmissionDigest, j.State, j.CreatedAt.UTC().Format(timestampFormat), b)
	if err != nil {
		return j, false, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return j, false, err
	}
	if n == 0 {
		var old []byte
		if err = tx.QueryRow("SELECT body FROM jobs WHERE idem_key=?", j.IdempotencyKey).Scan(&old); err != nil {
			return j, false, err
		}
		var prior protocol.Job
		if err = json.Unmarshal(old, &prior); err != nil {
			return j, false, err
		}
		if prior.SubmissionDigest != j.SubmissionDigest {
			return j, false, protocol.Fail("IDEMPOTENCY_CONFLICT", "幂等键已用于不同的执行内容")
		}
		return prior, true, tx.Commit()
	}
	if execution != nil {
		sealed := s.cipher.Seal(nil, nil, []byte(*execution), []byte(j.ID+":"+j.ExecutionDigest))
		if _, err = tx.Exec("UPDATE jobs SET script_cipher=?,audit_expires_at=? WHERE id=?", sealed, time.Now().UTC().Add(30*24*time.Hour).Format(timestampFormat), j.ID); err != nil {
			return j, false, err
		}
	}
	if _, err = tx.Exec("INSERT INTO audit(job_id,event,created_at) VALUES(?,?,?)", j.ID, "submitted", j.CreatedAt.UTC().Format(timestampFormat)); err != nil {
		return j, false, err
	}
	if upload {
		if err = bindUpload(tx, j.FileApply.UploadID, j.HostID, j.IdempotencyKey, j.ID); err != nil {
			return j, false, err
		}
	}
	if err = tx.Commit(); err != nil {
		unknown := protocol.Fail("SUBMISSION_UNKNOWN", "任务提交未确认，请使用原幂等键查询，不能换键重放")
		unknown.Details["idempotency_lookup_required"] = true
		unknown.Details["idempotency_key"] = j.IdempotencyKey
		return protocol.Job{}, false, unknown
	}
	return j, false, nil
}

func (s *Store) Job(id string) (protocol.Job, error) { return s.JobContext(context.Background(), id) }
func (s *Store) JobContext(ctx context.Context, id string) (protocol.Job, error) {
	return s.jobWhere(ctx, "id", id)
}
func (s *Store) ByKey(key string) (protocol.Job, error) {
	return s.jobWhere(context.Background(), "idem_key", key)
}
func (s *Store) jobWhere(ctx context.Context, column, value string) (protocol.Job, error) {
	var b []byte
	var j protocol.Job
	var archived bool
	err := s.read.QueryRowContext(ctx, "SELECT body,archived FROM jobs WHERE "+column+"=?", value).Scan(&b, &archived)
	if errors.Is(err, sql.ErrNoRows) {
		if column == "idem_key" {
			return s.tombstone(ctx, value)
		}
		if e := s.read.QueryRowContext(ctx, "SELECT job_id,host_id FROM job_tombstones WHERE job_id=?", value).Scan(&j.ID, &j.HostID); e == nil {
			j.Purged = true
			return j, protocol.Fail("JOB_PURGED", "任务记录已清理，幂等墓碑仍保留")
		} else if !errors.Is(e, sql.ErrNoRows) {
			return j, e
		}
	}
	if err != nil {
		return j, err
	}
	err = json.Unmarshal(b, &j)
	j.Archived = archived
	return j, err
}

func (s *Store) SaveJob(j protocol.Job, event string, script *string) error {
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Late checkpoints may enrich a terminal record, never reopen it.
	const guard = " AND (state IN ('pending_approval','queued','preparing','running','cancelling') OR state=?)"
	var result sql.Result
	if script != nil {
		sealed := s.cipher.Seal(nil, nil, []byte(*script), []byte(j.ID+":"+j.ExecutionDigest))
		result, err = tx.Exec("UPDATE jobs SET state=?,body=?,script_cipher=?,audit_expires_at=? WHERE id=?"+guard, j.State, b, sealed, time.Now().UTC().Add(30*24*time.Hour).Format(timestampFormat), j.ID, j.State)
	} else {
		result, err = tx.Exec("UPDATE jobs SET state=?,body=? WHERE id=?"+guard, j.State, b, j.ID, j.State)
	}
	if err != nil {
		return err
	}
	if n, e := result.RowsAffected(); e != nil {
		return e
	} else if n != 1 {
		return errors.New("任务记录已移除或终态已变更")
	}
	if err = saveFileResult(tx, s.cipher, j); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO audit(job_id,event,created_at) VALUES(?,?,?)", j.ID, event, time.Now().UTC().Format(timestampFormat)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) auditBody(id string) (string, error) {
	var b []byte
	var body []byte
	err := s.read.QueryRow("SELECT body,script_cipher FROM jobs WHERE id=?", id).Scan(&body, &b)
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", protocol.Fail("NOT_FOUND", "此任务未保存执行正文")
	}
	var j protocol.Job
	if err = json.Unmarshal(body, &j); err != nil {
		return "", err
	}
	plain, err := s.cipher.Open(nil, nil, b, []byte(j.ID+":"+j.ExecutionDigest))
	return string(plain), err
}

func (s *Store) Jobs(p protocol.ListParams, allowed []string) (protocol.Page[protocol.Job], error) {
	return s.JobsContext(context.Background(), p, allowed)
}
func (s *Store) JobsContext(ctx context.Context, p protocol.ListParams, allowed []string) (protocol.Page[protocol.Job], error) {
	if len(allowed) == 0 {
		return protocol.Page[protocol.Job]{Items: []protocol.Job{}}, nil
	}
	placeholders := make([]string, len(allowed))
	args := []any{}
	for i, id := range allowed {
		placeholders[i] = "?"
		args = append(args, id)
	}
	where := "host_id IN (" + strings.Join(placeholders, ",") + ")"
	return jobPage(ctx, s.read, p, where, args)
}

func jobPage(ctx context.Context, q snapshotReader, p protocol.ListParams, where string, args []any) (protocol.Page[protocol.Job], error) {
	out := protocol.Page[protocol.Job]{Items: []protocol.Job{}}
	if p.Limit == 0 {
		p.Limit = 50
	}
	if p.Limit < 1 || p.Limit > 200 {
		return out, protocol.Fail("INVALID_ARGUMENT", "limit 必须在 1–200 之间")
	}
	switch p.Archive {
	case "", "all":
	case "active":
		where += " AND archived=0"
	case "archived":
		where += " AND archived=1"
	default:
		return out, protocol.Fail("INVALID_ARGUMENT", "archive 必须为 active、archived 或 all")
	}
	for _, f := range []struct{ column, value string }{{"host_id", p.HostID}, {"state", p.State}, {"idem_key", p.IdempotencyKey}} {
		if f.value != "" {
			where += " AND " + f.column + "=?"
			args = append(args, f.value)
		}
	}
	if p.PageToken != "" {
		raw, err := base64.RawURLEncoding.DecodeString(p.PageToken)
		if err != nil {
			return out, protocol.Fail("INVALID_ARGUMENT", "分页游标无效")
		}
		var cursor []string
		if json.Unmarshal(raw, &cursor) != nil || len(cursor) != 2 {
			return out, protocol.Fail("INVALID_ARGUMENT", "分页游标无效")
		}
		where += " AND (created_at<? OR (created_at=? AND id<?))"
		args = append(args, cursor[0], cursor[0], cursor[1])
	}
	args = append(args, p.Limit+1)
	rows, err := q.QueryContext(ctx, "SELECT body,archived FROM jobs WHERE "+where+" ORDER BY created_at DESC,id DESC LIMIT ?", args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		var j protocol.Job
		var archived bool
		if err = rows.Scan(&b, &archived); err != nil {
			return out, err
		}
		if err = json.Unmarshal(b, &j); err != nil {
			return out, err
		}
		j.Archived = archived
		out.Items = append(out.Items, j)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > p.Limit {
		out.Items = out.Items[:p.Limit]
		last := out.Items[len(out.Items)-1]
		b, _ := json.Marshal([]string{last.CreatedAt.UTC().Format(timestampFormat), last.ID})
		out.NextPageToken = base64.RawURLEncoding.EncodeToString(b)
	}
	return out, nil
}

// ExecUndispatched is written only by the stdin_v1 worker, before any user
// command. File workers may already have staged remote bytes while preparing.
const ExecUndispatched = "preparing_exec_undispatched_v1"

func (s *Store) Recover() error {
	if _, err := s.db.Exec("UPDATE kube_mutations SET state='interrupted' WHERE state='pending'"); err != nil {
		return err
	}
	// Dispatch is always preceded by a durable transition to unknown.
	if _, err := s.db.Exec("UPDATE kube_scales SET state='interrupted' WHERE state='pending'"); err != nil {
		return err
	}
	rows, err := s.read.Query(`SELECT body,
        id IN (SELECT job_id FROM audit WHERE event=?),
        id IN (SELECT job_id FROM audit WHERE event IN ('start_authorized','started','finished'))
        FROM jobs WHERE state IN ('pending_approval','queued','preparing','running','cancelling')`, ExecUndispatched)
	if err != nil {
		return err
	}
	var jobs []protocol.Job
	for rows.Next() {
		var b []byte
		var j protocol.Job
		var marker, dispatched bool
		if err = rows.Scan(&b, &marker, &dispatched); err == nil {
			err = json.Unmarshal(b, &j)
		}
		if err != nil {
			rows.Close()
			return err
		}
		unstarted := j.State == "pending_approval" || j.State == "queued" ||
			(j.State == "preparing" && marker && j.FileApply == nil && j.Mode == "exec")
		e := j.ExecEvidence
		if unstarted && !dispatched && !j.Started && j.RemoteExitCode == nil && j.FileEvidence == nil &&
			(e == nil || (!e.StopRequested && e.UnitResult == "" && e.CommandExitCode == nil && e.StopSucceeded == nil && e.ProcessTreeCleared == nil)) {
			j.State = "expired"
		} else {
			j.State = "unknown"
		}
		jobs = append(jobs, j)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, j := range jobs {
		j.TerminationReason = "app_restart"
		j.UpdatedAt = time.Now().UTC()
		if err = s.SaveJob(j, "app_restart", nil); err != nil {
			return err
		}
		if j.FileApply != nil && j.FileApply.UploadID != "" {
			if err = s.ReleaseUpload(j.FileApply.UploadID); err != nil {
				return err
			}
		}
	}
	return s.Prune()
}
func (s *Store) Prune() error {
	now := time.Now().UTC()
	s.uploadMu.Lock()
	uploadErr := s.pruneUploads()
	s.uploadMu.Unlock()
	if uploadErr != nil {
		return uploadErr
	}
	_, err := s.db.Exec("UPDATE jobs SET script_cipher=NULL WHERE audit_expires_at<?", now.Format(timestampFormat))
	if err != nil {
		return err
	}
	_, err = s.db.Exec("DELETE FROM audit WHERE created_at<?", now.Add(-30*24*time.Hour).Format(timestampFormat))
	if err != nil {
		return err
	}
	_, err = s.db.Exec("DELETE FROM activity WHERE created_at<?", now.Add(-30*24*time.Hour).Format(timestampFormat))
	return errors.Join(err, s.DrainOutputCleanup(), s.PruneOutput(), s.prunePrivacyStats(now))
}
func IsNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// Activity stores identifiers and delivered cursor ranges, never request bodies,
// command output, credentials or environment values.
func (s *Store) Activity(event protocol.Activity) error {
	b, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT INTO activity(body,created_at) VALUES(?,?)", b, time.Now().UTC().Format(timestampFormat))
	return err
}
