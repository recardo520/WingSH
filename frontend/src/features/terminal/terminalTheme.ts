import type { ISearchOptions, SearchAddon } from "@xterm/addon-search";
import type { ITheme, Terminal } from "@xterm/xterm";
import type { Palette, ResolvedTheme } from "../../shared/theme/types";

export function terminalTheme(palette: Palette, mode: ResolvedTheme) {
  const { terminalBackground, foreground, cursor, cursorAccent, selection, selectionText, highlight } = palette;
  const theme: ITheme = {
    ...palette.ansi,
    background: terminalBackground,
    foreground,
    cursor,
    cursorAccent,
    selectionBackground: selection,
    selectionForeground: selectionText,
  };
  const decorations: NonNullable<ISearchOptions["decorations"]> = {
    matchBorder: palette.accent,
    matchOverviewRuler: highlight,
    activeMatchBackground: mode === "dark" ? palette.tabwell : terminalBackground,
    activeMatchBorder: palette.activeMatch,
    activeMatchColorOverviewRuler: palette.activeMatch,
  };
  // Keep ANSI colors intact for backgrounds. xterm adjusts low-contrast glyphs when drawing.
  return { theme, decorations, minimumContrastRatio: 4.5 };
}

export function updateTerminalTheme(
  term: Terminal,
  colors: ReturnType<typeof terminalTheme>,
  search: SearchAddon | null,
  query: string,
  caseSensitive = false,
) {
  term.options.theme = colors.theme;
  if (!search || !query) return;

  // Clearing the cached query lets findNext repaint the current match.
  // Restore the user's selection and viewport after the search.
  const selection = term.getSelectionPosition();
  const viewport = term.buffer.active.viewportY;
  search.clearDecorations();
  search.findNext(query, { caseSensitive, decorations: colors.decorations });
  if (selection) {
    const { start, end } = selection;
    term.select(start.x, start.y, (end.y - start.y) * term.cols + end.x - start.x);
  } else {
    term.clearSelection();
  }
  if (term.buffer.active.viewportY !== viewport) term.scrollToLine(viewport);
}
