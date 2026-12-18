package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestRunNameAndJobsDisplay(t *testing.T) {
	dir, _ := fixture(t, func(r protocol.Request) (any, *protocol.Error) {
		switch r.Method {
		case "jobs.start":
			p := decodeParams[protocol.StartParams](t, r)
			if p.Name != "查看系统信息" || p.Script != "uname -sr" {
				t.Fatalf("name/script changed: %+v", p)
			}
			return protocol.Job{ID: "job_named", Name: p.Name, State: "queued"}, nil
		case "jobs.list":
			return protocol.Page[protocol.Job]{Items: []protocol.Job{
				{ID: "job_named", Name: "查看系统信息", IdempotencyKey: "cli_private_key"},
				{ID: "job_1234567890abcdef", IdempotencyKey: "cli_unnamed_key"},
			}}, nil
		}
		return defaultRPC(r)
	})
	out, _ := invoke(t, dir, "", 0, "run", "测试机", "uname -sr", "--name", " 查看系统信息 ", "--async", "--json")
	var j protocol.Job
	if err := json.Unmarshal([]byte(out), &j); err != nil || j.Name != "查看系统信息" {
		t.Fatalf("%s %v", out, err)
	}
	out, _ = invoke(t, dir, "", 0, "jobs")
	if !strings.Contains(out, "NAME") || !strings.Contains(out, "查看系统信息") || !strings.Contains(out, "Job #90abcdef") || strings.Contains(out, "cli_") {
		t.Fatal(out)
	}
}

func TestInvalidNameDoesNotContactCore(t *testing.T) {
	for _, name := range []string{"bad\nname", strings.Repeat("测", 101), "escape\x1b"} {
		dir, f := fixture(t, defaultRPC)
		invoke(t, dir, "", 2, "run", "测试机", "true", "--name", name)
		if len(f.requests) != 0 {
			t.Fatal("invalid name reached core")
		}
	}
}
