package core

import (
	"context"
	"wingsh/internal/protocol"
	"wingsh/internal/sftptransfer"
	"wingsh/internal/sshconn"
)

func (c *Core) newSFTPManager() *sftptransfer.Manager {
	return sftptransfer.New(sftptransfer.Dependencies{
		Mu: &c.mu, Context: c.ctx, Workers: &c.workers,
		ClosedLocked:             func() bool { return c.closed },
		ValidateConnectionLocked: c.validateSFTPConnectionLocked,
		AffectedHostsLocked: func(hostID string) map[string]bool {
			hosts := map[string]bool{hostID: true}
			for id, h := range c.hostState.hosts {
				if h.JumpHostID == hostID {
					hosts[id] = true
				}
			}
			return hosts
		},
		TrustMatchesLocked: func(connID, hostID string) bool {
			lc := c.connectionState.connections[connID]
			h := c.hostState.hosts[hostID]
			return lc != nil && lc.conn != nil && h.TrustedKey == lc.conn.Host.TrustedKey && (h.JumpHostID == "" || c.hostState.hosts[h.JumpHostID].Fingerprint == lc.jumpFingerprint)
		},
	})
}
func (c *Core) validateSFTPConnectionLocked(connID string) (protocol.Connection, *sshconn.Connection, protocol.Host, error) {
	if c.closed {
		return protocol.Connection{}, nil, protocol.Host{}, protocol.Fail("RESOURCE_BUSY", "应用正在退出")
	}
	lc := c.connectionState.connections[connID]
	if lc == nil || lc.conn == nil || lc.view.State != "ready" || !lc.conn.Alive() {
		return protocol.Connection{}, nil, protocol.Host{}, protocol.Fail("CONNECTION_UNAVAILABLE", "SFTP 操作需要已就绪的 SSH 连接")
	}
	h, ok := c.hostState.hosts[lc.view.HostID]
	if !ok {
		return protocol.Connection{}, nil, protocol.Host{}, protocol.Fail("NOT_FOUND", "主机不存在")
	}
	if h.TrustedKey != lc.conn.Host.TrustedKey || (h.JumpHostID != "" && c.hostState.hosts[h.JumpHostID].Fingerprint != lc.jumpFingerprint) {
		return protocol.Connection{}, nil, protocol.Host{}, protocol.Fail("CONNECTION_UNAVAILABLE", "连接信任已变化，请重新连接")
	}
	return lc.view, lc.conn, h, nil
}

func (c *Core) SetSFTPTransferSink(fn func(protocol.SFTPTransferEvent)) {
	c.sftpState.SetSink(fn)
}
func (c *Core) SFTPHome(ctx context.Context, connID string) (string, error) {
	return c.sftpState.Home(ctx, connID)
}
func (c *Core) SFTPList(ctx context.Context, p protocol.SFTPListParams) (protocol.SFTPListResult, error) {
	return c.sftpState.List(ctx, p)
}
func (c *Core) SFTPMkdir(ctx context.Context, p protocol.SFTPMkdirParams) error {
	return c.sftpState.Mkdir(ctx, p)
}
func (c *Core) SFTPRename(ctx context.Context, p protocol.SFTPRenameParams) error {
	return c.sftpState.Rename(ctx, p)
}
func (c *Core) SFTPRemove(ctx context.Context, p protocol.SFTPRemoveParams) error {
	return c.sftpState.Remove(ctx, p)
}
func (c *Core) SFTPChmod(ctx context.Context, p protocol.SFTPChmodParams) error {
	return c.sftpState.Chmod(ctx, p)
}
func (c *Core) SFTPUpload(p protocol.SFTPUploadParams) (protocol.SFTPTransferView, error) {
	return c.sftpState.Upload(p)
}
func (c *Core) SFTPDownload(p protocol.SFTPDownloadParams) (protocol.SFTPTransferView, error) {
	return c.sftpState.Download(p)
}
func (c *Core) SFTPTransfers(hostID string) protocol.SFTPTransferSnapshot {
	return c.sftpState.Transfers(hostID)
}
func (c *Core) SFTPCancelTransfer(id string) (protocol.SFTPTransferView, error) {
	return c.sftpState.CancelTransfer(id)
}
func (c *Core) SFTPResolveConflict(p protocol.SFTPResolveConflictParams) (protocol.SFTPTransferView, error) {
	return c.sftpState.ResolveConflict(p)
}
func (c *Core) SFTPRetryTransfer(id string) (protocol.SFTPTransferView, error) {
	return c.sftpState.RetryTransfer(id)
}
func (c *Core) SFTPClearTransfers(hostID string) int { return c.sftpState.ClearTransfers(hostID) }
func (c *Core) ValidateSFTPDropTarget(hostID, connID, remoteDir string) error {
	return c.sftpState.ValidateDropTarget(hostID, connID, remoteDir)
}
func (c *Core) SFTPUploadDir(p protocol.SFTPUploadDirParams) (protocol.SFTPTransferView, error) {
	return c.sftpState.UploadDir(p)
}
func (c *Core) SFTPDownloadDir(p protocol.SFTPDownloadDirParams) (protocol.SFTPTransferView, error) {
	return c.sftpState.DownloadDir(p)
}
