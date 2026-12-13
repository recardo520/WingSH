package protocol

import "testing"

func TestWaitExitCode(t *testing.T) {
	for _, tc := range []struct {
		job  Job
		want int
	}{{Job{State: "running", WaitTimedOut: true}, 124}, {Job{State: "cancelled", TerminationReason: "timeout"}, 9}, {Job{State: "unknown"}, 7}, {Job{State: "failed", RemoteExitCode: ptr(124)}, 8}, {Job{State: "succeeded"}, 0}} {
		if got := WaitExitCode(tc.job); got != tc.want {
			t.Errorf("%+v: got %d want %d", tc.job, got, tc.want)
		}
	}
}
func ptr(v int) *int { return &v }

func TestInputOwnerMismatchExitCode(t *testing.T) {
	if got := ExitCode(Response{Error: Fail("INPUT_OWNER_MISMATCH", "stale lease")}); got != 3 {
		t.Fatalf("input ownership error exit=%d want=3", got)
	}
}

func TestAliasExitCodes(t *testing.T) {
	for code, want := range map[string]int{"REDACTION_ALIAS_UNKNOWN": 6, "REDACTION_ALIAS_EXPIRED": 6, "REDACTION_ALIAS_CAPACITY": 10, "REDACTION_ALIAS_UNSAFE_CONTEXT": 2} {
		if got := ExitCode(Response{Error: Fail(code, "")}); got != want {
			t.Errorf("%s=%d want=%d", code, got, want)
		}
	}
}
