import type { ISearchOptions } from "@xterm/addon-search";

export const DARK_XTERM_THEME = {
  // Match --bg-canvas so the terminal and its padded frame form one surface.
  background: "#141415",
  foreground: "#d9dfe9",
  cursor: "#a6c8ff",
  cursorAccent: "#141415",
  selectionBackground: "rgba(91, 156, 246, 0.30)",
  black: "#1b1d24",
  red: "#e56b6f",
  green: "#71d7b0",
  yellow: "#efc07f",
  blue: "#8db9ff",
  magenta: "#be9bf2",
  cyan: "#6ecae8",
  white: "#c8ceda",
  brightBlack: "#8e9bb0",
  brightRed: "#f28b82",
  brightGreen: "#7ce3b8",
  brightYellow: "#f5cc6c",
  brightBlue: "#8dbbfa",
  brightMagenta: "#d2b6f9",
  brightCyan: "#8ddaf2",
  brightWhite: "#f4f6fa",
};

export const LIGHT_XTERM_THEME = {
  background: "#ffffff",
  foreground: "#181a1f",
  cursor: "#2563eb",
  cursorAccent: "#ffffff",
  selectionBackground: "rgba(37, 99, 235, 0.20)",
  black: "#181a1f",
  red: "#c81e1e",
  green: "#15803d",
  yellow: "#a16207",
  blue: "#1d4ed8",
  magenta: "#7e22ce",
  cyan: "#0e7490",
  white: "#64748b",
  brightBlack: "#6b7280",
  brightRed: "#dc2626",
  brightGreen: "#16a34a",
  brightYellow: "#ca8a04",
  brightBlue: "#2563eb",
  brightMagenta: "#9333ea",
  brightCyan: "#0891b2",
  brightWhite: "#111318",
};

export const DARK_SEARCH_DECORATIONS: NonNullable<ISearchOptions["decorations"]> = {
  matchBackground: "#2f374d",
  matchBorder: "#5b9cf6",
  matchOverviewRuler: "#5b9cf6",
  activeMatchBackground: "#e5a93c",
  activeMatchBorder: "#f5c26b",
  activeMatchColorOverviewRuler: "#e5a93c",
};

export const LIGHT_SEARCH_DECORATIONS: NonNullable<ISearchOptions["decorations"]> = {
  matchBackground: "#dbeafe",
  matchBorder: "#3b82f6",
  matchOverviewRuler: "#3b82f6",
  activeMatchBackground: "#fde68a",
  activeMatchBorder: "#d97706",
  activeMatchColorOverviewRuler: "#d97706",
};
