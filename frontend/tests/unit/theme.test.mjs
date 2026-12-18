import assert from 'node:assert/strict';
import { test } from 'node:test';
import { getTheme, themes } from '../../src/shared/theme/registry.ts';
import { terminalTheme } from '../../src/features/terminal/terminalTheme.ts';

function luminance(hex) {
  assert.match(hex, /^#[0-9a-f]{6}$/i);
  const [r, g, b] = hex.slice(1).match(/../g).map(pair => {
    const v = parseInt(pair, 16) / 255;
    return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function readable(fg, bg, label) {
  const a = luminance(fg), b = luminance(bg);
  const ratio = (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
  assert.ok(ratio >= 4.5, label + ' contrast ' + ratio.toFixed(2));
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
      for (const bg of [palette.canvas, palette.tabwell]) {
        readable(palette.ink, bg, label + ' text');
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
