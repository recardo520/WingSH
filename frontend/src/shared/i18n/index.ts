import { useCallback, useState } from "react";
import {
  detectSystemLocale,
  getLocale,
  isEnglish,
  readStoredLanguageMode,
  resolveLocale,
  syncDocumentLocale,
  useI18nStore,
  type I18nState,
  type LanguageMode,
  type Locale,
} from "./store.ts";
import {
  formatDateLocale,
  formatTemplate,
  tr,
  translateBackendText,
  translateRiskMessage,
  type TranslationVars,
  message,
  backendMessage,
  renderMessage,
  type DisplayMessage,
} from "./translate.ts";

export {
  detectSystemLocale,
  formatDateLocale,
  formatTemplate,
  getLocale,
  isEnglish,
  readStoredLanguageMode,
  resolveLocale,
  syncDocumentLocale,
  tr,
  translateBackendText,
  translateRiskMessage,
  useI18nStore,
  type I18nState,
  type LanguageMode,
  type Locale,
  type TranslationVars,
  message,
  backendMessage,
  renderMessage,
  type DisplayMessage,
};

export function useMessageState(initial: DisplayMessage = "") {
  const locale = useLocale();
  const [value, setValue] = useState<DisplayMessage>(initial);
  return [renderMessage(value, locale), setValue] as const;
}

export function useLocale(): Locale {
  return useI18nStore((s) => s.locale);
}

export function useI18n() {
  const locale = useI18nStore((s) => s.locale);
  const languageMode = useI18nStore((s) => s.languageMode);
  const setLanguageMode = useI18nStore((s) => s.setLanguageMode);

  const t = useCallback(
    (zh: string, en: string, vars?: TranslationVars): string =>
      formatTemplate(locale === "en" ? en : zh, vars),
    [locale],
  );

  return {
    locale,
    languageMode,
    setLanguageMode,
    isEn: locale === "en",
    t,
  };
}
