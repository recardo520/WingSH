package sshconn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	"wingsh/internal/protocol"
)

type FileSnapshot = protocol.FileSnapshot

func (c *Connection) ReadFile(ctx context.Context, name string) (FileSnapshot, error) {
	if !protocol.ValidRemoteFile(name) {
		return FileSnapshot{}, protocol.Fail("REMOTE_PATH_INVALID", "文件路径须为规范化绝对路径")
	}
	return c.readFileSFTP(ctx, name, protocol.MaxFileBytes)
}

func fileSHA(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

type cachedFile struct {
	snapshot FileSnapshot
	until    time.Time
}

// Two bounded, short-lived immutable snapshots avoid downloading an entire
// file for each 128 KiB binary page. A lost snapshot requires an explicit restart.
func (c *Connection) ReadFilePage(ctx context.Context, name, expected string, after int64) (FileSnapshot, error) {
	if after == 0 {
		data, e := c.ReadFile(ctx, name)
		if e != nil {
			return data, e
		}
		c.fileReadMu.Lock()
		if !c.Alive() {
			c.fileReadMu.Unlock()
			return FileSnapshot{}, protocol.Fail("CONNECTION_UNAVAILABLE", "SSH 已断开")
		}
		for key, value := range c.fileReads {
			if time.Now().After(value.until) {
				delete(c.fileReads, key)
			}
		}
		if len(c.fileReads) >= 2 {
			clear(c.fileReads)
		}
		if c.fileReads == nil {
			c.fileReads = map[string]cachedFile{}
		}
		c.fileReads[name] = cachedFile{data, time.Now().Add(time.Minute)}
		c.fileReadMu.Unlock()
		return data, nil
	}
	c.fileReadMu.Lock()
	defer c.fileReadMu.Unlock()
	cached, ok := c.fileReads[name]
	if expected == "" || !ok || time.Now().After(cached.until) || cached.snapshot.SHA256 != expected {
		delete(c.fileReads, name)
		return FileSnapshot{}, protocol.Fail("FILE_CONFLICT", "文件快照已失效，请从头读取")
	}
	return cached.snapshot, nil
}
