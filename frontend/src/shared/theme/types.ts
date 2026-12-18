export type ResolvedTheme = "light" | "dark";
export type ThemeMode = "system" | ResolvedTheme;

type AnsiColor = "black" | "red" | "green" | "yellow" | "blue" | "magenta" | "cyan" | "white";
type AnsiPalette = Record<AnsiColor | `bright${Capitalize<AnsiColor>}`, string>;

export interface Palette {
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
