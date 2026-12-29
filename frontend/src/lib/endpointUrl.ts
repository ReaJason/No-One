export type EndpointValidationError =
  | ''
  | 'protocol'
  | 'invalid'
  | 'credentials'
  | 'query'
  | 'dubbo';

const SUPPORTED_ENDPOINT_PROTOCOL_RE = /^(https?|wss?|dubbo):\/\//i;
const EMPTY_AUTHORITY_RE = /^(https?|wss?|dubbo):\/\/\//i;
const EMBEDDED_USERINFO_RE = /^(?:https?|wss?|dubbo):\/\/[^/?#]*@/i;
const TLS_ENDPOINT_PROTOCOL_RE = /^(https|wss):\/\//i;
const DUBBO_ENDPOINT_PROTOCOL_RE = /^dubbo:\/\//i;

export function validateEndpointUrl(raw: string): EndpointValidationError {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  if (!SUPPORTED_ENDPOINT_PROTOCOL_RE.test(trimmed)) {
    return 'protocol';
  }
  if (EMPTY_AUTHORITY_RE.test(trimmed)) {
    return 'invalid';
  }
  try {
    const parsed = new URL(trimmed);
    if (!parsed.hostname) return 'invalid';
    if (parsed.username || parsed.password || EMBEDDED_USERINFO_RE.test(trimmed)) {
      return 'credentials';
    }
    const isDubbo = DUBBO_ENDPOINT_PROTOCOL_RE.test(trimmed);
    if (isDubbo) {
      if (!parsed.port) {
        return 'invalid';
      }
      if (
        (parsed.pathname !== '' && parsed.pathname !== '/') ||
        trimmed.includes('?') ||
        trimmed.includes('#')
      ) {
        return 'dubbo';
      }
      return '';
    }
    if (parsed.search.length > 1) {
      return 'query';
    }
    return '';
  } catch {
    return 'invalid';
  }
}

export function isTlsEndpointUrl(raw: string): boolean {
  return TLS_ENDPOINT_PROTOCOL_RE.test(raw.trim());
}

export function normalizeDubboEndpointUrl(raw: string): string | null {
  const trimmed = raw.trim();
  if (!DUBBO_ENDPOINT_PROTOCOL_RE.test(trimmed)) return null;
  try {
    const parsed = new URL(trimmed);
    if (!parsed.hostname || !parsed.port) return null;
    if (parsed.username || parsed.password || EMBEDDED_USERINFO_RE.test(trimmed)) return null;
    return `dubbo://${parsed.host}`;
  } catch {
    return null;
  }
}

export function canNormalizeDubboEndpoint(raw: string): boolean {
  if (validateEndpointUrl(raw) === '') return false;
  const normalized = normalizeDubboEndpointUrl(raw);
  return normalized !== null && normalized !== raw.trim();
}

export function endpointPlaceholderForProtocol(
  runtimePlaceholder: string,
  protocol: 'http' | 'ws' | 'dubbo'
): string {
  if (protocol === 'dubbo') {
    return 'dubbo://127.0.0.1:20880';
  }
  if (protocol === 'ws') {
    const trimmed = runtimePlaceholder.trim();
    if (/^https:\/\//i.test(trimmed)) {
      return trimmed.replace(/^https:\/\//i, 'wss://');
    }
    if (/^http:\/\//i.test(trimmed)) {
      const wsUrl = trimmed.replace(/^http:\/\//i, 'ws://');
      return /\/noone\.(?:jsp|jspx|php|asp|aspx|ashx|asmx)$/i.test(wsUrl)
        ? wsUrl.replace(/\/noone\.[^/]+$/i, '/ws')
        : wsUrl;
    }
    return 'ws://127.0.0.1:8080/ws';
  }
  return runtimePlaceholder;
}
