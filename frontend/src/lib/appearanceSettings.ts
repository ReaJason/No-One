export const APPEARANCE_STORAGE_KEY = 'noone-appearance-settings';
const APPEARANCE_SCHEMA_VERSION = 2;

export type AccentPresetId = 'green' | 'blue' | 'purple' | 'orange' | 'teal' | 'pink';
export type CustomHexColor = `#${string}`;
export type AccentColorId = AccentPresetId | CustomHexColor;

export interface AccentOption {
  id: AccentPresetId;
  swatch: string;
  previewLight: string;
  previewDark: string;
}

export const ACCENT_OPTIONS: readonly AccentOption[] = [
  { id: 'green', swatch: '#1F9D63', previewLight: '#18754b', previewDark: '#48be83' },
  { id: 'blue', swatch: '#0D6EFD', previewLight: '#0284c7', previewDark: '#5aa7f8' },
  { id: 'purple', swatch: '#8C6EF5', previewLight: '#7c3aed', previewDark: '#a78bfa' },
  { id: 'orange', swatch: '#F58228', previewLight: '#ea580c', previewDark: '#fb923c' },
  { id: 'teal', swatch: '#14B4A5', previewLight: '#0d9488', previewDark: '#2dd4bf' },
  { id: 'pink', swatch: '#EC408C', previewLight: '#db2777', previewDark: '#f472b6' },
] as const;

// Harmonized 13x5 palette (4 chromatic tone rows + 1 neutral grey row, inspired by yetone/magpie).
const PALETTE_HUES = [0, 20, 38, 52, 90, 140, 170, 192, 212, 232, 262, 300, 330] as const;
const PALETTE_TONES: readonly [number, number][] = [
  [80, 74],
  [72, 58],
  [70, 44],
  [62, 32],
];
export const PALETTE_COLUMNS = PALETTE_HUES.length;

function hslToHex(hue: number, satPct: number, lightPct: number): CustomHexColor {
  const s = satPct / 100;
  const l = lightPct / 100;
  const channel = (n: number) => {
    const k = (n + hue / 30) % 12;
    const val = l - s * Math.min(l, 1 - l) * Math.max(-1, Math.min(k - 3, 9 - k, 1));
    return Math.round(255 * val)
      .toString(16)
      .padStart(2, '0');
  };
  return `#${channel(0)}${channel(8)}${channel(4)}`;
}

export const CUSTOM_COLOR_PALETTE: readonly CustomHexColor[] = [
  ...PALETTE_TONES.flatMap(([sat, light]) => PALETTE_HUES.map((hue) => hslToHex(hue, sat, light))),
  ...PALETTE_HUES.map((_, idx) => hslToHex(0, 0, 96 - (idx * 88) / (PALETTE_COLUMNS - 1))),
];

export const INTERFACE_FONT_SYSTEM = 'system';
export const INTERFACE_FONT_DEFAULT = 'IBM Plex Sans';
export const MONO_FONT_DEFAULT = 'system';

export const INTERFACE_FONT_PRESETS = [
  'IBM Plex Sans',
  'PingFang SC',
  'Helvetica Neue',
  'Segoe UI',
  'Microsoft YaHei UI',
  'Inter',
  'Roboto',
  'Noto Sans',
  'DejaVu Sans',
] as const;

export const MONO_FONT_PRESETS = [
  'Menlo',
  'Monaco',
  'JetBrains Mono',
  'Fira Code',
  'Cascadia Code',
  'Consolas',
  'Source Code Pro',
  'DejaVu Sans Mono',
  'Liberation Mono',
] as const;

// Discrete page-zoom steps (inspired by yetone/magpie) so text, icons, and controls scale together cleanly.
export const TEXT_SIZES = [100, 110, 115, 120, 125, 150] as const;
export type TextSizePercent = (typeof TEXT_SIZES)[number];
export const TEXT_SIZE_DEFAULT: TextSizePercent = 100;

export const LOG_FONT_SIZE_MIN = 11;
export const LOG_FONT_SIZE_MAX = 18;
export const LOG_FONT_SIZE_DEFAULT = 11;

export interface AppearanceSettings {
  accent: AccentColorId;
  interfaceFont: string;
  monoFont: string;
  textSize: TextSizePercent;
  logFontSize: number;
}

export const DEFAULT_APPEARANCE_SETTINGS: AppearanceSettings = {
  accent: 'green',
  interfaceFont: INTERFACE_FONT_DEFAULT,
  monoFont: MONO_FONT_DEFAULT,
  textSize: TEXT_SIZE_DEFAULT,
  logFontSize: LOG_FONT_SIZE_DEFAULT,
};

const VALID_PRESET_ACCENTS = new Set<string>(ACCENT_OPTIONS.map((a) => a.id));

const LEGACY_TEXT_SIZE_VARS = [
  '--text-xs',
  '--text-sm',
  '--text-base',
  '--text-lg',
  '--text-xl',
  '--text-2xl',
] as const;

const CUSTOM_ACCENT_CSS_VARS = [
  '--primary',
  '--primary-foreground',
  '--sidebar-primary',
  '--sidebar-primary-foreground',
  '--ring',
  '--sidebar-ring',
] as const;

type RgbTuple = readonly [number, number, number];

const RGB_WHITE: RgbTuple = [255, 255, 255];
const RGB_BLACK: RgbTuple = [0, 0, 0];
const RGB_DARK_INK: RgbTuple = [0x14, 0x14, 0x1a];
const RGB_LIGHT_INK: RgbTuple = [0xfa, 0xfa, 0xfc];
const RGB_LIGHT_BG: RgbTuple = [0xff, 0xff, 0xff];
const RGB_LIGHT_SIDEBAR: RgbTuple = [0xf4, 0xf5, 0xf8];
const RGB_DARK_BG: RgbTuple = [0x16, 0x16, 0x1a];
const RGB_DARK_CARD: RgbTuple = [0x21, 0x22, 0x27];
const MIN_ACCENT_CONTRAST = 4.5;

export function parseHexColor(raw: unknown): CustomHexColor | null {
  if (typeof raw !== 'string') return null;
  const trimmed = raw.trim().toLowerCase();
  if (!trimmed) return null;
  const body = trimmed.startsWith('#') ? trimmed.slice(1) : trimmed;
  if (/^[0-9a-f]{3}$/.test(body)) {
    return `#${body[0]}${body[0]}${body[1]}${body[1]}${body[2]}${body[2]}`;
  }
  if (/^[0-9a-f]{6}$/.test(body)) {
    return `#${body}`;
  }
  return null;
}

export function isPresetAccent(accent: string): accent is AccentPresetId {
  return VALID_PRESET_ACCENTS.has(accent);
}

export function isCustomAccent(accent: string): accent is CustomHexColor {
  return !isPresetAccent(accent) && parseHexColor(accent) !== null;
}

export function normalizeAccent(raw: unknown): AccentColorId {
  if (typeof raw !== 'string') return DEFAULT_APPEARANCE_SETTINGS.accent;
  const trimmed = raw.trim().toLowerCase();
  if (isPresetAccent(trimmed)) return trimmed;
  const hex = parseHexColor(trimmed);
  if (hex) return hex;
  return DEFAULT_APPEARANCE_SETTINGS.accent;
}

function hexToRgb(hex: CustomHexColor): RgbTuple {
  const n = Number.parseInt(hex.slice(1), 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}

function rgbToHex(rgb: RgbTuple): CustomHexColor {
  const toByte = (v: number) =>
    Math.min(255, Math.max(0, Math.round(v)))
      .toString(16)
      .padStart(2, '0');
  return `#${toByte(rgb[0])}${toByte(rgb[1])}${toByte(rgb[2])}`;
}

function mixRgb(a: RgbTuple, b: RgbTuple, ratio: number): RgbTuple {
  return [a[0] + (b[0] - a[0]) * ratio, a[1] + (b[1] - a[1]) * ratio, a[2] + (b[2] - a[2]) * ratio];
}

function relativeLuminance(rgb: RgbTuple): number {
  const linear = (v: number) => {
    const c = v / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * linear(rgb[0]) + 0.7152 * linear(rgb[1]) + 0.0722 * linear(rgb[2]);
}

export function contrastRatio(aHex: CustomHexColor, bHex: CustomHexColor): number {
  const la = relativeLuminance(hexToRgb(aHex));
  const lb = relativeLuminance(hexToRgb(bHex));
  const hi = Math.max(la, lb);
  const lo = Math.min(la, lb);
  return (hi + 0.05) / (lo + 0.05);
}

function contrastTuple(a: RgbTuple, b: RgbTuple): number {
  const la = relativeLuminance(a);
  const lb = relativeLuminance(b);
  const hi = Math.max(la, lb);
  const lo = Math.min(la, lb);
  return (hi + 0.05) / (lo + 0.05);
}

function adaptInkForSurfaces(
  base: RgbTuple,
  toward: RgbTuple,
  surfaces: readonly RgbTuple[]
): RgbTuple {
  const passes = (candidate: RgbTuple) =>
    surfaces.every((bg) => contrastTuple(candidate, bg) >= MIN_ACCENT_CONTRAST);
  if (passes(base)) return base;
  for (let step = 1; step <= 50; step++) {
    const candidate = mixRgb(base, toward, step / 50);
    if (passes(candidate)) return candidate;
  }
  return toward;
}

export interface CustomAccentTokens {
  primary: CustomHexColor;
  primaryForeground: CustomHexColor;
  ring: CustomHexColor;
}

export function computeCustomAccentTokens(hex: CustomHexColor, dark: boolean): CustomAccentTokens {
  const base = hexToRgb(hex);
  const adapted = dark
    ? adaptInkForSurfaces(base, RGB_WHITE, [RGB_DARK_BG, RGB_DARK_CARD])
    : adaptInkForSurfaces(base, RGB_BLACK, [RGB_LIGHT_BG, RGB_LIGHT_SIDEBAR]);
  const primaryForeground =
    contrastTuple(adapted, RGB_DARK_INK) > contrastTuple(adapted, RGB_LIGHT_INK)
      ? rgbToHex(RGB_DARK_INK)
      : rgbToHex(RGB_LIGHT_INK);
  const primary = rgbToHex(adapted);
  return {
    primary,
    primaryForeground,
    ring: primary,
  };
}

export function resolveAccentPreviewHex(accent: AccentColorId, dark: boolean): string {
  if (isPresetAccent(accent)) {
    const opt = ACCENT_OPTIONS.find((item) => item.id === accent) ?? ACCENT_OPTIONS[0];
    return dark ? opt.previewDark : opt.previewLight;
  }
  const hex = parseHexColor(accent);
  if (!hex) return dark ? ACCENT_OPTIONS[0].previewDark : ACCENT_OPTIONS[0].previewLight;
  return computeCustomAccentTokens(hex, dark).primary;
}

function sanitizeFontName(raw: unknown, fallback: string): string {
  if (typeof raw !== 'string') return fallback;
  const cleaned = raw.replace(/["'\\;{}<>]/g, '').trim();
  return cleaned || fallback;
}

function clampInt(raw: unknown, min: number, max: number, fallback: number): number {
  const num = typeof raw === 'number' ? raw : Number(raw);
  if (!Number.isFinite(num)) return fallback;
  return Math.min(max, Math.max(min, Math.round(num)));
}

export function normalizeTextSize(raw: unknown): TextSizePercent {
  const num = typeof raw === 'number' ? raw : Number(raw);
  if (!Number.isFinite(num)) return TEXT_SIZE_DEFAULT;
  for (const preset of TEXT_SIZES) {
    if (preset === num) return preset;
  }
  return TEXT_SIZE_DEFAULT;
}

export function stepTextSize(current: TextSizePercent, delta: -1 | 0 | 1): TextSizePercent {
  if (delta === 0) return TEXT_SIZE_DEFAULT;
  const idx = TEXT_SIZES.indexOf(current);
  const baseIdx = idx < 0 ? 0 : idx;
  const nextIdx = Math.max(0, Math.min(TEXT_SIZES.length - 1, baseIdx + delta));
  return TEXT_SIZES[nextIdx];
}

export function normalizeAppearanceSettings(
  raw: Partial<AppearanceSettings> | null | undefined
): AppearanceSettings {
  if (!raw || typeof raw !== 'object') {
    return { ...DEFAULT_APPEARANCE_SETTINGS };
  }

  return {
    accent: normalizeAccent(raw.accent),
    interfaceFont: sanitizeFontName(raw.interfaceFont, INTERFACE_FONT_DEFAULT),
    monoFont: sanitizeFontName(raw.monoFont, MONO_FONT_DEFAULT),
    textSize: normalizeTextSize(raw.textSize),
    logFontSize: clampInt(
      raw.logFontSize,
      LOG_FONT_SIZE_MIN,
      LOG_FONT_SIZE_MAX,
      LOG_FONT_SIZE_DEFAULT
    ),
  };
}

export function isDefaultAppearanceSettings(settings: AppearanceSettings): boolean {
  return (
    settings.accent === DEFAULT_APPEARANCE_SETTINGS.accent &&
    settings.interfaceFont === DEFAULT_APPEARANCE_SETTINGS.interfaceFont &&
    settings.monoFont === DEFAULT_APPEARANCE_SETTINGS.monoFont &&
    settings.textSize === DEFAULT_APPEARANCE_SETTINGS.textSize &&
    settings.logFontSize === DEFAULT_APPEARANCE_SETTINGS.logFontSize
  );
}

export const SYSTEM_UI_FONT_STACK =
  'system-ui, -apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB", "Microsoft YaHei UI", "Segoe UI", "Noto Sans CJK SC", sans-serif';

export type LocalFontProbe = (font: string) => boolean;

const BUILTIN_ALWAYS_AVAILABLE_FONTS = new Set<string>([
  INTERFACE_FONT_DEFAULT,
  INTERFACE_FONT_SYSTEM,
  MONO_FONT_DEFAULT,
]);

const FONT_PROBE_BASES = ['monospace', 'sans-serif', 'serif'] as const;
const FONT_PROBE_SAMPLES = ['mmmmmmmmmmlli10OQWMg@#$%&', '永国中文字体测宽'] as const;
const fontAvailabilityCache = new Map<string, boolean>();

function probeDomFonts(candidates: readonly string[]): Map<string, boolean> {
  const results = new Map<string, boolean>();
  const uncached: string[] = [];

  for (const font of candidates) {
    if (BUILTIN_ALWAYS_AVAILABLE_FONTS.has(font)) {
      results.set(font, true);
      continue;
    }
    const cached = fontAvailabilityCache.get(font);
    if (cached !== undefined) {
      results.set(font, cached);
      continue;
    }
    uncached.push(font);
  }

  if (uncached.length === 0) {
    return results;
  }

  if (typeof document === 'undefined' || !document.body) {
    for (const font of uncached) {
      results.set(font, true);
    }
    return results;
  }

  // Use DOM layout metrics rather than Canvas 2D measureText because WebKit
  // blocks user-installed local fonts on canvas while rendering them in DOM.
  const probe = document.createElement('span');
  probe.setAttribute('aria-hidden', 'true');
  probe.style.cssText =
    'position:fixed;top:-9999px;left:-9999px;visibility:hidden;pointer-events:none;' +
    'font-size:72px;font-style:normal;font-weight:400;font-variant:normal;' +
    'letter-spacing:normal;line-height:normal;white-space:nowrap;margin:0;padding:0;border:0;';
  document.body.appendChild(probe);

  try {
    const baseMetrics = FONT_PROBE_BASES.map((base) => {
      probe.style.fontFamily = base;
      return FONT_PROBE_SAMPLES.map((sample) => {
        probe.textContent = sample;
        const rect = probe.getBoundingClientRect();
        return [rect.width, rect.height] as const;
      });
    });

    for (const font of uncached) {
      let available = false;
      for (let bIdx = 0; bIdx < FONT_PROBE_BASES.length && !available; bIdx++) {
        probe.style.fontFamily = `"${font}", ${FONT_PROBE_BASES[bIdx]}`;
        for (let sIdx = 0; sIdx < FONT_PROBE_SAMPLES.length; sIdx++) {
          probe.textContent = FONT_PROBE_SAMPLES[sIdx];
          const rect = probe.getBoundingClientRect();
          const [baseW, baseH] = baseMetrics[bIdx][sIdx];
          if (Math.abs(rect.width - baseW) > 0.1 || Math.abs(rect.height - baseH) > 0.1) {
            available = true;
            break;
          }
        }
      }
      fontAvailabilityCache.set(font, available);
      results.set(font, available);
    }
  } finally {
    probe.remove();
  }

  return results;
}

export function getAvailableInterfaceFonts(probe?: LocalFontProbe): string[] {
  const localPresets = INTERFACE_FONT_PRESETS.filter((font) => font !== INTERFACE_FONT_DEFAULT);
  if (probe) {
    return [
      INTERFACE_FONT_DEFAULT,
      INTERFACE_FONT_SYSTEM,
      ...localPresets.filter((font) => probe(font)),
    ];
  }
  const availability = probeDomFonts(localPresets);
  return [
    INTERFACE_FONT_DEFAULT,
    INTERFACE_FONT_SYSTEM,
    ...localPresets.filter((font) => availability.get(font) === true),
  ];
}

export function getAvailableMonoFonts(probe?: LocalFontProbe): string[] {
  if (probe) {
    return [MONO_FONT_DEFAULT, ...MONO_FONT_PRESETS.filter((font) => probe(font))];
  }
  const availability = probeDomFonts(MONO_FONT_PRESETS);
  return [
    MONO_FONT_DEFAULT,
    ...MONO_FONT_PRESETS.filter((font) => availability.get(font) === true),
  ];
}

export function resolveAvailableFont(
  font: string,
  availableFonts: readonly string[],
  fallback: string
): string {
  return availableFonts.includes(font) ? font : fallback;
}

export function buildInterfaceFontStack(font: string): string | null {
  if (!font || font === INTERFACE_FONT_DEFAULT) {
    return null;
  }
  if (font === INTERFACE_FONT_SYSTEM) {
    return SYSTEM_UI_FONT_STACK;
  }
  return `"${font}", ${SYSTEM_UI_FONT_STACK}`;
}

export function buildMonoFontStack(font: string): string | null {
  if (!font || font === MONO_FONT_DEFAULT) {
    return null;
  }
  return `"${font}", ui-monospace, "SF Mono", Menlo, Monaco, Consolas, monospace`;
}

interface StoredAppearanceSettings extends Partial<AppearanceSettings> {
  schemaVersion?: number;
}

export function parseStoredAppearanceSettings(raw: string | null): AppearanceSettings {
  if (!raw) return { ...DEFAULT_APPEARANCE_SETTINGS };
  try {
    const parsed = JSON.parse(raw) as StoredAppearanceSettings;
    if (!parsed || typeof parsed !== 'object') {
      return { ...DEFAULT_APPEARANCE_SETTINGS };
    }
    const schemaVersion = typeof parsed.schemaVersion === 'number' ? parsed.schemaVersion : 1;
    // Legacy v1 stored 'system' as the sentinel for the bundled IBM Plex Sans default.
    const migrated: Partial<AppearanceSettings> =
      schemaVersion < APPEARANCE_SCHEMA_VERSION && parsed.interfaceFont === INTERFACE_FONT_SYSTEM
        ? { ...parsed, interfaceFont: INTERFACE_FONT_DEFAULT }
        : parsed;
    return normalizeAppearanceSettings(migrated);
  } catch {
    return { ...DEFAULT_APPEARANCE_SETTINGS };
  }
}

export function loadAppearanceSettings(): AppearanceSettings {
  try {
    if (typeof localStorage === 'undefined') {
      return { ...DEFAULT_APPEARANCE_SETTINGS };
    }
    const normalized = parseStoredAppearanceSettings(localStorage.getItem(APPEARANCE_STORAGE_KEY));
    if (typeof document !== 'undefined' && document.body) {
      return {
        ...normalized,
        interfaceFont: resolveAvailableFont(
          normalized.interfaceFont,
          getAvailableInterfaceFonts(),
          INTERFACE_FONT_DEFAULT
        ),
        monoFont: resolveAvailableFont(
          normalized.monoFont,
          getAvailableMonoFonts(),
          MONO_FONT_DEFAULT
        ),
      };
    }
    return normalized;
  } catch {
    return { ...DEFAULT_APPEARANCE_SETTINGS };
  }
}

export function saveAppearanceSettings(settings: AppearanceSettings): AppearanceSettings {
  const normalized = normalizeAppearanceSettings(settings);
  try {
    if (typeof localStorage !== 'undefined') {
      const payload: AppearanceSettings & { schemaVersion: number } = {
        ...normalized,
        schemaVersion: APPEARANCE_SCHEMA_VERSION,
      };
      localStorage.setItem(APPEARANCE_STORAGE_KEY, JSON.stringify(payload));
    }
  } catch {
    // ignore storage errors
  }
  return normalized;
}

export function applyAppearanceSettingsToDOM(
  settings: AppearanceSettings,
  options: { desktopMode?: boolean; resolvedDark?: boolean } = {}
): void {
  if (typeof document === 'undefined') return;
  const normalized = normalizeAppearanceSettings(settings);
  const root = document.documentElement;
  const isDark = options.resolvedDark ?? root.classList.contains('dark');

  if (isPresetAccent(normalized.accent)) {
    root.dataset.accent = normalized.accent;
    for (const key of CUSTOM_ACCENT_CSS_VARS) {
      root.style.removeProperty(key);
    }
  } else {
    root.dataset.accent = normalized.accent;
    const tokens = computeCustomAccentTokens(normalized.accent, isDark);
    root.style.setProperty('--primary', tokens.primary);
    root.style.setProperty('--primary-foreground', tokens.primaryForeground);
    root.style.setProperty('--sidebar-primary', tokens.primary);
    root.style.setProperty('--sidebar-primary-foreground', tokens.primaryForeground);
    root.style.setProperty('--ring', tokens.ring);
    root.style.setProperty('--sidebar-ring', tokens.ring);
  }

  root.dataset.textSize = String(normalized.textSize);

  const uiFont = buildInterfaceFontStack(normalized.interfaceFont);
  if (uiFont) {
    root.style.setProperty('--noone-ui-font', uiFont);
  } else {
    root.style.removeProperty('--noone-ui-font');
  }

  const monoFont = buildMonoFontStack(normalized.monoFont);
  if (monoFont) {
    root.style.setProperty('--noone-mono-font', monoFont);
  } else {
    root.style.removeProperty('--noone-mono-font');
  }

  root.style.removeProperty('font-size');
  for (const key of LEGACY_TEXT_SIZE_VARS) {
    root.style.removeProperty(key);
  }

  if (normalized.logFontSize === LOG_FONT_SIZE_DEFAULT) {
    root.style.removeProperty('--noone-log-font-size');
  } else {
    root.style.setProperty('--noone-log-font-size', `${normalized.logFontSize}px`);
  }

  const factor = normalized.textSize / 100;
  if (options.desktopMode) {
    root.style.removeProperty('zoom');
    root.style.removeProperty('--noone-css-zoom');
    if (normalized.textSize === TEXT_SIZE_DEFAULT) {
      root.style.removeProperty('--noone-zoom');
    } else {
      root.style.setProperty('--noone-zoom', String(factor));
    }
  } else {
    root.style.removeProperty('--noone-zoom');
    if (normalized.textSize === TEXT_SIZE_DEFAULT) {
      root.style.removeProperty('zoom');
      root.style.removeProperty('--noone-css-zoom');
    } else {
      root.style.zoom = String(factor);
      root.style.setProperty('--noone-css-zoom', String(factor));
    }
  }

  if (typeof window !== 'undefined') {
    window.dispatchEvent(new Event('noone:text-size-changed'));
  }
}
