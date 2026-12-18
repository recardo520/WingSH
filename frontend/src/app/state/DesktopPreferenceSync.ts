import { useEffect, useLayoutEffect, useRef } from "react";
import { desktopCall, errorText, isWindows } from "../../api";
import { applyTheme } from "../../shared/theme/applyTheme";
import { getTheme } from "../../shared/theme/registry";
import { message, detectSystemLocale, syncDocumentLocale, useI18nStore } from "../../shared/i18n";
import { useFeedbackStore } from "./stores/feedbackStore";
import { usePreferencesStore } from "./stores/preferencesStore";

export function ThemeSyncEffect() {
  const resolvedTheme = usePreferencesStore((s) => s.resolvedTheme);
  const themeId = usePreferencesStore((s) => s.themeId);
  const themeSaveFailed = usePreferencesStore((s) => s.themeSaveFailed);
  const systemTheme = usePreferencesStore((s) => s.systemTheme);
  const setSystemTheme = usePreferencesStore((s) => s.setSystemTheme);
  const titleBarQueue = useRef(Promise.resolve());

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

  useLayoutEffect(() => {
    applyTheme({ themeId, resolvedTheme });
  }, [themeId, resolvedTheme]);

  useEffect(() => {
    if (themeSaveFailed) {
      useFeedbackStore.getState().pushToast(message(
        "外观已更改，但无法保存。重启后可能恢复原设置。",
        "Appearance changed but could not be saved. It may revert on restart.",
      ), "warn");
    }
  }, [themeSaveFailed, themeId, resolvedTheme]);

  useEffect(() => {
    if (!isWindows) return;
    // Wails reapplies the OS theme on system changes, even in manual mode.
    const contrast = window.matchMedia("(forced-colors: active)");
    let active = true;
    const syncTitleBar = () => {
      titleBarQueue.current = titleBarQueue.current.then(async () => {
        if (!active) return;
        try {
          const palette = getTheme(themeId)[resolvedTheme];
          await desktopCall("SetTitleBarTheme", resolvedTheme === "dark", palette.tabwell, palette.ink);
        } catch (error) {
          console.warn("Could not sync the Windows title bar", errorText(error));
        }
      });
    };
    syncTitleBar();
    contrast.addEventListener("change", syncTitleBar);
    return () => {
      active = false;
      contrast.removeEventListener("change", syncTitleBar);
    };
  }, [themeId, resolvedTheme, systemTheme]);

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
