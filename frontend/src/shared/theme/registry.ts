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
      variant: { zh: "雪霁", en: "Snow Storm" },
      canvas: "#f5f7fa", tabwell: "#eef1f6", ink: "#252d3b", accent: "#265da8",
      highlight: "#3975cd", primary: "#336bc0", onPrimary: "#fafdff",
      terminalBackground: "#eceff4",
      foreground: "#2e3440", cursor: "#434c5e", cursorAccent: "#eceff4",
      selection: "#d8dee9", selectionText: "#2e3440", activeMatch: "#85450e", ansi: nord,
    },
    dark: {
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
