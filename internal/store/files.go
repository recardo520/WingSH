package store

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

// Backups use the configuration database and its AEAD. Output-log retention
// never prunes these rows; explicit deletion is separate from task history.
const FileBackupMaxBytes int64 = 2 << 30

type FileRecord struct {
	SecretEnvelope []byte             `json:"secret_envelope,omitempty"`
	Spec           protocol.FileApply `json:"spec"`
	HostID         string             `json:"host_id"`
	ConnectionID   string             `json:"connection_id"`
	Key            string             `json:"key"`
	Submission     string             `json:"submission"`
	Before         []byte             `json:"before,omitempty"`
	Candidate      []byte             `json:"candidate,omitempty"`
	CreatedAt      time.Time          `json:"created_at"`
}

func (s *Store) FileRecord(id string) (FileRecord, error)       { return s.fileRecord("id", id) }
func (s *Store) FileRecordByKey(key string) (FileRecord, error) { return s.fileRecord("idem_key", key) }
func (s *Store) fileRecord(column, value string) (FileRecord, error) {
	var r FileRecord
	var id string
	var cipher []byte
	err := s.read.QueryRow("SELECT id,body_cipher FROM file_changes WHERE "+column+"=?", value).Scan(&id, &cipher)
	if errors.Is(err, sql.ErrNoRows) {
		return s.uploadFileRecord(column, value)
	}
	if err != nil {
		return r, err
	}
	b, err := s.cipher.Open(nil, nil, cipher, []byte("file-change:"+id))
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(b, &r)
	return r, err
}
func (s *Store) SaveFileRecord(r FileRecord) error {
	if r.Spec.UploadID != "" {
		return s.saveUploadFileRecord(r)
	}
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	cipher := s.cipher.Seal(nil, nil, b, []byte("file-change:"+r.Spec.ChangeID))
	summary, e := json.Marshal(FileBackup{Spec: r.Spec, HostID: r.HostID, CreatedAt: r.CreatedAt})
	if e != nil {
		return e
	}
	summaryCipher := s.cipher.Seal(nil, nil, summary, []byte("file-summary:"+r.Spec.ChangeID))
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var size int64
	if e = tx.QueryRow("SELECT COALESCE(SUM(length(body_cipher)+length(summary_cipher)),0) FROM file_changes").Scan(&size); e != nil {
		return e
	}
	if e = checkFileBackupCapacity(size, int64(len(cipher)+len(summaryCipher))); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO file_changes(id,host_id,idem_key,body_cipher,summary_cipher,created_at) VALUES(?,?,?,?,?,?)", r.Spec.ChangeID, r.HostID, r.Key, cipher, summaryCipher, r.CreatedAt.UTC().Format(timestampFormat)); e != nil {
		return e
	}
	return tx.Commit()
}

// Keep the evidence with the backup, independent of job history. Neither a
// successful job alone nor an operator acknowledgement proves a remote write.
func saveFileResult(tx *sql.Tx, aead cipher.AEAD, j protocol.Job) error {
	f := j.FileApply
	if f == nil || f.UploadID != "" || f.ProjectSecret || !j.Terminal() {
		return nil
	}
	result := protocol.FileEvidence{ChangeID: f.ChangeID, State: j.State}
	if j.State == "succeeded" {
		result.State = "unknown"
		if e := j.FileEvidence; e != nil && e.State == "applied" && e.ChangeID == f.ChangeID &&
			e.BeforeSHA256 == f.BeforeSHA256 && e.AfterSHA256 == f.AfterSHA256 {
			result = *e
		}
	}
	body, err := json.Marshal(result)
	if err != nil {
		return err
	}
	sealed := aead.Seal(nil, nil, body, []byte("file-result:"+f.ChangeID))
	_, err = tx.Exec(`INSERT INTO file_change_results(change_id,result_cipher)
		SELECT id,? FROM file_changes WHERE id=? AND host_id=? AND idem_key=?
		ON CONFLICT(change_id) DO NOTHING`, sealed, f.ChangeID, j.HostID, j.IdempotencyKey)
	return err
}

func backfillFileResults(tx *sql.Tx, aead cipher.AEAD) error {
	rows, err := tx.Query(`SELECT j.body FROM file_changes f JOIN jobs j
		ON j.idem_key=f.idem_key AND j.host_id=f.host_id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var body []byte
		var j protocol.Job
		if err = rows.Scan(&body); err != nil {
			return err
		}
		if err = json.Unmarshal(body, &j); err != nil {
			return err
		}
		if err = saveFileResult(tx, aead, j); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *Store) CheckFileRollback(spec protocol.FileApply) error {
	var sealed []byte
	err := s.read.QueryRow("SELECT result_cipher FROM file_change_results WHERE change_id=?", spec.ChangeID).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.Fail("FILE_CONFLICT", "备份缺少已应用证据，无法直接回滚")
	}
	if err != nil {
		return err
	}
	body, err := s.cipher.Open(nil, nil, sealed, []byte("file-result:"+spec.ChangeID))
	if err != nil {
		return err
	}
	var result protocol.FileEvidence
	if err = json.Unmarshal(body, &result); err != nil {
		return err
	}
	switch result.State {
	case "unknown":
		return protocol.Fail("REMOTE_STATE_UNKNOWN", "原变更结果未知，请手动核验远端文件，禁止直接回滚")
	case "applied":
		if result.ChangeID == spec.ChangeID && result.BeforeSHA256 == spec.BeforeSHA256 && result.AfterSHA256 == spec.AfterSHA256 && !spec.Delete {
			return nil
		}
	}
	return protocol.Fail("FILE_CONFLICT", "原变更没有可回滚的写入记录，拒绝覆盖或删除文件")
}

func checkFileBackupCapacity(used, required int64) error {
	if required <= FileBackupMaxBytes-used {
		return nil
	}
	err := protocol.Fail("QUOTA_EXCEEDED", "文件备份存储将超过 2 GiB，请在桌面「管理文件备份」中清理旧备份")
	err.Details = map[string]any{"used_bytes": used, "required_bytes": required, "max_bytes": FileBackupMaxBytes}
	return err
}

func (s *Store) DeleteFileBackup(id string) error {
	if r, err := s.Upload(id); err == nil && len(r.RecordCipher) != 0 {
		r.RecordCipher = nil
		return s.writeUpload(r)
	} else if err != nil && !IsNotFound(err) {
		return err
	}
	_, e := s.db.Exec("DELETE FROM file_changes WHERE id=?", id)
	return e
}

type FileBackup struct {
	Spec        protocol.FileApply `json:"spec"`
	HostID      string             `json:"host_id"`
	CreatedAt   time.Time          `json:"created_at"`
	StoredBytes int64              `json:"stored_bytes"`
}

type FileBackupUsage struct {
	Count     int64 `json:"count"`
	UsedBytes int64 `json:"used_bytes"`
	MaxBytes  int64 `json:"max_bytes"`
}

func (s *Store) FileBackupUsage() (FileBackupUsage, error) {
	usage := FileBackupUsage{MaxBytes: FileBackupMaxBytes}
	err := s.read.QueryRow("SELECT COUNT(*),COALESCE(SUM(length(body_cipher)+length(summary_cipher)),0) FROM file_changes").Scan(&usage.Count, &usage.UsedBytes)
	return usage, err
}

// FileBackupQuery filters metadata; file contents are read only for diff or rollback.
type FileBackupQuery struct {
	HostID      string     `json:"host_id"`
	WorkspaceID string     `json:"workspace_id"`
	Search      string     `json:"search"`
	From        *time.Time `json:"from,omitempty"`
	Before      *time.Time `json:"before,omitempty"`
	Offset      int        `json:"offset"`
	Limit       int        `json:"limit"`
}

type FileBackupPage struct {
	Items []FileBackup `json:"items"`
	Total int          `json:"total"`
}

func (s *Store) backupFilter(q FileBackupQuery) (string, []any, error) {
	if q.Offset < 0 || q.Limit < 0 || q.Limit > 200 || len(q.Search) > 1024 || q.From != nil && q.Before != nil && !q.From.Before(*q.Before) {
		return "", nil, protocol.Fail("INVALID_ARGUMENT", "备份查询范围或分页参数无效")
	}
	where := " WHERE 1=1"
	var args []any
	if q.HostID != "" {
		where += " AND host_id=?"
		args = append(args, q.HostID)
	}
	if q.WorkspaceID == "unassigned" {
		where += " AND NOT EXISTS(SELECT 1 FROM workspace_hosts w WHERE w.host_id=file_changes.host_id)"
	} else if q.WorkspaceID != "" {
		where += " AND host_id IN (SELECT host_id FROM workspace_hosts WHERE workspace_id=?)"
		args = append(args, q.WorkspaceID)
	}
	if q.From != nil {
		where += " AND created_at>=?"
		args = append(args, q.From.UTC().Format(timestampFormat))
	}
	if q.Before != nil {
		where += " AND created_at<?"
		args = append(args, q.Before.UTC().Format(timestampFormat))
	}
	return where, args, nil
}

func (s *Store) FileBackups(q FileBackupQuery) (FileBackupPage, error) {
	return s.fileBackupPage(q, false)
}

// Bulk selection returns identifiers from the same server-side filter as the list.
func (s *Store) FileBackupIDs(q FileBackupQuery) ([]string, error) {
	page, err := s.fileBackupPage(q, true)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(page.Items))
	for _, item := range page.Items {
		ids = append(ids, item.Spec.ChangeID)
	}
	return ids, nil
}

func (s *Store) fileBackupPage(q FileBackupQuery, all bool) (FileBackupPage, error) {
	out := FileBackupPage{Items: []FileBackup{}}
	where, args, err := s.backupFilter(q)
	if err != nil {
		return out, err
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	search := strings.ToLower(strings.TrimSpace(q.Search))
	// Path and host labels remain encrypted. Searching scans only the small
	// summaries, never the original or replacement file payloads.
	names := map[string]string{}
	if search != "" && q.HostID == "" {
		hosts, e := s.Hosts()
		if e != nil {
			return out, e
		}
		deleted, e := s.DeletedHosts()
		if e != nil {
			return out, e
		}
		for _, h := range hosts {
			names[h.ID] = strings.ToLower(h.Name)
		}
		for _, h := range deleted {
			names[h.ID] = strings.ToLower(h.Name)
		}
		workspaces, e := s.Workspaces()
		if e != nil {
			return out, e
		}
		for _, w := range workspaces {
			for _, host := range w.HostIDs {
				names[host] += " " + strings.ToLower(w.Name)
			}
		}
	}
	tx, err := s.read.BeginTx(context.Background(), &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	query := "SELECT id,host_id,summary_cipher,created_at,length(body_cipher)+length(summary_cipher) FROM file_changes" + where + " ORDER BY created_at DESC,id DESC"
	if search == "" && !all {
		if err = tx.QueryRow("SELECT COUNT(*) FROM file_changes"+where, args...).Scan(&out.Total); err != nil {
			return out, err
		}
		query += " LIMIT ? OFFSET ?"
		args = append(args, limit, q.Offset)
	}
	rows, err := tx.Query(query, args...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	matched := 0
	for rows.Next() {
		var id, host, created string
		var sealed []byte
		var size int64
		if err = rows.Scan(&id, &host, &sealed, &created, &size); err != nil {
			return out, err
		}
		plain, e := s.cipher.Open(nil, nil, sealed, []byte("file-summary:"+id))
		if e != nil {
			return out, e
		}
		var item FileBackup
		e = json.Unmarshal(plain, &item)
		clear(plain)
		if e != nil {
			return out, e
		}
		if item.Spec.ChangeID != id || item.HostID != host || item.CreatedAt.UTC().Format(timestampFormat) != created {
			return out, errors.New("文件备份摘要身份不匹配")
		}
		item.StoredBytes = size
		if search != "" && !strings.Contains(strings.ToLower(item.Spec.Path), search) && !strings.Contains(names[host], search) {
			continue
		}
		if all || search == "" || matched >= q.Offset && len(out.Items) < limit {
			out.Items = append(out.Items, item)
		}
		matched++
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if all || search != "" {
		out.Total = matched
	}
	return out, nil
}
