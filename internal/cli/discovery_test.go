package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode"

	"wingsh/internal/protocol"
)

func TestAIDescribeOffline(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	t.Setenv("WINGSH_SESSION", "")
	for _, query := range []string{"", "secrets", "run", "term", "file", "job"} {
		args := append([]string{"describe", "--json"}, strings.Fields(query)...)
		raw, _ := invoke(t, dir, "", 0, args...)
		var doc struct {
			Commands     []commandSpec
			Capabilities []string `json:"cli_capabilities"`
		}
		if err := json.Unmarshal([]byte(raw), &doc); err != nil || len(doc.Commands) == 0 || !slices.Contains(doc.Capabilities, protocol.PendingCapability) || strings.Contains(raw, "input-lease") {
			t.Fatal(raw)
		}
		if query == "secrets" && len(doc.Commands) != 3 {
			t.Fatal(raw)
		}
		for _, spec := range doc.Commands {
			fs := flag.NewFlagSet(spec.Name, flag.ContinueOnError)
			if new(cli).registerCommand(fs, spec.Name) == nil || spec.Name == "term use" || spec.Approval == "" || query != "" && spec.Result == nil {
				t.Fatal(spec)
			}
			if query == "" {
				raw, _ := invoke(t, dir, "", 0, append([]string{"describe", "--json"}, strings.Fields(spec.Name)...)...)
				var detail struct{ Commands []commandSpec }
				if json.Unmarshal([]byte(raw), &detail) != nil || len(detail.Commands) != 1 || detail.Commands[0].Result == nil {
					t.Fatal(raw)
				}
				spec = detail.Commands[0]
			}
			checkFlag := func(name string) {
				if fs.Lookup(strings.TrimPrefix(name, "--")) == nil {
					t.Errorf("%s references missing %s", spec.Name, name)
				}
			}
			for name, others := range spec.Requires {
				checkFlag(name)
				for _, other := range others {
					checkFlag(other)
				}
			}
			for _, group := range spec.Exclusive {
				for _, name := range group {
					checkFlag(name)
				}
			}
			fs.VisitAll(func(v *flag.Flag) {
				if v.Name == "input-lease" {
					return
				}
				i := slices.IndexFunc(spec.Flags, func(x flagSpec) bool { return x.Name == "--"+v.Name })
				_, repeats := v.Value.(repeatableFlag)
				if i < 0 || spec.Flags[i].Repeatable != repeats || spec.Flags[i].Type == "" {
					t.Fatalf("%s: invalid flag %s", spec.Name, v.Name)
				}
			})
		}
	}
	out, _ := invoke(t, dir, "", 2, "describe", "term", "unknown", "--json")
	if !strings.Contains(out, "INVALID_ARGUMENT") || len(f.requests) != 0 {
		t.Fatal(out, f.requests)
	}
}

func TestPendingRecovery(t *testing.T) {
	page := protocol.Page[protocol.PendingItem]{Items: []protocol.PendingItem{
		{Kind: "job", ID: "job1", HostID: "host_a", State: "unknown"},
		{Kind: "job", ID: "job2", HostID: "host_b", State: "pending_approval"},
		{Kind: "secret_request", ID: "req1", Environment: "prod", State: "pending"},
		{Kind: "terminal", ID: "term1", HostID: "host_a", State: "ready"},
	}, NextPageToken: "next"}
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "pending.list" {
			return page, nil
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 0, "pending", "--page-token", "prev", "--limit", "4", "--json")
	p := decodeParams[protocol.ListParams](t, f.requests[len(f.requests)-1])
	var rows protocol.Page[pendingRow]
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows.Items) != 4 || rows.NextPageToken != "next" || p.Limit != 4 || p.PageToken != "prev" || p.WorkspaceID != "ws_fixture" {
		t.Fatal(out, p)
	}
	for i, next := range []string{"verify_remote", "query_job", "query_secret_request", "check_terminal"} {
		r := rows.Items[i].Recovery
		if r.Next != next || r.Admission != "accepted" || i == 0 && r.Manual || i == 1 && r.WaitFor != "job_approval" || i == 2 && r.RequestID != "req1" {
			t.Fatal(r)
		}
	}
}
func TestPendingRejectsOutOfScope(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "pending.list" {
			return protocol.Page[protocol.PendingItem]{Items: []protocol.PendingItem{{Kind: "job", HostID: "other", ID: "hidden", State: "running"}}}, nil
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 5, "pending", "--json")
	if strings.Contains(out, "hidden") || !strings.Contains(out, `"admission":"unknown"`) {
		t.Fatal(out)
	}
}

func TestSecretWaitOneSubmission(t *testing.T) {
	const manifest = `{"environment":"prod","items":[{"key":"TOKEN","type":"token","purpose":"test"}]}`
	for _, tc := range []struct {
		decision string
		code     int
	}{
		{"configured", 0}, {"rejected", 0}, {"timeout", 124}, {"mismatch", 5}, {"unavailable", 4},
	} {
		t.Run(tc.decision, func(t *testing.T) {
			dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				s := protocol.SecretStatus{Environment: "prod", RequestID: "sreq_one", State: "pending", Items: []protocol.SecretInfo{}}
				switch r.Method {
				case "secrets.request":
					return s, nil
				case "secrets.list":
					switch tc.decision {
					case "mismatch":
						s.RequestID = "sreq_wrong"
						s.State = "configured"
					case "unavailable":
						return nil, protocol.Fail("CONNECTION_UNAVAILABLE", "offline")
					default:
						s.State = tc.decision
					}
					return s, nil
				}
				return defaultRPC(r)
			})
			timeout := "5s"
			if tc.code == 124 {
				timeout = "5ms"
			}
			out, meta := invoke(t, dir, manifest, tc.code, "secrets", "request", "--file", "-", "--wait", "--timeout", timeout, "--json")
			var got struct {
				protocol.SecretStatus
				Recovery *recoveryInfo
				TimedOut bool `json:"wait_timed_out"`
			}
			if json.Unmarshal([]byte(out), &got) != nil || got.RequestID != "sreq_one" || !strings.Contains(meta, "wait_for=secret_review") || strings.Contains(out, "sreq_wrong") {
				t.Fatal(out, meta)
			}
			if tc.code == 0 {
				if got.State != tc.decision || got.Recovery != nil {
					t.Fatal(out)
				}
			} else if got.Recovery == nil || got.Recovery.RequestID != "sreq_one" || got.Recovery.Admission != "accepted" || got.TimedOut != (tc.code == 124) || tc.code == 124 && got.State != "pending" {
				t.Fatal(out)
			}
			submissions, reads := 0, 0
			for _, r := range f.requests {
				switch r.Method {
				case "workspaces.resolve":
				case "secrets.request":
					submissions++
				case "secrets.list":
					reads++
					q := decodeParams[protocol.SecretParams](t, r)
					if !reflect.DeepEqual(q, protocol.SecretParams{Environment: "prod", RequestID: "sreq_one"}) {
						t.Fatal(q)
					}
				default:
					t.Fatal(r.Method)
				}
			}
			if submissions != 1 || tc.code == 124 && reads != 0 || tc.code != 124 && reads != 1 {
				t.Fatal(submissions, reads)
			}
		})
	}
}

func TestSecretWaitValidation(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	for _, args := range [][]string{{"--wait"}, {"--timeout", "1s"}, {"--request-id", "sreq_one", "--wait", "--timeout", "121s"}} {
		invoke(t, dir, "", 2, append([]string{"secrets", "list", "--environment", "prod", "--json"}, args...)...)
	}
	if len(f.requests) != 0 {
		t.Fatal(f.requests)
	}
}

func TestAIJobEvidenceCompatibility(t *testing.T) {
	var buf bytes.Buffer
	c := cli{json: true, out: &buf}
	j := protocol.Job{ID: "job_a", State: "succeeded"}
	if err := c.emitJobReceipt(j, nil); err != nil || strings.Contains(buf.String(), `"evidence"`) {
		t.Fatal(err, buf.String())
	}
	j.FileEvidence = &protocol.FileEvidence{State: "applied", ChangeID: "change"}
	j.ExecEvidence = &protocol.ExecEvidence{Supervisor: "test"}
	for _, sync := range []bool{false, true} {
		buf.Reset()
		var err error
		if sync {
			err = c.emit(jobResult{Job: j}, nil)
		} else {
			err = c.emitJobReceipt(j, nil)
		}
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(buf.Bytes(), &fields) != nil {
			t.Fatal(err, buf.String())
		}
		var ev map[string]json.RawMessage
		if json.Unmarshal(fields["evidence"], &ev) != nil {
			t.Fatal(buf.String())
		}
		if sync && json.Unmarshal(fields["job"], &fields) != nil {
			t.Fatal(buf.String())
		}
		for _, k := range []string{"file", "exec"} {
			if ev[k] == nil || !bytes.Equal(ev[k], fields[k+"_evidence"]) {
				t.Fatal(buf.String())
			}
		}
	}
}

func TestAgentEnglishHelpAndContract(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	t.Setenv("WINGSH_SESSION", "")
	english := func(out string) {
		t.Helper()
		if out == "" || strings.ContainsFunc(out, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			t.Fatalf("unexpected CLI text: %s", out)
		}
	}
	root, _ := invoke(t, dir, "", 0, "--help")
	english(root)
	for _, spec := range commandSpecs() {
		if !strings.Contains(root, "  "+spec.Usage+"\n") {
			t.Fatalf("missing help for %s", spec.Name)
		}
		args := strings.Fields(spec.Name)
		detail, _ := invoke(t, dir, "", 0, append([]string{"describe", "--json"}, args...)...)
		english(detail)
		if spec.Name != "help" {
			scoped, _ := invoke(t, dir, "", 0, append(args, "--help", "--json")...)
			if scoped != detail {
				t.Fatalf("%s help differs from describe", spec.Name)
			}
		}
	}
	for _, args := range [][]string{{"run", "--bad-option"}, {"describe", "missing"}, {"secrets", "request", "--file", "-"}, {"inspect", "HOST", "bad-kind"}} {
		out, _ := invoke(t, dir, "{}", 2, append([]string{"--json", "--session", "test"}, args...)...)
		english(out)
	}
	if len(f.requests) != 0 {
		t.Fatal("help or validation contacted Desktop")
	}
}

func TestAgentKeepsPayloadLanguage(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "jobs.list" {
			e := protocol.Fail("FILE_CONFLICT", "文件已被修改")
			e.Details["path"] = "/tmp/示例"
			return protocol.Page[protocol.Job]{Items: []protocol.Job{{ID: "job_a", HostID: "host_a", Name: "中文名称", State: "failed", Error: e}}}, nil
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 0, "jobs", "--json")
	if !strings.Contains(out, "File conflict") || !strings.Contains(out, "FILE_CONFLICT") || !strings.Contains(out, "中文名称") || !strings.Contains(out, "/tmp/示例") || strings.Contains(out, "文件已被修改") {
		t.Fatal(out)
	}
}

func TestRemoteExitNonzeroReceipt(t *testing.T) {
	// 124 is also the CLI wait timeout. A completed job must be
	// distinguishable without parsing stderr or relying on the process code.
	code := 124
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.status", "jobs.wait":
			return protocol.Job{ID: "job_exit", HostID: "host_a", State: "failed", RemoteExitCode: &code, TerminationReason: "natural", Error: protocol.Fail("REMOTE_EXIT_NONZERO", "Remote command exited with status 124")}, nil
		case "jobs.output":
			return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: 1, Stream: "stderr", Text: "预期失败"}}, LastSeq: 1, NextAfter: 1}, nil
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", code, "job", "job_exit", "--wait", "--json")
	var result jobResult
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	j := result.Job
	if j.State != "failed" || j.WaitTimedOut || j.RemoteExitCode == nil || *j.RemoteExitCode != code || j.Error == nil || j.Error.Code != "REMOTE_EXIT_NONZERO" || result.Recovery != nil || result.OutputError != nil || !strings.Contains(out, "预期失败") {
		t.Fatal(out)
	}
}

func TestKubeListContinuationAndReceipt(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "k8s.read":
			return protocol.KubeResult{ClusterID: "cluster", Namespace: "shop", Resource: "pods", Items: []protocol.KubeResource{}, Truncated: true, NextPageToken: "third"}, nil
		case "k8s.receipt":
			return protocol.KubeScale{ID: "r1", State: "written", Readback: "replaced"}, nil
		}
		return defaultRPC(r)
	})
	raw, _ := invoke(t, dir, "", 0, "k8s", "list", "cluster", "shop", "pods", "--page-token", "second", "--json")
	q := decodeParams[protocol.KubeQuery](t, f.requests[len(f.requests)-1])
	if q.PageToken != "second" || !strings.Contains(raw, "third") {
		t.Fatal(raw, q)
	}
	raw, _ = invoke(t, dir, "", 0, "k8s", "receipt", "r1", "--json")
	if !strings.Contains(raw, `"readback":"replaced"`) {
		t.Fatal(raw)
	}
}

func TestKubeInputRecovery(t *testing.T) {
	for _, tc := range []struct {
		code   string
		exit   int
		manual bool
	}{{"KUBE_UNAVAILABLE", 70, false}, {"CONNECTION_UNAVAILABLE", 4, false}, {"", 5, true}} {
		t.Run(tc.code, func(t *testing.T) {
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				if r.Method == "k8s.stream" {
					if tc.code == "" {
						return protocol.KubeStream{ID: "wrong"}, nil
					}
					return nil, protocol.Fail(tc.code, "unavailable")
				}
				return defaultRPC(r)
			})
			raw, _ := invoke(t, dir, "sensitive-command", tc.exit, "k8s", "input", "stream1", "1", "--json")
			var v struct{ Recovery recoveryInfo }
			if err := json.Unmarshal([]byte(raw), &v); err != nil {
				t.Fatal(err)
			}
			r := v.Recovery
			if r.Stage != "k8s.input" || r.Admission != "unknown" || r.Manual != tc.manual || r.Next != "check_terminal" || r.TerminalID != "stream1" || strings.Contains(raw, "sensitive-command") || !strings.Contains(r.hint(), "do not replay") {
				t.Fatal(raw)
			}
			raw, _ = invoke(t, dir, "", tc.exit, "k8s", "poll", "stream1", "--json")
			if !strings.Contains(raw, "k8s.poll") || strings.Contains(raw, "check_terminal") {
				t.Fatal(raw)
			}
		})
	}
}
