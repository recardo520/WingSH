export type ResolvedTheme = "light" | "dark";
export type ThemeMode = "system" | ResolvedTheme;

type AnsiColor = "black" | "red" | "green" | "yellow" | "blue" | "magenta" | "cyan" | "white";
type AnsiPalette = Record<AnsiColor | `bright${Capitalize<AnsiColor>}`, string>;

type SurfaceToken =
  | "bg-rail" | "bg-rail-active" | "bg-sidebar" | "bg-sheet" | "bg-table-head"
  | "bg-field" | "bg-sel" | "bg-seg" | "bg-active-seg" | "ink-2"
  | "ink-3" | "live" | "live-dot" | "warn" | "danger"
  | "ink-selected" | "accent-selected" | "bg-hover" | "line" | "line-faint"
  | "line-strong" | "preview-path" | "preview-prompt";

export const floatingTokens = ["bg-sel", "ink-selected", "bg-field", "bg-sheet", "ink-3", "bg-footer-bar"] as const;

export interface Palette {
  floating?: Partial<Record<typeof floatingTokens[number], string>>;
  ui: Record<SurfaceToken, string>;
  variant: { zh: string; en: string };
  canvas: string;
  tabwell: string;
  ink: string;
  accent: string;
  highlight: string;
  primary: string;
  onPrimary: string;
  terminalBackground: string;
  foreground: string;
  cursor: string;
  cursorAccent: string;
  selection: string;
  selectionText: string;
  activeMatch: string;
  ansi: AnsiPalette;
}

export interface ThemePreset {
  id: string;
  zh: string;
  en: string;
  light: Palette;
  dark: Palette;
}
