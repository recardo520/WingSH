package redact

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestMappingContextUsesOnlyCommittedRedactedText(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "host-a"
	safe, report := e.TextWithReport(`configuration: {"AppSecret":"fixture-secret","session_key":"fixture-session"} service=checkout`)
	e.Map.RecordCommittedContexts("host-a", "job_output", "job-1", safe, report)
	if _, total := e.Map.ListEntries("", "", "", 0, 100); total != 0 {
		t.Fatal("uncommitted contexts became visible")
	}
	e.Map.RecordCommittedHits("host-a", report, time.Now())
	_, _, before, _ := e.Map.Stats()
	e.Map.RecordCommittedContexts("host-a", "job_output", "job-1", safe, report)
	_, _, after, _ := e.Map.Stats()
	entries, _ := e.Map.ListEntries("", "", "", 0, 100)
	if len(entries) != 2 || after != before {
		t.Fatal("display contexts consumed conversion capacity")
	}
	for _, entry := range entries {
		context := entry.Context
		if context == nil || context.Channel != "job_output" || context.SourceID != "job-1" || context.HostID != "host-a" {
			t.Fatal("committed source context missing", context)
		}
		text, err := json.Marshal(context)
		if err != nil || strings.Contains(string(text), "fixture-secret") || strings.Contains(string(text), "fixture-session") || strings.Contains(string(text), AliasPrefix) {
			t.Fatal("context exposed original or fragmented another alias", string(text), err)
		}
		if !strings.Contains(context.Before+context.After, "AppSecret") || !strings.Contains(context.Before+context.After, "[已脱敏]") {
			t.Fatal("surrounding field names or neighbouring redaction missing", context)
		}
		context.Before = "caller-mutation"
	}
	entries, _ = e.Map.ListEntries("", "", "", 0, 100)
	if entries[0].Context.Before == "caller-mutation" {
		t.Fatal("caller mutated mapper presentation state")
	}
	if _, err := e.Map.RestoreWithReport(entries[0].Alias, "host-b", 8192, ruleConfig(), false); DenyReason(err) != DenyCrossHost {
		t.Fatal("context observation granted cross-host restoration")
	}
	e.Map.RecordCommittedHits("host-b", report, time.Now())
	filtered, _ := e.Map.ListEntries("host-b", "", "", 0, 100)
	if filtered[0].Context != nil {
		t.Fatal("host filter returned another host's example")
	}
	e.Map.ClearCommittedStats()
	if e.Map.observationBytes != 0 {
		t.Fatal("clear retained context memory accounting", e.Map.observationBytes)
	}
	e.Map.RecordCommittedHits("host-a", report, time.Now())
	entries, _ = e.Map.ListEntries("", "", "", 0, 100)
	if entries[0].Context != nil {
		t.Fatal("clear resurrected an old context")
	}
}

func TestMappingContextBoundsUTF8AndObservationMemory(t *testing.T) {
	e := New(ruleConfig(), nil)
	safe, report := e.TextWithReport("AppSecret=fixture-secret")
	alias := strings.TrimPrefix(safe, "AppSecret=")
	safe = "previous-line\n" + strings.Repeat("中🙂", 200) + "AppSecret=" + alias + strings.Repeat("🙂文", 200) + "\nnext-line"
	e.Map.RecordCommittedHits("host-a", report, time.Now())
	e.Map.RecordCommittedContexts("host-a", "terminal", strings.Repeat("终🙂", 200), safe, report)
	entries, _ := e.Map.ListEntries("", "", "", 0, 100)
	context := entries[0].Context
	if context == nil {
		t.Fatal("context missing")
	}
	for _, text := range []string{context.Before, context.After, context.SourceID} {
		if !utf8.ValidString(text) || strings.ContainsRune(text, utf8.RuneError) || strings.Contains(text, "previous-line") || strings.Contains(text, "next-line") {
			t.Fatal("invalid UTF-8 or unrelated line", text)
		}
	}
	if len([]rune(context.Before)) > 73 || len([]rune(context.After)) > 73 || len([]rune(context.SourceID)) > 257 {
		t.Fatal("context bounds exceeded")
	}
	e.Map.observationBytes = 4 << 20
	e.Map.RecordCommittedContexts("host-a", "terminal", strings.Repeat("source", 200), safe, report)
	if e.Map.observationBytes > 4<<20 {
		t.Fatal("context exceeded observation budget")
	}
}
