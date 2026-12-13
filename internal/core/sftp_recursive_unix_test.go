//go:build !windows

package core

import (
	"os"

	"path/filepath"

	"syscall"
	"testing"

	"wingsh/internal/protocol"
)

func TestSFTPUploadDirPerFileCommitSymlinkFIFOAndBatchConflict(t *testing.T) {
	h := startSFTPLoopback(t, "confirm", 6)

	// 1. Upload directory with nested files, empty dir, local symlink, and two conflicting remote files.
	srcRoot := filepath.Join(h.localDir, "bundle")
	if err := os.MkdirAll(filepath.Join(srcRoot, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcRoot, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "secret.key"), []byte("privkey"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "sub", "one.txt"), []byte("new-one"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcRoot, "sub", "two.txt"), []byte("new-two"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hosts", filepath.Join(srcRoot, "link-skip")); err != nil {
		t.Fatal(err)
	}

	// Pre-populate two remote conflicting files so batch conflict resolution is exercised.
	remoteBundle := filepath.Join(h.remoteHome, "bundle")
	if err := os.MkdirAll(filepath.Join(remoteBundle, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteBundle, "sub", "one.txt"), []byte("keep-one"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteBundle, "sub", "two.txt"), []byte("keep-two"), 0644); err != nil {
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
	if waiting.Conflict == nil || !waiting.Conflict.SupportsApplyAll || waiting.Conflict.RelativePath == "" {
		t.Fatalf("expected directory conflict with ApplyToBatch support, got %+v", waiting.Conflict)
	}

	// Resolve first conflict with skip + ApplyToBatch=true -> skips both one.txt and two.txt without re-prompting!
	if _, err := h.core.SFTPResolveConflict(protocol.SFTPResolveConflictParams{
		TransferID:   waiting.ID,
		Version:      waiting.Version,
		Action:       "skip",
		ApplyToBatch: true,
	}); err != nil {
		t.Fatal(err)
	}
	done := waitTransferState(t, h.core, h.host.ID, tr.ID, "completed", "failed")
	if done.State != "completed" {
		t.Fatalf("expected completed directory upload, got %+v", done)
	}
	if done.CompletedFiles != 1 || done.SkippedFiles != 3 { // 1 symlink + 2 skipped conflicts
		t.Fatalf("unexpected counts: completed=%d skipped=%d entries=%v", done.CompletedFiles, done.SkippedFiles, done.SkippedEntries)
	}
	// Verify secret.key preserved restrictive 0600 mode, symlink was NOT uploaded, empty dir created, conflicting files preserved!
	keyInfo, err := os.Stat(filepath.Join(remoteBundle, "secret.key"))
	if err != nil || keyInfo.Mode().Perm() != 0600 {
		t.Fatalf("secret.key mode/presence wrong: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(remoteBundle, "link-skip")); !os.IsNotExist(err) {
		t.Fatalf("local symlink was uploaded: %v", err)
	}
	if info, err := os.Stat(filepath.Join(remoteBundle, "empty")); err != nil || !info.IsDir() {
		t.Fatalf("empty dir not created on remote: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(remoteBundle, "sub", "one.txt")); string(got) != "keep-one" {
		t.Fatalf("one.txt overwritten despite skip: %q", got)
	}
	if got, _ := os.ReadFile(filepath.Join(remoteBundle, "sub", "two.txt")); string(got) != "keep-two" {
		t.Fatalf("two.txt overwritten despite ApplyToBatch skip: %q", got)
	}

	// 2. Local FIFO special file must NEVER be opened (no hang) and must fail overall transfer cleanly!
	fifoRoot := filepath.Join(h.localDir, "fifo-dir")
	if err := os.MkdirAll(fifoRoot, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fifoRoot, "good.txt"), []byte("good"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(fifoRoot, "trap.fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	fifoTr, err := h.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
		ConnectionID:   h.connID,
		LocalPath:      fifoRoot,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	fifoDone := waitTransferState(t, h.core, h.host.ID, fifoTr.ID, "failed", "completed")
	if fifoDone.State != "failed" || fifoDone.FailedFiles != 1 || fifoDone.CompletedFiles != 1 {
		t.Fatalf("expected partial failure rejecting FIFO while uploading sibling, got %+v", fifoDone)
	}
	if got, _ := os.ReadFile(filepath.Join(h.remoteHome, "fifo-dir", "good.txt")); string(got) != "good" {
		t.Fatalf("sibling file failed to upload: %q", got)
	}

	// 3. Remote symlinked subdirectory trap: must NOT follow remote symlink to write outside!
	outsideRemote := t.TempDir()
	trapRemote := filepath.Join(h.remoteHome, "trap-dir")
	if err := os.MkdirAll(trapRemote, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideRemote, filepath.Join(trapRemote, "sub")); err != nil {
		t.Fatal(err)
	}
	localTrap := filepath.Join(h.localDir, "trap-dir")
	if err := os.MkdirAll(filepath.Join(localTrap, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(localTrap, "sub", "escape.txt"), []byte("pwned"), 0644); err != nil {
		t.Fatal(err)
	}
	trapTr, err := h.core.SFTPUploadDir(protocol.SFTPUploadDirParams{
		ConnectionID:   h.connID,
		LocalPath:      localTrap,
		RemoteDir:      h.remoteHome,
		ConflictPolicy: "overwrite",
	})
	if err != nil {
		t.Fatal(err)
	}
	trapDone := waitTransferState(t, h.core, h.host.ID, trapTr.ID, "failed", "completed")
	if trapDone.State != "failed" {
		t.Fatalf("expected upload through remote symlink dir to fail, got %+v", trapDone)
	}
	if _, err := os.Lstat(filepath.Join(outsideRemote, "escape.txt")); !os.IsNotExist(err) {
		t.Fatalf("upload escaped through remote symlink into outsideRemote!")
	}
}
