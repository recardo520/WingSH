package cli

import (
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestAccountPasswordCLIUsesOneReferenceWithoutUsername(t *testing.T) {
	for _, kind := range []string{"http", "postgres"} {
		t.Run(kind, func(t *testing.T) {
			dir, fixture := fixture(t, func(request protocol.Request) (any, *protocol.Error) {
				if request.Method == "jobs.start" {
					return protocol.Job{ID: "account-job", HostID: "host_a", State: "queued"}, nil
				}
				return defaultRPC(request)
			})
			args := []string{"auth", kind, "测试机"}
			input := ""
			if kind == "http" {
				args = append(args, "https://api.example.test/health", "--auth", "basic")
			} else {
				args = append(args, "postgresql://db.example.test/app", "--statement-file", "-", "--read-only")
				input = "SELECT 1"
			}
			args = append(args, "--secret", "BUSINESS_ACCOUNT", "--environment", "production", "--idempotency-key", "account-ref", "--async", "--json")
			out, _ := invoke(t, dir, input, 0, args...)
			if !strings.Contains(out, "account-job") {
				t.Fatal("account command lost its receipt")
			}
			submitted := 0
			for _, request := range fixture.requests {
				if request.Method != "jobs.start" {
					continue
				}
				submitted++
				params := decodeParams[protocol.StartParams](t, request)
				operation := params.CredentialUse
				if operation == nil || operation.Key != "BUSINESS_ACCOUNT" || operation.User != "" || operation.Kind != kind || operation.Environment != "production" {
					t.Fatal("account reference was changed")
				}
				if kind == "postgres" && operation.Statement != input {
					t.Fatal("statement was changed")
				}
			}
			if submitted != 1 {
				t.Fatal("account authentication was not submitted exactly once")
			}
		})
	}
}
