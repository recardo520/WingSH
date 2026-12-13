package protocol

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Job names are display metadata, never command previews or execution inputs.
func NormalizeJobName(name string) (string, error) {
	if !utf8.ValidString(name) || utf8.RuneCountInString(name) > 100 || strings.ContainsFunc(name, unicode.IsControl) {
		return "", Fail("INVALID_ARGUMENT", "任务名称最多 100 个字符，须为有效 UTF-8 且不含控制字符")
	}
	return strings.TrimSpace(name), nil
}

func (j Job) DisplayName() string {
	if j.Name != "" {
		return j.Name
	}
	id := j.ID
	if len(id) > 8 {
		id = id[len(id)-8:]
	}
	return "任务 #" + id
}
