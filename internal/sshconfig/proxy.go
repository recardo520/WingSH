package sshconfig

import (
	"errors"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var credentialOption = regexp.MustCompile(`(?i)(^|[-_])(password|passphrase|passwd|secret|token|authorization|api[-_]?key|access[-_]?key|credential)(=|:|$)|://[^/ ]+@|^bearer `)

// ProxyArgs only tokenizes and expands. It never looks up a binary or reads the environment.
func ProxyArgs(command, host string, port int, user, alias string) ([]string, error) {
	invalid := errors.New("ProxyCommand 仅支持独立程序与参数，不支持 Shell、变量或重定向")
	windowsPaths := runtime.GOOS == "windows"
	if len(command) > 8192 || !utf8.ValidString(command) || strings.ContainsAny(command, "$`;&|<>\x00\r\n") || (!windowsPaths && strings.ContainsAny(command, "()")) {
		return nil, invalid
	}
	args, err := tokenize(command, false, windowsPaths)
	if err != nil || len(args) == 0 || len(args) > 128 || args[0] == "" || strings.ContainsAny(args[0], "%~=") || (!filepath.IsAbs(args[0]) && (filepath.Base(args[0]) != args[0] || strings.ContainsAny(args[0], "/\\") || strings.HasPrefix(args[0], "."))) {
		return nil, invalid
	}
	if windowsPaths && !windowsProgramName(args[0]) {
		return nil, errors.New("Windows 代理仅支持本机 .exe 程序，请使用绝对路径或系统程序名")
	}
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(args[0])), ".exe") {
	case "bash", "sh", "zsh", "dash", "fish", "csh", "ksh", "cmd", "pwsh", "powershell", "powershell_ise", "wscript", "cscript", "mshta", "wsl", "env", "sudo", "su", "sshpass":
		return nil, invalid
	}
	for i, arg := range args {
		if strings.IndexFunc(arg, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Cf) }) >= 0 {
			return nil, invalid
		}
		if i == 0 {
			continue
		}
		var out strings.Builder
		for j := 0; j < len(arg); j++ {
			if arg[j] != '%' {
				out.WriteByte(arg[j])
				continue
			}
			j++
			if j >= len(arg) {
				return nil, invalid
			}
			var value string
			switch arg[j] {
			case '%':
				value = "%"
			case 'h':
				value = host
			case 'p':
				value = strconv.Itoa(port)
			case 'r':
				value = user
			case 'n':
				value = alias
			default:
				return nil, errors.New("ProxyCommand 仅支持 %h、%p、%r、%n 和 %%")
			}
			if value == "" || len(value) > 255 || strings.HasPrefix(value, "-") || strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf) }) >= 0 {
				return nil, errors.New("ProxyCommand 目标或原始别名缺失或无效")
			}
			out.WriteString(value)
		}
		args[i] = out.String()
		if credentialOption.MatchString(args[i]) {
			return nil, errors.New("ProxyCommand 参数禁止包含凭据，请使用代理工具的凭据管理")
		}
	}
	return args, nil
}

func windowsProgramName(name string) bool {
	// Windows versions differ in how they treat reserved names with extensions.
	stem, _, _ := strings.Cut(filepath.Base(name), ".")
	if !filepath.IsLocal(strings.TrimRight(stem, " ")) {
		return false
	}
	if filepath.IsAbs(name) {
		// Only drive-qualified local paths, never UNC, device or stream names.
		return len(filepath.VolumeName(name)) == 2 && !strings.Contains(name[2:], ":") &&
			filepath.IsLocal(name[3:]) && strings.EqualFold(filepath.Ext(name), ".exe")
	}
	return filepath.IsLocal(name) && (filepath.Ext(name) == "" || strings.EqualFold(filepath.Ext(name), ".exe"))
}
