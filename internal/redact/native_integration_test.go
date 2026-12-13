package redact_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"wingsh/internal/guardmodel"
	"wingsh/internal/protocol"
	"wingsh/internal/redact"
	"wingsh/internal/terminal"
)

type nativeDetector struct{ model *guardmodel.Model }

func nativeTestCache(t testing.TB) string {
	t.Helper()
	base, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	// Core ML retains a device cache for each model path after TempDir cleanup.
	// Keep model files stable across test runs and separate from the app's cache.
	return filepath.Join(base, "WingSH", "model-tests", "redact")
}

func (d nativeDetector) Version() string { return "native-integration" }
func (d nativeDetector) Detect(ctx context.Context, s string) ([]redact.Span, error) {
	spans, err := d.model.Detect(ctx, s)
	out := make([]redact.Span, len(spans))
	for i, v := range spans {
		out[i] = redact.Span{Start: v.Start, End: v.End, Kind: v.Kind, Score: v.Score}
	}
	return out, err
}

func TestNativeLongProtectedOutput(t *testing.T) {
	testNativeLongProtectedOutput(t, false)
}

func TestNativeLongProtectedOutputCPU(t *testing.T) {
	testNativeLongProtectedOutput(t, true)
}

func testNativeLongProtectedOutput(t *testing.T, forceCPU bool) {
	dir := os.Getenv("WINGSH_GUARD_MODEL")
	if dir == "" {
		t.Skip("set WINGSH_GUARD_MODEL to a verified local model; never downloads")
	}
	model, err := guardmodel.Open(dir, nativeTestCache(t), forceCPU)
	if err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	t.Logf("backend=%s", model.Backend().Name)
	for _, display := range []bool{false, true} {
		for _, count := range []int{1200, 1600} {
			t.Run(fmt.Sprintf("display=%v/count=%d", display, count), func(t *testing.T) {
				var mapper *redact.Mapper
				if display {
					mapper = redact.NewDisplayMapper()
				}
				config := redact.DefaultConfig()
				config.Mode = "rules+model"
				engine := redact.New(config, mapper)
				engine.HostID, engine.Detector = "fixture", nativeDetector{model}
				raw := strings.Repeat("TOKEN=fictional_oversize_A9x7 ", count) + "\n"
				ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
				defer cancel()
				started := time.Now()
				safe, report, err := engine.FilterWithReport(ctx, raw)
				if err != nil || ctx.Err() != nil || strings.Contains(safe, "fictional_") || strings.Contains(safe, "<mask>") || strings.Count(safe, "TOKEN=") != count {
					t.Fatal("long protected output failed, leaked or lost field labels", err, ctx.Err())
				}
				var hits int64
				for _, hit := range report.Hits {
					hits += hit.Count
				}
				if hits != int64(count) {
					t.Fatal("model-first detection changed hit evidence", hits, count)
				}
				t.Logf("raw_bytes=%d safe_bytes=%d elapsed=%s hits=%d", len(raw), len(safe), time.Since(started), hits)
			})
		}
	}
}
func TestNativePrivacyProjection(t *testing.T) {
	dir := os.Getenv("WINGSH_GUARD_MODEL")
	if dir == "" {
		t.Skip("set WINGSH_GUARD_MODEL to a verified local model; never downloads")
	}
	model, err := guardmodel.Open(dir, nativeTestCache(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	config := redact.DefaultConfig()
	config.Mode = "rules+model"
	engine := redact.New(config, nil)
	engine.HostID = "fixture"
	engine.Detector = nativeDetector{model}
	t.Logf("backend=%s", model.Backend().Name)
	opaque := "QWxhZGRpbjpvcGVuIHNlc2FtZTEyMzQ1Njc4OTA="
	config.CustomTerms = []string{opaque}
	engine.Config = config
	text := "normal operational output\nlisten 127.0.0.1:8080 and 0.0.0.0:80\n" + opaque + "\n联系人：张三，家庭住址：北京市朝阳区建国路88号。\n"
	check := func(out string) {
		t.Helper()
		if strings.Contains(out, opaque) || !strings.Contains(out, "127.0.0.1") || !strings.Contains(out, "0.0.0.0") {
			t.Fatal("Base64/loopback regression", out)
		}
	}
	filtered, err := engine.Filter(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}
	check(filtered)
	screen, _ := terminal.New(160, 12)
	defer screen.Close()
	if err = screen.Append([]byte(strings.ReplaceAll(text, "\n", "\r\n"))); err != nil {
		t.Fatal(err)
	}
	projected, err := engine.FilterScreen(context.Background(), screen.Snapshot())
	if err != nil {
		t.Fatal(err)
	}
	check(strings.Join(projected.Lines, "\n"))
	// Repeated model passes must not remap already generated opaque tokens.
	second, err := engine.Filter(context.Background(), filtered)
	if err != nil || second != filtered {
		t.Fatal("model projection not idempotent", second, err)
	}
	if fixtures := os.Getenv("WINGSH_PRIVACY_FIXTURES"); fixtures != "" {
		t.Run("prior synthetic samples", func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(fixtures, "manifest.json"))
			if err != nil {
				t.Fatal(err)
			}
			var manifest struct {
				Cases []struct {
					ID, Text, Category string
					Hidden, Visible    []string
				}
			}
			if err = json.Unmarshal(data, &manifest); err != nil {
				t.Fatal(err)
			}
			taskLeaks, screenLeaks, taskMissing, screenMissing := 0, 0, 0, 0
			for _, sample := range manifest.Cases {
				result, err := engine.Filter(context.Background(), sample.Text)
				if err != nil {
					t.Fatal(sample.ID, err)
				}
				vt, _ := terminal.New(160, 20)
				if err = vt.Append([]byte(strings.ReplaceAll(sample.Text, "\n", "\r\n"))); err != nil {
					vt.Close()
					t.Fatal(err)
				}
				view, err := engine.FilterScreen(context.Background(), vt.Snapshot())
				vt.Close()
				if err != nil {
					t.Fatal(sample.ID, err)
				}
				screenText := strings.Join(view.Lines, "\n")
				for _, value := range sample.Hidden {
					if strings.Contains(result, value) {
						taskLeaks++
						if sample.Category != "exploratory" {
							t.Errorf("unexpected sensitive task value: %s", sample.ID)
						}
						t.Logf("task visible: %s", sample.ID)
					}
					if strings.Contains(screenText, value) {
						screenLeaks++
						if sample.Category != "exploratory" {
							t.Errorf("unexpected sensitive screen value: %s", sample.ID)
						}
						t.Logf("screen visible: %s", sample.ID)
					}
				}
				for _, value := range sample.Visible {
					if !strings.Contains(result, value) {
						taskMissing++
						t.Logf("task ordinary value masked: %s", sample.ID)
					}
					if !strings.Contains(screenText, value) {
						screenMissing++
						t.Logf("screen ordinary value masked: %s", sample.ID)
					}
				}
			}
			t.Logf("samples=%d task_visible_sensitive=%d screen_visible_sensitive=%d task_missing_ordinary=%d screen_missing_ordinary=%d", len(manifest.Cases), taskLeaks, screenLeaks, taskMissing, screenMissing)
		})
	}
}

func TestNativeModelFirstConfigAndContribution(t *testing.T) {
	dir := os.Getenv("WINGSH_GUARD_MODEL")
	if dir == "" {
		t.Skip("set WINGSH_GUARD_MODEL to verified local artifacts")
	}
	model, err := guardmodel.Open(dir, nativeTestCache(t), false)
	if err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	samples := []struct {
		name, text      string
		hidden, visible []string
	}{
		{"reported-config", "application-miniapp.properties\napplication.properties\nmessages.properties\nwechat.miniapp.app=fixture-id\nsecret: ${HX_MINIAPP_SECRET:}\n", nil, []string{"application-miniapp.properties", "application.properties", "messages.properties", "wechat.miniapp.app=", "${HX_MINIAPP_SECRET:}"}},
		{"default-secret", "secret: ${HX_MINIAPP_SECRET:fictional-default-A9x7}\n", []string{"fictional-default-A9x7"}, []string{"${HX_MINIAPP_SECRET:", "}"}},
		{"names-addresses", "Customer name: Evelyn Parker. Shipping address: 742 Cedar Avenue, Brookfield.\n联系人：李晓梅，地址：上海市浦东新区海桐路126号502室。\n", []string{"Evelyn Parker", "742 Cedar Avenue", "李晓梅", "上海市浦东新区海桐路126号502室"}, []string{"Customer name:", "Shipping address:", "联系人："}},
		{"public-domains-code", "at org.springframework.boot.loader.MainMethodRunner.run(MainMethodRunner.java:49)\njava.lang.Thread.run com.foo.OrderService.save\nhttps://github.com/org/repo https://registry.npmjs.org/package\n", nil, []string{"org.springframework.boot.loader.MainMethodRunner.run(MainMethodRunner.java:49)", "java.lang.Thread.run", "com.foo.OrderService.save", "https://github.com/org/repo", "https://registry.npmjs.org/package"}},
		{"log-framing", "Dec 02 18:05:39 VM-0-10-ubuntu app[1735193]: at com.xxx.OrderService.test(OrderService.java:49)\n2026-12-03T08:11:21 status:200 code:500 pid:1735 uid:1000 port:8080 line:49\nserver error server started host unreachable host key domain name Server: nginx\nthreading.local() pattern.test(input) foo.bar.local(arg)\nssh://git@github.com/org/repo\n", nil, []string{"Dec 02 18:05:39", "com.xxx.OrderService.test(OrderService.java:49)", "2026-12-03T08:11:21", "status:200 code:500 pid:1735 uid:1000 port:8080 line:49", "server error server started host unreachable host key domain name Server: nginx", "threading.local() pattern.test(input) foo.bar.local(arg)", "ssh://git@github.com/org/repo"}},
		{"network-syntax", "listen on 0.0.0.0:80 and 127.0.0.1:8080\nupstream [2001:db8::beef]:8443\nurl=https://application.internal/health\n", []string{"2001:db8::beef", "application.internal"}, []string{"0.0.0.0:80", "127.0.0.1:8080", "]:8443", "https://", "/health"}},
	}
	for _, sample := range samples {
		for _, channel := range []string{"filter", "stream", "screen"} {
			t.Run(sample.name+"/"+channel, func(t *testing.T) {
				config := redact.DefaultConfig()
				config.Mode = "rules+model"
				engine := redact.New(config, nil)
				engine.HostID = "fixture"
				engine.Detector = nativeDetector{model}
				var safe string
				var report redact.RedactReport
				var err error
				switch channel {
				case "filter":
					safe, report, err = engine.FilterWithReport(t.Context(), sample.text)
				case "stream":
					stream := redact.NewStream(engine)
					err = stream.AppendContext(t.Context(), []protocol.OutputEvent{{Seq: 1, Stream: "stdout", Text: sample.text}}, 1, true)
					if err == nil {
						var page protocol.OutputPage
						page, report, err = stream.PageWithReport(0, 1)
						for _, event := range page.Events {
							safe += event.Text
						}
					}
				case "screen":
					var view protocol.TerminalScreen
					view, report, err = engine.FilterScreenWithReport(t.Context(), protocol.TerminalScreen{Lines: strings.Split(sample.text, "\n")})
					safe = strings.Join(view.Lines, "\n")
				}
				if err != nil {
					t.Fatal(err)
				}
				for _, value := range sample.hidden {
					if strings.Contains(safe, value) {
						t.Errorf("sensitive fixture visible: %q, output=%q", value, safe)
					}
				}
				for _, value := range sample.visible {
					if !strings.Contains(safe, value) {
						t.Errorf("operational fixture missing: %q, output=%q", value, safe)
					}
				}
				modelHits := int64(0)
				for _, hit := range report.Hits {
					if hit.Engine == "model_only" || hit.Engine == "rule+model" {
						modelHits += hit.Count
					}
				}
				if sample.name == "names-addresses" && modelHits == 0 {
					t.Fatal("model evidence missing", report)
				}
				t.Logf("model_hits=%d total_hits=%d", modelHits, len(report.Hits))
			})
		}
	}
}
