package sshconn

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"wingsh/internal/protocol"
)

func TestSudoHelperFrozenPayloadAndInput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix helper")
	}
	python := "/usr/bin/python3"
	if _, err := os.Stat(python); err != nil {
		t.Skip("system Python unavailable")
	}
	for _, tc := range []struct {
		name string
		spec protocol.SudoExecution
		want string
	}{
		{"argv", protocol.SudoExecution{Argv: []string{"/bin/echo", "one argument", "$(literal);'"}}, "one argument $(literal);'\n"},
		{"script-eof", protocol.SudoExecution{Script: "read unexpected && exit 9\nprintf '%s' \"$WINGSH_TEST_VALUE\"", Env: map[string]string{"WINGSH_TEST_VALUE": "safe value"}}, "safe value"},
		{"script-inode", protocol.SudoExecution{Interpreter: python, Script: "import os,sys\np=sys.argv[0]\nassert p.startswith('/dev/fd/')\nassert os.stat(p).st_nlink==0\nassert sys.stdin.read()==''\nprint('inode verified')\n"}, "inode verified\n"},
		{"explicit-input", protocol.SudoExecution{Argv: []string{"/bin/cat"}, Stdin: []byte("business data\n")}, "business data\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, framed, err := SudoCommand(tc.spec, "password-prompt", "ready-marker")
			if err != nil {
				t.Fatal(err)
			}
			raw := framed[bytes.IndexByte(framed, '\n')+1:]
			digest := fmt.Sprintf("%x", sha256.Sum256(raw))
			cmd := exec.Command(python, "-I", "-c", SudoHelper, "ready-marker", digest)
			cmd.Stdin = bytes.NewReader(framed)
			var output, errors bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &errors
			if err := cmd.Run(); err != nil || output.String() != tc.want || errors.String() != "ready-marker" {
				t.Fatalf("output=%q stderr=%q err=%v", output.String(), errors.String(), err)
			}
		})
	}
	spec := protocol.SudoExecution{User: "root", Argv: []string{"/bin/echo", "must not run"}}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(spec)
	cmd := exec.Command(python, "-I", "-c", SudoHelper, "ready", strings.Repeat("0", 64))
	cmd.Stdin = bytes.NewReader(frameSudoPayload(raw))
	var output bytes.Buffer
	cmd.Stdout = &output
	if cmd.Run() == nil || output.Len() != 0 {
		t.Fatal("modified payload executed")
	}
}
