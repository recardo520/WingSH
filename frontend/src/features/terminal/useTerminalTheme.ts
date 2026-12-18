import { useLayoutEffect, useMemo, useRef, type RefObject } from "react";
import type { SearchAddon } from "@xterm/addon-search";
import type { Terminal } from "@xterm/xterm";
import { usePreferencesStore } from "../../app/state/stores/preferencesStore";
import { getTheme } from "../../shared/theme/registry";
import { terminalTheme, updateTerminalTheme } from "./terminalTheme";

export function useTerminalTheme(
  term: RefObject<Terminal | null>,
  search: RefObject<SearchAddon | null>,
  activeQuery: string,
  caseSensitive = false,
) {
  const id = usePreferencesStore((s) => s.themeId);
  const mode = usePreferencesStore((s) => s.resolvedTheme);
  const colors = useMemo(() => terminalTheme(getTheme(id)[mode], mode), [id, mode]);
  const current = useRef(colors);

  // Repaint the current search in place only when the palette changes.
  useLayoutEffect(() => {
    if (current.current === colors) return;
    current.current = colors;
    if (term.current) {
      updateTerminalTheme(term.current, colors, search.current, activeQuery, caseSensitive);
    }
  }, [colors, term, search, activeQuery, caseSensitive]);

  return current;
}
