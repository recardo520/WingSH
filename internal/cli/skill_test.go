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
	// Exercise the published manifest, not a second copy that can drift from
	// the user's approval scope or the field-to-key direction in the examples.
	_, rest, found := strings.Cut(string(source), "```json\n")
	local, tail, localClosed := strings.Cut(rest, "\n```")
	_, rest, remoteFound := strings.Cut(tail, "```json\n")
	body, _, closed := strings.Cut(rest, "\n```")
	if !found || !localClosed || !remoteFound || !closed {
		t.Fatal("missing example secret manifest")
	}
	var manifest protocol.SecretManifest
	if err := protocol.DecodeSecretJSON([]byte(body), &manifest); err != nil {
		t.Fatal(err)
	}
	if err := manifest.Validate(); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	for name, body := range map[string]string{"local.json": local, "requirements.json": body, "task.sh": "true\n", "query.sql": "SELECT 1", "resource-patch.json": `{"data":{"setting":"new"}}`, "change.diff": "@@ -1 +1 @@\n-old\n+new\n", "LOCAL": "new\n", "PACKAGE": "\x00artifact"} {
		if err = os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	hash := strings.Repeat("a", 64)
	values := map[string]string{"HOST": "host_a", "H1,H2": "host_a,host_b", "UNIT": "demo.service", "JOB_ID": "job_a", "NUMBER": "1", "TERMINAL_ID": "term_a", "CURSOR": "0", "HASH": hash, "REQUEST_ID": "sreq_example"}
	token := regexp.MustCompile(`'[^']*'|[^\s']+`)
	var requested, checked, recovered, localRequest, localLookup, sudo bool
	applied := make(map[protocol.SecretTarget]string)
	for line := range strings.SplitSeq(string(source), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "wingsh ") {
			continue
		}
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
				case "pending.list":
					return protocol.Page[protocol.PendingItem]{Items: []protocol.PendingItem{{Kind: "job", ID: "job_a", HostID: "host_a", State: "running"}}}, nil
				case "connections.list":
					host := decodeParams[protocol.ListParams](t, r).HostID
					return protocol.Page[protocol.Connection]{Items: []protocol.Connection{{ID: strings.Replace(host, "host_", "conn_", 1), HostID: host, State: "ready"}}}, nil
				case "secrets.request", "secrets.list":
					p := decodeParams[protocol.SecretParams](t, r)
					status := protocol.SecretStatus{HostID: p.HostID, Environment: p.Environment, Items: []protocol.SecretInfo{}}
					if r.Method == "secrets.request" {
						status.RequestID, status.State = values["REQUEST_ID"], "pending"
					} else if p.RequestID != "" || p.IdempotencyKey != "" {
						status.RequestID, status.State = values["REQUEST_ID"], "ready"
						if p.HostID == "" {
							status.State = "configured"
						}
					}
					return status, nil
				case "secrets.apply":
					job.State = "pending_approval"
					return job, nil
				case "jobs.start":
					p := decodeParams[protocol.StartParams](t, r)
					if p.Mode == "sudo" {
						sudo = p.SudoSecret == "OPS_SUDO_PASSWORD" && p.SudoEnvironment == "production" && p.Sudo != nil && slices.Equal(p.Sudo.Argv, []string{"/usr/bin/systemctl", "restart", "nginx"}) && p.ConnectionID == "conn_a" && p.Script == ""
					}
					if p.ConnectionID == "conn_b" {
						job.ID, job.HostID = "job_b", "host_b"
					}
					return job, nil
				case "jobs.status", "jobs.cancel", "file.change.create", "file.rollback", "file.upload.commit":
					return job, nil
				case "file.privileged":
					p := decodeParams[protocol.FileParams](t, r)
					if p.SudoSecret != "OPS_SUDO_PASSWORD" || p.SudoEnvironment != "production" || p.RunAs != "root" || p.Action == "patch" && p.ExpectedSHA256 != hash {
						t.Fatal("incorrect privileged file scope", p)
					}
					return job, nil
				case "k8s.read":
					q := decodeParams[protocol.KubeQuery](t, r)
					return protocol.KubeResult{ClusterID: q.ClusterID, Namespace: q.Namespace, Resource: q.Resource, Items: []protocol.KubeResource{{Name: q.Name}}}, nil
				case "k8s.mutate":
					p := decodeParams[protocol.KubeMutationRequest](t, r)
					return protocol.KubeMutation{ID: "mutation-test", Query: p.Query, State: "written", Readback: "matched_version"}, nil
				case "k8s.mutation_receipt":
					return protocol.KubeMutation{ID: "mutation-test", Query: protocol.KubeQuery{WorkspaceID: "ws_fixture"}, State: "written"}, nil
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
			t.Setenv("CODEX_THREAD_ID", "skill-test-thread")
			out, _ := invoke(t, dir, "", 0, args...)
			for _, req := range f.requests {
				if req.Caller != "codex" {
					t.Fatalf("%s: missing automatic Codex label", req.Method)
				}
				if !strings.HasPrefix(req.Method, "secrets.") {
					continue
				}
				p := decodeParams[protocol.SecretParams](t, req)
				if p.HostID == "" {
					if p.Environment != "production" || p.Validate(req.Method) != nil || slices.Contains(args, "host_a") {
						t.Fatal("invalid local scope")
					}
					if req.Method == "secrets.request" {
						localRequest = len(p.Items) == 1 && p.Items[0].Key == "OPS_SUDO_PASSWORD" && p.Items[0].Type == "password"
					}
					if req.Method == "secrets.list" && p.RequestID != "" {
						localLookup = localRequest && p.RequestID == values["REQUEST_ID"]
					}
					continue
				}
				if p.HostID != "host_a" || p.Environment != manifest.Environment || p.Validate(req.Method) != nil {
					t.Fatal("invalid or inconsistent secret scope")
				}
				switch req.Method {
				case "secrets.request":
					requested = slices.Equal(p.Items, manifest.Items)
				case "secrets.list":
					if p.RequestID != "" {
						checked = requested && p.RequestID == values["REQUEST_ID"]
					} else if p.IdempotencyKey != "" {
						recovered = requested && p.IdempotencyKey == "REQUEST_KEY" && slices.Equal(p.Items, manifest.Items)
					}
				case "secrets.apply":
					if !checked || p.ConnectionID != "conn_a" {
						t.Fatal("missing exact request lookup or wrong host connection")
					}
					if p.From != "" {
						applied[protocol.SecretTarget{Kind: "file", Path: p.Path}] = p.From
					}
					for field, key := range p.Fields {
						applied[protocol.SecretTarget{Kind: "env", Path: p.Path, Field: field}] = key
					}
				}
			}
			if args[0] == "describe" {
				var spec struct{ Commands []commandSpec }
				if len(f.requests) != 0 || json.Unmarshal([]byte(out), &spec) != nil || len(spec.Commands) == 0 {
					t.Fatal("expected offline contract", out)
				}
				return
			}
			if len(f.requests) == 0 || !json.Valid([]byte(out)) {
				t.Fatal("expected one IPC-backed JSON value", out)
			}
			if args[0] == "term" && strings.Contains(out, `"input_lease"`) {
				t.Fatal("terminal credential exposed to agent")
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
				case args[0] == "secrets" && args[1] != "apply":
					key = "items"
				case args[0] == "jobs" || args[0] == "pending":
					key = "items"
				case args[0] == "term":
					key = "screen"
				case args[0] == "k8s" && args[1] == "get":
					key = "items"
				case args[0] == "k8s":
					key = "id"
				case slices.Contains(args, "--out"):
					key = "remote_sha256"
				case args[0] == "file" && args[1] == "get" && !slices.Contains(args, "--sudo-secret"):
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
	if !recovered || !localLookup || !sudo {
		t.Fatal("missing secret lookup, recovery or sudo example")
	}
	if len(applied) != len(manifest.Items) {
		t.Fatalf("example applies %d targets but requests %d", len(applied), len(manifest.Items))
	}
	for _, item := range manifest.Items {
		if applied[item.Target] != item.Key {
			t.Errorf("application does not match the requested target for %s", item.Key)
		}
	}
}
