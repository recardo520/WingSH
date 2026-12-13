// Package filepatch applies exact, single-file unified hunks. No fuzzy matching
// or shell utility is used; conflicts require rereading and resubmitting.
package filepatch

import (
	"fmt"
	"strconv"
	"strings"
)

func Apply(before, patch string) (string, error) {
	fail := func() (string, error) {
		return "", fmt.Errorf("patch must contain exact single-file unified hunks; context mismatch or unsupported format")
	}
	if before != "" && !strings.HasSuffix(before, "\n") {
		return fail()
	}
	source := strings.Split(strings.TrimSuffix(before, "\n"), "\n")
	if before == "" {
		source = nil
	}
	lines := strings.Split(strings.TrimSuffix(patch, "\n"), "\n")
	var result []string
	cursor := 0
	hunks := 0
	rangeValue := func(v string) (int, int, error) {
		parts := strings.Split(v, ",")
		a, e := strconv.Atoi(parts[0])
		if e != nil {
			return 0, 0, e
		}
		n := 1
		if len(parts) == 2 {
			n, e = strconv.Atoi(parts[1])
		}
		if len(parts) > 2 || a < 0 || n < 0 {
			return 0, 0, fmt.Errorf("bad range")
		}
		return a, n, e
	}
	for i := 0; i < len(lines); {
		if hunks == 0 && (strings.HasPrefix(lines[i], "--- ") || strings.HasPrefix(lines[i], "+++ ")) {
			i++
			continue
		}
		fields := strings.Fields(lines[i])
		if len(fields) < 4 || fields[0] != "@@" || fields[3] != "@@" || !strings.HasPrefix(fields[1], "-") || !strings.HasPrefix(fields[2], "+") {
			return fail()
		}
		oldStart, oldCount, e := rangeValue(fields[1][1:])
		if e != nil {
			return fail()
		}
		newStart, newCount, e := rangeValue(fields[2][1:])
		if e != nil {
			return fail()
		}
		index := oldStart - 1
		if oldCount == 0 {
			index = oldStart
		}
		if index < cursor || index > len(source) {
			return fail()
		}
		result = append(result, source[cursor:index]...)
		cursor = index
		expectedNew := newStart - 1
		if newCount == 0 {
			expectedNew = newStart
		}
		if len(result) != expectedNew {
			return fail()
		}
		i++
		oldN, newN := 0, 0
		for i < len(lines) && !strings.HasPrefix(lines[i], "@@ ") {
			line := lines[i]
			if len(line) == 0 {
				return fail()
			}
			switch line[0] {
			case ' ':
				if cursor >= len(source) || source[cursor] != line[1:] {
					return fail()
				}
				result = append(result, line[1:])
				cursor++
				oldN++
				newN++
			case '-':
				if cursor >= len(source) || source[cursor] != line[1:] {
					return fail()
				}
				cursor++
				oldN++
			case '+':
				result = append(result, line[1:])
				newN++
			default:
				return fail()
			}
			i++
		}
		if oldN != oldCount || newN != newCount {
			return fail()
		}
		hunks++
	}
	if hunks == 0 {
		return fail()
	}
	result = append(result, source[cursor:]...)
	if len(result) == 0 {
		return "", nil
	}
	return strings.Join(result, "\n") + "\n", nil
}
