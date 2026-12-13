package redact_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	_ "modernc.org/sqlite"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/terminal"
)

// These are VT protocol fixtures, not a claim that a real vim/less/top binary
// or an LLM was run. Each screen is checked before and after switching buffers.
func TestPrivacyAcceptanceFullScreenLifecycle(t *testing.T) {
	detector := matrixDetector(t)
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		for _, app := range []string{"vim", "less", "top"} {
			t.Run(mode+"/"+app, func(t *testing.T) {
				e := buildCorpusEngine(privacyCorpusCase{}, mode, &redact.Mapper{}, detector)
				vt, err := terminal.New(120, 12)
				if err != nil {
					t.Fatal(err)
				}
				defer vt.Close()
				stages := []struct{ input, secret, keep string }{
					{"shell ready status:200\r\n", "", "shell ready status:200"},
					{"\x1b[?1049h\x1b[2J\x1b[H" + app + " view\r\nPASSWORD=FixtureFullScreen141\r\n/search next quit :q", "FixtureFullScreen141", "/search next quit :q"},
					{"\x1b[2J\x1b[H" + app + " scrolled\r\nTOKEN=FixtureScroll142\r\nPID CPU MEM status:200", "FixtureScroll142", "PID CPU MEM status:200"},
					{"\x1b[?1049l\r\nshell resumed exit:0", "", "shell resumed exit:0"},
				}
				for _, stage := range stages {
					if err := vt.Append([]byte(stage.input)); err != nil {
						t.Fatal(err)
					}
					original := vt.Snapshot()
					screen, err := e.FilterScreen(t.Context(), original)
					if err != nil {
						t.Fatal(err)
					}
					plain, safe := corpusScreenText(original, original.Lines), corpusScreenText(original, screen.Lines)
					sample := privacyCorpusCase{MustPreserve: []string{stage.keep}}
					if stage.secret != "" {
						sample.MustRedact = []string{stage.secret}
					}
					if !strings.Contains(plain, stage.keep) || stage.secret != "" && !strings.Contains(plain, stage.secret) {
						t.Fatal("VT fixture did not render expected state")
					}
					assertCorpusOutput(t, sample, plain, safe, e.Map)
					if screen.ANSI != "" || strings.Contains(safe, "FixtureFullScreen") || strings.Contains(safe, "FixtureScroll") {
						t.Fatal("screen released secret/control payload")
					}
				}
			})
		}
	}
}

// SQLite actually produces NULL, Unicode and nested JSON values. The test
// verifies both JSON and CLI-style tables without weakening PII expectations.
func TestPrivacyAcceptanceDatabaseQuery(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`CREATE TABLE customers (id INTEGER, phone TEXT, email TEXT, note TEXT, profile TEXT);
 INSERT INTO customers VALUES (7,'13800138000','fixture141@example.com',NULL,'{"role":"viewer","active":true}');`); err != nil {
		t.Fatal(err)
	}
	rows, err := db.Query(`SELECT id,phone,email,note,profile FROM customers`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var records []map[string]any
	var table strings.Builder
	table.WriteString(strings.Join(cols, " | ") + "\n")
	for rows.Next() {
		var id int
		var phone, email, profile string
		var note sql.NullString
		if err := rows.Scan(&id, &phone, &email, &note, &profile); err != nil {
			t.Fatal(err)
		}
		var parsed any
		if err := json.Unmarshal([]byte(profile), &parsed); err != nil {
			t.Fatal(err)
		}
		records = append(records, map[string]any{"id": id, "phone": phone, "email": email, "note": nil, "profile": parsed})
		fmt.Fprintf(&table, "%d | %s | %s | NULL | %s\n", id, phone, email, profile)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	detector := matrixDetector(t)
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		for format, input := range map[string]string{"json": string(b), "table": table.String()} {
			t.Run(mode+"/"+format, func(t *testing.T) {
				for _, channel := range []string{"text", "file", "stream", "screen"} {
					t.Run(channel, func(t *testing.T) {
						e := buildCorpusEngine(privacyCorpusCase{}, mode, &redact.Mapper{}, detector)
						var safe string
						var err error
						switch channel {
						case "text":
							safe, err = e.Filter(t.Context(), input)
						case "file":
							safe, err = e.FilterFile(t.Context(), input)
						case "screen":
							original := protocol.TerminalScreen{Lines: strings.Split(input, "\n")}
							var screen protocol.TerminalScreen
							screen, err = e.FilterScreen(t.Context(), original)
							safe = strings.Join(screen.Lines, "\n")
						case "stream":
							stream := redact.NewStream(e)
							chunks := splitIntoAdversarialChunks(input)
							for i, chunk := range chunks {
								err = stream.Append([]protocol.OutputEvent{{Seq: uint64(i + 1), Stream: "stdout", Text: chunk}}, 1, i == len(chunks)-1)
								if err != nil {
									break
								}
							}
							if err == nil {
								var page protocol.OutputPage
								page, err = stream.Page(0, 1)
								for _, event := range page.Events {
									safe += event.Text
								}
							}
						}
						if err != nil {
							t.Fatal(err)
						}
						sample := privacyCorpusCase{MustRedact: []string{"13800138000", "fixture141@example.com"}, MustPreserve: []string{"phone", "email", "note", "profile", "viewer", "active"}}
						if format == "table" {
							sample.MustPreserve = append(sample.MustPreserve, "NULL", "7 | ")
						} else {
							sample.MustPreserve = append(sample.MustPreserve, `"note":null`, `"id":7`)
							var v any
							if err := json.Unmarshal([]byte(safe), &v); err != nil {
								t.Fatal("redaction invalidated query JSON", err)
							}
						}
						assertCorpusOutput(t, sample, input, safe, e.Map)
					})
				}
			})
		}
	}
}

func TestPrivacyAcceptanceEncodingBoundary(t *testing.T) {
	// Arbitrary compressed/encoded blobs are deliberately classified as unknown
	// here. No detector result is promoted to a guarantee about decoded contents.
	secret := "password=FixtureEncodingBoundary143"
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	if _, err := gz.Write([]byte(secret)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, text, value string
		supported         bool
	}{
		{"json-escape", `{"payload":"{\"password\":\"FixtureEscaped143\"}"}`, "FixtureEscaped143", true},
		{"labelled-base64", "password=" + base64.StdEncoding.EncodeToString([]byte(secret)), base64.StdEncoding.EncodeToString([]byte(secret)), true},
		{"unlabelled-base64", base64.RawStdEncoding.EncodeToString([]byte(secret)), "", false},
		{"gzip-base64", base64.StdEncoding.EncodeToString(compressed.Bytes()), "", false},
		{"double-url-encoding", "payload=%2570%2561%2573%2573%2577%256F%2572%2564%253Dfixture", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := buildCorpusEngine(privacyCorpusCase{}, "rules", &redact.Mapper{}, nil)
			out, err := e.Filter(t.Context(), tc.text)
			if err != nil {
				t.Fatal(err)
			}
			sample := privacyCorpusCase{}
			if tc.supported {
				sample.MustRedact = []string{tc.value}
			}
			assertCorpusOutput(t, sample, tc.text, out, e.Map)
			if !tc.supported {
				t.Log("UNSUPPORTED: decoded inner content has no protection guarantee; excluded from accuracy denominator")
			}
		})
	}
}

// Fixed seeds exercise combinations, not independent real-world observations.
func TestPrivacyAcceptanceGeneratedCredentialContexts(t *testing.T) {
	detector := matrixDetector(t)
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		t.Run(mode, func(t *testing.T) {
			rng := rand.New(rand.NewSource(20261204))
			templates := []string{"PASSWORD=\"%s\"\nstatus:200\n", `{"password":"%s","status":200}`, "<settings><password>%s</password><timeout>30</timeout></settings>", "redis-cli --pass '%s' PING\nstatus:200\n"}
			for i := 0; i < 32; i++ {
				secret := fmt.Sprintf("FixtureGenerated%d-%08x", i, rng.Uint32())
				input := fmt.Sprintf(templates[i%len(templates)], secret)
				e := buildCorpusEngine(privacyCorpusCase{}, mode, &redact.Mapper{}, detector)
				out, err := e.Filter(t.Context(), input)
				if err != nil {
					t.Fatal(err)
				}
				keep := []string{"status:200"}
				if i%4 == 1 {
					keep = []string{`"status":200`}
				}
				if i%4 == 2 {
					keep = []string{"<timeout>30</timeout>", "<password>", "</password>"}
				}
				assertCorpusOutput(t, privacyCorpusCase{MustRedact: []string{secret}, MustPreserve: keep}, input, out, e.Map)
			}
			t.Log("32 deterministic syntax combinations; not 32 independent samples")
		})
	}
}

func TestPrivacyAcceptanceSustainedLoad(t *testing.T) {
	if os.Getenv("WINGSH_PRIVACY_LOAD") != "1" {
		t.Skip("set WINGSH_PRIVACY_LOAD=1 for bounded 16-terminal load")
	}
	detector := matrixDetector(t)
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		t.Run(mode, func(t *testing.T) {
			const terminals = 16
			mapper := &redact.Mapper{}
			runtime.GC()
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			var cpuBefore, cpuAfter syscall.Rusage
			if err := syscall.Getrusage(syscall.RUSAGE_SELF, &cpuBefore); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			deadline := start.Add(30 * time.Second)
			type result struct {
				latencies []time.Duration
				bytes     int
				err       error
			}
			results := make(chan result, terminals)
			var wg sync.WaitGroup
			for worker := 0; worker < terminals; worker++ {
				wg.Add(1)
				go func(id int) {
					defer wg.Done()
					var r result
					e := buildCorpusEngine(privacyCorpusCase{}, mode, mapper, detector)
					stream := redact.NewStream(e)
					var cursor uint64
					for n := 0; time.Now().Before(deadline); n++ {
						secret := fmt.Sprintf("FixtureLoad-%02d-%06d", id, n%64)
						input := "PASSWORD=" + secret + "\nstatus:200 port:8080\n"
						began := time.Now()
						err := stream.Append([]protocol.OutputEvent{{Seq: uint64(n + 1), Stream: "stdout", Text: input}}, 1, true)
						if err != nil {
							r.err = err
							break
						}
						page, report, err := stream.PageWithReport(cursor, stream.First)
						if err != nil {
							r.err = err
							break
						}
						var safe strings.Builder
						for _, ev := range page.Events {
							if len(ev.Data) > 0 {
								r.err = fmt.Errorf("raw bytes published")
								break
							}
							safe.WriteString(ev.Text)
						}
						mapper.RecordCommittedHits("fixture", report, time.Now())
						cursor = page.NextAfter
						stream.DiscardBefore(cursor + 1)
						if strings.Contains(safe.String(), secret) || !strings.Contains(safe.String(), "status:200 port:8080") {
							r.err = fmt.Errorf("load lost privacy or diagnostic data")
							break
						}
						restored, _, err := mapper.Restore(safe.String(), "fixture", 1<<20)
						if err != nil || !strings.Contains(restored, input) {
							r.err = fmt.Errorf("load restore failure: %v", err)
							break
						}
						r.latencies = append(r.latencies, time.Since(began))
						r.bytes += len(input)
					}
					results <- r
				}(worker)
			}
			wg.Wait()
			close(results)
			var samples []time.Duration
			totalBytes := 0
			for r := range results {
				if r.err != nil {
					t.Error(r.err)
				}
				samples = append(samples, r.latencies...)
				totalBytes += r.bytes
			}
			if len(samples) == 0 {
				t.Fatal("no load observations")
			}
			elapsed := time.Since(start)
			if err := syscall.Getrusage(syscall.RUSAGE_SELF, &cpuAfter); err != nil {
				t.Fatal(err)
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
			cpu := float64(cpuAfter.Utime.Nano()-cpuBefore.Utime.Nano()+cpuAfter.Stime.Nano()-cpuBefore.Stime.Nano()) / 1e9
			t.Logf("mode=%s terminals=%d wall=%s reads=%d input_bytes=%d bytes_per_sec=%.0f p50=%s p95=%s process_CPU_sec=%.3f heap_before=%d heap_after=%d allocated_bytes=%d", mode, terminals, elapsed, len(samples), totalBytes, float64(totalBytes)/elapsed.Seconds(), samples[len(samples)/2], samples[(len(samples)-1)*95/100], cpu, before.HeapAlloc, after.HeapAlloc, after.TotalAlloc-before.TotalAlloc)
			entries, limit, used, maxBytes := mapper.Stats()
			if used > maxBytes || entries > limit {
				t.Error("mapping budget exceeded")
			}
			t.Logf("unique_credentials_per_terminal=64 mapping_entries=%d mapping_bytes=%d mapping_budget=%d average_CPU_cores=%.2f", entries, used, maxBytes, cpu/elapsed.Seconds())
			t.Log("30-second saturation observation with committed detection evidence; not a long-duration memory-leak or GPU measurement")
		})
	}
}

func TestPrivacyAcceptanceIndependentHoldout(t *testing.T) {
	path := os.Getenv("WINGSH_PRIVACY_HOLDOUT")
	if path == "" {
		t.Skip("no independently collected, labelled real logs/configs supplied; synthetic fixtures do not qualify")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("read holdout failed")
	}
	var manifest privacyCorpusManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal("invalid labelled holdout")
	}
	if len(manifest.Cases) == 0 {
		t.Fatal("empty holdout")
	}
	detector := matrixDetector(t)
	for _, mode := range []string{"rules", "rules+model"} {
		if mode == "rules+model" && detector == nil {
			continue
		}
		leaks, fps, failed := 0, 0, 0
		for i, sample := range manifest.Cases {
			if sample.Text == "" || len(sample.MustRedact)+len(sample.MustRedactIn) == 0 || len(sample.MustPreserve) == 0 {
				t.Fatalf("holdout sample %d needs sensitive and ordinary labels", i)
			}
			plain := redact.StripANSI(sample.Text)
			for _, v := range append(append([]string{}, sample.MustRedact...), sample.MustPreserve...) {
				if v == "" || !strings.Contains(plain, v) {
					t.Fatalf("invalid holdout label in sample %d", i)
				}
			}
			for _, v := range sample.MustRedactIn {
				if v.Value == "" || !strings.Contains(v.Context, v.Value) || !strings.Contains(plain, v.Context) {
					t.Fatalf("invalid holdout contextual label in sample %d", i)
				}
			}
			e := buildCorpusEngine(sample, mode, &redact.Mapper{}, detector)
			out, err := e.Filter(context.Background(), sample.Text)
			if err != nil {
				failed++
				continue
			}
			// Avoid printing source text, output, IDs, aliases or individual labels from
			// private holdout data, including on failure.
			restored, _, err := e.Map.Restore(out, "fixture", 4<<20)
			if err != nil || restored != plain {
				failed++
				continue
			}
			spans := holdoutRanges(out, e.Map)
			leaks += len(corpusLeaksSource(sample, plain, spans))
			fps += len(corpusFalsePositives(sample, plain, spans))
		}
		t.Logf("holdout mode=%s documents=%d incomplete_sensitive_labels=%d ordinary_labels_masked=%d projection_failures=%d", mode, len(manifest.Cases), leaks, fps, failed)
		if leaks+fps+failed > 0 {
			t.Error("holdout acceptance failed; raw data withheld")
		}
	}
}

func holdoutRanges(s string, m *redact.Mapper) []redact.Span {
	var spans []redact.Span
	offset, last := 0, 0
	for _, r := range corpusAliasPattern.FindAllStringIndex(s, -1) {
		offset += r[0] - last
		original, _, err := m.Restore(s[r[0]:r[1]], "fixture", 4<<20)
		if err == nil {
			spans = append(spans, redact.Span{Start: offset, End: offset + len(original)})
			offset += len(original)
		}
		last = r[1]
	}
	return spans
}
