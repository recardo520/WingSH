package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

// Run the actual Skill examples through the CLI and isolated IPC, never a shell
// or an installed desktop. Only simple words and single-quoted literals are used.
func TestSkillExamples(t *testing.T) {
	source, err := os.ReadFile(filepath.Join("..", "..", "skills", "wingsh", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	for name, body := range map[string]string{"task.sh": "true\n", "change.diff": "@@ -1 +1 @@\n-old\n+new\n", "LOCAL": "new\n", "PACKAGE": "\x00artifact"} {
		if err = os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hash := strings.Repeat("a", 64)
	values := map[string]string{"HOST": "host_a", "H1,H2": "host_a,host_b", "UNIT": "demo.service", "JOB_ID": "job_a", "NUMBER": "1", "TERMINAL_ID": "term_a", "CURSOR": "0", "HASH": hash}
	token := regexp.MustCompile(`'[^']*'|[^\s']+`)
	examples := 0
	for line := range strings.SplitSeq(string(source), "\n") {
		if !strings.HasPrefix(line, "wingsh ") {
			continue
		}
		examples++
		t.Run(line, func(t *testing.T) {
			args := token.FindAllString(line, -1)[1:]
			for i, a := range args {
				args[i] = strings.Trim(a, "'")
				if v, ok := values[a]; ok {
					args[i] = v
				}
			}
			if !slices.Contains(args, "--json") {
				t.Fatal("expected machine output")
			}
			term := protocol.TerminalView{ID: "term_a", HostID: "host_a", Number: 1, ConnectionID: "conn_a", State: "ready", InputOwner: "ai", InputLease: "lease", WriteEpoch: 1, ReadAllowed: true, AIAuthorized: true}
			dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				job := protocol.Job{ID: "job_a", HostID: "host_a", State: "succeeded"}
				switch r.Method {
				case "connections.list":
					host := decodeParams[protocol.ListParams](t, r).HostID
					return protocol.Page[protocol.Connection]{Items: []protocol.Connection{{ID: strings.Replace(host, "host_", "conn_", 1), HostID: host, State: "ready"}}}, nil
				case "jobs.start":
					p := decodeParams[protocol.StartParams](t, r)
					if p.ConnectionID == "conn_b" {
						job.ID, job.HostID = "job_b", "host_b"
					}
					return job, nil
				case "jobs.status", "jobs.cancel", "file.change.create", "file.rollback", "file.upload.commit":
					return job, nil
				case "jobs.output":
					return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: 1, Text: "ok"}}, LastSeq: 1, NextAfter: 1}, nil
				case "file.read":
					return protocol.FilePage{Text: "old\n", SHA256: hash, Size: 4}, nil
				case "file.upload.init", "file.upload.chunk":
					p := decodeParams[protocol.UploadParams](t, r)
					return protocol.UploadView{ID: "up", Received: p.Offset + int64(len(p.Data))}, nil
				case "terminals.list":
					return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{term}}, nil
				case "terminals.open", "terminals.session":
					return term, nil
				case "terminals.attach":
					return protocol.TerminalAttachResult{Terminal: &term, GrantedMode: decodeParams[protocol.TerminalAttachParams](t, r).Mode}, nil
				case "terminals.write":
					return protocol.TerminalWriteResult{Status: "written", WrittenBytes: 4, AcceptedBytes: 4}, nil
				case "terminals.read":
					return protocol.TerminalRead{Terminal: term, Screen: &protocol.TerminalScreen{Lines: []string{"ok"}}}, nil
				}
				return defaultRPC(r)
			})
			if args[0] == "term" {
				c := &cli{dir: dir, session: "default"}
				if err := c.saveSession(sessionContext{Terminal: term.ID, Host: term.HostID, Connection: term.ConnectionID, InputLease: term.InputLease, WriteEpoch: term.WriteEpoch}); err != nil {
					t.Fatal(err)
				}
			}
			out, _ := invoke(t, dir, "", 0, args...)
			if len(f.requests) == 0 || !json.Valid([]byte(out)) {
				t.Fatal("expected one IPC-backed JSON value", out)
			}
			switch {
			case args[0] == "inspect":
				var rows []inspectionOutcome
				want := 1
				if slices.Contains(args, "--hosts") {
					want = 2
				}
				if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != want || rows[0].Output != "ok" {
					t.Fatal(out)
				}
			case args[0] == "term" && args[1] == "ls":
				var rows []protocol.TerminalView
				if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || rows[0].ID != term.ID {
					t.Fatal(out)
				}
			default:
				key := "job_id"
				switch {
				case args[0] == "jobs":
					key = "items"
				case args[0] == "term":
					key = "screen"
				case slices.Contains(args, "--out"):
					key = "remote_sha256"
				case args[0] == "file" && args[1] == "get":
					key = "sha256"
				case args[0] == "run" && !slices.Contains(args, "--async"), args[0] == "job" && !slices.Contains(args, "--cancel"):
					key = "output"
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal([]byte(out), &fields); err != nil || fields[key] == nil {
					t.Fatalf("missing %s: %s", key, out)
				}
			}
		})
	}
	if examples == 0 {
		t.Fatal("no Skill examples found")
	}
}
