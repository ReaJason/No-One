import assert from 'node:assert/strict';
import test from 'node:test';

import {
  CUSTOM_COLOR_PALETTE,
  DEFAULT_APPEARANCE_SETTINGS,
  PALETTE_COLUMNS,
  buildInterfaceFontStack,
  buildMonoFontStack,
  computeCustomAccentTokens,
  contrastRatio,
  isCustomAccent,
  isDefaultAppearanceSettings,
  normalizeAppearanceSettings,
  normalizeTextSize,
  parseHexColor,
  stepTextSize,
} from './appearanceSettings.ts';

test('normalizeAppearanceSettings accepts presets and custom hex colors while rejecting invalid values', () => {
  const invalid = normalizeAppearanceSettings({
    accent: 'invalid' as 'blue',
    interfaceFont: 'Inter"; color: red',
    monoFont: 'JetBrains Mono',
    textSize: 125,
    logFontSize: 4,
  });
  assert.equal(invalid.accent, 'blue');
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

test('buildInterfaceFontStack and buildMonoFontStack return null for defaults and quoted stacks otherwise', () => {
  assert.equal(buildInterfaceFontStack('system'), null);
  assert.equal(buildMonoFontStack('system'), null);
  const ibmStack = buildInterfaceFontStack('IBM Plex Sans') || '';
  assert.match(ibmStack, /^'IBM Plex Sans Variable', 'IBM Plex Sans', /);
  assert.match(ibmStack, /"PingFang SC"/);
  assert.match(ibmStack, /"Microsoft YaHei UI"/);
  assert.match(ibmStack, /"Noto Sans CJK SC"/);

  const interStack = buildInterfaceFontStack('Inter') || '';
  assert.match(interStack, /^"Inter", /);
  assert.match(interStack, /"PingFang SC"/);
  assert.match(interStack, /"Noto Sans CJK SC"/);

  assert.match(buildMonoFontStack('JetBrains Mono') || '', /^"JetBrains Mono", /);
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
