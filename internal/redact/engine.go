package redact

import (
	"context"
	"encoding/base64"
	"math"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
	"wingsh/internal/protocol"
)

func regexpPlaceholder() *regexp.Regexp {
	return regexp.MustCompile(`<(?:SECRET|IP|DOMAIN|EMAIL|PHONE|ID|CARD|PERSON|ADDRESS|DATE|ACCOUNT|URL)_[0-9]+>|<REDACTED_[A-Z_]+>`)
}

// The unified rule scanner owns vendor/generic credential detection. These patterns provide
// SSH stream framing, explicit credential-field protection and PII/network
// detection outside the upstream repository-scanning contract.
var (
	pemStart        = regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*KEY-----`)
	credentials     = regexp.MustCompile(`(?i)["']?([a-z0-9_][a-z0-9_.-]*)["']?[\t ]*[:=][\t ]*`)
	credentialValue = regexp.MustCompile(`^("(?:[^"\\\r\n]|\\[^\r\n])*"|'(?:[^'\\\r\n]|\\[^\r\n])*'|[^\s,;}"']+)`)
	auth            = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+([a-z0-9_+/=.-]+)`)
	dsn             = regexp.MustCompile(`(?i)\b(?:postgres(?:ql)?|mysql|mongodb(?:\+srv)?|redis|amqps?|https?)://[^\s/@]+:([^\s/@]+)@`)
	cookie          = regexp.MustCompile(`(?im)^(?:cookie|set-cookie)\s*:\s*([^\r\n]+)`)
	email           = regexp.MustCompile(`[A-Za-z0-9.!#$%&'*+/=?^_` + "`" + `{|}~-]+@[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?\.[A-Za-z]{2,63}`)
	ipv4            = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)
	ipv6            = regexp.MustCompile(`[0-9A-Fa-f]*:[0-9A-Fa-f:.%]+`)
	domain          = regexp.MustCompile(`(?i)\b(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+(?:[a-z]{2,63})\b`)
	phone           = regexp.MustCompile(`(?:\+?86[ -]?)?1[3-9][0-9]{9}`)
	identity        = regexp.MustCompile(`[1-9][0-9]{16}[0-9Xx]`)
	card            = regexp.MustCompile(`[0-9]{13,19}`)
	endpointContext = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]*://[^\s/?#]*|(?:^|[\t \r\n"'({;,])(?:(?:host(?:name)?|domain|server|proxy_pass)[\t ]*[:=][\t ]*|server_name[\t ]+)["']?)$`)
)

type Engine struct {
	aliasUse              *AliasUse
	report                *RedactReport
	reportEngine          string
	reportRuleID          string
	reportScore           float32
	reportWeak            bool
	HostID                string
	Config                Config
	Map                   *Mapper
	Detector              Detector
	networkTargets        map[string]struct{}
	networkTargetPattern  *regexp.Regexp
	HiddenExtras          []string
	diagnosticAliasHosts  map[string]string
	diagnosticTargetHosts map[string]string
	diagnosticHidden      *knownIndex
}

func New(c Config, m *Mapper) *Engine {
	if m == nil {
		m = &Mapper{}
	}
	return &Engine{Config: c, Map: m}
}

func (e *Engine) knownSpans(s string) []Span {
	k, _ := e.Map.knownSnapshot()
	return e.knownSpansWith(s, k)
}

func (e *Engine) knownSpansWith(s string, k *knownIndex) []Span {
	var out []Span
	for _, v := range k.scan(s, true) {
		kind := plainKind(v.Kind)
		// Referenced credentials remain hidden to prevent reflection after an
		// accepted restore. PII/network still follow their explicit switches.
		if (!e.Config.HideHostMeta && kind == "HOST") || (!e.Config.Network && Category(kind) == "network") || (!e.Config.PII && Category(kind) == "pii") || (!e.Config.Secrets && kind == "SECRET" && !strings.HasPrefix(v.Kind, "REFERENCED:")) {
			continue
		}
		if kind == "HOST" && commonHostMetadata(s[v.Start:v.End]) && !hostMetadataContext(s, v.Start, v.End) {
			continue
		}
		if kind == "EMAIL" && inURLAuthority(s, v.Start, v.End) {
			continue
		}
		if kind == "DOMAIN" {
			// Historical network mappings remain restorable, but current policy
			// decides whether their original literals should still be hidden.
			v.NetworkTarget = e.isNetworkTarget(s[v.Start:v.End])
			if !v.NetworkTarget && !inferredDomain(s, v.Start, v.End) {
				continue
			}
		}
		if kind == "IP" && versionContext(s, v.Start, v.End) && !e.isNetworkTarget(s[v.Start:v.End]) {
			continue
		}
		out = append(out, v)
	}
	return e.filterExceptions(s, excludeConfigSyntax(s, withoutProtected(s, out), false))
}

func (e *Engine) Spans(s string) []Span {
	out := e.knownSpans(s)
	references := map[int]configReference{}
	for _, ref := range configReferences(s) {
		references[ref.start] = ref
	}
	add := func(start, end int, kind string) {
		if end > start {
			out = append(out, Span{Start: start, End: end, Kind: kind, NetworkTarget: networkKind(kind) && e.isNetworkTarget(s[start:end]), RuleID: primitiveRuleID(kind)})
		}
	}
	for _, term := range e.Config.CustomTerms {
		for offset := 0; offset < len(s); {
			at := strings.Index(s[offset:], term)
			if at < 0 {
				break
			}
			at += offset
			add(at, at+len(term), "CUSTOM")
			offset = at + len(term)
		}
	}
	if e.diagnosticHidden != nil {
		for _, span := range e.diagnosticHidden.scan(s, false) {
			term := s[span.Start:span.End]
			if !commonHostMetadata(term) || hostMetadataContext(s, span.Start, span.End) {
				add(span.Start, span.End, "HOST")
			}
		}
	} else {
		for _, term := range e.HiddenExtras {
			if term == "" {
				continue
			}
			for offset := 0; offset < len(s); {
				at := strings.Index(s[offset:], term)
				if at < 0 {
					break
				}
				at += offset
				if knownBoundary(s, at, at+len(term), "HOST") && (!commonHostMetadata(term) || hostMetadataContext(s, at, at+len(term))) {
					add(at, at+len(term), "HOST")
				}
				offset = at + len(term)
			}
		}
	}
	if e.Config.Secrets {
		out = append(out, credentialSpans(s)...)
		out = append(out, syntaxCredentialSpans(s)...)
		queryValues := credentialQueryValues(s)
		for pos := 0; pos < len(s); {
			m := pemStart.FindStringIndex(s[pos:])
			if m == nil {
				break
			}
			start := pos + m[0]
			end := len(s)
			if blockEnd := pemBlockEnd(s[pos:], m); blockEnd >= 0 {
				end = pos + blockEnd
			}
			add(start, end, "SECRET")
			pos = end
		}
		for _, m := range credentials.FindAllStringSubmatchIndex(s, -1) {
			name := normalizeCredentialName(s[m[2]:m[3]])
			field := name
			for _, suffix := range []string{"_min_length", "_max_length", "_length"} {
				if strings.HasSuffix(field, suffix) {
					field = strings.TrimSuffix(field, suffix)
					break
				}
			}
			if !credentialField(field) {
				continue
			}
			valueStart := m[1]
			if valueStart < len(s) && s[valueStart] == '>' {
				// PHP's => delimiter is handled by the array credential rule.
				continue
			}
			// Preserve standard HTTP authentication schemes; the payload alone
			// is a credential. Other authorization formats keep full protection.
			if name == "authorization" || strings.HasSuffix(name, "_authorization") {
				if at := authScheme.FindStringIndex(s[valueStart:]); at != nil {
					valueStart += at[1]
				}
			}
			// Quoted JSON/YAML scalar values may start on the next line. Keep
			// that explicit syntax without treating an empty assignment's next
			// configuration key as its value.
			if m[2] > m[0] && strings.ContainsAny(s[m[2]-1:m[2]], "\"'") && strings.Contains(s[m[3]:m[1]], ":") {
				next := strings.TrimLeft(s[valueStart:], "\t \r\n")
				if len(next) > 0 && (next[0] == '"' || next[0] == '\'') {
					valueStart = len(s) - len(next)
				}
			}
			value := credentialValue.FindStringIndex(s[valueStart:])
			if value == nil {
				continue
			}
			start, end := valueStart+value[0], valueStart+value[1]
			if valueStart != m[1] && strings.HasPrefix(strings.TrimLeft(s[end:], "\t "), ":") {
				continue
			}
			if queryEnd, ok := queryValues[start]; ok {
				end = min(end, queryEnd)
			}
			// Quotes belong to the surrounding JSON/config syntax, not the secret.
			// Keep them so the redacted log remains parseable and round-trippable.
			if end-start >= 2 && (s[start] == '"' && s[end-1] == '"' || s[start] == '\'' && s[end-1] == '\'') {
				start++
				end--
			}
			if name == "authorization" || strings.HasSuffix(name, "_authorization") {
				if at := authScheme.FindStringIndex(s[start:end]); at != nil {
					start += at[1]
				}
			}
			if s[m[2]:m[3]] == "PWD" && workingDirectoryValue(s[start:end]) {
				continue
			}
			// The regexp stops at '}'. A complete reference can contain nested
			// defaults; protect every literal default, preserving its syntax.
			if ref, ok := references[start]; ok {
				end = max(end, ref.end)
			}
			if field != name {
				// Only bounded numeric length metadata is exempt. A numeric password
				// or an arbitrary value named *_length is still protected.
				if n, err := strconv.ParseUint(s[start:end], 10, 32); err == nil && n <= 1<<20 {
					continue
				}
			}
			add(start, end, "SECRET")
		}
		for _, r := range []*regexp.Regexp{auth, dsn, cookie} {
			for _, m := range r.FindAllStringSubmatchIndex(s, -1) {
				// Standalone "Basic <word>" in English prose (e.g., "Basic authentication",
				// "Basic configuration") is not an HTTP Basic credential. Authorization
				// headers remain protected independently by the credential field rule above.
				if r == auth && strings.EqualFold(strings.TrimSpace(s[m[0]:m[2]]), "basic") && !looksLikeBasicCredential(s[m[2]:m[3]]) {
					continue
				}
				add(m[2], m[3], "SECRET")
			}
		}

	}
	if e.Config.PII {
		authorities := urlAuthorityRanges(s)
		for _, m := range email.FindAllStringIndex(s, -1) {
			authorityEmail := false
			for _, authority := range authorities {
				if m[0] >= authority[0] && m[1] <= authority[1] {
					authorityEmail = true
					break
				}
			}
			if authorityEmail {
				continue
			}
			start := emailValueStart(s, m[0], m[1])
			add(start, m[1], "EMAIL")
		}
	}
	if e.Config.Network || e.Config.HideHostMeta {
		for _, m := range ipv4.FindAllStringIndex(s, -1) {
			if a, err := netip.ParseAddr(s[m[0]:m[1]]); err == nil && knownBoundary(s, m[0], m[1], "IP") && (!versionContext(s, m[0], m[1]) || e.isNetworkTarget(s[m[0]:m[1]])) && !a.IsLoopback() && !a.IsUnspecified() {
				if e.Config.HideHostMeta && e.isNetworkTarget(s[m[0]:m[1]]) {
					add(m[0], m[1], "HOST")
				} else if e.Config.Network {
					add(m[0], m[1], "IP")
				}
			}
		}
		for _, m := range ipv6.FindAllStringIndex(s, -1) {
			value := s[m[0]:m[1]]
			if a, err := netip.ParseAddr(value); err == nil && knownBoundary(s, m[0], m[1], "IP") && !a.Unmap().IsLoopback() && !a.Unmap().IsUnspecified() {
				if e.Config.HideHostMeta && e.isNetworkTarget(s[m[0]:m[1]]) {
					add(m[0], m[1], "HOST")
				} else if e.Config.Network {
					add(m[0], m[1], "IP")
				}
			}
		}
		if e.networkTargetPattern != nil {
			for _, m := range e.networkTargetPattern.FindAllStringIndex(s, -1) {
				if knownBoundary(s, m[0], m[1], "DOMAIN") {
					kind := "DOMAIN"
					if e.Config.HideHostMeta {
						kind = "HOST"
					}
					out = append(out, Span{Start: m[0], End: m[1], Kind: kind, NetworkTarget: true, RuleID: primitiveRuleID(kind)})
				}
			}
		}
		if e.Config.Network {
			for _, m := range hostnameCandidate.FindAllStringIndex(s, -1) {
				if knownBoundary(s, m[0], m[1], "DOMAIN") && inferredDomain(s, m[0], m[1]) {
					add(m[0], m[1], "DOMAIN")
				}
			}
		}
	}
	if e.Config.Network || e.Config.Secrets || e.Config.PII || e.Config.HideHostMeta {
		for _, m := range urlCandidate.FindAllStringIndex(s, -1) {
			out = append(out, e.urlSpans(s[m[0]:m[1]], m[0], false)...)
		}
	}

	if e.Config.PII {
		var table tablePIIState
		out = append(out, table.spans(s)...)
		for _, m := range phone.FindAllStringIndex(s, -1) {
			if structuredBoundary(s, m[0], m[1]) && (strings.HasPrefix(s[m[0]:m[1]], "+86") || piiContext(s, m[0], "手机", "电话", "phone", "mobile", "tel", "contact")) {
				add(m[0], m[1], "PHONE")
			}
		}
		for _, m := range identity.FindAllStringIndex(s, -1) {
			if structuredBoundary(s, m[0], m[1]) && idValid(s[m[0]:m[1]]) && piiContext(s, m[0], "身份证", "identity", "id_card", "idcard") {
				add(m[0], m[1], "ID")
			}
		}
		for _, m := range card.FindAllStringIndex(s, -1) {
			if structuredBoundary(s, m[0], m[1]) && luhn(s[m[0]:m[1]]) && piiContext(s, m[0], "银行卡", "卡号", "card", "account") {
				add(m[0], m[1], "CARD")
			}
		}
	}
	return e.filterExceptions(s, excludeConfigSyntax(s, withoutProtected(s, out), false))
}

// Explicit credential values must remain protected even when short or low
// entropy. Match complete field components so token_count/secret_enabled are
// not mistaken for credential values merely for containing those words.
func credentialField(name string) bool {
	for _, suffix := range []string{"password", "passwd", "pwd", "token", "secret", "apikey", "api_key", "access_key", "access_key_id", "private_key", "secret_key", "credential", "credentials", "authorization", "cookie", "set_cookie", "appsecret", "clientsecret", "sessionkey", "secretid", "secretkey", "session_key", "secret_id", "encoding_aes_key", "encodingaeskey", "apiv3_key", "api_v3_key", "apiv3key", "mch_key", "app_key", "tls_key"} {
		if name == suffix || strings.HasSuffix(name, "_"+suffix) {
			return true
		}
	}
	return false
}

// Split camel/Pascal case before folding case, including acronym boundaries
// (EncodingAESKey -> encoding_aes_key). Compact aliases are explicit above;
// substring matching would also hide token_count or secret_enabled.
func normalizeCredentialName(name string) string {
	var b strings.Builder
	upper := func(c byte) bool { return c >= 'A' && c <= 'Z' }
	lower := func(c byte) bool { return c >= 'a' && c <= 'z' }
	for i := range len(name) {
		c := name[i]
		if upper(c) {
			if i > 0 && (lower(name[i-1]) || name[i-1] >= '0' && name[i-1] <= '9' || upper(name[i-1]) && i+1 < len(name) && lower(name[i+1])) {
				b.WriteByte('_')
			}
			c += 'a' - 'A'
		} else if c == '-' || c == '.' {
			c = '_'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func pemBlockEnd(s string, begin []int) int {
	marker := strings.Replace(s[begin[0]:begin[1]], "BEGIN", "END", 1)
	at := strings.Index(s[begin[1]:], marker)
	if at < 0 {
		return -1
	}
	return begin[1] + at + len(marker)
}
func boundary(s string, a, b int) bool {
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }
	if a > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:a])
		if word(r) {
			return false
		}
	}
	if b < len(s) {
		r, _ := utf8.DecodeRuneInString(s[b:])
		if word(r) {
			return false
		}
	}
	return true
}
func piiContext(s string, start int, keys ...string) bool {
	line := strings.LastIndexByte(s[:start], '\n') + 1
	before := strings.ToLower(s[max(line, start-64):start])
	for _, k := range keys {
		if strings.Contains(before, k) {
			return true
		}
	}
	return false
}
func idValid(s string) bool {
	weights := []int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	sum := 0
	for i, w := range weights {
		sum += int(s[i]-'0') * w
	}
	return strings.ToUpper(s[17:]) == string("10X98765432"[sum%11])
}
func luhn(s string) bool {
	sum := 0
	for i := len(s) - 1; i >= 0; i-- {
		n := int(s[i] - '0')
		if (len(s)-1-i)%2 == 1 {
			n *= 2
			if n > 9 {
				n -= 9
			}
		}
		sum += n
	}
	return sum > 0 && sum%10 == 0
}

func (e *Engine) Replace(s string, spans []Span) string {
	e, release := e.scopeAliases()
	defer release()
	// Priority decides the label; unioning overlaps ensures a lower-priority
	// detector cannot leave a suffix of a higher-priority match exposed.
	spans = mergeSpans(withoutProtected(s, spans))
	var b strings.Builder
	pos := 0
	for _, v := range spans {
		if v.Start < pos || v.End > len(s) {
			continue
		}
		b.WriteString(s[pos:v.Start])
		b.WriteString(e.detectedAlias(detection{Span: v, engine: "rule", strong: true}, s[v.Start:v.End]))
		pos = v.End
	}
	b.WriteString(s[pos:])
	return b.String()
}
func mergeSpans(spans []Span) []Span {
	sort.SliceStable(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	out := []Span{}
	for _, v := range spans {
		if len(out) > 0 && v.Start < out[len(out)-1].End {
			out[len(out)-1].End = max(out[len(out)-1].End, v.End)
			out[len(out)-1].failClosed = out[len(out)-1].failClosed || v.failClosed
			if kindPriority(v.Kind) > kindPriority(out[len(out)-1].Kind) || kindPriority(v.Kind) == kindPriority(out[len(out)-1].Kind) && knownKind(out[len(out)-1].Kind) && !knownKind(v.Kind) {
				out[len(out)-1].Kind = v.Kind
				if v.RuleID != "" {
					out[len(out)-1].RuleID = v.RuleID
				}
			}
		} else {
			out = append(out, v)
		}
	}
	return out
}
func (e *Engine) Text(s string) string { s = StripANSI(s); return e.Replace(s, e.Spans(s)) }

// Discard terminal control payloads (including OSC links), not just SGR colors.
// StripANSIChunk retains incomplete escape sequences across network frames.
func StripANSIChunk(s string, state *byte) string { return stripANSI(s, state) }

func StripANSI(s string) string { state := byte(0); return stripANSI(s, &state) }
func stripANSI(s string, saved *byte) string {
	return stripANSIProjected(s, saved, nil)
}
func stripANSIProjected(s string, saved *byte, offsets *[]int) string {
	var b strings.Builder
	state := *saved
	for i := 0; i < len(s); i++ {
		c := s[i]
		// UTF-8 encoded C1 controls occur in decoded logs as well as ESC forms.
		if c == 0xc2 && i+1 < len(s) && s[i+1] >= 0x80 && s[i+1] <= 0x9f {
			i++
			c = s[i]
			switch c {
			case 0x9b:
				state = 2
			case 0x9d, 0x90, 0x9e, 0x9f:
				state = 3
			case 0x9c:
				state = 0
			}
			continue
		}
		switch state {
		case 0:
			if c == 0x1b {
				state = 1
			} else if (c >= 32 && c != 127) || c == '\n' || c == '\t' || offsets != nil && c == '\r' && i+1 < len(s) && s[i+1] == '\n' {
				b.WriteByte(c)
				if offsets != nil {
					*offsets = append(*offsets, i)
				}
			}
		case 1:
			switch c {
			case '[':
				state = 2
			case ']', 'P', '^', '_':
				state = 3
			default:
				state = 0
			}
		case 2:
			if c >= 0x40 && c <= 0x7e {
				state = 0
			}
		case 3:
			if c == 7 {
				state = 0
			} else if c == 0x1b {
				state = 4
			}
		case 4:
			if c == '\\' {
				state = 0
			} else {
				state = 3
			}
		}
	}
	*saved = state
	return b.String()
}

// The model reads the original text first. Rules supplement its detections;
// both sets of byte ranges are merged before a single replacement pass.
func (e *Engine) Filter(ctx context.Context, s string) (string, error) {
	s = StripANSI(s)
	spans, err := e.detect(ctx, s)
	if err != nil {
		return "", err
	}
	return e.replaceDetected(s, spans), nil
}
func (e *Engine) modelSpans(ctx context.Context, s string) ([]Span, error) {
	if e.Detector == nil {
		return nil, protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "本地隐私模型未就绪；请修复模型或切回 rules")
	}
	protected := protectedRanges(s)
	input, projection := compactModelInput(s, protected)
	var detected []Span
	var err error
	if partial, ok := e.Detector.(PartialDetector); ok {
		var result ModelDetection
		result, err = partial.DetectPartial(ctx, input)
		detected = result.Spans
		if result.Partial && e.report != nil {
			e.report.ModelPartial = true
		}
	} else {
		detected, err = e.Detector.Detect(ctx, input)
	}
	if err != nil {
		return nil, err
	}
	// Endpoint brackets and ports are syntax, not sensitive data. Safe local
	// addresses also remain visible; explicit credential rules are independent.
	for _, pattern := range []*regexp.Regexp{ipv4, ipv6} {
		for _, at := range pattern.FindAllStringIndex(s, -1) {
			if ip, err := netip.ParseAddr(s[at[0]:at[1]]); err == nil && structuredBoundary(s, at[0], at[1]) {
				end := at[1]
				if at[0] > 0 && s[at[0]-1] == '[' && end < len(s) && s[end] == ']' {
					protected = append(protected, [2]int{at[0] - 1, at[0]}, [2]int{end, end + 1})
					end++
				}
				if end < len(s) && s[end] == ':' {
					portEnd := end + 1
					for portEnd < len(s) && s[portEnd] >= '0' && s[portEnd] <= '9' {
						portEnd++
					}
					if port, err := strconv.ParseUint(s[end+1:portEnd], 10, 16); err == nil && port > 0 && boundary(s, at[0], portEnd) {
						protected = append(protected, [2]int{end, portEnd})
					}
				}
				if ip.Unmap().IsLoopback() || ip.Unmap().IsUnspecified() {
					protected = append(protected, [2]int{at[0], at[1]})
				}
			}
		}
	}
	sort.Slice(protected, func(i, j int) bool { return protected[i][0] < protected[j][0] })
	var spans []Span
	for _, v := range detected {
		threshold := e.Config.ModelScore
		if threshold == 0 {
			threshold = DefaultModelScore
		}
		if ctx.Err() != nil || v.Start < 0 || v.End <= v.Start || v.End > len(input) || !utf8.RuneStart(input[v.Start]) || (v.End < len(input) && !utf8.RuneStart(input[v.End])) {
			return nil, protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "本地模型返回无效字节位置")
		}
		if math.IsNaN(float64(v.Score)) || math.IsInf(float64(v.Score), 0) || v.Score <= 0 || v.Score > 1 {
			return nil, protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "本地模型返回无效置信度")
		}
		if v.Score < threshold {
			continue
		}
		v = projectModelSpan(v, projection)
		if v.Kind == "email" {
			v.Start = emailValueStart(s, v.Start, v.End)
		}
		kind := ""
		switch v.Kind {
		case "common_secret":
			if e.Config.Secrets {
				kind = "SECRET"
			}
		case "ip_address":
			if e.Config.Network {
				kind = "IP"
			}
		case "url":
			if e.Config.Network {
				kind = "URL"
			}
		case "email":
			kind = "EMAIL"
		case "phone":
			kind = "PHONE"
		case "account":
			kind = "ACCOUNT"
		case "payment_card":
			kind = "CARD"
		case "private_person":
			kind = "PERSON"
		case "private_address":
			kind = "ADDRESS"
		case "private_date":
			kind = "DATE"
		default:
			return nil, protocol.Fail("REDACTION_MODEL_UNAVAILABLE", "本地模型返回无效类别")
		}
		if kind == "IP" {
			if ip, err := netip.ParseAddr(strings.Trim(s[v.Start:v.End], "[]")); err != nil || ip.Unmap().IsLoopback() || ip.Unmap().IsUnspecified() {
				continue
			}
		}
		if kind != "" && (Category(kind) != "pii" || e.Config.PII) && modelValueAllowed(s[v.Start:v.End], kind) {
			if kind == "URL" {
				// A URL label is not evidence that its scheme, port or path is
				// private. Protect data components and keep those semantics.
				for _, part := range e.urlSpans(s[v.Start:v.End], v.Start, true) {
					part.Score = v.Score
					spans = append(spans, part)
				}
				continue
			}
			// Keep rule-generated aliases intact while conservatively covering
			// model spans that also contain adjacent, previously unclassified text.
			left := v.Start
			for _, p := range protected {
				if p[1] <= left || p[0] >= v.End {
					continue
				}
				if p[0] > left {
					spans = append(spans, Span{Start: left, End: p[0], Kind: kind, Score: v.Score})
				}
				left = max(left, p[1])
			}
			if left < v.End {
				spans = append(spans, Span{Start: left, End: v.End, Kind: kind, Score: v.Score})
			}
		}
	}
	spans = excludeConfigSyntax(s, withoutProtected(s, spans), true)
	for i, span := range spans {
		// Normalize a model's credential label only in explicit endpoint
		// context. An IP-shaped password elsewhere must retain its restriction.
		before := strings.TrimSuffix(s[max(0, span.Start-256):span.Start], "[")
		if _, err := netip.ParseAddr(s[span.Start:span.End]); err == nil && e.Config.Network && endpointContext.MatchString(before) {
			spans[i].Kind = "IP"
		}
	}
	var adjudicated []Span
	for _, span := range spans {
		if modelContextAllows(s, span.Start, span.End, span.Kind) {
			adjudicated = append(adjudicated, modelAssignmentParts(s, span)...)
		}
	}
	return e.filterExceptions(s, SpreadModelSpans(s, adjudicated)), nil
}

func (e *Engine) urlSpans(raw string, offset int, model bool) []Span {
	value := strings.TrimSpace(raw)
	offset += strings.Index(raw, value)
	value = trimURLPunctuation(value)
	parsed, err := parseModelURL(value)
	if err != nil || parsed.Hostname() == "" {
		return nil
	}
	authority := strings.Index(value, "://")
	if authority < 0 {
		return nil
	}
	authority += 3
	end := len(value)
	if at := strings.IndexAny(value[authority:], "/?#"); at >= 0 {
		end = authority + at
	}
	var spans []Span
	add := func(a, b int, kind string) {
		if a < b {
			spans = append(spans, Span{Start: offset + a, End: offset + b, Kind: kind, RuleID: primitiveRuleID(kind)})
		}
	}
	hostStart := authority
	if at := strings.LastIndexByte(value[authority:end], '@'); at >= 0 {
		_, hasPassword := parsed.User.Password()
		if hasPassword && e.Config.Secrets && !HasAlias(value[authority:authority+at]) {
			add(authority, authority+at, "SECRET")
		}
		hostStart = authority + at + 1
	}
	if hostStart >= end {
		return spans
	}
	hostEnd := end
	if value[hostStart] == '[' {
		hostStart++
		close := strings.IndexByte(value[hostStart:end], ']')
		if close < 0 {
			return spans
		}
		hostEnd = hostStart + close
	} else if at := strings.LastIndexByte(value[hostStart:end], ':'); at >= 0 {
		hostEnd = hostStart + at
	}
	host := value[hostStart:hostEnd]
	ip, _ := netip.ParseAddr(parsed.Hostname())
	local := strings.EqualFold(host, "localhost") || ip.IsValid() && (ip.Unmap().IsLoopback() || ip.Unmap().IsUnspecified())
	// An earlier rule may have hidden userinfo AND the '@' inside one alias.
	// Such an authority no longer has its original parse structure. Preserve it
	// rather than treating the remaining username/colon as a new hostname.
	if (e.Config.Network || e.Config.HideHostMeta && e.isNetworkTarget(host)) && !local && !HasAlias(host) && e.networkHostAllowed(host) {
		kind := "DOMAIN"
		if ip.IsValid() {
			kind = "IP"
		}
		if e.Config.HideHostMeta && e.isNetworkTarget(host) {
			kind = "HOST"
		}
		add(hostStart, hostEnd, kind)
		spans[len(spans)-1].NetworkTarget = e.isNetworkTarget(host)
	}
	dataEnd := len(value)
	if at := strings.IndexByte(value[end:], '#'); at >= 0 {
		dataEnd = end + at
		if model {
			add(dataEnd+1, len(value), "URL")
		}
	}
	if at := strings.IndexByte(value[end:dataEnd], '?'); at >= 0 {
		for start := end + at + 1; start < dataEnd; {
			stop := dataEnd
			if at := strings.IndexByte(value[start:dataEnd], '&'); at >= 0 {
				stop = start + at
			}
			if eq := strings.IndexByte(value[start:stop], '='); eq >= 0 {
				key, err := url.QueryUnescape(value[start : start+eq])
				if err == nil && sensitiveQueryKey(key) && e.Config.Secrets {
					add(start+eq+1, stop, "SECRET")
				}
			}
			start = stop + 1
		}
	}
	return spans
}
func (e *Engine) Version() string {
	v := RuleVersion
	if e.Config.Mode == "rules+model" {
		if e.Detector == nil {
			return v + ":model-unavailable"
		}
		v += ":" + e.Detector.Version()
	}
	return v
}

// Go validates bracketed IP literals. Rule-generated IPv6 aliases are no longer
// IPs, so use a documentation address only in the parser's structural view.
// Spans and replacements always refer to the unchanged, already-filtered text.
func parseModelURL(value string) (*url.URL, error) {
	structural := aliasPattern.ReplaceAllStringFunc(value, func(alias string) string {
		if strings.HasPrefix(alias, AliasPrefix+"ip6") {
			return "2001:db8::1"
		}
		return alias
	})
	return url.Parse(structural)
}

func (e *Engine) alias(kind, value string) string {
	return e.aliasWithEvidence(kind, value, false)
}

func (e *Engine) aliasWithEvidence(kind, value string, fragmentOnly bool) string {
	engine := e.reportEngine
	if engine == "" {
		engine = "rule"
	}
	if plainKind(kind) == "CUSTOM" {
		engine = "custom"
	} else if knownKind(kind) {
		// A cached literal is not a new rule discovery. Preserve the detector
		// that originally identified it when reporting subsequent occurrences.
		e.Map.mu.Lock()
		if v := e.Map.values[value]; v != nil && v.originEngine != "" {
			engine = v.originEngine
		}
		e.Map.mu.Unlock()
	}
	host := e.HostID
	if plainKind(kind) == "HOST" {
		if source, ok := e.diagnosticAliasHosts[value]; ok {
			host = source
		} else if source, ok := e.diagnosticTargetHosts[canonicalNetworkTarget(value)]; ok {
			host = source
		}
	}
	alias := e.Map.aliasForUse(kind, value, host, kind == "CUSTOM", engine, fragmentOnly, e.aliasUse)
	if e.report != nil {
		e.report.Hits = append(e.report.Hits, Hit{Alias: alias, Category: Category(kind), Engine: engine, Count: 1, RuleID: e.reportRuleID, Score: e.reportScore, Promote: !fragmentOnly && !e.reportWeak && (kind == "CUSTOM" || (engine == "rule" || engine == "rule+model") && knownEligible(value))})
	}
	return alias
}

// Ignore high-frequency operational false positives from the optional model.
// Explicit rules and custom terms run first and are never weakened by this.
func modelValueAllowed(value, kind string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if ip, err := netip.ParseAddr(strings.Trim(value, "[]")); err == nil && (ip.Unmap().IsLoopback() || ip.Unmap().IsUnspecified()) {
		return false
	}
	if strings.HasPrefix(value, "/") && kind != "SECRET" {
		return false
	}
	switch strings.ToLower(value) {
	case "true", "false", "null", "undefined", "error", "warning", "info", "debug", "localhost", "nginx", "systemd", "docker", "stdout", "stderr":
		return false
	}
	// Log timestamps remain visible; the model's date label alone cannot
	// distinguish them from private dates. Explicit custom terms still apply.
	if kind == "DATE" {
		return false
	}
	if kind == "URL" {
		parsed, err := parseModelURL(value)
		if err != nil || parsed.Scheme == "" || parsed.Hostname() == "" {
			return false
		}
		host := parsed.Hostname()
		ip, _ := netip.ParseAddr(host)
		local := strings.EqualFold(host, "localhost") || ip.IsValid() && (ip.Unmap().IsLoopback() || ip.Unmap().IsUnspecified())
		return !local || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != ""
	}
	if kind != "SECRET" && (strings.Contains(value, "_") || strings.HasPrefix(value, "--")) {
		return false
	}
	if kind == "CARD" {
		// Model labels alone are insufficient evidence for a payment card:
		// status-code sequences are a common terminal-context false positive.
		digits := strings.NewReplacer(" ", "", "-", "").Replace(value)
		if len(digits) < 13 || len(digits) > 19 {
			return false
		}
		for _, c := range digits {
			if c < '0' || c > '9' {
				return false
			}
		}
		return luhn(digits)
	}
	return true
}

func kindPriority(kind string) int {
	switch plainKind(kind) {
	case "CUSTOM":
		return 5
	case "SECRET":
		return 4
	case "HOST":
		return 3
	case "IP", "DOMAIN":
		return 1
	}
	return 2
}

// looksLikeBasicCredential distinguishes RFC 7617 Basic auth payloads and
// non-prose tokens from plain English words in phrases like "Basic configuration".
func looksLikeBasicCredential(val string) bool {
	if val == "" {
		return false
	}
	for i := range len(val) {
		c := val[i]
		if c >= '0' && c <= '9' || c == '=' || c == '+' || c == '/' || c == '_' || c == '-' || c == '.' || (i > 0 && c >= 'A' && c <= 'Z') {
			return true
		}
	}
	// All-lowercase base64(user:pass) such as "cm9vdDpyb290" ("root:root").
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		decoded, err := enc.DecodeString(val)
		if err != nil || len(decoded) < 3 || !utf8.Valid(decoded) || !strings.ContainsRune(string(decoded), ':') {
			continue
		}
		printable := true
		for _, r := range string(decoded) {
			if r < 0x20 || r == 0x7f {
				printable = false
				break
			}
		}
		if printable {
			return true
		}
	}
	return false
}
