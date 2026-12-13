package sftptransfer

import (
	"context"
	"fmt"
	"github.com/pkg/sftp"
	"os"
	"path"
	"runtime"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

func (c *Manager) executeSFTPUpload(ctx context.Context, tr *sftpTransfer, remote *sshconn.Connection, policy string) (string, string, int64, error) {
	localPath := tr.view.LocalPath
	targetPath := tr.view.RemotePath

	linfo, err := os.Lstat(localPath)
	if err != nil {
		return "", "", 0, err
	}
	if !linfo.Mode().IsRegular() {
		return "", "", 0, protocol.Fail("INVALID_ARGUMENT", "本地源不是普通文件")
	}
	src, err := os.Open(localPath)
	if err != nil {
		return "", "", 0, err
	}
	defer src.Close()
	finfo, err := src.Stat()
	if err != nil {
		return "", "", 0, err
	}
	if !os.SameFile(linfo, finfo) || !finfo.Mode().IsRegular() {
		return "", "", 0, protocol.Fail("FILE_CONFLICT", "本地源文件在读取前发生变化或不再是普通文件")
	}
	totalBytes := finfo.Size()
	localMode := finfo.Mode().Perm()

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

	_, hasPosixRename := client.HasExtension("posix-rename@openssh.com")
	if c.options.Load().DisablePosixRename {
		hasPosixRename = false
	}
	_, hasHardlink := client.HasExtension("hardlink@openssh.com")
	if c.options.Load().DisableHardlink {
		hasHardlink = false
	}
	_, hasFsync := client.HasExtension("fsync@openssh.com")

	var preservedMode os.FileMode
	hasPreservedMode := false
	if existing, lerr := client.Lstat(targetPath); lerr == nil {
		if existing.IsDir() && existing.Mode()&os.ModeSymlink == 0 {
			return "", "", 0, protocol.Fail("REMOTE_PATH_IS_DIR", "远端同名路径是目录，无法用文件覆盖")
		}
		conflict := buildRemoteConflict(client, targetPath, existing, hasPosixRename)
		switch policy {
		case "", "ask":
			conflict.Kind = "exists"
			return "", "", 0, &sftpConflictSignal{conflict: conflict}
		case "skip":
			return "", "", 0, errSFTPSkipped
		case "overwrite":
			if !hasPosixRename {
				conflict.Kind = "non_atomic_overwrite"
				return "", "", 0, &sftpConflictSignal{conflict: conflict}
			}
			if existing.Mode()&os.ModeSymlink == 0 && existing.Mode().IsRegular() {
				preservedMode = existing.Mode().Perm()
				hasPreservedMode = true
			}
		case "overwrite_non_atomic":
			if existing.Mode()&os.ModeSymlink == 0 && existing.Mode().IsRegular() {
				preservedMode = existing.Mode().Perm()
				hasPreservedMode = true
			}
		case "rename":
			// Proceed to stream to temp file; final name chosen atomically on commit.
		}
	} else if !sshconn.IsMissingSFTP(lerr) {
		return "", "", 0, lerr
	}

	parentDir := path.Dir(targetPath)
	tmpPath := path.Join(parentDir, fmt.Sprintf(".wingsh-up-%s.tmp", randomHex(6)))
	dst, err := client.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return "", "", 0, err
	}
	committed := false
	cleanupTmp := func() {
		if committed {
			return
		}
		if ctx.Err() == nil && remote.Alive() {
			if rmErr := client.Remove(tmpPath); rmErr == nil || sshconn.IsMissingSFTP(rmErr) {
				return
			}
		}
		// Best-effort cleanup on a fresh short-lived ordinary channel if canceled mid-flight.
		if remote.Alive() {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), sftpCleanupTimeout)
			defer cleanCancel()
			_ = remote.WithOrdinarySFTP(cleanCtx, false, func(cf *sftp.Client) error {
				_ = cf.Remove(tmpPath)
				return nil
			})
		}
	}
	defer cleanupTmp()

	if err = dst.Chmod(0600); err != nil {
		_ = dst.Close()
		return "", "", 0, err
	}

	written, err := c.streamCopy(ctx, tr, dst, src, totalBytes)
	if err != nil {
		_ = dst.Close()
		return "", "", 0, err
	}
	if written != totalBytes {
		_ = dst.Close()
		return "", "", 0, protocol.Fail("IO_ERROR", "上传字节数与源文件不一致")
	}
	if hasFsync {
		if err = dst.Sync(); err != nil {
			_ = dst.Close()
			return "", "", 0, fmt.Errorf("远端临时文件同步失败: %w", err)
		}
	}
	if err = dst.Close(); err != nil {
		return "", "", 0, fmt.Errorf("远端临时文件关闭失败: %w", err)
	}

	desiredMode := conservativeNewFileMode(localMode, runtime.GOOS != "windows")
	if hasPreservedMode && (policy == "overwrite" || policy == "overwrite_non_atomic") {
		desiredMode = preservedMode
	}
	if err = client.Chmod(tmpPath, desiredMode); err != nil {
		return "", "", 0, err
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
		existed, cerr := remoteCommitNoClobber(client, tmpPath, targetPath, hasHardlink)
		if cerr != nil {
			return "", "", 0, cerr
		}
		if existed {
			if existing, lerr := client.Lstat(targetPath); lerr == nil {
				conflict := buildRemoteConflict(client, targetPath, existing, hasPosixRename)
				conflict.Kind = "exists"
				return "", "", 0, &sftpConflictSignal{conflict: conflict}
			}
			return "", "", 0, protocol.Fail("FILE_CONFLICT", "远端目标文件在提交前已出现")
		}
	case "skip":
		existed, cerr := remoteCommitNoClobber(client, tmpPath, targetPath, hasHardlink)
		if cerr != nil {
			return "", "", 0, cerr
		}
		if existed {
			return "", "", 0, errSFTPSkipped
		}
	case "rename":
		var cerr error
		finalPath, cerr = remoteCommitRename(client, tmpPath, targetPath, hasHardlink)
		if cerr != nil {
			return "", "", 0, cerr
		}
	case "overwrite":
		if hasPosixRename {
			if !hasPreservedMode {
				// Target may have appeared concurrently; preserve its mode if regular.
				if existing, lerr := client.Lstat(targetPath); lerr == nil {
					if existing.IsDir() && existing.Mode()&os.ModeSymlink == 0 {
						return "", "", 0, protocol.Fail("REMOTE_PATH_IS_DIR", "远端同名路径是目录，无法用文件覆盖")
					}
					if existing.Mode()&os.ModeSymlink == 0 && existing.Mode().IsRegular() {
						if err = client.Chmod(tmpPath, existing.Mode().Perm()); err != nil {
							return "", "", 0, fmt.Errorf("保留远端目标文件权限失败: %w", err)
						}
					}
				}
			}
			if err = client.PosixRename(tmpPath, targetPath); err != nil {
				return "", "", 0, err
			}
		} else {
			existed, cerr := remoteCommitNoClobber(client, tmpPath, targetPath, hasHardlink)
			if cerr != nil {
				return "", "", 0, cerr
			}
			if existed {
				existing, lerr := client.Lstat(targetPath)
				var conflict protocol.SFTPTransferConflict
				if lerr == nil {
					conflict = buildRemoteConflict(client, targetPath, existing, false)
				} else {
					conflict = protocol.SFTPTransferConflict{TargetPath: targetPath, SupportsPosixRename: false}
				}
				conflict.Kind = "non_atomic_overwrite"
				return "", "", 0, &sftpConflictSignal{conflict: conflict}
			}
		}
	case "overwrite_non_atomic":
		if existing, lerr := client.Lstat(targetPath); lerr == nil {
			if existing.IsDir() && existing.Mode()&os.ModeSymlink == 0 {
				return "", "", 0, protocol.Fail("REMOTE_PATH_IS_DIR", "远端同名路径是目录，无法用文件覆盖")
			}
			if !hasPreservedMode && existing.Mode()&os.ModeSymlink == 0 && existing.Mode().IsRegular() {
				if err = client.Chmod(tmpPath, existing.Mode().Perm()); err != nil {
					return "", "", 0, fmt.Errorf("保留远端目标文件权限失败: %w", err)
				}
			}
			if err = client.Remove(targetPath); err != nil && !sshconn.IsMissingSFTP(err) {
				return "", "", 0, err
			}
		} else if !sshconn.IsMissingSFTP(lerr) {
			return "", "", 0, lerr
		}
		if err = client.Rename(tmpPath, targetPath); err != nil {
			return "", "", 0, err
		}
	}

	committed = true
	return finalPath, path.Base(finalPath), written, nil
}
