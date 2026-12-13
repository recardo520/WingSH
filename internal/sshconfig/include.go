package sshconfig

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Read expands files only; it never invokes ssh, a shell, environment expansion,
// Match exec, or external programs. Bounds apply across the entire include tree.
func Read(filename, home string) ([]byte, error) {
	data, _, err := readConfiguration(filename, home, false)
	return data, err
}

// ReadWithWarnings skips includes outside the trusted roots, reporting their
// source locations. All other parse, cycle and resource-limit errors are fatal.
func ReadWithWarnings(filename, home string) ([]byte, []string, error) {
	return readConfiguration(filename, home, true)
}

var errIncludeOutside = errors.New("Include outside configuration directory or ~/.ssh")

func readConfiguration(filename, home string, skipOutside bool) ([]byte, []string, error) {
	var warnings []string
	root, err := filepath.EvalSymlinks(filename)
	if err != nil {
		return nil, nil, err
	}
	roots := []string{filepath.Dir(root), filepath.Join(home, ".ssh")}
	var result strings.Builder
	active := map[string]bool{}
	files, total := 0, 0
	var expand func(string, int) error
	expand = func(name string, depth int) error {
		if depth > 8 {
			return fmt.Errorf("SSH Include depth exceeds 8")
		}
		real, err := filepath.EvalSymlinks(name)
		if err != nil {
			return err
		}
		permitted := false
		for _, base := range roots {
			resolved, e := filepath.EvalSymlinks(base)
			if e != nil {
				continue
			}
			relative, e := filepath.Rel(resolved, real)
			if e == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				permitted = true
			}
		}
		if !permitted {
			return fmt.Errorf("%w: %s", errIncludeOutside, name)
		}
		if active[real] {
			return fmt.Errorf("cyclic SSH Include: %s", name)
		}
		files++
		if files > 64 {
			return fmt.Errorf("SSH Include exceeds 64 files")
		}
		f, err := os.Open(real)
		if err != nil {
			return err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return fmt.Errorf("SSH config must be a regular file of at most 1 MiB")
		}
		b, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
		if err != nil {
			return err
		}
		total += len(b)
		if total > 1<<20 {
			return fmt.Errorf("SSH Include total exceeds 1 MiB")
		}
		active[real] = true
		defer delete(active, real)
		scanner := bufio.NewScanner(strings.NewReader(string(b)))
		scanner.Buffer(make([]byte, 4096), 64<<10)
		lineNumber := 0
		for scanner.Scan() {
			lineNumber++
			line := scanner.Text()
			fields, err := words(line)
			if err != nil {
				return err
			}
			if len(fields) == 0 || !strings.EqualFold(fields[0], "include") {
				result.WriteString(line)
				result.WriteByte('\n')
				continue
			}
			if len(fields) < 2 {
				return fmt.Errorf("Include requires a path")
			}
			for _, pattern := range fields[1:] {
				if strings.ContainsAny(pattern, "$%\x00\r\n") {
					return fmt.Errorf("Include variables are unsupported")
				}
				if strings.HasPrefix(pattern, "~/") {
					pattern = filepath.Join(home, pattern[2:])
				} else if strings.HasPrefix(pattern, "~") {
					return fmt.Errorf("Include other-user home is unsupported")
				}
				if !filepath.IsAbs(pattern) {
					pattern = filepath.Join(home, ".ssh", pattern)
				}
				matches, err := filepath.Glob(pattern)
				if err != nil {
					return err
				}
				if len(matches) > 64 {
					return fmt.Errorf("Include glob exceeds 64 files")
				}
				for _, match := range matches {
					if err := expand(match, depth+1); err != nil {
						if skipOutside && errors.Is(err, errIncludeOutside) {
							warnings = append(warnings, fmt.Sprintf("%s:%d：已跳过越界 Include %s；请核对其余主机的目标与认证设置", real, lineNumber, match))
							continue
						}
						return err
					}
				}
			}
		}
		return scanner.Err()
	}
	if err := expand(root, 0); err != nil {
		return nil, nil, err
	}
	return []byte(result.String()), warnings, nil
}
