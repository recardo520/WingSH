package core

import (
	"context"
	"sync"

	"wingsh/internal/protocol"
	"wingsh/internal/sftptransfer"
	"wingsh/internal/store"
)

type Core struct {
	kubeOps   map[string]*kubeOperation
	kubePages map[string]kubePage
	mu        sync.Mutex
	db        *store.Store

	changed        chan struct{}
	desktopReady   chan struct{}
	desktopChanges DesktopChanges
	desktopSeq     uint64
	ctx            context.Context
	cancel         context.CancelFunc
	workers        sync.WaitGroup
	notify         func(string, string)

	pruneError string

	closeOnce    sync.Once
	closeErr     error
	closed       bool
	storageError string

	secrets         secretRuntime
	fileState       fileRuntime
	workspaceState  workspaceRuntime
	hostState       hostRuntime
	connectionState connectionRuntime
	jobState        jobRuntime
	terminalState   terminalRuntime
	privacyState    privacyRuntime
	reportState     reportRuntime
	outputState     outputRuntime
	sleepState      sleepRuntime
	sftpState       *sftptransfer.Manager
}

func New(db *store.Store, notify func(string, string), sleep func(bool) error) (*Core, error) {
	if err := db.Recover(); err != nil {
		return nil, err
	}
	hosts, err := db.Hosts()
	if err != nil {
		return nil, err
	}
	storedKeys, err := db.HostPrivateKeyIDs()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	c := &Core{
		db:              db,
		hostState:       newHostRuntime(hosts, storedKeys),
		connectionState: newConnectionRuntime(),
		jobState:        newJobRuntime(),
		changed:         make(chan struct{}),
		desktopReady:    make(chan struct{}, 1),
		ctx:             ctx,
		cancel:          cancel,
		notify:          notify,
		sleepState:      sleepRuntime{sleep: sleep},
	}
	if err := c.initSecrets(); err != nil {
		cancel()
		return nil, err
	}
	c.sftpState = c.newSFTPManager()
	if err := c.initPrivacy(ctx); err != nil {
		cancel()
		c.closePrivacyModel()
		return nil, err
	}
	c.workers.Add(3)
	go c.privacyStatsLoop()
	go c.auditLoop()
	go c.maintenance()
	return c, nil
}

// Changed returns a channel that closes on the next core state mutation.
func (c *Core) Changed() <-chan struct{} {
	c.mu.Lock()
	ch := c.changed
	c.mu.Unlock()
	return ch
}

func asError(err error) *protocol.Error { return protocol.AsError(err) }

func (c *Core) DataDirectory() string { return c.db.Directory() }
