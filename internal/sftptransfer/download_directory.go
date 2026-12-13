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

// DownloadDir enqueues a recursive remote-to-local directory download.
// The user-selected LocalDir is pinned via *os.Root at enqueue time so queueing
// delays cannot redirect directory creation outside the chosen parent directory.
func (c *Manager) DownloadDir(p protocol.SFTPDownloadDirParams) (protocol.SFTPTransferView, error) {
	policy, err := validSFTPConflictPolicy(p.ConflictPolicy)
	if err != nil {
		return protocol.SFTPTransferView{}, err
	}
	remotePath := p.RemotePath
	if !protocol.ValidRemoteFile(remotePath) {
		return protocol.SFTPTransferView{}, protocol.Fail("REMOTE_PATH_INVALID", "远端目录路径无效")
	}
	localDir := p.LocalDir
	if localDir == "" || !filepath.IsAbs(localDir) {
		return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "本地保存目录须为绝对路径")
	}
	localDir = filepath.Clean(localDir)
	folderName := p.LocalName
	if folderName == "" {
		folderName = path.Base(remotePath)
	}
	enforceWin := c.options.Load().WindowsNameRules || runtime.GOOS == "windows"
	if err := validateLocalSegment(folderName, enforceWin); err != nil {
		return protocol.SFTPTransferView{}, err
	}

	parentRoot, err := openNoSymlinkRootDir(localDir)
	if err != nil {
		return protocol.SFTPTransferView{}, err
	}
	if existing, lerr := parentRoot.Lstat(folderName); lerr == nil {
		if existing.Mode()&os.ModeSymlink != 0 || !existing.IsDir() {
			_ = parentRoot.Close()
			return protocol.SFTPTransferView{}, protocol.Fail("INVALID_ARGUMENT", "本地目标路径已存在且不是真实目录")
		}
	} else if !os.IsNotExist(lerr) {
		_ = parentRoot.Close()
		return protocol.SFTPTransferView{}, lerr
	}
	destDir := filepath.Join(localDir, folderName)

	now := time.Now().UTC()
	var created protocol.SFTPTransferView
	var events []protocol.SFTPTransferEvent

	c.mu.Lock()
	c.initSFTPLocked()
	_, _, h, err := c.validateSFTPConnectionLocked(p.ConnectionID)
	if err != nil {
		c.mu.Unlock()
		_ = parentRoot.Close()
		return protocol.SFTPTransferView{}, err
	}
	c.pruneSFTPTransfersLocked()
	tr := &sftpTransfer{
		initialPolicy:  policy,
		policy:         policy,
		pinnedRoot:     parentRoot,
		destParentDir:  localDir,
		destFolderName: folderName,
		view: protocol.SFTPTransferView{
			ID:           protocol.ID("xfer"),
			HostID:       h.ID,
			ConnectionID: p.ConnectionID,
			Direction:    "download",
			Scope:        "directory",
			LocalPath:    destDir,
			RemotePath:   remotePath,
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

func (c *Manager) scanRemoteDownloadDir(ctx context.Context, client *sftp.Client, remoteRoot string, ds *sftpDirState) error {
	rootInfo, err := client.Lstat(remoteRoot)
	if err != nil {
		return err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return protocol.Fail("INVALID_ARGUMENT", "远端路径不是真实目录（不支持直接下载符号链接目录）")
	}

	enforceWin := c.options.Load().WindowsNameRules || runtime.GOOS == "windows"
	checkCase := c.options.Load().CaseInsensitiveCheck || runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	seenLower := map[string]string{}
	seenEntries := 0

	var walk func(curRemote, relPosix string, depth int) error
	walk = func(curRemote, relPosix string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if depth > protocol.MaxSFTPRecursiveDepth {
			return protocol.Fail("QUOTA_EXCEEDED", fmt.Sprintf("远端目录递归深度超过上限 %d 层", protocol.MaxSFTPRecursiveDepth))
		}
		entries, err := client.ReadDir(curRemote)
		if err != nil {
			if relPosix == "" {
				return err
			}
			ds.recordFailure(relPosix, protocol.AsError(err).Code, "读取远端目录失败: "+err.Error())
			return nil
		}
		slices.SortFunc(entries, func(a, b os.FileInfo) int {
			return strings.Compare(a.Name(), b.Name())
		})
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			seenEntries++
			if seenEntries > protocol.MaxSFTPRecursiveEntries {
				return protocol.Fail("QUOTA_EXCEEDED", fmt.Sprintf("远端目录条目超过上限 %d 项，请拆批下载", protocol.MaxSFTPRecursiveEntries))
			}
			name := entry.Name()
			if name == "" || name == "." || name == ".." {
				continue
			}
			childRel := name
			if relPosix != "" {
				childRel = relPosix + "/" + name
			}
			if err := validateLocalSegment(name, enforceWin); err != nil {
				ds.recordFailure(childRel, "REMOTE_PATH_INVALID", "远端文件名不安全或与本机不兼容: "+err.Error())
				continue
			}
			mode := entry.Mode()
			if mode&os.ModeSymlink != 0 {
				ds.recordSkip("跳过远端符号链接: " + childRel)
				continue
			}
			if !mode.IsDir() && !mode.IsRegular() {
				ds.recordSkip("跳过远端非常规文件: " + childRel)
				continue
			}
			if checkCase {
				lower := strings.ToLower(childRel)
				if prev, dup := seenLower[lower]; dup && prev != childRel {
					ds.recordFailure(childRel, "CASE_COLLISION", fmt.Sprintf("大小写文件名冲突（与 %s 冲突），已跳过以防覆盖", prev))
					continue
				}
				seenLower[lower] = childRel
			}
			childRemote := path.Join(curRemote, name)
			if mode.IsDir() {
				ds.dirs = append(ds.dirs, sftpDirPlanDir{relPosix: childRel, mode: mode.Perm()})
				if err := walk(childRemote, childRel, depth+1); err != nil {
					return err
				}
				continue
			}
			ds.files = append(ds.files, sftpDirPlanFile{
				relPosix:   childRel,
				remotePath: childRemote,
				size:       entry.Size(),
				mode:       mode.Perm(),
			})
			ds.totalBytes += entry.Size()
		}
		return nil
	}
	if err := walk(remoteRoot, "", 1); err != nil {
		return err
	}
	ds.scanned = true
	return nil
}

// ensureLocalRealDirInRoot creates subdirectories segment-by-segment strictly
// within an *os.Root, rejecting both external and internal relative symlinks.
func ensureLocalRealDirInRoot(root *os.Root, relPosix string, mode os.FileMode) error {
	if relPosix == "" || relPosix == "." {
		return nil
	}
	cur := root
	defer func() {
		if cur != nil && cur != root {
			_ = cur.Close()
		}
	}()
	dirMode := conservativeNewDirMode(mode, mode != 0)
	for _, seg := range strings.Split(relPosix, "/") {
		if seg == "" || seg == "." {
			continue
		}
		next, err := ensureAndOpenSubRoot(cur, seg, dirMode)
		if cur != root {
			_ = cur.Close()
		}
		if err != nil {
			cur = nil
			return err
		}
		cur = next
	}
	return nil
}

// rootCommitNoClobber atomically commits tmpBase -> targetBase strictly inside
// leafRoot's pinned directory handle without overwriting any existing entry.
// Never falls back to absolute-path renames that could escape *os.Root.
func (c *Manager) rootCommitNoClobber(leafRoot *os.Root, tmpBase, targetBase string) (bool, error) {
	if !isSingleSegment(tmpBase) || !isSingleSegment(targetBase) {
		return false, protocol.Fail("INVALID_ARGUMENT", "提交文件名非法")
	}
	var err error
	if linkFn := c.options.Load().RootLinkFn; linkFn != nil {
		err = linkFn(leafRoot, tmpBase, targetBase)
	} else {
		err = leafRoot.Link(tmpBase, targetBase)
	}
	if err == nil {
		_ = leafRoot.Remove(tmpBase)
		return false, nil
	}
	if errors.Is(err, os.ErrExist) {
		return true, nil
	}
	// Hardlink unsupported: commit strictly relative to leafRoot's pinned dirfd
	// via the platform's dirfd atomic no-clobber syscall. If the platform or
	// filesystem cannot enforce BOTH directory boundary and no-clobber atomicity,
	// fail explicitly rather than falling back to path-based rename.
	parentDir, oerr := leafRoot.Open(".")
	if oerr != nil {
		return false, oerr
	}
	defer parentDir.Close()
	if pinfo, serr := parentDir.Stat(); serr != nil || !pinfo.IsDir() {
		return false, protocol.Fail("INVALID_ARGUMENT", "本地提交目录句柄无效")
	}
	noClobberFn := c.options.Load().RootNoClobberFn
	if noClobberFn == nil {
		noClobberFn = rootAtomicNoClobberRename
	}
	existed, atomicErr := noClobberFn(parentDir, tmpBase, targetBase)
	if existed || atomicErr == nil {
		return existed, nil
	}
	return false, protocol.Fail("CAPABILITY_UNSUPPORTED", "目标文件系统不支持固定目录句柄下的原子不覆盖提交，为防止目录逃逸或并发覆盖已中止: "+atomicErr.Error())
}

func (c *Manager) rootCommitRename(leafRoot *os.Root, tmpBase, targetBase string) (string, error) {
	for i := 0; i <= sftpMaxRenameAttempts; i++ {
		name := targetBase
		if i > 0 {
			name = nextRenameName(targetBase, i)
		}
		existed, err := c.rootCommitNoClobber(leafRoot, tmpBase, name)
		if err != nil {
			return "", err
		}
		if !existed {
			return name, nil
		}
	}
	return "", protocol.Fail("FILE_CONFLICT", "本地自动重命名尝试次数超限")
}

func (c *Manager) executeSFTPDownloadDir(ctx context.Context, tr *sftpTransfer, remote *sshconn.Connection, policy string) (int64, error) {
	c.mu.Lock()
	if tr.dirState == nil {
		ds := &sftpDirState{}
		if policy != "" && policy != "ask" {
			ds.batchPolicy = policy
		}
		tr.dirState = ds
	}
	ds := tr.dirState
	parentRoot := tr.pinnedRoot
	root := tr.destRoot
	folderName := tr.destFolderName
	destDir := tr.view.LocalPath
	remoteRoot := tr.view.RemotePath
	c.mu.Unlock()

	if parentRoot == nil || folderName == "" {
		return ds.bytesDoneBase, protocol.Fail("INVALID_ARGUMENT", "本地保存目录句柄未初始化")
	}
	if root == nil {
		opened, err := ensureAndOpenSubRoot(parentRoot, folderName, 0700)
		if err != nil {
			return ds.bytesDoneBase, err
		}
		c.mu.Lock()
		if tr.destRoot == nil {
			tr.destRoot = opened
			root = opened
		} else {
			_ = opened.Close()
			root = tr.destRoot
		}
		c.mu.Unlock()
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

	if !ds.scanned {
		if err := c.scanRemoteDownloadDir(ctx, client, remoteRoot, ds); err != nil {
			return ds.bytesDoneBase, err
		}
		c.syncDirProgress(tr, ds, "", ds.bytesDoneBase, 0, true)
	}

	for ds.dirIdx < len(ds.dirs) {
		if err := ctx.Err(); err != nil {
			return ds.bytesDoneBase, err
		}
		d := ds.dirs[ds.dirIdx]
		if err := ensureLocalRealDirInRoot(root, d.relPosix, d.mode); err != nil {
			ds.recordFailure(d.relPosix, protocol.AsError(err).Code, protocol.AsError(err).Message)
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

		c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)

		parentRel := path.Dir(item.relPosix)
		if parentRel == "." {
			parentRel = ""
		}
		if err := ensureLocalRealDirInRoot(root, parentRel, 0700); err != nil {
			ds.recordFailure(item.relPosix, protocol.AsError(err).Code, protocol.AsError(err).Message)
			ds.fileIdx++
			c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)
			continue
		}

		written, ferr := c.downloadOneFileInDir(ctx, tr, ds, root, destDir, client, item, effPolicy)
		if ferr == nil {
			ds.completedFiles++
			ds.bytesDoneBase += written
			ds.fileIdx++
			c.syncDirProgress(tr, ds, item.relPosix, ds.bytesDoneBase, 0, true)
			continue
		}
		if errors.Is(ferr, errSFTPSkipped) {
			ds.recordSkip("跳过本地已有文件: " + item.relPosix)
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
		return ds.bytesDoneBase, protocol.Fail("SFTP_PARTIAL_FAILURE", fmt.Sprintf("目录下载部分失败：已完成 %d 个，跳过 %d 个，失败 %d 个（已完成文件已保留）", ds.completedFiles, ds.skippedFiles, ds.failedFiles))
	}
	return ds.bytesDoneBase, nil
}

func (c *Manager) downloadOneFileInDir(
	ctx context.Context,
	tr *sftpTransfer,
	ds *sftpDirState,
	root *os.Root,
	rootAbsDir string,
	client *sftp.Client,
	item sftpDirPlanFile,
	policy string,
) (int64, error) {
	targetRel := item.relPosix
	parentRel := path.Dir(targetRel)
	if parentRel == "." {
		parentRel = ""
	}
	targetBase := path.Base(targetRel)
	if !isSingleSegment(targetBase) {
		return 0, protocol.Fail("INVALID_ARGUMENT", "本地文件名非法: "+targetRel)
	}
	targetAbsDisplay := filepath.Join(rootAbsDir, filepath.FromSlash(targetRel))

	leafRoot, closeLeaf, err := openNoSymlinkSubRoot(root, parentRel)
	if err != nil {
		return 0, err
	}
	defer closeLeaf()

	var preservedMode os.FileMode
	hasPreservedMode := false
	if existing, lerr := leafRoot.Lstat(targetBase); lerr == nil {
		if existing.Mode()&os.ModeSymlink != 0 || existing.IsDir() {
			return 0, protocol.Fail("INVALID_ARGUMENT", "本地目标为符号链接或目录，拒绝覆盖: "+targetRel)
		}
		conflict := buildLocalConflict(targetAbsDisplay, existing)
		switch policy {
		case "", "ask":
			conflict.Kind = "exists"
			return 0, &sftpConflictSignal{conflict: conflict}
		case "skip":
			return 0, errSFTPSkipped
		case "overwrite":
			if existing.Mode().IsRegular() {
				preservedMode = existing.Mode().Perm()
				hasPreservedMode = true
			}
		}
	} else if !os.IsNotExist(lerr) {
		return 0, lerr
	}

	rinfo, err := client.Lstat(item.remotePath)
	if err != nil {
		return 0, err
	}
	if rinfo.Mode()&os.ModeSymlink != 0 || !rinfo.Mode().IsRegular() {
		return 0, protocol.Fail("INVALID_ARGUMENT", "远端文件已变为符号链接或非常规文件，已跳过: "+item.relPosix)
	}
	totalBytes := rinfo.Size()
	remoteMode := rinfo.Mode().Perm()

	src, err := client.Open(item.remotePath)
	if err != nil {
		return 0, err
	}
	defer src.Close()

	tmpBase := fmt.Sprintf(".wingsh-dl-%s.part", randomHex(6))
	dst, err := leafRoot.OpenFile(tmpBase, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = leafRoot.Remove(tmpBase)
		}
	}()

	written, err := c.streamCopyWithOffset(ctx, tr, dst, src, ds.bytesDoneBase, ds.totalBytes)
	if err != nil {
		_ = dst.Close()
		return 0, err
	}
	if written != totalBytes {
		_ = dst.Close()
		return 0, protocol.Fail("IO_ERROR", "下载字节数与远端文件不一致")
	}
	if err = dst.Sync(); err != nil {
		_ = dst.Close()
		return 0, err
	}
	if runtime.GOOS != "windows" {
		desiredMode := conservativeNewFileMode(remoteMode, remoteMode != 0)
		if hasPreservedMode && policy == "overwrite" {
			desiredMode = preservedMode
		}
		// fchmod on open fd avoids any path-based Root.Chmod symlink race.
		if err = dst.Chmod(desiredMode); err != nil {
			_ = dst.Close()
			return 0, err
		}
	}
	if err = dst.Close(); err != nil {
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
		existed, cerr := c.rootCommitNoClobber(leafRoot, tmpBase, targetBase)
		if cerr != nil {
			return 0, cerr
		}
		if existed {
			if existing, lerr := leafRoot.Lstat(targetBase); lerr == nil {
				conflict := buildLocalConflict(targetAbsDisplay, existing)
				conflict.Kind = "exists"
				return 0, &sftpConflictSignal{conflict: conflict}
			}
			return 0, protocol.Fail("FILE_CONFLICT", "本地目标文件在提交前已出现")
		}
	case "skip":
		existed, cerr := c.rootCommitNoClobber(leafRoot, tmpBase, targetBase)
		if cerr != nil {
			return 0, cerr
		}
		if existed {
			return 0, errSFTPSkipped
		}
	case "rename":
		if _, cerr := c.rootCommitRename(leafRoot, tmpBase, targetBase); cerr != nil {
			return 0, cerr
		}
	case "overwrite":
		if existing, lerr := leafRoot.Lstat(targetBase); lerr == nil {
			if existing.Mode()&os.ModeSymlink != 0 || existing.IsDir() {
				return 0, protocol.Fail("INVALID_ARGUMENT", "本地目标为符号链接或目录，拒绝覆盖: "+targetRel)
			}
			if runtime.GOOS != "windows" && !hasPreservedMode && existing.Mode().IsRegular() {
				tf, oerr := leafRoot.Open(tmpBase)
				if oerr != nil {
					return 0, fmt.Errorf("保留本地目标文件权限失败: %w", oerr)
				}
				cerr := tf.Chmod(existing.Mode().Perm())
				_ = tf.Close()
				if cerr != nil {
					return 0, fmt.Errorf("保留本地目标文件权限失败: %w", cerr)
				}
			}
		} else if !os.IsNotExist(lerr) {
			return 0, lerr
		}
		if err = leafRoot.Rename(tmpBase, targetBase); err != nil {
			return 0, err
		}
	}

	committed = true
	return written, nil
}
