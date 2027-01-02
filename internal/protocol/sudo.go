package protocol

import (
	"encoding/json"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

const SudoCapability = "sudo-exec-v2"

// Exactly one of Argv and Script is executable. The SSH command carries only
// the trusted transport helper. Credentials never enter this structure.
type SudoExecution struct {
	User        string            `json:"user"`
	Argv        []string          `json:"argv,omitempty"`
	Script      string            `json:"script,omitempty"`
	Interpreter string            `json:"interpreter,omitempty"`
	Cwd         string            `json:"cwd,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	Stdin       []byte            `json:"stdin,omitempty"`
}

var sudoUser = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)

func (s *SudoExecution) Validate() error {
	if len(s.Stdin) > MaxTextFileBytes {
		return Fail("INVALID_ARGUMENT", "sudo stdin exceeds 256 KiB")
	}
	bad := Fail("INVALID_ARGUMENT", "sudo 需要执行身份和程序参数或脚本，参数不得包含 NUL")
	if s.User == "" {
		s.User = "root"
	}
	if !sudoUser.MatchString(s.User) || (len(s.Argv) == 0) == (s.Script == "") || len(s.Argv) > 4096 {
		return bad
	}
	size := 0
	for _, arg := range s.Argv {
		if !utf8.ValidString(arg) || strings.ContainsRune(arg, 0) {
			return bad
		}
		size += len(arg) + 1
	}
	if len(s.Argv) > 0 && (!path.IsAbs(s.Argv[0]) || s.Interpreter != "") {
		return bad
	}
	if size > 64<<10 || len(s.Script) > MaxScriptBytes || !utf8.ValidString(s.Script) || strings.ContainsRune(s.Script, 0) {
		return bad
	}
	if s.Script != "" {
		if s.Interpreter == "" {
			s.Interpreter = "/bin/sh"
		}
		if _, err := ExecInterpreterArgs(s.Interpreter); err != nil {
			return err
		}
	}
	if s.Cwd != "" && (!path.IsAbs(s.Cwd) || len(s.Cwd) > 64<<10 || strings.ContainsAny(s.Cwd, "\x00\r\n")) {
		return bad
	}
	size = 0
	for key, value := range s.Env {
		if !envName.MatchString(key) || !utf8.ValidString(value) || strings.ContainsRune(value, 0) {
			return bad
		}
		size += len(key) + len(value) + 1
	}
	if size > 64<<10 {
		return bad
	}
	return nil
}

func (s SudoExecution) Display() string {
	b, _ := json.Marshal(s)
	return "sudo/v2 " + string(b)
}
