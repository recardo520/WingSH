package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestSecretRequestReceiptRecovery(t *testing.T) {
	const manifest = `{"environment":"prod","items":[{"key":"KEY","type":"password","purpose":"private-purpose"}]}`
	for _, mode := range []string{"lost", "empty", "wrong"} {
		t.Run(mode, func(t *testing.T) {
			writes, reads := 0, 0
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "secrets.request":
					writes++
					switch mode {
					case "lost":
						return nil, protocol.Fail("CONNECTION_UNAVAILABLE", "lost")
					case "empty":
						return nil, nil
					default:
						return protocol.SecretStatus{Environment: "other", State: "pending", RequestID: "wrong"}, nil
					}
				case "secrets.list":
					reads++
					p := decodeParams[protocol.SecretParams](t, r)
					if p.Validate(r.Method) != nil || p.IdempotencyKey != "original" || len(p.Items) != 1 {
						t.Fatal(p)
					}
					if reads > 1 {
						return nil, protocol.Fail("NOT_FOUND", "unconfirmed")
					}
					return protocol.SecretStatus{Environment: "prod", State: "pending", RequestID: "sreq_original"}, nil
				}
				return defaultRPC(r)
			})
			call := func(op string, code int) recoveryInfo {
				t.Helper()
				out, meta := invoke(t, dir, manifest, code, "secrets", op, "--file", "-", "--idempotency-key", "original", "--json")
				var result struct {
					Recovery recoveryInfo `json:"recovery"`
				}
				if err := json.Unmarshal([]byte(out), &result); err != nil || strings.Contains(out+meta, "private-purpose") || strings.Contains(out, "wrong") {
					t.Fatal(out, meta)
				}
				return result.Recovery
			}
			code := 5
			if mode == "lost" {
				code = 4
			}
			r := call("request", code)
			if r.Admission != "unknown" || r.Next != "lookup_secret_request" || r.Key != "original" {
				t.Fatal(r)
			}
			r = call("list", 0)
			if r.Admission != "accepted" || r.Next != "query_secret_request" || r.WaitFor != "secret_review" || !r.Manual || r.RequestID != "sreq_original" {
				t.Fatal(r)
			}
			r = call("list", 6)
			if r.Admission != "unknown" || r.Next != "check_desktop" || !r.Manual || r.Key != "original" || reads != 2 || writes != 1 {
				t.Fatal(r, reads, writes)
			}
		})
	}
}

func TestSecretLookupRejectsAmbiguousSelectors(t *testing.T) {
	dir, f := fixture(t, defaultRPC)
	for _, flags := range [][]string{{"--file", "-"}, {"--idempotency-key", "k"}, {"--request-id", "r", "--idempotency-key", "k", "--file", "-"}, {"--idempotency-key", "k", "--file", "-"}} {
		invoke(t, dir, `{"environment":"prod","items":[]}`, 2, append([]string{"secrets", "list", "--environment", "prod", "--json"}, flags...)...)
	}
	if len(f.requests) != 0 {
		t.Fatal("invalid lookup reached IPC")
	}
}

func TestSecretApplyOneEnvTarget(t *testing.T) {
	dir, rpc := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		if r.Method == "secrets.apply" {
			p := decodeParams[protocol.SecretParams](t, r)
			if p.Path != "/srv/a/.env" || len(p.Fields) != 2 || p.Fields["A"] != "KEY_A" || p.Fields["B"] != "KEY_B" {
				return nil, protocol.Fail("INVALID_ARGUMENT", "unexpected mapping")
			}
			return protocol.Job{ID: "job_a", HostID: "host_a", State: "pending_approval"}, nil
		}
		return defaultRPC(r)
	})
	base := []string{"--json", "secrets", "apply", "host_a", "--environment", "demo", "--env", "/srv/a/.env", "--set", "A=KEY_A"}
	for _, extra := range [][]string{
		{"--env", "/srv/b/.env", "--set", "B=KEY_B"},
		{"--env=/srv/a/.env", "--set=B=KEY_B"},
		{"--set", "A=KEY_B"},
	} {
		out, _ := invoke(t, dir, "", 2, append(base, extra...)...)
		if !strings.Contains(out, `"INVALID_ARGUMENT"`) || len(rpc.requests) != 0 {
			t.Fatal("ambiguous target must fail before IPC", out)
		}
	}
	invoke(t, dir, "", 0, append(base, "--set", "B=KEY_B")...)
}

func TestSecretLookupWithoutSession(t *testing.T) {
	dir, rpc := fixture(t, defaultRPC)
	t.Setenv("WINGSH_SESSION", "")
	for _, tc := range []struct {
		flags   []string
		id, key string
	}{
		{[]string{"--request-id", "sreq_original"}, "sreq_original", ""},
		{[]string{"--idempotency-key", "original", "--file", "-"}, "", "original"},
	} {
		out, meta := invoke(t, dir, `{"environment":"prod","items":[{"key":"KEY","type":"password","purpose":"private-purpose"}]}`, 2,
			append([]string{"secrets", "list", "--json", "--environment", "prod"}, tc.flags...)...)
		var body struct {
			Error    *protocol.Error `json:"error"`
			Recovery recoveryInfo    `json:"recovery"`
		}
		if err := json.Unmarshal([]byte(out), &body); err != nil || body.Error == nil || body.Error.Code != "SESSION_REQUIRED" || strings.Contains(out+meta, "private-purpose") {
			t.Fatal("unexpected lookup error", out)
		}
		r := body.Recovery
		if r.Admission != "unknown" || r.Next != "check_request" || r.RequestID != tc.id || r.Key != tc.key || len(rpc.requests) != 0 {
			t.Fatal("lost original request", out)
		}
	}
	out, _ := invoke(t, dir, "", 2, "secrets", "request", "--file", "-", "--idempotency-key", "new", "--json")
	if !strings.Contains(out, `"admission":"not_submitted"`) {
		t.Fatal(out)
	}
}
