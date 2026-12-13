package redact

import (
	"reflect"
	"strings"
	"testing"
)

func TestDiagnosticHiddenIndexPreservesHostBoundaries(t *testing.T) {
	c := ruleConfig()
	c.HideHostMeta = true
	contexts := []HostContext{
		{HostID: "a", Hidden: []string{"bob", "host.internal", "/home/bob", "root", ""}},
		{HostID: "b", Hidden: []string{"bob", "bobsmith", "host.internal", "/home/bob/.ssh"}},
	}
	e := New(c, nil).WithHostContexts(contexts)
	if len(e.HiddenExtras) != 6 {
		t.Fatal("shared metadata was not deduplicated", e.HiddenExtras)
	}
	for _, text := range []string{
		"bob bobsmith bobsmithy host.internal sub.host.internal",
		"root cause; user=root; /home/bob/.ssh /home/bob",
		"主机host.internal；用户bob。",
	} {
		plain := *e
		plain.diagnosticHidden = nil
		indexed := mergeSpans(e.Spans(text))
		sequential := mergeSpans(plain.Spans(text))
		if !reflect.DeepEqual(indexed, sequential) {
			t.Fatalf("indexed metadata changed boundaries for %q: %v != %v", text, indexed, sequential)
		}
	}
	if safe := e.Text("bob bobsmith host.internal"); strings.Contains(safe, "bob") || strings.Contains(safe, "host.internal") {
		t.Fatal("aggregated metadata leaked", safe)
	}
}
