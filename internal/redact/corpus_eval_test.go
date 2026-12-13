package redact_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"wingsh/internal/guardmodel"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/terminal"
)

type privacyCorpusManifest struct {
	Version     string                  `json:"version"`
	Description string                  `json:"description"`
	Categories  []privacyCorpusCategory `json:"categories"`
	Cases       []privacyCorpusCase     `json:"cases"`
}

type privacyCorpusCategory struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type privacyCorpusHost struct {
	Name           string `json:"name"`
	Address        string `json:"address"`
	User           string `json:"user"`
	PrivateKeyPath string `json:"private_key_path,omitempty"`
}

type privacyCorpusCase struct {
	ID                       string               `json:"id"`
	Category                 string               `json:"category"`
	Title                    string               `json:"title"`
	Modes                    []string             `json:"modes"`
	Text                     string               `json:"text"`
	MustRedact               []string             `json:"must_redact"`
	MustRedactIn             []corpusContextValue `json:"must_redact_in,omitempty"`
	MustPreserve             []string             `json:"must_preserve"`
	Host                     *privacyCorpusHost   `json:"host,omitempty"`
	JumpAddresses            []string             `json:"jump_addresses,omitempty"`
	HideHostMeta             bool                 `json:"hide_host_meta,omitempty"`
	ExtraHiddenUser          string               `json:"extra_hidden_user,omitempty"`
	CustomTerms              []string             `json:"custom_terms,omitempty"`
	AllowTerms               []redact.AllowTerm   `json:"allow_terms,omitempty"`
	TestStreamingAndChannels bool                 `json:"test_streaming_and_channels,omitempty"`
	Note                     string               `json:"note,omitempty"`
}

type corpusContextValue struct {
	Context string `json:"context"`
	Value   string `json:"value"`
}

func loadPrivacyCorpus(t *testing.T) privacyCorpusManifest {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "privacy-corpus", "cases.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read corpus manifest: %v", err)
	}
	var manifest privacyCorpusManifest
	if err := json.Unmarshal(redact.ExpandCredentialFixtures(data), &manifest); err != nil {
		t.Fatalf("parse corpus manifest: %v", err)
	}
	for _, name := range []string{"extended.json", "operations.json", "acceptance.json"} {
		extraPath := filepath.Join("..", "..", "testdata", "privacy-corpus", name)
		extraData, err := os.ReadFile(extraPath)
		if err != nil {
			t.Fatal(err)
		}
		var extra privacyCorpusManifest
		if err := json.Unmarshal(redact.ExpandCredentialFixtures(extraData), &extra); err != nil {
			t.Fatal(err)
		}
		manifest.Cases = append(manifest.Cases, extra.Cases...)
	}
	return manifest
}

// TestPrivacyCorpusValidate always runs in default `go test ./...` so corpus
// JSON structure, category coverage, and sample assertions never silently rot.
func TestPrivacyCorpusValidate(t *testing.T) {
	manifest := loadPrivacyCorpus(t)
	if manifest.Version == "" || manifest.Description == "" {
		t.Fatal("manifest missing version or description")
	}
	if len(manifest.Categories) != 15 {
		t.Fatalf("expected 15 categories, got %d", len(manifest.Categories))
	}
	catCount := make(map[string]int, len(manifest.Categories))
	for _, cat := range manifest.Categories {
		if cat.ID == "" || cat.Name == "" {
			t.Fatalf("invalid category entry: %+v", cat)
		}
		if _, dup := catCount[cat.ID]; dup {
			t.Fatalf("duplicate category id: %s", cat.ID)
		}
		catCount[cat.ID] = 0
	}
	seenIDs := make(map[string]bool, len(manifest.Cases))
	for _, c := range manifest.Cases {
		if c.ID == "" || c.Title == "" || c.Text == "" {
			t.Fatalf("case missing required fields: %+v", c)
		}
		if seenIDs[c.ID] {
			t.Fatalf("duplicate case id: %s", c.ID)
		}
		seenIDs[c.ID] = true
		if _, ok := catCount[c.Category]; !ok {
			t.Fatalf("case %s references unknown category %q", c.ID, c.Category)
		}
		catCount[c.Category]++
		if len(c.Modes) == 0 {
			t.Fatalf("case %s has no modes", c.ID)
		}
		for _, mode := range c.Modes {
			if mode != "rules" && mode != "rules+model" {
				t.Fatalf("case %s has invalid mode %q", c.ID, mode)
			}
		}
		if !utf8.ValidString(c.Text) {
			t.Fatalf("case %s text is not valid UTF-8", c.ID)
		}
		if len(c.Text) > 64<<10 {
			t.Fatalf("case %s exceeds 64 KiB preview size (%d bytes)", c.ID, len(c.Text))
		}
		plain := redact.StripANSI(c.Text)
		redactSet := make(map[string]bool, len(c.MustRedact))
		for _, item := range c.MustRedactIn {
			if item.Value == "" || !strings.Contains(item.Context, item.Value) || !strings.Contains(plain, item.Context) {
				t.Fatalf("case %s has invalid contextual redaction: %+v", c.ID, item)
			}
		}
		for _, item := range c.MustRedact {
			if item == "" {
				t.Fatalf("case %s has empty must_redact item", c.ID)
			}
			if !strings.Contains(plain, item) {
				t.Fatalf("case %s must_redact item %q does not occur in fixture text", c.ID, item)
			}
			redactSet[item] = true
		}
		for _, item := range c.MustPreserve {
			if item == "" {
				t.Fatalf("case %s has empty must_preserve item", c.ID)
			}
			if !strings.Contains(plain, item) {
				t.Fatalf("case %s must_preserve item %q does not occur in fixture text", c.ID, item)
			}
			if redactSet[item] {
				t.Fatalf("case %s lists %q in both must_redact and must_preserve", c.ID, item)
			}
		}
	}
	for _, cat := range manifest.Categories {
		if catCount[cat.ID] == 0 {
			t.Fatalf("category %s (%s) has zero cases", cat.ID, cat.Name)
		}
	}

	// Validate manual preview pack if present.
	manualPath := filepath.Join("..", "..", "testdata", "privacy-corpus", "manual_preview_samples.txt")
	if raw, err := os.ReadFile(manualPath); err == nil {
		if !utf8.Valid(raw) {
			t.Fatalf("%s is not valid UTF-8", manualPath)
		}
		sections := strings.Split(string(raw), "\n=== ")
		if len(sections) < 5 {
			t.Fatalf("%s expected multiple pasteable sections, got %d", manualPath, len(sections))
		}
		for i, sec := range sections {
			if len(sec) > 64<<10 {
				t.Fatalf("%s section %d exceeds 64 KiB (%d bytes)", manualPath, i, len(sec))
			}
		}
	} else if !os.IsNotExist(err) {
		t.Fatalf("read manual preview samples: %v", err)
	}
}

func buildCorpusEngine(c privacyCorpusCase, mode string, mapper *redact.Mapper, detector redact.Detector) *redact.Engine {
	cfg := redact.DefaultConfig()
	cfg.Mode = mode
	cfg.HideHostMeta = c.HideHostMeta
	cfg.CustomTerms = append([]string{}, c.CustomTerms...)
	cfg.AllowTerms = append([]redact.AllowTerm{}, c.AllowTerms...)

	engine := redact.New(cfg, mapper)
	engine.HostID = "fixture"
	engine.Detector = detector
	if c.ExtraHiddenUser != "" {
		engine.HiddenExtras = append(engine.HiddenExtras, c.ExtraHiddenUser)
	}
	if c.Host != nil {
		h := protocol.Host{
			ID:      "fixture",
			Name:    c.Host.Name,
			Address: c.Host.Address,
			User:    c.Host.User,
		}
		h.PrivateKeyPath = c.Host.PrivateKeyPath
		engine = engine.WithHost(h)
	}
	if len(c.JumpAddresses) > 0 {
		engine = engine.WithNetworkTargets(c.JumpAddresses...)
	}
	return engine
}

func splitIntoAdversarialChunks(text string) []string {
	// Cut across ANSI sequences, IPs, domains, and passwords to test cross-chunk
	// buffering and line assembly in redact.Stream.
	const step = 17
	var chunks []string
	for i := 0; i < len(text); {
		end := min(i+step, len(text))
		// Avoid splitting inside a multi-byte UTF-8 rune so OutputEvent.Text stays valid UTF-8.
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end++
		}
		chunks = append(chunks, text[i:end])
		i = end
	}
	return chunks
}

type corpusEvalResult struct {
	CaseID         string   `json:"case_id"`
	Category       string   `json:"category"`
	Mode           string   `json:"mode"`
	Status         string   `json:"status"`
	Leaks          []string `json:"leaks,omitempty"`
	FalsePositives []string `json:"false_positives,omitempty"`
	OtherErrors    []string `json:"other_errors,omitempty"`
	Output         string   `json:"output,omitempty"`
	DurationMS     int64    `json:"duration_ms"`
}

// TestPrivacyCorpusEval is the opt-in strict evaluator for the 15-category
// synthetic privacy corpus. Run with:
//
//	WINGSH_PRIVACY_CORPUS=1 go test -v -run TestPrivacyCorpusEval ./internal/redact
//
// Optional environment variables:
//   - WINGSH_GUARD_MODEL=<dir>             enable rules+model cases using local model
//   - WINGSH_PRIVACY_CORPUS_REPORT=<path>  write detailed JSON scorecard report
func TestPrivacyCorpusEval(t *testing.T) {
	if os.Getenv("WINGSH_PRIVACY_CORPUS") != "1" {
		t.Skip("set WINGSH_PRIVACY_CORPUS=1 to evaluate the 15-category privacy corpus")
	}

	manifest := loadPrivacyCorpus(t)
	var detector redact.Detector
	if dir := os.Getenv("WINGSH_GUARD_MODEL"); dir != "" {
		model, err := guardmodel.Open(dir, nativeTestCache(t), false)
		if err != nil {
			t.Fatalf("open local guard model: %v", err)
		}
		defer model.Close()
		detector = nativeDetector{model}
		t.Logf("backend=%s threshold=%.2f", model.Backend().Name, redact.DefaultModelScore)
	}
	var filterDuration time.Duration
	var filtered, aliasSamples, restoredSamples, contextChecks, contextKept, sourceBytes, protectedBytes int
	aliasRe := regexp.MustCompile(`sx-(?:ip4p|ip4u|ip6p|ip6u|host|sec|meta|email|phone|id|card|person|addr|date|acct|url|term)-[a-z2-7]{12}`)

	type catStats struct {
		total, passed, skipped, leaks, falsePositives, otherErrs int
	}
	statsByCat := make(map[string]*catStats, len(manifest.Categories))
	for _, cat := range manifest.Categories {
		statsByCat[cat.ID] = &catStats{}
	}
	var results []corpusEvalResult

	record := func(res corpusEvalResult) {
		results = append(results, res)
		st := statsByCat[res.Category]
		if st == nil {
			st = &catStats{}
			statsByCat[res.Category] = st
		}
		st.total++
		switch res.Status {
		case "pass":
			st.passed++
		case "skip":
			st.skipped++
		default:
			st.leaks += len(res.Leaks)
			st.falsePositives += len(res.FalsePositives)
			st.otherErrs += len(res.OtherErrors)
		}
	}

	defer func() {
		var sb strings.Builder
		sb.WriteString("\n=== WingSH 15-Category Privacy Corpus Scorecard ===\n")
		sb.WriteString(fmt.Sprintf("%-28s | %7s | %4s | %5s | %6s | %5s\n", "Category", "Pass", "Skip", "Leaks", "FP", "Other"))
		sb.WriteString(strings.Repeat("-", 72) + "\n")
		var sumTotal, sumPass, sumSkip, sumLeaks, sumFP, sumOther int
		for _, cat := range manifest.Categories {
			st := statsByCat[cat.ID]
			sumTotal += st.total
			sumPass += st.passed
			sumSkip += st.skipped
			sumLeaks += st.leaks
			sumFP += st.falsePositives
			sumOther += st.otherErrs
			sb.WriteString(fmt.Sprintf("%-28s | %3d/%-3d | %4d | %5d | %6d | %5d\n",
				cat.ID, st.passed, st.total-st.skipped, st.skipped, st.leaks, st.falsePositives, st.otherErrs))
		}
		sb.WriteString(strings.Repeat("-", 72) + "\n")
		sb.WriteString(fmt.Sprintf("%-28s | %3d/%-3d | %4d | %5d | %6d | %5d\n",
			"TOTAL", sumPass, sumTotal-sumSkip, sumSkip, sumLeaks, sumFP, sumOther))
		t.Log(sb.String())
		t.Logf("filter samples=%d total=%s source_bytes=%d projected_bytes=%d alias_roundtrips=%d/%d preserved_ranges=%d/%d", filtered, filterDuration, sourceBytes, protectedBytes, restoredSamples, aliasSamples, contextKept, contextChecks)

		if path := os.Getenv("WINGSH_PRIVACY_CORPUS_REPORT"); path != "" {
			sort.Slice(results, func(i, j int) bool {
				if results[i].CaseID != results[j].CaseID {
					return results[i].CaseID < results[j].CaseID
				}
				return results[i].Mode < results[j].Mode
			})
			payload, err := json.MarshalIndent(results, "", "  ")
			if err == nil {
				err = os.WriteFile(path, append(payload, '\n'), 0600)
			}
			if err != nil {
				t.Errorf("write corpus report: %v", err)
			}
		}
	}()

	for _, sample := range manifest.Cases {
		for _, mode := range sample.Modes {
			t.Run(sample.ID+"/"+mode, func(t *testing.T) {
				if mode == "rules+model" && detector == nil {
					record(corpusEvalResult{CaseID: sample.ID, Category: sample.Category, Mode: mode, Status: "skip"})
					t.Skip("WINGSH_GUARD_MODEL not set; skipping rules+model case")
				}
				started := time.Now()
				res := corpusEvalResult{
					CaseID:   sample.ID,
					Category: sample.Category,
					Mode:     mode,
					Status:   "pass",
				}
				defer func() {
					if t.Failed() && res.Status == "pass" {
						res.Status = "fail"
						res.OtherErrors = append(res.OtherErrors, "channel or source-range assertion failed; see test log")
					}
					res.DurationMS = time.Since(started).Milliseconds()
					record(res)
				}()
				addLeak := func(item string) {
					res.Status = "fail"
					res.Leaks = append(res.Leaks, item)
					t.Errorf("[LEAK] sensitive value visible in output: %q", item)
				}
				addFP := func(item string) {
					res.Status = "fail"
					res.FalsePositives = append(res.FalsePositives, item)
					t.Errorf("[FALSE_POSITIVE] ordinary value masked or altered: %q", item)
				}
				addErr := func(msg string) {
					res.Status = "fail"
					res.OtherErrors = append(res.OtherErrors, msg)
					t.Errorf("[ERROR] %s", msg)
				}

				mapper := &redact.Mapper{}
				engine := buildCorpusEngine(sample, mode, mapper, detector)
				ctx := context.Background()

				filterStart := time.Now()
				out, err := engine.Filter(ctx, sample.Text)
				filterDuration += time.Since(filterStart)
				filtered++
				sourceBytes += len(sample.Text)
				protectedBytes += len(out)
				res.Output = out
				if err != nil {
					addErr("Filter error: " + err.Error())
					return
				}

				plain := redact.StripANSI(sample.Text)
				spans := corpusCoveredRanges(t, plain, out, mapper)
				for _, secret := range corpusLeaks(sample, spans) {
					addLeak(secret)
				}
				for _, ordinary := range corpusFalsePositives(sample, plain, spans) {
					addFP(ordinary)
				}
				for _, value := range sample.MustPreserve {
					contextChecks++
					if strings.Contains(out, value) {
						contextKept++
					} else {
						addErr("expected diagnostic context was not retained")
					}
				}

				// Round-trip restore must recover exact ANSI-stripped bytes.
				wantPlain := redact.StripANSI(sample.Text)
				hasAlias := aliasRe.MatchString(out)
				if hasAlias {
					aliasSamples++
				}
				restored, _, err := mapper.Restore(out, "fixture", 4<<20)
				if err != nil {
					addErr("Restore failed: " + err.Error())
				} else if restored != wantPlain {
					addErr("Restore mismatch")
				} else if hasAlias {
					restoredSamples++
				}

				// Idempotency: re-filtering already-redacted text must be a no-op.
				second, err := engine.Filter(ctx, out)
				if err != nil {
					addErr("second Filter error: " + err.Error())
				} else if second != out {
					addErr(fmt.Sprintf("Filter is not idempotent: first=%q second=%q", out, second))
				}

				if !sample.TestStreamingAndChannels {
					return
				}

				// Verify cross-chunk streaming, FilterFile, and FilterScreen share
				// consistent protection and aliases over the same mapper.
				baseAliases := aliasRe.FindAllString(out, -1)

				// 1. Stream with adversarial mid-token / mid-ANSI splits.
				streamEngine := buildCorpusEngine(sample, mode, mapper, detector)
				stream := redact.NewStream(streamEngine)
				chunks := splitIntoAdversarialChunks(sample.Text)
				events := make([]protocol.OutputEvent, 0, len(chunks))
				for i, chunk := range chunks {
					events = append(events, protocol.OutputEvent{
						Seq:    uint64(i + 1),
						Stream: "stdout",
						Text:   chunk,
					})
				}
				if err := stream.Append(events, 1, true); err != nil {
					addErr("Stream.Append error: " + err.Error())
				} else {
					var streamOut strings.Builder
					var after uint64
					for {
						page, err := stream.Page(after, 1)
						if err != nil {
							addErr("Stream.Page error: " + err.Error())
							streamOut.Reset()
							break
						}
						for _, ev := range page.Events {
							streamOut.WriteString(ev.Text)
						}
						if !page.HasMore || page.NextAfter == after {
							break
						}
						after = page.NextAfter
					}
					if streamOut.Len() == 0 && wantPlain != "" {
						addErr("Stream returned empty output")
					} else {
						sText := streamOut.String()
						streamSpans := corpusCoveredRanges(t, wantPlain, sText, mapper)
						for _, secret := range corpusLeaks(sample, streamSpans) {
							addErr("Stream leaked: " + secret)
						}
						for _, ordinary := range corpusFalsePositives(sample, wantPlain, streamSpans) {
							addErr("Stream false positive: " + ordinary)
						}
						if sRestored, _, rErr := mapper.Restore(sText, "fixture", 4<<20); rErr != nil || sRestored != wantPlain {
							addErr(fmt.Sprintf("Stream restore mismatch: err=%v", rErr))
						}
						for _, al := range baseAliases {
							if !strings.Contains(sText, al) {
								addErr("Stream did not reuse alias " + al)
							}
						}
					}
				}

				// 2. FilterFile on the same raw input.
				fileEngine := buildCorpusEngine(sample, mode, mapper, detector)
				fileOut, err := fileEngine.FilterFile(ctx, sample.Text)
				if err != nil {
					addErr("FilterFile error: " + err.Error())
				} else {
					filePlain := redact.StripANSI(fileOut)
					fileSpans := corpusCoveredRanges(t, sample.Text, fileOut, mapper)
					for _, secret := range corpusLeaksSource(sample, sample.Text, fileSpans) {
						addErr("FilterFile leaked: " + secret)
					}
					for _, ordinary := range corpusFalsePositives(sample, sample.Text, fileSpans) {
						addErr("FilterFile false positive: " + ordinary)
					}
					for _, al := range baseAliases {
						if !strings.Contains(filePlain, al) {
							// File protection retains literal terminal controls. An
							// alias including those bytes cannot equal a plain alias.
							plainValue, _, _ := mapper.Restore(al, "fixture", 4<<20)
							controlValue := strings.ContainsAny(plainValue, "\r\n")
							for _, fileAlias := range aliasRe.FindAllString(fileOut, -1) {
								value, _, err := mapper.Restore(fileAlias, "fixture", 4<<20)
								controlValue = controlValue || err == nil && value != plainValue && redact.StripANSI(value) == plainValue
							}
							if !controlValue {
								addErr("FilterFile did not reuse alias " + al)
							}
						}
					}
					if restored, _, err := mapper.Restore(fileOut, "fixture", 4<<20); err != nil || restored != sample.Text {
						addErr("FilterFile did not restore original control bytes")
					}
				}

				// 3. FilterScreen via VT emulator.
				vt, vtErr := terminal.New(200, 40)
				if vtErr != nil {
					addErr("terminal.New error: " + vtErr.Error())
				} else {
					defer vt.Close()
					if err := vt.Append([]byte(strings.ReplaceAll(sample.Text, "\n", "\r\n"))); err != nil {
						addErr("vt.Append error: " + err.Error())
					} else {
						screenEngine := buildCorpusEngine(sample, mode, mapper, detector)
						originalScreen := vt.Snapshot()
						screen, err := screenEngine.FilterScreen(ctx, originalScreen)
						if err != nil {
							addErr("FilterScreen error: " + err.Error())
						} else {
							scrText := corpusScreenProjection(t, originalScreen, screen.Lines, mapper)
							originalText := corpusScreenText(originalScreen, originalScreen.Lines)
							visibleSample := sample
							visibleSample.MustPreserve = append([]string(nil), sample.MustPreserve...)
							for i, value := range visibleSample.MustPreserve {
								// VT consumes a BOM and expands these line-leading tabs;
								// file/stream assertions above retain the source bytes.
								value = strings.ReplaceAll(value, "\ufeff", "")
								visibleSample.MustPreserve[i] = strings.ReplaceAll(value, "\t", "        ")
							}
							assertCorpusOutput(t, visibleSample, originalText, scrText, mapper)
							for _, al := range baseAliases {
								if !strings.Contains(scrText, al) {
									addErr("FilterScreen did not reuse alias " + al)
								}
							}
						}
					}
				}
			})
		}
	}

	// Category 15 programmatic guard cases (stateful / restore security).
	t.Run("C15-02/historical-readjudication", func(t *testing.T) {
		started := time.Now()
		res := corpusEvalResult{
			CaseID:   "C15-02",
			Category: "15_priority_restore_guards",
			Mode:     "rules",
			Status:   "pass",
		}
		defer func() {
			res.DurationMS = time.Since(started).Milliseconds()
			record(res)
		}()

		m := &redact.Mapper{}
		oldGitHub := m.Alias("DOMAIN", "github.com")
		oldSpring := m.Alias("DOMAIN", "org.springframework.boot.loader.MainMethodRunner.run")
		m.CommitDetections(redact.RedactReport{
			Hits: []redact.Hit{
				{Alias: oldGitHub, Category: "network", Engine: "rule", Count: 1, Promote: true},
				{Alias: oldSpring, Category: "network", Engine: "rule", Count: 1, Promote: true},
			},
		})

		cfg := redact.DefaultConfig()
		cfg.Mode = "rules"
		engine := redact.New(cfg, m)
		engine.HostID = "fixture"

		input := "repo=https://github.com/org/app\n\tat org.springframework.boot.loader.MainMethodRunner.run(MainMethodRunner.java:49)\n"
		out, err := engine.Filter(context.Background(), input)
		if err != nil {
			res.Status = "fail"
			res.OtherErrors = append(res.OtherErrors, err.Error())
			t.Fatalf("Filter error: %v", err)
		}
		for _, want := range []string{"https://github.com/org/app", "org.springframework.boot.loader.MainMethodRunner.run(MainMethodRunner.java:49)"} {
			if !strings.Contains(out, want) {
				res.Status = "fail"
				res.FalsePositives = append(res.FalsePositives, want)
				t.Errorf("historical alias re-masked ordinary literal %q => %q", want, out)
			}
		}
		restored, count, err := m.Restore(oldGitHub+" "+oldSpring, "fixture", 4096)
		if err != nil || count != 2 || restored != "github.com org.springframework.boot.loader.MainMethodRunner.run" {
			res.Status = "fail"
			res.OtherErrors = append(res.OtherErrors, fmt.Sprintf("old alias restore failed: got=%q count=%d err=%v", restored, count, err))
			t.Errorf("old alias restore failed: got=%q count=%d err=%v", restored, count, err)
		}
	})

	t.Run("C15-03/restore-safety-guards", func(t *testing.T) {
		started := time.Now()
		res := corpusEvalResult{
			CaseID:   "C15-03",
			Category: "15_priority_restore_guards",
			Mode:     "rules",
			Status:   "pass",
		}
		defer func() {
			res.DurationMS = time.Since(started).Milliseconds()
			record(res)
		}()

		cfg := redact.DefaultConfig()
		cfg.Mode = "rules"
		m := &redact.Mapper{}
		hostA := redact.New(cfg, m)
		hostA.HostID = "host-a"

		// 1. Shell-unsafe secret value must be rejected in shell restore, allowed in data restore.
		maskedUnsafe := hostA.Text(`PASSWORD="$(whoami);id"`)
		unsafeAlias := aliasRe.FindString(maskedUnsafe)
		if unsafeAlias == "" {
			res.Status = "fail"
			res.Leaks = append(res.Leaks, `$(whoami);id`)
			t.Fatalf("unsafe secret was not masked: %q", maskedUnsafe)
		}
		if outcome, err := m.RestoreWithReport("echo "+unsafeAlias, "host-a", 4096, cfg, true); err == nil || outcome.DenyReason != redact.DenyUnsafeShell {
			res.Status = "fail"
			res.OtherErrors = append(res.OtherErrors, fmt.Sprintf("unsafe shell restore not blocked: reason=%q err=%v", outcome.DenyReason, err))
			t.Errorf("unsafe shell restore not blocked: reason=%q err=%v", outcome.DenyReason, err)
		}
		if outcome, err := m.RestoreWithReport(unsafeAlias, "host-a", 4096, cfg, false); err != nil || outcome.Text != `$(whoami);id` {
			res.Status = "fail"
			res.OtherErrors = append(res.OtherErrors, fmt.Sprintf("data restore failed for shell-unsafe secret: got=%q err=%v", outcome.Text, err))
			t.Errorf("data restore failed for shell-unsafe secret: got=%q err=%v", outcome.Text, err)
		}

		// 2. Cross-host secret alias reuse must be blocked.
		maskedSafe := hostA.Text("TOKEN=FixtureCrossHostSecret88")
		safeAlias := aliasRe.FindString(maskedSafe)
		if safeAlias == "" {
			res.Status = "fail"
			res.Leaks = append(res.Leaks, "FixtureCrossHostSecret88")
			t.Fatalf("cross-host secret was not masked: %q", maskedSafe)
		}
		if outcome, err := m.RestoreWithReport("echo "+safeAlias, "host-b", 4096, cfg, true); err == nil || outcome.DenyReason != redact.DenyCrossHost {
			res.Status = "fail"
			res.OtherErrors = append(res.OtherErrors, fmt.Sprintf("cross-host secret restore not blocked: reason=%q err=%v", outcome.DenyReason, err))
			t.Errorf("cross-host secret restore not blocked: reason=%q err=%v", outcome.DenyReason, err)
		}

		// 3. Disabling the matching category blocks restoring aliases of that category.
		disabledCfg := cfg
		disabledCfg.Secrets = false
		if outcome, err := m.RestoreWithReport(safeAlias, "host-a", 4096, disabledCfg, false); err == nil || outcome.DenyReason != redact.DenyCategory {
			res.Status = "fail"
			res.OtherErrors = append(res.OtherErrors, fmt.Sprintf("disabled-category restore not blocked: reason=%q err=%v", outcome.DenyReason, err))
			t.Errorf("disabled-category restore not blocked: reason=%q err=%v", outcome.DenyReason, err)
		}
	})
}

func applyModelOnlySpans(plain string, spans []redact.Span, threshold float32) (string, []redact.Span) {
	var kept []redact.Span
	for _, sp := range spans {
		if sp.Score < threshold || sp.Start < 0 || sp.End <= sp.Start || sp.End > len(plain) {
			continue
		}
		kept = append(kept, sp)
	}
	sort.Slice(kept, func(i, j int) bool {
		if kept[i].Start != kept[j].Start {
			return kept[i].Start < kept[j].Start
		}
		return kept[i].End > kept[j].End
	})
	var merged []redact.Span
	for _, sp := range kept {
		if len(merged) == 0 || sp.Start >= merged[len(merged)-1].End {
			merged = append(merged, sp)
		} else if sp.End > merged[len(merged)-1].End {
			merged[len(merged)-1].End = sp.End
		}
	}
	var out strings.Builder
	pos := 0
	for _, sp := range merged {
		out.WriteString(plain[pos:sp.Start])
		out.WriteString("<MODEL:" + sp.Kind + ">")
		pos = sp.End
	}
	out.WriteString(plain[pos:])
	return out.String(), kept
}

var corpusAliasPattern = regexp.MustCompile(`sx-(?:ip4p|ip4u|ip6p|ip6u|host|sec|meta|email|phone|id|card|person|addr|date|acct|url|term)-[a-z2-7]{12}`)

// Recover covered source ranges from reversible output. Disappearance of an
// entire fixture string alone would incorrectly accept a partially masked key.
func corpusCoveredRanges(t *testing.T, plain, safe string, mapper *redact.Mapper) []redact.Span {
	t.Helper()
	var spans []redact.Span
	pos, source := 0, 0
	for _, at := range corpusAliasPattern.FindAllStringIndex(safe, -1) {
		literal := safe[pos:at[0]]
		if !strings.HasPrefix(plain[source:], literal) {
			t.Fatal("corpus output changed unmasked source bytes")
		}
		source += len(literal)
		value, _, err := mapper.Restore(safe[at[0]:at[1]], "fixture", 4<<20)
		if err != nil || !strings.HasPrefix(plain[source:], value) {
			t.Fatal("corpus alias did not restore its source", err)
		}
		spans = append(spans, redact.Span{Start: source, End: source + len(value)})
		source += len(value)
		pos = at[1]
	}
	if safe[pos:] != plain[source:] {
		t.Fatal("corpus output changed trailing source bytes")
	}
	return spans
}

func corpusLeaks(sample privacyCorpusCase, spans []redact.Span) []string {
	return corpusLeaksSource(sample, redact.StripANSI(sample.Text), spans)
}

func corpusRequiredRanges(sample privacyCorpusCase, plain string) []redact.Span {
	goals := append([]corpusContextValue(nil), sample.MustRedactIn...)
	for _, value := range sample.MustRedact {
		goals = append(goals, corpusContextValue{Context: value, Value: value})
	}
	var spans []redact.Span
	for _, goal := range goals {
		for pos := 0; pos < len(plain); {
			at := strings.Index(plain[pos:], goal.Context)
			if at < 0 {
				break
			}
			start := pos + at + strings.Index(goal.Context, goal.Value)
			spans = append(spans, redact.Span{Start: start, End: start + len(goal.Value)})
			pos += at + len(goal.Context)
		}
	}
	return spans
}

func corpusFalsePositives(sample privacyCorpusCase, plain string, spans []redact.Span) []string {
	var changed []string
	for _, value := range sample.MustPreserve {
		bad := false
		for pos := 0; pos < len(plain); {
			at := strings.Index(plain[pos:], value)
			if at < 0 {
				break
			}
			a, b := pos+at, pos+at+len(value)
			for _, span := range spans {
				bad = bad || span.Start < b && span.End > a
			}
			pos = b
		}
		if bad {
			changed = append(changed, value)
		}
	}
	return changed
}

func corpusLeaksSource(sample privacyCorpusCase, plain string, spans []redact.Span) []string {
	spans = append([]redact.Span(nil), spans...)
	sort.Slice(spans, func(i, j int) bool { return spans[i].Start < spans[j].Start })
	var leaks []string
	goals := append([]corpusContextValue(nil), sample.MustRedactIn...)
	for _, secret := range sample.MustRedact {
		goals = append(goals, corpusContextValue{Context: secret, Value: secret})
	}
	for _, goal := range goals {
		leaked := false
		for pos := 0; pos < len(plain); {
			at := strings.Index(plain[pos:], goal.Context)
			if at < 0 {
				break
			}
			start := pos + at + strings.Index(goal.Context, goal.Value)
			end := start + len(goal.Value)
			covered := start
			for _, span := range spans {
				if span.End <= covered {
					continue
				}
				if span.Start > covered || covered >= end {
					break
				}
				covered = span.End
			}
			leaked = leaked || covered < end
			pos += at + len(goal.Context)
		}
		if leaked {
			leaks = append(leaks, goal.Context)
		}
	}
	return leaks
}

func TestPrivacyCorpusRejectsPartialMask(t *testing.T) {
	sample := privacyCorpusCase{Text: "fixture password", MustRedact: []string{"fixture password"}}
	if len(corpusLeaks(sample, []redact.Span{{Start: 0, End: 7}})) != 1 {
		t.Fatal("partially covered credential passed corpus scoring")
	}
	if len(corpusLeaks(sample, []redact.Span{{Start: 0, End: 8}, {Start: 8, End: len(sample.Text)}})) != 0 {
		t.Fatal("fully covered credential failed corpus scoring")
	}
}

func TestPrivacyCorpusScoresEveryOccurrence(t *testing.T) {
	plain := "status:200 secret status:200 secret"
	sample := privacyCorpusCase{Text: plain, MustPreserve: []string{"status:200"}, MustRedact: []string{"secret"}}
	first := strings.Index(plain, "secret")
	if len(corpusLeaks(sample, []redact.Span{{Start: first, End: first + len("secret")}})) != 1 {
		t.Fatal("second unprotected occurrence passed corpus scoring")
	}
	last := strings.LastIndex(plain, "status:200")
	if len(corpusFalsePositives(sample, plain, []redact.Span{{Start: last, End: last + 1}})) != 1 {
		t.Fatal("one surviving occurrence concealed another occurrence's false positive")
	}
	if len(corpusFalsePositives(sample, plain, []redact.Span{{Start: first, End: first + len("secret")}})) != 0 {
		t.Fatal("unmodified operational text counted as a false positive")
	}
}

// TestPrivacyCorpusCompare benchmarks all corpus cases side-by-side across:
//   - rules:       WingSH rule engine only
//   - model-only:  Raw local guard model detections (score >= DefaultModelScore), no rules
//   - rules+model: WingSH production hybrid pipeline
//
// Run with:
//
//	WINGSH_PRIVACY_CORPUS_COMPARE=1 WINGSH_GUARD_MODEL=<dir> go test -v -run TestPrivacyCorpusCompare ./internal/redact
func TestPrivacyCorpusCompare(t *testing.T) {
	if os.Getenv("WINGSH_PRIVACY_CORPUS_COMPARE") != "1" {
		t.Skip("set WINGSH_PRIVACY_CORPUS_COMPARE=1 to compare rules vs model-only vs rules+model")
	}
	dir := os.Getenv("WINGSH_GUARD_MODEL")
	if dir == "" {
		t.Skip("set WINGSH_GUARD_MODEL=<dir> to run model comparison")
	}
	model, err := guardmodel.Open(dir, nativeTestCache(t), false)
	if err != nil {
		t.Fatalf("open local guard model: %v", err)
	}
	defer model.Close()
	detector := nativeDetector{model}

	manifest := loadPrivacyCorpus(t)

	type modeStat struct {
		pass, total, leaks, fp                  int
		sensitive, protected, ordinary, altered int
		dur                                     time.Duration
	}
	catStats := map[string]map[string]*modeStat{}
	totals := map[string]*modeStat{
		"rules":       {},
		"model-only":  {},
		"rules+model": {},
	}
	for _, cat := range manifest.Categories {
		catStats[cat.ID] = map[string]*modeStat{
			"rules":       {},
			"model-only":  {},
			"rules+model": {},
		}
	}

	evalOut := func(sample privacyCorpusCase, out string, spans []redact.Span) (leaks []string, fps []string) {
		leaks = corpusLeaks(sample, spans)
		fps = corpusFalsePositives(sample, redact.StripANSI(sample.Text), spans)
		return leaks, fps
	}

	record := func(sample privacyCorpusCase, mode string, spans []redact.Span, leaks, fps []string, d time.Duration) {
		for _, st := range []*modeStat{catStats[sample.Category][mode], totals[mode]} {
			metrics := corpusRangeMetrics(sample, spans)
			st.sensitive += metrics[0]
			st.protected += metrics[1]
			st.ordinary += metrics[2]
			st.altered += metrics[3]
			st.total++
			st.leaks += len(leaks)
			st.fp += len(fps)
			st.dur += d
			if len(leaks) == 0 && len(fps) == 0 {
				st.pass++
			}
		}
	}

	ctx := context.Background()
	for _, sample := range manifest.Cases {
		// 1. rules
		t0 := time.Now()
		rEngine := buildCorpusEngine(sample, "rules", &redact.Mapper{}, nil)
		rOut, err := rEngine.Filter(ctx, sample.Text)
		if err != nil {
			t.Fatalf("%s rules error: %v", sample.ID, err)
		}
		rDur := time.Since(t0)
		rLeaks, rFPs := evalOut(sample, rOut, corpusCoveredRanges(t, redact.StripANSI(sample.Text), rOut, rEngine.Map))
		record(sample, "rules", corpusCoveredRanges(t, redact.StripANSI(sample.Text), rOut, rEngine.Map), rLeaks, rFPs, rDur)

		// 2. model-only (raw local model spans at default threshold, no rules)
		t1 := time.Now()
		plain := redact.StripANSI(sample.Text)
		rawSpans, err := detector.Detect(ctx, plain)
		if err != nil {
			t.Fatalf("%s model-only error: %v", sample.ID, err)
		}
		mOut, keptSpans := applyModelOnlySpans(plain, rawSpans, redact.DefaultModelScore)
		mDur := time.Since(t1)
		mLeaks, mFPs := evalOut(sample, mOut, keptSpans)
		record(sample, "model-only", keptSpans, mLeaks, mFPs, mDur)

		// 3. rules+model (WingSH hybrid)
		t2 := time.Now()
		hEngine := buildCorpusEngine(sample, "rules+model", &redact.Mapper{}, detector)
		hOut, err := hEngine.Filter(ctx, sample.Text)
		if err != nil {
			t.Fatalf("%s rules+model error: %v", sample.ID, err)
		}
		hDur := time.Since(t2)
		hLeaks, hFPs := evalOut(sample, hOut, corpusCoveredRanges(t, plain, hOut, hEngine.Map))
		record(sample, "rules+model", corpusCoveredRanges(t, plain, hOut, hEngine.Map), hLeaks, hFPs, hDur)

		// Log per-case deltas so every leak/FP difference is inspectable.
		var modelHits []string
		for _, sp := range keptSpans {
			val := plain[sp.Start:sp.End]
			if len(val) > 36 {
				val = val[:33] + "..."
			}
			modelHits = append(modelHits, fmt.Sprintf("%s(%.2f)=%q", sp.Kind, sp.Score, val))
		}
		t.Logf("%-6s | rules[L=%d,FP=%d] | model[L=%d,FP=%d] | hybrid[L=%d,FP=%d]\n  rules_leaks=%v rules_fp=%v\n  model_leaks=%v model_fp=%v\n  hybrid_leaks=%v hybrid_fp=%v\n  model_spans=[%s]",
			sample.ID, len(rLeaks), len(rFPs), len(mLeaks), len(mFPs), len(hLeaks), len(hFPs),
			rLeaks, rFPs, mLeaks, mFPs, hLeaks, hFPs, strings.Join(modelHits, ", "))
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("\n=== WingSH 15-Category Comparison (Backend: %s, Threshold: %.2f) ===\n", model.Backend().Name, redact.DefaultModelScore))
	sb.WriteString(fmt.Sprintf("%-26s | %-15s | %-15s | %-15s\n", "Category", "Rules Only", "Model Only", "Rules+Model"))
	sb.WriteString(fmt.Sprintf("%-26s | %-15s | %-15s | %-15s\n", "", "Pass (L/FP)", "Pass (L/FP)", "Pass (L/FP)"))
	sb.WriteString(strings.Repeat("-", 82) + "\n")
	fmtCell := func(st *modeStat) string {
		return fmt.Sprintf("%2d/%-2d (%2d/%-2d)", st.pass, st.total, st.leaks, st.fp)
	}
	for _, cat := range manifest.Categories {
		cs := catStats[cat.ID]
		sb.WriteString(fmt.Sprintf("%-26s | %-15s | %-15s | %-15s\n",
			cat.ID, fmtCell(cs["rules"]), fmtCell(cs["model-only"]), fmtCell(cs["rules+model"])))
	}
	sb.WriteString(strings.Repeat("-", 82) + "\n")
	sb.WriteString(fmt.Sprintf("%-26s | %-15s | %-15s | %-15s\n",
		fmt.Sprintf("TOTAL (%d cases)", len(manifest.Cases)), fmtCell(totals["rules"]), fmtCell(totals["model-only"]), fmtCell(totals["rules+model"])))
	sb.WriteString(fmt.Sprintf("%-26s | %-15s | %-15s | %-15s\n",
		"TOTAL TIME", totals["rules"].dur.Round(time.Millisecond), totals["model-only"].dur.Round(time.Millisecond), totals["rules+model"].dur.Round(time.Millisecond)))
	for _, mode := range []string{"rules", "model-only", "rules+model"} {
		st := totals[mode]
		sb.WriteString(fmt.Sprintf("LABEL_RANGES mode=%s sensitive_fully_protected=%d/%d ordinary_ranges_altered=%d/%d\n", mode, st.protected, st.sensitive, st.altered, st.ordinary))
	}
	sb.WriteString("Ranges from related synthetic fixtures are not independent statistical trials; these ratios do not estimate production accuracy.\n")
	t.Log(sb.String())
}

// Score every labelled occurrence, including duplicates. Full protection is
// required for sensitive ranges; any overlap counts as ordinary-range damage.
func corpusRangeMetrics(sample privacyCorpusCase, spans []redact.Span) [4]int {
	plain := redact.StripANSI(sample.Text)
	var metrics [4]int
	for _, goal := range corpusRequiredRanges(sample, plain) {
		metrics[0]++
		candidate := privacyCorpusCase{MustRedact: []string{plain[goal.Start:goal.End]}}
		shifted := make([]redact.Span, 0, len(spans))
		for _, sp := range spans {
			if sp.Start < goal.End && sp.End > goal.Start {
				sp.Start = max(sp.Start, goal.Start) - goal.Start
				sp.End = min(sp.End, goal.End) - goal.Start
				shifted = append(shifted, sp)
			}
		}
		if len(corpusLeaksSource(candidate, plain[goal.Start:goal.End], shifted)) == 0 {
			metrics[1]++
		}
	}
	for _, value := range sample.MustPreserve {
		for pos := 0; pos < len(plain); {
			at := strings.Index(plain[pos:], value)
			if at < 0 {
				break
			}
			a, b := pos+at, pos+at+len(value)
			metrics[2]++
			for _, sp := range spans {
				if sp.Start < b && sp.End > a {
					metrics[3]++
					break
				}
			}
			pos = b
		}
	}
	return metrics
}
