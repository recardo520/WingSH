package desktop

import (
	"sync"
	"testing"
	"time"
)

func TestLanguageCallbacksRemainOrdered(t *testing.T) {
	for _, registerFirst := range []bool{false, true} {
		name := "language change"
		if registerFirst {
			name = "callback registration"
		}
		t.Run(name, func(t *testing.T) {
			s := New(nil)
			s.SetLanguage("zh-CN")
			entered, release := make(chan struct{}), make(chan struct{})
			var unblock sync.Once
			defer unblock.Do(func() { close(release) })
			var seen []string
			SetWindowCallbacks(s, nil, func(int) { _ = s.Language() })
			callback := func(lang string) {
				// Callbacks must be able to read service state without deadlocking.
				_ = s.Language()
				if (registerFirst && lang == "zh-CN") || (!registerFirst && lang == "en") {
					close(entered)
					<-release
				}
				seen = append(seen, lang)
			}
			firstDone := make(chan struct{})
			go func() {
				defer close(firstDone)
				if registerFirst {
					SetLanguageCallback(s, callback)
				} else {
					SetLanguageCallback(s, callback)
					s.SetLanguage("en")
				}
			}()
			select {
			case <-entered:
			case <-time.After(3 * time.Second):
				t.Fatal("first native callback did not start")
			}
			secondDone := make(chan struct{})
			go func() {
				defer close(secondDone)
				if registerFirst {
					s.SetLanguage("en")
				} else {
					s.SetLanguage("zh-CN")
				}
			}()
			select {
			case <-secondDone:
				t.Error("new language update overtook the blocked native callback")
			case <-time.After(30 * time.Millisecond):
			}
			unblock.Do(func() { close(release) })
			for _, done := range []chan struct{}{firstDone, secondDone} {
				select {
				case <-done:
				case <-time.After(3 * time.Second):
					t.Fatal("language callback deadlocked")
				}
			}
			if len(seen) == 0 || seen[len(seen)-1] != s.Language() {
				t.Fatalf("native menu and service language disagree: %v / %q", seen, s.Language())
			}
		})
	}
}

func TestServiceLanguageAndCallbacks(t *testing.T) {
	s := New(nil)
	var seen []string
	var badges []int
	SetWindowCallbacks(s, nil, func(n int) { badges = append(badges, n) })
	SetLanguageCallback(s, func(lang string) { seen = append(seen, lang) })

	s.SetLanguage("en")
	if got := s.Language(); got != "en" {
		t.Fatalf("Language() = %q, want en", got)
	}
	if got := s.tr("中文", "English"); got != "English" {
		t.Fatalf("tr() = %q, want English", got)
	}

	s.SetLanguage("zh-CN")
	if got := s.Language(); got != "zh-CN" {
		t.Fatalf("Language() = %q, want zh-CN", got)
	}
	if got := s.tr("中文", "English"); got != "中文" {
		t.Fatalf("tr() = %q, want 中文", got)
	}
	if len(seen) < 2 || len(badges) < 1 {
		t.Fatalf("expected callbacks to fire on language switches, seen=%v badges=%v", seen, badges)
	}
}

func TestLocalizeNotification(t *testing.T) {
	title, body := localizeNotification(true, "WingSH · 待审批", "prod-api 有新的受管任务，请打开应用审阅完整脚本")
	if title != "WingSH · Approval Required" || body != "prod-api has a new remote job. Open WingSH to review the full script." {
		t.Fatalf("unexpected approval notification: %q / %q", title, body)
	}

	title, body = localizeNotification(true, "AI 请求连接主机", "请在 WingSH 选择仅本次连接、开启按需连接或拒绝。")
	if title != "AI Requested Host Connection" || body != "Open WingSH to connect once, enable on-demand connect, or reject." {
		t.Fatalf("unexpected connect notification: %q / %q", title, body)
	}

	title, body = localizeNotification(true, "AI 请求接管终端", "请在 WingSH 桌面确认是否允许 codex 接管「prod-api」终端 #2。")
	if title != "AI Requested Terminal Control" || body != `Confirm in WingSH whether to allow codex to access "prod-api" terminal #2.` {
		t.Fatalf("unexpected terminal attach notification: %q / %q", title, body)
	}
}
