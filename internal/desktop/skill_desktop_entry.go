package desktop

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func desktopExecWords(value string) ([]string, error) {
	var words []string
	var word strings.Builder
	quoted, escaped, started := false, false, false
	for _, ch := range value {
		switch {
		case escaped:
			word.WriteRune(ch)
			escaped = false
		case ch == '\\':
			escaped, started = true, true
		case ch == '"':
			quoted, started = !quoted, true
		case (ch == ' ' || ch == '\t') && !quoted:
			if started {
				words = append(words, word.String())
				word.Reset()
				started = false
			}
		default:
			word.WriteRune(ch)
			started = true
		}
	}
	if quoted || escaped {
		return nil, errors.New("desktop Exec 引号或转义不完整")
	}
	if started {
		words = append(words, word.String())
	}
	return words, nil
}

func desktopSkillExecutable(entry map[string]string, dirs, flatpakRoots []string) string {
	if entry["Type"] != "Application" || entry["Hidden"] == "true" {
		return ""
	}
	if check := entry["TryExec"]; check != "" && findSkillCommand(check, dirs, "linux") == "" {
		return ""
	}
	words, err := desktopExecWords(entry["Exec"])
	if err != nil || len(words) == 0 {
		return ""
	}
	if filepath.Base(words[0]) == "env" {
		if findSkillCommand(words[0], dirs, "linux") == "" {
			return ""
		}
		words = words[1:]
		for len(words) > 0 && (strings.Contains(words[0], "=") || words[0] == "--") {
			words = words[1:]
		}
	}
	if len(words) == 0 {
		return ""
	}
	executable := findSkillCommand(words[0], dirs, "linux")
	if executable == "" {
		return ""
	}
	// A generic launcher is not evidence for the particular packaged app.
	// Require its deployed metadata as well, so stale entries stay undetected.
	switch filepath.Base(executable) {
	case "flatpak":
		for i, word := range words {
			if word == "run" {
				for _, id := range words[i+1:] {
					if strings.HasPrefix(id, "-") {
						continue
					}
					if !strings.ContainsAny(id, `/\\*?[]`) && strings.Contains(id, ".") {
						for _, root := range flatpakRoots {
							matches, _ := filepath.Glob(filepath.Join(root, "app", id, "*", "*", "active", "metadata"))
							for _, path := range matches {
								if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
									return executable
								}
							}
						}
					}
					return ""
				}
			}
		}
		return ""
	case "sh", "bash", "dash", "zsh", "python", "python3", "node", "snap":
		return ""
	}
	return executable
}

func scanDesktopSkillApps(roots, dirs, flatpakRoots []string) (map[string]skillEvidence, error) {
	apps := map[string]skillEvidence{}
	seen := map[string]bool{}
	var errs []error
	for _, root := range roots {
		entries, err := os.ReadDir(root)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".desktop") || seen[entry.Name()] {
				continue
			}
			seen[entry.Name()] = true
			path := filepath.Join(root, entry.Name())
			info, err := os.Stat(path)
			if err == nil && (!info.Mode().IsRegular() || info.Size() > 1<<20) {
				continue
			}
			file, err := os.Open(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				errs = append(errs, err)
				continue
			}
			values := map[string]string{}
			scanner := bufio.NewScanner(file)
			section := ""
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if strings.HasPrefix(line, "[") {
					section = line
				} else if section == "[Desktop Entry]" && !strings.HasPrefix(line, "#") {
					if key, value, ok := strings.Cut(line, "="); ok {
						values[strings.TrimSpace(key)] = value
					}
				}
			}
			readErr := scanner.Err()
			file.Close()
			if readErr != nil {
				errs = append(errs, fmt.Errorf("%s: %w", path, readErr))
				continue
			}
			id := skillAppID(values["Name"])
			if id != "" && desktopSkillExecutable(values, dirs, flatpakRoots) != "" {
				apps[id] = skillEvidence{"application", path}
			}
		}
	}
	return apps, errors.Join(errs...)
}
