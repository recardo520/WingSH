import { useEffect, useRef } from "react";
import { desktopCall, errorText } from "../../api";
import { detectSystemLocale, syncDocumentLocale, useI18nStore } from "../../shared/i18n";
import { useFeedbackStore } from "./stores/feedbackStore";
import { usePreferencesStore } from "./stores/preferencesStore";

export function ThemeSyncEffect() {
  const resolvedTheme = usePreferencesStore((s) => s.resolvedTheme);
  const setSystemTheme = usePreferencesStore((s) => s.setSystemTheme);

  useEffect(() => {
    if (
      typeof window === "undefined" ||
      typeof window.matchMedia !== "function"
    ) {
      return;
    }
    const mq = window.matchMedia("(prefers-color-scheme: dark)");
    const onChange = (e: MediaQueryListEvent) =>
      setSystemTheme(e.matches ? "dark" : "light");
    setSystemTheme(mq.matches ? "dark" : "light");
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, [setSystemTheme]);

  useEffect(() => {
    document.documentElement.dataset.theme = resolvedTheme;
    document.documentElement.style.colorScheme = resolvedTheme;
  }, [resolvedTheme]);

  return null;
}

export function LanguageSyncEffect() {
  const locale = useI18nStore((s) => s.locale);
  const setSystemLocale = useI18nStore((s) => s.setSystemLocale);
  const attempt = useFeedbackStore((s) => s.nativeLanguageSyncAttempt);
  const queue = useRef(Promise.resolve());

  useEffect(() => {
    if (typeof window === "undefined") return;
    const onLanguageChange = () => setSystemLocale(detectSystemLocale());
    window.addEventListener("languagechange", onLanguageChange);
    return () => window.removeEventListener("languagechange", onLanguageChange);
  }, [setSystemLocale]);

  useEffect(() => {
    syncDocumentLocale(locale);
    let active = true;
    const feedback = useFeedbackStore.getState();
    feedback.setNativeLanguageSyncStatus(true);
    // Serialize IPC requests too: a slow previous request must not overwrite
    // the most recent language after its response has already been applied.
    queue.current = queue.current.then(async () => {
      if (!active) return;
      try {
        await desktopCall("SetLanguage", locale);
        if (active) feedback.setNativeLanguageSyncStatus(false);
      } catch (error) {
        if (active) feedback.setNativeLanguageSyncStatus(false, errorText(error));
      }
    });
    return () => { active = false; };
  }, [locale, attempt]);

  return null;
}
