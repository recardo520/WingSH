package sshconn

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestStdinExecPreservesEnvironmentAndEOF(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "space ' $(touch injected)")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	var err error
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	value := "quote' $HOME; $(touch injected)\n{\"key\":\"value\"}\\n\\c\\012\r\x01"
	for _, interpreter := range []string{"/bin/sh", "/bin/bash", "/usr/bin/python3"} {
		t.Run(filepath.Base(interpreter), func(t *testing.T) {
			if _, err := os.Stat(interpreter); err != nil {
				t.Skip("system interpreter unavailable")
			}
			args, _ := protocol.ExecInterpreterArgs(interpreter)
			x := protocol.Execution{Interpreter: interpreter, InterpreterArgs: args, Cwd: dir, Env: []string{"SPECIAL=" + value, "PATH=/usr/bin:/bin"}}
			script := "printf '%s' \"$SPECIAL\"; printf '\\n'; /bin/pwd; if read answer; then exit 17; fi\nprintf 'EOF'\n"
			if strings.HasSuffix(interpreter, "python3") {
				script = "import os,sys\nprint(os.environ['SPECIAL'])\nprint(os.getcwd())\nassert sys.stdin.read()==''\nprint('EOF',end='')\n"
			}
			command, input, err := StdinExec(x, script)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/sh", "-c", command)
			cmd.Stdin = strings.NewReader(input)
			out, err := cmd.CombinedOutput()
			if err != nil || string(out) != value+"\n"+dir+"\nEOF" {
				t.Fatalf("%s: %v %q", interpreter, err, out)
			}
			if _, err := os.Stat(filepath.Join(dir, "injected")); !os.IsNotExist(err) {
				t.Fatal("environment/path shell injection", err)
			}
		})
	}
}

func TestStdinExecLargeScriptAndFrozenArguments(t *testing.T) {
	x := protocol.Execution{Interpreter: "/bin/sh", InterpreterArgs: []string{"-s"}, Cwd: t.TempDir(), Env: []string{"PATH=/bin:/usr/bin"}}
	script := strings.Repeat("#large source\n", 240000) + "printf complete\n"
	command, input, err := StdinExec(x, script)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Stdin = strings.NewReader(input)
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Equal(out, []byte("complete")) {
		t.Fatal(err, string(out))
	}
	x.InterpreterArgs = []string{"-c", "touch injected"}
	if _, _, err := StdinExec(x, "printf altered"); err == nil {
		t.Fatal("mutated interpreter arguments accepted")
	}
}

func TestStdinExecFullEnvironmentBudget(t *testing.T) {
	for _, value := range []string{strings.Repeat("'", (64<<10)-4), strings.Repeat("\n", (64<<10)-4)} {
		x := protocol.Execution{Interpreter: "/bin/sh", InterpreterArgs: []string{"-s"}, Cwd: "/", Env: []string{"BIG=" + value}}
		command, input, err := StdinExec(x, `printf '%s' "$BIG"`)
		if err != nil {
			t.Fatal(err)
		}
		if len(command) > 1024 {
			t.Fatal("SSH command grew with environment", len(command))
		}
		cmd := exec.Command("/bin/sh", "-c", command)
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil || string(out) != value {
			t.Fatalf("64 KiB environment was changed: size=%d err=%v", len(out), err)
		}
	}
}

func TestStdinExecLeadingMinusScript(t *testing.T) {
	for _, interpreter := range []string{"/bin/sh", "/bin/bash"} {
		t.Run(filepath.Base(interpreter), func(t *testing.T) {
			if _, err := os.Stat(interpreter); err != nil {
				t.Skip("system interpreter unavailable")
			}
			x := protocol.Execution{Interpreter: interpreter, InterpreterArgs: []string{"-s"}, Cwd: "/"}
			command, input, err := StdinExec(x, "-wingsh-missing-command\nprintf handled\n")
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("/bin/sh", "-c", command)
			cmd.Stdin = strings.NewReader(input)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			out, err := cmd.Output()
			if err != nil || string(out) != "handled" || !strings.Contains(stderr.String(), "-wingsh-missing-command") {
				t.Fatalf("out=%q stderr=%q err=%v", out, stderr.String(), err)
			}
		})
	}
}

func TestInspectionTemplateRejectsInjection(t *testing.T) {
	for _, unit := range []string{"--help", "svc; touch /tmp/injected", "svc\nwhoami", "$(whoami)"} {
		if _, err := InspectionScript("linux/amd64", protocol.InspectSpec{Kind: "logs", Unit: unit}); err == nil {
			t.Fatal(unit)
		}
	}
	for _, limit := range []int{-1, 201} {
		if _, err := InspectionScript("linux/amd64", protocol.InspectSpec{Kind: "processes", Limit: limit}); err == nil {
			t.Fatal(limit)
		}
	}
	for _, kind := range protocol.InspectKinds {
		s := protocol.InspectSpec{Kind: kind}
		if kind == "logs" || kind == "service" {
			s.Unit = "example.service"
		}
		for _, platform := range []string{"linux/amd64", "darwin/arm64"} {
			if _, err := InspectionScript(platform, s); err != nil {
				t.Fatal(kind, err)
			}
		}
	}
}

func TestAgentlessInspectionStructuredResources(t *testing.T) {
	for _, tc := range []struct{ kind, raw, want string }{
		{"disk", "Filesystem 1024-blocks Used Available Capacity Mounted on\n/dev/root 1000 400 600 40% /\n", `"total_bytes":1024000`},
		{"memory", "MemTotal: 1000 kB\nMemAvailable: 600 kB\n", `"available_bytes":614400`},
		{"processes", " 12 /bin/twelve\n 2 /bin/two\n", `[{"pid":2,"command":"/bin/two"}]`},
		{"logs", "old\nlatest\n", `"latest"`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			spec := protocol.InspectSpec{Kind: tc.kind}
			if tc.kind == "processes" || tc.kind == "logs" {
				spec.Limit = 1
			}
			if tc.kind == "logs" {
				spec.Unit = "example.service"
			}
			data, err := InspectionData("linux/arm64", spec, tc.raw)
			if err != nil {
				t.Fatal(err)
			}
			encoded, err := json.Marshal(data)
			if err != nil || !strings.Contains(string(encoded), tc.want) {
				t.Fatal(string(encoded), err)
			}
		})
	}
	if _, err := InspectionData("linux/amd64", protocol.InspectSpec{Kind: "memory"}, "malformed"); err == nil {
		t.Fatal("malformed resource output accepted")
	}
	data, err := InspectionData("darwin/arm64", protocol.InspectSpec{Kind: "memory"}, "4096\nMach Virtual Memory Statistics\nPages free: 1\n")
	if err != nil || data.(map[string]any)["total_bytes"] != uint64(4096) {
		t.Fatal(data, err)
	}
}
