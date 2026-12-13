package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"

	"wingsh/internal/protocol"
)

func TestBinaryUploadStreamsPastOldLimit(t *testing.T) {
	local := filepath.Join(t.TempDir(), "artifact.bin")
	f, err := os.Create(local)
	if err != nil {
		t.Fatal(err)
	}
	size := int64(20 << 20)
	if err = f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	f.Close()
	received := int64(0)
	h := sha256.New()
	hash := ""
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		p := decodeParams[protocol.UploadParams](t, r)
		switch r.Method {
		case "file.upload.init":
			if p.TotalSize != size {
				t.Fatal(p.TotalSize)
			}
			hash = p.SHA256
			return protocol.UploadView{ID: "upload", TotalSize: size}, nil
		case "file.upload.chunk":
			if p.Offset != received || len(p.Data) > protocol.UploadChunkBytes {
				t.Fatal("non-streaming or invalid chunk")
			}
			received += int64(len(p.Data))
			h.Write(p.Data)
			return protocol.UploadView{ID: "upload", Received: received}, nil
		case "file.upload.commit":
			if received != size || hex.EncodeToString(h.Sum(nil)) != hash {
				t.Fatal("content lost")
			}
			return protocol.Job{ID: "job", State: "queued"}, nil
		}
		return defaultRPC(r)
	})
	invoke(t, dir, "", 0, "file", "put", "host_a", "/tmp/artifact.bin", "--binary", "--file", local, "--idempotency-key", "large-upload")
}

func TestBinaryStdinSpoolEncryptedAndStreamed(t *testing.T) {
	data := bytes.Repeat([]byte("fixture-secret-upload-value"), 70000)
	source, size, hash, cleanup, err := binaryUploadSource(context.Background(), bytes.NewReader(data), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	spool := source.(*stdinUploadReader)
	raw, err := os.ReadFile(spool.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("fixture-secret-upload-value")) {
		t.Fatal("plaintext temporary upload")
	}
	got, err := io.ReadAll(source)
	if err != nil || !bytes.Equal(got, data) || size != int64(len(data)) {
		t.Fatal("stdin round-trip failed", err)
	}
	sum := sha256.Sum256(data)
	if hash != hex.EncodeToString(sum[:]) {
		t.Fatal("stdin digest mismatch")
	}
}
