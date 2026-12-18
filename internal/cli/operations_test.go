package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestInspectionRetryKeysAndWorkspacePreflight(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "hosts.list":
			return protocol.Page[protocol.Host]{Items: []protocol.Host{{ID: "host_a", Name: "a"}, {ID: "host_b", Name: "b"}}}, nil
		case "connections.list":
			p := decodeParams[protocol.ListParams](t, r)
			items := []protocol.Connection{}
			for _, conn := range []protocol.Connection{{ID: "conn_a", HostID: "host_a", State: "ready"}, {ID: "conn_b", HostID: "host_b", State: "ready"}} {
				if p.HostID == "" || p.HostID == conn.HostID {
					items = append(items, conn)
				}
			}
			return protocol.Page[protocol.Connection]{Items: items}, nil
		case "jobs.start":
			p := decodeParams[protocol.StartParams](t, r)
			return protocol.Job{ID: p.ConnectionID, HostID: strings.Replace(p.ConnectionID, "conn_", "host_", 1), State: "pending_approval"}, nil
		}
		return defaultRPC(r)
	})
	for range 2 {
		invoke(t, dir, "", 124, "inspect", "a", "disk", "--async", "--idempotency-key", "single")
	}
	keys := []string{}
	for _, r := range f.requests {
		if r.Method == "jobs.start" {
			keys = append(keys, decodeParams[protocol.StartParams](t, r).IdempotencyKey)
		}
	}
	if len(keys) != 2 || keys[0] != "single" || keys[1] != keys[0] {
		t.Fatal(keys)
	}
	for range 2 {
		invoke(t, dir, "", 124, "inspect", "--hosts", "a,b", "disk", "--async", "--idempotency-key", "batch")
	}
	byConn := map[string]string{}
	for _, r := range f.requests[0:] {
		if r.Method != "jobs.start" {
			continue
		}
		p := decodeParams[protocol.StartParams](t, r)
		if p.IdempotencyKey == "single" {
			continue
		}
		if old, ok := byConn[p.ConnectionID]; ok && old != p.IdempotencyKey {
			t.Fatal("retry derived a different key")
		}
		byConn[p.ConnectionID] = p.IdempotencyKey
	}
	if len(byConn) != 2 || byConn["conn_a"] == byConn["conn_b"] {
		t.Fatal(byConn)
	}
	prior := len(f.requests)
	invoke(t, dir, "", 3, "inspect", "--hosts", "a,missing", "disk", "--async")
	for _, r := range f.requests[prior:] {
		if r.Method == "jobs.start" {
			t.Fatal("partially submitted before scope validation")
		}
	}
}

func TestBinaryDownloadHashAndLocalOwnership(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		t.Run(map[bool]string{false: "valid", true: "corrupt"}[corrupt], func(t *testing.T) {
			data := bytes.Repeat([]byte{0, 1, 2, 255}, 40000)
			sum := sha256.Sum256(data)
			hash := hex.EncodeToString(sum[:])
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				if r.Method == "file.read" {
					p := decodeParams[protocol.FileParams](t, r)
					if p.Path != "/tmp/data" {
						t.Fatal(p)
					}
					end := min(int(p.After)+(128<<10), len(data))
					b := append([]byte(nil), data[p.After:end]...)
					if corrupt && end == len(data) {
						b[len(b)-1] ^= 1
					}
					return protocol.FilePage{Data: b, SHA256: hash, Size: int64(len(data)), NextAfter: int64(end), HasMore: end < len(data)}, nil
				}
				return defaultRPC(r)
			})
			out := filepath.Join(t.TempDir(), "download")
			code := 0
			if corrupt {
				code = 5
			}
			invoke(t, dir, "", code, "file", "get", "host_a", "/tmp/data", "--binary", "--out", out)
			got, err := os.ReadFile(out)
			if corrupt {
				if !os.IsNotExist(err) {
					t.Fatal("corrupt download left a file", err)
				}
			} else {
				if err != nil || !bytes.Equal(got, data) {
					t.Fatal(err)
				}
				// Existing local files must never be overwritten.
				invoke(t, dir, "", 70, "file", "get", "host_a", "/tmp/data", "--binary", "--out", out)
				again, _ := os.ReadFile(out)
				if !bytes.Equal(again, data) {
					t.Fatal("overwrote file")
				}
			}
		})
	}
}

func TestFilePutDiagnosticReflectsJobState(t *testing.T) {
	for _, state := range []string{"pending_approval", "queued"} {
		t.Run(state, func(t *testing.T) {
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				if r.Method == "file.change.create" {
					return protocol.Job{ID: "job_file_1", HostID: "host_a", State: state}, nil
				}
				return defaultRPC(r)
			})
			_, errText := invoke(t, dir, "content=1\n", 0, "file", "put", "host_a", "/tmp/demo", "--file", "-")
			if state == "pending_approval" {
				if !strings.Contains(errText, "review the file diff in Desktop") {
					t.Fatalf("unexpected pending stderr: %q", errText)
				}
			} else {
				if strings.Contains(errText, "review the") || strings.Contains(errText, "in Desktop") || !strings.Contains(errText, "file change submitted") {
					t.Fatalf("unexpected queued stderr: %q", errText)
				}
			}
		})
	}
}

func TestEmptyPatchCannotBecomeEmptyPut(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "file.change.create" {
			return protocol.Job{ID: "job_file", HostID: "host_a", State: "queued"}, nil
		}
		return defaultRPC(r)
	})
	_, diagnostic := invoke(t, dir, "", 2, "file", "patch", "host_a", "/tmp/demo", "--file", "-")
	if !strings.Contains(diagnostic, "Patch cannot be empty") {
		t.Fatal(diagnostic)
	}
	invoke(t, dir, "\xff", 2, "file", "put", "host_a", "/tmp/demo", "--file", "-")
	for _, r := range f.requests {
		if strings.HasPrefix(r.Method, "connections.") || strings.HasPrefix(r.Method, "file.") {
			t.Fatalf("invalid input reached %s", r.Method)
		}
	}
	invoke(t, dir, "", 0, "file", "put", "host_a", "/tmp/demo", "--file", "-")
	patch := "@@ -1 +1 @@\n-before\n+after\n"
	invoke(t, dir, patch, 0, "file", "patch", "host_a", "/tmp/demo", "--file", "-")
	var submissions []protocol.FileParams
	for _, r := range f.requests {
		if r.Method == "file.change.create" {
			submissions = append(submissions, decodeParams[protocol.FileParams](t, r))
		}
	}
	if len(submissions) != 2 || submissions[0].Text != "" || submissions[0].Patch != "" || submissions[1].Patch != patch {
		t.Fatalf("expected an explicit empty put and a non-empty patch, got %+v", submissions)
	}
}

func TestSavedFileReceiptDistinguishesRemoteAndLocalHashes(t *testing.T) {
	for _, binary := range []bool{false, true} {
		body := []byte("masked fixture\n")
		remote := strings.Repeat("a", 64)
		if binary {
			body = []byte{0, 255, 1, 2}
			remote = fmt.Sprintf("%x", sha256.Sum256(body))
		}
		dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
			if r.Method != "file.read" {
				return defaultRPC(r)
			}
			p := decodeParams[protocol.FileParams](t, r)
			if p.ExpectedSHA256 != remote || p.Binary != binary {
				return nil, protocol.Fail("INVALID_ARGUMENT", "lost hash guard")
			}
			if binary {
				end := p.After + 2
				return protocol.FilePage{Size: 4, Data: body[p.After:end], NextAfter: end, HasMore: end < 4, SHA256: remote}, nil
			}
			return protocol.FilePage{Text: string(body), Size: 32, SHA256: remote, Redacted: true, ModelPartial: true}, nil
		})
		if !binary {
			out, _ := invoke(t, dir, "", 0, "file", "get", "host_a", "/x", "--if-sha256", remote, "--json")
			var page map[string]any
			if err := json.Unmarshal([]byte(out), &page); err != nil || page["sha256"] != remote || page["remote_sha256"] != remote || page["saved_sha256"] != nil {
				t.Fatal(out)
			}
		}
		path := filepath.Join(t.TempDir(), "new file")
		args := []string{"file", "get", "host_a", "/x", "--out", path, "--if-sha256", remote, "--json"}
		if binary {
			args = append(args, "--binary")
		}
		out, _ := invoke(t, dir, "", 0, args...)
		var receipt map[string]any
		if err := json.Unmarshal([]byte(out), &receipt); err != nil || receipt["path"] != path || receipt["saved_bytes"] != float64(len(body)) || receipt["remote_sha256"] != remote || receipt["saved_sha256"] != fmt.Sprintf("%x", sha256.Sum256(body)) || receipt["model_partial"] != !binary || receipt["redacted"] != !binary || receipt["text"] != nil || receipt["data"] != nil {
			t.Fatal(out)
		}
		if saved, err := os.ReadFile(path); err != nil || !bytes.Equal(saved, body) {
			t.Fatal("save mismatch", err)
		}
	}
}
