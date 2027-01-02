//go:build darwin

package core

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
	"wingsh/internal/protocol"
)

func TestDarwinFileAttributesPreserved(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "confirm", 3, localAgentlessExec)
	dir, err := filepath.EvalSymlinks(h.remoteHome)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "metadata.conf")
	if err := os.WriteFile(name, []byte("before\n"), 0640); err != nil {
		t.Fatal(err)
	}
	const attribute = "com.wingsh.test-attribute"
	if err := unix.Setxattr(name, attribute, []byte("attribute-value"), 0); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow readattr,readextattr,readsecurity", name).CombinedOutput(); err != nil {
		t.Fatalf("set fixture ACL: %s %v", out, err)
	}
	if err := unix.Chflags(name, unix.UF_NODUMP); err != nil {
		t.Fatal(err)
	}
	before, metadata, err := h.remote.ReadEditableFile(context.Background(), name)
	if err != nil || metadata == nil || metadata.Attributes == "" {
		t.Fatalf("metadata not detected: %+v %v", metadata, err)
	}
	job, err := h.core.FileCreate(context.Background(), protocol.FileParams{ConnectionID: h.connID, Path: name, Text: "after\n", ExpectedSHA256: before.SHA256, IdempotencyKey: "attribute-preservation"}, "test", false)
	if err != nil {
		t.Fatal(err)
	}
	if done := approveFile(t, h.core, job); done.State != "succeeded" || done.FileEvidence == nil || done.FileEvidence.State != "applied" {
		t.Fatal("file write failed", done.State, done.Error)
	}
	after, copied, err := h.remote.ReadEditableFile(context.Background(), name)
	if err != nil || copied == nil || *copied != *metadata || after.Mode != before.Mode || string(after.Data) != "after\n" {
		t.Fatalf("file attributes or content changed unexpectedly: %+v %+v %v", metadata, copied, err)
	}
	value := make([]byte, 100)
	n, err := unix.Getxattr(name, attribute, value)
	if err != nil || string(value[:n]) != "attribute-value" {
		t.Fatal("xattr was not preserved", err)
	}
}
