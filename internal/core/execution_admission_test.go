package core

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"wingsh/internal/protocol"
)

func TestStatusCapabilitiesMatchExecutionAdmission(t *testing.T) {
	h := startSFTPLoopbackWithExec(t, "auto", 2, localAgentlessExec)
	response := h.core.RPC(context.Background(), protocol.Request{ProtocolVersion: protocol.Version, RequestID: "capabilities", Caller: "test", Method: "status"})
	if !response.OK {
		t.Fatal(response.Error)
	}
	status := response.Data.(map[string]any)
	capabilities := status["capabilities"].([]string)
	for _, name := range []string{"exec-stdin-v1", "project-secrets", "secret-request-lookup", "secret-target-grants", "secrets-saved-only", protocol.PendingCapability} {
		if !slices.Contains(capabilities, name) {
			t.Fatal("missing capability", name)
		}
	}
	for _, mode := range []string{"", "exec"} {
		params, err := json.Marshal(protocol.StartParams{ConnectionID: h.connID, IdempotencyKey: "capability-" + mode, Mode: mode, Script: "printf capability-ok"})
		if err != nil {
			t.Fatal(err)
		}
		response := projectRPC(h.core, protocol.Request{ProtocolVersion: protocol.Version, RequestID: "start-" + mode, Caller: "test", Method: "jobs.start", Params: params})
		if !response.OK {
			t.Fatal(response.Error)
		}
		job := response.Data.(protocol.Job)
		if done := waitJob(t, h.core, job.ID); done.Mode != "exec" || done.State != "succeeded" || done.ExecEvidence == nil {
			t.Fatal("advertised execution failed", done)
		}
	}
}

func TestExecutionModeAdmission(t *testing.T) {
	p := protocol.StartParams{ConnectionID: "conn", IdempotencyKey: "k1", Mode: "invalid", Script: "echo hi"}
	if err := normalize(&p); err == nil || asError(err).Code != "CAPABILITY_UNSUPPORTED" {
		t.Fatalf("expected CAPABILITY_UNSUPPORTED for an unknown execution mode, got %v", err)
	}
	p3 := protocol.StartParams{ConnectionID: "conn", IdempotencyKey: "k3", Script: "echo hi"}
	if err := normalize(&p3); err != nil || p3.Mode != "exec" {
		t.Fatalf("expected empty mode to default to exec, got mode=%q err=%v", p3.Mode, err)
	}
}
