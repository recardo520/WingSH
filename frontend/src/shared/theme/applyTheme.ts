import { getTheme, type ThemeId } from "./registry";
import { floatingTokens, type Palette, type ResolvedTheme } from "./types";

export function applyTheme({ themeId, resolvedTheme }: { themeId: ThemeId; resolvedTheme: ResolvedTheme }) {
  const root = document.documentElement;
  const palette: Palette = getTheme(themeId)[resolvedTheme];
  for (const [token, value] of Object.entries(palette.ui)) {
    root.style.setProperty("--" + token, value);
  }
  for (const token of floatingTokens) {
    // Resolve inherited colors at the root before overriding them on floating surfaces.
    root.style.setProperty("--floating-" + token, palette.floating?.[token] ?? "var(--" + token + ")");
  }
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
