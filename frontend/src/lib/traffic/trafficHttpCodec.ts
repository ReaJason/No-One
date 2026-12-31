import {
  defaultEncodingForCarrier,
  effectiveTrafficProtocol,
  sanitizeTrafficProfile,
} from './trafficProfile.ts';
import type {
  TrafficCarrier,
  TrafficMatchRule,
  TrafficProfile,
  TrafficRequestSpec,
} from '../../types.ts';

const PAYLOAD_TOKEN = '{{payload}}';
const MULTIPART_BOUNDARY = '----NoOneFormBoundary';

export type RawHttpRequestError =
  | 'invalid_request_line'
  | 'invalid_method'
  | 'missing_payload'
  | 'multiple_payloads'
  | 'get_body_not_allowed'
  | 'partial_field_payload';

export type RawHttpResponseError =
  | 'invalid_status_line'
  | 'missing_payload'
  | 'multiple_payloads'
  | 'partial_field_payload';

export type ParseRawHttpResult<E extends string> =
  | { ok: true; profile: TrafficProfile }
  | { ok: false; error: E };

function deriveTemplateAnchors(template: string): { left: string; right: string } | null {
  const parts = template.split(PAYLOAD_TOKEN);
  if (parts.length !== 2) return null;
  let left = parts[0];
  let right = parts[1];
  const lastClose = left.lastIndexOf('}}');
  if (lastClose >= 0) left = left.slice(lastClose + 2);
  const nextOpen = right.indexOf('{{');
  if (nextOpen >= 0) right = right.slice(0, nextOpen);
  return { left, right };
}

function countOccurrences(text: string, needle: string): number {
  if (!needle) return 0;
  let count = 0;
  let pos = 0;
  while (true) {
    const idx = text.indexOf(needle, pos);
    if (idx < 0) return count;
    count++;
    pos = idx + needle.length;
  }
}

function encodeValueKeepingPlaceholders(value: string): string {
  return value
    .split(/(\{\{[^}]+\}\})/g)
    .map((part) => (part.startsWith('{{') && part.endsWith('}}') ? part : encodeURIComponent(part)))
    .join('');
}

function formatQueryString(
  queryParams: Record<string, string> | undefined,
  carrier: TrafficCarrier,
  match?: TrafficMatchRule[]
): string {
  const parts: string[] = [];
  const seen = new Set<string>();
  for (const [key, value] of Object.entries(queryParams || {})) {
    seen.add(key);
    parts.push(`${encodeURIComponent(key)}=${encodeValueKeepingPlaceholders(value)}`);
  }
  for (const rule of match || []) {
    if (rule.location !== 'query') continue;
    const name = rule.name.trim();
    if (!name || seen.has(name)) continue;
    if (carrier.type === 'query' && (carrier.field_name?.trim() || 'payload') === name) continue;
    const value = rule.op === 'exists' ? rule.value?.trim() || '1' : (rule.value ?? '');
    if (!value) continue;
    seen.add(name);
    parts.push(`${encodeURIComponent(name)}=${encodeURIComponent(value)}`);
  }
  if (carrier.type === 'query') {
    const name = carrier.field_name?.trim() || 'payload';
    parts.push(`${encodeURIComponent(name)}=${PAYLOAD_TOKEN}`);
  }
  return parts.length > 0 ? `?${parts.join('&')}` : '';
}

function getRequestPathFromMatch(match: TrafficMatchRule[] | undefined, isWS: boolean): string {
  const pathRule = (match || []).find((r) => r.location === 'path' && r.value?.trim());
  if (pathRule?.value?.trim()) {
    const v = pathRule.value.trim();
    return v.startsWith('/') ? v : `/${v}`;
  }
  return isWS ? '/ws' : '/';
}

function formatHeaderNameValues(
  headers: Record<string, string> | undefined,
  match?: TrafficMatchRule[],
  carrier?: TrafficCarrier
): string[] {
  const lines: string[] = [];
  const seenLower = new Set<string>();
  for (const [key, value] of Object.entries(headers || {})) {
    const trimmedKey = key.trim();
    if (!trimmedKey) continue;
    seenLower.add(trimmedKey.toLowerCase());
    lines.push(`${trimmedKey}: ${value}`);
  }
  const carrierHeaderLower =
    carrier?.type === 'header' ? (carrier.field_name?.trim() || 'X-Trace-Data').toLowerCase() : '';
  for (const rule of match || []) {
    if (rule.location !== 'header') continue;
    const name = rule.name.trim();
    const lower = name.toLowerCase();
    if (!name || seenLower.has(lower) || lower === carrierHeaderLower) continue;
    const value = rule.op === 'exists' ? rule.value?.trim() || '1' : (rule.value ?? '');
    if (!value) continue;
    seenLower.add(lower);
    lines.push(`${name}: ${value}`);
  }
  return lines;
}

function formatCookies(
  cookies: Record<string, string> | undefined,
  carrier: TrafficCarrier,
  match?: TrafficMatchRule[]
): string {
  const parts: string[] = [];
  const seen = new Set<string>();
  for (const [key, value] of Object.entries(cookies || {})) {
    const trimmedKey = key.trim();
    if (!trimmedKey) continue;
    seen.add(trimmedKey);
    parts.push(`${trimmedKey}=${value}`);
  }
  for (const rule of match || []) {
    if (rule.location !== 'cookie') continue;
    const name = rule.name.trim();
    if (!name || seen.has(name)) continue;
    if (carrier.type === 'cookie' && (carrier.field_name?.trim() || 'nn_req') === name) continue;
    const value = rule.op === 'exists' ? rule.value?.trim() || '1' : (rule.value ?? '');
    if (!value) continue;
    seen.add(name);
    parts.push(`${name}=${value}`);
  }
  if (carrier.type === 'cookie') {
    const name = carrier.field_name?.trim() || 'nn_req';
    parts.push(`${name}=${PAYLOAD_TOKEN}`);
  }
  return parts.join('; ');
}

function hasHeaderCaseInsensitive(
  headers: Record<string, string> | undefined,
  target: string
): boolean {
  const lower = target.toLowerCase();
  return Object.keys(headers || {}).some((k) => k.trim().toLowerCase() === lower);
}

function reasonPhraseForStatus(statusCode: number): string {
  switch (statusCode) {
    case 200:
      return 'OK';
    case 201:
      return 'Created';
    case 202:
      return 'Accepted';
    case 204:
      return 'No Content';
    default:
      return 'OK';
  }
}

export function formatRawHttpRequest(profile: TrafficProfile): string {
  const req = profile.request;
  const isWS = effectiveTrafficProtocol(profile) === 'ws';
  const path = getRequestPathFromMatch(req.match, isWS);
  const query = formatQueryString(req.query_params, req.carrier, req.match);

  if (isWS) {
    const lines = [
      `GET ${path}${query} HTTP/1.1`,
      'Host: target.example',
      'Upgrade: websocket',
      'Connection: Upgrade',
      'Sec-WebSocket-Version: 13',
    ];
    for (const hLine of formatHeaderNameValues(req.headers, req.match, req.carrier)) {
      const lowerName = hLine.slice(0, hLine.indexOf(':')).toLowerCase();
      if (
        lowerName === 'host' ||
        lowerName === 'upgrade' ||
        lowerName === 'connection' ||
        lowerName === 'sec-websocket-version' ||
        lowerName === 'content-length'
      ) {
        continue;
      }
      lines.push(hLine);
    }
    const cookieVal = formatCookies(req.cookies, req.carrier, req.match);
    if (cookieVal) {
      lines.push(`Cookie: ${cookieVal}`);
    }
    const body =
      req.carrier.type === 'template' && req.carrier.template?.includes(PAYLOAD_TOKEN)
        ? req.carrier.template
        : PAYLOAD_TOKEN;
    lines.push('', body);
    return lines.join('\n');
  }

  const lines = [`${req.method} ${path}${query} HTTP/1.1`, 'Host: target.example'];

  const rawContentType = req.content_type?.trim() || '';
  if (req.carrier.type === 'multipart_field') {
    if (!rawContentType) {
      lines.push(`Content-Type: multipart/form-data; boundary=${MULTIPART_BOUNDARY}`);
    } else if (!/boundary=/i.test(rawContentType)) {
      lines.push(`Content-Type: ${rawContentType}; boundary=${MULTIPART_BOUNDARY}`);
    } else {
      lines.push(`Content-Type: ${rawContentType}`);
    }
  } else if (rawContentType) {
    lines.push(`Content-Type: ${rawContentType}`);
  } else if (req.carrier.type === 'form_field') {
    lines.push('Content-Type: application/x-www-form-urlencoded');
  }

  for (const hLine of formatHeaderNameValues(req.headers, req.match, req.carrier)) {
    const lowerName = hLine.slice(0, hLine.indexOf(':')).toLowerCase();
    if (
      lowerName === 'host' ||
      lowerName === 'content-type' ||
      lowerName === 'content-length' ||
      lowerName === 'cookie'
    ) {
      continue;
    }
    lines.push(hLine);
  }

  if (req.carrier.type === 'header') {
    const fieldName = req.carrier.field_name?.trim() || 'X-Trace-Data';
    lines.push(`${fieldName}: ${PAYLOAD_TOKEN}`);
  }

  const cookieVal = formatCookies(req.cookies, req.carrier, req.match);
  if (cookieVal) {
    lines.push(`Cookie: ${cookieVal}`);
  }

  if (
    req.method === 'GET' ||
    req.carrier.type === 'header' ||
    req.carrier.type === 'cookie' ||
    req.carrier.type === 'query'
  ) {
    lines.push('', '');
    return lines.join('\n').replace(/\n\n$/, '\n\n');
  }

  let body = PAYLOAD_TOKEN;
  if (req.carrier.type === 'template') {
    body = req.carrier.template?.includes(PAYLOAD_TOKEN)
      ? req.carrier.template
      : `{"data":"${PAYLOAD_TOKEN}"}`;
  } else if (req.carrier.type === 'form_field') {
    const parts: string[] = [];
    for (const [k, v] of Object.entries(req.carrier.extra_fields || {})) {
      parts.push(`${encodeURIComponent(k)}=${encodeValueKeepingPlaceholders(v)}`);
    }
    const fieldName = req.carrier.field_name?.trim() || 'payload';
    parts.push(`${encodeURIComponent(fieldName)}=${PAYLOAD_TOKEN}`);
    body = parts.join('&');
  } else if (req.carrier.type === 'multipart_field') {
    const fieldName = req.carrier.field_name?.trim() || 'file';
    const fileName = req.carrier.file_name?.trim() || '';
    const partCT = req.carrier.part_content_type?.trim() || 'application/octet-stream';
    const boundary =
      rawContentType.match(/boundary=([^\s;]+)/i)?.[1]?.replace(/^"|"$/g, '') || MULTIPART_BOUNDARY;
    const partLines: string[] = [];
    for (const [k, v] of Object.entries(req.carrier.extra_fields || {})) {
      partLines.push(`--${boundary}`, `Content-Disposition: form-data; name="${k}"`, '', v);
    }
    const disposition = fileName
      ? `Content-Disposition: form-data; name="${fieldName}"; filename="${fileName}"`
      : `Content-Disposition: form-data; name="${fieldName}"`;
    partLines.push(
      `--${boundary}`,
      disposition,
      `Content-Type: ${partCT}`,
      '',
      PAYLOAD_TOKEN,
      `--${boundary}--`
    );
    body = partLines.join('\n');
  }

  lines.push('', body);
  return lines.join('\n');
}

export function formatRawHttpResponse(profile: TrafficProfile): string {
  const resp = profile.response;
  const isWS = effectiveTrafficProtocol(profile) === 'ws';

  if (isWS) {
    const body =
      resp.carrier.type === 'template' && resp.carrier.template?.includes(PAYLOAD_TOKEN)
        ? resp.carrier.template
        : PAYLOAD_TOKEN;
    return [
      'HTTP/1.1 101 Switching Protocols',
      'Upgrade: websocket',
      'Connection: Upgrade',
      '',
      body,
    ].join('\n');
  }

  const statusCode = resp.status_code || 200;
  const lines = [`HTTP/1.1 ${statusCode} ${reasonPhraseForStatus(statusCode)}`];
  if (resp.content_type?.trim()) {
    lines.push(`Content-Type: ${resp.content_type.trim()}`);
  }
  if (!hasHeaderCaseInsensitive(resp.headers, 'cache-control')) {
    lines.push('Cache-Control: no-store');
  }
  for (const hLine of formatHeaderNameValues(resp.headers)) {
    const lowerName = hLine.slice(0, hLine.indexOf(':')).toLowerCase();
    if (
      lowerName === 'content-type' ||
      lowerName === 'content-length' ||
      lowerName === 'set-cookie'
    ) {
      continue;
    }
    lines.push(hLine);
  }
  if (resp.carrier.type === 'header') {
    const fieldName = resp.carrier.field_name?.trim() || 'X-Trace-Ack';
    lines.push(`${fieldName}: ${PAYLOAD_TOKEN}`);
  }
  if (resp.carrier.type === 'cookie') {
    const fieldName = resp.carrier.field_name?.trim() || 'nn_resp';
    lines.push(`Set-Cookie: ${fieldName}=${PAYLOAD_TOKEN}; Path=/; HttpOnly`);
  }

  if (resp.carrier.type === 'header' || resp.carrier.type === 'cookie') {
    lines.push('', '');
    return lines.join('\n');
  }

  const body =
    resp.carrier.type === 'template' && resp.carrier.template?.includes(PAYLOAD_TOKEN)
      ? resp.carrier.template
      : PAYLOAD_TOKEN;
  lines.push('', body);
  return lines.join('\n');
}

function splitHeadAndBody(raw: string): { head: string; body: string } {
  const normalized = raw.replace(/\r\n/g, '\n');
  const sepIdx = normalized.indexOf('\n\n');
  if (sepIdx < 0) {
    return { head: normalized, body: '' };
  }
  return {
    head: normalized.slice(0, sepIdx),
    body: normalized.slice(sepIdx + 2),
  };
}

function parseQueryPairs(rawQuery: string): Array<{ key: string; value: string }> {
  if (!rawQuery) return [];
  const pairs: Array<{ key: string; value: string }> = [];
  for (const part of rawQuery.split('&')) {
    if (!part) continue;
    const eqIdx = part.indexOf('=');
    const rawKey = eqIdx >= 0 ? part.slice(0, eqIdx) : part;
    const rawVal = eqIdx >= 0 ? part.slice(eqIdx + 1) : '';
    const key = decodeSafe(rawKey);
    const value = rawVal.split(PAYLOAD_TOKEN).map(decodeSafe).join(PAYLOAD_TOKEN);
    pairs.push({ key, value });
  }
  return pairs;
}

function decodeSafe(s: string): string {
  try {
    return decodeURIComponent(s.replace(/\+/g, ' '));
  } catch {
    return s;
  }
}

function parseCookiePairs(headerValue: string): Array<{ key: string; value: string }> {
  const pairs: Array<{ key: string; value: string }> = [];
  for (const part of headerValue.split(';')) {
    const trimmed = part.trim();
    if (!trimmed) continue;
    const eqIdx = trimmed.indexOf('=');
    if (eqIdx <= 0) continue;
    pairs.push({
      key: trimmed.slice(0, eqIdx).trim(),
      value: trimmed.slice(eqIdx + 1).trim(),
    });
  }
  return pairs;
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

function resolveTemplateAnchors(
  nextTemplate: string,
  baseCarrier: TrafficCarrier
): { left: string; right: string } {
  const derived = deriveTemplateAnchors(nextTemplate);
  if (!derived) return { left: '', right: '' };
  if (baseCarrier.type !== 'template') {
    return derived;
  }
  const prevDerived = deriveTemplateAnchors(baseCarrier.template || '');
  const sameTemplate = (baseCarrier.template || '') === nextTemplate;
  let left = derived.left;
  let right = derived.right;
  const prevLeft = baseCarrier.left_anchor || '';
  if (
    prevLeft &&
    !prevLeft.includes('{{') &&
    derived.left.endsWith(prevLeft) &&
    (sameTemplate || prevDerived?.left !== prevLeft)
  ) {
    left = prevLeft;
  }
  const prevRight = baseCarrier.right_anchor || '';
  if (
    prevRight &&
    !prevRight.includes('{{') &&
    derived.right.startsWith(prevRight) &&
    (sameTemplate || prevDerived?.right !== prevRight)
  ) {
    right = prevRight;
  }
  return { left, right };
}

function parseMultipartPayload(
  body: string,
  rawBoundary: string,
  baseCarrier: TrafficCarrier
): { carrier: TrafficCarrier } | null {
  const boundaryRe = rawBoundary
    ? new RegExp(`^\\s*--${escapeRegExp(rawBoundary)}(?:--)?\\s*$`, 'm')
    : /^\s*--[^\n]+\s*$/m;
  const blocks = body.split(boundaryRe);
  const extraFields: Record<string, string> = {};
  let detectedCarrier: TrafficCarrier | null = null;

  for (const rawBlock of blocks) {
    const block = rawBlock.replace(/^\n+|\n+$/g, '');
    if (!block || block === '--') continue;
    const { head, body: partBody } = splitHeadAndBody(block);
    const dispMatch = head.match(/content-disposition:\s*form-data;\s*([^\n]+)/i);
    if (!dispMatch) continue;
    const params = dispMatch[1];
    const nameMatch = params.match(/name="([^"]+)"/i);
    if (!nameMatch) continue;
    const fieldName = nameMatch[1];
    const fileMatch = params.match(/filename="([^"]*)"/i);
    const ctMatch = head.match(/content-type:\s*([^\n]+)/i);

    if (partBody.includes(PAYLOAD_TOKEN)) {
      const parsedFileName = fileMatch ? fileMatch[1].trim() : '';
      detectedCarrier = {
        type: 'multipart_field',
        field_name: fieldName,
        ...(parsedFileName ? { file_name: parsedFileName } : {}),
        part_content_type:
          ctMatch?.[1]?.trim() || baseCarrier.part_content_type || 'application/octet-stream',
      };
    } else {
      extraFields[fieldName] = partBody;
    }
  }

  if (!detectedCarrier) return null;
  if (Object.keys(extraFields).length > 0) {
    detectedCarrier.extra_fields = extraFields;
  }
  return { carrier: detectedCarrier };
}

function syncMatchRules(
  baseMatch: TrafficMatchRule[] | undefined,
  prevHeaders: Record<string, string> | undefined,
  nextHeaders: Record<string, string>,
  nextCookies: Record<string, string>,
  nextQueryParams: Record<string, string>,
  prevPath: string,
  nextPath: string,
  prevCarrier: TrafficCarrier,
  nextCarrier: TrafficCarrier,
  isWS: boolean
): TrafficMatchRule[] | undefined {
  const defaultPath = isWS ? '/ws' : '/';
  const pathChanged = prevPath !== nextPath;
  if ((!baseMatch || baseMatch.length === 0) && !pathChanged) return baseMatch;

  const nextHeaderEntries = Object.entries(nextHeaders);
  const findHeaderCI = (name: string) =>
    nextHeaderEntries.find(([k]) => k.toLowerCase() === name.toLowerCase());
  const hasStaticFieldForLocation = (loc: 'header' | 'cookie' | 'query', name: string): boolean => {
    if (loc === 'header') return Boolean(findHeaderCI(name));
    if (loc === 'cookie') return Object.prototype.hasOwnProperty.call(nextCookies, name);
    return Object.prototype.hasOwnProperty.call(nextQueryParams, name);
  };

  const isMatchCarrier = (t: TrafficCarrier['type']): t is 'header' | 'cookie' | 'query' =>
    t === 'header' || t === 'cookie' || t === 'query';
  const prevNonBodyCarrier = isMatchCarrier(prevCarrier.type);

  // Sync renamed single header gate if old header disappeared and exactly one new header appeared.
  const prevHeaderNamesLower = new Set(Object.keys(prevHeaders || {}).map((k) => k.toLowerCase()));
  const addedHeaders = nextHeaderEntries.filter(
    ([k]) => !prevHeaderNamesLower.has(k.toLowerCase())
  );
  const sourceRules = (baseMatch || []).map((r) => ({ ...r }));
  const missingExactHeaderRules = sourceRules.filter(
    (r) => r.location === 'header' && r.op === 'exact' && !findHeaderCI(r.name)
  );

  const nextRules: TrafficMatchRule[] = [];
  let updatedPathRule = false;

  for (const rule of sourceRules) {
    if (rule.location === 'path') {
      if (pathChanged) {
        if (nextPath === defaultPath) {
          continue;
        }
        if (!updatedPathRule) {
          rule.op = 'exact';
          rule.value = nextPath;
          updatedPathRule = true;
        }
      }
      nextRules.push(rule);
      continue;
    }
    if (
      rule.op === 'exists' &&
      prevNonBodyCarrier &&
      rule.location === prevCarrier.type &&
      rule.name.toLowerCase() === (prevCarrier.field_name || '').toLowerCase()
    ) {
      if (isMatchCarrier(nextCarrier.type)) {
        rule.location = nextCarrier.type;
        rule.name = nextCarrier.field_name || rule.name;
        nextRules.push(rule);
      } else if (hasStaticFieldForLocation(prevCarrier.type, rule.name)) {
        nextRules.push(rule);
      }
      continue;
    }
    if (rule.location === 'header' && rule.op === 'exact') {
      const matched = findHeaderCI(rule.name);
      if (matched) {
        rule.name = matched[0];
        rule.value = matched[1];
      } else if (missingExactHeaderRules.length === 1 && addedHeaders.length === 1) {
        rule.name = addedHeaders[0][0];
        rule.value = addedHeaders[0][1];
      }
    }
    nextRules.push(rule);
  }

  if (pathChanged && nextPath !== defaultPath && !updatedPathRule) {
    nextRules.push({ location: 'path', name: '', op: 'exact', value: nextPath });
  }

  const filtered = isWS ? nextRules.filter((r) => r.location !== 'content_type') : nextRules;
  return filtered.length > 0 ? filtered : undefined;
}

export function parseRawHttpRequestToProfile(
  raw: string,
  baseProfile: TrafficProfile
): ParseRawHttpResult<RawHttpRequestError> {
  const { head, body } = splitHeadAndBody(raw);
  const lines = head.split('\n');
  const firstLine = (lines[0] || '').trim();
  const lineMatch = firstLine.match(/^([A-Z]+)\s+(\S+)\s+HTTP\/\d(?:\.\d)?$/i);
  if (!lineMatch) {
    return { ok: false, error: 'invalid_request_line' };
  }

  const isWS = effectiveTrafficProtocol(baseProfile) === 'ws';
  const parsedMethod = lineMatch[1].toUpperCase();
  if (!['POST', 'PUT', 'PATCH', 'GET'].includes(parsedMethod)) {
    return { ok: false, error: 'invalid_method' };
  }
  const method = (isWS ? 'POST' : parsedMethod) as TrafficRequestSpec['method'];

  const totalTokens = countOccurrences(raw, PAYLOAD_TOKEN);
  if (totalTokens === 0) {
    return { ok: false, error: 'missing_payload' };
  }
  if (totalTokens > 1) {
    return { ok: false, error: 'multiple_payloads' };
  }

  const rawTarget = lineMatch[2];
  const qIdx = rawTarget.indexOf('?');
  const pathPart = qIdx >= 0 ? rawTarget.slice(0, qIdx) : rawTarget;
  const queryPart = qIdx >= 0 ? rawTarget.slice(qIdx + 1) : '';
  const nextPath = pathPart.startsWith('/') ? pathPart : `/${pathPart}`;
  const prevPath = getRequestPathFromMatch(baseProfile.request.match, isWS);

  const queryParams: Record<string, string> = {};
  let detectedCarrier: TrafficCarrier | null = null;
  for (const { key, value } of parseQueryPairs(queryPart)) {
    if (value.includes(PAYLOAD_TOKEN)) {
      if (value !== PAYLOAD_TOKEN) {
        return { ok: false, error: 'partial_field_payload' };
      }
      detectedCarrier = { type: 'query', field_name: key || 'payload' };
    } else if (key) {
      queryParams[key] = value;
    }
  }

  const headers: Record<string, string> = {};
  const cookies: Record<string, string> = {};
  let contentType = '';
  let rawMultipartBoundary = '';

  for (let i = 1; i < lines.length; i++) {
    const line = lines[i].trim();
    if (!line) continue;
    const colonIdx = line.indexOf(':');
    if (colonIdx <= 0) continue;
    const name = line.slice(0, colonIdx).trim();
    const value = line.slice(colonIdx + 1).trim();
    const lowerName = name.toLowerCase();

    if (lowerName === 'host' || lowerName === 'content-length') continue;
    if (
      isWS &&
      (lowerName === 'upgrade' ||
        lowerName === 'connection' ||
        lowerName === 'sec-websocket-version')
    ) {
      continue;
    }
    if (lowerName === 'content-type') {
      rawMultipartBoundary = value.match(/boundary=([^\s;]+)/i)?.[1]?.replace(/^"|"$/g, '') || '';
      // Strip auto-generated display boundary if unchanged so stored contract stays clean.
      contentType = value.replace(/;\s*boundary=----NoOneFormBoundary\b/i, '').trim();
      continue;
    }
    if (lowerName === 'cookie') {
      for (const pair of parseCookiePairs(value)) {
        if (pair.value.includes(PAYLOAD_TOKEN)) {
          if (pair.value !== PAYLOAD_TOKEN) {
            return { ok: false, error: 'partial_field_payload' };
          }
          detectedCarrier = { type: 'cookie', field_name: pair.key };
        } else {
          cookies[pair.key] = pair.value;
        }
      }
      continue;
    }
    if (value.includes(PAYLOAD_TOKEN)) {
      if (value !== PAYLOAD_TOKEN) {
        return { ok: false, error: 'partial_field_payload' };
      }
      detectedCarrier = { type: 'header', field_name: name };
      continue;
    }
    headers[name] = value;
  }

  const hasBodyPayload = body.includes(PAYLOAD_TOKEN);
  if (hasBodyPayload) {
    if (!isWS && parsedMethod === 'GET') {
      return { ok: false, error: 'get_body_not_allowed' };
    }
    const lowerCT = contentType.toLowerCase();
    if (lowerCT.includes('multipart/form-data')) {
      const mp = parseMultipartPayload(body, rawMultipartBoundary, baseProfile.request.carrier);
      if (mp) {
        detectedCarrier = mp.carrier;
      }
    } else if (lowerCT.includes('application/x-www-form-urlencoded') && !body.includes('\n')) {
      const extraFields: Record<string, string> = {};
      let fieldName = '';
      for (const { key, value } of parseQueryPairs(body.trim())) {
        if (value.includes(PAYLOAD_TOKEN)) {
          if (value !== PAYLOAD_TOKEN) {
            return { ok: false, error: 'partial_field_payload' };
          }
          fieldName = key || 'payload';
        } else if (key) {
          extraFields[key] = value;
        }
      }
      if (fieldName) {
        detectedCarrier = {
          type: 'form_field',
          field_name: fieldName,
          ...(Object.keys(extraFields).length > 0 ? { extra_fields: extraFields } : {}),
        };
      }
    }
    if (!detectedCarrier) {
      if (body.trim() === PAYLOAD_TOKEN) {
        detectedCarrier = { type: 'raw_body' };
      } else {
        const anchors = resolveTemplateAnchors(body, baseProfile.request.carrier);
        detectedCarrier = {
          type: 'template',
          template: body,
          left_anchor: anchors.left,
          right_anchor: anchors.right,
        };
      }
    }
  }

  if (!detectedCarrier) {
    return { ok: false, error: 'missing_payload' };
  }

  const carrierChanged = detectedCarrier.type !== baseProfile.request.carrier.type;
  const nextEncoding = carrierChanged
    ? defaultEncodingForCarrier(detectedCarrier.type)
    : baseProfile.request.encoding;

  const nextMatch = syncMatchRules(
    baseProfile.request.match,
    baseProfile.request.headers,
    headers,
    cookies,
    queryParams,
    prevPath,
    nextPath,
    baseProfile.request.carrier,
    detectedCarrier,
    isWS
  );

  const nextProfile: TrafficProfile = sanitizeTrafficProfile({
    ...baseProfile,
    request: {
      ...baseProfile.request,
      method,
      content_type: isWS
        ? baseProfile.request.content_type || 'application/octet-stream'
        : contentType || undefined,
      match: nextMatch,
      carrier: detectedCarrier,
      encoding: nextEncoding,
      headers: Object.keys(headers).length > 0 ? headers : undefined,
      query_params: Object.keys(queryParams).length > 0 ? queryParams : undefined,
      cookies: Object.keys(cookies).length > 0 ? cookies : undefined,
    },
  });

  return { ok: true, profile: nextProfile };
}

export function parseRawHttpResponseToProfile(
  raw: string,
  baseProfile: TrafficProfile
): ParseRawHttpResult<RawHttpResponseError> {
  const { head, body } = splitHeadAndBody(raw);
  const lines = head.split('\n');
  const firstLine = (lines[0] || '').trim();
  const statusMatch = firstLine.match(/^HTTP\/\d(?:\.\d)?\s+(\d{3})(?:\s+.*)?$/i);
  if (!statusMatch) {
    return { ok: false, error: 'invalid_status_line' };
  }
  const statusCode = Number(statusMatch[1]);
  if (!Number.isFinite(statusCode) || statusCode < 100 || statusCode > 599) {
    return { ok: false, error: 'invalid_status_line' };
  }

  const isWS = effectiveTrafficProtocol(baseProfile) === 'ws';
  const totalTokens = countOccurrences(raw, PAYLOAD_TOKEN);
  if (totalTokens === 0) {
    return { ok: false, error: 'missing_payload' };
  }
  if (totalTokens > 1) {
    return { ok: false, error: 'multiple_payloads' };
  }

  const headers: Record<string, string> = {};
  let contentType = baseProfile.response.content_type;
  let detectedCarrier: TrafficCarrier | null = null;

  for (let i = 1; i < lines.length; i++) {
    const line = lines[i].trim();
    if (!line) continue;
    const colonIdx = line.indexOf(':');
    if (colonIdx <= 0) continue;
    const name = line.slice(0, colonIdx).trim();
    const value = line.slice(colonIdx + 1).trim();
    const lowerName = name.toLowerCase();

    if (lowerName === 'content-length') continue;
    if (isWS && (lowerName === 'upgrade' || lowerName === 'connection')) continue;
    if (lowerName === 'content-type') {
      contentType = value;
      continue;
    }
    if (
      lowerName === 'cache-control' &&
      value.toLowerCase() === 'no-store' &&
      !hasHeaderCaseInsensitive(baseProfile.response.headers, 'cache-control')
    ) {
      continue;
    }
    if (lowerName === 'set-cookie') {
      const firstPart = value.split(';')[0] || '';
      const eqIdx = firstPart.indexOf('=');
      const cookieVal = eqIdx > 0 ? firstPart.slice(eqIdx + 1).trim() : '';
      if (cookieVal.includes(PAYLOAD_TOKEN)) {
        if (cookieVal !== PAYLOAD_TOKEN) {
          return { ok: false, error: 'partial_field_payload' };
        }
        detectedCarrier = { type: 'cookie', field_name: firstPart.slice(0, eqIdx).trim() };
      }
      continue;
    }
    if (value.includes(PAYLOAD_TOKEN)) {
      if (value !== PAYLOAD_TOKEN) {
        return { ok: false, error: 'partial_field_payload' };
      }
      detectedCarrier = { type: 'header', field_name: name };
      continue;
    }
    headers[name] = value;
  }

  if (!detectedCarrier && body.includes(PAYLOAD_TOKEN)) {
    if (body.trim() === PAYLOAD_TOKEN) {
      detectedCarrier = { type: 'raw_body' };
    } else {
      const anchors = resolveTemplateAnchors(body, baseProfile.response.carrier);
      detectedCarrier = {
        type: 'template',
        template: body,
        left_anchor: anchors.left,
        right_anchor: anchors.right,
      };
    }
  }

  if (!detectedCarrier) {
    return { ok: false, error: 'missing_payload' };
  }

  const carrierChanged = detectedCarrier.type !== baseProfile.response.carrier.type;
  const nextEncoding = carrierChanged
    ? defaultEncodingForCarrier(detectedCarrier.type)
    : baseProfile.response.encoding;

  const nextProfile: TrafficProfile = sanitizeTrafficProfile({
    ...baseProfile,
    response: {
      ...baseProfile.response,
      status_code: isWS ? baseProfile.response.status_code || 200 : statusCode,
      content_type: isWS
        ? baseProfile.response.content_type || 'application/octet-stream'
        : contentType,
      headers: Object.keys(headers).length > 0 ? headers : undefined,
      carrier: detectedCarrier,
      encoding: nextEncoding,
    },
  });

  return { ok: true, profile: nextProfile };
}
