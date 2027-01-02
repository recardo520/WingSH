package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"wingsh/internal/buildinfo"
	"wingsh/internal/protocol"
)

func TestAIInspectRoundTripsAndContinuation(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "hosts.list":
			return protocol.Page[protocol.Host]{Items: []protocol.Host{{ID: "host_a", Name: "web"}, {ID: "host_b", Name: "db"}}}, nil
		case "connections.list":
			host := decodeParams[protocol.ListParams](t, r).HostID
			return protocol.Page[protocol.Connection]{Items: []protocol.Connection{{ID: host + "-conn", HostID: host, State: "ready"}}}, nil
		case "jobs.start":
			p := decodeParams[protocol.StartParams](t, r)
			return protocol.Job{ID: p.ConnectionID + "-job", State: "succeeded", Redacted: true}, nil
		case "jobs.output":
			p := decodeParams[protocol.ListParams](t, r)
			return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: 1, Text: "diagnostic\n"}}, NextAfter: 1, LastSeq: 1, Redacted: true, ModelPartial: strings.HasPrefix(p.ID, "host_b")}, nil
		}
		return defaultRPC(r)
	})
	out, meta := invoke(t, dir, "", 0, "inspect", "--hosts", "web,db", "disk", "--json")
	counts := map[string]int{}
	for _, r := range f.requests {
		counts[r.Method]++
	}
	t.Logf("CLI=1 RPC=%d %v stdout=%d stderr=%d bytes", len(f.requests), counts, len(out), len(meta))
	if len(f.requests) > 8 || counts["hosts.list"] != 1 || counts["jobs.list"] != 0 || counts["jobs.start"] != 2 {
		t.Error("redundant discovery or duplicate submission")
	}
	var rows []struct {
		Output  string `json:"output"`
		Partial bool   `json:"model_partial"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 2 || rows[0].Partial || !rows[1].Partial || rows[0].Output != "diagnostic\n" || rows[1].Output != "diagnostic\n" {
		t.Error("lost partial coverage or context", err)
	}
}

func TestAIWaitFailurePreservesReceipt(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.start":
			return protocol.Job{ID: "accepted", State: "running"}, nil
		case "jobs.wait":
			return nil, protocol.Fail("CONNECTION_UNAVAILABLE", "disconnected")
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 4, "run", "host_a", "true", "--json")
	if !strings.Contains(out, `"job_id":"accepted"`) || !strings.Contains(out, `"admission":"accepted"`) || !strings.Contains(out, `"next_action":"query_job"`) {
		t.Fatal("lost receipt", out)
	}
	for _, r := range f.requests {
		if r.Method == "jobs.cancel" {
			t.Fatal("wait failure cancelled work")
		}
	}
}

func TestAIInspectOutputFailureKeepsCursor(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.start":
			return protocol.Job{ID: "accepted", State: "succeeded"}, nil
		case "jobs.output":
			if decodeParams[protocol.ListParams](t, r).After == 0 {
				return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: 1, Text: "first"}}, NextAfter: 1, LastSeq: 2, HasMore: true}, nil
			}
			return nil, protocol.Fail("RESOURCE_BUSY", "read busy")
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 10, "inspect", "host_a", "disk", "--json")
	for _, field := range []string{`"next_after":1`, `"has_more":true`, `"output":"first"`, `"state":"succeeded"`, `"code":"RESOURCE_BUSY"`, `"next_action":"read_output"`} {
		if !strings.Contains(out, field) {
			t.Fatal("missing continuation", field, out)
		}
	}
}

func TestAIRecoveryUsesBoundWorkspaceAndEnvironmentHost(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "hosts.list":
			return protocol.Page[protocol.Host]{Items: []protocol.Host{{ID: "host_b", Name: "second"}}}, nil
		case "jobs.list":
			return protocol.Page[protocol.Job]{Items: []protocol.Job{{ID: "old", ConnectionID: "other", HostID: "host_a"}}}, nil
		}
		return defaultRPC(r)
	})
	t.Setenv("WINGSH_HOST", "second")
	invoke(t, dir, "", 2, "run", "true", "--idempotency-key", "original", "--json")
	if f.requests[0].Method != "workspaces.resolve" {
		t.Fatal("lookup before workspace resolution")
	}
	for _, req := range f.requests {
		switch req.Method {
		case "jobs.list":
			p := decodeParams[protocol.ListParams](t, req)
			if p.WorkspaceID != f.workspace.ID || p.HostID != "host_b" {
				t.Fatal("unscoped lookup")
			}
		case "jobs.start", "connections.ensure":
			t.Fatal("mismatched target was submitted")
		}
	}
}

func TestAIUncertainReceiptDoesNotReplay(t *testing.T) {
	for _, mode := range []string{"unknown", "empty", "mismatch"} {
		t.Run(mode, func(t *testing.T) {
			starts := 0
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "jobs.start":
					starts++
					switch mode {
					case "unknown":
						return nil, protocol.Fail("SUBMISSION_UNKNOWN", "response lost")
					case "empty":
						return nil, nil
					default:
						return protocol.Job{ID: "accepted", State: "running"}, nil
					}
				case "jobs.wait":
					return protocol.Job{ID: "unrelated", State: "succeeded"}, nil
				}
				return defaultRPC(r)
			})
			code := 5
			if mode == "unknown" {
				code = 7
			}
			out, meta := invoke(t, dir, "", code, "run", "host_a", "echo private-script", "--idempotency-key", "original", "--json")
			var result struct {
				Recovery recoveryInfo `json:"recovery"`
			}
			if err := json.Unmarshal([]byte(out), &result); err != nil || starts != 1 || strings.Contains(out+meta, "private-script") || strings.Contains(out, "unrelated") {
				t.Fatal("unsafe recovery", err)
			}
			r := result.Recovery
			if mode == "mismatch" {
				if r.JobID != "accepted" || r.Next != "query_job" {
					t.Fatal(r)
				}
			} else if r.Key != "original" || r.Next != "lookup_key" || r.Admission != "unknown" {
				t.Fatal(r)
			}
		})
	}
}

func TestAIRevokeDuringOutputDropsBufferedJSON(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.status":
			return protocol.Job{ID: "job", HostID: "host_a", State: "succeeded", Cwd: "old metadata"}, nil
		case "jobs.output":
			if decodeParams[protocol.ListParams](t, r).After == 3 {
				return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: 4, Text: "old projection"}}, NextAfter: 4, LastSeq: 5, HasMore: true}, nil
			}
			return nil, protocol.Fail("WORKSPACE_AUTHORIZATION_REQUIRED", "revoked")
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 3, "job", "job", "--after", "3", "--wait", "--json")
	if strings.Contains(out, "old metadata") || strings.Contains(out, "old projection") || !strings.Contains(out, `"next_after":3`) || !strings.Contains(out, `"manual_required":true`) {
		t.Fatal("released buffered projection or skipped client output")
	}
}

func TestAIOutputProtectionChangeRejectsEarlierProjection(t *testing.T) {
	for _, firstProtected := range []bool{true, false} {
		dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
			switch r.Method {
			case "jobs.status":
				return protocol.Job{ID: "job", HostID: "host_a", State: "succeeded", Cwd: "old metadata"}, nil
			case "jobs.output":
				seq := decodeParams[protocol.ListParams](t, r).After + 1
				return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: seq, Text: "projection"}}, Redacted: firstProtected || seq > 1, LastSeq: 2, NextAfter: seq, HasMore: seq < 2}, nil
			}
			return defaultRPC(r)
		})
		out, _ := invoke(t, dir, "", 70, "job", "job", "--wait", "--json")
		var response jobResult
		if err := json.Unmarshal([]byte(out), &response); err != nil || response.Job.Cwd != "" || response.Output != nil || response.OutputError == nil || response.OutputError.Code != "REDACTION_CONFIG_CHANGED" || response.Recovery == nil || response.Recovery.After == nil || *response.Recovery.After != 0 {
			t.Fatal("mixed old and protected projections", out, err)
		}
	}
}

func TestAIRunByIDBudget(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.start":
			return protocol.Job{ID: "job_a", HostID: "host_a", State: "succeeded"}, nil
		case "jobs.output":
			return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: 1, Text: "<ready> & running\n"}}, LastSeq: 1, NextAfter: 1}, nil
		}
		return defaultRPC(r)
	})
	out, meta := invoke(t, dir, "", 0, "run", "host_a", "true", "--json")
	t.Logf("RPC=%d stdout=%d stderr=%d bytes", len(f.requests), len(out), len(meta))
	if len(f.requests) > 4 || strings.Contains(out, `\u003c`) {
		t.Error("redundant discovery or HTML escaping")
	}
	var result jobResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Job.ID != "job_a" || result.Output == nil || len(result.Output.Events) != 1 || result.Output.Events[0].Text != "<ready> & running\n" {
		t.Fatal(out)
	}
}

func TestAIInvalidRequestsDoNotReachDesktop(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	for _, args := range [][]string{
		{"file", "get", "host_a", "/x", "--binary"}, {"file", "get", "host_a", "/x", "--file=private-value"},
		{"file", "get", "host_a", "/x", "--idempotency-key", "K"}, {"file", "put", "host_a", "/x", "--file", "-", "--out", "local"},
		{"file", "patch", "host_a", "/x", "--file", "-", "--mode", "0600"}, {"file", "rollback", "host_a", "change", "--file", "-"},
		{"file", "put", "host_a", "relative", "--file", "-"}, {"file", "get", "host_a", "/x", "--if-sha256", "bad"},
		{"run", "host_a", "true", "--connection", ""}, {"run", "host_a", "true", "--connection", "one", "--connection", "two"},
		{"run", "host_a", "true", "--idempotency-key", "K\nK"}, {"run", "host_a", "true", "--idempotency-key", ""},
		{"run", "host_a", "true", "--async", "--wait-timeout", "1s"}, {"run", "host_a", "x\x00y"},
		{"run", "host_a", "true", "--cwd", "relative"}, {"run", "host_a", "--stdin", "--env-file", "-"},
		{"term", "attach", "--id", "term_a", "host_a#1"}, {"term", "send", "--line", "one", "--text", "two"},
		{"term", "screen", "--idle", "1s"}, {"connect", "host_a", "--no-wait", "--timeout", "1s"},
		{"inspect", "--hosts", "host_a,", "disk"}, {"inspect", "host_a", "disk", "--parallel", "3"},
		{"report", "export", "--jobs", strings.Repeat("j,", 20) + "j"}, {"report", "export", "--jobs", "j,,j"},
	} {
		out, meta := invoke(t, dir, "", 2, append(args, "--json")...)
		if !json.Valid([]byte(out)) || !strings.Contains(out, `"admission":"not_submitted"`) || strings.Contains(out+meta, "private-value") || len(f.requests) != 0 {
			t.Fatalf("%v: %s %s requests=%d", args, out, meta, len(f.requests))
		}
	}
}

func TestAILocalIntrospectionWithoutSession(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "absent")
	for _, args := range [][]string{{"version", "--json"}, {"help"}, {"file", "--help"}, {"term", "--help"}, {"run", "--help"}} {
		out, _ := invoke(t, missing, "", 0, append([]string{"--session", "isolated"}, args...)...)
		if out == "" || args[0] == "version" && !json.Valid([]byte(out)) {
			t.Fatal(out)
		}
		if _, err := os.Stat(missing); !os.IsNotExist(err) {
			t.Fatalf("%v touched session directory: %v", args, err)
		}
	}
}

func TestAIExplicitTargetsAreNotSubstituted(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "connections.status":
			switch decodeParams[protocol.ListParams](t, r).ID {
			case "conn_missing":
				return nil, protocol.Fail("NOT_FOUND", "gone")
			case "conn_pending":
				return protocol.Connection{ID: "conn_pending", HostID: "host_a", State: "connecting"}, nil
			}
		case "connections.wait":
			return protocol.Connection{ID: decodeParams[protocol.ListParams](t, r).ID, HostID: "host_a", State: "ready"}, nil
		case "connections.list":
			return protocol.Page[protocol.Connection]{Items: []protocol.Connection{{ID: "wrong", HostID: "host_b", State: "ready"}}}, nil
		case "terminals.attach":
			return protocol.TerminalAttachResult{Terminal: &protocol.TerminalView{ID: "other", HostID: "host_a"}}, nil
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 0, "connect", "host_a", "--connection", "conn_pending", "--json")
	if !strings.Contains(out, "conn_pending") {
		t.Fatal(out)
	}
	invoke(t, dir, "", 6, "disconnect", "conn_missing", "--json")
	invoke(t, dir, "", 5, "run", "host_a", "true", "--connection", "conn_wrong", "--json")
	invoke(t, dir, "", 5, "run", "host_a", "true", "--json")
	invoke(t, dir, "", 5, "term", "attach", "--id", "requested", "--json")
	for _, r := range f.requests {
		switch r.Method {
		case "connections.ensure", "connections.close", "hosts.list", "jobs.start", "terminals.read":
			t.Fatal("target substituted", r.Method)
		}
	}
}

func TestAIAsyncReceiptsAndOutputCursor(t *testing.T) {
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		j := protocol.Job{ID: "j", HostID: "host_a", State: "pending_approval"}
		switch r.Method {
		case "jobs.start", "file.change.create":
			return j, nil
		case "jobs.status":
			j.State = "succeeded"
			return j, nil
		case "jobs.cancel":
			j.State = "cancel_requested"
			return j, nil
		case "jobs.output":
			after := decodeParams[protocol.ListParams](t, r).After
			return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: after + 1, Text: "page"}}, LastSeq: 6, NextAfter: after + 1, HasMore: after+1 < 6}, nil
		}
		return defaultRPC(r)
	})
	for _, tc := range []struct {
		stage string
		args  []string
	}{
		{"jobs.start", []string{"run", "host_a", "true", "--async"}}, {"jobs.start", []string{"inspect", "host_a", "disk", "--async"}},
		{"file.change.create", []string{"file", "put", "host_a", "/x", "--file", "-"}}, {"jobs.cancel", []string{"job", "j", "--cancel"}},
	} {
		out, _ := invoke(t, dir, "content", 0, append(tc.args, "--json")...)
		var row struct {
			ID       string       `json:"job_id"`
			Recovery recoveryInfo `json:"recovery"`
		}
		raw := json.RawMessage(out)
		if tc.args[0] == "inspect" {
			var rows []json.RawMessage
			if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 {
				t.Fatal(out)
			}
			raw = rows[0]
		}
		if err := json.Unmarshal(raw, &row); err != nil || row.ID != "j" || row.Recovery.Admission != "accepted" || row.Recovery.Stage != tc.stage || row.Recovery.Next != "query_job" || row.Recovery.Manual != (tc.stage != "jobs.cancel") || (row.Recovery.WaitFor == "job_approval") != (tc.stage != "jobs.cancel") {
			t.Fatal(out)
		}
	}
	for _, r := range f.requests {
		if r.Method == "jobs.wait" || r.Method == "jobs.output" {
			t.Fatal("async submission waited", r.Method)
		}
	}
	out, _ := invoke(t, dir, "", 0, "job", "j", "--after", "4", "--json")
	var result jobResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Output == nil || result.Output.NextAfter != 5 || result.Recovery == nil || result.Recovery.Next != "read_output" || result.Recovery.After == nil || *result.Recovery.After != 5 {
		t.Fatal(out)
	}
}

func TestAITerminalReceiptAndExplicitLease(t *testing.T) {
	term := protocol.TerminalView{ID: "term_a", HostID: "host_a", State: "ready", InputOwner: "ai", InputLease: "active", WriteEpoch: 2}
	dir, f := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "terminals.session":
			return term, nil
		case "terminals.read":
			return protocol.TerminalRead{Terminal: term, Screen: &protocol.TerminalScreen{Lines: []string{"protected"}, ANSI: "unfiltered"}, WaitTimedOut: true, Redacted: true}, nil
		case "terminals.write":
			return protocol.TerminalWriteResult{Status: "written", AcceptedBytes: 2, WrittenBytes: 2}, nil
		}
		return defaultRPC(r)
	})
	c := &cli{dir: dir, session: "default"}
	if err := c.saveSession(sessionContext{Host: term.HostID, Terminal: term.ID, InputLease: term.InputLease, WriteEpoch: term.WriteEpoch}); err != nil {
		t.Fatal(err)
	}
	invoke(t, dir, "", 3, "term", "send", "--input-lease", "stale", "--text", "no", "--json")
	out, _ := invoke(t, dir, "", 124, "term", "send", "--text", "ok", "--ansi", "--json")
	var result struct {
		protocol.TerminalRead
		Recovery recoveryInfo `json:"recovery"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Input == nil || result.Input.WrittenBytes != 2 || result.Screen == nil || result.Recovery.Next != "read_screen" || strings.Contains(out, "unfiltered") {
		t.Fatal(out)
	}
	writes := 0
	for _, r := range f.requests {
		if r.Method == "terminals.write" {
			writes++
			if string(decodeParams[protocol.TerminalParams](t, r).Data) != "ok" {
				t.Fatal("sent input with stale lease")
			}
		}
	}
	if writes != 1 {
		t.Fatal(writes)
	}
}

func TestAIRecoveryPreservesSafetyDecisions(t *testing.T) {
	for _, tc := range []struct{ stage, id, code, admission, next string }{
		{"terminals.attach", "", "TERMINAL_ATTACH_REVOKED", "not_submitted", "check_desktop"},
		{"terminals.attach", "", "TERMINAL_ATTACH_CANCELLED", "not_submitted", "check_desktop"},
		{"terminals.attach", "", "TERMINAL_ATTACH_EXPIRED", "not_submitted", "check_desktop"},
		{"secrets.request", "", "TRUST_REQUIRED", "not_submitted", "check_desktop"},
		{"secrets.apply", "", "SECRETS_LOCKED", "not_submitted", "check_desktop"},
		{"jobs.wait", "j", "SECRETS_LOCKED", "accepted", "check_desktop"},
		{"jobs.wait", "j", "REMOTE_STATE_UNKNOWN", "accepted", "verify_remote"},
		{"jobs.start", "", "PERMISSION_DENIED", "unknown", "check_desktop"},
		{"secrets.request", "", "WORKSPACE_ACCESS_DENIED", "unknown", "check_desktop"},
	} {
		c := cli{stage: tc.stage, jobID: tc.id}
		r := c.recovery(protocol.Fail(tc.code, "blocked"))
		if r.Admission != tc.admission || r.Next != tc.next || r.JobID != tc.id || r.Manual != (tc.code != "REMOTE_STATE_UNKNOWN") || r.WaitFor != "" {
			t.Errorf("%s %s: %+v", tc.stage, tc.code, r)
		}
	}
}

func TestAIRecoveryPreservesReceiptsForAutonomousReads(t *testing.T) {
	for _, tc := range []struct {
		name, code, admission, next string
		client                      cli
		manual                      bool
	}{
		{"conflicting_job_key", "IDEMPOTENCY_CONFLICT", "unknown", "lookup_key", cli{stage: "jobs.start", operationKey: "original-key"}, false},
		{"expired_job_key", "IDEMPOTENCY_EXPIRED", "unknown", "lookup_key", cli{stage: "jobs.start", operationKey: "original-key"}, false},
		{"pending_temporary_failure", "CONNECTION_UNAVAILABLE", "unknown", "query_pending", cli{stage: "pending.list"}, false},
		{"pending_invalid_query", "INVALID_ARGUMENT", "unknown", "check_request", cli{stage: "pending.list"}, false},
		{"secret_wait_temporary_failure", "TIMEOUT", "accepted", "query_secret_request", cli{stage: "secrets.list", secretAccepted: true, secretRequestID: "original-request"}, false},
		{"secret_wait_invalid_query", "INVALID_ARGUMENT", "accepted", "check_request", cli{stage: "secrets.list", secretAccepted: true, secretRequestID: "original-request"}, false},
		{"secret_lookup_temporary_failure", "CORE_UNAVAILABLE", "unknown", "lookup_secret_request", cli{stage: "secrets.list", secretLookup: true, secretRequestID: "original-request"}, false},
		{"secret_lookup_invalid_query", "INVALID_ARGUMENT", "unknown", "check_request", cli{stage: "secrets.list", secretLookup: true, secretRequestID: "original-request"}, false},
		{"secret_wait_revoked", "PERMISSION_DENIED", "accepted", "check_desktop", cli{stage: "secrets.list", secretAccepted: true, secretRequestID: "original-request"}, true},
		{"terminal_input_temporary_failure", "CONNECTION_UNAVAILABLE", "unknown", "check_terminal", cli{stage: "k8s.input", terminalID: "original-terminal"}, false},
		{"terminal_input_revoked", "PERMISSION_DENIED", "unknown", "check_terminal", cli{stage: "k8s.input", terminalID: "original-terminal"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.client.recovery(protocol.Fail(tc.code, "operation could not be queried"))
			if r.Admission != tc.admission || r.Next != tc.next || r.Manual != tc.manual || r.Key != tc.client.operationKey || r.RequestID != tc.client.secretRequestID || r.TerminalID != tc.client.terminalID {
				t.Fatal("recovery changed the original receipt or required an unnecessary manual step", r)
			}
		})
	}
	client := cli{}
	for _, kind := range []string{"kube_scale", "kube_mutation", "kube_stream"} {
		r, err := client.pendingRecovery(protocol.PendingItem{ID: "original", Kind: kind, State: "unknown"})
		if err != nil || r.Manual || r.RequestID != "original" {
			t.Fatal("read-only cluster receipt requires manual intervention", r, err)
		}
	}
}

func TestAIUnknownOutputPreservesAccessFailures(t *testing.T) {
	for _, tc := range []struct {
		code, next string
		manual     bool
	}{
		{"CONNECTION_UNAVAILABLE", "verify_remote", false},
		{"REMOTE_STATE_UNKNOWN", "verify_remote", false},
		{"PERMISSION_DENIED", "check_desktop", true},
		{"WORKSPACE_ACCESS_DENIED", "check_desktop", true},
		{"SECRETS_LOCKED", "check_desktop", true},
		{"STORAGE_UNAVAILABLE", "check_desktop", true},
	} {
		t.Run(tc.code, func(t *testing.T) {
			r := outputRecovery(protocol.Job{ID: "original", State: "unknown"}, protocol.Fail(tc.code, "output unavailable"), 9)
			if r.Admission != "accepted" || r.JobID != "original" || r.Next != tc.next || r.Manual != tc.manual || r.After != nil {
				t.Fatal("unknown outcome replaced a real access or storage failure", r)
			}
		})
	}
}

func TestAISynchronousJobProjection(t *testing.T) {
	for _, state := range []string{"pending_approval", "running", "succeeded", "rejected", "cancelled", "unknown"} {
		t.Run(state, func(t *testing.T) {
			j := protocol.Job{ID: "original", HostID: "host_a", State: state}
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "jobs.status":
					return j, nil
				case "jobs.output":
					return protocol.OutputPage{}, nil
				}
				return defaultRPC(r)
			})
			code := jobExitCode(j)
			if state == "pending_approval" {
				code = 124
			}
			out, _ := invoke(t, dir, "", code, "job", j.ID, "--json")
			var v struct {
				ID       string       `json:"job_id"`
				State    string       `json:"state"`
				Job      protocol.Job `json:"job"`
				Recovery recoveryInfo `json:"recovery"`
			}
			if err := json.Unmarshal([]byte(out), &v); err != nil || v.ID != j.ID || v.ID != v.Job.ID || v.State != state || v.Job.State != state || (v.Recovery.WaitFor == "job_approval") != (state == "pending_approval") {
				t.Fatal(out)
			}
		})
	}
}

func TestAITerminalLeasesStayPrivate(t *testing.T) {
	v := protocol.TerminalView{ID: "term_a", HostID: "host_a", ConnectionID: "conn_a", State: "ready", InputOwner: "ai", InputLease: "private-control-lease", WriteEpoch: 2, ReadAllowed: true}
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "terminals.open", "terminals.close":
			return v, nil
		case "terminals.list":
			return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{v}}, nil
		case "terminals.read":
			return protocol.TerminalRead{Terminal: v, Screen: &protocol.TerminalScreen{}}, nil
		}
		return defaultRPC(r)
	})
	for _, args := range [][]string{
		{"open", "host_a", "--no-use"}, {"open", "host_a"}, {"ls"}, {"screen", "--id", v.ID}, {"use", v.ID, v.InputLease}, {"close", "--id", v.ID},
	} {
		out, meta := invoke(t, dir, "", 0, append([]string{"--json", "term"}, args...)...)
		if strings.Contains(out+meta, v.InputLease) || strings.Contains(out+meta, "input_lease") || !strings.Contains(out, v.ID) {
			t.Fatalf("invalid public %s receipt", args[0])
		}
		if args[0] == "open" {
			s, err := (&cli{dir: dir, session: "default"}).loadSession()
			if err != nil || len(args) == 3 && s.Terminal != "" || len(args) == 2 && s.InputLease != v.InputLease {
				t.Fatal("unexpected session after open", err)
			}
		}
	}
}

func TestAIJobLookupRecovery(t *testing.T) {
	for _, tc := range []struct {
		method, code, action string
		byKey, manual        bool
	}{
		{"jobs.status", "CONNECTION_UNAVAILABLE", "query_job", false, false},
		{"jobs.status", "NOT_FOUND", "verify_remote", false, false},
		{"jobs.status", "PERMISSION_DENIED", "check_desktop", false, true},
		{"workspaces.resolve", "WORKSPACE_ACCESS_DENIED", "check_desktop", false, true},
		{"workspaces.resolve", "CONNECTION_UNAVAILABLE", "lookup_key", true, false},
		{"jobs.list", "JOB_PURGED", "verify_remote", true, false},
		{"jobs.list", "", "verify_remote", true, false},
	} {
		t.Run(tc.method+"/"+tc.code, func(t *testing.T) {
			want := 0
			var failure *protocol.Error
			if tc.code != "" {
				failure = protocol.Fail(tc.code, "unavailable")
				want = protocol.ExitCode(protocol.Response{Error: failure})
			}
			handler := func(r protocol.Request) (any, *protocol.Error) {
				if r.Method == tc.method && failure != nil {
					return nil, failure
				}
				return defaultRPC(r)
			}
			dir, rpc := fixture(t, handler)
			if tc.method == "workspaces.resolve" {
				rpc.resolveAccess = handler
			}
			args := []string{"job", "original", "--json"}
			if tc.byKey {
				args = []string{"jobs", "--host", "host_a", "--idempotency-key", "original", "--json"}
			}
			out, _ := invoke(t, dir, "", want, args...)
			var body struct {
				ID       string       `json:"job_id"`
				Recovery recoveryInfo `json:"recovery"`
			}
			if err := json.Unmarshal([]byte(out), &body); err != nil {
				t.Fatal(err)
			}
			r := body.Recovery
			if r.Admission != "unknown" || r.Next != tc.action || r.Manual != tc.manual || r.Stage != tc.method ||
				tc.byKey && r.Key != "original" || !tc.byKey && (body.ID != "original" || r.JobID != body.ID) {
				t.Fatal(out)
			}
		})
	}
}

func TestAIUnrecoverableOutputStops(t *testing.T) {
	for _, code := range []string{"OUTPUT_NOT_RETAINED", "REDACTION_CONTEXT_LOST", "CURSOR_EXPIRED"} {
		dir, _ := fixture(t, func(req protocol.Request) (any, *protocol.Error) {
			switch req.Method {
			case "jobs.status":
				return protocol.Job{ID: "original", HostID: "host_a", State: "succeeded"}, nil
			case "jobs.output":
				e := protocol.Fail(code, "missing")
				if code == "CURSOR_EXPIRED" {
					e.Details["first_available_seq"] = 5
				}
				return nil, e
			}
			return defaultRPC(req)
		})
		out, _ := invoke(t, dir, "", 1, "job", "original", "--after", "4", "--json")
		var r jobResult
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Job.State != "succeeded" || r.OutputError == nil || r.OutputError.Code != code || r.Recovery == nil || r.Recovery.Next != "report_unavailable" || r.Recovery.After != nil {
			t.Fatal(out, err)
		}
	}
}

func TestAIInspectOutcomes(t *testing.T) {
	for _, tc := range []struct {
		mode string
		exit int
	}{
		{"failed", 17}, {"timeout", 124}, {"unknown", 1}, {"denied", 1}, {"revoked", 3},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir, _ := fixture(t, func(req protocol.Request) (any, *protocol.Error) {
				j := protocol.Job{ID: "job_a", State: "running", HostID: "host_a"}
				switch req.Method {
				case "jobs.start":
					switch tc.mode {
					case "unknown":
						return nil, protocol.Fail("SUBMISSION_UNKNOWN", "lost")
					case "denied":
						return nil, protocol.Fail("TRUST_REQUIRED", "blocked")
					default:
						return j, nil
					}
				case "jobs.wait":
					if tc.mode == "timeout" {
						j.WaitTimedOut = true
					} else {
						exit := 17
						j.State, j.RemoteExitCode, j.TerminationReason = "failed", &exit, "execution_error"
						j.Error = protocol.Fail("EXECUTION_FAILED", "remote diagnostic")
					}
					return j, nil
				case "jobs.output":
					if tc.mode == "revoked" {
						return nil, protocol.Fail("PERMISSION_DENIED", "revoked")
					}
					return protocol.OutputPage{}, nil
				}
				return defaultRPC(req)
			})
			out, _ := invoke(t, dir, "", tc.exit, "inspect", "host_a", "disk", "--json")
			var rows []inspectionOutcome
			if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 {
				t.Fatal(out, err)
			}
			r := rows[0]
			switch tc.mode {
			case "failed":
				if r.State != "failed" || r.RemoteExitCode == nil || *r.RemoteExitCode != 17 || r.TerminationReason != "execution_error" || r.ErrorCode != "EXECUTION_FAILED" || r.Error != "remote diagnostic" || r.OutputError != nil {
					t.Fatal(out)
				}
			case "timeout":
				if r.State != "running" || !r.WaitTimedOut || r.Recovery == nil || r.Recovery.Next != "query_job" {
					t.Fatal(out)
				}
			case "unknown":
				if r.State != "unknown" || r.Recovery == nil || r.Recovery.Next != "lookup_key" || r.Key == "" || r.Recovery.Key != r.Key {
					t.Fatal(out)
				}
			case "denied":
				if r.State != "not_started" || r.Recovery == nil || r.Recovery.Admission != "not_submitted" {
					t.Fatal(out)
				}
			case "revoked":
				if !r.Redacted || r.OutputError == nil || r.OutputError.Code != "PERMISSION_DENIED" || r.Error != "" || r.ErrorCode != "" || r.TerminationReason != "" {
					t.Fatal(out)
				}
			}
		})
	}
}

func TestAIBuildDiagnostics(t *testing.T) {
	original := buildinfo.ID
	t.Cleanup(func() { buildinfo.ID = original })
	buildinfo.ID = "sha256:cli"
	dir, _ := fixture(t, func(req protocol.Request) (any, *protocol.Error) {
		if req.Method == "status" {
			return map[string]any{"build_id": "sha256:desktop", "capabilities": []string{"project-secrets"}}, nil
		}
		return defaultRPC(req)
	})
	out, _ := invoke(t, dir, "", 0, "version", "--json")
	var v struct {
		buildinfo.Info
		Capabilities []string `json:"capabilities"`
	}
	if err := json.Unmarshal([]byte(out), &v); err != nil || v.Info != buildinfo.Current() || !slices.Contains(v.Capabilities, "private-terminal-leases") {
		t.Fatal(out)
	}
	if slices.Contains(v.Capabilities, "agent-recovery-v1") || !slices.Contains(v.Capabilities, "agent-recovery-v2") {
		t.Fatal("obsolete recovery capability advertised", out)
	}
	out, _ = invoke(t, dir, "", 0, "status", "--json")
	var s struct {
		Match           *bool    `json:"build_match"`
		CLI             string   `json:"cli_build_id"`
		Capabilities    []string `json:"capabilities"`
		CLICapabilities []string `json:"cli_capabilities"`
	}
	if err := json.Unmarshal([]byte(out), &s); err != nil || s.Match == nil || *s.Match || s.CLI != v.BuildID || !slices.Equal(v.Capabilities, s.CLICapabilities) || !slices.Equal(s.Capabilities, []string{"project-secrets"}) {
		t.Fatal(out)
	}
}
