package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestSynchronousRunCollectsAllOutputPagesIncludingJSON(t *testing.T) {
	for _, asJSON := range []bool{false, true} {
		t.Run(map[bool]string{false: "text", true: "json"}[asJSON], func(t *testing.T) {
			dir, _ := fixture(t, func(req protocol.Request) (any, *protocol.Error) {
				switch req.Method {
				case "jobs.start", "jobs.wait":
					return protocol.Job{HostID: "host_a", ID: "job_paged", State: "succeeded"}, nil
				case "jobs.output":
					p := decodeParams[protocol.ListParams](t, req)
					seq := p.After + 1
					return protocol.OutputPage{Events: []protocol.OutputEvent{{Seq: seq, Text: strings.Repeat("x", 32<<10)}}, NextAfter: seq, LastSeq: 3, HasMore: seq < 3}, nil
				}
				return defaultRPC(req)
			})
			args := []string{"run", "测试机", "printf fixture"}
			if asJSON {
				args = append(args, "--json")
			}
			out, _ := invoke(t, dir, "", 0, args...)
			if asJSON {
				var result jobResult
				if err := json.Unmarshal([]byte(out), &result); err != nil {
					t.Fatal(err)
				}
				if result.Output == nil || result.Output.NextAfter != 3 || result.Output.HasMore || len(result.Output.Events) != 3 {
					t.Fatal("incomplete JSON result")
				}
			} else if len(out) != 3*(32<<10) {
				t.Fatal("incomplete text result", len(out))
			}
		})
	}
}

func TestUnchangedPreparationReturns124AndContinuation(t *testing.T) {
	dir, _ := fixture(t, func(req protocol.Request) (any, *protocol.Error) {
		switch req.Method {
		case "jobs.status":
			return protocol.Job{HostID: "host_a", ID: "job_pending", State: "succeeded"}, nil
		case "jobs.output":
			return protocol.OutputPage{Preparing: true, LastSeq: 10, NextAfter: 0}, nil
		}
		return defaultRPC(req)
	})
	out, meta := invoke(t, dir, "", 124, "job", "job_pending", "--wait", "--json")
	var result jobResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Output == nil || !result.Output.Preparing || !strings.Contains(meta, "--after 0") {
		t.Fatal("unfinished output reported success", err, meta)
	}
}

func TestUnreadableSuccessfulJobIsNotCLISuccess(t *testing.T) {
	for _, command := range []string{"run", "job", "inspect"} {
		for _, asJSON := range []bool{false, true} {
			t.Run(command+map[bool]string{false: "-text", true: "-json"}[asJSON], func(t *testing.T) {
				dir, f := fixture(t, func(req protocol.Request) (any, *protocol.Error) {
					switch req.Method {
					case "jobs.start", "jobs.wait", "jobs.status":
						return protocol.Job{HostID: "host_a", ID: "job_hidden", State: "succeeded", Redacted: true}, nil
					case "jobs.output":
						return nil, protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "fixture model failure")
					}
					return defaultRPC(req)
				})
				args := []string{"run", "测试机", "printf fixture"}
				if command == "job" {
					args = []string{"job", "job_hidden", "--wait"}
				} else if command == "inspect" {
					args = []string{"inspect", "测试机", "disk"}
				}
				if asJSON {
					args = append(args, "--json")
				}
				out, _ := invoke(t, dir, "", 1, args...)
				if asJSON {
					if command == "inspect" {
						var results []inspectionOutcome
						if err := json.Unmarshal([]byte(out), &results); err != nil || len(results) != 1 || results[0].OutputError == nil || results[0].OutputError.Code != "REDACTION_MODEL_UNAVAILABLE" || !results[0].Redacted {
							t.Fatal("inspection lost output error or redaction", out, err)
						}
					} else {
						var result jobResult
						if err := json.Unmarshal([]byte(out), &result); err != nil || result.OutputError == nil || result.OutputError.Code != "REDACTION_MODEL_UNAVAILABLE" {
							t.Fatal("job lost output error", out, err)
						}
					}
				}
				starts := 0
				for _, req := range f.requests {
					if req.Method == "jobs.start" {
						starts++
					}
				}
				if starts > 1 {
					t.Fatal("CLI reran task after output failure")
				}
			})
		}
	}
}
