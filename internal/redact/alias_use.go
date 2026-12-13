package redact

import "strconv"

// AliasUse pins mappings during one response or accepted input. It never holds
// the mapper mutex across detection, network traffic or persistence.
type AliasUse struct {
	mapper *Mapper
	values map[*mapping]struct{}
	closed bool
}

func (m *Mapper) BeginUse() *AliasUse {
	return &AliasUse{mapper: m, values: map[*mapping]struct{}{}}
}

// Caller holds mapper.mu. A closed use can remain in an immutable stream cache;
// the next reader replaces its engine with that reader's current use.
func (u *AliasUse) pinLocked(v *mapping) {
	if u == nil || u.closed {
		return
	}
	if _, ok := u.values[v]; !ok {
		u.values[v] = struct{}{}
		v.pins++
	}
}

// Pin validates the entire text before pinning anything. Cache hits count as
// activity, but missing aliases must be regenerated from the original source.
func (u *AliasUse) Pin(text string) bool {
	m := u.mapper
	m.mu.Lock()
	defer m.mu.Unlock()
	if u.closed {
		return false
	}
	now := m.currentTime()
	m.pruneExpiredLocked(now)
	tokens := aliasPattern.FindAllString(text, -1)
	for _, token := range tokens {
		if m.aliases[token] == nil {
			return false
		}
	}
	for _, token := range tokens {
		v := m.aliases[token]
		m.touchLocked(v, now)
		u.pinLocked(v)
	}
	return true
}

func (u *AliasUse) Close() {
	m := u.mapper
	m.mu.Lock()
	defer m.mu.Unlock()
	if !u.closed {
		for v := range u.values {
			v.pins--
		}
		u.values = nil
		u.closed = true
	}
}

func (m *Mapper) Generation() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked(m.currentTime())
	return m.generation
}

func (e *Engine) WithAliasUse(use *AliasUse) *Engine {
	copy := *e
	copy.aliasUse = use
	return &copy
}

func (e *Engine) scopeAliases() (*Engine, func()) {
	if e.aliasUse != nil {
		return e, func() {}
	}
	u := e.Map.BeginUse()
	return e.WithAliasUse(u), u.Close
}

// CacheVersion also expires views containing aliases retired by LRU or TTL.
func (e *Engine) CacheVersion() string {
	return e.Version() + ":aliases-" + strconv.FormatUint(e.Map.Generation(), 10)
}
