import assert from 'node:assert/strict';
import test from 'node:test';

import {
  CUSTOM_COLOR_PALETTE,
  DEFAULT_APPEARANCE_SETTINGS,
  INTERFACE_FONT_DEFAULT,
  INTERFACE_FONT_SYSTEM,
  MONO_FONT_DEFAULT,
  PALETTE_COLUMNS,
  buildInterfaceFontStack,
  buildMonoFontStack,
  computeCustomAccentTokens,
  contrastRatio,
  getAvailableInterfaceFonts,
  getAvailableMonoFonts,
  isCustomAccent,
  isDefaultAppearanceSettings,
  normalizeAppearanceSettings,
  normalizeTextSize,
  parseHexColor,
  parseStoredAppearanceSettings,
  resolveAvailableFont,
  stepTextSize,
} from './appearanceSettings.ts';

test('normalizeAppearanceSettings defaults to green accent and IBM Plex Sans while rejecting invalid values', () => {
  assert.equal(DEFAULT_APPEARANCE_SETTINGS.accent, 'green');
  assert.equal(DEFAULT_APPEARANCE_SETTINGS.interfaceFont, 'IBM Plex Sans');
  assert.equal(DEFAULT_APPEARANCE_SETTINGS.monoFont, 'system');

  const invalid = normalizeAppearanceSettings({
    accent: 'invalid' as 'green',
    interfaceFont: 'Inter"; color: red',
    monoFont: 'JetBrains Mono',
    textSize: 125,
    logFontSize: 4,
  });
  assert.equal(invalid.accent, 'green');
  assert.equal(invalid.interfaceFont, 'Inter color: red');
  assert.equal(invalid.monoFont, 'JetBrains Mono');
  assert.equal(invalid.textSize, 125);
  assert.equal(invalid.logFontSize, 11);

  const custom = normalizeAppearanceSettings({ accent: '#E11D48' });
  assert.equal(custom.accent, '#e11d48');
  assert.equal(isCustomAccent(custom.accent), true);
  assert.equal(parseHexColor('f60'), '#ff6600');
  assert.equal(parseHexColor('#zzzzzz'), null);
  assert.equal(normalizeTextSize(133), 100);
  assert.equal(normalizeTextSize(150), 150);
});

test('computeCustomAccentTokens guarantees readable WCAG AA contrast on both light and dark surfaces', () => {
  assert.equal(CUSTOM_COLOR_PALETTE.length, PALETTE_COLUMNS * 5);

  const brightOnLight = computeCustomAccentTokens('#fff176', false);
  assert.ok(contrastRatio(brightOnLight.primary, '#ffffff') >= 4.5);
  assert.ok(contrastRatio(brightOnLight.primary, brightOnLight.primaryForeground) >= 4.5);

  const darkOnDark = computeCustomAccentTokens('#0f172a', true);
  assert.ok(contrastRatio(darkOnDark.primary, '#212227') >= 4.5);
  assert.ok(contrastRatio(darkOnDark.primary, darkOnDark.primaryForeground) >= 4.5);
});

test('buildInterfaceFontStack and buildMonoFontStack handle bundled IBM Plex Sans default, true system stack, and custom fonts', () => {
  assert.equal(buildInterfaceFontStack(INTERFACE_FONT_DEFAULT), null);
  assert.equal(buildMonoFontStack(MONO_FONT_DEFAULT), null);

  const systemStack = buildInterfaceFontStack(INTERFACE_FONT_SYSTEM) || '';
  assert.match(systemStack, /^system-ui, -apple-system,/);
  assert.doesNotMatch(systemStack, /IBM Plex Sans/);
  assert.match(systemStack, /"PingFang SC"/);
  assert.match(systemStack, /"Microsoft YaHei UI"/);
  assert.match(systemStack, /"Noto Sans CJK SC"/);

  const pingFangStack = buildInterfaceFontStack('PingFang SC') || '';
  assert.match(pingFangStack, /^"PingFang SC", /);
  assert.match(pingFangStack, /"Microsoft YaHei UI"/);
  assert.match(pingFangStack, /"Noto Sans CJK SC"/);

  assert.match(buildMonoFontStack('JetBrains Mono') || '', /^"JetBrains Mono", /);
});

test('available font filtering drops unavailable fonts while always keeping built-in and system entries', () => {
  const installed = new Set(['PingFang SC', 'Helvetica Neue', 'Menlo', 'JetBrains Mono']);
  const probe = (font: string) => installed.has(font);

  assert.deepEqual(getAvailableInterfaceFonts(probe), [
    'IBM Plex Sans',
    'system',
    'PingFang SC',
    'Helvetica Neue',
  ]);
  assert.deepEqual(getAvailableMonoFonts(probe), ['system', 'Menlo', 'JetBrains Mono']);
  assert.equal(
    resolveAvailableFont('Segoe UI', getAvailableInterfaceFonts(probe), INTERFACE_FONT_DEFAULT),
    INTERFACE_FONT_DEFAULT
  );
  assert.equal(
    resolveAvailableFont('Consolas', getAvailableMonoFonts(probe), MONO_FONT_DEFAULT),
    MONO_FONT_DEFAULT
  );
  assert.equal(
    resolveAvailableFont('Menlo', getAvailableMonoFonts(probe), MONO_FONT_DEFAULT),
    'Menlo'
  );
});

test('parseStoredAppearanceSettings migrates legacy v1 system interfaceFont to IBM Plex Sans while preserving explicit v2 system choice', () => {
  const legacyV1 = parseStoredAppearanceSettings(
    JSON.stringify({ accent: 'blue', interfaceFont: 'system', monoFont: 'system' })
  );
  assert.equal(legacyV1.accent, 'blue');
  assert.equal(legacyV1.interfaceFont, 'IBM Plex Sans');
  assert.equal(legacyV1.monoFont, 'system');

  const explicitV2 = parseStoredAppearanceSettings(
    JSON.stringify({
      schemaVersion: 2,
      accent: 'green',
      interfaceFont: 'system',
      monoFont: 'Menlo',
    })
  );
  assert.equal(explicitV2.interfaceFont, 'system');
  assert.equal(explicitV2.monoFont, 'Menlo');
});

test('stepTextSize steps cleanly across discrete Magpie presets and resets to 100', () => {
  assert.equal(stepTextSize(100, -1), 100);
  assert.equal(stepTextSize(100, 1), 110);
  assert.equal(stepTextSize(110, 1), 115);
  assert.equal(stepTextSize(125, 1), 150);
  assert.equal(stepTextSize(150, 1), 150);
  assert.equal(stepTextSize(150, 0), 100);
  assert.equal(isDefaultAppearanceSettings(DEFAULT_APPEARANCE_SETTINGS), true);
  assert.equal(
    isDefaultAppearanceSettings({ ...DEFAULT_APPEARANCE_SETTINGS, textSize: 115 }),
    false
  );
});
