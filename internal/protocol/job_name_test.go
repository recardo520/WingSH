package protocol

import (
	"strings"
	"testing"
)

func TestJobNameValidationAndDefaultDisplay(t *testing.T) {
	for _, name := range []string{"", "  查看系统信息  ", strings.Repeat("测", 100)} {
		got, err := NormalizeJobName(name)
		if err != nil || got != strings.TrimSpace(name) {
			t.Fatalf("%q: %q %v", name, got, err)
		}
	}
	for _, name := range []string{strings.Repeat("测", 101), "a\nb", "a\tb", "a\x1bb", "\x00", string([]byte{0xff})} {
		if _, err := NormalizeJobName(name); err == nil {
			t.Fatalf("invalid name accepted: %q", name)
		}
	}
	j := Job{ID: "job_1234567890abcdef", IdempotencyKey: "cli_unreadable"}
	if j.DisplayName() != "任务 #90abcdef" {
		t.Fatal(j.DisplayName())
	}
	j.Name = "查看系统信息"
	if j.DisplayName() != j.Name {
		t.Fatal(j.DisplayName())
	}
}
