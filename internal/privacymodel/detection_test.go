package privacymodel

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
)

func TestModelChunksCoverUTF8AndOverlap(t *testing.T) {
	text := strings.Repeat("这是一个虚构地址片段。 ordinary text\n", 1000)
	previous := 0
	for start := 0; start < len(text); {
		end := modelChunkEnd(text, start)
		if end-start > modelChunkBytes || end <= previous || !utf8.ValidString(text[start:end]) || start > previous {
			t.Fatalf("invalid chunk [%d,%d) previous=%d", start, end, previous)
		}
		previous = end
		if end == len(text) {
			break
		}
		start = end - modelOverlapBytes
		for !utf8.RuneStart(text[start]) {
			start++
		}
	}
	if previous != len(text) {
		t.Fatal("missing suffix")
	}
}

func countedWorker(t *testing.T, delay int) (*Manager, string) {
	t.Helper()
	counter := filepath.Join(t.TempDir(), "calls")
	config, err := json.Marshal(map[string]any{"inference_ms": delay, "value": "Evelyn Parker", "counter": counter})
	if err != nil {
		t.Fatal(err)
	}
	return workerFixture(t, string(config)), counter
}

func TestPieceCacheSharesConcurrentInferenceAndDoesNotPersistText(t *testing.T) {
	m, counter := countedWorker(t, 100)
	if err := m.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			spans, err := m.detectPiece(t.Context(), "My name is Evelyn Parker.")
			if err != nil || len(spans) != 1 {
				t.Errorf("shared inference: %v %v", spans, err)
			}
		}()
	}
	wg.Wait()
	for range 2 {
		if _, err := m.DetectPartial(t.Context(), "My name is Evelyn Parker."); err != nil {
			t.Fatal(err)
		}
	}
	b, err := os.ReadFile(counter)
	if err != nil || string(b) != "detect\n" {
		t.Fatalf("cache missed/coalescing failed: %q %v", b, err)
	}
	// Cache hits still fail closed if the worker dies.
	m.processMu.Lock()
	p := m.worker
	m.processMu.Unlock()
	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-p.done
	if _, err := m.DetectPartial(t.Context(), "My name is Evelyn Parker."); err == nil {
		t.Fatal("cache hid broken worker")
	}
}

func TestModelBudgetReturnsCompletedSpansAndRulesProtectRemainder(t *testing.T) {
	m, _ := countedWorker(t, 100)
	m.inferenceBudget = 160 * time.Millisecond
	if err := m.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	text := "My name is Evelyn Parker.\n" + strings.Repeat("normal output ", 600) + " PASSWORD=synthetic-fixture\n"
	cfg := redact.DefaultConfig()
	cfg.Mode = "rules+model"
	e := redact.New(cfg, nil)
	e.Detector = m
	out, report, err := e.FilterWithReport(context.Background(), text)
	if err != nil || !report.ModelPartial || strings.Contains(out, "Evelyn Parker") || strings.Contains(out, "synthetic-fixture") || !strings.Contains(out, "normal output") {
		t.Fatalf("partial inference lost protection/coverage: partial=%v err=%v", report.ModelPartial, err)
	}
	// Completed pieces survive; a timeout is never cached as successful coverage.
	m.detectionMu.Lock()
	defer m.detectionMu.Unlock()
	complete := 0
	for _, entry := range m.detections {
		select {
		case <-entry.done:
			if entry.err == nil {
				complete++
			}
		default:
			if entry.bytes != 0 || len(entry.spans) != 0 {
				t.Fatal("unfinished work cached as complete")
			}
		}
	}
	if complete < 1 {
		t.Fatal("completed piece was not cached")
	}
}

func TestRepeatedModelEvidenceSpreadsOnlyAfterEngineAdjudication(t *testing.T) {
	m, _ := countedWorker(t, 0)
	text := strings.Repeat("My name is Evelyn Parker. normal output\n", 350)
	r, err := m.DetectPartial(t.Context(), text)
	if err != nil || r.Partial {
		t.Fatal(err, r.Partial)
	}
	if len(r.Spans) >= 350 {
		t.Fatal("manager unexpectedly expanded raw candidates")
	}
	cfg := redact.DefaultConfig()
	cfg.Mode = "rules+model"
	engine := redact.New(cfg, nil)
	engine.Detector = m
	safe, report, err := engine.FilterWithReport(t.Context(), text)
	if err != nil || strings.Contains(safe, "Evelyn Parker") || len(report.Hits) != 350 {
		t.Fatal("accepted repetitions not protected", len(report.Hits), err)
	}
	starts := map[int]bool{}
	for _, span := range redact.SpreadModelSpans(text, r.Spans) {
		if text[span.Start:span.End] == "Evelyn Parker" {
			starts[span.Start] = true
		}
	}
	if len(starts) != 350 {
		t.Fatalf("repeated model entity missed: %d", len(starts))
	}
}

// Opt-in native end-to-end check using the signed installed worker and pinned
// artifacts. No downloads, user settings, live terminals or production data.
func TestInstalledModelStrategy(t *testing.T) {
	dir, worker := os.Getenv("WINGSH_INSTALLED_MODEL"), os.Getenv("WINGSH_NATIVE_WORKER")
	if dir == "" || worker == "" {
		t.Skip("set installed model and native worker paths")
	}
	m, err := New(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.dir, m.workerPath = dir, worker
	f, err := os.Open(worker)
	if err != nil {
		t.Fatal(err)
	}
	m.workerHash, _, err = hashFile(f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	m.workerSource = worker
	m.workerPath = filepath.Join(t.TempDir(), m.workerHash, filepath.Base(worker))
	if err := m.prepareWorker(); err != nil {
		t.Fatal(err)
	}
	cfg := redact.DefaultConfig()
	cfg.Mode = "rules+model"
	e := redact.New(cfg, nil)
	e.HostID, e.Detector = "synthetic-native-test", m
	fixture := "application-miniapp.properties\nsecret: ${HX_MINIAPP_SECRET:}\nCustomer name: Evelyn Parker. Shipping address: 742 Cedar Avenue, Brookfield.\n联系人：李晓梅，地址：上海市浦东新区海桐路126号502室。\nlisten 127.0.0.1:8080 0.0.0.0:80\nTOKEN=fictional_native_A9x7\n"
	for _, sample := range []struct {
		name, text string
		fields     int
	}{
		{"fixture", fixture, 1},
		{"one-long-line", strings.Repeat("TOKEN=fictional_native_A9x7 ", 1600) + "\nLONG_DONE\n", 1600},
		{"many-lines", strings.Repeat("TOKEN=fictional_native_A9x7\n", 1600) + "MULTILINE_DONE\n", 1600},
	} {
		t.Run(sample.name, func(t *testing.T) {
			for repeat := 0; repeat < 2; repeat++ {
				start := time.Now()
				stream := redact.NewStream(e)
				// Exercise original SSH event boundaries and projection expansion.
				var events []protocol.OutputEvent
				for at := 0; at < len(sample.text); {
					end := min(at+2048, len(sample.text))
					for end < len(sample.text) && !utf8.RuneStart(sample.text[end]) {
						end--
					}
					events = append(events, protocol.OutputEvent{Seq: uint64(len(events) + 1), Stream: "stdout", Text: sample.text[at:end]})
					at = end
				}
				if err := stream.AppendContext(t.Context(), events, 1, true); err != nil {
					t.Fatal(err)
				}
				var out strings.Builder
				var after uint64
				for after < stream.Last {
					page, err := stream.Page(after, 1)
					if err != nil {
						t.Fatal(err)
					}
					if page.ModelPartial {
						t.Fatal("native fixture exhausted inference budget")
					}
					if page.NextAfter == after {
						previous := stream.Safe
						if err := stream.AppendContext(t.Context(), nil, 1, true); err != nil || stream.Safe <= previous {
							t.Fatal("no preparation progress", err)
						}
						continue
					}
					for _, ev := range page.Events {
						out.WriteString(ev.Text)
					}
					after = page.NextAfter
				}
				text := out.String()
				if strings.Contains(text, "fictional_native_A9x7") || strings.Count(text, "TOKEN=") != sample.fields {
					t.Fatal("secret leaked or fields lost", strings.Count(text, "TOKEN="))
				}
				if sample.name == "fixture" {
					for _, value := range []string{"Evelyn Parker", "742 Cedar", "李晓梅", "海桐路126号"} {
						if strings.Contains(text, value) {
							t.Fatal("native PII leak", value)
						}
					}
					for _, value := range []string{"application-miniapp.properties", "${HX_MINIAPP_SECRET:}", "127.0.0.1:8080", "0.0.0.0:80"} {
						if !strings.Contains(text, value) {
							t.Fatal("structure damaged", value)
						}
					}
				}
				t.Logf("repeat=%d elapsed=%s bytes=%d backend=%s", repeat, time.Since(start), len(text), m.Status().Backend)
			}
		})
	}
}
