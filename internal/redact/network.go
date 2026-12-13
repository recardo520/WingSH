package redact

import (
	"net/netip"
	"regexp"
	"sort"
	"strings"
)

// These suffixes identify private naming conventions or cloud data-service
// endpoints. Cloud suffixes identify services, not their public/private routing.
var privateSuffixes = []string{
	"internal", "local", "lan", "corp", "intranet", "private", "localdomain",
	"home.arpa", "svc", "cluster.local", "localhost",
	"rds.aliyuncs.com", "rds.amazonaws.com", "rds.amazonaws.com.cn",
	"cdb.myqcloud.com", "redis.myqcloud.com", "internal.cloudapp.net",
}

// Inferred names require a dot. Single-label names are handled only by URL
// authority parsing or the host's explicit targets, never ordinary log words.
var hostnameCandidate = regexp.MustCompile(`[A-Za-z0-9_](?:[A-Za-z0-9_.-]*[A-Za-z0-9_])?\.[A-Za-z_][A-Za-z0-9_-]*(?:\.)?`)
var singleHostname = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)
var urlCandidate = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s<>"']+`)

func canonicalNetworkTarget(value string) string {
	value = strings.Trim(value, "[]")
	if ip, err := netip.ParseAddr(value); err == nil {
		return ip.Unmap().String()
	}
	return strings.ToLower(strings.TrimSuffix(value, "."))
}

func privateDomainName(value string) bool {
	value = canonicalNetworkTarget(value)
	for _, suffix := range privateSuffixes {
		if strings.HasSuffix(value, "."+suffix) {
			return true
		}
	}
	return false
}

// WithNetworkTargets builds an immutable, normalized lookup and matcher once
// per projection. Engine copies safely share them while scanning output pages.
func (e *Engine) WithNetworkTargets(targets ...string) *Engine {
	copy := *e
	if len(targets) == 0 {
		return &copy
	}
	copy.networkTargets = make(map[string]struct{}, len(e.networkTargets)+len(targets))
	for target := range e.networkTargets {
		copy.networkTargets[target] = struct{}{}
	}
	for _, target := range targets {
		if value := canonicalNetworkTarget(target); value != "" {
			copy.networkTargets[value] = struct{}{}
		}
	}
	var names []string
	for target := range copy.networkTargets {
		if _, err := netip.ParseAddr(target); err != nil {
			names = append(names, regexp.QuoteMeta(target))
		}
	}
	copy.networkTargetPattern = nil
	if len(names) > 0 {
		sort.Slice(names, func(i, j int) bool {
			if len(names[i]) != len(names[j]) {
				return len(names[i]) > len(names[j])
			}
			return names[i] < names[j]
		})
		copy.networkTargetPattern = regexp.MustCompile(`(?i)(?:` + strings.Join(names, "|") + `)\.?`)
	}
	return &copy
}

func (e *Engine) isNetworkTarget(value string) bool {
	if len(e.networkTargets) == 0 {
		return false
	}
	_, ok := e.networkTargets[canonicalNetworkTarget(value)]
	return ok
}

func (e *Engine) networkHostAllowed(value string) bool {
	if ip, err := netip.ParseAddr(strings.Trim(value, "[]")); err == nil {
		return !ip.Unmap().IsLoopback() && !ip.Unmap().IsUnspecified()
	}
	value = canonicalNetworkTarget(value)
	if e.isNetworkTarget(value) || privateDomainName(value) {
		return true
	}
	// Numeric authorities are ambiguous with IP shorthand; do not infer them
	// as private DNS names. Explicit configured targets still take precedence.
	return value != "localhost" && singleHostname.MatchString(value) && strings.ContainsAny(value, "abcdefghijklmnopqrstuvwxyz_")
}

// Strong code syntax supplies negative evidence for inferred domains. Neither
// capitalization nor an opening parenthesis alone distinguishes code from DNS.
var stackFrame = regexp.MustCompile(`(?:^|[\t ])(?:at[\t ]+|Caused by:[\t ]+)[^\s()]+\((?:[^()\r\n]+\.[A-Za-z]+:[0-9]+|Native Method|Unknown Source)\)`)
var codeDeclaration = regexp.MustCompile(`^[\t ]*(?:package|import|from)[\t ]+["']?[A-Za-z0-9_./-]+`)

const codeArgument = `(?:[A-Za-z_$][A-Za-z0-9_$]*(?:\.[A-Za-z_$][A-Za-z0-9_$]*)*|[0-9]+|"(?:[^"\\\r\n]|\\.)*"|'(?:[^'\\\r\n]|\\.)*')`

var methodCall = regexp.MustCompile(`(?:[A-Za-z_$][A-Za-z0-9_$]*\.)+[A-Za-z_$][A-Za-z0-9_$]*\([\t ]*(?:` + codeArgument + `[\t ]*(?:,[\t ]*` + codeArgument + `[\t ]*)*)?\)`)

func codeSymbolContext(s string, a, b int) bool {
	line := strings.LastIndexByte(s[:a], '\n') + 1
	end := len(s)
	if next := strings.IndexByte(s[a:], '\n'); next >= 0 {
		end = a + next
	}
	for _, pattern := range []*regexp.Regexp{stackFrame, codeDeclaration, methodCall} {
		for _, at := range pattern.FindAllStringIndex(s[line:end], -1) {
			if a >= line+at[0] && b <= line+at[1] {
				return true
			}
		}
	}
	return false
}

func inferredDomain(s string, a, b int) bool {
	return privateDomainName(s[a:b]) &&
		(networkContext(s, a, b) || !codeSymbolContext(s, a, b) && !fileContext(s, a, b))
}

var scpRemote = regexp.MustCompile(`(?:^|[\t \r\n])([A-Za-z0-9_.-]+@[A-Za-z0-9][A-Za-z0-9.-]*:[A-Za-z0-9_~./-]*[/][^\s<>"']+)`)

// Userinfo and scp-style Git remotes are connection syntax, not contact emails.
// Let credential and hostname rules protect their independent components.
func urlAuthorityRanges(s string) [][2]int {
	var ranges [][2]int
	for _, at := range scpRemote.FindAllStringSubmatchIndex(s, -1) {
		ranges = append(ranges, [2]int{at[2], at[3]})
	}
	for _, at := range urlCandidate.FindAllStringIndex(s, -1) {
		raw := trimURLPunctuation(s[at[0]:at[1]])
		parsed, err := parseModelURL(raw)
		if err != nil || parsed.User == nil || parsed.Hostname() == "" {
			continue
		}
		start := strings.Index(raw, "://") + 3
		end := len(raw)
		if tail := strings.IndexAny(raw[start:], "/?#"); tail >= 0 {
			end = start + tail
		}
		// Email regexes can include the leading "//" in their local part.
		ranges = append(ranges, [2]int{at[0], at[0] + end})
	}
	return ranges
}

func inURLAuthority(s string, a, b int) bool {
	for _, span := range urlAuthorityRanges(s) {
		if a >= span[0] && b <= span[1] {
			return true
		}
	}
	return false
}

// Strip enclosing prose punctuation while retaining balanced URL path brackets
// and the brackets belonging to an IPv6 authority. Offsets stay in original bytes.
func trimURLPunctuation(value string) string {
	balances := [3]int{}
	for i := range len(value) {
		switch value[i] {
		case '(':
			balances[0]--
		case ')':
			balances[0]++
		case '[':
			balances[1]--
		case ']':
			balances[1]++
		case '{':
			balances[2]--
		case '}':
			balances[2]++
		}
	}
	for len(value) > 0 {
		last := value[len(value)-1]
		pair := 0
		switch last {
		case ',', ';':
			value = value[:len(value)-1]
			continue
		case ')':
			pair = 0
		case ']':
			pair = 1
		case '}':
			pair = 2
		default:
			return value
		}
		if balances[pair] <= 0 {
			return value
		}
		balances[pair]--
		value = value[:len(value)-1]
	}
	return value
}
