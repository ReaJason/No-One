import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const WCAG_AA_NORMAL_TEXT_RATIO = 4.5;
const ACCENT_PRESETS = ['green', 'blue', 'purple', 'orange', 'teal', 'pink'] as const;

type LinearRgb = readonly [number, number, number];
type TokenMap = Record<string, string>;

const STYLES_CSS = readFileSync(new URL('../styles.css', import.meta.url), 'utf8');

function stripCssComments(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, '');
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function parseBlockTokens(css: string, selector: string): TokenMap {
  const cleaned = stripCssComments(css);
  const pattern = new RegExp(`(?:^|[}\\s])${escapeRegExp(selector)}\\s*\\{([\\s\\S]*?)\\}`, 'g');
  const tokens: TokenMap = {};
  let matchCount = 0;

  for (const match of cleaned.matchAll(pattern)) {
    matchCount += 1;
    const body = match[1];
    for (const decl of body.matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/gi)) {
      tokens[decl[1].trim()] = decl[2].trim();
    }
  }

  assert.ok(
    matchCount > 0,
    `Expected CSS block for selector "${selector}" in frontend/src/styles.css`
  );
  return tokens;
}

function resolveTokenValue(tokens: TokenMap, tokenName: string, seen = new Set<string>()): string {
  const raw = tokens[tokenName];
  assert.ok(raw, `Missing CSS token "${tokenName}"`);

  const varMatch = /^var\(\s*(--[a-z0-9-]+)\s*\)$/i.exec(raw);
  if (!varMatch) {
    return raw;
  }

  const target = varMatch[1];
  assert.ok(!seen.has(target), `Circular CSS variable reference involving "${target}"`);
  seen.add(target);
  return resolveTokenValue(tokens, target, seen);
}

function oklchToLinearSrgb(lightness: number, chroma: number, hueDeg: number): LinearRgb {
  const hueRad = (hueDeg * Math.PI) / 180;
  const a = chroma * Math.cos(hueRad);
  const b = chroma * Math.sin(hueRad);

  const l_ = lightness + 0.3963377774 * a + 0.2158037573 * b;
  const m_ = lightness - 0.1055613458 * a - 0.0638541728 * b;
  const s_ = lightness - 0.0894841775 * a - 1.291485548 * b;

  const l = l_ * l_ * l_;
  const m = m_ * m_ * m_;
  const s = s_ * s_ * s_;

  const r = 4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s;
  const g = -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s;
  const bl = -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s;

  return [r, g, bl];
}

function srgbChannelToLinear(channel: number): number {
  return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
}

function parseColorToLinearSrgb(color: string): LinearRgb {
  const hexMatch = /^#([0-9a-f]{6})$/i.exec(color.trim());
  if (hexMatch) {
    const value = Number.parseInt(hexMatch[1], 16);
    const r = ((value >> 16) & 0xff) / 255;
    const g = ((value >> 8) & 0xff) / 255;
    const b = (value & 0xff) / 255;
    return [srgbChannelToLinear(r), srgbChannelToLinear(g), srgbChannelToLinear(b)];
  }

  const oklchMatch =
    /^oklch\(\s*([+-]?(?:\d+\.?\d*|\.\d+)(%)?)\s+([+-]?(?:\d+\.?\d*|\.\d+))\s+([+-]?(?:\d+\.?\d*|\.\d+))(?:deg)?\s*\)$/i.exec(
      color.trim()
    );
  assert.ok(oklchMatch, `Unsupported color syntax "${color}"`);

  const rawL = Number.parseFloat(oklchMatch[1]);
  const lightness = oklchMatch[2] === '%' ? rawL / 100 : rawL;
  const chroma = Number.parseFloat(oklchMatch[3]);
  const hue = Number.parseFloat(oklchMatch[4]);
  return oklchToLinearSrgb(lightness, chroma, hue);
}

function clamp01(value: number): number {
  return Math.min(1, Math.max(0, value));
}

function relativeLuminance(rgb: LinearRgb): number {
  return 0.2126 * clamp01(rgb[0]) + 0.7152 * clamp01(rgb[1]) + 0.0722 * clamp01(rgb[2]);
}

function contrastRatioFromColors(fg: string, bg: string): number {
  const l1 = relativeLuminance(parseColorToLinearSrgb(fg));
  const l2 = relativeLuminance(parseColorToLinearSrgb(bg));
  const lighter = Math.max(l1, l2);
  const darker = Math.min(l1, l2);
  return (lighter + 0.05) / (darker + 0.05);
}

function assertContrast(
  label: string,
  fg: string,
  bg: string,
  minRatio = WCAG_AA_NORMAL_TEXT_RATIO
): void {
  const ratio = contrastRatioFromColors(fg, bg);
  assert.ok(
    ratio >= minRatio,
    `${label}: expected contrast >= ${minRatio.toFixed(2)}:1, got ${ratio.toFixed(2)}:1 (fg=${fg}, bg=${bg})`
  );
}

function assertInSrgbGamut(label: string, color: string): void {
  const [r, g, b] = parseColorToLinearSrgb(color);
  const eps = 1e-4;
  assert.ok(
    r >= -eps && r <= 1 + eps && g >= -eps && g <= 1 + eps && b >= -eps && b <= 1 + eps,
    `${label}: expected sRGB-gamut-safe color, got linear RGB [${r.toFixed(4)}, ${g.toFixed(4)}, ${b.toFixed(4)}] (${color})`
  );
}

const LIGHT_TOKENS = parseBlockTokens(STYLES_CSS, ':root');
const DARK_TOKENS = {
  ...LIGHT_TOKENS,
  ...parseBlockTokens(STYLES_CSS, '.dark'),
};

const SEMANTIC_PAIRS: readonly (readonly [string, string])[] = [
  ['--foreground', '--background'],
  ['--foreground', '--card'],
  ['--foreground', '--popover'],
  ['--foreground', '--secondary'],
  ['--foreground', '--muted'],
  ['--foreground', '--accent'],
  ['--card-foreground', '--card'],
  ['--popover-foreground', '--popover'],
  ['--secondary-foreground', '--secondary'],
  ['--muted-foreground', '--background'],
  ['--muted-foreground', '--card'],
  ['--muted-foreground', '--muted'],
  ['--muted-foreground', '--secondary'],
  ['--muted-foreground', '--accent'],
  ['--muted-foreground', '--sidebar'],
  ['--accent-foreground', '--accent'],
  ['--sidebar-foreground', '--sidebar'],
  ['--sidebar-foreground', '--sidebar-accent'],
  ['--sidebar-foreground', '--sidebar-pill'],
  ['--sidebar-foreground', '--sidebar-hl-bg'],
  ['--sidebar-muted', '--sidebar'],
  ['--sidebar-muted', '--sidebar-pill'],
  ['--sidebar-accent-foreground', '--sidebar-accent'],
  ['--status-ok-fg', '--background'],
  ['--status-ok-fg', '--card'],
  ['--status-warn-fg', '--background'],
  ['--status-warn-fg', '--card'],
  ['--status-info-fg', '--background'],
  ['--status-info-fg', '--card'],
  ['--status-danger-fg', '--background'],
  ['--status-danger-fg', '--card'],
  ['--cat-violet-fg', '--background'],
  ['--cat-violet-fg', '--card'],
  ['--cat-orange-fg', '--background'],
  ['--cat-orange-fg', '--card'],
  ['--cat-cyan-fg', '--background'],
  ['--cat-cyan-fg', '--card'],
  ['--cat-indigo-fg', '--background'],
  ['--cat-indigo-fg', '--card'],
  ['--cat-rose-fg', '--background'],
  ['--cat-rose-fg', '--card'],
];

const LIGHT_TINTED_SURFACES = ['#e6f0f6', '#f2f7fb'] as const;

test('light-mode semantic foreground/background tokens meet WCAG 2.2 AA 4.5:1 contrast', () => {
  for (const [fgToken, bgToken] of SEMANTIC_PAIRS) {
    const fg = resolveTokenValue(LIGHT_TOKENS, fgToken);
    const bg = resolveTokenValue(LIGHT_TOKENS, bgToken);
    assertContrast(`light ${fgToken} on ${bgToken}`, fg, bg);
  }

  const mutedFg = resolveTokenValue(LIGHT_TOKENS, '--muted-foreground');
  for (const surface of LIGHT_TINTED_SURFACES) {
    assertContrast(`light --muted-foreground on ${surface}`, mutedFg, surface);
  }
});

test('dark-mode semantic foreground/background tokens meet WCAG 2.2 AA 4.5:1 contrast', () => {
  for (const [fgToken, bgToken] of SEMANTIC_PAIRS) {
    const fg = resolveTokenValue(DARK_TOKENS, fgToken);
    const bg = resolveTokenValue(DARK_TOKENS, bgToken);
    assertContrast(`dark ${fgToken} on ${bgToken}`, fg, bg);
  }
});

test('default root and all six accent presets meet WCAG 2.2 AA 4.5:1 contrast in both light and dark modes', () => {
  for (const mode of ['light', 'dark'] as const) {
    const baseTokens = mode === 'light' ? LIGHT_TOKENS : DARK_TOKENS;
    const defaultTokens = { ...baseTokens };
    assertContrast(
      `${mode}[default] --primary-foreground on --primary`,
      resolveTokenValue(defaultTokens, '--primary-foreground'),
      resolveTokenValue(defaultTokens, '--primary')
    );
    assertContrast(
      `${mode}[default] --primary on --background`,
      resolveTokenValue(defaultTokens, '--primary'),
      resolveTokenValue(defaultTokens, '--background')
    );

    for (const preset of ACCENT_PRESETS) {
      const presetTokens = {
        ...baseTokens,
        ...parseBlockTokens(
          STYLES_CSS,
          mode === 'light' ? `:root[data-accent='${preset}']` : `.dark[data-accent='${preset}']`
        ),
      };

      const primary = resolveTokenValue(presetTokens, '--primary');
      const primaryFg = resolveTokenValue(presetTokens, '--primary-foreground');
      const sidebarPrimary = resolveTokenValue(presetTokens, '--sidebar-primary');
      const sidebarPrimaryFg = resolveTokenValue(presetTokens, '--sidebar-primary-foreground');
      const background = resolveTokenValue(presetTokens, '--background');
      const card = resolveTokenValue(presetTokens, '--card');
      const sidebar = resolveTokenValue(presetTokens, '--sidebar');

      assertContrast(`${mode}[${preset}] --primary-foreground on --primary`, primaryFg, primary);
      assertContrast(`${mode}[${preset}] --primary on --background`, primary, background);
      assertContrast(`${mode}[${preset}] --primary on --card`, primary, card);
      assertContrast(`${mode}[${preset}] --primary on --sidebar`, primary, sidebar);
      assertContrast(
        `${mode}[${preset}] --sidebar-primary-foreground on --sidebar-primary`,
        sidebarPrimaryFg,
        sidebarPrimary
      );
      assertContrast(`${mode}[${preset}] --sidebar-primary on --sidebar`, sidebarPrimary, sidebar);
    }
  }
});

test('recalibrated light-mode orange, teal, and light/dark green accents stay within the sRGB gamut', () => {
  for (const preset of ['orange', 'teal', 'green'] as const) {
    const tokens = {
      ...LIGHT_TOKENS,
      ...parseBlockTokens(STYLES_CSS, `:root[data-accent='${preset}']`),
    };
    assertInSrgbGamut(`light[${preset}] --primary`, resolveTokenValue(tokens, '--primary'));
    assertInSrgbGamut(
      `light[${preset}] --sidebar-primary`,
      resolveTokenValue(tokens, '--sidebar-primary')
    );
  }
  const darkGreen = {
    ...DARK_TOKENS,
    ...parseBlockTokens(STYLES_CSS, `.dark[data-accent='green']`),
  };
  assertInSrgbGamut('dark[green] --primary', resolveTokenValue(darkGreen, '--primary'));
  assertInSrgbGamut(
    'dark[green] --sidebar-primary',
    resolveTokenValue(darkGreen, '--sidebar-primary')
  );
});
