package redact

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
)

// Reports contain no original values. They are evidence for the caller to commit
// only after its complete response or side effect has passed authorization.
type Hit struct {
	RuleID   string
	Score    float32
	Promote  bool
	Alias    string
	Category string
	Engine   string
	Count    int64
	Seq      uint64
}
type RedactReport struct {
	Hits         []Hit
	ModelPartial bool
}

func (r *RedactReport) Add(other RedactReport) {
	r.Hits = append(r.Hits, other.Hits...)
	r.ModelPartial = r.ModelPartial || other.ModelPartial
}
func Category(kind string) string {
	switch plainKind(kind) {
	case "CUSTOM":
		return "custom"
	case "IP", "DOMAIN", "URL":
		return "network"
	case "SECRET":
		return "secret"
	case "HOST":
		return "host"
	default:
		return "pii"
	}
}
func (e *Engine) reporting(r *RedactReport) *Engine  { v := *e; v.report = r; return &v }
func (e *Engine) WithReport(r *RedactReport) *Engine { return e.reporting(r) }
func (e *Engine) TextWithReport(text string) (string, RedactReport) {
	var r RedactReport
	out := e.reporting(&r).Text(text)
	return out, r
}
func (e *Engine) FilterWithReport(ctx context.Context, text string) (string, RedactReport, error) {
	var r RedactReport
	out, err := e.reporting(&r).Filter(ctx, text)
	if err != nil {
		return "", RedactReport{}, err
	}
	return out, r, nil
}
func (e *Engine) FilterScreenWithReport(ctx context.Context, s protocol.TerminalScreen) (protocol.TerminalScreen, RedactReport, error) {
	var r RedactReport
	out, err := e.reporting(&r).FilterScreen(ctx, s)
	if err != nil {
		return protocol.TerminalScreen{}, RedactReport{}, err
	}
	return out, r, nil
}

const (
	DenyUnsafeShell = "unsafe_shell_context"
	DenyCrossHost   = "cross_host_denied"
	DenyUnprotected = "target_unprotected"
	DenyCategory    = "category_disabled"
	DenyUnknown     = "alias_unknown"
	DenyExpired     = "alias_expired"
	DenyCapacity    = "alias_capacity"
)

// Denial preserves the existing wire error code while giving the core an exact,
// structured classification. No error messages or values are parsed for metrics.
type Denial struct {
	Reason string
	Err    error
}

func (e *Denial) Error() string             { return e.Err.Error() }
func (e *Denial) Unwrap() error             { return e.Err }
func Denied(reason string, err error) error { return &Denial{Reason: reason, Err: err} }
func DenyReason(err error) string {
	var d *Denial
	if errors.As(err, &d) {
		return d.Reason
	}
	return ""
}

type RestoreOutcome struct {
	Text       string
	Count      int
	Aliases    []string
	DenyReason string
}

func (m *Mapper) RestoreWithReport(s, host string, limit int, c Config, shell bool) (RestoreOutcome, error) {
	text, n, err := m.restore(s, host, limit, &c, shell)
	r := RestoreOutcome{Text: text, Count: n, DenyReason: DenyReason(err)}
	if err == nil {
		r.Aliases = aliasPattern.FindAllString(s, -1)
	}
	return r, err
}

type MappingEntry struct {
	RuleID         string
	Score          float32
	Context        *MappingContext
	Alias          string
	Category       string
	OriginEngine   string
	HitCount       int64
	RestoreCount   int64
	Restricted     bool
	HostIDs        []string
	HostsTruncated bool
	LastSeenAt     time.Time
}

func (m *Mapper) Stats() (entries, limit, bytes, maxBytes int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked(m.currentTime())
	limit = m.Limit
	if limit == 0 {
		limit = 10000
	}
	return len(m.aliases), limit, m.bytes, m.maxBytes()
}

// Observation hosts are deliberately separate from authorization provenance.
func (m *Mapper) RecordCommittedHits(host string, report RedactReport, at time.Time) {
	m.CommitDetections(report)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, h := range report.Hits {
		if v := m.aliases[h.Alias]; v != nil && h.Count > 0 {
			if v.hitCount == 0 && v.restoreCount == 0 {
				m.committedEntries++
			}
			if v.originEngine == "" {
				v.originEngine = h.Engine
			}
			v.hitCount += h.Count
			v.lastSeenAt = at
			m.observe(v, host)
		}
	}
}
func (m *Mapper) observe(v *mapping, host string) {
	if v.observedHosts[host] {
		return
	}
	// UI metadata has a separate bounded budget; statistics must never consume
	// the alias-conversion budget and change whether a command can be restored.
	if len(v.observedHosts) >= 128 || m.observationBytes+64 > 4<<20 {
		v.hostsTruncated = true
		return
	}
	if v.observedHosts == nil {
		v.observedHosts = map[string]bool{}
	}
	v.observedHosts[host] = true
	m.observationBytes += 64
}
func (m *Mapper) RecordCommittedRestores(host string, aliases []string, at time.Time) {
	m.CommitRestores(aliases)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range aliases {
		if v := m.aliases[a]; v != nil {
			if v.hitCount == 0 && v.restoreCount == 0 {
				m.committedEntries++
			}
			v.restoreCount++
			v.lastSeenAt = at
			m.observe(v, host)
		}
	}
}

// Clear only presentation counters. Aliases, original values and all permission
// provenance survive clearing statistics and remain valid for ongoing work.
func (m *Mapper) ClearCommittedStats() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.committedEntries = 0
	for _, v := range m.aliases {
		m.observationBytes -= 64 * len(v.observedHosts)
		m.observationBytes -= mappingContextBytes(v.context)
		v.context = nil
		v.observedHosts = nil
		v.hitCount = 0
		v.restoreCount = 0
		v.lastSeenAt = time.Time{}
		v.hostsTruncated = false
	}
}
func (m *Mapper) ListEntries(host, category, alias string, offset, limit int) ([]MappingEntry, int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked(m.currentTime())
	all := []MappingEntry{}
	for _, v := range m.aliases {
		if alias != "" && v.alias != alias {
			continue
		}
		if v.hitCount == 0 && v.restoreCount == 0 || host != "" && !v.observedHosts[host] || category != "" && Category(v.kind) != category {
			continue
		}
		ids := []string{}
		for id := range v.observedHosts {
			if id != "" {
				ids = append(ids, id)
			}
		}
		sort.Strings(ids)
		var context *MappingContext
		if v.context != nil && (host == "" || v.context.HostID == host) {
			copy := *v.context
			context = &copy
		}
		all = append(all, MappingEntry{RuleID: v.ruleID, Score: v.score, Context: context, Alias: v.alias, Category: Category(v.kind), OriginEngine: v.originEngine, HitCount: v.hitCount, RestoreCount: v.restoreCount, Restricted: v.restricted, HostIDs: ids, HostsTruncated: v.hostsTruncated, LastSeenAt: v.lastSeenAt})
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].LastSeenAt.Equal(all[j].LastSeenAt) {
			return all[i].LastSeenAt.After(all[j].LastSeenAt)
		}
		return all[i].Alias < all[j].Alias
	})
	total := len(all)
	offset = max(0, min(offset, total))
	limit = max(0, limit)
	return all[offset : offset+min(limit, total-offset)], total
}
func (m *Mapper) Reveal(alias string) (string, int, bool, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked(m.currentTime())
	v := m.aliases[alias]
	if v == nil || v.hitCount == 0 && v.restoreCount == 0 {
		return "", 0, false, false
	}
	n := len(v.value)
	end := min(n, 4<<10)
	for end > 0 && end < n && !utf8.RuneStart(v.value[end]) {
		end--
	}
	return strings.Clone(v.value[:end]), n, end < n, true
}

func (m *Mapper) CommittedCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked(m.currentTime())
	return m.committedEntries
}

// ExceptionFromAlias is desktop-only through Core. Restriction/provenance checks
// use the complete in-memory value, never a truncated reveal or AI supplied text.
func (m *Mapper) ExceptionFromAlias(alias, host string) (AllowTerm, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked(m.currentTime())
	v := m.aliases[alias]
	if v == nil || v.hitCount == 0 {
		return AllowTerm{}, protocol.Fail("NOT_FOUND", "没有此代号的已交付替换记录")
	}
	category := Category(v.kind)
	if v.restricted || category != "pii" && category != "network" {
		return AllowTerm{}, protocol.Fail("PERMISSION_DENIED", "凭据、自定义敏感词与主机元信息不能加入例外")
	}
	if !v.observedHosts[host] {
		return AllowTerm{}, protocol.Fail("PERMISSION_DENIED", "此代号未在目标主机的输出中交付")
	}
	return AllowTerm{Value: v.value, Category: category, HostID: host}, nil
}
