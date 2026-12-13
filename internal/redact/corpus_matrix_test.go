package redact_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"wingsh/internal/guardmodel"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/terminal"
)

func assertCorpusOutput(t *testing.T, sample privacyCorpusCase, source, safe string, mapper *redact.Mapper) {
	t.Helper()
	spans := corpusCoveredRanges(t, source, safe, mapper)
	for _, value := range corpusLeaksSource(sample, source, spans) {
		t.Errorf("incomplete protection: %q in %q", value, safe)
	}
	for _, value := range corpusFalsePositives(sample, source, spans) {
		t.Errorf("ordinary source range masked: %q in %q", value, safe)
	}
	for _, value := range sample.MustPreserve {
		if !strings.Contains(safe, value) {
			t.Errorf("ordinary content changed: %q in %q", value, safe)
		}
	}
	if restored, _, err := mapper.Restore(safe, "fixture", 4<<20); err != nil || restored != source {
		t.Errorf("restore failed: %v", err)
	}
}

// Rule regressions run in ordinary CI. Real-model checks remain explicit and
// never substitute a mock detector or download weights when the model is absent.
func TestPrivacyCorpusRules(t *testing.T) {
	for _, sample := range loadPrivacyCorpus(t).Cases {
		if !containsMode(sample.Modes, "rules") {
			continue
		}
		t.Run(sample.ID, func(t *testing.T) {
			e := buildCorpusEngine(sample, "rules", &redact.Mapper{}, nil)
			got, err := e.Filter(t.Context(), sample.Text)
			if err != nil {
				t.Fatal(err)
			}
			assertCorpusOutput(t, sample, redact.StripANSI(sample.Text), got, e.Map)
			if second, err := e.Filter(t.Context(), got); err != nil || second != got {
				t.Fatal("re-reading changed protected output", err)
			}
		})
	}
}

func containsMode(modes []string, mode string) bool {
	for _, value := range modes {
		if value == mode {
			return true
		}
	}
	return false
}

func matrixDetector(t *testing.T) redact.Detector {
	t.Helper()
	dir := os.Getenv("WINGSH_GUARD_MODEL")
	if dir == "" {
		return nil
	}
	model, err := guardmodel.Open(dir, nativeTestCache(t), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(model.Close)
	t.Logf("actual model backend: %s", model.Backend().Name)
	return nativeDetector{model}
}

// Variants are byte-preserving transformations of independent golden values.
// Split tests expose each prefix before appending the rest, so buffering errors
// cannot be hidden by submitting a complete batch in one Append call.
func TestPrivacySyntaxAndSplitMatrix(t *testing.T) {
	detector := matrixDetector(t)
	seeds := []privacyCorpusCase{
		{ID: "env", Text: "PASSWORD=FixtureMatrixSecret81\nport=3306\n", MustRedact: []string{"FixtureMatrixSecret81"}, MustPreserve: []string{"PASSWORD=", "port=3306"}},
		{ID: "json", Text: "{\"client_secret\":\"FixtureMatrixSecret82\",\"retries\":3}\n", MustRedact: []string{"FixtureMatrixSecret82"}, MustPreserve: []string{"\"client_secret\":\"", "\",\"retries\":3}"}},
		{ID: "mysql", Text: "mysql -p'Fixture Matrix Secret83' --port=3306\n", MustRedact: []string{"Fixture Matrix Secret83"}, MustPreserve: []string{"mysql -p'", "' --port=3306"}},
		{ID: "url", Text: "postgres://svc:FixtureMatrixSecret84@db.internal:5432/app?sslmode=require&token=FixtureMatrixToken84\n", MustRedact: []string{"FixtureMatrixSecret84", "db.internal", "FixtureMatrixToken84"}, MustPreserve: []string{":5432/app?sslmode=require&token="}},
		{ID: "chinese", Text: "🙂连接10.24.35.46失败，手机13800138000核实\n密码：FixtureMatrixSecret85\n", MustRedact: []string{"10.24.35.46", "13800138000", "FixtureMatrixSecret85"}, MustPreserve: []string{"🙂连接", "失败，手机", "核实", "密码："}},
		{ID: "pem", Text: "-----BEGIN PRIVATE KEY-----\nFixtureMatrixPrivateKey86\n-----END PRIVATE KEY-----\nport=443\n", MustRedact: []string{"FixtureMatrixPrivateKey86"}, MustPreserve: []string{"port=443"}},
	}
	variants := []struct {
		name      string
		transform func(string) string
	}{
		{"lf", func(s string) string { return s }},
		{"crlf", func(s string) string { return strings.ReplaceAll(s, "\n", "\r\n") }},
		{"indent", func(s string) string { return "\t" + strings.ReplaceAll(s, "\n", "\n\t") }},
		{"ansi", func(s string) string { return "\x1b[32m" + s + "\x1b[0m" }},
	}
	totalCuts := 0
	for _, seed := range seeds {
		for _, variant := range variants {
			sample := seed
			sample.Text = variant.transform(seed.Text)
			for _, mode := range []string{"rules", "rules+model"} {
				if mode == "rules+model" && detector == nil {
					continue
				}
				t.Run(seed.ID+"/"+variant.name+"/"+mode, func(t *testing.T) {
					// Test file bytes separately, including CRLF and literal ANSI.
					e := buildCorpusEngine(sample, mode, &redact.Mapper{}, detector)
					file, err := e.FilterFile(t.Context(), sample.Text)
					if err != nil {
						t.Fatal(err)
					}
					assertCorpusOutput(t, sample, sample.Text, file, e.Map)
					for cut := 0; cut <= len(sample.Text); cut++ {
						// OutputEvent.Text is UTF-8. ANSI and ASCII secrets may split
						// at every byte; UTF-8 transport is tested at every rune edge.
						if cut < len(sample.Text) && !utf8.RuneStart(sample.Text[cut]) {
							continue
						}
						// All byte cuts use rules; real model runs the same variants
						// with byte-sized incremental events below.
						if mode == "rules+model" && cut != len(sample.Text)/2 {
							continue
						}
						totalCuts++
						checkCorpusStreamCut(t, sample, mode, detector, cut)
					}
					checkCorpusByteStream(t, sample, mode, detector)
				})
			}
		}
	}
	t.Logf("split positions checked: %d", totalCuts)
}

func readCorpusStream(t *testing.T, stream *redact.Stream) string {
	t.Helper()
	var out strings.Builder
	var after uint64
	for {
		page, err := stream.Page(after, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range page.Events {
			if len(event.Data) > 0 {
				t.Fatal("raw bytes returned by privacy stream")
			}
			out.WriteString(event.Text)
		}
		if !page.HasMore {
			break
		}
		if page.NextAfter <= after {
			t.Fatal("pagination made no progress")
		}
		after = page.NextAfter
	}
	return out.String()
}

func checkCorpusStreamCut(t *testing.T, sample privacyCorpusCase, mode string, detector redact.Detector, cut int) {
	t.Helper()
	e := buildCorpusEngine(sample, mode, &redact.Mapper{}, detector)
	stream := redact.NewStream(e)
	first := sample.Text[:cut]
	if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: first}}, 1, false); err != nil {
		t.Fatal(err)
	}
	// Every published byte must belong to fully resolved lines. Compare source
	// coverage on that prefix rather than checking for whole-secret disappearance.
	partial := readCorpusStream(t, stream)
	if partial != "" {
		restored, _, err := e.Map.Restore(partial, "fixture", 4<<20)
		if err != nil || !strings.HasPrefix(redact.StripANSI(first), restored) {
			t.Fatalf("cut=%d invalid published prefix: %v", cut, err)
		}
		for _, span := range corpusRequiredRanges(sample, redact.StripANSI(sample.Text)) {
			if span.Start < len(restored) && span.End > len(restored) {
				t.Fatalf("cut=%d published an unfinished sensitive value", cut)
			}
		}
		prefix := sample
		prefix.Text = restored
		spans := corpusCoveredRanges(t, restored, partial, e.Map)
		if leaks := corpusLeaks(prefix, spans); len(leaks) > 0 {
			t.Fatalf("cut=%d early leak: %v", cut, leaks)
		}
	}
	if err := stream.Append([]protocol.OutputEvent{{Seq: 2, Stream: "stdout", Text: sample.Text[cut:]}}, 1, true); err != nil {
		t.Fatal(err)
	}
	assertCorpusOutput(t, sample, redact.StripANSI(sample.Text), readCorpusStream(t, stream), e.Map)
}

func checkCorpusByteStream(t *testing.T, sample privacyCorpusCase, mode string, detector redact.Detector) {
	t.Helper()
	e := buildCorpusEngine(sample, mode, &redact.Mapper{}, detector)
	stream := redact.NewStream(e)
	seq := uint64(0)
	for pos := 0; pos < len(sample.Text); {
		_, size := utf8.DecodeRuneInString(sample.Text[pos:])
		seq++
		if err := stream.Append([]protocol.OutputEvent{{Seq: seq, Stream: "stdout", Text: sample.Text[pos : pos+size]}}, 1, false); err != nil {
			t.Fatal(err)
		}
		pos += size
	}
	if err := stream.Append(nil, 1, true); err != nil {
		t.Fatal(err)
	}
	safe := readCorpusStream(t, stream)
	assertCorpusOutput(t, sample, redact.StripANSI(sample.Text), safe, e.Map)
	if again := readCorpusStream(t, stream); again != safe {
		t.Fatal("re-reading stream changed aliases")
	}
}

func TestPrivacyTerminalWidthMatrix(t *testing.T) {
	detector := matrixDetector(t)
	ids := map[string]bool{"E01-01": true, "E04-01": true, "E05-02": true, "E06-01": true, "E07-02": true, "E08-04": true, "E09-01": true, "E10-01": true, "E11-01": true, "E13-02": true}
	for _, sample := range loadPrivacyCorpus(t).Cases {
		if !ids[sample.ID] {
			continue
		}
		for _, width := range []int{40, 100, 160} {
			for _, mode := range []string{"rules", "rules+model"} {
				if detector == nil && mode == "rules+model" {
					continue
				}
				t.Run(fmt.Sprintf("%s/%d/%s", sample.ID, width, mode), func(t *testing.T) {
					vt, err := terminal.New(width, 80)
					if err != nil {
						t.Fatal(err)
					}
					defer vt.Close()
					if err := vt.Append([]byte(strings.ReplaceAll(sample.Text, "\n", "\r\n"))); err != nil {
						t.Fatal(err)
					}
					e := buildCorpusEngine(sample, mode, &redact.Mapper{}, detector)
					original := vt.Snapshot()
					screen, err := e.FilterScreen(t.Context(), original)
					if err != nil {
						t.Fatal(err)
					}
					// Screen aliases preserve logical values across soft wraps.
					// Flatten only wrap rows for evaluating original source ranges.
					plain, safe := corpusScreenText(original, original.Lines), corpusScreenText(original, screen.Lines)
					visibleSample := sample
					visibleSample.MustPreserve = append([]string(nil), sample.MustPreserve...)
					for i, value := range visibleSample.MustPreserve {
						// These fixtures have tabs only at line starts; VT expands
						// each one to the next 8-column tab stop before redaction.
						visibleSample.MustPreserve[i] = strings.ReplaceAll(value, "\t", "        ")
					}
					assertCorpusOutput(t, visibleSample, plain, safe, e.Map)
				})
			}
		}
	}
}

func TestPrivacyCategorySwitchMatrix(t *testing.T) {
	detector := matrixDetector(t)
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		for bits := 0; bits < 8; bits++ {
			t.Run(fmt.Sprintf("%s/%03b", mode, bits), func(t *testing.T) {
				cfg := redact.DefaultConfig()
				cfg.Mode = mode
				cfg.Secrets, cfg.Network, cfg.PII = bits&1 != 0, bits&2 != 0, bits&4 != 0
				e := redact.New(cfg, nil)
				e.HostID, e.Detector = "fixture", detector
				input := "PASSWORD=FixtureSwitch81\nhost=db.internal\nmobile=13800138000\nstatus:200\n"
				out, err := e.Filter(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				for i, value := range []string{"FixtureSwitch81", "db.internal", "13800138000"} {
					if strings.Contains(out, value) != (bits&(1<<i) == 0) {
						t.Errorf("category switch %d ignored: %q", i, out)
					}
				}
				if !strings.Contains(out, "status:200") {
					t.Fatal("unrelated field changed", out)
				}
				if restored, _, err := e.Map.RestoreFor(out, "fixture", 4096, cfg); err != nil || restored != input {
					t.Fatal("enabled aliases failed to restore", err)
				}
			})
		}
	}
}

func TestPrivacySixteenConcurrentOutputs(t *testing.T) {
	detector := matrixDetector(t)
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		t.Run(mode, func(t *testing.T) {
			mapper := &redact.Mapper{}
			for worker := 0; worker < 16; worker++ {
				t.Run(fmt.Sprintf("terminal-%02d", worker), func(t *testing.T) {
					t.Parallel()
					cfg := redact.DefaultConfig()
					cfg.Mode = mode
					e := redact.New(cfg, mapper)
					e.Detector = detector
					e.HostID = fmt.Sprintf("host-%02d", worker)
					secret := fmt.Sprintf("FixtureConcurrentSecret%02d", worker)
					input := "PASSWORD=" + secret + "\nGET https://github.com/org/app status:200\npeer=10.21.31.41:443\n"
					var first string
					for iteration := 0; iteration < 12; iteration++ {
						out, err := e.Filter(t.Context(), input)
						if err != nil || strings.Contains(out, secret) || strings.Contains(out, "10.21.31.41") || !strings.Contains(out, "https://github.com/org/app status:200") {
							t.Fatal("concurrent output leaked or changed", out, err)
						}
						if first == "" {
							first = out
						} else if first != out {
							t.Fatal("concurrent alias changed")
						}
						if restored, _, err := mapper.Restore(out, e.HostID, 4096); err != nil || restored != input {
							t.Fatal("concurrent restore failed", err)
						}
					}
					if _, _, err := mapper.Restore(first, "unrelated-host", 4096); err == nil {
						t.Fatal("concurrent map granted cross-host secret access")
					}
				})
			}
		})
	}
}

func BenchmarkPrivacyOperationsCorpus(b *testing.B) {
	text := strings.Repeat("2026-12-03T10:15:30Z INFO status:200 duration_ms=15 GET https://github.com/org/app\n", 1000) + "DB_PASSWORD=FixtureBenchSecret81\nhost=db.internal\n"
	for _, mode := range []string{"rules", "rules+model"} {
		b.Run(mode, func(b *testing.B) {
			var detector redact.Detector
			if mode == "rules+model" {
				dir := os.Getenv("WINGSH_GUARD_MODEL")
				if dir == "" {
					b.Skip("local model not supplied")
				}
				model, err := guardmodel.Open(dir, nativeTestCache(b), false)
				if err != nil {
					b.Fatal(err)
				}
				defer model.Close()
				detector = nativeDetector{model}
			}
			cfg := redact.DefaultConfig()
			cfg.Mode = mode
			e := redact.New(cfg, nil)
			e.Detector = detector
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				got, err := e.Filter(context.Background(), text)
				if err != nil || strings.Contains(got, "FixtureBenchSecret81") || !strings.Contains(got, "status:200") {
					b.Fatal("invalid benchmark output", err)
				}
			}
		})
	}
}

// Compare logical terminal lines: physical rows contain padding, while soft
// wraps are a display boundary rather than bytes emitted by the process.
func corpusScreenText(original protocol.TerminalScreen, lines []string) string {
	var text strings.Builder
	for i, line := range lines {
		if i >= len(original.Wrapped) || !original.Wrapped[i] {
			text.WriteString(strings.TrimRight(line, " "))
			text.WriteByte('\n')
		} else {
			text.WriteString(line)
		}
	}
	return text.String()
}

// The screen projection keeps occupied row positions by adding blank rows
// after a multiline alias. Remove only those verified structural separators
// before checking source-byte coverage and exact semantic restoration.
func corpusScreenProjection(t *testing.T, original protocol.TerminalScreen, lines []string, mapper *redact.Mapper) string {
	t.Helper()
	safe := corpusScreenText(original, lines)
	var out strings.Builder
	pos := 0
	for _, at := range corpusAliasPattern.FindAllStringIndex(safe, -1) {
		out.WriteString(safe[pos:at[1]])
		value, _, err := mapper.Restore(safe[at[0]:at[1]], "fixture", 4<<20)
		if err != nil {
			t.Fatal("screen alias restore failed", err)
		}
		pos = at[1]
		for n := strings.Count(value, "\n"); n > 0; n-- {
			if pos >= len(safe) || safe[pos] != '\n' {
				t.Fatal("multiline alias lost structural screen rows")
			}
			pos++
		}
	}
	out.WriteString(safe[pos:])
	return out.String()
}
