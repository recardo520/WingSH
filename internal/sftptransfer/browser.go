package sftptransfer

import (
	"context"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

// registerSFTPOp atomically validates the connection and registers an active
// SFTP browse/mutation operation under Core.mu so CloseConnection/Close cannot
// race between validation and execution.
func (c *Manager) registerSFTPOp(ctx context.Context, connID string) (*sshconn.Connection, context.Context, func(), error) {
	return c.registerSFTPOpWithMode(ctx, connID, false)
}

func (c *Manager) registerSFTPOpWithMode(ctx context.Context, connID string, blocking bool) (*sshconn.Connection, context.Context, func(), error) {
	c.mu.Lock()
	c.initSFTPLocked()
	_, remote, h, err := c.validateSFTPConnectionLocked(connID)
	if err != nil {
		c.mu.Unlock()
		return nil, nil, nil, err
	}
	opID := protocol.ID("sftpop")
	opCtx, opCancel := context.WithCancel(c.ctx)
	c.ops[opID] = &sftpActiveOp{
		id:           opID,
		hostID:       h.ID,
		connectionID: connID,
		blocking:     blocking,
		cancel:       opCancel,
	}
	c.workers.Add(1)
	c.mu.Unlock()

	stopParent := context.AfterFunc(ctx, opCancel)
	cleanup := func() {
		stopParent()
		opCancel()
		c.mu.Lock()
		delete(c.ops, opID)
		c.mu.Unlock()
		c.workers.Done()
	}
	return remote, opCtx, cleanup, nil
}

func (c *Manager) Home(ctx context.Context, connID string) (string, error) {
	remote, opCtx, done, err := c.registerSFTPOp(ctx, connID)
	if err != nil {
		return "", err
	}
	defer done()
	return remote.SFTPHome(opCtx)
}

func (c *Manager) List(ctx context.Context, p protocol.SFTPListParams) (protocol.SFTPListResult, error) {
	remote, opCtx, done, err := c.registerSFTPOp(ctx, p.ConnectionID)
	if err != nil {
		return protocol.SFTPListResult{}, err
	}
	defer done()
	return remote.SFTPList(opCtx, p.Path)
}

func (c *Manager) Mkdir(ctx context.Context, p protocol.SFTPMkdirParams) error {
	remote, opCtx, done, err := c.registerSFTPOp(ctx, p.ConnectionID)
	if err != nil {
		return err
	}
	defer done()
	return remote.SFTPMkdir(opCtx, p.Path)
}

func (c *Manager) Rename(ctx context.Context, p protocol.SFTPRenameParams) error {
	remote, opCtx, done, err := c.registerSFTPOp(ctx, p.ConnectionID)
	if err != nil {
		return err
	}
	defer done()
	return remote.SFTPRename(opCtx, p.OldPath, p.NewPath)
}

func (c *Manager) Remove(ctx context.Context, p protocol.SFTPRemoveParams) error {
	remote, opCtx, done, err := c.registerSFTPOpWithMode(ctx, p.ConnectionID, p.Recursive)
	if err != nil {
		return err
	}
	defer done()
	if p.Recursive {
		_, err = remote.SFTPRemoveRecursive(opCtx, p.Path)
		return err
	}
	return remote.SFTPRemoveSingle(opCtx, p.Path)
}

func (c *Manager) Chmod(ctx context.Context, p protocol.SFTPChmodParams) error {
	remote, opCtx, done, err := c.registerSFTPOp(ctx, p.ConnectionID)
	if err != nil {
		return err
	}
	defer done()
	return remote.SFTPChmod(opCtx, p.Path, p.Mode)
}
