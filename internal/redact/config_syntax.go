package redact

import (
	"regexp"
	"sort"
	"strings"
)

var propertyKey = regexp.MustCompile(`(?m)^[\t ]*([A-Za-z_][A-Za-z0-9_-]*(?:\.[A-Za-z_][A-Za-z0-9_-]*)+)[\t ]*=`)
var credentialURL = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>]+`)

// URL query delimiters do not belong to a credential value. Limit this rule
// to URLs: an unquoted .env password may legitimately contain '&' or '#'.
// Keep encoded bytes unchanged so reversible aliases restore the exact URL.
func credentialQueryValues(text string) map[int]int {
	values := map[int]int{}
	if !strings.Contains(text, "://") {
		return values
	}
	for _, at := range credentialURL.FindAllStringIndex(text, -1) {
		value := text[at[0]:at[1]]
		if fragment := strings.IndexByte(value, '#'); fragment >= 0 {
			value = value[:fragment]
		}
		query := strings.IndexByte(value, '?')
		if query < 0 {
			continue
		}
		for pos := query + 1; pos < len(value); {
			end := len(value)
			if amp := strings.IndexByte(value[pos:], '&'); amp >= 0 {
				end = pos + amp
			}
			if eq := strings.IndexByte(value[pos:end], '='); eq >= 0 {
				values[at[0]+pos+eq+1] = at[0] + end
			}
			pos = end + 1
		}
	}
	return values
}

type configReference struct {
	start, end, valueStart int
}

// Match braces once so nested defaults stay linear in the input size. Only
// ${NAME}, ${NAME:default} and ${NAME:-default} have known reference semantics;
// unknown or malformed syntax receives the ordinary credential protection.
func configReferences(text string) []configReference {
	if !strings.Contains(text, "${") {
		return nil
	}
	ends := map[int]int{}
	var stack []int
	for i := range len(text) {
		switch text[i] {
		case '{':
			stack = append(stack, i)
		case '}':
			if len(stack) > 0 {
				open := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				ends[open] = i + 1
			}
		}
	}
	var out []configReference
	for pos := 0; pos < len(text); {
		at := strings.Index(text[pos:], "${")
		if at < 0 {
			break
		}
		at += pos
		pos = at + 2
		end, ok := ends[at+1]
		if !ok || pos >= end-1 || !referenceLetter(text[pos]) {
			continue
		}
		nameEnd := pos + 1
		for nameEnd < end-1 && (referenceLetter(text[nameEnd]) || text[nameEnd] >= '0' && text[nameEnd] <= '9') {
			nameEnd++
		}
		valueStart := nameEnd
		if nameEnd != end-1 {
			if text[nameEnd] != ':' {
				continue
			}
			valueStart++
			if valueStart < end-1 && text[valueStart] == '-' {
				valueStart++
			}
		}
		out = append(out, configReference{at, end, valueStart})
	}
	return out
}

func referenceLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// Syntax exclusions keep default values detectable. Configured network targets,
// custom terms and referenced values take priority over configuration syntax.
func configSyntaxRanges(text string, files bool) [][2]int {
	var ranges [][2]int
	for _, ref := range configReferences(text) {
		ranges = append(ranges, [2]int{ref.start, ref.valueStart}, [2]int{ref.end - 1, ref.end})
	}
	for _, at := range propertyKey.FindAllStringSubmatchIndex(text, -1) {
		ranges = append(ranges, [2]int{at[2], at[3]})
	}
	if files {
		for _, at := range domain.FindAllStringIndex(text, -1) {
			if strings.HasSuffix(strings.ToLower(text[at[0]:at[1]]), ".properties") && !endpointContext.MatchString(text[max(0, at[0]-256):at[0]]) {
				ranges = append(ranges, [2]int{at[0], at[1]})
			}
		}
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i][0] < ranges[j][0] })
	merged := ranges[:0]
	for _, r := range ranges {
		if len(merged) > 0 && r[0] <= merged[len(merged)-1][1] {
			merged[len(merged)-1][1] = max(merged[len(merged)-1][1], r[1])
		} else {
			merged = append(merged, r)
		}
	}
	return merged
}

func excludeConfigSyntax(text string, spans []Span, model bool) []Span {
	if len(spans) == 0 {
		return spans
	}
	base := configSyntaxRanges(text, false)
	files := configSyntaxRanges(text, true)
	if model {
		// Models can extend a SECRET label across the next assignment key
		// after an existing alias. Keys and separators carry syntax, while
		// their values remain available for independent detection.
		for _, at := range credentials.FindAllStringSubmatchIndex(text, -1) {
			before := strings.TrimRight(text[:at[0]], "\t \r\n\"',;[]{}")
			if protectedBoundary(before, len(before)) {
				files = append(files, [2]int{at[0], at[1]})
			}
		}
		sort.Slice(files, func(i, j int) bool { return files[i][0] < files[j][0] })
		merged := files[:0]
		for _, r := range files {
			if len(merged) > 0 && r[0] <= merged[len(merged)-1][1] {
				merged[len(merged)-1][1] = max(merged[len(merged)-1][1], r[1])
			} else {
				merged = append(merged, r)
			}
		}
		files = merged
	}
	var out []Span
	for _, span := range spans {
		if span.failClosed || span.NetworkTarget || plainKind(span.Kind) == "CUSTOM" || plainKind(span.Kind) == "HOST" || strings.HasPrefix(span.Kind, "REFERENCED:") {
			out = append(out, span)
			continue
		}
		ranges := base
		if model || plainKind(span.Kind) == "DOMAIN" {
			ranges = files
		}
		left := span.Start
		first := sort.Search(len(ranges), func(i int) bool { return ranges[i][1] > left })
		for _, r := range ranges[first:] {
			if r[0] >= span.End {
				break
			}
			if r[0] > left {
				part := span
				part.Start, part.End = left, r[0]
				out = append(out, part)
			}
			left = max(left, r[1])
		}
		if left < span.End {
			span.Start = left
			out = append(out, span)
		}
	}
	return out
}
