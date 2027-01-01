import assert from 'node:assert/strict';
import { test } from 'node:test';
import { getTheme, themes } from '../../src/shared/theme/registry.ts';
import { terminalTheme } from '../../src/features/terminal/terminalTheme.ts';

function rgb(hex) {
  assert.match(hex, /^#[0-9a-f]{6}$/i);
  return hex.slice(1).match(/../g).map(pair => parseInt(pair, 16));
}

function luminance(hex) {
  const [r, g, b] = rgb(hex).map(channel => {
    const v = channel / 255;
    return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function readable(fg, bg, label, minimum = 4.5) {
  const a = luminance(fg), b = luminance(bg);
  const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
  assert.ok(ratio >= minimum, label + ' contrast ' + ratio.toFixed(2));
}

test('theme IDs are unique and missing or unknown preferences preserve the default', () => {
  assert.deepEqual(themes.map(t => t.id), ['mountain-ink', 'glacier', 'pine-dusk', 'wisteria-moon']);
  for (const id of [null, '', 'unknown', 'constructor']) assert.equal(getTheme(id).id, 'mountain-ink');
});

test('previous color preferences resolve to the closest current family', () => {
  assert.equal(getTheme('everforest').id, 'pine-dusk');
  assert.equal(getTheme('catppuccin').id, 'wisteria-moon');
  assert.equal(getTheme('rose-pine').id, 'wisteria-moon');
});

test('Mountain Ink raises dark panels without losing the blue of the canvas', () => {
  const { terminalBackground, canvas, ui } = getTheme('mountain-ink').dark;
  const sheet = ui['bg-sheet'];
  const [canvasRed, , canvasBlue] = rgb(canvas);
  const [sheetRed, , sheetBlue] = rgb(sheet);
  assert.ok(sheetBlue - sheetRed >= canvasBlue - canvasRed, `${sheet} loses the blue tint of ${canvas}`);
  assert.ok(luminance(canvas) > luminance(terminalBackground));
});

test('raised panels stay brighter than the workspace and follow its tint', () => {
  for (const preset of themes) {
    for (const mode of ['light', 'dark']) {
      const { canvas, ui } = preset[mode];
      const label = preset.id + ' ' + mode;
      assert.ok(luminance(ui['bg-sheet']) > luminance(canvas), label + ' panel');
      const base = rgb(canvas);
      const dominant = base.indexOf(Math.max(...base));
      for (const key of ['bg-sheet', 'bg-sidebar', 'bg-field', 'bg-sel']) {
        const color = rgb(ui[key]);
        assert.equal(color[dominant], Math.max(...color), label + ' ' + key + ' tint');
      }
    }
  }
});

test('navigation, status and selected rows remain legible on their own surfaces', () => {
  for (const preset of themes) {
    for (const mode of ['light', 'dark']) {
      const { ui, floating, accent } = preset[mode];
      const label = preset.id + ' ' + mode;
      readable(accent, ui['bg-rail-active'], label + ' active navigation');
      readable(ui['live-dot'], ui['bg-rail-active'], label + ' online indicator', 3);
      readable(ui['accent-selected'], ui['bg-active-seg'], label + ' active segment');
      for (const key of ['bg-rail', 'bg-sidebar', 'bg-field', 'bg-seg', 'bg-table-head', 'bg-sel']) {
        readable(ui['ink-3'], ui[key], label + ' secondary text on ' + key);
      }
      for (const key of ['live', 'warn', 'danger']) {
        readable(ui[key], ui['bg-sel'], label + ' selected ' + key);
      }
      for (const surface of [ui, { ...ui, ...floating }]) {
        readable(surface['ink-selected'], surface['bg-sel'], label + ' selected text');
        readable(surface['accent-selected'], surface['bg-sel'], label + ' selected title');
      }
    }
  }
});

test('Glacier keeps the Nord terminal background independent of the workspace', () => {
  const glacier = getTheme('glacier');
  for (const [mode, background] of [['light', '#eceff4'], ['dark', '#2e3440']]) {
    const palette = glacier[mode];
    assert.equal(terminalTheme(palette, mode).theme.background, background);
  }
});

test('each preset has readable text, accents and terminal colors in both modes', () => {
  for (const preset of themes) {
    assert.equal(getTheme(preset.id), preset);
    for (const mode of ['light', 'dark']) {
      const palette = preset[mode];
      const label = preset.id + ' ' + mode;
      const { theme, decorations, minimumContrastRatio } = terminalTheme(palette, mode);
      assert.notEqual(palette.canvas, palette.terminalBackground);
      assert.equal(theme.background, palette.terminalBackground);
      assert.equal(theme.foreground, palette.foreground);
      assert.equal(theme.cursor, palette.cursor);
      assert.equal(decorations.matchBorder, palette.accent);
      readable(palette.onPrimary, palette.primary, label + ' button');
      for (const bg of [palette.canvas, palette.tabwell, palette.ui['bg-sheet']]) {
        readable(palette.ink, bg, label + ' text');
        readable(palette.ui['ink-3'], bg, label + ' secondary text');
        readable(palette.accent, bg, label + ' accent');
      }
      readable(theme.foreground, theme.background, label + ' terminal');
      readable(theme.cursor, theme.background, label + ' cursor');
      readable(theme.cursorAccent, theme.cursor, label + ' block cursor text');
      readable(theme.selectionForeground, theme.selectionBackground, label + ' selection');
      readable(theme.foreground, decorations.activeMatchBackground, label + ' search');
      assert.notEqual(decorations.activeMatchBorder, decorations.matchBorder);
      readable(decorations.activeMatchBorder, theme.background, label + ' current match');
      readable(decorations.matchBorder, theme.background, label + ' other matches');
      // Keep all 16 ANSI entries verbatim, including low contrast background colors.
      assert.equal(minimumContrastRatio, 4.5);
      assert.equal(Object.keys(palette.ansi).length, 16);
      for (const [key, color] of Object.entries(palette.ansi)) {
        assert.match(color, /^#[0-9a-f]{6}$/i);
        assert.equal(theme[key], color, label + ' ' + key);
      }
    }
  }
});
