package redact

import (
	"crypto/rand"
	"encoding/base32"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"wingsh/internal/protocol"
)

// Aliases are shell-safe opaque tokens. The reserved prefix distinguishes them
// from ordinary names such as host-prod; permissions remain in the mapper.
const AliasPrefix = "sx-"
const AliasCapacity = "sdx-redacted-capacity"
const aliasIDLength = 12
const MaxAliasBytes = 22

const aliasKinds = "ip4p|ip4u|ip6p|ip6u|host|sec|meta|email|phone|id|card|person|addr|date|acct|url|term"

var aliasPattern = regexp.MustCompile(`sx-(?:` + aliasKinds + `)-[a-z2-7]{12}`)
var aliasBase32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// Retired wire tokens must fail as expired input instead of reaching a shell
// or file as literal text. They are never restored by this mapper.
const retiredAliasPrefix = "sdxv1-"

var retiredAliasPattern = regexp.MustCompile(`sdxv1-(?:ip4p|ip4u|ip6p|ip6u|domain|secret|email|phone|id|card|person|address|date|account|url)-[0-9a-f]{8}-[0-9a-f]{24}`)

type mapping struct {
	prev, next             *mapping
	entryBytes             int
	lastUsedAt             time.Time
	pins                   int
	context                *MappingContext
	originEngine           string
	ruleID                 string
	score                  float32
	hitCount, restoreCount int64
	lastSeenAt             time.Time
	observedHosts          map[string]bool
	hostsTruncated         bool
	value, alias, kind     string
	restricted             bool
	sources                map[string]bool
	known                  bool
	referenced             bool
	// A line split from a larger value can be restored, but cannot establish
	// a global literal rule without an independent complete-value detection.
	fragmentOnly bool
}

// Mapper owns process-local correspondences with automatic LRU capacity
// eviction and configurable idle expiration. Accounting includes conservative
// space for both maps, provenance and index.
type Mapper struct {
	displayOnly      bool
	mu               sync.Mutex
	values           map[string]*mapping
	aliases          map[string]*mapping
	head, tail       *mapping
	Limit            int
	MaxBytes         int
	IdleTTL          time.Duration
	now              func() time.Time
	generation       uint64
	bytes            int
	observationBytes int
	committedEntries int
	knownVersion     uint64
	indexVersion     uint64
	index            *knownIndex
}

func (m *Mapper) currentTime() time.Time {
	if m.now != nil {
		return m.now()
	}
	return time.Now()
}

func (m *Mapper) maxBytes() int {
	if m.MaxBytes > 0 {
		return m.MaxBytes
	}
	return 4 << 20
}

func (m *Mapper) pushHeadLocked(v *mapping) {
	v.prev = nil
	v.next = m.head
	if m.head != nil {
		m.head.prev = v
	} else {
		m.tail = v
	}
	m.head = v
}

func (m *Mapper) unlinkLocked(v *mapping) {
	if v.prev != nil {
		v.prev.next = v.next
	} else if m.head == v {
		m.head = v.next
	}
	if v.next != nil {
		v.next.prev = v.prev
	} else if m.tail == v {
		m.tail = v.prev
	}
	v.prev, v.next = nil, nil
}

func (m *Mapper) touchLocked(v *mapping, now time.Time) {
	v.lastUsedAt = now
	if m.head == v {
		return
	}
	m.unlinkLocked(v)
	m.pushHeadLocked(v)
}

func (m *Mapper) removeLocked(v *mapping) {
	m.unlinkLocked(v)
	delete(m.aliases, v.alias)
	v.alias = ""
	// Committed literal/restore evidence outlives executable aliases. Keep it
	// within the same entry/byte budget so eviction cannot expose a later echo.
	if !v.known && !v.referenced {
		delete(m.values, v.value)
		m.bytes -= v.entryBytes
	}
	m.observationBytes -= 64*len(v.observedHosts) + mappingContextBytes(v.context)
	if m.observationBytes < 0 {
		m.observationBytes = 0
	}
	if v.hitCount > 0 || v.restoreCount > 0 {
		m.committedEntries--
		if m.committedEntries < 0 {
			m.committedEntries = 0
		}
	}
	v.context, v.observedHosts = nil, nil
	v.hitCount, v.restoreCount = 0, 0
	v.lastSeenAt = time.Time{}
	v.hostsTruncated = false
	m.generation++
}

func (m *Mapper) pruneExpiredLocked(now time.Time) int {
	if m.IdleTTL <= 0 || m.tail == nil {
		return 0
	}
	cutoff := now.Add(-m.IdleTTL)
	removed := 0
	for v := m.tail; v != nil && !v.lastUsedAt.IsZero() && v.lastUsedAt.Before(cutoff); {
		previous := v.prev
		if v.pins == 0 {
			m.removeLocked(v)
			removed++
		}
		v = previous
	}
	return removed
}

func (m *Mapper) evictForLocked(needSlots, needBytes int, protect *mapping, now time.Time) bool {
	m.pruneExpiredLocked(now)
	limit := m.Limit
	if limit == 0 {
		limit = 10000
	}
	maxB := m.maxBytes()
	if needBytes > maxB {
		return false
	}
	for len(m.values)+needSlots > limit || m.bytes+needBytes > maxB {
		victim := m.tail
		for victim != nil && (victim == protect || victim.pins > 0) {
			victim = victim.prev
		}
		if victim == nil {
			return false
		}
		m.removeLocked(victim)
	}
	return true
}

// SetIdleTTL updates the idle expiration window and immediately prunes stale
// mappings. Zero disables time-based expiration.
func (m *Mapper) SetIdleTTL(ttl time.Duration) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.IdleTTL = ttl
	return m.pruneExpiredLocked(m.currentTime())
}

// PruneExpired retires idle aliases older than IdleTTL. Committed protection
// evidence remains charged to the entry/byte budget until the mapper is reset.
func (m *Mapper) PruneExpired() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pruneExpiredLocked(m.currentTime())
}

// A report has no executable aliases and retains no secret-to-alias table.
// Its lifetime and memory use are independent of the online conversion mapper.
func NewDisplayMapper() *Mapper { return &Mapper{displayOnly: true} }

// Allocate a new random identifier after expiry/eviction too: hashing only
// the original value would make a retired token executable again.
func (m *Mapper) newAliasLocked(kind, value string) string {
	for {
		var id [8]byte
		if _, err := rand.Read(id[:]); err != nil {
			panic(err)
		}
		token := AliasPrefix + aliasKind(kind, value) + "-" + strings.ToLower(aliasBase32.EncodeToString(id[:])[:aliasIDLength])
		if _, exists := m.aliases[token]; !exists {
			return token
		}
	}
}
func networkKind(kind string) bool { return kind == "IP" || kind == "DOMAIN" }
func aliasKind(kind, value string) string {
	if kind == "IP" {
		if ip, err := netip.ParseAddr(value); err == nil {
			version := "ip6"
			if ip.Is4() {
				version = "ip4"
			}
			if ip.IsPrivate() {
				return version + "p"
			}
			return version + "u"
		}
	}
	switch kind {
	case "DOMAIN":
		return "host"
	case "HOST":
		return "meta"
	case "ADDRESS":
		return "addr"
	case "ACCOUNT":
		return "acct"
	case "CUSTOM":
		return "term"
	case "EMAIL", "PHONE", "ID", "CARD", "PERSON", "DATE", "URL":
		return strings.ToLower(kind)
	}
	return "sec"
}
func (m *Mapper) Alias(kind, value string) string { return m.alias(kind, value, "", false) }
func (m *Mapper) alias(kind, value, host string, explicit bool) string {
	return m.aliasWithEngine(kind, value, host, explicit, "rule")
}
func (m *Mapper) aliasWithEngine(kind, value, host string, explicit bool, engine string) string {
	return m.aliasWithEvidence(kind, value, host, explicit, engine, false)
}
func (m *Mapper) aliasWithEvidence(kind, value, host string, explicit bool, engine string, fragmentOnly bool) string {
	return m.aliasForUse(kind, value, host, explicit, engine, fragmentOnly, nil)
}
func (m *Mapper) aliasForUse(kind, value, host string, explicit bool, engine string, fragmentOnly bool, use *AliasUse) string {
	if m.displayOnly {
		kind = plainKind(kind)
		if kind == "CUSTOM" {
			kind = "SECRET"
		}
		return "<REDACTED_" + kind + ">"
	}
	knownOnly := knownKind(kind)
	kind = plainKind(kind)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.values == nil {
		m.values = map[string]*mapping{}
		m.aliases = map[string]*mapping{}
	}
	now := m.currentTime()
	m.pruneExpiredLocked(now)
	if v := m.values[value]; v != nil {
		if !fragmentOnly && !knownOnly {
			v.fragmentOnly = false
		}
		if !networkKind(kind) && (!v.restricted || kindPriority(kind) > kindPriority(v.kind)) {
			if !v.restricted {
				v.sources = map[string]bool{}
			}
			v.restricted = true
			v.kind = kind
			if v.known || v.referenced {
				m.knownVersion++
			}
		}
		if !knownOnly && (!v.restricted || !networkKind(kind)) && !v.sources[host] {
			if !m.evictForLocked(0, 64, v, now) {
				return AliasCapacity
			}
			v.sources[host] = true
			v.entryBytes += 64
			m.bytes += 64
		}
		if v.alias == "" {
			v.alias = m.newAliasLocked(v.kind, value)
			m.aliases[v.alias] = v
			m.pushHeadLocked(v)
		}
		m.touchLocked(v, now)
		use.pinLocked(v)
		return v.alias
	}
	// Flat automaton nodes/edges use <40 bytes per input byte; map and entry
	// overhead are budgeted separately. Index snapshots share retained strings.
	cost := len(value)*42 + MaxAliasBytes*2 + 384
	if !m.evictForLocked(1, cost, nil, now) {
		return AliasCapacity
	}
	token := m.newAliasLocked(kind, value)
	value = strings.Clone(value)
	v := &mapping{entryBytes: cost, lastUsedAt: now, originEngine: engine, value: value, alias: token, kind: kind, restricted: !networkKind(kind), sources: map[string]bool{}, fragmentOnly: fragmentOnly}
	if !knownOnly {
		v.sources[host] = true
	}
	m.values[value] = v
	m.aliases[token] = v
	m.pushHeadLocked(v)
	use.pinLocked(v)
	m.bytes += cost
	if v.known {
		m.knownVersion++
	}
	return token
}

func knownEligible(value string) bool {
	if len(value) < 8 {
		return false
	}
	switch strings.ToLower(value) {
	case "password", "changeme", "12345678", "localhost", "administrator":
		return false
	}
	letters, digits, other := false, false, false
	for _, r := range value {
		letters = letters || unicode.IsLetter(r)
		digits = digits || unicode.IsDigit(r)
		other = other || !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}
	return letters && digits || other || letters && len(value) >= 12 && len(strings.Trim(value, string(value[0]))) > 4
}

func aliasByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}
func aliasBoundary(s string, a, b int) bool {
	left := a == 0 || !aliasByte(s[a-1])
	if !left && strings.ContainsRune(s[:a], '\x1b') {
		// File aliases retain surrounding ANSI bytes. A complete SGR suffix
		// ends in 'm', but does not make the alias part of an identifier.
		plain := StripANSI(s[:a])
		left = len(plain) < a && (len(plain) == 0 || !aliasByte(plain[len(plain)-1]))
	}
	if !left && a >= 2 && s[a-2:a] == "-p" {
		// MySQL's attached password has no separator after -p. Accept only
		// an entire credential argument in recognized command context.
		cliCredentialRanges(s, func(start, end int) {
			if start == a && end == b {
				left = true
			}
		})
	}
	if !left && a >= 2 && s[a-2:a] == ":-" {
		// Shell-style default operators end in '-', which is otherwise an
		// alias character. Accept only the whole value of a valid reference;
		// arbitrary identifier prefixes and suffixes remain invalid.
		for _, ref := range configReferences(s) {
			if ref.valueStart == a && b == ref.end-1 {
				left = true
				break
			}
		}
	}
	return left && (b == len(s) || !aliasByte(s[b]))
}
func hasAliasPrefix(s, prefix string) bool {
	for offset := 0; offset < len(s); {
		at := strings.Index(s[offset:], prefix)
		if at < 0 {
			return false
		}
		offset += at + len(prefix)
		if offset < len(s) && aliasByte(s[offset]) {
			return true
		}
	}
	return false
}
func HasAlias(s string) bool {
	return strings.Contains(s, AliasCapacity) || hasAliasPrefix(s, AliasPrefix) || hasAliasPrefix(s, retiredAliasPrefix)
}

// Restore is single-pass and never interprets shell syntax or recursively
// resolves replacements. Check the expansion budget before every append.
func (m *Mapper) Restore(s, host string, maxBytes int) (string, int, error) {
	return m.restore(s, host, maxBytes, nil, false)
}
func (m *Mapper) RestoreFor(s, host string, maxBytes int, config Config) (string, int, error) {
	return m.restore(s, host, maxBytes, &config, false)
}

// Shell and PTY input are executable text of unknown syntax, unlike cwd/env.
// Do not guess quoting from a fragment (nested shells, heredocs and interactive
// programs can change it). Complex values must travel through the data channel.
func (m *Mapper) RestoreShellFor(s, host string, maxBytes int, config Config) (string, int, error) {
	return m.restore(s, host, maxBytes, &config, true)
}

func shellLiteral(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_@%+=:,./-", r) {
			continue
		}
		return false
	}
	return true
}

func (m *Mapper) restore(s, host string, maxBytes int, config *Config, shell bool) (string, int, error) {
	if placeholder.MatchString(s) || hasAliasPrefix(s, retiredAliasPrefix) {
		return "", 0, Denied(DenyExpired, protocol.Fail("REDACTION_ALIAS_EXPIRED", "旧占位符不可还原，请重新读取输出"))
	}
	if strings.Contains(s, AliasCapacity) {
		return "", 0, Denied(DenyCapacity, protocol.Fail("REDACTION_ALIAS_CAPACITY", "映射表已满，该遮挡值不可引用"))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.currentTime()
	m.pruneExpiredLocked(now)
	var b strings.Builder
	var used []*mapping
	pos, count := 0, 0
	appendPart := func(v string) bool {
		if len(v) > maxBytes-b.Len() {
			return false
		}
		b.WriteString(v)
		return true
	}
	for pos < len(s) {
		at := strings.Index(s[pos:], AliasPrefix)
		if at < 0 {
			if !appendPart(s[pos:]) {
				return "", 0, protocol.Fail("QUOTA_EXCEEDED", "代号还原后超过输入大小上限")
			}
			break
		}
		at += pos
		end := at + len(AliasPrefix)
		for end < len(s) && aliasByte(s[end]) {
			end++
		}
		token := s[at:end]
		// The bare prefix is ordinary text in diagnostics and regular
		// expressions. A category or token suffix still requires validation.
		if token == AliasPrefix {
			if !appendPart(s[pos:end]) {
				return "", 0, protocol.Fail("QUOTA_EXCEEDED", "代号还原后超过输入大小上限")
			}
			pos = end
			continue
		}
		if !aliasBoundary(s, at, end) || aliasPattern.FindString(token) != token {
			return "", 0, Denied(DenyUnknown, protocol.Fail("REDACTION_ALIAS_UNKNOWN", "代号格式或边界无效；请重新读取输出，勿手动修改代号"))
		}
		v := m.aliases[token]
		if v == nil {
			return "", 0, Denied(DenyExpired, protocol.Fail("REDACTION_ALIAS_EXPIRED", "代号未知、已过期或已自动淘汰；请重新读取输出"))
		}
		if config != nil && ((!config.HideHostMeta && v.kind == "HOST") || (!config.Network && (v.kind == "IP" || v.kind == "DOMAIN" || v.kind == "URL")) || (!config.Secrets && v.kind == "SECRET") || (!config.PII && Category(v.kind) == "pii")) {
			return "", 0, Denied(DenyCategory, protocol.Fail("PERMISSION_DENIED", "对应类型的输出保护已关闭，不能还原此代号"))
		}
		if v.restricted && !v.sources[host] {
			return "", 0, Denied(DenyCrossHost, protocol.Fail("PERMISSION_DENIED", "此敏感代号只允许在来源主机使用"))
		}
		if shell && !shellLiteral(v.value) {
			return "", 0, Denied(DenyUnsafeShell, protocol.Fail("REDACTION_ALIAS_UNSAFE_CONTEXT", "代号原值含 shell 特殊字符，不能直接还原进脚本或终端；请通过任务 env 传入并用 \"$NAME\" 引用，避免 eval 等二次解析；终端已有半行输入时先 Ctrl-C 清行"))
		}
		if !appendPart(s[pos:at]) || !appendPart(v.value) {
			return "", 0, protocol.Fail("QUOTA_EXCEEDED", "代号还原后超过输入大小上限")
		}
		used = append(used, v)
		count++
		pos = end
	}
	for _, v := range used {
		m.touchLocked(v, now)
	}
	return b.String(), count, nil
}

// Protected ranges are excluded before *every* detector/replacement pass.
func protectedRanges(s string) [][2]int {
	var out [][2]int
	for _, v := range placeholder.FindAllStringIndex(s, -1) {
		out = append(out, [2]int{v[0], v[1]})
	}
	for _, pattern := range []*regexp.Regexp{aliasPattern, retiredAliasPattern} {
		for _, v := range pattern.FindAllStringIndex(s, -1) {
			out = append(out, [2]int{v[0], v[1]})
		}
	}
	for offset := 0; offset < len(s); {
		at := strings.Index(s[offset:], AliasCapacity)
		if at < 0 {
			break
		}
		at += offset
		out = append(out, [2]int{at, at + len(AliasCapacity)})
		offset = at + len(AliasCapacity)
	}
	return out
}
func withoutProtected(s string, spans []Span) []Span {
	protected := protectedRanges(s)
	out := make([]Span, 0, len(spans))
	for _, v := range spans {
		if v.Start < 0 || v.End > len(s) || v.Start >= v.End {
			continue
		}
		parts := []Span{v}
		for _, p := range protected {
			var next []Span
			for _, part := range parts {
				if p[1] <= part.Start || p[0] >= part.End {
					next = append(next, part)
					continue
				}
				if part.Start < p[0] {
					copy := part
					copy.End = p[0]
					next = append(next, copy)
				}
				if p[1] < part.End {
					copy := part
					copy.Start = p[1]
					next = append(next, copy)
				}
			}
			parts = next
		}
		out = append(out, parts...)
	}
	return out
}

// Sources is GUI audit metadata; it never returns original values.
func (m *Mapper) Sources(s string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for _, token := range aliasPattern.FindAllString(s, -1) {
		if v := m.aliases[token]; v != nil {
			for id := range v.sources {
				if id != "" {
					seen[id] = true
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// SplitInput buffers only after a *complete reserved prefix*. Ordinary short
// suffixes (s, sd, ls, ps) pass through immediately. CLI callers submit the
// prefix atomically; arbitrary byte splitting before it is not supported.
func SplitInput(s string) (string, string) {
	at := strings.LastIndex(s, AliasPrefix)
	if at < 0 || at > 0 && aliasByte(s[at-1]) {
		return s, ""
	}
	tail := s[at:]
	if len(tail) > MaxAliasBytes {
		return s, ""
	}
	for i := range len(tail) {
		if !aliasByte(tail[i]) {
			return s, ""
		}
	}
	if aliasPattern.FindString(tail) == tail {
		return s, ""
	}
	parts := strings.Split(strings.TrimPrefix(tail, AliasPrefix), "-")
	kinds := strings.Split(aliasKinds, "|")
	if len(parts) == 1 {
		for _, kind := range kinds {
			if strings.HasPrefix(kind, parts[0]) {
				return s[:at], tail
			}
		}
		return s, ""
	}
	valid := false
	for _, kind := range kinds {
		valid = valid || kind == parts[0]
	}
	if !valid || len(parts) != 2 || len(parts[1]) > aliasIDLength {
		return s, ""
	}
	for _, c := range parts[1] {
		if !(c >= 'a' && c <= 'z' || c >= '2' && c <= '7') {
			return s, ""
		}
	}
	return s[:at], tail
}

func knownKind(kind string) bool {
	return strings.HasPrefix(kind, "KNOWN:") || strings.HasPrefix(kind, "REFERENCED:")
}
func plainKind(kind string) string {
	return strings.TrimPrefix(strings.TrimPrefix(kind, "KNOWN:"), "REFERENCED:")
}

// Publish consistency evidence only after the caller's final authorization and
// epoch check. Capacity/degradation of dashboard statistics is irrelevant here.
func (m *Mapper) CommitDetections(report RedactReport) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, h := range report.Hits {
		v := m.aliases[h.Alias]
		if v == nil || h.Count <= 0 {
			continue
		}
		if h.RuleID != "" {
			v.ruleID = h.RuleID
		}
		if h.Score > v.score {
			v.score = h.Score
		}
		if h.Promote && !v.fragmentOnly && !v.known {
			v.known = true
			m.knownVersion++
		}
	}
}
func (m *Mapper) CommitRestores(aliases []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, alias := range aliases {
		if v := m.aliases[alias]; v != nil && !v.fragmentOnly && !v.referenced {
			v.referenced = true
			m.knownVersion++
		}
	}
}

func NewMapper() *Mapper {
	return &Mapper{IdleTTL: DefaultAliasTTLHours * time.Hour}
}
