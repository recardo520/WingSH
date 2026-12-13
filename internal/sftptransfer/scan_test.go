package sftptransfer

import (
	"context"
	"github.com/pkg/sftp"
	"net"
	"sync"
	"testing"
)

func TestSFTPDownloadDirCaseInsensitiveCollision(t *testing.T) {
	// Uses pkg/sftp's case-sensitive InMemHandler over net.Pipe so macOS APFS
	// (case-insensitive) deterministically exercises CASE_COLLISION detection
	// for both sibling files (Readme.md vs readme.md) and sibling dirs (Sub vs sub).
	serverConn, clientConn := net.Pipe()
	srv := sftp.NewRequestServer(serverConn, sftp.InMemHandler())
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = srv.Serve()
	}()
	client, err := sftp.NewClientPipe(clientConn, clientConn)
	if err != nil {
		_ = serverConn.Close()
		_ = clientConn.Close()
		t.Fatal(err)
	}
	defer func() {
		_ = client.Close()
		_ = clientConn.Close()
		_ = srv.Close()
		_ = serverConn.Close()
		<-srvDone
	}()

	for _, dir := range []string{"/tree", "/tree/Sub", "/tree/sub"} {
		if err := client.Mkdir(dir); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	writeMem := func(p, body string) {
		f, err := client.Create(p)
		if err != nil {
			t.Fatalf("create %s: %v", p, err)
		}
		if _, err := f.Write([]byte(body)); err != nil {
			_ = f.Close()
			t.Fatalf("write %s: %v", p, err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close %s: %v", p, err)
		}
	}
	writeMem("/tree/Readme.md", "upper")
	writeMem("/tree/readme.md", "lower")
	writeMem("/tree/Sub/a.txt", "a")
	writeMem("/tree/sub/b.txt", "b")

	c := New(Dependencies{Mu: &sync.Mutex{}})
	c.Configure(func(o *Options) { o.CaseInsensitiveCheck = true })
	ds := &sftpDirState{}
	if err := c.scanRemoteDownloadDir(context.Background(), client, "/tree", ds); err != nil {
		t.Fatalf("scanRemoteDownloadDir failed: %v", err)
	}
	// Deterministic sorted order: "Readme.md" wins over "readme.md", "Sub" wins over "sub" (and "sub" is not walked).
	if len(ds.files) != 2 {
		t.Fatalf("expected 2 non-colliding files (Readme.md + Sub/a.txt), got %+v", ds.files)
	}
	if ds.failedFiles != 2 {
		t.Fatalf("expected 2 CASE_COLLISION failures (readme.md and sub), got failed=%d entries=%+v", ds.failedFiles, ds.failedEntries)
	}
	seenPaths := map[string]string{}
	for _, fe := range ds.failedEntries {
		seenPaths[fe.Path] = fe.Code
	}
	if seenPaths["readme.md"] != "CASE_COLLISION" || seenPaths["sub"] != "CASE_COLLISION" {
		t.Fatalf("expected CASE_COLLISION for readme.md and sub, got %+v", ds.failedEntries)
	}
}
