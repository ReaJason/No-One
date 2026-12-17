import type {
  HttpRepeaterAuthConfig,
  HttpRepeaterBodyType,
  HttpRepeaterFormDataItem,
  HttpRepeaterKeyValue,
  HttpRepeaterMethod,
  HttpRepeaterSendResponse,
} from '@/types';

export const HTTP_REPEATER_METHODS: readonly HttpRepeaterMethod[] = [
  'GET',
  'POST',
  'PUT',
  'DELETE',
  'PATCH',
  'HEAD',
  'OPTIONS',
];

export const COMMON_HTTP_HEADERS: readonly string[] = [
  'Accept',
  'Accept-Encoding',
  'Accept-Language',
  'Authorization',
  'Cache-Control',
  'Connection',
  'Content-Type',
  'Cookie',
  'Host',
  'If-Match',
  'If-Modified-Since',
  'If-None-Match',
  'Origin',
  'Pragma',
  'Range',
  'Referer',
  'User-Agent',
  'X-API-Key',
  'X-CSRF-Token',
  'X-Forwarded-For',
  'X-Forwarded-Host',
  'X-Forwarded-Proto',
  'X-Real-IP',
  'X-Request-ID',
  'X-Requested-With',
];

export const COMMON_CONTENT_TYPES: readonly string[] = [
  'application/json',
  'application/x-www-form-urlencoded',
  'multipart/form-data',
  'application/xml',
  'text/xml',
  'text/plain; charset=utf-8',
  'text/html',
  'application/octet-stream',
];

export interface RepeaterDraft {
  method: HttpRepeaterMethod;
  url: string;
  queryParams: HttpRepeaterKeyValue[];
  headers: HttpRepeaterKeyValue[];
  bodyType: HttpRepeaterBodyType;
  bodyText: string;
  formData: HttpRepeaterFormDataItem[];
  urlencoded: HttpRepeaterKeyValue[];
  auth: HttpRepeaterAuthConfig;
  timeoutMs: number;
  followRedirects: boolean;
  insecureTls: boolean;
}

export interface RepeaterHistoryEntry {
  id: string;
  timestamp: string;
  method: HttpRepeaterMethod;
  url: string;
  statusCode?: number;
  statusText?: string;
  durationMs?: number;
  bodySize?: number;
  errorCode?: string;
  errorMessage?: string;
  draft: RepeaterDraft;
  response?: HttpRepeaterSendResponse;
  memoryOnly?: boolean;
}

export type RepeaterHistoryLoadError =
  | 'invalid_json'
  | 'invalid_root'
  | 'storage_unavailable'
  | 'partial_invalid';

export interface RepeaterHistoryLoadResult {
  entries: RepeaterHistoryEntry[];
  error?: RepeaterHistoryLoadError;
  invalidCount: number;
  corrupted: boolean;
}

export type RepeaterHistorySaveError = 'quota_exceeded' | 'storage_unavailable';

export type SaveRepeaterHistoryResult =
  | {
      status: 'saved';
      persistedCount: number;
    }
  | {
      status: 'truncated';
      persistedCount: number;
      droppedCount: number;
      error: RepeaterHistorySaveError;
    }
  | {
      status: 'failed';
      persistedCount: number;
      error: RepeaterHistorySaveError;
    };

export interface AppendRepeaterHistoryResult {
  entries: RepeaterHistoryEntry[];
  save: SaveRepeaterHistoryResult;
}

let seq = 1;
export function nextRowId(prefix = 'row'): string {
  seq += 1;
  return `${prefix}-${Date.now().toString(36)}-${seq}`;
}

export function createDefaultDraft(): RepeaterDraft {
  return {
    method: 'GET',
    url: 'http://127.0.0.1:80/',
    queryParams: [],
    headers: [{ id: nextRowId('hdr'), key: 'Accept', value: '*/*', enabled: true }],
    bodyType: 'none',
    bodyText: '',
    formData: [],
    urlencoded: [],
    auth: { type: 'none', in: 'header' },
    timeoutMs: 10000,
    followRedirects: false,
    insecureTls: true,
  };
}

export type RepeaterImportErrorCode =
  | 'empty_input'
  | 'missing_url'
  | 'missing_host'
  | 'invalid_request_line'
  | 'unsupported_method';

export interface RepeaterImportResult {
  draft?: RepeaterDraft;
  error?: RepeaterImportErrorCode;
  invalidMethod?: string;
}

function parseMethod(raw: string): HttpRepeaterMethod | null {
  const upper = raw.trim().toUpperCase();
  if ((HTTP_REPEATER_METHODS as readonly string[]).includes(upper)) {
    return upper as HttpRepeaterMethod;
  }
  return null;
}

function decodeBase64Utf8(b64: string): string | null {
  try {
    const clean = b64.trim();
    if (typeof atob === 'function') {
      const bin = atob(clean);
      const bytes = new Uint8Array(bin.length);
      for (let i = 0; i < bin.length; i += 1) bytes[i] = bin.charCodeAt(i);
      return new TextDecoder().decode(bytes);
    }
    return Buffer.from(clean, 'base64').toString('utf8');
  } catch {
    return null;
  }
}

function encodeBase64Utf8(text: string): string {
  if (typeof btoa === 'function') {
    const bytes = new TextEncoder().encode(text);
    let bin = '';
    for (let i = 0; i < bytes.length; i += 1) {
      bin += String.fromCharCode(bytes[i]);
    }
    return btoa(bin);
  }
  return Buffer.from(text, 'utf8').toString('base64');
}

export function extractQueryParamsFromUrl(rawUrl: string): HttpRepeaterKeyValue[] {
  const qIdx = rawUrl.indexOf('?');
  if (qIdx < 0) return [];
  const hashIdx = rawUrl.indexOf('#', qIdx);
  const queryStr = hashIdx >= 0 ? rawUrl.slice(qIdx + 1, hashIdx) : rawUrl.slice(qIdx + 1);
  if (!queryStr) return [];
  const out: HttpRepeaterKeyValue[] = [];
  for (const part of queryStr.split('&')) {
    if (!part) continue;
    const eq = part.indexOf('=');
    const rawK = eq >= 0 ? part.slice(0, eq) : part;
    const rawV = eq >= 0 ? part.slice(eq + 1) : '';
    let key = rawK;
    let value = rawV;
    try {
      key = decodeURIComponent(rawK.replace(/\+/g, ' '));
    } catch {
      // keep raw
    }
    try {
      value = decodeURIComponent(rawV.replace(/\+/g, ' '));
    } catch {
      // keep raw
    }
    out.push({ id: nextRowId('qp'), key, value, enabled: true });
  }
  return out;
}

export function mergeUrlEditIntoQueryParams(
  newUrl: string,
  prevParams: HttpRepeaterKeyValue[]
): HttpRepeaterKeyValue[] {
  const enabledFromUrl = extractQueryParamsFromUrl(newUrl);
  const disabledPrev = prevParams.filter((p) => !p.enabled);
  const usedPrevIds = new Set<string>();
  const matched = enabledFromUrl.map((item) => {
    const existing = prevParams.find(
      (p) => p.enabled && p.key === item.key && p.id && !usedPrevIds.has(p.id)
    );
    if (existing?.id) {
      usedPrevIds.add(existing.id);
      return { ...item, id: existing.id };
    }
    return item;
  });
  return [...matched, ...disabledPrev];
}

export function applyQueryParamsToUrl(rawUrl: string, params: HttpRepeaterKeyValue[]): string {
  const qIdx = rawUrl.indexOf('?');
  const hashIdx = rawUrl.indexOf('#');
  const hash = hashIdx >= 0 ? rawUrl.slice(hashIdx) : '';
  const beforeHash = hashIdx >= 0 ? rawUrl.slice(0, hashIdx) : rawUrl;
  const base = qIdx >= 0 ? beforeHash.slice(0, qIdx) : beforeHash;
  const parts: string[] = [];
  for (const p of params) {
    if (!p.enabled) continue;
    const k = p.key.trim();
    if (!k) continue;
    parts.push(`${encodeURIComponent(k)}=${encodeURIComponent(p.value)}`);
  }
  return parts.length > 0 ? `${base}?${parts.join('&')}${hash}` : `${base}${hash}`;
}

function tokenizeShellCommand(raw: string): string[] {
  const normalized = raw.replace(/\\\r?\n/g, ' ').trim();
  const tokens: string[] = [];
  let cur = '';
  let inToken = false;
  let i = 0;

  while (i < normalized.length) {
    const ch = normalized[i];
    if (/\s/.test(ch)) {
      if (inToken) {
        tokens.push(cur);
        cur = '';
        inToken = false;
      }
      i += 1;
      continue;
    }

    inToken = true;
    if (ch === '$' && normalized[i + 1] === "'") {
      i += 2;
      while (i < normalized.length && normalized[i] !== "'") {
        if (normalized[i] === '\\' && i + 1 < normalized.length) {
          const esc = normalized[i + 1];
          if (esc === 'n') cur += '\n';
          else if (esc === 'r') cur += '\r';
          else if (esc === 't') cur += '\t';
          else cur += esc;
          i += 2;
        } else {
          cur += normalized[i];
          i += 1;
        }
      }
      if (normalized[i] === "'") i += 1;
      continue;
    }

    if (ch === "'") {
      i += 1;
      while (i < normalized.length && normalized[i] !== "'") {
        cur += normalized[i];
        i += 1;
      }
      if (normalized[i] === "'") i += 1;
      continue;
    }

    if (ch === '"') {
      i += 1;
      while (i < normalized.length && normalized[i] !== '"') {
        if (normalized[i] === '\\' && i + 1 < normalized.length) {
          const next = normalized[i + 1];
          if (next === '"' || next === '\\' || next === '$' || next === '`') {
            cur += next;
            i += 2;
            continue;
          }
        }
        cur += normalized[i];
        i += 1;
      }
      if (normalized[i] === '"') i += 1;
      continue;
    }

    if (ch === '\\' && i + 1 < normalized.length) {
      cur += normalized[i + 1];
      i += 2;
      continue;
    }

    cur += ch;
    i += 1;
  }

  if (inToken) tokens.push(cur);
  return tokens;
}

function extractAuthFromHeaders(headers: HttpRepeaterKeyValue[]): {
  headers: HttpRepeaterKeyValue[];
  auth: HttpRepeaterAuthConfig;
} {
  let auth: HttpRepeaterAuthConfig = { type: 'none', in: 'header' };
  const remaining: HttpRepeaterKeyValue[] = [];
  for (const h of headers) {
    if (h.enabled && h.key.toLowerCase() === 'authorization' && auth.type === 'none') {
      const val = h.value.trim();
      if (/^bearer\s+/i.test(val)) {
        auth = { type: 'bearer', token: val.replace(/^bearer\s+/i, '').trim(), in: 'header' };
        continue;
      }
      if (/^basic\s+/i.test(val)) {
        const decoded = decodeBase64Utf8(val.replace(/^basic\s+/i, '').trim());
        if (decoded !== null) {
          const colon = decoded.indexOf(':');
          auth = {
            type: 'basic',
            username: colon >= 0 ? decoded.slice(0, colon) : decoded,
            password: colon >= 0 ? decoded.slice(colon + 1) : '',
            in: 'header',
          };
          continue;
        }
      }
    }
    remaining.push(h);
  }
  return { headers: remaining, auth };
}

function inferBodyFromContentType(
  rawBody: string,
  contentType: string
): {
  bodyType: HttpRepeaterBodyType;
  bodyText: string;
  urlencoded: HttpRepeaterKeyValue[];
  formData: HttpRepeaterFormDataItem[];
} {
  if (!rawBody) {
    return { bodyType: 'none', bodyText: '', urlencoded: [], formData: [] };
  }
  const ct = contentType.toLowerCase();
  if (ct.includes('application/x-www-form-urlencoded')) {
    const pairs = extractQueryParamsFromUrl(`?${rawBody}`).map((p) => ({
      ...p,
      id: nextRowId('form'),
    }));
    return { bodyType: 'urlencoded', bodyText: '', urlencoded: pairs, formData: [] };
  }
  if (ct.includes('multipart/form-data')) {
    const boundaryMatch = contentType.match(/boundary=(?:"([^"]+)"|([^;\s]+))/i);
    if (boundaryMatch) {
      const boundary = boundaryMatch[1] || boundaryMatch[2];
      const formData = parseMultipartFormData(rawBody, boundary);
      if (formData.length > 0) {
        return { bodyType: 'form_data', bodyText: '', urlencoded: [], formData };
      }
    }
  }
  if (ct.includes('json')) {
    return { bodyType: 'json', bodyText: rawBody, urlencoded: [], formData: [] };
  }
  if (ct.includes('xml')) {
    return { bodyType: 'xml', bodyText: rawBody, urlencoded: [], formData: [] };
  }
  const trimmed = rawBody.trim();
  if (
    (trimmed.startsWith('{') && trimmed.endsWith('}')) ||
    (trimmed.startsWith('[') && trimmed.endsWith(']'))
  ) {
    try {
      JSON.parse(trimmed);
      return { bodyType: 'json', bodyText: rawBody, urlencoded: [], formData: [] };
    } catch {
      // fall through
    }
  }
  if (trimmed.startsWith('<?xml') || (trimmed.startsWith('<') && trimmed.endsWith('>'))) {
    return { bodyType: 'xml', bodyText: rawBody, urlencoded: [], formData: [] };
  }
  return { bodyType: 'raw', bodyText: rawBody, urlencoded: [], formData: [] };
}

function parseMultipartFormData(rawBody: string, boundary: string): HttpRepeaterFormDataItem[] {
  const delim = `--${boundary}`;
  const chunks = rawBody.split(delim);
  const items: HttpRepeaterFormDataItem[] = [];
  for (const chunk of chunks) {
    const trimmed = chunk.trim();
    if (!trimmed || trimmed === '--') continue;
    const sep = chunk.includes('\r\n\r\n') ? '\r\n\r\n' : '\n\n';
    const sepIdx = chunk.indexOf(sep);
    if (sepIdx < 0) continue;
    const headerBlock = chunk.slice(0, sepIdx);
    let bodyVal = chunk.slice(sepIdx + sep.length);
    if (bodyVal.endsWith('\r\n')) bodyVal = bodyVal.slice(0, -2);
    else if (bodyVal.endsWith('\n')) bodyVal = bodyVal.slice(0, -1);

    const dispMatch = headerBlock.match(/Content-Disposition:\s*([^\r\n]+)/i);
    if (!dispMatch) continue;
    const nameMatch = dispMatch[1].match(/\bname="([^"]+)"/i);
    if (!nameMatch) continue;
    const fileMatch = dispMatch[1].match(/\bfilename="([^"]*)"/i);
    const ctMatch = headerBlock.match(/Content-Type:\s*([^\r\n]+)/i);

    if (fileMatch) {
      items.push({
        id: nextRowId('fd'),
        key: nameMatch[1],
        type: 'file',
        file_name: fileMatch[1] || 'upload.bin',
        content_type: ctMatch ? ctMatch[1].trim() : 'application/octet-stream',
        content_base64: encodeBase64Utf8(bodyVal),
        file_size: bodyVal.length,
        enabled: true,
      });
    } else {
      items.push({
        id: nextRowId('fd'),
        key: nameMatch[1],
        type: 'text',
        value: bodyVal,
        enabled: true,
      });
    }
  }
  return items;
}

export function parseCurlCommand(rawInput: string): RepeaterImportResult {
  const tokens = tokenizeShellCommand(rawInput);
  if (tokens.length === 0) {
    return { error: 'empty_input' };
  }

  let idx = 0;
  if (tokens[0] === '$' || tokens[0] === '#') idx += 1;
  if (idx < tokens.length && /^(?:curl(?:\.exe)?)$/i.test(tokens[idx])) idx += 1;

  let explicitMethod: HttpRepeaterMethod | null = null;
  let forceGet = false;
  let url = '';
  let insecureTls = true;
  let followRedirects = false;
  let explicitAuth: HttpRepeaterAuthConfig | null = null;
  const headers: HttpRepeaterKeyValue[] = [];
  const dataParts: string[] = [];
  const formParts: HttpRepeaterFormDataItem[] = [];

  const takeNext = (): string => {
    idx += 1;
    return idx < tokens.length ? tokens[idx] : '';
  };

  while (idx < tokens.length) {
    const tok = tokens[idx];
    if (tok === '-X' || tok === '--request') {
      const rawMethod = takeNext();
      const parsed = parseMethod(rawMethod);
      if (!parsed) {
        return { error: 'unsupported_method', invalidMethod: rawMethod.trim() };
      }
      explicitMethod = parsed;
    } else if (tok.startsWith('-X') && tok.length > 2) {
      const rawMethod = tok.slice(2);
      const parsed = parseMethod(rawMethod);
      if (!parsed) {
        return { error: 'unsupported_method', invalidMethod: rawMethod.trim() };
      }
      explicitMethod = parsed;
    } else if (tok.startsWith('--request=')) {
      const rawMethod = tok.slice('--request='.length);
      const parsed = parseMethod(rawMethod);
      if (!parsed) {
        return { error: 'unsupported_method', invalidMethod: rawMethod.trim() };
      }
      explicitMethod = parsed;
    } else if (tok === '-H' || tok === '--header') {
      const hv = takeNext();
      const colon = hv.indexOf(':');
      if (colon > 0) {
        headers.push({
          id: nextRowId('hdr'),
          key: hv.slice(0, colon).trim(),
          value: hv.slice(colon + 1).trim(),
          enabled: true,
        });
      }
    } else if (
      tok === '-d' ||
      tok === '--data' ||
      tok === '--data-raw' ||
      tok === '--data-binary' ||
      tok === '--data-ascii' ||
      tok === '--data-urlencode'
    ) {
      dataParts.push(takeNext());
    } else if (tok === '-F' || tok === '--form' || tok === '--form-string') {
      const f = takeNext();
      const eq = f.indexOf('=');
      if (eq > 0) {
        const fk = f.slice(0, eq).trim();
        const fv = f.slice(eq + 1);
        if (tok !== '--form-string' && fv.startsWith('@')) {
          const fname = fv.slice(1).split(';')[0].replace(/^"|"$/g, '');
          formParts.push({
            id: nextRowId('fd'),
            key: fk,
            type: 'file',
            file_name: fname.split(/[/\\]/).pop() || 'upload.bin',
            content_type: 'application/octet-stream',
            content_base64: '',
            file_size: 0,
            enabled: true,
          });
        } else {
          formParts.push({
            id: nextRowId('fd'),
            key: fk,
            type: 'text',
            value: fv,
            enabled: true,
          });
        }
      }
    } else if (tok === '-u' || tok === '--user') {
      const creds = takeNext();
      const colon = creds.indexOf(':');
      explicitAuth = {
        type: 'basic',
        username: colon >= 0 ? creds.slice(0, colon) : creds,
        password: colon >= 0 ? creds.slice(colon + 1) : '',
        in: 'header',
      };
    } else if (tok === '-b' || tok === '--cookie') {
      headers.push({ id: nextRowId('hdr'), key: 'Cookie', value: takeNext(), enabled: true });
    } else if (tok === '-A' || tok === '--user-agent') {
      headers.push({ id: nextRowId('hdr'), key: 'User-Agent', value: takeNext(), enabled: true });
    } else if (tok === '-e' || tok === '--referer') {
      headers.push({ id: nextRowId('hdr'), key: 'Referer', value: takeNext(), enabled: true });
    } else if (tok === '-I' || tok === '--head') {
      explicitMethod = 'HEAD';
    } else if (tok === '-G' || tok === '--get') {
      forceGet = true;
    } else if (tok === '-k' || tok === '--insecure') {
      insecureTls = true;
    } else if (tok === '-L' || tok === '--location') {
      followRedirects = true;
    } else if (tok === '--url') {
      url = takeNext();
    } else if (
      tok === '-o' ||
      tok === '--output' ||
      tok === '-x' ||
      tok === '--proxy' ||
      tok === '--connect-timeout' ||
      tok === '-m' ||
      tok === '--max-time' ||
      tok === '--resolve'
    ) {
      takeNext();
    } else if (!tok.startsWith('-') && !url) {
      url = tok;
    }
    idx += 1;
  }

  if (!url) {
    return { error: 'missing_url' };
  }
  if (!/^https?:\/\//i.test(url)) {
    url = `http://${url}`;
  }

  let method: HttpRepeaterMethod = explicitMethod ?? 'GET';
  if (forceGet && dataParts.length > 0) {
    const sep = url.includes('?') ? '&' : '?';
    url = `${url}${sep}${dataParts.join('&')}`;
    dataParts.length = 0;
    if (!explicitMethod) method = 'GET';
  } else if (!explicitMethod && (dataParts.length > 0 || formParts.length > 0)) {
    method = 'POST';
  }

  const contentTypeHeader =
    headers.find((h) => h.key.toLowerCase() === 'content-type')?.value ?? '';
  const { headers: cleanedHeaders, auth: headerAuth } = extractAuthFromHeaders(headers);
  const auth = explicitAuth ?? headerAuth;

  let bodyType: HttpRepeaterBodyType = 'none';
  let bodyText = '';
  let urlencoded: HttpRepeaterKeyValue[] = [];
  let formData: HttpRepeaterFormDataItem[] = [];

  if (formParts.length > 0) {
    bodyType = 'form_data';
    formData = formParts;
  } else if (dataParts.length > 0) {
    const joined = dataParts.join('&');
    const inferred = inferBodyFromContentType(joined, contentTypeHeader);
    bodyType = inferred.bodyType;
    bodyText = inferred.bodyText;
    urlencoded = inferred.urlencoded;
    formData = inferred.formData;
  }

  const queryParams = extractQueryParamsFromUrl(url);

  return {
    draft: {
      method,
      url,
      queryParams,
      headers: cleanedHeaders,
      bodyType,
      bodyText,
      formData,
      urlencoded,
      auth,
      timeoutMs: 10000,
      followRedirects,
      insecureTls,
    },
  };
}

export function parseBurpRawRequest(
  rawInput: string,
  defaultScheme: 'http' | 'https' = 'http'
): RepeaterImportResult {
  const trimmedStart = rawInput.replace(/^\uFEFF/, '').replace(/^(?:\r?\n)+/, '');
  if (!trimmedStart.trim()) {
    return { error: 'empty_input' };
  }

  let headerSection = trimmedStart;
  let bodySection = '';
  const crlfSplit = trimmedStart.indexOf('\r\n\r\n');
  const lfSplit = trimmedStart.indexOf('\n\n');
  if (crlfSplit >= 0 && (lfSplit < 0 || crlfSplit < lfSplit)) {
    headerSection = trimmedStart.slice(0, crlfSplit);
    bodySection = trimmedStart.slice(crlfSplit + 4);
  } else if (lfSplit >= 0) {
    headerSection = trimmedStart.slice(0, lfSplit);
    bodySection = trimmedStart.slice(lfSplit + 2);
  }

  const lines = headerSection.split(/\r?\n/);
  if (lines.length === 0) return { error: 'invalid_request_line' };
  const reqLineMatch = lines[0]
    .trim()
    .match(/^([A-Za-z0-9!#$%&'*+.^_`|~-]+)\s+(\S+)(?:\s+HTTP\/[\d.]+)?$/i);
  if (!reqLineMatch) {
    return { error: 'invalid_request_line' };
  }

  const method = parseMethod(reqLineMatch[1]);
  if (!method) {
    return { error: 'unsupported_method', invalidMethod: reqLineMatch[1].trim() };
  }
  const target = reqLineMatch[2];
  const rawHeaders: HttpRepeaterKeyValue[] = [];
  let hostHeader = '';
  let contentTypeHeader = '';

  for (let i = 1; i < lines.length; i += 1) {
    const line = lines[i];
    const colon = line.indexOf(':');
    if (colon <= 0) continue;
    const k = line.slice(0, colon).trim();
    const v = line.slice(colon + 1).trim();
    const lk = k.toLowerCase();
    if (lk === 'host') {
      hostHeader = v;
      continue;
    }
    if (lk === 'content-length') continue;
    if (lk === 'content-type') contentTypeHeader = v;
    rawHeaders.push({ id: nextRowId('hdr'), key: k, value: v, enabled: true });
  }

  let url: string;
  if (/^https?:\/\//i.test(target)) {
    url = target;
  } else {
    if (!hostHeader) {
      return { error: 'missing_host' };
    }
    const scheme = hostHeader.endsWith(':443') ? 'https' : defaultScheme;
    const normalizedTarget = target.startsWith('/') ? target : `/${target}`;
    url = `${scheme}://${hostHeader}${normalizedTarget}`;
  }

  const { headers: cleanedHeaders, auth } = extractAuthFromHeaders(rawHeaders);
  const inferred = inferBodyFromContentType(bodySection, contentTypeHeader);
  const queryParams = extractQueryParamsFromUrl(url);

  return {
    draft: {
      method,
      url,
      queryParams,
      headers: cleanedHeaders,
      bodyType: inferred.bodyType,
      bodyText: inferred.bodyText,
      formData: inferred.formData,
      urlencoded: inferred.urlencoded,
      auth,
      timeoutMs: 10000,
      followRedirects: false,
      insecureTls: true,
    },
  };
}

export function buildClientRawRequestPreview(draft: RepeaterDraft): string {
  const effectiveUrl = applyQueryParamsToUrl(
    draft.url.trim() || 'http://127.0.0.1/',
    draft.queryParams
  );
  let target = '/';
  let host = '';
  try {
    const u = new URL(/^https?:\/\//i.test(effectiveUrl) ? effectiveUrl : `http://${effectiveUrl}`);
    if (draft.auth.type === 'api_key' && draft.auth.in === 'query' && draft.auth.key?.trim()) {
      u.searchParams.append(draft.auth.key.trim(), draft.auth.value ?? '');
    }
    target = (u.pathname || '/') + (u.search || '');
    host = u.host;
  } catch {
    target = effectiveUrl;
  }

  const headers: Array<{ key: string; value: string }> = draft.headers
    .filter((h) => h.enabled && h.key.trim())
    .map((h) => ({ key: h.key.trim(), value: h.value.trim() }));

  const upsert = (k: string, v: string) => {
    const idx = headers.findIndex((h) => h.key.toLowerCase() === k.toLowerCase());
    if (idx >= 0) headers[idx] = { key: headers[idx].key, value: v };
    else headers.push({ key: k, value: v });
  };

  if (draft.auth.type === 'basic') {
    upsert(
      'Authorization',
      `Basic ${encodeBase64Utf8(`${draft.auth.username ?? ''}:${draft.auth.password ?? ''}`)}`
    );
  } else if (draft.auth.type === 'bearer' && draft.auth.token?.trim()) {
    upsert('Authorization', `Bearer ${draft.auth.token.trim()}`);
  } else if (
    draft.auth.type === 'api_key' &&
    (draft.auth.in ?? 'header') === 'header' &&
    draft.auth.key?.trim()
  ) {
    upsert(draft.auth.key.trim(), draft.auth.value ?? '');
  }

  let bodyPreview = '';
  if (draft.bodyType === 'json') {
    bodyPreview = draft.bodyText;
    if (!headers.some((h) => h.key.toLowerCase() === 'content-type')) {
      headers.push({ key: 'Content-Type', value: 'application/json' });
    }
  } else if (draft.bodyType === 'xml') {
    bodyPreview = draft.bodyText;
    if (!headers.some((h) => h.key.toLowerCase() === 'content-type')) {
      headers.push({ key: 'Content-Type', value: 'application/xml' });
    }
  } else if (draft.bodyType === 'raw') {
    bodyPreview = draft.bodyText;
    if (!headers.some((h) => h.key.toLowerCase() === 'content-type')) {
      headers.push({ key: 'Content-Type', value: 'text/plain; charset=utf-8' });
    }
  } else if (draft.bodyType === 'urlencoded') {
    bodyPreview = draft.urlencoded
      .filter((f) => f.enabled && f.key.trim())
      .map((f) => `${encodeURIComponent(f.key.trim())}=${encodeURIComponent(f.value)}`)
      .join('&');
    if (!headers.some((h) => h.key.toLowerCase() === 'content-type')) {
      headers.push({ key: 'Content-Type', value: 'application/x-www-form-urlencoded' });
    }
  } else if (draft.bodyType === 'form_data') {
    const boundary = '----NoOneBoundaryPreview';
    upsert('Content-Type', `multipart/form-data; boundary=${boundary}`);
    const parts = draft.formData
      .filter((f) => f.enabled && f.key.trim())
      .map((f) => {
        if (f.type === 'file') {
          return `--${boundary}\r\nContent-Disposition: form-data; name="${f.key.trim()}"; filename="${f.file_name || 'upload.bin'}"\r\nContent-Type: ${f.content_type || 'application/octet-stream'}\r\n\r\n[file: ${f.file_name || 'upload.bin'}, ${f.file_size ?? 0} bytes]`;
        }
        return `--${boundary}\r\nContent-Disposition: form-data; name="${f.key.trim()}"\r\n\r\n${f.value ?? ''}`;
      });
    bodyPreview = parts.length > 0 ? `${parts.join('\r\n')}\r\n--${boundary}--` : '';
  }

  const lines: string[] = [`${draft.method} ${target} HTTP/1.1`];
  if (host && !headers.some((h) => h.key.toLowerCase() === 'host')) {
    lines.push(`Host: ${host}`);
  }
  for (const h of headers) {
    lines.push(`${h.key}: ${h.value}`);
  }
  lines.push('');
  if (bodyPreview) lines.push(bodyPreview);
  return lines.join('\r\n');
}

export type ResponseFormat = 'json' | 'xml' | 'html' | 'text';

export function detectResponseFormat(contentType: string, bodyText: string): ResponseFormat {
  const ct = contentType.toLowerCase();
  if (ct.includes('json')) return 'json';
  if (ct.includes('html')) return 'html';
  if (ct.includes('xml')) return 'xml';
  const trimmed = bodyText.trim();
  if (
    (trimmed.startsWith('{') && trimmed.endsWith('}')) ||
    (trimmed.startsWith('[') && trimmed.endsWith(']'))
  ) {
    try {
      JSON.parse(trimmed);
      return 'json';
    } catch {
      // ignore
    }
  }
  if (/^<!doctype\s+html/i.test(trimmed) || /^<html[\s>]/i.test(trimmed)) return 'html';
  if (
    trimmed.startsWith('<?xml') ||
    (/^<[a-zA-Z_][\w:.-]*[\s>]/.test(trimmed) && trimmed.endsWith('>'))
  ) {
    return 'xml';
  }
  return 'text';
}

export function formatXmlOrHtml(source: string): string {
  const trimmed = source.trim();
  if (!trimmed) return '';
  const tokens = trimmed.replace(/>\s*</g, '>\n<').split('\n');
  let indent = 0;
  const out: string[] = [];
  const voidTags = new Set([
    'area',
    'base',
    'br',
    'col',
    'embed',
    'hr',
    'img',
    'input',
    'link',
    'meta',
    'param',
    'source',
    'track',
    'wbr',
  ]);

  for (const rawLine of tokens) {
    const line = rawLine.trim();
    if (!line) continue;
    const isClosing = /^<\/[^>]+>/.test(line);
    const isSelfClosing = line.endsWith('/>') || line.startsWith('<?') || line.startsWith('<!');
    const openMatch = line.match(/^<([a-zA-Z0-9:_-]+)/);
    const hasInlineClose = openMatch && new RegExp(`</${openMatch[1]}\\s*>$`, 'i').test(line);
    const isVoid = openMatch ? voidTags.has(openMatch[1].toLowerCase()) : false;

    if (isClosing) {
      indent = Math.max(0, indent - 1);
    }
    out.push(`${'  '.repeat(indent)}${line}`);
    if (openMatch && !isClosing && !isSelfClosing && !hasInlineClose && !isVoid) {
      indent += 1;
    }
  }
  return out.join('\n');
}

export type MarkupTokenKind = 'comment' | 'doctype' | 'tag' | 'attrName' | 'attrValue' | 'text';

export interface MarkupToken {
  kind: MarkupTokenKind;
  value: string;
}

export function tokenizeMarkup(source: string): MarkupToken[] {
  const tokens: MarkupToken[] = [];
  const re =
    /(<!--[\s\S]*?-->|<!DOCTYPE[^>]*>|<\?[\s\S]*?\?>|<\/?[a-zA-Z0-9:_-]+(?:\s+[^<>]*)?\/?>)/gi;
  let lastIdx = 0;
  let match: RegExpExecArray | null;

  while ((match = re.exec(source)) !== null) {
    if (match.index > lastIdx) {
      tokens.push({ kind: 'text', value: source.slice(lastIdx, match.index) });
    }
    const part = match[0];
    if (part.startsWith('<!--')) {
      tokens.push({ kind: 'comment', value: part });
    } else if (part.startsWith('<!') || part.startsWith('<?')) {
      tokens.push({ kind: 'doctype', value: part });
    } else {
      const innerRe = /^(<\/?[a-zA-Z0-9:_-]+)([\s\S]*?)(\/?>)$/;
      const m = part.match(innerRe);
      if (!m) {
        tokens.push({ kind: 'tag', value: part });
      } else {
        tokens.push({ kind: 'tag', value: m[1] });
        const attrs = m[2];
        const attrRe = /(\s+)([a-zA-Z0-9:_-]+)(?:(=)("[^"]*"|'[^']*'|[^\s>]+))?/g;
        let aLast = 0;
        let am: RegExpExecArray | null;
        while ((am = attrRe.exec(attrs)) !== null) {
          if (am.index > aLast) {
            tokens.push({ kind: 'text', value: attrs.slice(aLast, am.index) });
          }
          tokens.push({ kind: 'text', value: am[1] });
          tokens.push({ kind: 'attrName', value: am[2] });
          if (am[3]) {
            tokens.push({ kind: 'text', value: am[3] });
            tokens.push({ kind: 'attrValue', value: am[4] ?? '' });
          }
          aLast = attrRe.lastIndex;
        }
        if (aLast < attrs.length) {
          tokens.push({ kind: 'text', value: attrs.slice(aLast) });
        }
        tokens.push({ kind: 'tag', value: m[3] });
      }
    }
    lastIdx = re.lastIndex;
  }

  if (lastIdx < source.length) {
    tokens.push({ kind: 'text', value: source.slice(lastIdx) });
  }
  return tokens;
}

const HISTORY_STORAGE_PREFIX = 'noone:http_repeater:history:';
const MAX_HISTORY_ENTRIES = 100;
const FALLBACK_HISTORY_ENTRIES = 25;
const MAX_HISTORY_FILE_B64_CHARS = 262144;

const VALID_BODY_TYPES = new Set<HttpRepeaterBodyType>([
  'none',
  'json',
  'form_data',
  'urlencoded',
  'raw',
  'xml',
]);
const VALID_AUTH_TYPES = new Set(['none', 'basic', 'bearer', 'api_key']);

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isValidMethod(value: unknown): value is HttpRepeaterMethod {
  return typeof value === 'string' && (HTTP_REPEATER_METHODS as readonly string[]).includes(value);
}

function validateKeyValueRows(raw: unknown): HttpRepeaterKeyValue[] | null {
  if (!Array.isArray(raw)) return null;
  const rows: HttpRepeaterKeyValue[] = [];
  for (const item of raw) {
    if (!isPlainRecord(item)) return null;
    if (typeof item.key !== 'string' || typeof item.value !== 'string') return null;
    if (typeof item.enabled !== 'boolean') return null;
    if (item.id !== undefined && typeof item.id !== 'string') return null;
    rows.push({
      id: item.id,
      key: item.key,
      value: item.value,
      enabled: item.enabled,
    });
  }
  return rows;
}

function validateFormDataRows(raw: unknown): HttpRepeaterFormDataItem[] | null {
  if (!Array.isArray(raw)) return null;
  const rows: HttpRepeaterFormDataItem[] = [];
  for (const item of raw) {
    if (!isPlainRecord(item)) return null;
    if (typeof item.key !== 'string') return null;
    if (item.type !== 'text' && item.type !== 'file') return null;
    if (typeof item.enabled !== 'boolean') return null;
    if (item.id !== undefined && typeof item.id !== 'string') return null;
    if (item.value !== undefined && typeof item.value !== 'string') return null;
    if (item.file_name !== undefined && typeof item.file_name !== 'string') return null;
    if (item.content_type !== undefined && typeof item.content_type !== 'string') return null;
    if (item.content_base64 !== undefined && typeof item.content_base64 !== 'string') return null;
    if (
      item.file_size !== undefined &&
      (typeof item.file_size !== 'number' || !Number.isFinite(item.file_size) || item.file_size < 0)
    ) {
      return null;
    }
    rows.push({
      id: item.id,
      key: item.key,
      type: item.type,
      value: item.value,
      file_name: item.file_name,
      content_type: item.content_type,
      content_base64: item.content_base64,
      file_size: item.file_size,
      enabled: item.enabled,
    });
  }
  return rows;
}

function validateAuthConfig(raw: unknown): HttpRepeaterAuthConfig | null {
  if (!isPlainRecord(raw)) return null;
  if (typeof raw.type !== 'string' || !VALID_AUTH_TYPES.has(raw.type)) return null;
  if (raw.username !== undefined && typeof raw.username !== 'string') return null;
  if (raw.password !== undefined && typeof raw.password !== 'string') return null;
  if (raw.token !== undefined && typeof raw.token !== 'string') return null;
  if (raw.key !== undefined && typeof raw.key !== 'string') return null;
  if (raw.value !== undefined && typeof raw.value !== 'string') return null;
  if (raw.in !== undefined && raw.in !== 'header' && raw.in !== 'query') return null;
  return {
    type: raw.type as HttpRepeaterAuthConfig['type'],
    username: raw.username,
    password: raw.password,
    token: raw.token,
    key: raw.key,
    value: raw.value,
    in: raw.in,
  };
}

function validateRepeaterDraft(raw: unknown): RepeaterDraft | null {
  if (!isPlainRecord(raw)) return null;
  if (!isValidMethod(raw.method)) return null;
  if (typeof raw.url !== 'string') return null;
  if (
    typeof raw.bodyType !== 'string' ||
    !VALID_BODY_TYPES.has(raw.bodyType as HttpRepeaterBodyType)
  ) {
    return null;
  }
  if (typeof raw.bodyText !== 'string') return null;
  if (typeof raw.timeoutMs !== 'number' || !Number.isFinite(raw.timeoutMs) || raw.timeoutMs <= 0) {
    return null;
  }
  if (typeof raw.followRedirects !== 'boolean' || typeof raw.insecureTls !== 'boolean') {
    return null;
  }
  const queryParams = validateKeyValueRows(raw.queryParams);
  const headers = validateKeyValueRows(raw.headers);
  const urlencoded = validateKeyValueRows(raw.urlencoded);
  const formData = validateFormDataRows(raw.formData);
  const auth = validateAuthConfig(raw.auth);
  if (!queryParams || !headers || !urlencoded || !formData || !auth) {
    return null;
  }
  return {
    method: raw.method,
    url: raw.url,
    queryParams,
    headers,
    bodyType: raw.bodyType as HttpRepeaterBodyType,
    bodyText: raw.bodyText,
    formData,
    urlencoded,
    auth,
    timeoutMs: raw.timeoutMs,
    followRedirects: raw.followRedirects,
    insecureTls: raw.insecureTls,
  };
}

function validateRepeaterHistoryEntry(raw: unknown): RepeaterHistoryEntry | null {
  if (!isPlainRecord(raw)) return null;
  if (typeof raw.id !== 'string' || !raw.id.trim()) return null;
  if (typeof raw.timestamp !== 'string' || !raw.timestamp.trim()) return null;
  if (!isValidMethod(raw.method)) return null;
  if (typeof raw.url !== 'string') return null;
  if (
    raw.statusCode !== undefined &&
    (typeof raw.statusCode !== 'number' || !Number.isFinite(raw.statusCode))
  ) {
    return null;
  }
  if (raw.statusText !== undefined && typeof raw.statusText !== 'string') return null;
  if (
    raw.durationMs !== undefined &&
    (typeof raw.durationMs !== 'number' || !Number.isFinite(raw.durationMs) || raw.durationMs < 0)
  ) {
    return null;
  }
  if (
    raw.bodySize !== undefined &&
    (typeof raw.bodySize !== 'number' || !Number.isFinite(raw.bodySize) || raw.bodySize < 0)
  ) {
    return null;
  }
  if (raw.errorCode !== undefined && typeof raw.errorCode !== 'string') return null;
  const draft = validateRepeaterDraft(raw.draft);
  if (!draft) return null;

  return {
    id: raw.id,
    timestamp: raw.timestamp,
    method: raw.method,
    url: raw.url,
    statusCode: raw.statusCode,
    statusText: raw.statusText,
    durationMs: raw.durationMs,
    bodySize: raw.bodySize,
    errorCode: raw.errorCode,
    draft,
  };
}

export function parseRepeaterHistoryPayload(raw: string): RepeaterHistoryLoadResult {
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return { entries: [], error: 'invalid_json', invalidCount: 0, corrupted: true };
  }
  if (!Array.isArray(parsed)) {
    return { entries: [], error: 'invalid_root', invalidCount: 0, corrupted: true };
  }

  const seenIds = new Set<string>();
  const entries: RepeaterHistoryEntry[] = [];
  let invalidCount = 0;

  for (const item of parsed) {
    const validated = validateRepeaterHistoryEntry(item);
    if (!validated || seenIds.has(validated.id)) {
      invalidCount += 1;
      continue;
    }
    seenIds.add(validated.id);
    entries.push(validated);
  }

  if (invalidCount > 0) {
    return {
      entries: entries.slice(0, MAX_HISTORY_ENTRIES),
      error: 'partial_invalid',
      invalidCount,
      corrupted: true,
    };
  }

  return {
    entries: entries.slice(0, MAX_HISTORY_ENTRIES),
    invalidCount: 0,
    corrupted: false,
  };
}

function classifyHistoryStorageError(err: unknown): RepeaterHistorySaveError {
  if (err && typeof err === 'object') {
    const rec = err as { name?: unknown; code?: unknown };
    if (
      rec.name === 'QuotaExceededError' ||
      rec.name === 'NS_ERROR_DOM_QUOTA_REACHED' ||
      rec.code === 22 ||
      rec.code === 1014
    ) {
      return 'quota_exceeded';
    }
  }
  return 'storage_unavailable';
}

function stripMemoryFlag(entries: readonly RepeaterHistoryEntry[]): RepeaterHistoryEntry[] {
  return entries.map((entry) => {
    const { memoryOnly: _, ...persisted } = entry;
    return persisted;
  });
}

export function historyStorageKey(siteId: string): string {
  return `${HISTORY_STORAGE_PREFIX}${siteId}`;
}

export function loadRepeaterHistory(siteId: string): RepeaterHistoryLoadResult {
  if (!siteId) {
    return { entries: [], invalidCount: 0, corrupted: false };
  }
  if (typeof localStorage === 'undefined') {
    return { entries: [], error: 'storage_unavailable', invalidCount: 0, corrupted: false };
  }
  try {
    const raw = localStorage.getItem(historyStorageKey(siteId));
    if (raw === null) {
      return { entries: [], invalidCount: 0, corrupted: false };
    }
    return parseRepeaterHistoryPayload(raw);
  } catch {
    return { entries: [], error: 'storage_unavailable', invalidCount: 0, corrupted: false };
  }
}

function sanitizeDraftForHistory(draft: RepeaterDraft): RepeaterDraft {
  return {
    ...draft,
    queryParams: draft.queryParams.map((p) => ({ ...p })),
    headers: draft.headers.map((h) => ({ ...h })),
    urlencoded: draft.urlencoded.map((u) => ({ ...u })),
    auth: { ...draft.auth },
    formData: draft.formData.map((f) => {
      if (f.type === 'file' && (f.content_base64?.length ?? 0) > MAX_HISTORY_FILE_B64_CHARS) {
        return { ...f, content_base64: '' };
      }
      return { ...f };
    }),
  };
}

export function saveRepeaterHistory(
  siteId: string,
  entries: readonly RepeaterHistoryEntry[]
): SaveRepeaterHistoryResult {
  if (!siteId || typeof localStorage === 'undefined') {
    return { status: 'failed', persistedCount: 0, error: 'storage_unavailable' };
  }
  const trimmed = stripMemoryFlag(entries.slice(0, MAX_HISTORY_ENTRIES));
  const key = historyStorageKey(siteId);
  try {
    localStorage.setItem(key, JSON.stringify(trimmed));
    return { status: 'saved', persistedCount: trimmed.length };
  } catch (err) {
    const firstErr = classifyHistoryStorageError(err);
    if (firstErr === 'quota_exceeded' && trimmed.length > FALLBACK_HISTORY_ENTRIES) {
      const reduced = trimmed.slice(0, FALLBACK_HISTORY_ENTRIES);
      try {
        localStorage.setItem(key, JSON.stringify(reduced));
        return {
          status: 'truncated',
          persistedCount: reduced.length,
          droppedCount: trimmed.length - reduced.length,
          error: 'quota_exceeded',
        };
      } catch (fallbackErr) {
        return {
          status: 'failed',
          persistedCount: 0,
          error: classifyHistoryStorageError(fallbackErr),
        };
      }
    }
    return { status: 'failed', persistedCount: 0, error: firstErr };
  }
}

export function clearRepeaterHistoryStorage(siteId: string): SaveRepeaterHistoryResult {
  if (!siteId || typeof localStorage === 'undefined') {
    return { status: 'failed', persistedCount: 0, error: 'storage_unavailable' };
  }
  try {
    localStorage.removeItem(historyStorageKey(siteId));
    return { status: 'saved', persistedCount: 0 };
  } catch (err) {
    return {
      status: 'failed',
      persistedCount: 0,
      error: classifyHistoryStorageError(err),
    };
  }
}

export function createMemoryRepeaterHistoryEntry(
  entry: Omit<RepeaterHistoryEntry, 'id' | 'timestamp' | 'memoryOnly'>
): RepeaterHistoryEntry {
  return {
    ...entry,
    id: nextRowId('hist'),
    timestamp: new Date().toISOString(),
    draft: sanitizeDraftForHistory(entry.draft),
    memoryOnly: true,
  };
}

export function appendRepeaterHistory(
  siteId: string,
  prev: readonly RepeaterHistoryEntry[],
  entry: Omit<RepeaterHistoryEntry, 'id' | 'timestamp' | 'memoryOnly'>
): AppendRepeaterHistoryResult {
  const nextItem: RepeaterHistoryEntry = {
    ...entry,
    id: nextRowId('hist'),
    timestamp: new Date().toISOString(),
    draft: sanitizeDraftForHistory(entry.draft),
  };
  const candidate = [nextItem, ...prev].slice(0, MAX_HISTORY_ENTRIES);
  const save = saveRepeaterHistory(siteId, candidate);

  if (save.status === 'saved') {
    return {
      entries: stripMemoryFlag(candidate),
      save,
    };
  }
  if (save.status === 'truncated') {
    return {
      entries: stripMemoryFlag(candidate.slice(0, save.persistedCount)),
      save,
    };
  }
  return {
    entries: [{ ...nextItem, memoryOnly: true }, ...prev].slice(0, MAX_HISTORY_ENTRIES),
    save,
  };
}

export function formatByteSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes < 10240 ? 2 : 1)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}
