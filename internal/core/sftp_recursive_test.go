package core

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/pkg/sftp"

	"wingsh/internal/protocol"
	"wingsh/internal/sftptransfer"
)

func TestSFTPDownloadDirRootContainmentSymlinkEscapeAndCollisions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}
	h := startSFTPLoopback(t, "confirm", 6)

	// 1. Pre-existing local symlinks inside destination must NOT allow escaping outside localDestDir!
	outsideLocal := t.TempDir()
	outsideSecret := filepath.Join(outsideLocal, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("untouched-secret"), 0600); err != nil {
		t.Fatal(err)
	}

	remoteTree := filepath.Join(h.remoteHome, "dl-tree")
	if err := os.MkdirAll(filepath.Join(remoteTree, "escape"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteTree, "safe.txt"), []byte("safe-content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteTree, "escape", "pwn.txt"), []byte("pwn"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteTree, "evil.txt"), []byte("overwrite-secret"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hosts", filepath.Join(remoteTree, "rem-link")); err != nil {
		t.Fatal(err)
	}

	// Pre-plant local symlinks inside local destination directory.
	localDest := filepath.Join(h.localDir, "dl-tree")
	if err := os.MkdirAll(localDest, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideLocal, filepath.Join(localDest, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(localDest, "evil.txt")); err != nil {
		t.Fatal(err)
	}

	dlTr, err := h.core.SFTPDownloadDir(protocol.SFTPDownloadDirParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteTree,
		LocalDir:       h.localDir,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	dlDone := waitTransferState(t, h.core, h.host.ID, dlTr.ID, "failed", "completed")
	if dlDone.State != "failed" || dlDone.CompletedFiles != 1 || dlDone.SkippedFiles != 1 || dlDone.FailedFiles < 2 {
		t.Fatalf("expected partial failure blocking symlink escapes while downloading safe.txt, got %+v", dlDone)
	}
	// Verify outsideLocal was NOT written and outsideSecret is 100% untouched!
	if _, err := os.Lstat(filepath.Join(outsideLocal, "pwn.txt")); !os.IsNotExist(err) {
		t.Fatalf("download escaped through local dir symlink into outsideLocal!")
	}
	if got, _ := os.ReadFile(outsideSecret); string(got) != "untouched-secret" {
		t.Fatalf("download overwrote outside file through local file symlink: %q", got)
	}
	// Verify safe.txt landed with restrictive 0600 permissions.
	safeInfo, err := os.Stat(filepath.Join(localDest, "safe.txt"))
	if err != nil || safeInfo.Mode().Perm() != 0600 {
		t.Fatalf("safe.txt missing or wrong perm: %v", err)
	}

	// 2. Windows filename rules & case-insensitive collision detection.
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.WindowsNameRules = true })
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.CaseInsensitiveCheck = true })
	defer func() {
		h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.WindowsNameRules = false })
		h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.CaseInsensitiveCheck = false })
	}()

	winTree := filepath.Join(h.remoteHome, "win-tree")
	if err := os.MkdirAll(winTree, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(winTree, "ok.txt"), []byte("ok"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(winTree, "CON.txt"), []byte("reserved"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(winTree, "bad:colon.txt"), []byte("illegal"), 0644); err != nil {
		t.Fatal(err)
	}
	winTr, err := h.core.SFTPDownloadDir(protocol.SFTPDownloadDirParams{
		ConnectionID:   h.connID,
		RemotePath:     winTree,
		LocalDir:       h.localDir,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	winDone := waitTransferState(t, h.core, h.host.ID, winTr.ID, "failed", "completed")
	if winDone.State != "failed" || winDone.CompletedFiles != 1 || winDone.FailedFiles != 2 {
		t.Fatalf("expected 2 Windows-invalid filenames rejected and ok.txt downloaded, got %+v", winDone)
	}
	if _, err := os.Lstat(filepath.Join(h.localDir, "win-tree", "CON.txt")); !os.IsNotExist(err) {
		t.Fatal("Windows reserved device filename CON.txt was downloaded")
	}

}

func TestSFTPRemoveRecursiveSymlinkSafetyAndMidDirCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}
	h := startSFTPLoopback(t, "confirm", 6)
	ctx := context.Background()

	// 1. Recursive delete must NOT follow symlinks into external directories.
	outsideKeep := t.TempDir()
	precious := filepath.Join(outsideKeep, "precious.txt")
	if err := os.WriteFile(precious, []byte("do-not-delete"), 0600); err != nil {
		t.Fatal(err)
	}
	delRoot := filepath.Join(h.remoteHome, "to-delete")
	if err := os.MkdirAll(filepath.Join(delRoot, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(delRoot, "nested", "a.txt"), []byte("a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideKeep, filepath.Join(delRoot, "ext-link")); err != nil {
		t.Fatal(err)
	}

	// Non-recursive remove must refuse non-empty directory.
	if err := h.core.SFTPRemove(ctx, protocol.SFTPRemoveParams{
		ConnectionID: h.connID,
		Path:         delRoot,
		Recursive:    false,
	}); err == nil {
		t.Fatal("non-recursive remove deleted non-empty dir")
	}

	// Recursive remove deletes tree + symlink itself, preserving outsideKeep/precious.txt!
	if err := h.core.SFTPRemove(ctx, protocol.SFTPRemoveParams{
		ConnectionID: h.connID,
		Path:         delRoot,
		Recursive:    true,
	}); err != nil {
		t.Fatalf("recursive remove failed: %v", err)
	}
	if _, err := os.Lstat(delRoot); !os.IsNotExist(err) {
		t.Fatalf("deleted root still exists: %v", err)
	}
	if got, err := os.ReadFile(precious); err != nil || string(got) != "do-not-delete" {
		t.Fatalf("recursive delete followed symlink and damaged external file: %q %v", got, err)
	}

	// 2. Canceling a directory upload on file #2 keeps file #1 intact, cleans .tmp, and ends canceled.
	cancelRoot := filepath.Join(h.localDir, "cancel-dir")
	if err := os.MkdirAll(cancelRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cancelRoot, "1-first.txt"), []byte("first"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cancelRoot, "2-second.bin"), bytes.Repeat([]byte("B"), 2*sftpTestChunkSize), 0644); err != nil {
		t.Fatal(err)
	}
	var cancelOnce sync.Once
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(tr protocol.SFTPTransferView, _ *sftp.Client) error {
			if strings.HasSuffix(tr.CurrentFile, "2-second.bin") {
				cancelOnce.Do(func() {
					_, _ = h.core.SFTPCancelTransfer(tr.ID)
				})
			}
			return nil
		}
	})
	defer func() { h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.BeforeCommitHook = nil }) }()

	cTr, err := h.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
		ConnectionID:   h.connID,
		LocalPath:      cancelRoot,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	cDone := waitTransferState(t, h.core, h.host.ID, cTr.ID, "canceled", "completed", "failed")
	if cDone.State != "canceled" || cDone.CompletedFiles != 1 {
		t.Fatalf("expected mid-dir cancel with 1 completed file and canceled state, got %+v", cDone)
	}
	if got, _ := os.ReadFile(path.Join(h.remoteHome, "cancel-dir", "1-first.txt")); string(got) != "first" {
		t.Fatalf("already committed first file missing after cancel: %q", got)
	}
	if _, err := os.Lstat(path.Join(h.remoteHome, "cancel-dir", "2-second.bin")); !os.IsNotExist(err) {
		t.Fatalf("canceled second file should not exist on remote: %v", err)
	}
	remEntries, _ := os.ReadDir(path.Join(h.remoteHome, "cancel-dir"))
	for _, e := range remEntries {
		if strings.HasPrefix(e.Name(), ".wingsh-up-") {
			t.Fatalf("leaked .tmp file in canceled directory upload: %s", e.Name())
		}
	}
}

func TestSFTPUploadDirPostScanSubdirSwapAndQueueRootSwapBlocked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}

	// A. Post-scan subdirectory swap (both external symlink and in-root relative symlink)
	// while paused on a conflict must NEVER read files through the swapped symlink.
	h := startSFTPLoopback(t, "confirm", 6)

	outsideDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideDir, "b.txt"), []byte("EXTERNAL-SECRET"), 0600); err != nil {
		t.Fatal(err)
	}

	srcRoot := filepath.Join(h.localDir, "swap-src")
	for _, sub := range []string{"aa-pause", "other", "sub", "z-relswap"} {
		if err := os.MkdirAll(filepath.Join(srcRoot, sub), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "aa-pause", "a.txt"), []byte("local-a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "sub", "b.txt"), []byte("local-b"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "z-relswap", "c.txt"), []byte("local-c"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "other", "c.txt"), []byte("OTHER-IN-ROOT"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "other", "ok.txt"), []byte("ok"), 0644); err != nil {
		t.Fatal(err)
	}

	// Pre-plant conflict on aa-pause/a.txt (alphabetically FIRST) so transfer
	// pauses AFTER scanning srcRoot and BEFORE reading sub/b.txt or z-relswap/c.txt.
	remoteSwap := filepath.Join(h.remoteHome, "swap-src")
	if err := os.MkdirAll(filepath.Join(remoteSwap, "aa-pause"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteSwap, "aa-pause", "a.txt"), []byte("keep-a"), 0644); err != nil {
		t.Fatal(err)
	}

	tr, err := h.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
		ConnectionID:   h.connID,
		LocalPath:      srcRoot,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	waiting := waitTransferState(t, h.core, h.host.ID, tr.ID, "awaiting_conflict")

	// Replace srcRoot/sub with an external symlink AND srcRoot/z-relswap with a
	// true in-root relative symlink ("other" -> srcRoot/other, which raw os.Root.Open
	// would follow without segment-by-segment Lstat + SameFile verification!).
	if err := os.RemoveAll(filepath.Join(srcRoot, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, filepath.Join(srcRoot, "sub")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(srcRoot, "z-relswap")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other", filepath.Join(srcRoot, "z-relswap")); err != nil {
		t.Fatal(err)
	}

	if _, err := h.core.SFTPResolveConflict(protocol.SFTPResolveConflictParams{
		TransferID: waiting.ID,
		Version:    waiting.Version,
		Action:     "skip",
	}); err != nil {
		t.Fatal(err)
	}
	done := waitTransferState(t, h.core, h.host.ID, tr.ID, "failed", "completed")
	if done.State != "failed" || done.FailedFiles != 2 {
		t.Fatalf("expected post-scan swapped subdirs to fail 2 files, got %+v", done)
	}
	if _, err := os.Lstat(filepath.Join(remoteSwap, "sub", "b.txt")); !os.IsNotExist(err) {
		t.Fatalf("external file leaked via post-scan ancestor symlink swap!")
	}
	if _, err := os.Lstat(filepath.Join(remoteSwap, "z-relswap", "c.txt")); !os.IsNotExist(err) {
		t.Fatalf("in-root file leaked via post-scan relative symlink swap!")
	}
	if got, _ := os.ReadFile(filepath.Join(remoteSwap, "other", "ok.txt")); string(got) != "ok" {
		t.Fatalf("sibling file failed unexpectedly: %q", got)
	}

	// B. Queued upload source root swapped before execution still reads ONLY the pinned original root.
	h2 := startSFTPLoopback(t, "confirm", 2) // budget=2 -> max 1 concurrent transfer
	blockerPath := filepath.Join(h2.localDir, "blocker.bin")
	if err := os.WriteFile(blockerPath, bytes.Repeat([]byte("X"), 2*sftpTestChunkSize), 0644); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	releaseBlocker := make(chan struct{})
	var startOnce sync.Once
	h2.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.OnChunkHook = func(cur protocol.SFTPTransferView, _ int64) error {
			if cur.FileName == "blocker.bin" {
				startOnce.Do(func() { close(started) })
				<-releaseBlocker
			}
			return nil
		}
	})
	defer func() { h2.core.sftpState.Configure(func(o *sftptransfer.Options) { o.OnChunkHook = nil }) }()

	blockerTr, err := h2.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h2.connID,
		LocalPath:      blockerPath,
		RemoteDir:      h2.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started

	queuedSrc := filepath.Join(h2.localDir, "queued-src")
	if err := os.MkdirAll(queuedSrc, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(queuedSrc, "orig.txt"), []byte("ORIG-DATA"), 0644); err != nil {
		t.Fatal(err)
	}
	outsideQueued := t.TempDir()
	if err := os.WriteFile(filepath.Join(outsideQueued, "evil.txt"), []byte("EVIL-DATA"), 0644); err != nil {
		t.Fatal(err)
	}

	qTr, err := h2.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
		ConnectionID:   h2.connID,
		LocalPath:      queuedSrc,
		RemoteDir:      h2.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	if qTr.State != "queued" {
		t.Fatalf("expected queued upload dir, got %s", qTr.State)
	}

	// Move queuedSrc aside and replace its path with a symlink to outsideQueued while queued.
	movedSrc := filepath.Join(h2.localDir, "queued-src-moved")
	if err := os.Rename(queuedSrc, movedSrc); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideQueued, queuedSrc); err != nil {
		t.Fatal(err)
	}

	close(releaseBlocker)
	waitTransferState(t, h2.core, h2.host.ID, blockerTr.ID, "completed")
	qDone := waitTransferState(t, h2.core, h2.host.ID, qTr.ID, "completed", "failed")
	if qDone.State != "completed" {
		t.Fatalf("expected pinned queued upload to succeed from original root, got %+v", qDone)
	}
	if got, _ := os.ReadFile(filepath.Join(h2.remoteHome, "queued-src", "orig.txt")); string(got) != "ORIG-DATA" {
		t.Fatalf("expected original file from pinned root, got %q", got)
	}
	if _, err := os.Lstat(filepath.Join(h2.remoteHome, "queued-src", "evil.txt")); !os.IsNotExist(err) {
		t.Fatalf("queued upload followed swapped root symlink into outsideQueued!")
	}
}

func TestSFTPDownloadDirQueuedParentSwapDoesNotRedirect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}
	h := startSFTPLoopback(t, "confirm", 2) // budget=2 -> max 1 concurrent transfer

	// Occupy the single SFTP transfer slot with a blocking upload.
	blockerPath := filepath.Join(h.localDir, "dl-blocker.bin")
	if err := os.WriteFile(blockerPath, bytes.Repeat([]byte("Y"), 2*sftpTestChunkSize), 0644); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	releaseBlocker := make(chan struct{})
	var startOnce sync.Once
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.OnChunkHook = func(cur protocol.SFTPTransferView, _ int64) error {
			if cur.FileName == "dl-blocker.bin" {
				startOnce.Do(func() { close(started) })
				<-releaseBlocker
			}
			return nil
		}
	})
	defer func() { h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.OnChunkHook = nil }) }()

	blockerTr, err := h.core.SFTPUpload(protocol.SFTPUploadParams{
		ConnectionID:   h.connID,
		LocalPath:      blockerPath,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started

	remoteTree := filepath.Join(h.remoteHome, "dl-queued")
	if err := os.MkdirAll(filepath.Join(remoteTree, "nested"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteTree, "nested", "payload.txt"), []byte("PINNED-DEST"), 0600); err != nil {
		t.Fatal(err)
	}

	selectedParent := filepath.Join(h.localDir, "save-parent")
	if err := os.MkdirAll(selectedParent, 0755); err != nil {
		t.Fatal(err)
	}
	outsideDir := t.TempDir()

	dlTr, err := h.core.SFTPDownloadDir(protocol.SFTPDownloadDirParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteTree,
		LocalDir:       selectedParent,
		ConflictPolicy: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	if dlTr.State != "queued" {
		t.Fatalf("expected queued download dir, got %s", dlTr.State)
	}

	// While queued, replace selectedParent with a symlink to outsideDir!
	movedParent := filepath.Join(h.localDir, "save-parent-moved")
	if err := os.Rename(selectedParent, movedParent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, selectedParent); err != nil {
		t.Fatal(err)
	}

	close(releaseBlocker)
	waitTransferState(t, h.core, h.host.ID, blockerTr.ID, "completed")
	dlDone := waitTransferState(t, h.core, h.host.ID, dlTr.ID, "completed", "failed")
	if dlDone.State != "completed" {
		t.Fatalf("expected queued download to complete inside pinned parent, got %+v", dlDone)
	}
	if _, err := os.Lstat(filepath.Join(outsideDir, "dl-queued")); !os.IsNotExist(err) {
		t.Fatalf("download redirected into outsideDir after queued LocalDir symlink swap!")
	}
	if got, err := os.ReadFile(filepath.Join(movedParent, "dl-queued", "nested", "payload.txt")); err != nil || string(got) != "PINNED-DEST" {
		t.Fatalf("expected payload inside originally selected parent inode, got %q err=%v", got, err)
	}
}

func TestSFTPDownloadDirNoHardlinkFallbackRespectsRootBoundaryAndNoClobber(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX dirfd atomic rename test")
	}
	h := startSFTPLoopback(t, "confirm", 6)

	// Force the no-hardlink commit branch for all sub-scenarios.
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.RootLinkFn = func(_ *os.Root, _, _ string) error {
			return syscall.ENOTSUP
		}
	})
	defer func() {
		h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.RootLinkFn = nil })
		h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.RootNoClobberFn = nil })
		h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.BeforeCommitHook = nil })
	}()

	// A. Swap parent subdir to external symlink right before commit:
	// dirfd-pinned atomic rename must commit ONLY inside the original pinned subdir inode,
	// NEVER writing into outsideDir!
	outsideDir := t.TempDir()
	remoteA := filepath.Join(h.remoteHome, "nohl-a")
	if err := os.MkdirAll(filepath.Join(remoteA, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteA, "sub", "item.txt"), []byte("SAFE-IN-PINNED"), 0644); err != nil {
		t.Fatal(err)
	}
	movedSub := filepath.Join(h.localDir, "nohl-sub-moved")
	var swapOnce sync.Once
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(tr protocol.SFTPTransferView, _ *sftp.Client) error {
			if tr.FileName == "nohl-a" {
				swapOnce.Do(func() {
					subPath := filepath.Join(h.localDir, "nohl-a", "sub")
					_ = os.Rename(subPath, movedSub)
					_ = os.Symlink(outsideDir, subPath)
				})
			}
			return nil
		}
	})

	trA, err := h.core.SFTPDownloadDir(protocol.SFTPDownloadDirParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteA,
		LocalDir:       h.localDir,
		ConflictPolicy: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	doneA := waitTransferState(t, h.core, h.host.ID, trA.ID, "completed", "failed")
	if doneA.State != "completed" {
		t.Fatalf("expected dirfd no-clobber commit to succeed inside pinned inode, got %+v", doneA)
	}
	if _, err := os.Lstat(filepath.Join(outsideDir, "item.txt")); !os.IsNotExist(err) {
		t.Fatalf("no-hardlink commit escaped os.Root into outsideDir!")
	}
	if got, err := os.ReadFile(filepath.Join(movedSub, "item.txt")); err != nil || string(got) != "SAFE-IN-PINNED" {
		t.Fatalf("expected committed file inside original pinned subdir inode, got %q err=%v", got, err)
	}

	// B. Concurrent destination creation before no-hardlink commit must NOT clobber existing file.
	remoteB := filepath.Join(h.remoteHome, "nohl-b")
	if err := os.MkdirAll(remoteB, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteB, "race.txt"), []byte("NEW-DATA"), 0644); err != nil {
		t.Fatal(err)
	}
	var raceOnce sync.Once
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.BeforeCommitHook = func(tr protocol.SFTPTransferView, _ *sftp.Client) error {
			if tr.FileName == "nohl-b" {
				raceOnce.Do(func() {
					_ = os.WriteFile(filepath.Join(h.localDir, "nohl-b", "race.txt"), []byte("EXISTING-KEEP"), 0600)
				})
			}
			return nil
		}
	})
	trB, err := h.core.SFTPDownloadDir(protocol.SFTPDownloadDirParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteB,
		LocalDir:       h.localDir,
		ConflictPolicy: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	waitB := waitTransferState(t, h.core, h.host.ID, trB.ID, "awaiting_conflict", "completed", "failed")
	if waitB.State != "awaiting_conflict" {
		t.Fatalf("expected no-hardlink dirfd commit to detect concurrent target without clobbering, got %+v", waitB)
	}
	if got, _ := os.ReadFile(filepath.Join(h.localDir, "nohl-b", "race.txt")); string(got) != "EXISTING-KEEP" {
		t.Fatalf("existing file overwritten on no-hardlink branch: %q", got)
	}
	if _, err := h.core.SFTPCancelTransfer(waitB.ID); err != nil {
		t.Fatal(err)
	}

	// C. When platform/fs supports neither hardlink nor dirfd atomic no-clobber, fail explicitly.
	h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.BeforeCommitHook = nil })
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.RootNoClobberFn = func(_ *os.File, _, _ string) (bool, error) {
			return false, errors.ErrUnsupported
		}
	})
	remoteC := filepath.Join(h.remoteHome, "nohl-c")
	if err := os.MkdirAll(remoteC, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteC, "only.txt"), []byte("DATA"), 0644); err != nil {
		t.Fatal(err)
	}
	trC, err := h.core.SFTPDownloadDir(protocol.SFTPDownloadDirParams{
		ConnectionID:   h.connID,
		RemotePath:     remoteC,
		LocalDir:       h.localDir,
		ConflictPolicy: "ask",
	})
	if err != nil {
		t.Fatal(err)
	}
	doneC := waitTransferState(t, h.core, h.host.ID, trC.ID, "failed", "completed")
	if doneC.State != "failed" || len(doneC.FailedEntries) == 0 || doneC.FailedEntries[0].Code != "CAPABILITY_UNSUPPORTED" {
		t.Fatalf("expected explicit CAPABILITY_UNSUPPORTED failure, got %+v", doneC)
	}
	if _, err := os.Lstat(filepath.Join(h.localDir, "nohl-c", "only.txt")); !os.IsNotExist(err) {
		t.Fatalf("target file should not have been created via unsafe fallback")
	}
}

func TestSFTPUploadDirRetryRepairsPendingDirectoryPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permission test")
	}
	for _, targetRel := range []string{"", "secret"} {
		name := targetRel
		if name == "" {
			name = "root"
		}
		t.Run(name, func(t *testing.T) {
			h := startSFTPLoopback(t, "confirm", 6)
			srcRoot := filepath.Join(h.localDir, "retry-permissions")
			if err := os.MkdirAll(filepath.Join(srcRoot, "secret", "nested"), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(srcRoot, "secret", "nested", "private.key"), []byte("private-content"), 0600); err != nil {
				t.Fatal(err)
			}
			remoteRoot := filepath.Join(h.remoteHome, "retry-permissions")
			targetDir := filepath.Join(remoteRoot, targetRel)
			wantCompletedBeforeRecovery := 0
			if targetRel != "" {
				// An existing user directory keeps its permissions throughout retries.
				if err := os.MkdirAll(remoteRoot, 0750); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(remoteRoot, 0750); err != nil {
					t.Fatal(err)
				}
				// A successful sibling exercises the original overwrite policy on retry.
				if err := os.WriteFile(filepath.Join(srcRoot, "public.txt"), []byte("public-content"), 0644); err != nil {
					t.Fatal(err)
				}
				wantCompletedBeforeRecovery = 1
			}
			var allowChmod atomic.Bool
			var chmodAttempts atomic.Int32
			h.core.sftpState.Configure(func(o *sftptransfer.Options) {
				o.DirChmodFn = func(cl *sftp.Client, p string, mode os.FileMode) error {
					if p == targetDir {
						chmodAttempts.Add(1)
						if !allowChmod.Load() {
							if err := os.Chmod(p, 0755); err != nil {
								return err
							}
							// Keep the newly created directory around when cleanup is attempted.
							if err := os.WriteFile(filepath.Join(p, ".keep-blocker"), []byte("x"), 0600); err != nil {
								return err
							}
							return errors.New("chmod denied by server")
						}
					}
					return cl.Chmod(p, mode)
				}
			})
			tr, err := h.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
				ConnectionID: h.connID, LocalPath: srcRoot,
				RemoteDir: h.remoteHome, ConflictPolicy: "overwrite",
			})
			if err != nil {
				t.Fatal(err)
			}
			for attempt := int32(1); attempt <= 3; attempt++ {
				if attempt > 1 {
					if _, err := h.core.SFTPRetryTransfer(tr.ID); err != nil {
						t.Fatal(err)
					}
				}
				done := waitTransferState(t, h.core, h.host.ID, tr.ID, "failed", "completed")
				if done.State != "failed" || done.CompletedFiles != wantCompletedBeforeRecovery {
					t.Fatalf("attempt %d bypassed failed directory permissions: %+v", attempt, done)
				}
				if got := chmodAttempts.Load(); got != attempt {
					t.Fatalf("attempt %d did not retry Chmod: got %d calls", attempt, got)
				}
				if _, err := os.Lstat(filepath.Join(remoteRoot, "secret", "nested")); !os.IsNotExist(err) {
					t.Fatalf("created descendants under directory with failed permissions: %v", err)
				}
			}

			allowChmod.Store(true)
			if _, err := h.core.SFTPRetryTransfer(tr.ID); err != nil {
				t.Fatal(err)
			}
			done := waitTransferState(t, h.core, h.host.ID, tr.ID, "failed", "completed")
			if done.State != "completed" || done.CompletedFiles != wantCompletedBeforeRecovery+1 || done.FailedFiles != 0 {
				t.Fatalf("retry after Chmod recovered failed: %+v", done)
			}
			if got := chmodAttempts.Load(); got != 4 {
				t.Fatalf("expected pending permissions to be repaired, got %d Chmod calls", got)
			}
			info, err := os.Stat(targetDir)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0700 {
				t.Fatalf("pending directory permissions not repaired: %04o", info.Mode().Perm())
			}
			if got, err := os.ReadFile(filepath.Join(remoteRoot, "secret", "nested", "private.key")); err != nil || string(got) != "private-content" {
				t.Fatalf("recovered retry content: %q, err=%v", got, err)
			}
			if targetRel != "" {
				info, err := os.Stat(remoteRoot)
				if err != nil {
					t.Fatal(err)
				}
				if info.Mode().Perm() != 0750 {
					t.Fatalf("changed existing user directory permissions: %04o", info.Mode().Perm())
				}
			}
		})
	}
}

func TestSFTPUploadDirMkdirChmodFailureBlocksWritesAndFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory permission test")
	}
	h := startSFTPLoopback(t, "confirm", 6)
	defer func() { h.core.sftpState.Configure(func(o *sftptransfer.Options) { o.DirChmodFn = nil }) }()

	// A. Subdirectory Mkdir succeeds, Chmod(0700) fails -> must NOT write files into that subdir
	// (even if RemoveDirectory also fails and leaves the remote dir behind!).
	srcSub := filepath.Join(h.localDir, "chmod-sub")
	if err := os.MkdirAll(filepath.Join(srcSub, "secret", "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcSub, "ok"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcSub, "secret", "private.key"), []byte("TOP-SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcSub, "secret", "nested", "deep.key"), []byte("DEEP-SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcSub, "ok", "public.txt"), []byte("HELLO"), 0644); err != nil {
		t.Fatal(err)
	}

	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.DirChmodFn = func(cl *sftp.Client, p string, mode os.FileMode) error {
			if strings.HasSuffix(p, "/chmod-sub/secret") {
				// Also simulate a leftover file blocking RemoveDirectory so we verify
				// ds.failedDirs STILL prevents writing secret/private.key into it!
				_ = os.WriteFile(filepath.Join(p, ".keep-blocker"), []byte("x"), 0644)
				return errors.New("chmod denied by server")
			}
			return cl.Chmod(p, mode)
		}
	})

	trSub, err := h.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
		ConnectionID:   h.connID,
		LocalPath:      srcSub,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	doneSub := waitTransferState(t, h.core, h.host.ID, trSub.ID, "failed", "completed")
	if doneSub.State != "failed" || doneSub.CompletedFiles != 1 || doneSub.FailedFiles < 3 {
		t.Fatalf("expected failed upload blocking secret subtree while allowing sibling ok/public.txt, got %+v", doneSub)
	}
	if _, err := os.Lstat(filepath.Join(h.remoteHome, "chmod-sub", "secret", "private.key")); !os.IsNotExist(err) {
		t.Fatalf("private.key was uploaded into a directory whose Chmod failed!")
	}
	if _, err := os.Lstat(filepath.Join(h.remoteHome, "chmod-sub", "secret", "nested")); !os.IsNotExist(err) {
		t.Fatalf("nested subdir was created under a directory whose Chmod failed!")
	}
	if got, _ := os.ReadFile(filepath.Join(h.remoteHome, "chmod-sub", "ok", "public.txt")); string(got) != "HELLO" {
		t.Fatalf("sibling file failed unexpectedly: %q", got)
	}

	// B. Root directory Mkdir succeeds, Chmod fails -> aborts immediately with 0 files uploaded
	// and removes the freshly created empty remote root.
	srcRootFail := filepath.Join(h.localDir, "chmod-root")
	if err := os.MkdirAll(srcRootFail, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRootFail, "env.secret"), []byte("SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	h.core.sftpState.Configure(func(o *sftptransfer.Options) {
		o.DirChmodFn = func(cl *sftp.Client, p string, mode os.FileMode) error {
			if strings.HasSuffix(p, "/chmod-root") {
				return errors.New("root chmod denied")
			}
			return cl.Chmod(p, mode)
		}
	})
	trRoot, err := h.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
		ConnectionID:   h.connID,
		LocalPath:      srcRootFail,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	doneRoot := waitTransferState(t, h.core, h.host.ID, trRoot.ID, "failed", "completed")
	if doneRoot.State != "failed" || doneRoot.CompletedFiles != 0 {
		t.Fatalf("expected immediate failure when root dir Chmod fails, got %+v", doneRoot)
	}
	if _, err := os.Lstat(filepath.Join(h.remoteHome, "chmod-root")); !os.IsNotExist(err) {
		t.Fatalf("expected freshly created empty remote root to be removed after Chmod failure")
	}
}
