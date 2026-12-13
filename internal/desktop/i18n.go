package desktop

import (
	"fmt"
	"os"
	"strings"
)

func normalizeLanguage(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	if strings.HasPrefix(l, "en") {
		return "en"
	}
	return "zh-CN"
}

func detectSystemLanguage() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		val := strings.TrimSpace(os.Getenv(key))
		if val == "" || val == "C" || val == "POSIX" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(val), "zh") {
			return "zh-CN"
		}
		return "en"
	}
	return "zh-CN"
}

// SetLanguage updates the active desktop shell language ("zh-CN" or "en") and
// notifies native chrome listeners (such as the system tray menu).
func (s *Service) SetLanguage(lang string) {
	s.languageMu.Lock()
	defer s.languageMu.Unlock()
	norm := normalizeLanguage(lang)
	s.mu.Lock()
	changed := s.lang != norm
	s.lang = norm
	onChange := s.onLangChange
	badge := s.badge
	pending := s.lastPending
	s.mu.Unlock()
	if changed && onChange != nil {
		onChange(norm)
	}
	if changed && badge != nil {
		badge(pending)
	}
}

// Language returns the active normalized desktop language ("zh-CN" or "en").
func (s *Service) Language() string {
	s.mu.Lock()
	lang := s.lang
	s.mu.Unlock()
	if lang == "" {
		return "zh-CN"
	}
	return lang
}

// SetLanguageCallback registers a callback invoked whenever the frontend syncs
// a new language preference to the native desktop shell.
func SetLanguageCallback(s *Service, onChange func(string)) {
	s.languageMu.Lock()
	defer s.languageMu.Unlock()
	s.mu.Lock()
	s.onLangChange = onChange
	lang := s.lang
	s.mu.Unlock()
	if onChange != nil {
		if lang == "" {
			lang = "zh-CN"
		}
		onChange(lang)
	}
}

func (s *Service) isEnglish() bool {
	return s.Language() == "en"
}

func (s *Service) tr(zh, en string) string {
	if s.isEnglish() {
		return en
	}
	return zh
}

func localizeNotification(en bool, title, body string) (string, string) {
	if !en {
		return title, body
	}
	switch title {
	case "WingSH · 待审批":
		title = "WingSH · Approval Required"
		if host, ok := strings.CutSuffix(body, " 有新的受管任务，请打开应用审阅完整脚本"); ok {
			body = host + " has a new remote job. Open WingSH to review the full script."
		}
	case "AI 请求连接主机":
		title = "AI Requested Host Connection"
		if body == "请在 WingSH 选择仅本次连接、开启按需连接或拒绝。" {
			body = "Open WingSH to connect once, enable on-demand connect, or reject."
		}
	default:
		if strings.HasPrefix(title, "AI 请求") && strings.HasSuffix(title, "终端") {
			title = "AI Requested Terminal Control"
			if rest, ok := strings.CutPrefix(body, "请在 WingSH 桌面确认是否允许 "); ok {
				// Expected format: "<caller> <action>「<host>」终端 #<num>。"
				openIdx := strings.Index(rest, "「")
				closeIdx := strings.Index(rest, "」终端 #")
				if openIdx > 0 && closeIdx > openIdx {
					fields := strings.Fields(strings.TrimSpace(rest[:openIdx]))
					caller := "AI"
					if len(fields) > 0 {
						caller = fields[0]
					}
					host := rest[openIdx+len("「") : closeIdx]
					num := strings.TrimSuffix(rest[closeIdx+len("」终端 #"):], "。")
					body = fmt.Sprintf("Confirm in WingSH whether to allow %s to access \"%s\" terminal #%s.", caller, host, num)
				}
			}
		}
	}
	return title, body
}
