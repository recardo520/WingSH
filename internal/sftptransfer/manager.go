package sftptransfer

import (
	"context"
	"errors"
	"github.com/pkg/sftp"
	"io"
	"os"
	"sync"
	"sync/atomic"
	"time"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

const (
	sftpCopyBufferSize     = 256 << 10
	sftpProgressInterval   = 150 * time.Millisecond
	sftpMaxRetainedRecords = 200
	sftpMaxRenameAttempts  = 100
	sftpCleanupTimeout     = 5 * time.Second
)

// Manager owns transfer state and I/O. The coordinator mutex also guards
// connection admission and shutdown; Locked methods require that same mutex.
type Manager struct {
	mu            *sync.Mutex
	ctx           context.Context
	workers       *sync.WaitGroup
	deps          Dependencies
	options       atomic.Pointer[Options]
	seq           uint64
	transfers     map[string]*sftpTransfer
	transferOrder []string
	ops           map[string]*sftpActiveOp
	runningByConn map[string]int
	sink          func(protocol.SFTPTransferEvent)
}

// Dependencies are coordinator operations called with its mutex held.
// Returned host/connection values are snapshots; registries remain private to Core.
type Dependencies struct {
	Mu                       *sync.Mutex
	Context                  context.Context
	Workers                  *sync.WaitGroup
	ClosedLocked             func() bool
	ValidateConnectionLocked func(string) (protocol.Connection, *sshconn.Connection, protocol.Host, error)
	AffectedHostsLocked      func(string) map[string]bool
	TrustMatchesLocked       func(string, string) bool
}

// Options inject filesystem operations and capability restrictions. Updates publish
// immutable snapshots; callbacks receive copied views outside the coordinator lock.
type Options struct {
	DisablePosixRename   bool
	DisableHardlink      bool
	WindowsNameRules     bool
	CaseInsensitiveCheck bool
	BeforeCommitHook     func(protocol.SFTPTransferView, *sftp.Client) error
	AfterCommitEnter     func(protocol.SFTPTransferView)
	OnChunkHook          func(protocol.SFTPTransferView, int64) error
	LocalLinkFn          func(oldname, newname string) error
	LocalNoClobberFn     func(tmpPath, targetPath string) (bool, error)
	RootLinkFn           func(root *os.Root, oldname, newname string) error
	RootNoClobberFn      func(parentDir *os.File, tmpBase, targetBase string) (bool, error)
	DirChmodFn           func(client *sftp.Client, remotePath string, mode os.FileMode) error
}

func New(d Dependencies) *Manager {
	m := &Manager{mu: d.Mu, ctx: d.Context, workers: d.Workers, deps: d}
	m.options.Store(&Options{})
	return m
}

func (c *Manager) Configure(change func(*Options)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	options := *c.options.Load()
	change(&options)
	c.options.Store(&options)
}

func (c *Manager) hookView(tr *sftpTransfer) protocol.SFTPTransferView {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cloneTransferViewLocked(tr)
}

func (c *Manager) validateSFTPConnectionLocked(id string) (protocol.Connection, *sshconn.Connection, protocol.Host, error) {
	return c.deps.ValidateConnectionLocked(id)
}

func (c *Manager) RunningCountLocked(id string) int { return c.runningByConn[id] }

type sftpActiveOp struct {
	id           string
	hostID       string
	connectionID string
	blocking     bool
	cancel       context.CancelFunc
}

type sftpTransfer struct {
	view           protocol.SFTPTransferView
	initialPolicy  string
	policy         string
	cancel         context.CancelFunc
	abortErr       *protocol.Error
	committing     bool
	dirState       *sftpDirState
	pinnedRoot     *os.Root
	destRoot       *os.Root
	destParentDir  string
	destFolderName string
}

func (tr *sftpTransfer) closePinnedRootsLocked() {
	if tr == nil {
		return
	}
	if tr.destRoot != nil {
		_ = tr.destRoot.Close()
		tr.destRoot = nil
	}
	if tr.pinnedRoot != nil {
		_ = tr.pinnedRoot.Close()
		tr.pinnedRoot = nil
	}
}

type sftpConflictSignal struct {
	conflict protocol.SFTPTransferConflict
}

func (e *sftpConflictSignal) Error() string { return "sftp conflict: " + e.conflict.Kind }

var errSFTPSkipped = errors.New("sftp skipped")

func (c *Manager) initSFTPLocked() {
	if c.transfers == nil {
		c.transfers = map[string]*sftpTransfer{}
	}
	if c.ops == nil {
		c.ops = map[string]*sftpActiveOp{}
	}
	if c.runningByConn == nil {
		c.runningByConn = map[string]int{}
	}
}

// SetSink registers a desktop callback for throttled transfer
// updates. The sink is always invoked outside Core.mu and never triggers
// full Snapshot refreshes.
func (c *Manager) SetSink(fn func(protocol.SFTPTransferEvent)) {
	c.mu.Lock()
	c.sink = fn
	c.mu.Unlock()
}

func (c *Manager) emitSFTPEvents(sink func(protocol.SFTPTransferEvent), events []protocol.SFTPTransferEvent) {
	Notifications{sink: sink, events: events}.Emit()
}

// Notifications captures the sink and immutable event views under Core.mu.
// Dispatch after releasing Core.mu so desktop callbacks can reenter the core.
type Notifications struct {
	sink   func(protocol.SFTPTransferEvent)
	events []protocol.SFTPTransferEvent
}

func (c *Manager) NotificationsLocked(events []protocol.SFTPTransferEvent) Notifications {
	return Notifications{sink: c.sink, events: events}
}

func (n Notifications) Pending() bool {
	return n.sink != nil && len(n.events) > 0
}

func (n Notifications) Emit() {
	if !n.Pending() {
		return
	}
	for _, evt := range n.events {
		n.sink(evt)
	}
}

func (c *Manager) cloneTransferViewLocked(tr *sftpTransfer) protocol.SFTPTransferView {
	v := tr.view
	if v.Conflict != nil {
		cp := *v.Conflict
		if cp.ExistingModTime != nil {
			t := *cp.ExistingModTime
			cp.ExistingModTime = &t
		}
		v.Conflict = &cp
	}
	if v.Error != nil {
		cp := *v.Error
		v.Error = &cp
	}
	if v.EndedAt != nil {
		t := *v.EndedAt
		v.EndedAt = &t
	}
	if len(v.SkippedEntries) > 0 {
		v.SkippedEntries = append([]string(nil), v.SkippedEntries...)
	}
	if len(v.FailedEntries) > 0 {
		v.FailedEntries = append([]protocol.SFTPTransferFileError(nil), v.FailedEntries...)
	}
	return v
}

func (c *Manager) bumpTransferLocked(tr *sftpTransfer) protocol.SFTPTransferEvent {
	if tr.view.Terminal() {
		tr.closePinnedRootsLocked()
	}
	now := time.Now().UTC()
	tr.view.Version++
	tr.view.UpdatedAt = now
	c.seq++
	tr.view.Seq = c.seq
	return protocol.SFTPTransferEvent{
		Seq:      c.seq,
		Transfer: c.cloneTransferViewLocked(tr),
	}
}

func (c *Manager) streamCopy(ctx context.Context, tr *sftpTransfer, dst io.Writer, src io.Reader, total int64) (int64, error) {
	buf := make([]byte, sftpCopyBufferSize)
	var written int64
	started := time.Now()
	lastEmit := started
	var lastBytes int64
	c.updateSFTPProgress(tr, 0, total, 0)

	for {
		if err := ctx.Err(); err != nil {
			return written, err
		}
		nr, rerr := src.Read(buf)
		if nr > 0 {
			nw, werr := dst.Write(buf[:nr])
			if nw > 0 {
				written += int64(nw)
			}
			if werr != nil {
				return written, werr
			}
			if nr != nw {
				return written, io.ErrShortWrite
			}
			if hook := c.options.Load().OnChunkHook; hook != nil {
				if herr := hook(c.hookView(tr), written); herr != nil {
					return written, herr
				}
			}
			now := time.Now()
			if dt := now.Sub(lastEmit); dt >= sftpProgressInterval {
				speed := int64(float64(written-lastBytes) / dt.Seconds())
				c.updateSFTPProgress(tr, written, total, max(speed, 0))
				lastEmit = now
				lastBytes = written
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return written, rerr
		}
	}
	return written, nil
}

var windowsReservedNames = []string{
	"CON", "PRN", "AUX", "NUL",
	"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
	"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³",
	"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
}
