package store

import (
	"context"

	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func terminalAAD(id string) []byte { return []byte("wingsh-terminal-session-v1\x00" + id) }

func (s *Store) SaveTerminalSession(v protocol.TerminalSession) error {
	v.Terminal.InputLease = ""
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	sealed := s.cipher.Seal(nil, nil, b, terminalAAD(v.Terminal.ID))
	_, err = s.db.Exec(`INSERT INTO terminal_sessions(id,host_id,created_at,ended_at,body) VALUES(?,?,?,?,?)
 ON CONFLICT(id) DO UPDATE SET body=excluded.body,ended_at=excluded.ended_at`, v.Terminal.ID, v.Terminal.HostID, v.Terminal.CreatedAt.UTC().Format(timestampFormat), v.EndedAt, sealed)
	return err
}
func (s *Store) SaveTerminalAccess(v protocol.TerminalSession) error {
	v.Terminal.InputLease = ""
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	result, err := s.db.Exec("UPDATE terminal_sessions SET body=?,access_revoked=0 WHERE id=?", s.cipher.Seal(nil, nil, b, terminalAAD(v.Terminal.ID)), v.Terminal.ID)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return protocol.Fail("NOT_FOUND", "终端历史不存在，授权未保存")
	}
	return nil
}
func (s *Store) decodeTerminal(id string, b []byte) (protocol.TerminalSession, error) {
	var v protocol.TerminalSession
	plain, err := s.cipher.Open(nil, nil, b, terminalAAD(id))
	if err != nil {
		return v, fmt.Errorf("终端历史元数据校验失败: %w", err)
	}
	err = json.Unmarshal(plain, &v)
	if err == nil && v.Terminal.ID != id {
		err = errors.New("终端历史身份不一致")
	}
	return v, err
}
func (s *Store) TerminalSession(ctx context.Context, id string) (protocol.TerminalSession, error) {
	var b []byte
	var revoked bool
	err := s.read.QueryRowContext(ctx, "SELECT body,access_revoked FROM terminal_sessions WHERE id=?", id).Scan(&b, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return protocol.TerminalSession{}, protocol.Fail("NOT_FOUND", "终端历史不存在")
	}
	if err != nil {
		return protocol.TerminalSession{}, err
	}
	v, err := s.decodeTerminal(id, b)
	if revoked {
		v.Terminal.ReadAllowed = false
		v.Terminal.InputOwner = "human"
	}
	return v, err
}
func (s *Store) TerminalSessions(p protocol.ListParams) (protocol.Page[protocol.TerminalSession], error) {
	page := protocol.Page[protocol.TerminalSession]{Items: []protocol.TerminalSession{}}
	if p.Limit == 0 {
		p.Limit = 50
	}
	if p.Limit < 1 || p.Limit > 200 {
		return page, protocol.Fail("INVALID_ARGUMENT", "limit 必须在 1–200 之间")
	}
	query := "SELECT id,body,created_at,access_revoked FROM terminal_sessions WHERE 1=1"
	args := []any{}
	if p.HostID != "" {
		query += " AND host_id=?"
		args = append(args, p.HostID)
	}
	if p.WorkspaceID != "" {
		query += " AND host_id IN(SELECT host_id FROM workspace_hosts WHERE workspace_id=?)"
		args = append(args, p.WorkspaceID)
	}
	if p.PageToken != "" {
		b, err := base64.RawURLEncoding.DecodeString(p.PageToken)
		parts := strings.SplitN(string(b), "|", 2)
		if err != nil || len(parts) != 2 {
			return page, protocol.Fail("INVALID_ARGUMENT", "终端历史分页游标无效")
		}
		query += " AND (created_at<? OR (created_at=? AND id<?))"
		args = append(args, parts[0], parts[0], parts[1])
	}
	query += " ORDER BY created_at DESC,id DESC LIMIT ?"
	args = append(args, p.Limit+1)
	rows, err := s.read.Query(query, args...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	last := ""
	for rows.Next() {
		var id, created string
		var revoked bool
		var b []byte
		if err = rows.Scan(&id, &b, &created, &revoked); err != nil {
			return page, err
		}
		if len(page.Items) == p.Limit {
			page.NextPageToken = base64.RawURLEncoding.EncodeToString([]byte(last))
			break
		}
		v, e := s.decodeTerminal(id, b)
		if e != nil {
			return page, e
		}
		if revoked {
			v.Terminal.ReadAllowed = false
			v.Terminal.InputOwner = "human"
		}
		page.Items = append(page.Items, v)
		last = created + "|" + id
	}
	return page, rows.Err()
}
func (s *Store) recoverTerminalSessions() error {
	for {
		rows, err := s.read.Query("SELECT id,body FROM terminal_sessions WHERE ended_at IS NULL LIMIT 200")
		if err != nil {
			return err
		}
		var sessions []protocol.TerminalSession
		for rows.Next() {
			var id string
			var b []byte
			if err = rows.Scan(&id, &b); err != nil {
				break
			}
			var v protocol.TerminalSession
			v, err = s.decodeTerminal(id, b)
			if err != nil {
				break
			}
			sessions = append(sessions, v)
		}
		err = errors.Join(err, rows.Err(), rows.Close())
		if err != nil {
			return err
		}
		if len(sessions) == 0 {
			return nil
		}
		for _, v := range sessions {
			now := time.Now().UTC()
			v.EndedAt = &now
			v.Interrupted = true
			v.Terminal.State = "closed"
			v.Terminal.InputLease = ""
			if err = s.SaveTerminalSession(v); err != nil {
				return err
			}
		}
	}
}
func (s *Store) PurgeTerminalSession(id string) (bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM terminal_sessions WHERE id=?", id); err != nil {
		return false, err
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO output_cleanup(owner_id) VALUES(?)", id); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	if err = s.DrainOutputCleanup(); err != nil {
		return true, fmt.Errorf("终端历史已删除，日志清理尚未完成: %w", err)
	}
	return true, nil
}

// TerminalRecorder is driven only by Model's serialization lock. It stores remote
// output, never raw keyboard input (including passwords with echo disabled).
type TerminalRecorder struct {
	writer *OutputWriter
	seq    uint64
}

func (s *Store) BeginTerminal(v protocol.TerminalSession) *TerminalRecorder {
	return &TerminalRecorder{writer: s.beginOutput(v.Terminal.ID, v.Terminal.HostID, v.Terminal.CreatedAt)}
}
func (r *TerminalRecorder) append(stream string, data []byte, text string) {
	r.seq++
	r.writer.Append(protocol.OutputEvent{Seq: r.seq, Stream: "terminal:" + stream, Data: data, Text: text, ReceivedAt: time.Now().UTC()})
}
func (r *TerminalRecorder) Record(ev protocol.TerminalEvent, screen *protocol.TerminalScreen) {
	if screen != nil {
		b, err := json.Marshal(screen)
		if err != nil || len(b) > 4<<20 {
			r.writer.MarkPartial("checkpoint_limit")
			return
		}
		first := r.seq + 1
		for len(b) > 0 {
			n := min(len(b), 16<<10)
			r.append("frame", b[:n], "")
			b = b[n:]
		}
		r.append("checkpoint", nil, strconv.FormatUint(first, 10))
	} else if ev.Kind == "resize" {
		b, _ := json.Marshal(ev)
		r.append("resize", b, "")
	} else {
		r.append("output", ev.Data, "")
	}
}
func (r *TerminalRecorder) Finish(complete bool) { r.writer.Finish(r.seq, complete) }
func (w *OutputWriter) MarkPartial(reason string) {
	w.logs.mu.Lock()
	defer w.logs.mu.Unlock()
	w.failLocked(reason, w.view.LastSeq+1)
	w.dirty = true
	w.logs.signal()
}

func (s *Store) terminalCheckpoint(ctx context.Context, tx *sql.Tx, id, host string, through uint64) (*protocol.TerminalScreen, uint64, error) {
	var seq uint64
	var stream string
	var payload []byte
	err := tx.QueryRowContext(ctx, `SELECT seq,stream,payload FROM output_chunks
 WHERE owner_id=? AND seq<=? AND stream='terminal:checkpoint' ORDER BY seq DESC LIMIT 1`, id, through).Scan(&seq, &stream, &payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	ev, err := s.logs.unseal(id, host, seq, stream, payload)
	if err != nil {
		return nil, 0, err
	}
	first, err := strconv.ParseUint(ev.Text, 10, 64)
	if err != nil || first == 0 || first >= seq || seq-first > 256 {
		return nil, 0, errors.New("终端关键帧范围无效")
	}
	rows, err := tx.QueryContext(ctx, "SELECT seq,stream,payload FROM output_chunks WHERE owner_id=? AND seq>=? AND seq<? ORDER BY seq", id, first, seq)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var data []byte
	next := first
	for rows.Next() {
		var n uint64
		var kind string
		var b []byte
		if err = rows.Scan(&n, &kind, &b); err != nil {
			return nil, 0, err
		}
		if n != next || kind != "terminal:frame" {
			return nil, 0, errors.New("终端关键帧不完整")
		}
		part, e := s.logs.unseal(id, host, n, kind, b)
		if e != nil {
			return nil, 0, e
		}
		data = append(data, part.Data...)
		next++
		if len(data) > 4<<20 {
			return nil, 0, errors.New("终端关键帧超过读取上限")
		}
	}
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	if next != seq {
		return nil, 0, errors.New("终端关键帧末尾缺失")
	}
	var screen protocol.TerminalScreen
	if err = json.Unmarshal(data, &screen); err != nil {
		return nil, 0, err
	}
	if screen.Columns < 2 || screen.Columns > 400 || screen.Rows < 2 || screen.Rows > 200 {
		return nil, 0, errors.New("终端历史尺寸无效")
	}
	return &screen, seq, nil
}

func (s *Store) ReadTerminalHistory(ctx context.Context, id string, after uint64, tail bool) (protocol.TerminalHistoryPage, error) {
	page := protocol.TerminalHistoryPage{Events: []protocol.TerminalEvent{}, NextAfter: after}
	v, err := s.TerminalSession(ctx, id)
	if err != nil {
		return page, err
	}
	page.Session = v
	status, err := s.OutputLogStatus(ctx, id)
	if err != nil {
		return page, err
	}
	page.Log = status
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
		page.Log = stored
		return page, nil
	}
	committed := min(status.CommittedSeq, stored.CommittedSeq)
	if after > status.LastSeq {
		return page, protocol.Fail("INVALID_ARGUMENT", "终端历史游标超过末尾")
	}
	if tail {
		page.Screen, page.NextAfter, err = s.terminalCheckpoint(ctx, tx, id, v.Terminal.HostID, committed)
		if err != nil {
			return page, err
		}
	}
	// A from-start read also begins from its initial blank screen keyframe. Later
	// pages skip frame bytes without writing them into the replay terminal.
	rows, err := tx.QueryContext(ctx, "SELECT seq,stream,payload FROM output_chunks WHERE owner_id=? AND seq>? AND seq<=? ORDER BY seq LIMIT 128", id, page.NextAfter, committed)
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
		if seq != page.NextAfter+1 {
			return page, errors.New("终端历史序列不连续")
		}
		ev, e := s.logs.unseal(id, v.Terminal.HostID, seq, stream, payload)
		if e != nil {
			return page, e
		}
		if size > 0 && size+len(ev.Data) > 64<<10 {
			break
		}
		switch stream {
		case "terminal:output":
			page.Events = append(page.Events, protocol.TerminalEvent{Seq: seq, Data: ev.Data})
		case "terminal:resize":
			var resize protocol.TerminalEvent
			if e = json.Unmarshal(ev.Data, &resize); e != nil {
				return page, e
			}
			if resize.Kind != "resize" || resize.Columns < 2 || resize.Columns > 400 || resize.Rows < 2 || resize.Rows > 200 {
				return page, errors.New("终端历史尺寸事件无效")
			}
			resize.Seq = seq
			page.Events = append(page.Events, resize)
		case "terminal:frame", "terminal:checkpoint":
		default:
			return page, errors.New("未知终端历史事件")
		}
		size += len(ev.Data)
		page.NextAfter = seq
	}
	if err = rows.Err(); err != nil {
		return page, err
	}
	if page.NextAfter == after && page.NextAfter < committed && !tail {
		return page, errors.New("终端历史日志块缺失")
	}
	page.HasMore = page.NextAfter < committed
	return page, nil
}
