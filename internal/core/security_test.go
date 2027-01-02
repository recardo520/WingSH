package core

import (
	"bytes"
	"context"
	"testing"
	"time"

	"wingsh/internal/credential"
	"wingsh/internal/protocol"
	"wingsh/internal/store"
)

func securityCore(t *testing.T) *Core {
	t.Helper()
	cipher, err := credential.Cipher(bytes.Repeat([]byte{9}, 32))
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir(), cipher)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(db, nil, nil)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); db.Close() })
	return c
}

func TestRPCRejectsDifferentProtocolVersions(t *testing.T) {
	c := securityCore(t)
	for _, version := range []string{"", "1.0", "1.1", "1.2.1", "2.0"} {
		r := c.RPC(context.Background(), protocol.Request{ProtocolVersion: version, RequestID: "version-check", Caller: "codex", Method: "jobs.start"})
		if r.OK || r.Error == nil || r.Error.Code != "PROTOCOL_MISMATCH" {
			t.Fatalf("accepted protocol %q: %+v", version, r)
		}
	}
}

func TestPolicyRevocationWithActiveConnection(t *testing.T) {
	for _, state := range []string{"pending_approval", "queued", "preparing", "running"} {
		t.Run(state, func(t *testing.T) {
			c := securityCore(t)
			in := HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "auto"}
			host, err := c.SaveHost(in)
			if err != nil {
				t.Fatal(err)
			}
			in.ID = host.ID
			job := protocol.Job{ID: "job", HostID: host.ID, ConnectionID: "conn", IdempotencyKey: "key", SubmissionDigest: "digest", State: state, CreatedAt: time.Now()}
			if _, _, err = c.db.InsertJobExecution(job, store.ExecutionRecord{}); err != nil {
				t.Fatal(err)
			}
			c.mu.Lock()
			task := &task{job: job, host: host, script: "echo should-not-run", cancel: make(chan struct{}, 1)}
			c.jobState.tasks[job.ID] = task
			c.connectionState.connections["conn"] = &liveConnection{view: protocol.Connection{ID: "conn", HostID: host.ID, State: "connecting"}, cancel: func() {}}
			c.mu.Unlock()
			in.Policy = "deny"
			if _, err = c.SaveHost(in); err != nil {
				t.Fatalf("live policy change: %v", err)
			}
			if _, err = c.Open(host.ID, false); err == nil {
				t.Fatal("revoked host still accessible")
			}
			c.mu.Lock()
			got := task.job.State
			c.mu.Unlock()
			want := "cancelled"
			if state == "preparing" || state == "running" {
				want = "cancelling"
				select {
				case <-task.cancel:
				default:
					t.Fatal("no cancellation signal")
				}
			}
			if got != want {
				t.Fatalf("state %s want %s", got, want)
			}
			in.Address = "other-host"
			if _, err = c.SaveHost(in); err == nil {
				t.Fatal("changed active connection target")
			}
		})
	}
}
func TestConnectionHistoryReclaimsFailedRecords(t *testing.T) {
	c := securityCore(t)
	host, err := c.SaveHost(HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "confirm"})
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	for range 128 {
		id := protocol.ID("conn")
		c.connectionState.connections[id] = &liveConnection{view: protocol.Connection{ID: id, HostID: host.ID, State: "failed"}, cancel: func() {}}
	}
	c.mu.Unlock()
	opened, err := c.Open(host.ID, true)
	if err != nil || opened.State != "awaiting_user_action" {
		t.Fatalf("failed history exhausted new connections: %+v %v", opened, err)
	}
}
func TestOutputRawIsExplicitAndDoesNotMutateRetainedBytes(t *testing.T) {
	tsk := &task{job: protocol.Job{ID: "j", HostID: "h"}}
	c := &Core{hostState: hostRuntime{hosts: map[string]protocol.Host{"h": {Policy: "auto"}}}, jobState: jobRuntime{tasks: map[string]*task{"j": tsk}}}
	c.appendOutput(tsk, "stdout", []byte("hello"))
	text, err := c.Output(protocol.ListParams{ID: "j"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(text.Events[0].Data) != 0 || text.Events[0].Text != "hello" {
		t.Fatal("default response includes raw output")
	}
	raw, err := c.Output(protocol.ListParams{ID: "j", Raw: true}, false)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw.Events[0].Data) != "hello" {
		t.Fatal("raw bytes lost")
	}
}

func TestAutomaticPolicyDowngradeWithdrawsUnstartedWork(t *testing.T) {
	c := securityCore(t)
	in := HostInput{Name: "fixture", Address: "localhost", User: "tester", Policy: "auto"}
	h, err := c.SaveHost(in)
	if err != nil {
		t.Fatal(err)
	}
	in.ID = h.ID
	for _, state := range []string{"queued", "preparing", "running"} {
		j := protocol.Job{ID: state, HostID: h.ID, IdempotencyKey: state, SubmissionDigest: state, State: state, CreatedAt: time.Now()}
		if _, _, err = c.db.InsertJobExecution(j, store.ExecutionRecord{}); err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		c.jobState.tasks[state] = &task{job: j, host: h, cancel: make(chan struct{}, 1)}
		c.mu.Unlock()
	}
	in.Policy = "confirm"
	if _, err = c.SaveHost(in); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for state, want := range map[string]string{"queued": "cancelled", "preparing": "cancelling", "running": "running"} {
		if c.jobState.tasks[state].job.State != want {
			t.Errorf("%s => %s want %s", state, c.jobState.tasks[state].job.State, want)
		}
	}
}
