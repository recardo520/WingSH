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
      floating: { "bg-field": "#f1f3f6", "bg-sel": "#dbe5f3", "ink-selected": "#40566f" },
      ui: {
        "bg-rail": "#e6e8eb", "bg-rail-active": "#d6dce4", "bg-sidebar": "#eeeff1",
        "bg-sheet": "#fafbfc", "bg-table-head": "#f0f1f2", "bg-field": "#f0f1f3",
        "bg-sel": "#dbe2ea", "bg-seg": "#e6e9ec", "bg-active-seg": "#fbfbfc",
        "ink-2": "#414c59", "ink-3": "#5b6471", "live": "#185b4d",
        "live-dot": "#1b7b6b", "warn": "#864619", "danger": "#9d3038",
        "ink-selected": "#495969", "accent-selected": "#29466e", "bg-hover": "#201f2a13",
        "line": "#22202817", "line-faint": "#22202810", "line-strong": "#22202827",
        "preview-path": "var(--ansi-blue)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "雾银与靛青", en: "Mist & Indigo" },
      canvas: "#f5f6f6", tabwell: "#ebedf0", ink: "#232a33", accent: "#3a5680",
      highlight: "#506c94", primary: "#344e75", onPrimary: "#f7f9fc",
      terminalBackground: "#f0f2f3",
      foreground: "#303944", cursor: "#375479", cursorAccent: "#f0f2f3",
      selection: "#bacde3", selectionText: "#232a33", activeMatch: "#885423",
      ansi: ansi(
        ["#29323d", "#ad3739", "#236550", "#885423", "#375479", "#844774", "#1c6577", "#d3dae0"],
        ["#606b77", "#c32732", "#087454", "#995416", "#305c94", "#8d3e83", "#006f83", "#f4f7fc"],
      ),
    },
    dark: {
      floating: { "bg-field": "#252a30", "bg-sel": "#3c4e66", "ink-selected": "#d0def0", "bg-sheet": "#2d3137", "ink-3": "#afbac7", "bg-footer-bar": "#2a2e34" },
      ui: {
        "bg-rail": "#1c1e20", "bg-rail-active": "#34393f", "bg-sidebar": "#222426",
        "bg-sheet": "#34373a", "bg-table-head": "#282b2e", "bg-field": "#212325",
        "bg-sel": "#383f48", "bg-seg": "#1e2022", "bg-active-seg": "#3c4146",
        "ink-2": "#c8cdd3", "ink-3": "#a6aeb8", "live": "#82d0b8",
        "live-dot": "#64c2ad", "warn": "#ebb17e", "danger": "#ffa19e",
        "ink-selected": "#bdc7d2", "accent-selected": "#c0d7f8", "bg-hover": "#fffdfb14",
        "line": "#fffdfb14", "line-faint": "#fffdfb0e", "line-strong": "#fffdfb24",
        "preview-path": "var(--ansi-blue)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "岩灰与银蓝", en: "Stone & Silver Blue" },
      canvas: "#242628", tabwell: "#202224", ink: "#e4e7eb", accent: "#a0bde4",
      highlight: "#87a6d5", primary: "#a7bbd5", onPrimary: "#192839",
      terminalBackground: "#212325",
      foreground: "#dbe0e6", cursor: "#9dbdea", cursorAccent: "#212325",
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
      floating: { "bg-sel": "#d5e5fa", "ink-selected": "#354f71" },
      ui: {
        "bg-rail": "#e9edf3", "bg-rail-active": "#d7e3f3", "bg-sidebar": "#eff2f7",
        "bg-sheet": "#fafbfd", "bg-table-head": "#f0f3f7", "bg-field": "#f0f3f7",
        "bg-sel": "#dfeaf9", "bg-seg": "#e7ecf2", "bg-active-seg": "#fcfdff",
        "ink-2": "#3e4c60", "ink-3": "#596679", "live": "#16694c",
        "live-dot": "#22a071", "warn": "#8b4d0b", "danger": "#ad2631",
        "ink-selected": "var(--ink-2)", "accent-selected": "var(--accent)", "bg-hover": "#48659016",
        "line": "#3445661b", "line-faint": "#34456611", "line-strong": "#223d631f",
        "preview-path": "#306573", "preview-prompt": "#3c674b",
      },
      variant: { zh: "雪霁", en: "Snow Storm" },
      canvas: "#f5f7fa", tabwell: "#eef1f6", ink: "#252d3b", accent: "#265da8",
      highlight: "#3975cd", primary: "#336bc0", onPrimary: "#fafdff",
      terminalBackground: "#eceff4",
      foreground: "#2e3440", cursor: "#434c5e", cursorAccent: "#eceff4",
      selection: "#d8dee9", selectionText: "#2e3440", activeMatch: "#85450e", ansi: nord,
    },
    dark: {
      floating: { "bg-field": "#252c39", "bg-sel": "#394e6a", "ink-selected": "#d0def3" },
      ui: {
        "bg-rail": "#1b212c", "bg-rail-active": "#2a384e", "bg-sidebar": "#1f2632",
        "bg-sheet": "#2d3544", "bg-table-head": "#252e3c", "bg-field": "#1d2430",
        "bg-sel": "#33445d", "bg-seg": "#1c2330", "bg-active-seg": "#354052",
        "ink-2": "#c1ccdc", "ink-3": "#a4b0c2", "live": "#83d4b0",
        "live-dot": "#62cfa1", "warn": "#f2bd78", "danger": "#ffaba7",
        "ink-selected": "var(--ink-2)", "accent-selected": "var(--accent)", "bg-hover": "#b1c8ee16",
        "line": "#bacfee1b", "line-faint": "#bacfee10", "line-strong": "#a2b9de24",
        "preview-path": "#88c0d0", "preview-prompt": "#a3be8c",
      },
      variant: { zh: "极夜", en: "Polar Night" },
      canvas: "#222936", tabwell: "#1e2531", ink: "#e2e8f0", accent: "#9bc6ff",
      highlight: "#86b4f4", primary: "#90bafa", onPrimary: "#142946",
      terminalBackground: "#2e3440",
      foreground: "#d8dee9", cursor: "#d8dee9", cursorAccent: "#2e3440",
      selection: "#4c566a", selectionText: "#d8dee9", activeMatch: "#f2bc76", ansi: nord,
    },
  },
  {
    id: "pine-dusk", zh: "松林暮色", en: "Pine Dusk",
    light: {
      ui: {
        "bg-rail": "#e9e9df", "bg-rail-active": "#d8dfd2", "bg-sidebar": "#f0f0e7",
        "bg-sheet": "#fcfbf4", "bg-table-head": "#f4f3eb", "bg-field": "#f2f1e9",
        "bg-sel": "#dae5d4", "bg-seg": "#e9e9df", "bg-active-seg": "#fdfcf5",
        "ink-2": "#434f46", "ink-3": "#5d655f", "live": "#165b4a",
        "live-dot": "#197969", "warn": "#89411c", "danger": "#9a3029",
        "ink-selected": "#49594d", "accent-selected": "#2d5739", "bg-hover": "#201f2a13",
        "line": "#22202817", "line-faint": "#22202810", "line-strong": "#22202827",
        "preview-path": "var(--ansi-cyan)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "暖纸与松绿", en: "Paper & Pine" },
      canvas: "#f8f7ef", tabwell: "#efeee6", ink: "#2b352f", accent: "#396044",
      highlight: "#98662e", primary: "#4d723e", onPrimary: "#fcfbf2",
      terminalBackground: "#f5f3e9",
      foreground: "#354039", cursor: "#235f65", cursorAccent: "#f5f3e9",
      selection: "#c6d9bd", selectionText: "#2b352f", activeMatch: "#85476e",
      ansi: ansi(
        ["#29362c", "#ac3e31", "#356344", "#875716", "#486181", "#88476c", "#235f65", "#d6d8c9"],
        ["#676c5c", "#c23126", "#356f37", "#995310", "#375d95", "#93437f", "#086a71", "#f9f7ea"],
      ),
    },
    dark: {
      floating: { "bg-field": "#302e2b", "bg-sel": "#5b4b36", "ink-selected": "#e2d6c2" },
      ui: {
        "bg-rail": "#211f1d", "bg-rail-active": "#3b3831", "bg-sidebar": "#262522",
        "bg-sheet": "#3b3935", "bg-table-head": "#302e2a", "bg-field": "#262421",
        "bg-sel": "#454037", "bg-seg": "#24221f", "bg-active-seg": "#433f39",
        "ink-2": "#d4ccbf", "ink-3": "#b6afa3", "live": "#91cfb4",
        "live-dot": "#7cc5a9", "warn": "#f7ae91", "danger": "#ffa69e",
        "ink-selected": "#d0c7b7", "accent-selected": "#f0cc95", "bg-hover": "#fffdfb14",
        "line": "#fffdfb14", "line-faint": "#fffdfb0e", "line-strong": "#fffdfb24",
        "preview-path": "var(--ansi-yellow)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "烟褐与琥珀", en: "Smoke & Amber" },
      canvas: "#2b2926", tabwell: "#242320", ink: "#eee8dd", accent: "#e0b779",
      highlight: "#daad68", primary: "#d4a667", onPrimary: "#2d2114",
      terminalBackground: "#272623",
      foreground: "#e1dbd0", cursor: "#e3bc82", cursorAccent: "#272623",
      selection: "#5e4b35", selectionText: "#eee8dd", activeMatch: "#a9d3ed",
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
        "bg-rail": "#ece9e9", "bg-rail-active": "#dfd9e3", "bg-sidebar": "#f1efee",
        "bg-sheet": "#fcfafa", "bg-table-head": "#f4f1f0", "bg-field": "#f2efef",
        "bg-sel": "#e7dfea", "bg-seg": "#ebe7e8", "bg-active-seg": "#fdfbfb",
        "ink-2": "#534958", "ink-3": "#6b606c", "live": "#145c51",
        "live-dot": "#237c71", "warn": "#8a431d", "danger": "#9c2945",
        "ink-selected": "#594d61", "accent-selected": "#683d6f", "bg-hover": "#201f2a13",
        "line": "#22202817", "line-faint": "#22202810", "line-strong": "#22202827",
        "preview-path": "var(--ansi-magenta)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "珍珠与木槿", en: "Pearl & Mauve" },
      canvas: "#f8f5f4", tabwell: "#f0edec", ink: "#332d39", accent: "#78517b",
      highlight: "#91658e", primary: "#805680", onPrimary: "#fffbfc",
      terminalBackground: "#f6f3f2",
      foreground: "#423847", cursor: "#7b4d7c", cursorAccent: "#f6f3f2",
      selection: "#dac8e6", selectionText: "#332d39", activeMatch: "#21665e",
      ansi: ansi(
        ["#352e39", "#a93850", "#226b62", "#974d40", "#4c598d", "#7b4d7c", "#256273", "#dcd5de"],
        ["#6d6473", "#bc2844", "#0b745a", "#a14d2a", "#435e9c", "#894083", "#056c7a", "#fcf6fa"],
      ),
    },
    dark: {
      floating: { "bg-field": "#303139", "bg-sel": "#564d69", "ink-selected": "#e2dcee" },
      ui: {
        "bg-rail": "#222328", "bg-rail-active": "#3b3b47", "bg-sidebar": "#28292e",
        "bg-sheet": "#3b3c44", "bg-table-head": "#303137", "bg-field": "#27282e",
        "bg-sel": "#424250", "bg-seg": "#24252b", "bg-active-seg": "#454550",
        "ink-2": "#d4d2df", "ink-3": "#b6b4c1", "live": "#8cd6c7",
        "live-dot": "#73c6b9", "warn": "#f5b68b", "danger": "#ffaabb",
        "ink-selected": "#d1cddd", "accent-selected": "#e0d6ff", "bg-hover": "#fffdfb14",
        "line": "#fffdfb14", "line-faint": "#fffdfb0e", "line-strong": "#fffdfb24",
        "preview-path": "var(--ansi-magenta)", "preview-prompt": "var(--ansi-green)",
      },
      variant: { zh: "月岩与藤紫", en: "Moonstone & Lilac" },
      canvas: "#2b2c32", tabwell: "#25262b", ink: "#edeaf3", accent: "#c6b9f3",
      highlight: "#ad9bdc", primary: "#bca9e3", onPrimary: "#2c2141",
      terminalBackground: "#28292f",
      foreground: "#e2dfeb", cursor: "#c5b5f2", cursorAccent: "#28292f",
      selection: "#574d6e", selectionText: "#edeaf3", activeMatch: "#88cbbf",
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
