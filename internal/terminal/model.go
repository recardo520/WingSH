package terminal

import (
	"errors"
	"io"
	"strings"
	"sync"

	"github.com/charmbracelet/x/vt"
	"wingsh/internal/protocol"
)

const MaxBytes = 4 << 20
const MaxEvents = 4096

// Model owns the only parser for a PTY. The raw stream and screen are committed
// together; a GUI that falls behind recovers a snapshot, then resumes after its seq.
type Model struct {
	mu                 sync.Mutex
	vt                 *vt.Emulator
	closed             bool
	ring               [MaxEvents]protocol.TerminalEvent
	head, count, bytes int
	seq, epoch         uint64
	changed            chan struct{}
	Replies            chan []byte
	Errors             chan error
	responsePipe       io.Closer
	done               chan struct{}
	closeOnce          sync.Once
	recorder           func(protocol.TerminalEvent, *protocol.TerminalScreen)
	recordBytes        int
}

func ValidSize(columns, rows int) bool {
	return columns >= 2 && columns <= 400 && rows >= 2 && rows <= 200
}

func New(columns, rows int) (*Model, error) { return makeModel(columns, rows, false) }

// Replay has no transport. All parser-generated replies are discarded.
func NewReplay(columns, rows int) (*Model, error) { return makeModel(columns, rows, true) }
func makeModel(columns, rows int, replay bool) (*Model, error) {
	if !ValidSize(columns, rows) {
		return nil, protocol.Fail("INVALID_ARGUMENT", "终端尺寸范围为 2–400 列、2–200 行")
	}
	m := &Model{vt: vt.NewEmulator(columns, rows), changed: make(chan struct{}), epoch: 1, Replies: make(chan []byte, 256), done: make(chan struct{}), Errors: make(chan error, 1)}
	m.vt.DisableScrollback()
	// Hyperlink activation belongs to an explicit GUI policy, not remote output.
	m.vt.RegisterOscHandler(8, func([]byte) bool { return true })
	m.vt.SetCallbacks(vt.Callbacks{AltScreen: func(bool) { m.epoch++ }})
	// Close the pipe directly; vt.Close mutates parser state and must not race Read.
	m.responsePipe = m.vt.InputPipe().(io.Closer)
	go func() {
		defer m.responsePipe.Close()
		var sink io.Writer = replySink{m}
		if replay {
			sink = io.Discard
		}
		_, err := io.Copy(sink, m.vt)
		if err != nil && !errors.Is(err, io.ErrClosedPipe) {
			select {
			case m.Errors <- err:
			default:
			}
		}
	}()
	return m, nil
}

type replySink struct{ model *Model }

func (s replySink) Write(data []byte) (int, error) {
	select {
	case s.model.Replies <- append([]byte(nil), data...):
		return len(data), nil
	case <-s.model.done:
		return 0, io.ErrClosedPipe
	}
}

func (m *Model) signal() { close(m.changed); m.changed = make(chan struct{}) }
func (m *Model) Append(data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return io.ErrClosedPipe
	}
	for len(data) > 0 {
		n := min(len(data), 16<<10)
		chunk := append([]byte(nil), data[:n]...)
		if _, err := m.vt.Write(chunk); err != nil {
			select {
			case m.Errors <- err:
			default:
			}
			return err
		}
		for m.count > 0 && (m.bytes+len(chunk)+64 > MaxBytes || m.count == MaxEvents) {
			m.bytes -= len(m.ring[m.head].Data) + 64
			m.ring[m.head] = protocol.TerminalEvent{}
			m.head = (m.head + 1) % MaxEvents
			m.count--
		}
		m.seq++
		event := protocol.TerminalEvent{Seq: m.seq, Data: chunk}
		m.ring[(m.head+m.count)%MaxEvents] = event
		if m.recorder != nil {
			m.recorder(event, nil)
			m.recordBytes += len(chunk) + 64
			if m.recordBytes >= 256<<10 {
				m.checkpoint()
			}
		}
		m.count++
		m.bytes += len(chunk) + 64
		data = data[n:]
	}
	m.signal()
	return nil
}

func (m *Model) Seq() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.seq
}

func (m *Model) Snapshot() protocol.TerminalScreen {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}
func (m *Model) snapshotLocked() protocol.TerminalScreen {
	s := protocol.TerminalScreen{Columns: m.vt.Width(), Rows: m.vt.Height(), Lines: make([]string, m.vt.Height()), Alternate: m.vt.IsAltScreen(), AppliedThrough: m.seq, Epoch: m.epoch, CursorHidden: m.vt.CursorHidden()}
	pos := m.vt.CursorPosition()
	s.CursorX, s.CursorY = pos.X, pos.Y
	s.Wrapped = m.vt.WrappedRows()
	for y := 0; y < s.Rows; y++ {
		var row strings.Builder
		for x := 0; x < s.Columns; {
			cell := m.vt.CellAt(x, y)
			if cell == nil || cell.Content == "" {
				row.WriteByte(' ')
				x++
			} else {
				row.WriteString(cell.Content)
				x += max(1, cell.Width)
			}
		}
		s.Lines[y] = row.String()
	}
	// Restore the active screen, attributes and input modes, without running a shell.
	// Live consumers with a valid cursor replay ordered resize and ANSI events;
	// snapshots recover a new consumer or an expired raw cursor.
	s.ANSI = m.vt.SnapshotANSI()
	return s
}

func (m *Model) Read(after uint64) (protocol.TerminalPage, <-chan struct{}, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := protocol.TerminalPage{Events: []protocol.TerminalEvent{}, NextAfter: after, FirstAvailable: m.seq + 1, Epoch: m.epoch}
	if m.count > 0 {
		p.FirstAvailable = m.ring[m.head].Seq
	}
	if after > m.seq {
		return p, m.changed, protocol.Fail("INVALID_ARGUMENT", "终端游标超过输出末尾")
	}
	if after+1 < p.FirstAvailable {
		err := protocol.Fail("CURSOR_EXPIRED", "终端原始输出已过期，请读取屏幕快照恢复")
		err.Details["first_available_seq"] = p.FirstAvailable
		return p, m.changed, err
	}
	bytes := 0
	for i := int(after + 1 - p.FirstAvailable); i < m.count; i++ {
		e := m.ring[(m.head+i)%MaxEvents]
		if bytes+len(e.Data) > 64<<10 || len(p.Events) == 128 {
			p.HasMore = true
			break
		}
		p.Events = append(p.Events, e)
		bytes += len(e.Data)
		p.NextAfter = e.Seq
	}
	return p, m.changed, nil
}

func (m *Model) Resize(columns, rows int) error {
	if !ValidSize(columns, rows) {
		return protocol.Fail("INVALID_ARGUMENT", "终端尺寸无效")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return io.ErrClosedPipe
	}
	m.vt.Resize(columns, rows)
	m.epoch++
	// Resize shares the raw sequence so a recorded output byte cannot cross a
	// geometry change during replay, including in live consumers.
	for m.count > 0 && (m.bytes+64 > MaxBytes || m.count == MaxEvents) {
		m.bytes -= len(m.ring[m.head].Data) + 64
		m.ring[m.head] = protocol.TerminalEvent{}
		m.head = (m.head + 1) % MaxEvents
		m.count--
	}
	m.seq++
	event := protocol.TerminalEvent{Seq: m.seq, Data: []byte{}, Kind: "resize", Columns: columns, Rows: rows}
	m.ring[(m.head+m.count)%MaxEvents] = event
	m.count++
	m.bytes += 64
	if m.recorder != nil {
		m.recorder(event, nil)
		m.recordBytes += 64
		if m.recordBytes >= 256<<10 {
			m.checkpoint()
		}
	}
	m.signal()
	return nil
}
func (m *Model) Close() {
	// Unblock the parser/reply pump before taking the lock held by Append.
	m.closeOnce.Do(func() { close(m.done); m.responsePipe.Close() })
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.closed {
		m.checkpoint()
		m.closed = true
		m.signal()
	}
}

// Recorder callbacks run under the model lock and must only enqueue bounded
// in-memory work. This makes stdout, stderr, resize and snapshots one ordering.
func (m *Model) SetRecorder(record func(protocol.TerminalEvent, *protocol.TerminalScreen)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.recorder = record
	m.checkpoint()
}
func (m *Model) checkpoint() {
	if m.recorder == nil {
		return
	}
	screen := m.snapshotLocked()
	screen.ANSI = m.vt.SnapshotReplayANSI()
	m.recorder(protocol.TerminalEvent{}, &screen)
	m.recordBytes = 0
}

// NewDisplay retains a bounded main-screen history for projected desktop
// displays. Parser-generated replies must never become user input.
func NewDisplay(columns, rows int) (*Model, error) {
	m, err := NewReplay(columns, rows)
	if err != nil {
		return nil, err
	}
	m.vt.SetScrollbackSize(300)
	return m, nil
}

// Display reads cells, styles and history at one sequence. SnapshotANSI
// includes incomplete control strings and must not cross the privacy boundary.
func (m *Model) Display(after uint64, desktop bool) (protocol.TerminalScreen, string, []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if desktop && after != 0 && after == m.seq {
		return protocol.TerminalScreen{AppliedThrough: m.seq}, "", nil
	}
	s := m.snapshotLocked()
	s.ANSI = ""
	if !desktop {
		return s, "", nil
	}
	var history []string
	if !s.Alternate {
		for _, line := range m.vt.Scrollback().Lines() {
			history = append(history, strings.TrimRight(line.String(), " "))
		}
	}
	return s, m.vt.Render(), history
}
