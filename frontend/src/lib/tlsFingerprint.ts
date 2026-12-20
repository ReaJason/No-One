export type TLSFingerprintPreset =
  | ''
  | 'random'
  | 'chrome'
  | 'chrome_120'
  | 'edge'
  | 'firefox'
  | 'safari'
  | 'ios'
  | 'android'
  | 'randomized'
  | 'custom';

export interface JA3BrowserTemplate {
  id: string;
  label: string;
  ja3: string;
  md5: string;
}

export const TLS_FINGERPRINT_PRESETS: readonly { value: TLSFingerprintPreset; label: string }[] = [
  { value: '', label: 'inherit' },
  { value: 'random', label: 'random' },
  { value: 'chrome', label: 'Chrome 133' },
  { value: 'chrome_120', label: 'Chrome 120' },
  { value: 'edge', label: 'Microsoft Edge' },
  { value: 'firefox', label: 'Mozilla Firefox 120' },
  { value: 'safari', label: 'Apple Safari 16' },
  { value: 'ios', label: 'iOS Safari 14' },
  { value: 'android', label: 'Android 11 OkHttp' },
  { value: 'randomized', label: 'randomized' },
  { value: 'custom', label: 'custom' },
];

export const JA3_BROWSER_TEMPLATES: readonly JA3BrowserTemplate[] = [
  {
    id: 'chrome_133',
    label: 'Chrome 133',
    ja3: '771,4865-4866-4867-49195-49199-49196-49200-52393-52392-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-18-51-45-43-27-17613,4588-29-23-24,0',
    md5: '5282b23ff07896bb0a9df80f7414a872',
  },
  {
    id: 'firefox_133',
    label: 'Firefox 133',
    ja3: '771,4865-4867-4866-49195-49199-52393-52392-49196-49200-49162-49161-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-34-51-43-13-45-28,29-23-24-25,0',
    md5: 'e037a73abbca92fd0fa1083dfb97904e',
  },
  {
    id: 'safari_18',
    label: 'Safari 18',
    ja3: '771,4865-4866-4867-49196-49195-52393-49200-49199-52392-49162-49161-49172-49171-157-156-53-47,0-23-65281-10-11-16-5-13-18-51-45-43-27,29-23-24-25,0',
    md5: '6bc31d1c27aa423d70fe3a45dcadbd73',
  },
  {
    id: 'edge_131',
    label: 'Edge 131',
    ja3: '771,4865-4866-4867-49195-49199-49196-49200-52393-52392-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-18-51-45-43-27-17513,29-23-24,0',
    md5: 'e1d8b04eeb8ef3954ec4f49267a783ef',
  },
  {
    id: 'okhttp_android',
    label: 'OkHttp',
    ja3: '771,4865-4866-4867-49195-49196-52393-49199-49200-52392-49171-49172-156-157-47-53,0-23-65281-10-11-35-16-5-13-51-45-43,29-23-24,0',
    md5: 'f3e8b92336e2ffa7b31fcfb9a4bbb617',
  },
];

function isGREASEUint16(v: number): boolean {
  return (v & 0x0f0f) === 0x0a0a && v >> 8 === (v & 0xff);
}

export type JA3ValidationCode =
  | 'empty'
  | 'md5_only'
  | 'field_count'
  | 'invalid_version'
  | 'empty_ciphers'
  | 'invalid_number'
  | 'too_many_grease'
  | null;

export function validateJA3Input(raw: string): JA3ValidationCode {
  const trimmed = raw.trim();
  if (!trimmed) return 'empty';
  if (!trimmed.includes(',') && /^[0-9a-fA-F]{32}$/.test(trimmed)) {
    const lower = trimmed.toLowerCase();
    if (JA3_BROWSER_TEMPLATES.some((tpl) => tpl.md5 === lower)) {
      return null;
    }
    return 'md5_only';
  }
  const parts = trimmed.split(',');
  if (parts.length !== 5) return 'field_count';

  const verRaw = parts[0].trim();
  if (!/^\d+$/.test(verRaw)) return 'invalid_version';
  const ver = Number(verRaw);
  if (ver < 769 || ver > 772) return 'invalid_version';

  const parseList = (s: string, maxVal: number): number[] | null => {
    const clean = s.trim();
    if (!clean) return [];
    const tokens = clean.split('-');
    const out: number[] = [];
    for (const tok of tokens) {
      const t = tok.trim();
      if (!/^\d+$/.test(t)) return null;
      const n = Number(t);
      if (n < 0 || n > maxVal) return null;
      out.push(n);
    }
    return out;
  };

  const ciphers = parseList(parts[1], 65535);
  if (ciphers === null) return 'invalid_number';
  if (ciphers.length === 0) return 'empty_ciphers';

  const exts = parseList(parts[2], 65535);
  if (exts === null) return 'invalid_number';
  if (exts.filter(isGREASEUint16).length > 2) return 'too_many_grease';

  if (parseList(parts[3], 65535) === null) return 'invalid_number';
  if (parseList(parts[4], 255) === null) return 'invalid_number';
  return null;
}

const UA_CHROME_OS = [
  'Windows NT 10.0; Win64; x64',
  'Macintosh; Intel Mac OS X 10_15_7',
  'Macintosh; Intel Mac OS X 14_7_1',
  'Macintosh; Intel Mac OS X 15_2',
  'X11; Linux x86_64',
];
const UA_EDGE_OS = ['Windows NT 10.0; Win64; x64', 'Macintosh; Intel Mac OS X 10_15_7'];
const UA_FIREFOX_OS = [
  'Windows NT 10.0; Win64; x64',
  'Macintosh; Intel Mac OS X 10.15',
  'X11; Ubuntu; Linux x86_64',
];
const UA_SAFARI_OS = [
  'Macintosh; Intel Mac OS X 10_15_7',
  'Macintosh; Intel Mac OS X 14_7_1',
  'Macintosh; Intel Mac OS X 15_1_1',
];
const UA_SAFARI_VERSIONS = ['17.5', '17.6', '18.0', '18.1', '18.2', '18.3'];
const UA_DESKTOP_FAMILIES = ['chrome', 'edge', 'firefox', 'safari'] as const;

function randomIndex(len: number): number {
  if (typeof globalThis.crypto?.getRandomValues === 'function') {
    const arr = new Uint32Array(1);
    globalThis.crypto.getRandomValues(arr);
    return arr[0] % len;
  }
  return Math.floor(Math.random() * len);
}

function pick<T>(items: readonly T[]): T {
  return items[randomIndex(items.length)];
}

export function generateRandomBrowserUA(family = 'random'): string {
  let fam = family.trim().toLowerCase();
  if (fam === 'chrome_120') fam = 'chrome';
  if (
    fam !== 'chrome' &&
    fam !== 'edge' &&
    fam !== 'firefox' &&
    fam !== 'safari' &&
    fam !== 'ios' &&
    fam !== 'android'
  ) {
    fam = pick(UA_DESKTOP_FAMILIES);
  }
  switch (fam) {
    case 'chrome': {
      const maj = 128 + randomIndex(7);
      return `Mozilla/5.0 (${pick(UA_CHROME_OS)}) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/${maj}.0.0.0 Safari/537.36`;
    }
    case 'edge': {
      const maj = 129 + randomIndex(6);
      return `Mozilla/5.0 (${pick(UA_EDGE_OS)}) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/${maj}.0.0.0 Safari/537.36 Edg/${maj}.0.0.0`;
    }
    case 'firefox': {
      const maj = 130 + randomIndex(6);
      return `Mozilla/5.0 (${pick(UA_FIREFOX_OS)}; rv:${maj}.0) Gecko/20100101 Firefox/${maj}.0`;
    }
    case 'safari':
      return `Mozilla/5.0 (${pick(UA_SAFARI_OS)}) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/${pick(UA_SAFARI_VERSIONS)} Safari/605.1.15`;
    case 'ios': {
      const ver = pick(['17_5', '17_6', '18_0', '18_1', '18_2']);
      return `Mozilla/5.0 (iPhone; CPU iPhone OS ${ver} like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/${ver.replace('_', '.')} Mobile/15E148 Safari/604.1`;
    }
    default: {
      const maj = 129 + randomIndex(6);
      const dev = pick(['Pixel 8', 'Pixel 9', 'SM-S921B', '23127PN0CC']);
      return `Mozilla/5.0 (Linux; Android ${pick(['13', '14', '15'])}; ${dev}) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/${maj}.0.0.0 Mobile Safari/537.36`;
    }
  }
}

export function formatTLSFingerprintLabel(preset?: string, ja3Hash?: string): string {
  const norm = (preset || 'random').trim().toLowerCase();
  if (norm === 'custom') {
    return ja3Hash ? `uTLS · JA3 ${ja3Hash.slice(0, 8)}` : 'uTLS · Custom JA3';
  }
  const match = TLS_FINGERPRINT_PRESETS.find((p) => p.value === norm);
  if (match && match.value !== '' && match.value !== 'random' && match.value !== 'randomized') {
    return `uTLS · ${match.label}`;
  }
  if (norm === 'randomized') return 'uTLS · Randomized';
  return 'uTLS · Random Browser';
}
