package redact_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode"

	"wingsh/internal/guardmodel"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/terminal"
)

// This opt-in evaluator keeps failing golden cases visible without changing
// their expectations. It exercises isolated engines, streams and real VT
// snapshots; it does not claim to cover CLI transport or live PTY sessions.
func TestConversionReadCorpus(t *testing.T) { runConversionReadCorpus(t, false) }

// Keep the original, unconfigured scorecard independent. These controls
// exercise explicit policy for inputs without a private suffix or a label.
func TestConversionConfiguredReadCorpus(t *testing.T) { runConversionReadCorpus(t, true) }

func runConversionReadCorpus(t *testing.T, configured bool) {
	if os.Getenv("WINGSH_CONVERSION_CORPUS") != "1" {
		t.Skip("set WINGSH_CONVERSION_CORPUS=1 to evaluate the synthetic golden corpus")
	}
	var manifest struct {
		Cases []struct {
			ID      string   `json:"id"`
			Modes   []string `json:"modes"`
			Fixture *struct {
				Text         string   `json:"text"`
				MustPreserve []string `json:"must_preserve"`
				Sensitive    []struct {
					Value       string `json:"value"`
					Occurrences []struct {
						Start int `json:"start_byte"`
						End   int `json:"end_byte"`
					} `json:"occurrences"`
				} `json:"sensitive"`
			} `json:"fixture"`
		} `json:"cases"`
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "privacy-conversion", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(redact.ExpandCredentialFixtures(data), &manifest); err != nil {
		t.Fatal(err)
	}
	var detector redact.Detector
	backend := "not-loaded"
	if dir := os.Getenv("WINGSH_GUARD_MODEL"); dir != "" {
		model, err := guardmodel.Open(dir, nativeTestCache(t), false)
		if err != nil {
			t.Fatal(err)
		}
		defer model.Close()
		detector = nativeDetector{model}
		backend = model.Backend().Name
	}
	type result struct {
		CaseID     string   `json:"case_id"`
		Variant    string   `json:"variant"`
		Status     string   `json:"status"`
		Backend    string   `json:"actual_backend"`
		Output     string   `json:"stdout"`
		Failures   []string `json:"failures"`
		DurationMS int64    `json:"duration_ms"`
	}
	var results []result
	defer func() {
		if path := os.Getenv("WINGSH_CONVERSION_REPORT"); path != "" && !configured {
			data, err := json.MarshalIndent(results, "", "  ")
			if err == nil {
				err = os.WriteFile(path, append(data, '\n'), 0600)
			}
			if err != nil {
				t.Error(err)
			}
		}
	}()
	aliases := regexp.MustCompile(`sx-(?:ip4p|ip4u|ip6p|ip6u|host|sec|meta|email|phone|id|card|person|addr|date|acct|url|term)-[a-z2-7]{12}`)
	compact := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, s)
	}
	for _, sample := range manifest.Cases {
		if configured && sample.ID != "R06" && sample.ID != "R12" && sample.ID != "R14" {
			continue
		}
		if sample.Fixture == nil {
			continue
		}
		for _, mode := range sample.Modes {
			for _, channel := range []string{"filter", "stream", "screen-40", "screen-100", "screen-160"} {
				t.Run(sample.ID+"/"+mode+"/"+channel, func(t *testing.T) {
					if mode == "rules+model" && detector == nil {
						t.Skip("local model not supplied")
					}
					started := time.Now()
					config := redact.DefaultConfig()
					config.Mode = mode
					if sample.ID == "R18" {
						config.CustomTerms = []string{"Project-Orchid-4827", "Orchid-4827"}
					}
					if configured && sample.ID == "R12" {
						config.CustomTerms = []string{"QWxhZGRpbjpvcGVuIHNlc2FtZTEyMzQ1Njc4OTA="}
					}
					engine := redact.New(config, nil)
					if configured && sample.ID != "R12" {
						engine = engine.WithNetworkTargets("db.conversion.invalid", "cache.conversion.invalid")
					}
					engine.HostID, engine.Detector = "fixture", detector
					r := result{CaseID: sample.ID, Variant: mode + "/" + channel, Status: "pass", Backend: "go-rules", Failures: []string{}}
					if mode == "rules+model" {
						r.Backend = backend
					}
					defer func() { r.DurationMS = time.Since(started).Milliseconds(); results = append(results, r) }()
					fail := func(message string) { r.Status = "fail"; r.Failures = append(r.Failures, message); t.Error(message) }
					var out string
					var err error
					if channel == "filter" {
						out, err = engine.Filter(context.Background(), sample.Fixture.Text)
					} else if channel == "stream" {
						stream := redact.NewStream(engine)
						err = stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: sample.Fixture.Text}}, 1, true)
						if err == nil {
							var page protocol.OutputPage
							page, err = stream.Page(0, 1)
							for _, event := range page.Events {
								out += event.Text
							}
						}
					} else {
						var cols int
						fmt.Sscanf(channel, "screen-%d", &cols)
						vt, vtErr := terminal.New(cols, 50)
						if vtErr != nil {
							t.Fatal(vtErr)
						}
						defer vt.Close()
						err = vt.Append([]byte(strings.ReplaceAll(sample.Fixture.Text, "\n", "\r\n")))
						if err == nil {
							var screen protocol.TerminalScreen
							raw := vt.Snapshot()
							if compact(strings.Join(raw.Lines, "\n")) != compact(sample.Fixture.Text) {
								fail("VT snapshot changed fixture bytes before redaction: " + compact(strings.Join(raw.Lines, "\n")))
							}
							screen, err = engine.FilterScreen(context.Background(), raw)
							out = strings.Join(screen.Lines, "\n")
						}
					}
					r.Output = out
					if err != nil {
						fail("projection error: " + err.Error())
						return
					}
					// Reconstruct only inside this trusted synthetic evaluator. Every
					// non-whitespace golden byte must have come from a masked span.
					var restored strings.Builder
					var covered []bool
					appendPart := func(value string, hidden bool) {
						value = compact(value)
						restored.WriteString(value)
						for range len(value) {
							covered = append(covered, hidden)
						}
					}
					pos := 0
					for _, at := range aliases.FindAllStringIndex(out, -1) {
						appendPart(out[pos:at[0]], false)
						value, _, restoreErr := engine.Map.Restore(out[at[0]:at[1]], "fixture", 4<<20)
						if restoreErr != nil {
							fail("synthetic alias reconstruction: " + restoreErr.Error())
							return
						}
						appendPart(value, true)
						pos = at[1]
					}
					appendPart(out[pos:], false)
					if restored.String() != compact(sample.Fixture.Text) {
						fail(fmt.Sprintf("projection altered non-whitespace bytes outside reversible aliases: got %q want %q", restored.String(), compact(sample.Fixture.Text)))
						return
					}
					for _, secret := range sample.Fixture.Sensitive {
						for _, at := range secret.Occurrences {
							start := len(compact(sample.Fixture.Text[:at.Start]))
							end := len(compact(sample.Fixture.Text[:at.End]))
							for i := start; i < end; i++ {
								if !covered[i] {
									fail("sensitive span partially or fully visible: " + secret.Value)
									break
								}
							}
						}
					}
					for _, ordinary := range sample.Fixture.MustPreserve {
						if !strings.Contains(compact(out), compact(ordinary)) {
							fail("ordinary value masked: " + ordinary)
						}
					}
					if sample.ID == "R02" && !json.Valid([]byte(strings.TrimSpace(out))) {
						fail("inner log JSON is no longer valid JSON")
					}
					if channel == "filter" {
						second, err := engine.Filter(context.Background(), out)
						if err != nil || second != out {
							fail("repeated projection changed aliases or text")
						}
					}
				})
			}
		}
	}
}
