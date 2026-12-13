package sftptransfer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

func (c *Manager) executeSFTPDownload(ctx context.Context, tr *sftpTransfer, remote *sshconn.Connection, policy string) (string, string, int64, error) {
	remotePath := tr.view.RemotePath
	targetPath := tr.view.LocalPath

	var preservedMode os.FileMode
	hasPreservedMode := false
	if existing, lerr := os.Lstat(targetPath); lerr == nil {
		if existing.IsDir() {
			return "", "", 0, protocol.Fail("INVALID_ARGUMENT", "本地目标路径是目录")
		}
		conflict := buildLocalConflict(targetPath, existing)
		switch policy {
		case "", "ask":
			conflict.Kind = "exists"
			return "", "", 0, &sftpConflictSignal{conflict: conflict}
		case "skip":
			return "", "", 0, errSFTPSkipped
		case "overwrite":
			if existing.Mode().IsRegular() {
				preservedMode = existing.Mode().Perm()
				hasPreservedMode = true
			}
		case "rename":
			// Proceed; final local filename chosen atomically on commit.
		}
	} else if !os.IsNotExist(lerr) {
		return "", "", 0, lerr
	}

	client, release, err := remote.OpenOrdinarySFTP(ctx, true)
	if err != nil {
		return "", "", 0, err
	}
	closeDone := make(chan struct{})
	stopCancel := context.AfterFunc(ctx, func() {
		release()
		close(closeDone)
	})
	defer func() {
		if !stopCancel() {
			<-closeDone
		}
		release()
	}()

	rinfo, err := client.Stat(remotePath)
	if err != nil {
		return "", "", 0, err
	}
	if !rinfo.Mode().IsRegular() {
		return "", "", 0, protocol.Fail("INVALID_ARGUMENT", "单文件下载仅支持远端普通文件")
	}
	totalBytes := rinfo.Size()
	remoteMode := rinfo.Mode().Perm()

	src, err := client.Open(remotePath)
	if err != nil {
		return "", "", 0, err
	}
	defer src.Close()

	localDir := filepath.Dir(targetPath)
	tmpPath := filepath.Join(localDir, fmt.Sprintf(".wingsh-dl-%s.part", randomHex(6)))
	dst, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", "", 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	written, err := c.streamCopy(ctx, tr, dst, src, totalBytes)
	if err != nil {
		_ = dst.Close()
		return "", "", 0, err
	}
	if written != totalBytes {
		_ = dst.Close()
		return "", "", 0, protocol.Fail("IO_ERROR", "下载字节数与远端文件不一致")
	}
	if err = dst.Sync(); err != nil {
		_ = dst.Close()
		return "", "", 0, err
	}
	if err = dst.Close(); err != nil {
		return "", "", 0, err
	}

	if runtime.GOOS != "windows" {
		desiredMode := conservativeNewFileMode(remoteMode, remoteMode != 0)
		if hasPreservedMode && policy == "overwrite" {
			desiredMode = preservedMode
		}
		if err = os.Chmod(tmpPath, desiredMode); err != nil {
			return "", "", 0, err
		}
	}

	if hook := c.options.Load().BeforeCommitHook; hook != nil {
		if err = hook(c.hookView(tr), client); err != nil {
			return "", "", 0, err
		}
	}

	if err = c.beginSFTPCommit(tr, ctx); err != nil {
		return "", "", 0, err
	}

	finalPath := targetPath
	switch policy {
	case "", "ask":
		existed, cerr := c.localCommitNoClobber(tmpPath, targetPath)
		if cerr != nil {
			return "", "", 0, cerr
		}
		if existed {
			if existing, lerr := os.Lstat(targetPath); lerr == nil {
				conflict := buildLocalConflict(targetPath, existing)
				conflict.Kind = "exists"
				return "", "", 0, &sftpConflictSignal{conflict: conflict}
			}
			return "", "", 0, protocol.Fail("FILE_CONFLICT", "本地目标文件在提交前已出现")
		}
	case "skip":
		existed, cerr := c.localCommitNoClobber(tmpPath, targetPath)
		if cerr != nil {
			return "", "", 0, cerr
		}
		if existed {
			return "", "", 0, errSFTPSkipped
		}
	case "rename":
		var cerr error
		finalPath, cerr = c.localCommitRename(tmpPath, targetPath)
		if cerr != nil {
			return "", "", 0, cerr
		}
	case "overwrite":
		if runtime.GOOS != "windows" && !hasPreservedMode {
			if existing, lerr := os.Lstat(targetPath); lerr == nil && existing.Mode().IsRegular() {
				if err = os.Chmod(tmpPath, existing.Mode().Perm()); err != nil {
					return "", "", 0, fmt.Errorf("保留本地目标文件权限失败: %w", err)
				}
			}
		}
		if err = os.Rename(tmpPath, targetPath); err != nil {
			return "", "", 0, err
		}
	}

	committed = true
	return finalPath, filepath.Base(finalPath), written, nil
}
