import { create } from "zustand";

export type LanguageMode = "system" | "zh-CN" | "en";
export type Locale = "zh-CN" | "en";

const STORAGE_KEY = "wingsh.language";

export function detectSystemLocale(): Locale {
  if (typeof navigator === "undefined") return "zh-CN";
  const candidates = Array.isArray(navigator.languages) && navigator.languages.length > 0
    ? navigator.languages
    : [navigator.language];
  for (const candidate of candidates) {
    const normalized = (candidate || "").trim().toLowerCase();
    if (!normalized) continue;
    return normalized.startsWith("zh") ? "zh-CN" : "en";
  }
  return "zh-CN";
}

export function readStoredLanguageMode(): LanguageMode {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (raw === "system" || raw === "zh-CN" || raw === "en") return raw;
  } catch {
    // Ignore storage errors in restricted WebViews.
  }
  return "system";
}

export function resolveLocale(mode: LanguageMode, systemLocale: Locale): Locale {
  return mode === "system" ? systemLocale : mode;
}

export function syncDocumentLocale(locale: Locale): void {
  if (typeof document === "undefined") return;
  document.documentElement.lang = locale;
  document.documentElement.dataset.locale = locale;
}

export interface I18nState {
  languageMode: LanguageMode;
  systemLocale: Locale;
  locale: Locale;
  setLanguageMode: (mode: LanguageMode) => void;
  setSystemLocale: (locale: Locale) => void;
}

const initialMode = readStoredLanguageMode();
const initialSystem = detectSystemLocale();
const initialLocale = resolveLocale(initialMode, initialSystem);
syncDocumentLocale(initialLocale);

export const useI18nStore = create<I18nState>((set) => ({
  languageMode: initialMode,
  systemLocale: initialSystem,
  locale: initialLocale,

  setLanguageMode: (mode) => {
    try {
      localStorage.setItem(STORAGE_KEY, mode);
    } catch {
      // Ignore storage errors in restricted WebViews.
    }
    set((state) => {
      const locale = resolveLocale(mode, state.systemLocale);
      syncDocumentLocale(locale);
      return { languageMode: mode, locale };
    });
  },

  setSystemLocale: (systemLocale) =>
    set((state) => {
      const locale = resolveLocale(state.languageMode, systemLocale);
      syncDocumentLocale(locale);
      return { systemLocale, locale };
    }),
}));

export function getLocale(): Locale {
  return useI18nStore.getState().locale;
}

export function isEnglish(): boolean {
  return getLocale() === "en";
}
