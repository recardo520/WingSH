package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"wingsh/internal/platform"
	"wingsh/internal/protocol"
)

// Only receipts and frozen execution metadata live in SQLite. Payload chunks
// remain individually authenticated in the private upload spool.
type UploadRecord struct {
	SessionHash     string              `json:"session_hash,omitempty"`
	GrantGeneration int64               `json:"grant_generation,omitempty"`
	CommittedJobID  string              `json:"committed_job_id,omitempty"`
	RecordCipher    []byte              `json:"record_cipher,omitempty"`
	View            protocol.UploadView `json:"view"`
	Params          protocol.FileParams `json:"params"`
	ExpiresAt       time.Time           `json:"expires_at"`
}

func (s *Store) Upload(id string) (UploadRecord, error) {
	var r UploadRecord
	var b []byte
	err := s.read.QueryRow("SELECT body FROM file_uploads WHERE id=?", id).Scan(&b)
	if err == nil {
		err = json.Unmarshal(b, &r)
	}
	return r, err
}

func (s *Store) writeUpload(r UploadRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	result, err := s.db.Exec("UPDATE file_uploads SET total_size=CASE WHEN total_size<0 THEN total_size ELSE ? END,expires_at=?,body=? WHERE id=?", r.View.TotalSize, r.ExpiresAt.UTC().Format(timestampFormat), b, r.View.ID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return sql.ErrNoRows
	}
	return err
}

func (s *Store) uploadDir(id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(s.dir, "uploads", hex.EncodeToString(sum[:]))
}

func (s *Store) InitUpload(r UploadRecord) (UploadRecord, error) {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	if r.View.TotalSize < 0 || !protocol.ValidSHA256(r.View.SHA256) {
		return r, protocol.Fail("INVALID_ARGUMENT", "上传大小或哈希无效")
	}
	if err := s.pruneUploads(); err != nil {
		return r, err
	}
	var b []byte
	err := s.read.QueryRow("SELECT body FROM file_uploads WHERE idem_key=?", r.Params.IdempotencyKey).Scan(&b)
	if err == nil {
		var old UploadRecord
		if err = json.Unmarshal(b, &old); err != nil {
			return r, err
		}
		a, v := old.Params, r.Params
		a.ConnectionID, v.ConnectionID = "", ""
		a.ConnectRequestID, v.ConnectRequestID = "", ""
		a.WorkspaceID, v.WorkspaceID = "", ""
		ah, e := protocol.Digest(a)
		if e != nil {
			return r, e
		}
		vh, e := protocol.Digest(v)
		if e != nil {
			return r, e
		}
		if old.View.HostID != r.View.HostID || ah != vh || old.View.SHA256 != r.View.SHA256 || old.View.TotalSize != r.View.TotalSize {
			return r, protocol.Fail("IDEMPOTENCY_CONFLICT", "上传幂等键已用于不同内容")
		}
		return old, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return r, err
	}
	if err = s.checkUploadSpace(r.View.TotalSize, true); err != nil {
		return r, err
	}
	dir := s.uploadDir(r.View.ID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return r, err
	}
	if err = platform.RestrictPrivatePath(filepath.Dir(dir), true); err != nil {
		return r, err
	}
	if err = platform.RestrictPrivatePath(dir, true); err != nil {
		return r, err
	}
	b, err = json.Marshal(r)
	if err != nil {
		return r, err
	}
	_, err = s.db.Exec("INSERT INTO file_uploads(id,idem_key,host_id,total_size,expires_at,body) VALUES(?,?,?,?,?,?)", r.View.ID, r.Params.IdempotencyKey, r.View.HostID, r.View.TotalSize, r.ExpiresAt.UTC().Format(timestampFormat), b)
	if err != nil {
		err = errors.Join(err, os.RemoveAll(dir))
	}
	return r, err
}

func (s *Store) checkUploadSpace(required int64, reserve bool) error {
	available, err := platform.AvailableDiskBytes(s.dir)
	if err != nil {
		return err
	}
	needed := uint64(required)
	// Reserve remaining plaintext plus framing/AEAD/filesystem overhead for all
	// staged files. Actual writes also check capacity; reservation is advisory.
	if reserve {
		rows, err := s.read.Query("SELECT body FROM file_uploads WHERE total_size>=0")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b []byte
			var r UploadRecord
			if err = rows.Scan(&b); err != nil {
				return err
			}
			if err = json.Unmarshal(b, &r); err != nil {
				return err
			}
			n := r.View.TotalSize - r.View.Received
			if n < 0 {
				return errors.New("invalid upload receipt")
			}
			if uint64(n) > available || needed > available-uint64(n) {
				return uploadSpaceError(available, needed+uint64(n))
			}
			needed += uint64(n)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	overhead := needed/128 + (1 << 20)
	if needed > available || overhead > available-needed {
		return uploadSpaceError(available, needed+overhead)
	}
	return nil
}

func uploadSpaceError(available, required uint64) error {
	err := protocol.Fail("QUOTA_EXCEEDED", "上传暂存磁盘空间不足")
	err.Details = map[string]any{"available_bytes": available, "required_bytes": required}
	return err
}

func (s *Store) AppendUpload(id string, offset int64, data []byte) (UploadRecord, error) {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	r, err := s.Upload(id)
	if err != nil {
		return r, err
	}
	if r.CommittedJobID != "" || len(r.RecordCipher) != 0 {
		return r, protocol.Fail("INVALID_ARGUMENT", "上传已冻结，不能追加分片")
	}
	if time.Now().After(r.ExpiresAt) {
		return r, protocol.Fail("NOT_FOUND", "上传已过期，请重新初始化")
	}
	if len(data) == 0 || len(data) > protocol.UploadChunkBytes || offset < 0 || offset > r.View.TotalSize || int64(len(data)) > r.View.TotalSize-offset {
		return r, protocol.Fail("INVALID_ARGUMENT", "上传分片大小或偏移无效")
	}
	name := filepath.Join(s.uploadDir(id), fmt.Sprint(offset))
	prior, readErr := s.readUploadChunk(id, offset)
	if readErr == nil {
		if !bytes.Equal(prior, data) {
			return r, protocol.Fail("IDEMPOTENCY_CONFLICT", "相同上传偏移的内容不同")
		}
		if offset < r.View.Received {
			return r, nil
		}
	} else if !os.IsNotExist(readErr) {
		return r, readErr
	}
	if offset != r.View.Received {
		return r, protocol.Fail("INVALID_ARGUMENT", "请从 received 偏移继续上传")
	}
	if readErr != nil {
		if err = s.checkUploadSpace(int64(len(data)), false); err != nil {
			return r, err
		}
		sealed := s.cipher.Seal(nil, nil, data, []byte(id+":"+fmt.Sprint(offset)))
		tmp, err := os.CreateTemp(s.uploadDir(id), ".chunk-")
		if err != nil {
			return r, err
		}
		defer os.Remove(tmp.Name())
		err = platform.RestrictPrivatePath(tmp.Name(), false)
		if err == nil {
			_, err = tmp.Write(sealed)
		}
		if err == nil {
			err = tmp.Sync()
		}
		err = errors.Join(err, tmp.Close())
		if err != nil {
			return r, err
		}
		if err = os.Rename(tmp.Name(), name); err != nil {
			return r, err
		}
	}
	r.View.Received += int64(len(data))
	r.ExpiresAt = time.Now().UTC().Add(time.Hour)
	return r, s.writeUpload(r)
}

func (s *Store) readUploadChunk(id string, offset int64) ([]byte, error) {
	f, err := os.Open(filepath.Join(s.uploadDir(id), fmt.Sprint(offset)))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	limit := protocol.UploadChunkBytes + s.cipher.Overhead() + s.cipher.NonceSize() + 64
	sealed, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(sealed) > limit {
		return nil, errors.New("encrypted upload chunk exceeds limit")
	}
	plain, err := s.cipher.Open(nil, nil, sealed, []byte(id+":"+fmt.Sprint(offset)))
	if err == nil && (len(plain) == 0 || len(plain) > protocol.UploadChunkBytes) {
		err = errors.New("invalid upload chunk length")
	}
	return plain, err
}

type uploadReader struct {
	store  *Store
	record UploadRecord
	offset int64
	chunk  *bytes.Reader
	ctx    context.Context
}

func (s *Store) OpenUpload(ctx context.Context, id string) (io.Reader, error) {
	r, err := s.Upload(id)
	if err != nil {
		return nil, err
	}
	if r.View.Received != r.View.TotalSize {
		return nil, protocol.Fail("INVALID_ARGUMENT", "上传未完成")
	}
	return &uploadReader{store: s, record: r, ctx: ctx}, nil
}

func (r *uploadReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	if len(p) == 0 {
		return 0, nil
	}
	if r.chunk == nil || r.chunk.Len() == 0 {
		if r.offset == r.record.View.TotalSize {
			return 0, io.EOF
		}
		b, err := r.store.readUploadChunk(r.record.View.ID, r.offset)
		if err != nil {
			return 0, err
		}
		if int64(len(b)) > r.record.View.TotalSize-r.offset {
			return 0, errors.New("upload length mismatch")
		}
		r.chunk = bytes.NewReader(b)
	}
	n, err := r.chunk.Read(p)
	r.offset += int64(n)
	return n, err
}

// Only needed to repair older uploads that committed their job and receipt
// separately. New submissions bind the receipt in the job admission transaction.
func (s *Store) CompleteUpload(r UploadRecord, job string) error {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = bindUpload(tx, r.View.ID, r.View.HostID, r.Params.IdempotencyKey, job); err != nil {
		return err
	}
	return tx.Commit()
}

func bindUpload(tx *sql.Tx, id, host, key, job string) error {
	var body []byte
	if err := tx.QueryRow("SELECT body FROM file_uploads WHERE id=? AND host_id=? AND idem_key=?", id, host, key).Scan(&body); err != nil {
		return err
	}
	var current UploadRecord
	if err := json.Unmarshal(body, &current); err != nil {
		return err
	}
	if current.CommittedJobID != "" && current.CommittedJobID != job {
		return protocol.Fail("IDEMPOTENCY_CONFLICT", "上传已绑定其他任务")
	}
	current.CommittedJobID = job
	body, err := json.Marshal(current)
	if err != nil {
		return err
	}
	result, err := tx.Exec("UPDATE file_uploads SET body=? WHERE id=?", body, id)
	if err != nil {
		return err
	}
	if n, e := result.RowsAffected(); e != nil {
		return e
	} else if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

// Release only payload bytes, retaining the job receipt and frozen metadata.
func (s *Store) ReleaseUpload(id string) error {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	if err := os.RemoveAll(s.uploadDir(id)); err != nil {
		return err
	}
	// A receipt backed by a job or tombstone is permanent (-1). Legacy
	// orphan receipts have no spool either, but still expire (-2).
	_, err := s.db.Exec(`UPDATE file_uploads SET total_size=CASE WHEN
		EXISTS(SELECT 1 FROM jobs WHERE idem_key=file_uploads.idem_key) OR
		EXISTS(SELECT 1 FROM job_tombstones WHERE idem_key=file_uploads.idem_key)
		THEN -1 ELSE -2 END WHERE id=?`, id)
	return err
}

func (s *Store) DeleteUpload(id string) error {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	r, err := s.Upload(id)
	if err != nil {
		return err
	}
	if r.CommittedJobID != "" || len(r.RecordCipher) != 0 {
		return protocol.Fail("RESOURCE_BUSY", "上传已绑定任务，请取消原任务")
	}
	if err = os.RemoveAll(s.uploadDir(id)); err != nil {
		return err
	}
	_, err = s.db.Exec("DELETE FROM file_uploads WHERE id=?", id)
	return err
}

func (s *Store) pruneUploads() error {
	now := time.Now().UTC().Format(timestampFormat)
	if _, err := s.db.Exec("DELETE FROM file_uploads WHERE total_size=-2 AND expires_at<?", now); err != nil {
		return err
	}
	rows, err := s.read.Query("SELECT id,body FROM file_uploads WHERE total_size>=0 AND expires_at<?", now)
	if err != nil {
		return err
	}
	type entry struct {
		id     string
		record UploadRecord
	}
	var entries []entry
	for rows.Next() {
		var e entry
		var b []byte
		if err = rows.Scan(&e.id, &b); err != nil {
			break
		}
		if err = json.Unmarshal(b, &e.record); err != nil {
			break
		}
		entries = append(entries, e)
	}
	err = errors.Join(err, rows.Err(), rows.Close())
	if err != nil {
		return err
	}
	for _, e := range entries {
		job, lookup := s.ByKey(e.record.Params.IdempotencyKey)
		if lookup == nil {
			if !job.Purged && !job.Terminal() {
				continue
			}
			if err = os.RemoveAll(s.uploadDir(e.id)); err != nil {
				return err
			}
			if _, err = s.db.Exec("UPDATE file_uploads SET total_size=-1 WHERE id=?", e.id); err != nil {
				return err
			}
		} else if !IsNotFound(lookup) {
			return lookup
		} else {
			if err = os.RemoveAll(s.uploadDir(e.id)); err != nil {
				return err
			}
			if _, err = s.db.Exec("DELETE FROM file_uploads WHERE id=?", e.id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) uploadFileRecord(column, value string) (FileRecord, error) {
	var r FileRecord
	var b []byte
	err := s.read.QueryRow("SELECT body FROM file_uploads WHERE "+column+"=?", value).Scan(&b)
	if err != nil {
		return r, err
	}
	var up UploadRecord
	if err = json.Unmarshal(b, &up); err != nil {
		return r, err
	}
	if len(up.RecordCipher) == 0 {
		return r, sql.ErrNoRows
	}
	plain, err := s.cipher.Open(nil, nil, up.RecordCipher, []byte("file-change:"+up.View.ID))
	if err == nil {
		err = json.Unmarshal(plain, &r)
	}
	return r, err
}

func (s *Store) saveUploadFileRecord(r FileRecord) error {
	up, err := s.Upload(r.Spec.UploadID)
	if err != nil {
		return err
	}
	if up.View.ID != r.Spec.ChangeID || up.View.HostID != r.HostID || up.Params.IdempotencyKey != r.Key || len(r.Before) != 0 || len(r.Candidate) != 0 {
		return protocol.Fail("INVALID_ARGUMENT", "上传任务元数据不匹配")
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	up.RecordCipher = s.cipher.Seal(nil, nil, b, []byte("file-change:"+r.Spec.ChangeID))
	return s.writeUpload(up)
}
