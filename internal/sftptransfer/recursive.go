package sftptransfer

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"
	"wingsh/internal/protocol"
)

type sftpDirPlanDir struct {
	relPosix string
	mode     os.FileMode
}

type sftpDirPlanFile struct {
	relPosix   string
	remotePath string
	size       int64
	mode       os.FileMode
}

type sftpDirState struct {
	scanned         bool
	dirs            []sftpDirPlanDir
	dirIdx          int
	failedDirs      map[string]string
	pendingDirModes map[string]os.FileMode
	files           []sftpDirPlanFile
	fileIdx         int
	batchPolicy     string
	nextFilePolicy  string
	totalBytes      int64
	bytesDoneBase   int64
	completedFiles  int
	skippedFiles    int
	failedFiles     int
	skippedEntries  []string
	failedEntries   []protocol.SFTPTransferFileError
}

func (ds *sftpDirState) recordSkip(msg string) {
	ds.skippedFiles++
	if len(ds.skippedEntries) < protocol.MaxSFTPReportEntries {
		ds.skippedEntries = append(ds.skippedEntries, msg)
	}
}

func (ds *sftpDirState) recordFailure(relPath, code, msg string) {
	ds.failedFiles++
	if len(ds.failedEntries) < protocol.MaxSFTPReportEntries {
		ds.failedEntries = append(ds.failedEntries, protocol.SFTPTransferFileError{
			Path:    relPath,
			Code:    code,
			Message: msg,
		})
	}
}

func (ds *sftpDirState) markDirFailed(relPosix, msg string) {
	if ds.failedDirs == nil {
		ds.failedDirs = map[string]string{}
	}
	ds.failedDirs[relPosix] = msg
}

func (ds *sftpDirState) failedAncestor(relPosix string) (string, string, bool) {
	if len(ds.failedDirs) == 0 || relPosix == "" || relPosix == "." {
		return "", "", false
	}
	cur := ""
	for _, seg := range strings.Split(relPosix, "/") {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		if msg, bad := ds.failedDirs[cur]; bad {
			return cur, msg, true
		}
	}
	return "", "", false
}

func (c *Manager) endSFTPCommit(tr *sftpTransfer) {
	c.mu.Lock()
	tr.committing = false
	c.mu.Unlock()
}

func (c *Manager) syncDirProgress(tr *sftpTransfer, ds *sftpDirState, currentFile string, transferredBytes, speed int64, forceEmit bool) {
	c.mu.Lock()
	if tr.view.State != "running" {
		c.mu.Unlock()
		return
	}
	tr.view.CurrentFile = currentFile
	tr.view.TotalBytes = ds.totalBytes
	tr.view.TransferredBytes = transferredBytes
	tr.view.SpeedBPS = speed
	tr.view.TotalFiles = len(ds.files)
	tr.view.CompletedFiles = ds.completedFiles
	tr.view.SkippedFiles = ds.skippedFiles
	tr.view.FailedFiles = ds.failedFiles
	if len(ds.skippedEntries) > 0 {
		tr.view.SkippedEntries = append([]string(nil), ds.skippedEntries...)
	} else {
		tr.view.SkippedEntries = nil
	}
	if len(ds.failedEntries) > 0 {
		tr.view.FailedEntries = append([]protocol.SFTPTransferFileError(nil), ds.failedEntries...)
	} else {
		tr.view.FailedEntries = nil
	}
	var events []protocol.SFTPTransferEvent
	if forceEmit {
		events = append(events, c.bumpTransferLocked(tr))
	}
	sink := c.sink
	c.mu.Unlock()
	c.emitSFTPEvents(sink, events)
}

// ValidateDropTarget validates a frozen drop target captured at OS drop time.
func (c *Manager) ValidateDropTarget(hostID, connID, remoteDir string) error {
	if !protocol.ValidSFTPPath(remoteDir) {
		return protocol.Fail("REMOTE_PATH_INVALID", "远端投放目录路径无效")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, _, h, err := c.validateSFTPConnectionLocked(connID)
	if err != nil {
		return err
	}
	if h.ID != hostID {
		return protocol.Fail("PERMISSION_DENIED", "投放目标连接与主机不匹配")
	}
	return nil
}

func (c *Manager) streamCopyWithOffset(ctx context.Context, tr *sftpTransfer, dst io.Writer, src io.Reader, baseOffset, total int64) (int64, error) {
	buf := make([]byte, sftpCopyBufferSize)
	var written int64
	lastEmit := time.Now()
	var lastBytes int64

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
				if herr := hook(c.hookView(tr), baseOffset+written); herr != nil {
					return written, herr
				}
			}
			now := time.Now()
			if dt := now.Sub(lastEmit); dt >= sftpProgressInterval {
				speed := int64(float64(written-lastBytes) / dt.Seconds())
				c.updateSFTPProgress(tr, baseOffset+written, total, max(speed, 0))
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

func isFatalTransferErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var protoErr *protocol.Error
	if errors.As(err, &protoErr) {
		switch protoErr.Code {
		case "CONNECTION_UNAVAILABLE", "SFTP_UNAVAILABLE", "CHANNEL_QUEUE_TIMEOUT", "QUOTA_EXCEEDED":
			return true
		}
	}
	return false
}
