import { getTheme, type ThemeId } from "./registry";
import type { Palette, ResolvedTheme } from "./types";

export function applyTheme({ themeId, resolvedTheme }: { themeId: ThemeId; resolvedTheme: ResolvedTheme }) {
  const root = document.documentElement;
  const palette: Palette = getTheme(themeId)[resolvedTheme];
  root.dataset.theme = resolvedTheme;
  root.dataset.themeId = themeId;
  root.style.colorScheme = resolvedTheme;
  root.style.setProperty("--bg-canvas", palette.canvas);
  root.style.setProperty("--bg-tabwell", palette.tabwell);
  root.style.setProperty("--bg-terminal", palette.terminalBackground);
  root.style.setProperty("--ansi-green", palette.ansi.green);
  root.style.setProperty("--ansi-blue", palette.ansi.blue);
  root.style.setProperty("--ansi-cyan", palette.ansi.cyan);
  root.style.setProperty("--ansi-yellow", palette.ansi.yellow);
  root.style.setProperty("--ansi-magenta", palette.ansi.magenta);
  root.style.setProperty("--ink", palette.ink);
  root.style.setProperty("--accent", palette.accent);
  root.style.setProperty("--highlight", palette.highlight);
  root.style.setProperty("--bg-primary", palette.primary);
  root.style.setProperty("--on-primary", palette.onPrimary);
}
