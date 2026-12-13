package risk

import (
	"strings"
	"testing"
)

func TestRiskPositionsAndBoundedFindings(t *testing.T) {
	findings := Analyze("echo 'restored value'\n  sudo rm /tmp/test\n", "/bin/bash")
	found := false
	for _, f := range findings {
		if f.Level == "high" && f.Line == 2 && f.Column == 3 {
			found = true
		}
	}
	if !found {
		t.Fatal(findings)
	}
	if n := len(Analyze(strings.Repeat("sudo rm a\n", 10000), "/bin/sh")); n > 129 {
		t.Fatal(n)
	}
	if f := Analyze("unclosed '", "/bin/sh"); len(f) != 1 || f[0].Level != "unknown" {
		t.Fatal(f)
	}
	if f := Analyze("print('ok')", "/usr/bin/python3"); f[0].Level != "unknown" {
		t.Fatal(f)
	}
}

func TestDynamicCommandAndExtendedRedirections(t *testing.T) {
	f := Analyze("\"$CMD\" arg", "/bin/bash")
	if len(f) != 1 || !strings.Contains(f[0].Message, "动态命令名称") {
		t.Fatal(f)
	}
	for _, script := range []string{"echo data &>/etc/ssh/sshd_config", "echo data &>>~/.ssh/authorized_keys", "cat <(echo nested)"} {
		f = Analyze(script, "/bin/bash")
		found := false
		for _, v := range f {
			if v.Level == "high" || strings.Contains(v.Message, "进程替换") {
				found = true
			}
		}
		if !found {
			t.Fatal(script, f)
		}
	}
}
