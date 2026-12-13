package redact

import (
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var authScheme = regexp.MustCompile(`(?i)^(?:bearer|basic)[\t ]+`)
var arrayCredential = regexp.MustCompile(`(?i)["']([a-z0-9_][a-z0-9_.-]*)["'][\t ]*(?:\][\t ]*=|=>)[\t ]*`)
var escapedJSONCredential = regexp.MustCompile(`(?i)\\"([a-z0-9_][a-z0-9_.-]*)\\"[\t ]*:[\t ]*\\"`)
var xmlCredential = regexp.MustCompile(`(?i)<([a-z_][a-z0-9_.:-]*)[\t ]*>([^<]*|<!\[CDATA\[[\s\S]*?\]\]>)</([a-z_][a-z0-9_.:-]*)[\t ]*>`)
var chineseCredential = regexp.MustCompile(`(?:密码|口令|令牌|密钥)[\t ]*[:：=][\t ]*`)

func emailValueStart(s string, a, b int) int {
	if at := strings.IndexByte(s[a:b], '='); at >= 0 {
		name := normalizeCredentialName(s[a : a+at])
		if name == "email" || strings.HasSuffix(name, "_email") {
			return a + at + 1
		}
	}
	return a
}

// Han prose commonly adjoins structured addresses and numbers without spaces.
// Keep other identifier characters significant so a match cannot cut an ASCII
// identifier or a longer number. Names and free-form PII use stricter boundaries.
func structuredBoundary(s string, a, b int) bool {
	word := func(r rune) bool {
		return !unicode.Is(unicode.Han, r) && (unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_')
	}
	return (a == 0 || !wordRuneBefore(s, a, word)) && (b == len(s) || !wordRuneAfter(s, b, word))
}

// URL labels from a model do not make ordinary query values confidential.
// Encoded keys are decoded only for classification; source bytes stay intact.
func sensitiveQueryKey(key string) bool {
	name := normalizeCredentialName(key)
	return credentialField(name) || name == "key" || name == "session" || name == "session_id" || name == "sid" || name == "signature" || name == "sign"
}

func syntaxCredentialSpans(s string) []Span {
	var out []Span
	add := func(a, b int) {
		a, b = scalarBounds(s, a, b)
		if a < b {
			out = append(out, Span{Start: a, End: b, Kind: "SECRET", RuleID: "credential-context"})
		}
	}
	// One JSON string-escaping layer is supported without changing source bytes.
	// Runs of three backslashes encode a quote inside the value; they must not
	// terminate protection early. Arbitrary recursive decoding is not attempted.
	for _, m := range escapedJSONCredential.FindAllStringSubmatchIndex(s, -1) {
		if !credentialField(normalizeCredentialName(s[m[2]:m[3]])) {
			continue
		}
		for i := m[1]; i < len(s) && s[i] != '\n' && s[i] != '\r'; i++ {
			if s[i] != '"' {
				continue
			}
			j := i
			for j > m[1] && s[j-1] == '\\' {
				j--
			}
			if (i-j)%4 == 1 {
				if j > m[1] {
					out = append(out, Span{Start: m[1], End: i - 1, Kind: "SECRET", RuleID: "credential-json-escaped"})
				}
				break
			}
		}
	}
	for _, m := range arrayCredential.FindAllStringSubmatchIndex(s, -1) {
		if credentialField(normalizeCredentialName(s[m[2]:m[3]])) {
			if value := credentialValue.FindStringIndex(s[m[1]:]); value != nil {
				add(m[1]+value[0], m[1]+value[1])
			}
		}
	}
	for _, m := range chineseCredential.FindAllStringIndex(s, -1) {
		if value := credentialValue.FindStringIndex(s[m[1]:]); value != nil {
			a, b := m[1]+value[0], m[1]+value[1]
			if s[a] != '\'' && s[a] != '"' {
				if at := strings.IndexAny(s[a:b], "，。；！？"); at >= 0 {
					b = a + at
				}
			}
			add(a, b)
		}
	}
	for _, m := range urlCandidate.FindAllStringIndex(s, -1) {
		raw := trimURLPunctuation(s[m[0]:m[1]])
		u, err := url.Parse(raw)
		if err != nil || !strings.EqualFold(u.Scheme, "https") || u.User != nil {
			continue
		}
		// A Feishu/Lark bot webhook's final path component is its credential.
		// Restrict the origin and route rather than masking arbitrary URL paths.
		if !strings.EqualFold(u.Host, "open.feishu.cn") && !strings.EqualFold(u.Host, "open.larksuite.com") {
			continue
		}
		const prefix = "/open-apis/bot/v2/hook/"
		p := u.EscapedPath()
		if strings.HasPrefix(p, prefix) && len(p) > len(prefix) && !strings.Contains(p[len(prefix):], "/") {
			start := strings.Index(raw, "://") + 3 + len(u.Host) + len(prefix)
			add(m[0]+start, m[0]+start+len(p)-len(prefix))
		}
	}
	// XML credentials retain their tags so Maven settings remain understandable.
	// Restrict matching to paired credential elements, not arbitrary XML text.
	for _, m := range xmlCredential.FindAllStringSubmatchIndex(s, -1) {
		name := s[m[2]:m[3]]
		if name != s[m[6]:m[7]] {
			continue
		}
		if at := strings.LastIndexByte(name, ':'); at >= 0 {
			name = name[at+1:]
		}
		if credentialField(normalizeCredentialName(name)) {
			a, b := m[4], m[5]
			if strings.HasPrefix(s[a:b], "<![CDATA[") {
				a, b = a+9, b-3
			}
			if a < b {
				out = append(out, Span{Start: a, End: b, Kind: "SECRET", RuleID: "credential-xml"})
			}
		}
	}
	cliCredentialRanges(s, add)
	return out
}

func cliCredentialRanges(s string, add func(int, int)) {
	command := ""
	words := cliWords(s)
	for i := 0; i < len(words); i++ {
		w := words[i]
		if w.separator {
			command = ""
			continue
		}
		a, b := scalarBounds(s, w.start, w.end)
		value := s[a:b]
		switch path.Base(value) {
		case "mysql", "mariadb", "redis-cli", "curl":
			command = path.Base(value)
			continue
		}
		// MySQL -p takes an attached password; a separated -p prompts instead.
		if (command == "mysql" || command == "mariadb") && strings.HasPrefix(value, "-p") && !strings.HasPrefix(value, "--") && len(value) > 2 {
			add(a+2, b)
			continue
		}
		if command == "redis-cli" && strings.HasPrefix(value, "--pass=") {
			add(a+len("--pass="), b)
			continue
		}
		passwordFlag := value == "--password" || value == "--token" || value == "--secret" || value == "--api-key" || command == "redis-cli" && (value == "-a" || value == "--pass")
		basicFlag := command == "curl" && (value == "-u" || value == "--user" || value == "--proxy-user" || value == "-U")
		if (!passwordFlag && !basicFlag) || i+1 >= len(words) || words[i+1].separator {
			continue
		}
		next := words[i+1]
		a, b = scalarBounds(s, next.start, next.end)
		if a == b || strings.HasPrefix(s[a:b], "-") {
			continue
		}
		if basicFlag {
			colon := strings.IndexByte(s[a:b], ':')
			if colon < 0 {
				continue
			}
			a += colon + 1
		}
		add(a, b)
		i++
	}
}

func scalarBounds(s string, a, b int) (int, int) {
	if b-a >= 2 && (s[a] == '"' && s[b-1] == '"' || s[a] == '\'' && s[b-1] == '\'') {
		return a + 1, b - 1
	}
	return a, b
}

type cliWord struct {
	start, end int
	separator  bool
}

// A literal lexer, not a shell evaluator. Retain byte offsets and quoted spaces,
// and reset command context at shell operators or physical line boundaries.
func cliWords(s string) []cliWord {
	var out []cliWord
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == '\n' || r == '\r' || strings.ContainsRune(";|&()<>`", r) {
			out = append(out, cliWord{i, i + size, true})
			i += size
			continue
		}
		if unicode.IsSpace(r) {
			i += size
			continue
		}
		start, quote := i, byte(0)
		for i < len(s) {
			c := s[i]
			if c == '\n' || c == '\r' {
				break
			}
			if c == '\\' && quote != '\'' && i+1 < len(s) && s[i+1] != '\n' && s[i+1] != '\r' {
				i += 2
				continue
			}
			if c == quote {
				quote = 0
			} else if quote == 0 {
				if c == '\'' || c == '"' {
					quote = c
				} else if c == ' ' || c == '\t' || c == '\v' || c == '\f' || strings.ContainsRune(";|&()<>`", rune(c)) {
					break
				}
			}
			i++
		}
		out = append(out, cliWord{start, i, false})
	}
	return out
}

// Table context belongs to one output channel. Exact header names determine
// which cells carry PII; delimiter changes and unrelated output end the table.
// The retained state contains column metadata only, never prior row values.
type tablePIIState struct {
	delimiter string
	columns   int
	phones    []bool
}

func (state *tablePIIState) spans(text string) []Span {
	var spans []Span
	offset := 0
	for _, line := range strings.SplitAfter(text, "\n") {
		if line == "" {
			continue
		}
		row := strings.TrimSpace(line)
		if row == "" {
			*state = tablePIIState{}
			offset += len(line)
			continue
		}
		header := false
		for _, delimiter := range []string{"|", "\t"} {
			cells := strings.Split(row, delimiter)
			if len(cells) < 3 || len(cells) > 128 {
				continue
			}
			phones := make([]bool, len(cells))
			valid, found := true, false
			for i, cell := range cells {
				name := strings.ToLower(strings.TrimSpace(cell))
				if name == "" && (i == 0 || i == len(cells)-1) {
					continue
				}
				for _, r := range name {
					if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
						valid = false
						break
					}
				}
				first, _ := utf8.DecodeRuneInString(name)
				if name == "" || !unicode.IsLetter(first) && first != '_' {
					valid = false
				}
				switch name {
				case "phone", "mobile", "tel", "phone_number", "mobile_phone", "手机号", "手机", "电话":
					phones[i] = true
					found = true
				}
			}
			if valid && found {
				state.delimiter = delimiter
				state.columns = len(cells)
				state.phones = phones
				header = true
				break
			}
		}
		if !header && state.delimiter != "" {
			cells := strings.Split(line, state.delimiter)
			if len(cells) != state.columns {
				// mysql's +---+ table border can occur between its header and rows.
				if strings.Trim(row, "+-: ") == "" && strings.Contains(row, "-") {
					offset += len(line)
					continue
				}
				*state = tablePIIState{}
			} else {
				cellOffset := 0
				for i, cell := range cells {
					if state.phones[i] {
						for _, at := range phone.FindAllStringIndex(cell, -1) {
							if structuredBoundary(cell, at[0], at[1]) {
								spans = append(spans, Span{Start: offset + cellOffset + at[0], End: offset + cellOffset + at[1], Kind: "PHONE", RuleID: "structured-phone-table"})
							}
						}
					}
					cellOffset += len(cell) + len(state.delimiter)
				}
			}
		}
		offset += len(line)
	}
	return spans
}
