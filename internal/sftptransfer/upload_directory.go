package sftptransfer

import (
	"context"
	"errors"
	"fmt"
	"github.com/pkg/sftp"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"wingsh/internal/protocol"
	"wingsh/internal/sshconn"
)

// UploadDir enqueues a recursive local-to-remote directory upload.
// Semantics: per-file atomic commit, NOT whole-directory atomic replacement.
// The selected local source root is pinned via *os.Root at enqueue time so later
// symlink swaps on ancestor paths cannot redirect reads outside the chosen tree.
func (c *Manager) UploadDir(p protocol.SFTPUploadDirParams) (protocol.SFTPTransferView, error) {
	policy, err := validSFTPConflictPolicy(p.ConflictPolicy)
	if err != nil {
		return protocol.SFTPTransferView{}, err
	}
	localPath := p.LocalPath
	if localPath == "" || !filepath.IsAbs(localPath) {
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "本地上传文件夹路径须为绝对路径")
	}
	localPath = filepath.Clean(localPath)
	remoteDir := p.RemoteDir
	if !protocol.ValidSFTPPath(remoteDir) {
		return protocol.SFTPTransferView{}, protocol.Fail("REMOTE_PATH_INVALID", "远端目标目录路径无效")
	}
	folderName := p.RemoteName
	if folderName == "" {
		folderName = filepath.Base(localPath)
	}
	if !protocol.ValidSFTPName(folderName) {
		return protocol.SFTPTransferView{}, protocol.Fail("REMOTE_PATH_INVALID", "文件夹名称包含非法字符")
	}
	remoteRoot := path.Join(remoteDir, folderName)
	if !protocol.ValidRemoteFile(remoteRoot) {
		return protocol.SFTPTransferView{}, protocol.Fail("REMOTE_PATH_INVALID", "远端目标目录路径无效")
	}

	srcRoot, err := openNoSymlinkRootDir(localPath)
	if err != nil {
		return protocol.SFTPTransferView{}, err
	}

	now := time.Now().UTC()
	var created protocol.SFTPTransferView
	var events []protocol.SFTPTransferEvent

	c.mu.Lock()
	c.initSFTPLocked()
	_, _, h, err := c.validateSFTPConnectionLocked(p.ConnectionID)
	if err != nil {
		c.mu.Unlock()
		_ = srcRoot.Close()
		return protocol.SFTPTransferView{}, err
	}
	c.pruneSFTPTransfersLocked()
	tr := &sftpTransfer{
		initialPolicy: policy,
		policy:        policy,
		pinnedRoot:    srcRoot,
		view: protocol.SFTPTransferView{
			ID:           protocol.ID("xfer"),
			HostID:       h.ID,
			ConnectionID: p.ConnectionID,
			Direction:    "upload",
			Scope:        "directory",
			LocalPath:    localPath,
			RemotePath:   remoteRoot,
			FileName:     folderName,
			State:        "queued",
			CreatedAt:    now,
			UpdatedAt:    now,
		},
	}
	c.transfers[tr.view.ID] = tr
	c.transferOrder = append(c.transferOrder, tr.view.ID)
	events = append(events, c.bumpTransferLocked(tr))
	created = c.cloneTransferViewLocked(tr)
	events = append(events, c.ScheduleLocked()...)
	if cur, ok := c.transfers[tr.view.ID]; ok {
		created = c.cloneTransferViewLocked(cur)
	}
	sink := c.sink
	c.mu.Unlock()

	c.emitSFTPEvents(sink, events)
	return created, nil
}

func (c *Manager) scanLocalUploadDir(ctx context.Context, srcRoot *os.Root, ds *sftpDirState) error {
	rootInfo, err := srcRoot.Stat(".")
	if err != nil {
		return err
	}
	if !rootInfo.IsDir() {
		return protocol.Fail("INVALID_ARGUMENT", "本地源不是真实目录")
	}
	ds.dirs = append(ds.dirs, sftpDirPlanDir{relPosix: "", mode: rootInfo.Mode().Perm()})

	seenEntries := 0
	var walk func(curRoot *os.Root, relPosix string, depth int) error
	walk = func(curRoot *os.Root, relPosix string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > protocol.MaxSFTPRecursiveDepth {
			return protocol.Fail("QUOTA_EXCEEDED", fmt.Sprintf("本地目录递归深度超过上限 %d 层", protocol.MaxSFTPRecursiveDepth))
		}
		dirFile, err := curRoot.Open(".")
		if err != nil {
			if relPosix == "" {
				return err
			}
			ds.recordFailure(relPosix, "IO_ERROR", "打开本地目录失败: "+err.Error())
			return nil
		}
		entries, err := dirFile.ReadDir(-1)
		_ = dirFile.Close()
		if err != nil {
			if relPosix == "" {
				return err
			}
			ds.recordFailure(relPosix, "IO_ERROR", "读取本地目录失败: "+err.Error())
			return nil
		}
		slices.SortFunc(entries, func(a, b os.DirEntry) int {
			return strings.Compare(a.Name(), b.Name())
		})
		for _, de := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			seenEntries++
			if seenEntries > protocol.MaxSFTPRecursiveEntries {
				return protocol.Fail("QUOTA_EXCEEDED", fmt.Sprintf("目录内条目超过上限 %d 项，请拆批上传", protocol.MaxSFTPRecursiveEntries))
			}
			name := de.Name()
			if name == "" || name == "." || name == ".." {
				continue
			}
			childRel := name
			if relPosix != "" {
				childRel = relPosix + "/" + name
			}
			info, lerr := curRoot.Lstat(name)
			if lerr != nil {
				ds.recordFailure(childRel, "IO_ERROR", "读取本地条目属性失败: "+lerr.Error())
				continue
			}
			mode := info.Mode()
			switch {
			case mode&os.ModeSymlink != 0:
				ds.recordSkip("跳过本地符号链接: " + childRel)
				continue
			case mode.IsDir():
				if !protocol.ValidSFTPName(name) {
					ds.recordFailure(childRel, "REMOTE_PATH_INVALID", "目录名包含非法字符，已跳过")
					continue
				}
				childRoot, oerr := openVerifiedSubRoot(curRoot, name, info)
				if oerr != nil {
					ds.recordFailure(childRel, protocol.AsError(oerr).Code, protocol.AsError(oerr).Message)
					continue
				}
				ds.dirs = append(ds.dirs, sftpDirPlanDir{relPosix: childRel, mode: mode.Perm()})
				werr := walk(childRoot, childRel, depth+1)
				_ = childRoot.Close()
				if werr != nil {
					return werr
				}
			case mode.IsRegular():
				if !protocol.ValidSFTPName(name) {
					ds.recordFailure(childRel, "REMOTE_PATH_INVALID", "文件名包含非法字符，已跳过")
					continue
				}
				ds.files = append(ds.files, sftpDirPlanFile{
					relPosix: childRel,
					size:     info.Size(),
					mode:     mode.Perm(),
				})
				ds.totalBytes += info.Size()
			default:
				// FIFO, Unix socket, char/block device: NEVER open; explicitly reject.
				ds.recordFailure(childRel, "UNSUPPORTED_FILE_TYPE", "拒绝上传特殊文件（FIFO/Socket/设备）")
			}
		}
		return nil
	}
	if err := walk(srcRoot, "", 1); err != nil {
		return err
	}
	ds.scanned = true
	return nil
}

func (c *Manager) ensureRemoteRealDir(client *sftp.Client, remoteRoot, relPosix string, dirMode os.FileMode, ds *sftpDirState) error {
	chmodFn := c.options.Load().DirChmodFn
	if chmodFn == nil {
		chmodFn = func(cl *sftp.Client, target string, mode os.FileMode) error {
			return cl.Chmod(target, mode)
		}
	}
	cur := remoteRoot
	applyPendingMode := func(p string, created bool) error {
		desiredMode, Pending := ds.pendingDirModes[p]
		if !Pending {
			return nil
		}
		if err := chmodFn(client, p, desiredMode); err != nil {
			if created {
				_ = client.RemoveDirectory(p)
			}
			return fmt.Errorf("设置远端目录权限失败（%04o）: %w", desiredMode, err)
		}
		delete(ds.pendingDirModes, p)
		return nil
	}
	checkOrMake := func(p string, m os.FileMode) error {
		info, err := client.Lstat(p)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return protocol.Fail("REMOTE_PATH_INVALID", "远端路径为符号链接或非目录，拒绝穿透写入: "+p)
			}
			return applyPendingMode(p, false)
		}
		if !sshconn.IsMissingSFTP(err) {
			return err
		}
		if err := client.Mkdir(p); err != nil {
			// Handle benign concurrent directory creation, re-verifying it's a real dir.
			if info2, se := client.Lstat(p); se == nil && info2.Mode()&os.ModeSymlink == 0 && info2.IsDir() {
				return applyPendingMode(p, false)
			}
			return err
		}
		if ds.pendingDirModes == nil {
			ds.pendingDirModes = map[string]os.FileMode{}
		}
		// Keep unresolved permissions across retries, even if cleanup fails and
		// the directory is encountered as an existing entry on the next attempt.
		if _, Pending := ds.pendingDirModes[p]; !Pending {
			ds.pendingDirModes[p] = conservativeNewDirMode(m, runtime.GOOS != "windows")
		}
		return applyPendingMode(p, true)
	}
	if err := checkOrMake(cur, dirMode); err != nil {
		return err
	}
	if relPosix == "" {
		return nil
	}
	for _, seg := range strings.Split(relPosix, "/") {
		if seg == "" {
			continue
		}
		cur = path.Join(cur, seg)
		if err := checkOrMake(cur, dirMode); err != nil {
			return err
		}
	}
	return nil
}

func (c *Manager) executeSFTPUploadDir(ctx context.Context, tr *sftpTransfer, remote *sshconn.Connection, policy string) (int64, error) {
	c.mu.Lock()
	if tr.dirState == nil {
		ds := &sftpDirState{}
		if policy != "" && policy != "ask" {
			ds.batchPolicy = policy
		}
		tr.dirState = ds
	}
	ds := tr.dirState
	srcRoot := tr.pinnedRoot
	remoteRoot := tr.view.RemotePath
	c.mu.Unlock()

	if srcRoot == nil {
		return ds.bytesDoneBase, protocol.Fail("INVALID_ARGUMENT", "本地源目录句柄未初始化")
	}

	if !ds.scanned {
		if err := c.scanLocalUploadDir(ctx, srcRoot, ds); err != nil {
			return ds.bytesDoneBase, err
		}
		c.syncDirProgress(tr, ds, "", ds.bytesDoneBase, 0, true)
	}

	client, release, err := remote.OpenOrdinarySFTP(ctx, true)
	if err != nil {
		return ds.bytesDoneBase, err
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

	// Ensure root and planned subdirectories exist as real remote directories
	// with tightened permissions (never follow symlinks, never write under a
	// directory whose creation or permission tightening failed).
	for ds.dirIdx < len(ds.dirs) {
		if err := ctx.Err(); err != nil {
			return ds.bytesDoneBase, err
		}
		d := ds.dirs[ds.dirIdx]
		if _, msg, bad := ds.failedAncestor(d.relPosix); bad {
			ds.markDirFailed(d.relPosix, msg)
			ds.dirIdx++
			continue
		}
		if err := c.ensureRemoteRealDir(client, remoteRoot, d.relPosix, d.mode, ds); err != nil {
			if d.relPosix == "" {
				return ds.bytesDoneBase, err
			}
			pe := protocol.AsError(err)
			ds.markDirFailed(d.relPosix, pe.Message)
			ds.recordFailure(d.relPosix, pe.Code, pe.Message)
		}
		ds.dirIdx++
	}

	for ds.fileIdx < len(ds.files) {
		if err := ctx.Err(); err != nil {
			return ds.bytesDoneBase, err
		}
		item := ds.files[ds.fileIdx]
		effPolicy := ds.batchPolicy
		if effPolicy == "" {
			effPolicy = "ask"
		}
		if ds.nextFilePolicy != "" {
			effPolicy = ds.nextFilePolicy
			ds.nextFilePolicy = ""
		}

		targetPath := path.Join(remoteRoot, item.relPosix)
		c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)

		parentRel := path.Dir(item.relPosix)
		if parentRel == "." {
			parentRel = ""
		}
		if anc, msg, bad := ds.failedAncestor(parentRel); bad {
			ds.recordFailure(item.relPosix, "PERMISSION_DENIED", fmt.Sprintf("父目录 %s 创建或权限设置失败，已停止写入: %s", anc, msg))
			ds.fileIdx++
			c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)
			continue
		}

		// Re-verify parent remote directory is real (not replaced by symlink).
		if err := c.ensureRemoteRealDir(client, remoteRoot, parentRel, 0700, ds); err != nil {
			if !remote.Alive() || ctx.Err() != nil {
				return ds.bytesDoneBase, err
			}
			pe := protocol.AsError(err)
			if parentRel != "" {
				ds.markDirFailed(parentRel, pe.Message)
			}
			ds.recordFailure(item.relPosix, pe.Code, pe.Message)
			ds.fileIdx++
			c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)
			continue
		}

		written, ferr := c.uploadOneFileInDir(ctx, tr, ds, remote, client, srcRoot, item, targetPath, effPolicy, hasPosixRename, hasHardlink, hasFsync)
		if ferr == nil {
			ds.completedFiles++
			ds.bytesDoneBase += written
			ds.fileIdx++
			c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)
			continue
		}
		if errors.Is(ferr, errSFTPSkipped) {
			ds.recordSkip("跳过已有文件: " + item.relPosix)
			ds.bytesDoneBase += item.size
			ds.fileIdx++
			c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)
			continue
		}
		var conflictSig *sftpConflictSignal
		if errors.As(ferr, &conflictSig) {
			conflictSig.conflict.RelativePath = item.relPosix
			conflictSig.conflict.SupportsApplyAll = true
			return ds.bytesDoneBase, conflictSig
		}
		if ctx.Err() != nil || !remote.Alive() || isFatalTransferErr(ferr) {
			return ds.bytesDoneBase, ferr
		}
		ds.recordFailure(item.relPosix, protocol.AsError(ferr).Code, protocol.AsError(ferr).Message)
		ds.fileIdx++
		c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)
	}

	c.syncDirProgress(tr, ds, "", ds.bytesDoneBase, 0, true)
	if ds.failedFiles > 0 {
		return ds.bytesDoneBase, protocol.Fail("SFTP_PARTIAL_FAILURE", fmt.Sprintf("目录上传部分失败：已完成 %d 个，跳过 %d 个，失败 %d 个（已完成文件已保留）", ds.completedFiles, ds.skippedFiles, ds.failedFiles))
	}
	return ds.bytesDoneBase, nil
}

func (c *Manager) uploadOneFileInDir(
	ctx context.Context,
	tr *sftpTransfer,
	ds *sftpDirState,
	remote *sshconn.Connection,
	client *sftp.Client,
	srcRoot *os.Root,
	item sftpDirPlanFile,
	targetPath string,
	policy string,
	hasPosixRename, hasHardlink, hasFsync bool,
) (int64, error) {
	src, finfo, err := openNoSymlinkRegularInRoot(srcRoot, item.relPosix)
	if err != nil {
		return 0, err
	}
	defer src.Close()
	totalBytes := finfo.Size()
	localMode := finfo.Mode().Perm()

	var preservedMode os.FileMode
	hasPreservedMode := false
	if existing, lerr := client.Lstat(targetPath); lerr == nil {
		if existing.IsDir() && existing.Mode()&os.ModeSymlink == 0 {
			return 0, protocol.Fail("REMOTE_PATH_IS_DIR", "远端同名路径是目录，无法用文件覆盖")
		}
		conflict := buildRemoteConflict(client, targetPath, existing, hasPosixRename)
		switch policy {
		case "", "ask":
			conflict.Kind = "exists"
			return 0, &sftpConflictSignal{conflict: conflict}
		case "skip":
			return 0, errSFTPSkipped
		case "overwrite":
			if !hasPosixRename {
				conflict.Kind = "non_atomic_overwrite"
				return 0, &sftpConflictSignal{conflict: conflict}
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
		}
	} else if !sshconn.IsMissingSFTP(lerr) {
		return 0, lerr
	}

	tmpPath := path.Join(path.Dir(targetPath), fmt.Sprintf(".wingsh-up-%s.tmp", randomHex(6)))
	dst, err := client.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		if ctx.Err() == nil && remote.Alive() {
			if rmErr := client.Remove(tmpPath); rmErr == nil || sshconn.IsMissingSFTP(rmErr) {
				return
			}
		}
		if remote.Alive() {
			cleanCtx, cleanCancel := context.WithTimeout(context.Background(), sftpCleanupTimeout)
			defer cleanCancel()
			_ = remote.WithOrdinarySFTP(cleanCtx, false, func(cf *sftp.Client) error {
				_ = cf.Remove(tmpPath)
				return nil
			})
		}
	}()

	if err = dst.Chmod(0600); err != nil {
		_ = dst.Close()
		return 0, err
	}
	written, err := c.streamCopyWithOffset(ctx, tr, dst, src, ds.bytesDoneBase, ds.totalBytes)
	if err != nil {
		_ = dst.Close()
		return 0, err
	}
	if written != totalBytes {
		_ = dst.Close()
		return 0, protocol.Fail("IO_ERROR", "上传字节数与源文件不一致")
	}
	if hasFsync {
		if err = dst.Sync(); err != nil {
			_ = dst.Close()
			return 0, fmt.Errorf("远端临时文件同步失败: %w", err)
		}
	}
	if err = dst.Close(); err != nil {
		return 0, fmt.Errorf("远端临时文件关闭失败: %w", err)
	}

	desiredMode := conservativeNewFileMode(localMode, runtime.GOOS != "windows")
	if hasPreservedMode && (policy == "overwrite" || policy == "overwrite_non_atomic") {
		desiredMode = preservedMode
	}
	if err = client.Chmod(tmpPath, desiredMode); err != nil {
		return 0, err
	}

	if hook := c.options.Load().BeforeCommitHook; hook != nil {
		if err = hook(c.hookView(tr), client); err != nil {
			return 0, err
		}
	}
	if err = c.beginSFTPCommit(tr, ctx); err != nil {
		return 0, err
	}
	defer c.endSFTPCommit(tr)

	switch policy {
	case "", "ask":
		existed, cerr := remoteCommitNoClobber(client, tmpPath, targetPath, hasHardlink)
		if cerr != nil {
			return 0, cerr
		}
		if existed {
			if existing, lerr := client.Lstat(targetPath); lerr == nil {
				conflict := buildRemoteConflict(client, targetPath, existing, hasPosixRename)
				conflict.Kind = "exists"
				return 0, &sftpConflictSignal{conflict: conflict}
			}
			return 0, protocol.Fail("FILE_CONFLICT", "远端目标文件在提交前已出现")
		}
	case "skip":
		existed, cerr := remoteCommitNoClobber(client, tmpPath, targetPath, hasHardlink)
		if cerr != nil {
			return 0, cerr
		}
		if existed {
			return 0, errSFTPSkipped
		}
	case "rename":
		if _, cerr := remoteCommitRename(client, tmpPath, targetPath, hasHardlink); cerr != nil {
			return 0, cerr
		}
	case "overwrite":
		if hasPosixRename {
			if !hasPreservedMode {
				if existing, lerr := client.Lstat(targetPath); lerr == nil {
					if existing.IsDir() && existing.Mode()&os.ModeSymlink == 0 {
						return 0, protocol.Fail("REMOTE_PATH_IS_DIR", "远端同名路径是目录，无法用文件覆盖")
					}
					if existing.Mode()&os.ModeSymlink == 0 && existing.Mode().IsRegular() {
						if err = client.Chmod(tmpPath, existing.Mode().Perm()); err != nil {
							return 0, fmt.Errorf("保留远端目标文件权限失败: %w", err)
						}
					}
				}
			}
			if err = client.PosixRename(tmpPath, targetPath); err != nil {
				return 0, err
			}
		} else {
			existed, cerr := remoteCommitNoClobber(client, tmpPath, targetPath, hasHardlink)
			if cerr != nil {
				return 0, cerr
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
				return 0, &sftpConflictSignal{conflict: conflict}
			}
		}
	case "overwrite_non_atomic":
		if existing, lerr := client.Lstat(targetPath); lerr == nil {
			if existing.IsDir() && existing.Mode()&os.ModeSymlink == 0 {
				return 0, protocol.Fail("REMOTE_PATH_IS_DIR", "远端同名路径是目录，无法用文件覆盖")
			}
			if !hasPreservedMode && existing.Mode()&os.ModeSymlink == 0 && existing.Mode().IsRegular() {
				if err = client.Chmod(tmpPath, existing.Mode().Perm()); err != nil {
					return 0, fmt.Errorf("保留远端目标文件权限失败: %w", err)
				}
			}
			if err = client.Remove(targetPath); err != nil && !sshconn.IsMissingSFTP(err) {
				return 0, err
			}
		} else if !sshconn.IsMissingSFTP(lerr) {
			return 0, lerr
		}
		if err = client.Rename(tmpPath, targetPath); err != nil {
			return 0, err
		}
	}

	committed = true
	return written, nil
}
