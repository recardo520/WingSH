package sshconn

import (
	"testing"
	"time"
)

func TestBinaryContinuationUsesSnapshotAndRequiresHash(t *testing.T) {
	data := []byte("immutable snapshot")
	c := &Connection{fileReads: map[string]cachedFile{"/tmp/file": {snapshot: FileSnapshot{Data: data, SHA256: fileSHA(data), Exists: true}, until: time.Now().Add(time.Minute)}}}
	got, e := c.ReadFilePage(t.Context(), "/tmp/file", fileSHA(data), 1)
	if e != nil || string(got.Data) != string(data) {
		t.Fatal(got, e)
	}
	if _, e = c.ReadFilePage(t.Context(), "/tmp/file", "", 1); e == nil {
		t.Fatal("continuation without hash accepted")
	}
	c.fileReads["/tmp/file"] = cachedFile{snapshot: got, until: time.Now().Add(-time.Second)}
	if _, e = c.ReadFilePage(t.Context(), "/tmp/file", got.SHA256, 1); e == nil {
		t.Fatal("expired snapshot accepted")
	}
	if len(c.fileReads) != 0 {
		t.Fatal("expired bytes retained")
	}
}
