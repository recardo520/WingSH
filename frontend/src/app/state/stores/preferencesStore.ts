import { create } from "zustand";

export const DEFAULT_TERM_FONT_SIZE = 13.5;
export const MIN_TERM_FONT_SIZE = 11;
export const MAX_TERM_FONT_SIZE = 22;

export type ThemeMode = "system" | "light" | "dark";
export type ResolvedTheme = "light" | "dark";

function readStoredThemeMode(): ThemeMode {
  try {
    const raw = localStorage.getItem("wingsh.themeMode");
    if (raw === "light" || raw === "dark" || raw === "system") return raw;
  } catch {
    // Ignore storage errors in restricted WebViews.
  }
  return "system";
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
  systemTheme: initialSystem,
  resolvedTheme: initialMode === "system" ? initialSystem : initialMode,
  termFontSize: readStoredFontSize(),
  activeWorkspaceId: readStoredWorkspaceId(),

  setThemeMode: (mode) => {
    try {
      localStorage.setItem("wingsh.themeMode", mode);
    } catch {
      // Ignore storage errors.
    }
    set((s) => ({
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
