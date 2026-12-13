package redact

// HostContext captures only the host-specific evidence needed for a combined
// diagnostic scan. It does not grant access to any host or widen alias restore.
type HostContext struct {
	HostID         string
	Hidden         []string
	NetworkTargets []string
}

// WithHostContexts preserves the union of protections from sequential host
// projection without scanning the same diagnostic once per host. An exception
// survives only when every protected host would have allowed that exact value.
func (e *Engine) WithHostContexts(contexts []HostContext) *Engine {
	copy := *e
	if len(contexts) == 0 {
		return &copy
	}
	copy.HostID = contexts[0].HostID
	copy.HiddenExtras = append([]string{}, e.HiddenExtras...)
	copy.diagnosticAliasHosts = map[string]string{}
	copy.diagnosticTargetHosts = map[string]string{}
	hosts := map[string]bool{}
	targets := []string{}
	for _, context := range contexts {
		hosts[context.HostID] = true
		targets = append(targets, context.NetworkTargets...)
		for _, target := range context.NetworkTargets {
			value := canonicalNetworkTarget(target)
			if value != "" {
				if _, exists := copy.diagnosticTargetHosts[value]; !exists {
					copy.diagnosticTargetHosts[value] = context.HostID
				}
			}
		}
		copy.HiddenExtras = append(copy.HiddenExtras, context.Hidden...)
		for _, value := range context.Hidden {
			if _, exists := copy.diagnosticAliasHosts[value]; !exists {
				copy.diagnosticAliasHosts[value] = context.HostID
			}
		}
	}
	// Deduplicate before indexing; shared jump hosts and users are common.
	values := make([]knownValue, 0, len(copy.HiddenExtras))
	seenHidden := map[string]bool{}
	copy.HiddenExtras = append([]string{}, copy.HiddenExtras...)
	hidden := copy.HiddenExtras[:0]
	for _, value := range copy.HiddenExtras {
		if value != "" && !seenHidden[value] {
			seenHidden[value] = true
			hidden = append(hidden, value)
			values = append(values, knownValue{value: value, kind: "HOST", eligible: true})
		}
	}
	copy.HiddenExtras = hidden
	copy.diagnosticHidden = buildKnownIndex(values)
	type key struct{ category, value string }
	type coverage struct {
		global bool
		hosts  map[string]bool
	}
	exceptions := map[key]*coverage{}
	keyFor := func(term AllowTerm) key {
		value := term.Value
		if term.Category == "network" {
			value = canonicalNetworkTarget(value)
		}
		return key{term.Category, value}
	}
	for _, term := range e.Config.AllowTerms {
		k := keyFor(term)
		entry := exceptions[k]
		if entry == nil {
			entry = &coverage{hosts: map[string]bool{}}
			exceptions[k] = entry
		}
		if term.HostID == "" {
			entry.global = true
		} else if hosts[term.HostID] {
			entry.hosts[term.HostID] = true
		}
	}
	copy.Config.AllowTerms = []AllowTerm{}
	seen := map[key]bool{}
	for _, term := range e.Config.AllowTerms {
		k := keyFor(term)
		entry := exceptions[k]
		if !seen[k] && (entry.global || len(entry.hosts) == len(hosts)) {
			term.HostID = ""
			copy.Config.AllowTerms = append(copy.Config.AllowTerms, term)
			seen[k] = true
		}
	}
	return copy.WithNetworkTargets(targets...)
}
