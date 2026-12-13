package sshconn

import (
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"wingsh/internal/protocol"
)

func inspectNumber(n int) string { return strconv.Itoa(n) }

// StdinExec sends the frozen, quoted environment as an escaped header on stdin.
// Keeping the SSH command fixed avoids ARG_MAX after quoting a 64 KiB value.
// The bootstrap reads one line before exec; the interpreter receives the
// remaining source without an intermediate script or metadata file.
func StdinExec(x protocol.Execution, script string) (string, string, error) {
	command, err := execPayloadCommand(x)
	if err != nil {
		return "", "", err
	}
	var input strings.Builder
	input.Grow(2*len(command) + len(script) + 64)
	// Escape backslashes as well, so values such as literal \c and \012 cannot
	// change printf's decoding. A single-pass replacement preserves new escapes.
	input.WriteString(strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\r", "\\r").Replace(command))
	input.WriteByte('\n')
	if !strings.HasSuffix(x.Interpreter, "python3") {
		// Consume all source before eval so user reads receive EOF. A leading
		// space prevents option parsing in bash; dash does not support eval --.
		input.WriteString("eval \" $(/bin/cat)\" </dev/null\n")
	}
	input.WriteString(script)
	bootstrap := `IFS= read -r wingsh_command || exit 125; eval "$(printf '%b' "$wingsh_command")"`
	return "exec /bin/sh -c " + Quote(bootstrap), input.String(), nil
}

func execPayloadCommand(x protocol.Execution) (string, error) {
	args, err := protocol.ExecInterpreterArgs(x.Interpreter)
	if err != nil {
		return "", err
	}
	if !slices.Equal(args, x.InterpreterArgs) || !path.IsAbs(x.Cwd) || strings.ContainsAny(x.Cwd, "\x00\r\n") {
		return "", protocol.Fail("INVALID_ARGUMENT", "冻结的 exec 目录或解释器参数无效")
	}
	command := "cd -- " + Quote(x.Cwd) + " && exec /usr/bin/env -i --"
	for _, value := range x.Env {
		key, _, ok := strings.Cut(value, "=")
		if !ok || key == "" || strings.ContainsRune(value, 0) {
			return "", protocol.Fail("INVALID_ARGUMENT", "冻结环境无效")
		}
		for i, ch := range key {
			if !(ch == '_' || ch >= 'A' && ch <= 'Z' || ch >= 'a' && ch <= 'z' || i > 0 && ch >= '0' && ch <= '9') {
				return "", protocol.Fail("INVALID_ARGUMENT", "环境名称无效")
			}
		}
		command += " " + Quote(value)
	}
	command += " " + Quote(x.Interpreter)
	for _, arg := range args {
		command += " " + Quote(arg)
	}
	return command, nil
}

// InspectionScript builds only fixed read-only commands from a normalized spec.
func InspectionScript(platform string, spec protocol.InspectSpec) (string, error) {
	s, err := protocol.NormalizeInspect(spec)
	if err != nil {
		return "", err
	}
	linux, darwin := strings.HasPrefix(platform, "linux/"), strings.HasPrefix(platform, "darwin/")
	if !linux && !darwin {
		return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "此平台不支持零落地巡检")
	}
	tool := func(candidates []string, args string) string {
		out := ""
		for _, p := range candidates {
			out += "if [ -x " + Quote(p) + " ]; then exec " + Quote(p) + " " + args + "; fi\n"
		}
		return out + "printf '%s\\n' 'CAPABILITY_UNSUPPORTED: missing inspection tool' >&2; exit 127\n"
	}
	switch s.Kind {
	case "disk":
		return "exec /bin/df -Pk /", nil
	case "memory":
		if linux {
			return "exec /bin/cat /proc/meminfo", nil
		}
		return "/usr/sbin/sysctl -n hw.memsize && /usr/bin/vm_stat", nil
	case "pulse":
		if linux {
			return linuxReadOnlyPulseCmd, nil
		}
		return darwinReadOnlyPulseCmd, nil
	case "processes":
		return "exec /bin/ps -axo pid=,comm=", nil
	case "service":
		if linux {
			return tool([]string{"/usr/bin/systemctl", "/bin/systemctl"}, "show --no-pager --property=Id,ActiveState,SubState,LoadState -- "+Quote(s.Unit)), nil
		}
		return "exec /bin/launchctl print " + Quote("system/"+s.Unit), nil
	case "logs":
		if linux {
			return tool([]string{"/usr/bin/journalctl", "/bin/journalctl"}, "--no-pager --output=short-iso --lines="+inspectNumber(s.Limit)+" --unit="+Quote(s.Unit)), nil
		}
		return "exec /usr/bin/log show --style compact --last 5m --predicate " + Quote(`process == "`+s.Unit+`"`), nil
	case "containers":
		return tool([]string{"/usr/bin/docker", "/usr/local/bin/docker", "/opt/homebrew/bin/docker", "/usr/bin/podman", "/opt/homebrew/bin/podman"}, "ps --no-trunc --format '{{json .}}'"), nil
	}
	return "", protocol.Fail("CAPABILITY_UNSUPPORTED", "未知巡检类型")
}

// InspectionData returns resource fields and per-platform process
// representation, while interpreting only output from the fixed templates.
func InspectionData(platform string, spec protocol.InspectSpec, raw string) (any, error) {
	s, err := protocol.NormalizeInspect(spec)
	if err != nil {
		return nil, err
	}
	invalid := func() (any, error) {
		return nil, protocol.Fail("INSPECTION_FAILED", "无法解析远端只读巡检输出")
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	switch s.Kind {
	case "disk":
		if len(lines) > 1 {
			if disk, ok := parseDFRootLine(lines[len(lines)-1]); ok {
				return disk, nil
			}
		}
		return invalid()
	case "memory":
		if strings.HasPrefix(platform, "linux/") {
			values := map[string]uint64{}
			for _, line := range lines {
				fields := strings.Fields(line)
				if len(fields) >= 3 && (fields[0] == "MemTotal:" || fields[0] == "MemAvailable:") && fields[2] == "kB" {
					n, err := strconv.ParseUint(fields[1], 10, 64)
					if err != nil || n > ^uint64(0)/1024 {
						return invalid()
					}
					values[fields[0]] = n * 1024
				}
			}
			total, totalOK := values["MemTotal:"]
			available, availableOK := values["MemAvailable:"]
			if !totalOK || !availableOK || total == 0 || available > total {
				return invalid()
			}
			return map[string]any{"total_bytes": total, "available_bytes": available}, nil
		}
		total, err := strconv.ParseUint(lines[0], 10, 64)
		if err != nil || total == 0 || len(lines) < 2 {
			return invalid()
		}
		return map[string]any{"total_bytes": total, "page_statistics": strings.Join(lines[1:], "\n")}, nil
	case "pulse":
		var result protocol.InspectResult
		if strings.HasPrefix(platform, "linux/") {
			result, err = parseLinuxPulseOutput(raw, time.Now().UTC())
		} else {
			result, err = parseDarwinPulseOutput(raw, time.Now().UTC())
		}
		return result.Data, err
	case "processes":
		if strings.HasPrefix(platform, "darwin/") {
			return lines[:min(len(lines), s.Limit)], nil
		}
		type process struct {
			PID     int    `json:"pid"`
			Command string `json:"command"`
		}
		items := []process{}
		for _, line := range lines {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			pid, err := strconv.Atoi(fields[0])
			if err != nil || pid <= 0 || len(fields) < 2 {
				return invalid()
			}
			items = append(items, process{pid, strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), fields[0]))})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].PID < items[j].PID })
		return items[:min(len(items), s.Limit)], nil
	case "logs":
		return strings.Join(lines[max(0, len(lines)-s.Limit):], "\n"), nil
	default:
		return raw, nil
	}
}
