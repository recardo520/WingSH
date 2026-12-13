package redact

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

func networkContext(s string, start, end int) bool {
	value := canonicalNetworkTarget(s[start:end])
	// A following assignment delimiter identifies another configuration key.
	if end < len(s) && s[end] == ':' && (end+1 == len(s) || s[end+1] < '0' || s[end+1] > '9') {
		return false
	}
	if !privateDomainName(value) {
		return false
	}
	before := s[max(0, start-256):start]
	if !strings.Contains(before, "://") {
		// Field context only depends on the preceding key and its delimiters.
		// Avoid rescanning a full log window for every ordinary word.
		key := strings.TrimRight(before, "\t \"':=")
		before = before[strings.LastIndexAny(key, "\t \r\n\"'({;,")+1:]
	}
	if endpointContext.MatchString(before) {
		return true
	}
	if end == len(s) || s[end] != ':' {
		return false
	}
	stop := end + 1
	for stop < len(s) && s[stop] >= '0' && s[stop] <= '9' {
		stop++
	}
	return stop > end+1 && boundary(s, start, stop) && !fileContext(s, start, end)
}

// Common system identities and temporary roots carry little identifying
// information on their own. Keep their operational uses, but still protect
// explicit identity fields; custom terms and credential evidence take priority.
func commonHostMetadata(value string) bool {
	switch value {
	case "root", "admin", "ubuntu", "debian", "centos", "ec2-user", "git", "app", "deploy", "user", "www-data", "nobody", "/tmp", "/var/tmp":
		return true
	}
	return false
}

func hostMetadataContext(s string, start, end int) bool {
	line := strings.LastIndexByte(s[:start], '\n') + 1
	if end < len(s) && s[end] == '@' {
		if match := email.FindStringIndex(s[start:]); match != nil && match[0] == 0 {
			// An email-shaped value needs SSH command/prompt evidence before a
			// common local part may override the user's PII policy.
			after := start + match[1]
			return sshIdentityContext.MatchString(s[line:start]) || after+1 < len(s) && s[after] == ':' && strings.ContainsRune("/~$#", rune(s[after+1]))
		}
		return true
	}
	before := strings.ToLower(strings.TrimRight(s[max(line, start-64):start], "\t \"'"))
	before = strings.TrimRight(strings.TrimRight(before, ":="), "\t \"'")
	for _, key := range []string{"user", "username", "remote_user", "login"} {
		if strings.HasSuffix(before, key) {
			at := len(before) - len(key)
			if at == 0 || !referenceLetter(before[at-1]) && !(before[at-1] >= '0' && before[at-1] <= '9') {
				return true
			}
		}
	}
	return false
}

var sshIdentityContext = regexp.MustCompile(`(?:^|[\t ;&|()])(?:ssh|scp|sftp|rsync)[\t ]`)

func primitiveRuleID(kind string) string {
	switch plainKind(kind) {
	case "CUSTOM":
		return "custom-term"
	case "SECRET":
		return "credential-context"
	default:
		return "structured-" + strings.ToLower(plainKind(kind))
	}
}

// A file suffix alone is not a network exception: .dev/.app/.cc also name
// real hosts. Only recognized path/compiler syntax supplies negative evidence.
func fileContext(s string, a, b int) bool {
	value := s[a:b]
	if value == "go.work" || strings.HasPrefix(value, ".env.") || a > 0 && s[a-1] == '.' && strings.HasPrefix(value, "env.") {
		return true
	}
	if sourceSuffix(value) && len(value) > 0 && value[0] >= 'A' && value[0] <= 'Z' {
		return true
	}
	parts := strings.Split(value, ".")
	if len(parts) == 2 && (parts[0] == "System" && (parts[1] == "Net" || parts[1] == "IO") || parts[0] == "java" && parts[1] == "io") {
		return true
	}
	if len(parts) == 2 && len(parts[1]) > 0 && parts[1][0] >= 'A' && parts[1][0] <= 'Z' {
		switch parts[0] {
		case "os", "errors", "logger", "log", "fmt", "strings", "bytes", "io", "http", "net", "time", "filepath":
			return true
		}
	}
	if a > 0 && (s[a-1] == '/' || s[a-1] == '\\') {
		return true
	}
	if sourceSuffix(s[a:b]) && b+1 < len(s) && s[b] == ':' && s[b+1] >= '0' && s[b+1] <= '9' {
		return true
	}
	line := strings.LastIndexByte(s[:a], '\n') + 1
	before := strings.ToLower(strings.TrimSpace(s[line:a]))
	return strings.HasSuffix(before, "filename=") || strings.HasSuffix(before, "file=") || strings.HasSuffix(before, "source=")
}

func (e *Engine) filterExceptions(s string, spans []Span) []Span {
	if len(e.Config.AllowTerms) == 0 {
		return spans
	}
	out := make([]Span, 0, len(spans))
	for _, span := range spans {
		category := Category(span.Kind)
		skip := false
		if category == "pii" || category == "network" {
			for _, term := range e.Config.AllowTerms {
				if term.Category == category && (term.HostID == "" || term.HostID == e.HostID) && (term.Value == s[span.Start:span.End] || category == "network" && canonicalNetworkTarget(term.Value) == canonicalNetworkTarget(s[span.Start:span.End])) {
					skip = true
					break
				}
			}
		}
		if !skip {
			out = append(out, span)
		}
	}
	return out
}

var operationalUUID = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var operationalVersion = regexp.MustCompile(`^v?[0-9]+(?:\.[0-9]+){1,3}(?:[-+][A-Za-z0-9.-]+)?$`)
var operationalID = regexp.MustCompile(`^(?:req_|call_|toolu_|msg_|job_|conn_|term_)[A-Za-z0-9_-]{8,}$`)
var modelAssignment = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.-]*)[\t ]*=[\t ]*("(?:[^"\\\r\n]|\\.)*"|'[^'\r\n]*'|[^;\t \r\n]+)`)

// Context checks constrain model guesses only. Credential rules and user terms
// remain independent, so an ID-shaped password in PASSWORD= is still hidden.
func modelContextAllows(s string, a, b int, kind string) bool {
	if kind == "EMAIL" && inURLAuthority(s, a, b) {
		return false
	}
	if codeSymbolContext(s, a, b) {
		return false
	}
	if kind == "IP" && !knownBoundary(s, a, b, kind) {
		return false
	}
	value := s[a:b]
	if kind == "SECRET" && modelOperationalScalar(s, a, b) {
		return false
	}
	word := func(r rune) bool {
		if (kind == "IP" || kind == "PHONE" || kind == "CARD" || kind == "ID") && unicode.Is(unicode.Han, r) {
			return false
		}
		return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
	}
	if kind != "SECRET" && (a > 0 && !protectedBoundary(s, a) && wordRuneBefore(s, a, word) && wordRuneAfter(s, a, word) || b < len(s) && !protectedBoundary(s, b) && wordRuneBefore(s, b, word) && wordRuneAfter(s, b, word)) {
		return false
	}
	if kind != "SECRET" && (operationalID.MatchString(value) || operationalVersion.MatchString(value) && (kind != "IP" || versionContext(s, a, b))) {
		return false
	}
	if operationalUUID.MatchString(value) {
		line := strings.LastIndexByte(s[:a], '\n') + 1
		before := strings.ToLower(strings.TrimSpace(s[line:a]))
		for _, key := range []string{"request_id=", "trace_id=", "span_id=", "job_id="} {
			if strings.HasSuffix(before, key) {
				return false
			}
		}
	}
	if kind == "PERSON" && (strings.ContainsAny(value, "/\\@0123456789") || strings.HasPrefix(value, "--")) {
		return false
	}
	if (kind == "ACCOUNT" || kind == "PHONE") && strings.Contains(value, ".") {
		return false
	}

	return true
}

var operationalScalarPrefix = regexp.MustCompile(`(?:^|[\t \r\n{,])["']?([A-Za-z_][A-Za-z0-9_]*)["']?[\t ]*[:=][\t ]*["']?$`)

// Numeric/bool operational fields are negative model evidence, not credential
// exceptions. Explicit credential rules and configured terms stay independent.
func modelOperationalScalar(s string, a, b int) bool {
	if m := operationalScalarPrefix.FindStringSubmatch(s[max(0, a-128):a]); m != nil && safeOperationalValue(normalizeCredentialName(m[1]), s[a:b]) {
		return true
	}
	// A model may associate a preceding mysql command with unrelated -p
	// arguments. Attached -p credentials require actual MySQL command context.
	if a >= 2 && s[a-2:a] == "-p" {
		credential := false
		cliCredentialRanges(s, func(start, end int) { credential = credential || start <= a && end >= b })
		return !credential
	}
	if !safeOperationalValue("port", s[a:b]) {
		return false
	}
	line := strings.LastIndexByte(s[:a], '\n') + 1
	words := cliWords(s[line:])
	command := ""
	for i, word := range words {
		if word.separator {
			command = ""
			continue
		}
		start, end := scalarBounds(s, line+word.start, line+word.end)
		value := s[start:end]
		if command == "" {
			command = value[strings.LastIndexByte(value, '/')+1:]
		}
		if start != a || end != b || i == 0 {
			continue
		}
		previous := words[i-1]
		flag := s[line+previous.start : line+previous.end]
		return command == "ssh" && flag == "-p" || command == "redis-cli" && flag == "-p" || (command == "mysql" || command == "mariadb") && flag == "-P"
	}
	return false
}
func wordRuneBefore(s string, at int, test func(rune) bool) bool {
	r, _ := utf8.DecodeLastRuneInString(s[:at])
	return test(r)
}
func wordRuneAfter(s string, at int, test func(rune) bool) bool {
	r, _ := utf8.DecodeRuneInString(s[at:])
	return test(r)
}

// Shrink a model's broad SECRET guess only when its entire text parses as a
// list of assignments. Unknown values remain protected; only keys, delimiters
// and bounded operational numeric/bool values can be excluded.
func modelAssignmentParts(s string, span Span) []Span {
	if span.Kind != "SECRET" {
		return []Span{span}
	}
	text := s[span.Start:span.End]
	matches := modelAssignment.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return []Span{span}
	}
	pos := 0
	for _, m := range matches {
		if strings.Trim(text[pos:m[0]], " ;\t\r\n") != "" {
			return []Span{span}
		}
		pos = m[1]
	}
	if strings.Trim(text[pos:], " ;\t\r\n") != "" {
		return []Span{span}
	}
	out := []Span{}
	for _, m := range matches {
		name := normalizeCredentialName(text[m[2]:m[3]])
		value := text[m[4]:m[5]]
		if !credentialField(name) && safeOperationalValue(name, value) {
			continue
		}
		a, b := m[4], m[5]
		if b-a >= 2 && (text[a] == '"' && text[b-1] == '"' || text[a] == '\'' && text[b-1] == '\'') {
			a++
			b--
		}
		if a < b {
			part := span
			part.Start, part.End = span.Start+a, span.Start+b
			out = append(out, part)
		}
	}
	return out
}
func safeOperationalValue(name, value string) bool {
	switch name {
	case "timeout", "timeout_ms", "port", "retries", "count", "status", "status_code", "version", "enabled":
	default:
		return false
	}
	value = strings.Trim(value, "\"'")
	if value == "true" || value == "false" {
		return true
	}
	if operationalVersion.MatchString(value) {
		return true
	}
	if value == "" {
		return false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return false
		}
	}
	return len(value) <= 10
}

func sourceSuffix(value string) bool {
	switch strings.ToLower(value[strings.LastIndexByte(value, '.')+1:]) {
	case "go", "rs", "cc", "c", "h", "cpp", "js", "ts", "tsx", "jsx", "py", "java", "swift", "m", "mm":
		return true
	}
	return false
}

func protectedBoundary(s string, at int) bool {
	if strings.HasPrefix(s[at:], AliasPrefix) {
		return true
	}
	left := s[max(0, at-MaxAliasBytes):at]
	match := aliasPattern.FindStringIndex(left)
	return match != nil && match[1] == len(left)
}

func workingDirectoryValue(value string) bool {
	value = strings.Trim(value, "\"'")
	return strings.HasPrefix(value, "/") || len(value) >= 3 && value[1] == ':' && (value[2] == '/' || value[2] == '\\')
}

// A four-component address remains protected unless its surrounding syntax
// explicitly identifies a software version. Bare 1.2.3.4 is still an address.
func versionContext(s string, a, b int) bool {
	start := a
	for start > 0 && !strings.ContainsRune(" \t\r\n\"'", rune(s[start-1])) {
		start--
	}
	prefix := strings.ToLower(s[start:a])
	for _, key := range []string{"version=", "version:", "nginx/", "linux/", "kernel/"} {
		if strings.HasSuffix(prefix, key) {
			return true
		}
	}
	before := strings.ToLower(strings.TrimSpace(s[max(0, a-32):a]))
	for _, key := range []string{"linux", "kernel", "version", "nginx"} {
		if before == key || strings.HasSuffix(before, " "+key) {
			return true
		}
	}
	return prefix == "v" || strings.HasPrefix(s[b:], "-rc") || strings.HasPrefix(s[b:], "-beta") || strings.HasPrefix(s[b:], "-alpha")
}
