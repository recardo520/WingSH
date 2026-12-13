package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"wingsh/internal/protocol"
)

func TestPrivateANSIAndJSONPresentation(t *testing.T) {
	var out bytes.Buffer
	c := &cli{out: &out, ansi: true}
	snap := protocol.TerminalRead{Redacted: true, Screen: &protocol.TerminalScreen{ANSI: "fixture-plaintext", Lines: []string{"sx-sec-jch2zg6d3jzr"}}}
	if err := c.screenText(snap); err != nil || strings.Contains(out.String(), "fixture-plaintext") || !strings.Contains(out.String(), "sx-sec-jch2zg6d3jzr") {
		t.Fatal("ANSI bypass", out.String(), err)
	}
	out.Reset()
	c.json = true
	c.redacted = true
	if err := c.emit(map[string]any{"job_id": "job_fixture"}, nil); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil || got["redacted"] != true || got["job_id"] != "job_fixture" {
		t.Fatal(out.String(), err)
	}
}
func TestPrivateOutputFailurePreservesJobControls(t *testing.T) {
	for _, code := range []string{"REDACTION_MODEL_UNAVAILABLE", "REDACTION_CONTEXT_LOST"} {
		t.Run(code, func(t *testing.T) {
			dir, _ := fixture(t, func(req protocol.Request) (any, *protocol.Error) {
				switch req.Method {
				case "jobs.status", "jobs.cancel":
					return protocol.Job{HostID: "host_a", ID: "job_fixture", State: "cancelled", Redacted: true}, nil
				case "jobs.output":
					return nil, protocol.Fail(code, "隐私数据读取已阻断")
				default:
					return defaultRPC(req)
				}
			})
			var out, errOut bytes.Buffer
			exitCode := Run([]string{"--data-dir", dir, "--all", "--json", "job", "job_fixture"}, strings.NewReader(""), &out, &errOut)
			var got jobResult
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Job.ID != "job_fixture" || got.OutputError == nil || got.OutputError.Code != code || exitCode != 9 {
				t.Fatal("control lost with output blocked", exitCode, out.String(), errOut.String(), err)
			}
			out.Reset()
			errOut.Reset()
			exitCode = Run([]string{"--data-dir", dir, "--all", "--json", "job", "job_fixture", "--cancel"}, strings.NewReader(""), &out, &errOut)
			var cancelled protocol.Job
			if err := json.Unmarshal(out.Bytes(), &cancelled); err != nil || exitCode != 0 || cancelled.State != "cancelled" {
				t.Fatal("cancel blocked", exitCode, out.String(), err)
			}
		})
	}
}

func TestTerminalBufferedWriteDoesNotWaitOrResend(t *testing.T) {
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprint(partial), func(t *testing.T) {
			reads, writes := 0, 0
			result := protocol.TerminalWriteResult{Status: "buffered", AcceptedBytes: 12, BufferedBytes: 12}
			if partial {
				result.Status = "partial_buffered"
				result.WrittenBytes = 4
			}
			dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
				switch r.Method {
				case "terminals.list":
					return protocol.Page[protocol.TerminalView]{Items: []protocol.TerminalView{{ID: "term_a", HostID: "host_a"}}}, nil
				case "terminals.write":
					writes++
					return result, nil
				case "terminals.read":
					if p := decodeParams[protocol.TerminalParams](t, r); p.Wait || p.RequireNew {
						t.Error("waiting for output before buffered suffix is available")
					}
					reads++
					return protocol.TerminalRead{Screen: &protocol.TerminalScreen{Lines: []string{"ready"}}}, nil
				}
				return defaultRPC(r)
			})
			out, meta := invoke(t, dir, "", 0, "term", "send", "--id", "term_a", "--input-lease", "lease_a", "--text", "sx-sec-", "--json")
			if writes != 1 || (!partial && reads != 0) || (partial && reads != 1) || !strings.Contains(meta, "buffered_bytes=12") {
				t.Fatal("write receipt ignored", writes, reads, out, meta)
			}
			var decoded map[string]any
			if err := json.Unmarshal([]byte(out), &decoded); err != nil {
				t.Fatal(err)
			}
			if partial {
				if decoded["input"] == nil {
					t.Fatal("screen JSON lost partial-write receipt", out)
				}
			} else if decoded["status"] != "buffered" {
				t.Fatal("buffered JSON lost", out)
			}
		})
	}
}
