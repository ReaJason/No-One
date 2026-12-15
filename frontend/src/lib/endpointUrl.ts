export type EndpointValidationError = '' | 'protocol' | 'invalid';

const SUPPORTED_ENDPOINT_PROTOCOL_RE = /^(https?|wss?):\/\//i;
const EMPTY_AUTHORITY_RE = /^(https?|wss?):\/\/\//i;
const TLS_ENDPOINT_PROTOCOL_RE = /^(https|wss):\/\//i;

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
    return '';
  } catch {
    return 'invalid';
  }
}

export function isTlsEndpointUrl(raw: string): boolean {
  return TLS_ENDPOINT_PROTOCOL_RE.test(raw.trim());
}
