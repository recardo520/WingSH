import type { Palette, ThemePreset } from "./types";

// ANSI indices 0–7 and 8–15 in terminal order.
type AnsiRow = [black: string, red: string, green: string, yellow: string, blue: string, magenta: string, cyan: string, white: string];

function ansi(normal: AnsiRow, bright: AnsiRow): Palette["ansi"] {
  const [black, red, green, yellow, blue, magenta, cyan, white] = normal;
  const [brightBlack, brightRed, brightGreen, brightYellow, brightBlue, brightMagenta, brightCyan, brightWhite] = bright;
  return { black, red, green, yellow, blue, magenta, cyan, white,
    brightBlack, brightRed, brightGreen, brightYellow, brightBlue, brightMagenta, brightCyan, brightWhite };
}

// Nord's Alacritty port defines one ANSI palette. Snow Storm supplies the light terminal background.
const nord = ansi(
  ["#3b4252", "#bf616a", "#a3be8c", "#ebcb8b", "#81a1c1", "#b48ead", "#88c0d0", "#e5e9f0"],
  ["#4c566a", "#bf616a", "#a3be8c", "#ebcb8b", "#81a1c1", "#b48ead", "#8fbcbb", "#eceff4"],
);

export const themes = [
  {
    id: "mountain-ink", zh: "远山青黛", en: "Mountain Ink",
    light: {
      floating: { "bg-field": "#edf1f8", "bg-sel": "#dce7f8", "ink-selected": "#3a5173" },
      ui: {
        "bg-rail": "#e2e9f4", "bg-rail-active": "#ccdafa", "bg-sidebar": "#edf2fa",
        "bg-sheet": "#fcfdff", "bg-table-head": "#eef2f9", "bg-field": "#edf2f9",
        "bg-sel": "#dce8fc", "bg-seg": "#e4ebf6", "bg-active-seg": "#fcfdff",
        "ink-2": "#39485f", "ink-3": "#53627b", "live": "#0e6855",
        "live-dot": "#11836b", "warn": "#864619", "danger": "#9d3038",
        "ink-selected": "#394f71", "accent-selected": "#244678", "bg-hover": "#244b8812",
        "line": "#20385b1c", "line-faint": "#20385b14", "line-strong": "#20385b35",
        "preview-path": "var(--ansi-blue)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "雾银与靛青", en: "Mist & Indigo" },
      canvas: "#f3f6fc", tabwell: "#e8eef8", ink: "#1b283f", accent: "#274f96",
      highlight: "#4b72be", primary: "#31599f", onPrimary: "#f8faff",
      terminalBackground: "#f7f9fe",
      foreground: "#29364a", cursor: "#375479", cursorAccent: "#f7f9fe",
      selection: "#c4d6f5", selectionText: "#1d2c44", activeMatch: "#885423",
      ansi: ansi(
        ["#29323d", "#ad3739", "#236550", "#885423", "#375479", "#844774", "#1c6577", "#d3dae0"],
        ["#606b77", "#c32732", "#087454", "#995416", "#305c94", "#8d3e83", "#006f83", "#f4f7fc"],
      ),
    },
    dark: {
      floating: { "bg-sel": "#3c4e66", "ink-selected": "#d0def0" },
      ui: {
        "bg-rail": "#161b23", "bg-rail-active": "#2b3e59", "bg-sidebar": "#1d232d",
        "bg-sheet": "#262e3b", "bg-table-head": "#242c38", "bg-field": "#1a2029",
        "bg-sel": "#2a3b54", "bg-seg": "#1b212b", "bg-active-seg": "#344156",
        "ink-2": "#c9d4e4", "ink-3": "#abb9cd", "live": "#82d0b8",
        "live-dot": "#64c2ad", "warn": "#ebb17e", "danger": "#ffa19e",
        "ink-selected": "#c5d6ee", "accent-selected": "#c0d7f8", "bg-hover": "#b8d6ff17",
        "line": "#c1d9ff1a", "line-faint": "#c1d9ff10", "line-strong": "#c1d9ff2e",
        "preview-path": "var(--ansi-blue)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "岩灰与银蓝", en: "Stone & Silver Blue" },
      canvas: "#202732", tabwell: "#1a202a", ink: "#e8edf6", accent: "#a4c8ff",
      highlight: "#83b0ef", primary: "#9fc5fa", onPrimary: "#192839",
      terminalBackground: "#1a2029",
      foreground: "#dbe0e6", cursor: "#9dbdea", cursorAccent: "#1a2029",
      selection: "#405574", selectionText: "#e4e7eb", activeMatch: "#f3cd9a",
      ansi: ansi(
        ["#17191c", "#e88d88", "#86c8b5", "#dbb38d", "#9dbdea", "#c8a2dc", "#92cbd9", "#dbe0e6"],
        ["#9099a6", "#ffa39c", "#9de2c9", "#f3cd9a", "#baccff", "#dec0ec", "#abe0eb", "#f3f5f7"],
      ),
    },
  },
  {
    id: "glacier", zh: "冰川蓝", en: "Glacier Blue",
    light: {
      floating: { "bg-sel": "#d0e9f6", "ink-selected": "#2e526b" },
      ui: {
        "bg-rail": "#deedf5", "bg-rail-active": "#bfe0f2", "bg-sidebar": "#eaf4fa",
        "bg-sheet": "#fbfdff", "bg-table-head": "#eaf3f9", "bg-field": "#eaf3f8",
        "bg-sel": "#d3ebfa", "bg-seg": "#dfeef6", "bg-active-seg": "#fcfeff",
        "ink-2": "#354f63", "ink-3": "#496379", "live": "#146345",
        "live-dot": "#087b54", "warn": "#8b4d0b", "danger": "#a62631",
        "ink-selected": "#30546e", "accent-selected": "#084e76", "bg-hover": "#14689314",
        "line": "#133e5c1c", "line-faint": "#133e5c12", "line-strong": "#133e5c35",
        "preview-path": "#306573", "preview-prompt": "#3c674b",
      },
      variant: { zh: "雪霁", en: "Snow Storm" },
      canvas: "#f1f8fc", tabwell: "#e6f0f7", ink: "#1d3043", accent: "#095d89",
      highlight: "#247eaa", primary: "#106b9b", onPrimary: "#fafdff",
      terminalBackground: "#eceff4",
      foreground: "#2e3440", cursor: "#434c5e", cursorAccent: "#eceff4",
      selection: "#d8dee9", selectionText: "#2e3440", activeMatch: "#85450e", ansi: nord,
    },
    dark: {
      floating: { "bg-field": "#233141", "bg-sel": "#2c4c64", "ink-selected": "#cfe7f5" },
      ui: {
        "bg-rail": "#192432", "bg-rail-active": "#294863", "bg-sidebar": "#202c3c",
        "bg-sheet": "#303f53", "bg-table-head": "#2a384a", "bg-field": "#1c2a3a",
        "bg-sel": "#2c465f", "bg-seg": "#1e2b3b", "bg-active-seg": "#38546c",
        "ink-2": "#c3d6e6", "ink-3": "#aac1d5", "live": "#88dfb9",
        "live-dot": "#62cfa1", "warn": "#f2bd78", "danger": "#ffb4b0",
        "ink-selected": "#c6e1f3", "accent-selected": "#b4e6ff", "bg-hover": "#a2ddff17",
        "line": "#b5e4ff1c", "line-faint": "#b5e4ff11", "line-strong": "#b5e4ff31",
        "preview-path": "#88c0d0", "preview-prompt": "#a3be8c",
      },
      variant: { zh: "极夜", en: "Polar Night" },
      canvas: "#263344", tabwell: "#1e2a39", ink: "#e7f2fb", accent: "#8ed5ff",
      highlight: "#70bfe7", primary: "#87d1fa", onPrimary: "#0c2c41",
      terminalBackground: "#2e3440",
      foreground: "#d8dee9", cursor: "#d8dee9", cursorAccent: "#2e3440",
      selection: "#4c566a", selectionText: "#d8dee9", activeMatch: "#f2bc76", ansi: nord,
    },
  },
  {
    id: "pine-dusk", zh: "松林暮色", en: "Pine Dusk",
    light: {
      ui: {
        "bg-rail": "#dfece5", "bg-rail-active": "#c3dfd1", "bg-sidebar": "#eaf2ed",
        "bg-sheet": "#fbfdfa", "bg-table-head": "#ebf3ed", "bg-field": "#ebf2ec",
        "bg-sel": "#d3e9dd", "bg-seg": "#e0ede5", "bg-active-seg": "#fcfefb",
        "ink-2": "#394f46", "ink-3": "#50665b", "live": "#105f52",
        "live-dot": "#087965", "warn": "#89411c", "danger": "#9e2b32",
        "ink-selected": "#335546", "accent-selected": "#17513c", "bg-hover": "#19573812",
        "line": "#173d2e1c", "line-faint": "#173d2e12", "line-strong": "#173d2e34",
        "preview-path": "var(--ansi-cyan)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "暖纸与松绿", en: "Paper & Pine" },
      canvas: "#f2f7f2", tabwell: "#e5efe8", ink: "#20362c", accent: "#1d6045",
      highlight: "#397f60", primary: "#256849", onPrimary: "#f8fcf9",
      terminalBackground: "#f6faf5",
      foreground: "#2c3f34", cursor: "#235f65", cursorAccent: "#f6faf5",
      selection: "#c1dece", selectionText: "#20362c", activeMatch: "#85476e",
      ansi: ansi(
        ["#29362c", "#ac3e31", "#356344", "#875716", "#486181", "#88476c", "#235f65", "#d6d8c9"],
        ["#676c5c", "#c23126", "#356f37", "#995310", "#375d95", "#93437f", "#086a71", "#f9f7ea"],
      ),
    },
    dark: {
      floating: { "bg-field": "#212e29", "bg-sel": "#3b4c43", "ink-selected": "#dceade" },
      ui: {
        "bg-rail": "#161f1c", "bg-rail-active": "#344a40", "bg-sidebar": "#1d2824",
        "bg-sheet": "#2d3b35", "bg-table-head": "#27342e", "bg-field": "#19241f",
        "bg-sel": "#33473d", "bg-seg": "#1b2722", "bg-active-seg": "#40554a",
        "ink-2": "#cbdad1", "ink-3": "#afc2b7", "live": "#89d9bb",
        "live-dot": "#6bd3aa", "warn": "#ffb58f", "danger": "#ffb0ab",
        "ink-selected": "#d0e3d7", "accent-selected": "#f6d7a7", "bg-hover": "#c2ecda17",
        "line": "#d3efdf1b", "line-faint": "#d3efdf11", "line-strong": "#d3efdf2f",
        "preview-path": "var(--ansi-yellow)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "松烟与琥珀", en: "Pine Smoke & Amber" },
      canvas: "#222e29", tabwell: "#1a2420", ink: "#eaf1eb", accent: "#edc38d",
      highlight: "#91bda6", primary: "#edbf85", onPrimary: "#312212",
      terminalBackground: "#1b2521",
      foreground: "#dfe9e0", cursor: "#e3bc82", cursorAccent: "#1b2521",
      selection: "#435f51", selectionText: "#edf5ed", activeMatch: "#a9d3ed",
      ansi: ansi(
        ["#1c1b18", "#ed9284", "#95c6a8", "#e3bc82", "#99b6dc", "#cf9ebf", "#9bbfc8", "#e1dbd0"],
        ["#a49c8c", "#ffaa9a", "#b4dfb7", "#e8a48a", "#b1cffa", "#e6b8d5", "#b2dbe1", "#f9f2e5"],
      ),
    },
  },
  {
    id: "wisteria-moon", zh: "紫藤月影", en: "Wisteria Moon",
    light: {
      ui: {
        "bg-rail": "#eae5f5", "bg-rail-active": "#dbcef4", "bg-sidebar": "#f1eefa",
        "bg-sheet": "#fdfcff", "bg-table-head": "#f2eefa", "bg-field": "#f1edf8",
        "bg-sel": "#e8defa", "bg-seg": "#ebe6f5", "bg-active-seg": "#fefdff",
        "ink-2": "#4f4362", "ink-3": "#655977", "live": "#146255",
        "live-dot": "#137766", "warn": "#8a431d", "danger": "#9c2945",
        "ink-selected": "#53446c", "accent-selected": "#593886", "bg-hover": "#683a9812",
        "line": "#4026591c", "line-faint": "#40265912", "line-strong": "#40265934",
        "preview-path": "var(--ansi-magenta)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "珍珠与木槿", en: "Pearl & Mauve" },
      canvas: "#f7f4fc", tabwell: "#eee9f7", ink: "#30263f", accent: "#674196",
      highlight: "#8662b6", primary: "#7149a3", onPrimary: "#fefbff",
      terminalBackground: "#faf8fe",
      foreground: "#3c334b", cursor: "#7b4d7c", cursorAccent: "#faf8fe",
      selection: "#dac9f3", selectionText: "#30263f", activeMatch: "#21665e",
      ansi: ansi(
        ["#352e39", "#a93850", "#226b62", "#974d40", "#4c598d", "#7b4d7c", "#256273", "#dcd5de"],
        ["#6d6473", "#bc2844", "#0b745a", "#a14d2a", "#435e9c", "#894083", "#056c7a", "#fcf6fa"],
      ),
    },
    dark: {
      floating: { "bg-field": "#282536", "bg-sel": "#4c4167", "ink-selected": "#e6dcf7" },
      ui: {
        "bg-rail": "#1c1928", "bg-rail-active": "#45395e", "bg-sidebar": "#242034",
        "bg-sheet": "#363049", "bg-table-head": "#2e2940", "bg-field": "#211d30",
        "bg-sel": "#43395b", "bg-seg": "#231f32", "bg-active-seg": "#514469",
        "ink-2": "#d8d0e8", "ink-3": "#bfb4d2", "live": "#8cd6c7",
        "live-dot": "#73c6b9", "warn": "#f5b68b", "danger": "#ffaabb",
        "ink-selected": "#dfd5f2", "accent-selected": "#e5d5ff", "bg-hover": "#ddcdff17",
        "line": "#e6d8ff1b", "line-faint": "#e6d8ff11", "line-strong": "#e6d8ff30",
        "preview-path": "var(--ansi-magenta)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "月岩与藤紫", en: "Moonstone & Lilac" },
      canvas: "#2a253a", tabwell: "#211e2e", ink: "#f0ecfa", accent: "#d0b6ff",
      highlight: "#b599e4", primary: "#c9a9f8", onPrimary: "#2c1945",
      terminalBackground: "#211d2f",
      foreground: "#e5dff2", cursor: "#c5b5f2", cursorAccent: "#211d2f",
      selection: "#584974", selectionText: "#f0ecfa", activeMatch: "#88cbbf",
      ansi: ansi(
        ["#1c1d23", "#f492a7", "#88cbbf", "#e7acae", "#a2c0ec", "#c5b5f2", "#90cbdc", "#e2dfeb"],
        ["#a39fb1", "#ffa9be", "#a2e3d3", "#ffc6b0", "#bad2ff", "#dec8ff", "#b1e0ef", "#f6f1fc"],
      ),
    },
  },
] as const satisfies readonly ThemePreset[];

export type ThemeId = typeof themes[number]["id"];

export function getTheme(id: string | null) {
  // Preview builds stored upstream palette names. Preserve the closest color family.
  if (id === "everforest") id = "pine-dusk";
  if (id === "catppuccin" || id === "rose-pine") id = "wisteria-moon";
  return themes.find((theme) => theme.id === id) ?? themes[0];
}
