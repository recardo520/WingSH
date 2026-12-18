import { create } from "zustand";
import { getTheme, type ThemeId } from "../../../shared/theme/registry";
import type { ResolvedTheme, ThemeMode } from "../../../shared/theme/types";
export type { ResolvedTheme, ThemeMode } from "../../../shared/theme/types";

export const DEFAULT_TERM_FONT_SIZE = 13.5;
export const MIN_TERM_FONT_SIZE = 11;
export const MAX_TERM_FONT_SIZE = 22;

function readPreference(key: string) {
  try {
    return localStorage.getItem(key);
  } catch {
    return null;
  }
}

function readStoredThemeMode(): ThemeMode {
  const raw = readPreference("wingsh.themeMode");
  return raw === "light" || raw === "dark" ? raw : "system";
}

function savePreference(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
    return true;
  } catch {
    return false;
  }
}

function getSystemTheme(): ResolvedTheme {
  if (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function"
  ) {
    return window.matchMedia("(prefers-color-scheme: dark)").matches
      ? "dark"
      : "light";
  }
  return "dark";
}

function readStoredFontSize(): number {
  try {
    const raw = Number(localStorage.getItem("wingsh.termFontSize"));
    if (
      Number.isFinite(raw) &&
      raw >= MIN_TERM_FONT_SIZE &&
      raw <= MAX_TERM_FONT_SIZE
    ) {
      return Math.round(raw * 2) / 2;
    }
  } catch {
    // Ignore storage errors in restricted WebViews.
  }
  return DEFAULT_TERM_FONT_SIZE;
}

function readStoredWorkspaceId(): string {
  try {
    return localStorage.getItem("wingsh.workspaceID") ?? "";
  } catch {
    return "";
  }
}

export interface PreferencesState {
  themeMode: ThemeMode;
  themeId: ThemeId;
  themeSaveFailed: boolean;
  setThemeId: (id: ThemeId) => void;
  systemTheme: ResolvedTheme;
  resolvedTheme: ResolvedTheme;
  termFontSize: number;
  activeWorkspaceId: string;
  setThemeMode: (mode: ThemeMode) => void;
  setSystemTheme: (theme: ResolvedTheme) => void;
  adjustTermFontSize: (next: number) => void;
  setActiveWorkspaceId: (id: string) => void;
}

const initialMode = readStoredThemeMode();
const initialSystem = getSystemTheme();

export const usePreferencesStore = create<PreferencesState>((set) => ({
  themeMode: initialMode,
  themeId: getTheme(readPreference("wingsh.themeId")).id,
  themeSaveFailed: false,
  systemTheme: initialSystem,
  resolvedTheme: initialMode === "system" ? initialSystem : initialMode,
  termFontSize: readStoredFontSize(),
  activeWorkspaceId: readStoredWorkspaceId(),

  setThemeId: (themeId) => {
    const saved = savePreference("wingsh.themeId", themeId);
    set({ themeId, themeSaveFailed: !saved });
  },

  setThemeMode: (mode) => {
    const saved = savePreference("wingsh.themeMode", mode);
    set((s) => ({
      themeSaveFailed: !saved,
      themeMode: mode,
      resolvedTheme: mode === "system" ? s.systemTheme : mode,
    }));
  },

  setSystemTheme: (systemTheme) =>
    set((s) => ({
      systemTheme,
      resolvedTheme: s.themeMode === "system" ? systemTheme : s.themeMode,
    })),

  adjustTermFontSize: (next) => {
    const clamped = Math.max(
      MIN_TERM_FONT_SIZE,
      Math.min(MAX_TERM_FONT_SIZE, Math.round(next * 2) / 2),
    );
    try {
      localStorage.setItem("wingsh.termFontSize", String(clamped));
    } catch {
      // Ignore storage errors.
    }
    set({ termFontSize: clamped });
  },

  setActiveWorkspaceId: (id) => {
    try {
      localStorage.setItem("wingsh.workspaceID", id);
    } catch {
      // Ignore storage errors in restricted WebViews.
    }
    set({ activeWorkspaceId: id });
  },
}));
