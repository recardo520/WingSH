package redact

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
)

func reportCount(r RedactReport) int64 {
	var n int64
	for _, h := range r.Hits {
		n += h.Count
	}
	return n
}
func TestReportsAreUncommittedAndPreserveAttribution(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	config.CustomTerms = []string{"fixture-codename"}
	mapper := &Mapper{}
	e := New(config, mapper)
	e.HostID = "host-a"
	e.Detector = &fixtureDetector{}
	safe, report, err := e.FilterWithReport(context.Background(), "TOKEN=fixture-token\n10.23.45.67 张三 fixture-codename\n")
	if err != nil || strings.Contains(safe, "fixture-token") || reportCount(report) != 4 {
		t.Fatal("incorrect report", safe, report, err)
	}
	counts := map[string]int64{}
	for _, h := range report.Hits {
		counts[h.Engine] += h.Count
	}
	if counts["rule"] != 2 || counts["model_only"] != 1 || counts["custom"] != 1 {
		t.Fatal("lost engine attribution", counts)
	}
	if _, n := mapper.ListEntries("", "", "", 0, 100); n != 0 {
		t.Fatal("detection published uncommitted candidates")
	}
	mapper.RecordCommittedHits("host-a", report, time.Now())
	entries, total := mapper.ListEntries("", "", "", 0, 100)
	if total != 4 {
		t.Fatal("committed entities missing", total)
	}
	b, _ := json.Marshal(entries)
	for _, raw := range []string{"fixture-token", "10.23.45.67", "张三", "fixture-codename"} {
		if strings.Contains(string(b), raw) {
			t.Fatal("metadata contains original value")
		}
	}
	for _, v := range entries {
		value, n, truncated, ok := mapper.Reveal(v.Alias)
		if !ok || value == "" || n != len(value) || truncated {
			t.Fatal("reveal failed")
		}
	}
	e.Detector = &fixtureDetector{fail: true}
	_, failed, err := e.FilterWithReport(context.Background(), "TOKEN=failed-only-value\n")
	if err == nil || len(failed.Hits) != 0 {
		t.Fatal("failed inference produced commit evidence")
	}
	if _, n := mapper.ListEntries("", "", "", 0, 100); n != 4 {
		t.Fatal("failed detection became a visible entity")
	}
}
func TestScreenAndStreamReportsOnlyCoverDeliveredReplacements(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "a"
	screen, report, err := e.FilterScreenWithReport(context.Background(), protocol.TerminalScreen{Columns: 40, Rows: 2, Lines: []string{"TOKEN=fixture-", "wrapped-secret"}, Wrapped: []bool{true, false}})
	if err != nil || reportCount(report) != 1 || strings.Contains(strings.Join(screen.Lines, ""), "wrapped-secret") {
		t.Fatal(screen, report, err)
	}
	s := NewStream(e)
	if err = s.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "TOKEN=split-"}, {Seq: 2, Stream: "stderr", Text: "safe\n"}}, 1, false); err != nil {
		t.Fatal(err)
	}
	_, r, err := s.PageWithReport(0, 1)
	if err != nil || reportCount(r) != 0 {
		t.Fatal("unresolved secret was counted", r, err)
	}
	if err = s.Append([]protocol.OutputEvent{{Seq: 3, Stream: "stdout", Text: "secret\n"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	_, r, err = s.PageWithReport(0, 1)
	if err != nil || reportCount(r) != 1 || r.Hits[0].Seq != 3 {
		t.Fatal("split delivery report", r, err)
	}
	_, r, err = s.PageWithReport(3, 1)
	if err != nil || reportCount(r) != 0 {
		t.Fatal("reported content outside requested page")
	}
}
func TestObservationDoesNotGrantRestoreRightsOrConsumeAliasBudget(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "a"
	alias, report := e.TextWithReport("TOKEN=fictional-source-secret")
	alias = strings.TrimPrefix(alias, "TOKEN=")
	_, _, before, _ := e.Map.Stats()
	e.Map.RecordCommittedHits("b", report, time.Now())
	_, _, after, _ := e.Map.Stats()
	if after != before {
		t.Fatal("UI statistics consumed conversion capacity")
	}
	if _, err := e.Map.RestoreWithReport(alias, "b", 4096, ruleConfig(), false); DenyReason(err) != DenyCrossHost {
		t.Fatal("observation changed provenance", err)
	}
	e.Map.ClearCommittedStats()
	if _, n := e.Map.ListEntries("", "", "", 0, 100); n != 0 {
		t.Fatal("clear retained presentation counts")
	}
	restored, _, err := e.Map.Restore(alias, "a", 4096)
	if err != nil || restored != "fictional-source-secret" {
		t.Fatal("clear destroyed live aliases", err)
	}
}
func TestRestoreReportsStructuredDenialsAndBoundedReveal(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "a"
	cases := []struct {
		value, host string
		config      Config
		shell       bool
		want        string
	}{
		{e.alias("SECRET", "unsafe value"), "a", ruleConfig(), true, DenyUnsafeShell},
		{e.alias("SECRET", "source-secret"), "b", ruleConfig(), false, DenyCrossHost},
		{"sx-sec-r6mrojdofkuh", "a", ruleConfig(), false, DenyExpired},
		{AliasPrefix + "invalid", "a", ruleConfig(), false, DenyUnknown},
		{AliasCapacity, "a", ruleConfig(), false, DenyCapacity},
	}
	disabled := ruleConfig()
	disabled.Secrets = false
	cases = append(cases, struct {
		value, host string
		config      Config
		shell       bool
		want        string
	}{e.alias("SECRET", "disabled-secret"), "a", disabled, false, DenyCategory})
	for _, tc := range cases {
		r, err := e.Map.RestoreWithReport(tc.value, tc.host, 4096, tc.config, tc.shell)
		if err == nil || r.DenyReason != tc.want || r.Count != 0 || len(r.Aliases) != 0 {
			t.Fatalf("denial %s: %+v %v", tc.want, r, err)
		}
	}
	long := strings.Repeat("中", 2000)
	var report RedactReport
	alias := e.WithReport(&report).alias("SECRET", long)
	e.Map.RecordCommittedHits("a", report, time.Now())
	value, n, truncated, ok := e.Map.Reveal(alias)
	if !ok || !truncated || n != len(long) || len(value) > 4096 || !strings.HasPrefix(long, value) {
		t.Fatal("unbounded reveal")
	}
}

func TestMetadataReportsOnlyActualOccurrencesAndLiteralGuards(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.Config.HideHostMeta = true
	var report RedactReport
	got := e.WithReport(&report).Error(protocol.Fail("TEST", "ordinary error"), []string{"private-address"})
	if got.Message != "ordinary error" || reportCount(report) != 0 {
		t.Fatal("missing hidden literal was counted", report)
	}
	got = e.WithReport(&report).Error(protocol.Fail("TEST", "private-address private-address"), []string{"private-address"})
	if strings.Contains(got.Message, "private-address") || reportCount(report) != 2 {
		t.Fatal("repeated literal not counted exactly", report)
	}
	s := NewStream(e)
	if err := s.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: "<REDACTED_OVERSIZE_EVENT>\n"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	_, r, err := s.PageWithReport(0, 1)
	if err != nil || reportCount(r) != 0 {
		t.Fatal("a literal printed marker was counted as redaction", r, err)
	}
}

func TestModelBatchExpandedEventPreservesContentAndHits(t *testing.T) {
	config := ruleConfig()
	config.Mode = "rules+model"
	mapper := &Mapper{}
	e := New(config, mapper)
	e.HostID = "host-a"
	e.Detector = &fixtureDetector{}
	raw := strings.Repeat("10.23.45.67 ", 1600) + "\n"
	if len(raw) >= 64<<10 {
		t.Fatalf("raw fixture must start under 64 KiB, got %d", len(raw))
	}
	s := NewStream(e)
	if err := s.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: raw}}, 1, false); err != nil {
		t.Fatal(err)
	}
	page, report, err := s.PageWithReport(0, 1)
	if err != nil || len(page.Events) != 1 || strings.Contains(joined(page), "10.23.45.67") || len(aliasPattern.FindAllString(joined(page), -1)) != 1600 || page.NextAfter != 1 {
		t.Fatalf("expanded event lost content: bytes=%d cursor=%d err=%v", len(joined(page)), page.NextAfter, err)
	}
	if reportCount(report) != 1600 {
		t.Fatalf("expanded event did not count delivered aliases: %d", reportCount(report))
	}
	mapper.RecordCommittedHits("host-a", report, time.Now())
	if mapper.CommittedCount() != 1 {
		t.Fatalf("expanded event mapping count: %d", mapper.CommittedCount())
	}
	if err := s.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: "TOKEN=kept-secret\n"}}, 1, true); err != nil {
		t.Fatal(err)
	}
	page, report, err = s.PageWithReport(1, 1)
	if err != nil || len(page.Events) != 1 || strings.Contains(page.Events[0].Text, "kept-secret") {
		t.Fatalf("subsequent event after oversize guard failed: page=%+v err=%v", page, err)
	}
	if reportCount(report) != 1 || report.Hits[0].Seq != 2 || report.Hits[0].Alias == "" {
		t.Fatalf("subsequent event report mismatch: %+v", report)
	}
	mapper.RecordCommittedHits("host-a", report, time.Now())
	if mapper.CommittedCount() != 2 {
		t.Fatalf("expected 2 committed mappings after second event, got %d", mapper.CommittedCount())
	}
}

func TestMappingExactAliasLookupAcrossPages(t *testing.T) {
	e := New(ruleConfig(), nil)
	e.HostID = "source"
	for n := 0; n < 40; n++ {
		_, report := e.TextWithReport("TOKEN=fixture-secret-" + strings.Repeat("x", n+1))
		e.Map.RecordCommittedHits("source", report, time.Now())
	}
	entries, total := e.Map.ListEntries("source", "", "", 0, 100)
	if total != 40 {
		t.Fatalf("want 40 entries, got %d", total)
	}
	alias := entries[35].Alias
	found, count := e.Map.ListEntries("source", "secret", alias, 0, 25)
	if count != 1 || len(found) != 1 || found[0].Alias != alias {
		t.Fatal("exact lookup failed beyond first page", count, found)
	}
	for _, query := range [][3]string{{"other", "", alias}, {"source", "pii", alias}, {"source", "", alias + "x"}} {
		if _, count := e.Map.ListEntries(query[0], query[1], query[2], 0, 25); count != 0 {
			t.Fatal("lookup ignored host, category or exact boundary", query)
		}
	}
	e.Map.ClearCommittedStats()
	if _, count := e.Map.ListEntries("", "", alias, 0, 25); count != 0 {
		t.Fatal("uncommitted alias became visible")
	}
}
