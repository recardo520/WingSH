package redact_test

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/terminal"
)

// Reconstruct stdout and stderr independently: joining them before detection
// could turn an unrelated stderr line into the rest of a stdout credential.
func TestPrivacyInterleavedDeploymentStreams(t *testing.T) {
	detector := matrixDetector(t)
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		t.Run(mode, func(t *testing.T) {
			cfg := redact.DefaultConfig()
			cfg.Mode = mode
			e := redact.New(cfg, nil)
			e.HostID, e.Detector = "fixture", detector
			stream := redact.NewStream(e)
			events := []protocol.OutputEvent{
				{Seq: 1, Stream: "stdout", Text: "DEPLOY status:200\nPASSWORD=FixtureInter"},
				{Seq: 2, Stream: "stderr", Text: "at com.example.test.Service.local(Service.java:49)\nTOKEN=FixtureErr"},
				{Seq: 3, Stream: "stdout", Text: "leaveSecret91\nready port:8080\n"},
				{Seq: 4, Stream: "stderr", Text: "Secret92\nretry_count=3\n"},
			}
			sources := map[string]string{}
			for i, event := range events {
				sources[event.Stream] += event.Text
				if err := stream.Append([]protocol.OutputEvent{event}, 1, i == len(events)-1); err != nil {
					t.Fatal(err)
				}
				page, err := stream.Page(0, 1)
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range page.Events {
					if len(ev.Data) > 0 || strings.Contains(ev.Text, "FixtureInter") || strings.Contains(ev.Text, "leaveSecret91") || strings.Contains(ev.Text, "FixtureErr") || strings.Contains(ev.Text, "Secret92") {
						t.Fatalf("partial secret or raw bytes published: %+v", ev)
					}
				}
			}
			read := func() map[string]string {
				t.Helper()
				out := map[string]string{}
				var after uint64
				for {
					page, err := stream.Page(after, 1)
					if err != nil {
						t.Fatal(err)
					}
					for _, ev := range page.Events {
						out[ev.Stream] += ev.Text
					}
					if !page.HasMore {
						break
					}
					if page.NextAfter <= after {
						t.Fatal("cursor stalled")
					}
					after = page.NextAfter
				}
				return out
			}
			first := read()
			for channel, plain := range sources {
				sample := privacyCorpusCase{Text: plain}
				if channel == "stdout" {
					sample.MustRedact = []string{"FixtureInterleaveSecret91"}
					sample.MustPreserve = []string{"DEPLOY status:200", "ready port:8080"}
				} else {
					sample.MustRedact = []string{"FixtureErrSecret92"}
					sample.MustPreserve = []string{"at com.example.test.Service.local(Service.java:49)", "retry_count=3"}
				}
				assertCorpusOutput(t, sample, plain, first[channel], e.Map)
			}
			// Retransmitting an already accepted batch must neither duplicate events nor
			// allocate new aliases. A gap must fail without releasing unexamined input.
			if err := stream.Append(events, 1, true); err != nil {
				t.Fatal(err)
			}
			second := read()
			for channel, safe := range first {
				if second[channel] != safe {
					t.Fatal("retry changed stream", channel)
				}
			}
			if err := stream.Append([]protocol.OutputEvent{{Seq: 6, Stream: "stdout", Text: "PASSWORD=FixtureGapSecret93\n"}}, 1, true); err == nil {
				t.Fatal("sequence gap accepted")
			}
			for channel, safe := range first {
				if read()[channel] != safe {
					t.Fatal("gap changed readable output")
				}
			}
		})
	}
}

func TestPrivacyTerminalRedrawOperations(t *testing.T) {
	detector := matrixDetector(t)
	scenes := []struct {
		name             string
		chunks           []string
		secret, preserve string
	}{
		{"progress-carriage-return", []string{"progress 10%", "\r\x1b[2KPASSWORD=FixtureRedraw91\r\nready status:200"}, "FixtureRedraw91", "ready status:200"},
		{"backspace-correction", []string{"PASSWORX", "\bD=FixtureBackspace92\r\nport:8080"}, "FixtureBackspace92", "port:8080"},
		{"cursor-rewrite", []string{"value=stale", "\r\x1b[2KTOKEN=FixtureCursor93\r\ncode:500"}, "FixtureCursor93", "code:500"},
		{"osc-title-hyperlink", []string{"\x1b]0;PASSWORD=FixtureTitleHidden94\a", "TOKEN=FixtureOSC94\r\n\x1b]8;;https://github.com\x1b\\github.com\x1b]8;;\x1b\\"}, "FixtureOSC94", "github.com"},
		{"clear-and-repaint", []string{"old pane\r\nPASSWORD=FixtureOld95", "\x1b[2J\x1b[HTOKEN=FixtureRepaint95\r\nretry_count=3"}, "FixtureRepaint95", "retry_count=3"},
	}
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		for _, scene := range scenes {
			t.Run(mode+"/"+scene.name, func(t *testing.T) {
				vt, err := terminal.New(100, 8)
				if err != nil {
					t.Fatal(err)
				}
				defer vt.Close()
				cfg := redact.DefaultConfig()
				cfg.Mode = mode
				e := redact.New(cfg, nil)
				e.HostID, e.Detector = "fixture", detector
				for _, chunk := range scene.chunks {
					if err := vt.Append([]byte(chunk)); err != nil {
						t.Fatal(err)
					}
				}
				original := vt.Snapshot()
				plain := strings.Join(original.Lines, "\n")
				if !strings.Contains(plain, scene.secret) || !strings.Contains(plain, scene.preserve) {
					t.Fatal("fixture did not render expected state", plain)
				}
				screen, err := e.FilterScreen(t.Context(), original)
				if err != nil {
					t.Fatal(err)
				}
				if screen.ANSI != "" {
					t.Fatal("AI screen retained terminal control payload")
				}
				safe := strings.Join(screen.Lines, "\n")
				sample := privacyCorpusCase{MustRedact: []string{scene.secret}, MustPreserve: []string{scene.preserve}}
				assertCorpusOutput(t, sample, plain, safe, e.Map)
				if strings.Contains(safe, "FixtureTitleHidden94") {
					t.Fatal("OSC payload exposed")
				}
			})
		}
	}
}

type operationalFaultDetector struct {
	detect func(context.Context, string) ([]redact.Span, error)
}

func (d operationalFaultDetector) Version() string { return "operations-fault-injection" }
func (d operationalFaultDetector) Detect(ctx context.Context, s string) ([]redact.Span, error) {
	return d.detect(ctx, s)
}

type operationalPartialDetector struct{}

func (operationalPartialDetector) Version() string { return "operations-budget-injection" }
func (d operationalPartialDetector) Detect(ctx context.Context, s string) ([]redact.Span, error) {
	r, e := d.DetectPartial(ctx, s)
	return r.Spans, e
}
func (operationalPartialDetector) DetectPartial(_ context.Context, s string) (redact.ModelDetection, error) {
	at := strings.Index(s, "张三")
	var spans []redact.Span
	if at >= 0 {
		spans = append(spans, redact.Span{Start: at, End: at + len("张三"), Kind: "private_person", Score: 1})
	}
	return redact.ModelDetection{Spans: spans, Partial: true}, nil
}

// These inject explicit failures; they measure fail-closed behavior, not model
// accuracy. Actual model behavior is exercised by the corpus and runtime tests.
func TestPrivacyOperationalModelFaultRecovery(t *testing.T) {
	faults := []struct {
		name     string
		detector redact.Detector
	}{
		{"missing", nil},
		{"worker-error", operationalFaultDetector{func(context.Context, string) ([]redact.Span, error) {
			return nil, errors.New("fixture inference unavailable")
		}}},
		{"deadline", operationalFaultDetector{func(context.Context, string) ([]redact.Span, error) { return nil, context.DeadlineExceeded }}},
		{"negative-offset", operationalFaultDetector{func(context.Context, string) ([]redact.Span, error) {
			return []redact.Span{{Start: -1, End: 2, Kind: "common_secret", Score: 1}}, nil
		}}},
		{"invalid-utf8-boundary", operationalFaultDetector{func(_ context.Context, s string) ([]redact.Span, error) {
			a := strings.Index(s, "密")
			return []redact.Span{{Start: a + 1, End: a + 3, Kind: "common_secret", Score: 1}}, nil
		}}},
		{"invalid-confidence", operationalFaultDetector{func(context.Context, string) ([]redact.Span, error) {
			return []redact.Span{{Start: 0, End: 1, Kind: "common_secret", Score: float32(math.NaN())}}, nil
		}}},
		{"unknown-label", operationalFaultDetector{func(context.Context, string) ([]redact.Span, error) {
			return []redact.Span{{Start: 0, End: 1, Kind: "unknown_entity", Score: 1}}, nil
		}}},
	}
	for _, fault := range faults {
		for _, channel := range []string{"text", "file", "screen", "stream"} {
			t.Run(fault.name+"/"+channel, func(t *testing.T) {
				cfg := redact.DefaultConfig()
				cfg.Mode = "rules+model"
				e := redact.New(cfg, nil)
				e.HostID, e.Detector = "fixture", fault.detector
				input := "密钥检查\nPASSWORD=FixtureFailureSecret96\nstatus:200\n"
				var stream *redact.Stream
				project := func() (string, redact.RedactReport, error) {
					switch channel {
					case "text":
						return e.FilterWithReport(t.Context(), input)
					case "file":
						var report redact.RedactReport
						out, err := e.WithReport(&report).FilterFile(t.Context(), input)
						return out, report, err
					case "screen":
						out, report, err := e.FilterScreenWithReport(t.Context(), protocol.TerminalScreen{Lines: strings.Split(input, "\n")})
						return strings.Join(out.Lines, "\n"), report, err
					default:
						if stream == nil {
							stream = redact.NewStream(e)
							if err := stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input}}, 1, true); err != nil {
								return "", redact.RedactReport{}, err
							}
						} else {
							if err := stream.Append(nil, 1, true); err != nil {
								return "", redact.RedactReport{}, err
							}
						}
						page, report, err := stream.PageWithReport(0, 1)
						var out strings.Builder
						for _, event := range page.Events {
							out.WriteString(event.Text)
						}
						return out.String(), report, err
					}
				}
				safe, report, err := project()
				if err == nil || safe != "" || len(report.Hits) > 0 {
					t.Fatal("failed inference published output", safe, report, err)
				}
				if entries, _, _, _ := e.Map.Stats(); entries != 0 {
					t.Fatal("failed inference committed aliases")
				}
				if stream != nil {
					page, _, err := stream.PageWithReport(0, 1)
					if err != nil || len(page.Events) > 0 {
						t.Fatal("failed stream became readable", page, err)
					}
				}
				e.Detector = operationalFaultDetector{func(context.Context, string) ([]redact.Span, error) { return nil, nil }}
				safe, _, err = project()
				if err != nil {
					t.Fatal("recovery failed", err)
				}
				sample := privacyCorpusCase{MustRedact: []string{"FixtureFailureSecret96"}, MustPreserve: []string{"密钥检查", "status:200"}}
				assertCorpusOutput(t, sample, input, safe, e.Map)
			})
		}
	}
}

func TestPrivacyOperationalPartialBudget(t *testing.T) {
	for _, channel := range []string{"text", "file", "screen", "stream"} {
		t.Run(channel, func(t *testing.T) {
			cfg := redact.DefaultConfig()
			cfg.Mode = "rules+model"
			e := redact.New(cfg, nil)
			e.HostID, e.Detector = "fixture", operationalPartialDetector{}
			input := "联系：张三\nPASSWORD=FixtureBudgetSecret97\nserver=db.budget.internal\nstatus:200\n"
			var safe string
			var report redact.RedactReport
			var err error
			switch channel {
			case "text":
				safe, report, err = e.FilterWithReport(t.Context(), input)
			case "file":
				safe, err = e.WithReport(&report).FilterFile(t.Context(), input)
			case "screen":
				var screen protocol.TerminalScreen
				screen, report, err = e.FilterScreenWithReport(t.Context(), protocol.TerminalScreen{Lines: strings.Split(input, "\n")})
				safe = strings.Join(screen.Lines, "\n")
			default:
				stream := redact.NewStream(e)
				err = stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input}}, 1, true)
				if err == nil {
					var page protocol.OutputPage
					page, report, err = stream.PageWithReport(0, 1)
					for _, ev := range page.Events {
						safe += ev.Text
					}
					if !page.ModelPartial {
						t.Fatal("partial output was presented as fully inferred")
					}
				}
			}
			if err != nil || !report.ModelPartial {
				t.Fatal("budget exhaustion not marked", report, err)
			}
			sample := privacyCorpusCase{MustRedact: []string{"张三", "FixtureBudgetSecret97", "db.budget.internal"}, MustPreserve: []string{"status:200"}}
			assertCorpusOutput(t, sample, input, safe, e.Map)
		})
	}
}

func TestPrivacyCancelledRequestDoesNotPublish(t *testing.T) {
	cfg := redact.DefaultConfig()
	cfg.Mode = "rules+model"
	e := redact.New(cfg, nil)
	entered := make(chan struct{})
	e.Detector = operationalFaultDetector{func(ctx context.Context, _ string) ([]redact.Span, error) {
		close(entered)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		out, report, err := e.FilterWithReport(ctx, "PASSWORD=FixtureCancelSecret98\n")
		if out != "" || len(report.Hits) > 0 {
			done <- errors.New("cancellation published output")
			return
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("detector did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal("cancellation lost", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("cancellation blocked")
	}
	if count, _, _, _ := e.Map.Stats(); count != 0 {
		t.Fatal("cancellation committed mappings")
	}
}

func TestPrivacyOperationalMappingCapacity(t *testing.T) {
	for _, channel := range []string{"text", "file", "screen", "stream"} {
		t.Run(channel, func(t *testing.T) {
			cfg := redact.DefaultConfig()
			cfg.Mode = "rules"
			e := redact.New(cfg, &redact.Mapper{MaxBytes: 1})
			e.HostID = "fixture"
			input := "PASSWORD=FixtureCapacitySecret127\nhost=db.capacity.internal\nstatus:200\n"
			var safe string
			var err error
			switch channel {
			case "text":
				safe, err = e.Filter(t.Context(), input)
			case "file":
				safe, err = e.FilterFile(t.Context(), input)
			case "screen":
				var screen protocol.TerminalScreen
				screen, err = e.FilterScreen(t.Context(), protocol.TerminalScreen{Lines: strings.Split(input, "\n")})
				safe = strings.Join(screen.Lines, "\n")
			default:
				stream := redact.NewStream(e)
				err = stream.Append([]protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: input}}, 1, true)
				if err == nil {
					safe = readCorpusStream(t, stream)
				}
			}
			if err != nil || !strings.Contains(safe, redact.AliasCapacity) || strings.Contains(safe, "FixtureCapacitySecret127") || strings.Contains(safe, "db.capacity.internal") || !strings.Contains(safe, "status:200") {
				t.Fatal("capacity did not remain explicit and safe", safe, err)
			}
			if restored, _, err := e.Map.Restore(safe, "fixture", 4096); err == nil || restored != "" {
				t.Fatal("capacity placeholder became writable content", restored, err)
			}
		})
	}
}
