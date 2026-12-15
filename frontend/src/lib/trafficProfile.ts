import type {
  JavaComponent,
  Site,
  TrafficCarrier,
  TrafficCarrierType,
  TrafficEncoding,
  TrafficMatchLocation,
  TrafficMatchOp,
  TrafficProfile,
  TrafficProfileProtocol,
  TrafficRequestSpec,
} from '@/types';

export const DEFAULT_HTTP_TRAFFIC_PROFILE_ID = 'nnep-http-raw-v1';
export const DEFAULT_WS_TRAFFIC_PROFILE_ID = 'nnep-ws-channel-v1';

export const REQUEST_METHODS: Array<TrafficRequestSpec['method']> = ['POST', 'PUT', 'PATCH', 'GET'];

export const REQUEST_CARRIERS: TrafficCarrierType[] = [
  'raw_body',
  'template',
  'form_field',
  'multipart_field',
  'header',
  'cookie',
  'query',
];

export const WS_REQUEST_CARRIERS: TrafficCarrierType[] = ['raw_body', 'template'];

export const RESPONSE_CARRIERS: TrafficCarrierType[] = [
  'raw_body',
  'template',
  'header',
  'cookie',
];

export const WS_RESPONSE_CARRIERS: TrafficCarrierType[] = ['raw_body', 'template'];

export const TRAFFIC_ENCODINGS: TrafficEncoding[] = ['raw', 'base64', 'base64url', 'hex'];

export const MATCH_LOCATIONS: TrafficMatchLocation[] = [
  'header',
  'query',
  'cookie',
  'path',
  'content_type',
];

export const WS_MATCH_LOCATIONS: TrafficMatchLocation[] = ['header', 'query', 'cookie', 'path'];

export function effectiveTrafficProtocol(
  profile?: Pick<TrafficProfile, 'protocol'> | null
): TrafficProfileProtocol {
  return profile?.protocol === 'ws' ? 'ws' : 'http';
}

export function isRawWebSocketComponent(component?: JavaComponent | string): boolean {
  return component === 'raw_websocket' || component === 'jakarta_raw_websocket';
}

export function isWebSocketEndpointUrl(endpoint?: string): boolean {
  return /^wss?:\/\//i.test((endpoint || '').trim());
}

export function isNativeWebSocketSite(
  site?: Pick<Site, 'endpoint' | 'capabilities'> | null
): boolean {
  if (!site) return false;
  return (
    isWebSocketEndpointUrl(site.endpoint) ||
    site.capabilities?.capabilities.host_track === 'java_raw_ws'
  );
}

export function isTrafficProfileCompatibleWithProtocol(
  profile: Pick<TrafficProfile, 'protocol'>,
  protocol: TrafficProfileProtocol
): boolean {
  return effectiveTrafficProtocol(profile) === protocol;
}

export const MATCH_OPS: TrafficMatchOp[] = ['exact', 'prefix', 'contains', 'exists'];

const BODY_CARRIER_SET = new Set<TrafficCarrierType>([
  'raw_body',
  'template',
  'form_field',
  'multipart_field',
]);

const NON_BODY_CARRIER_SET = new Set<TrafficCarrierType>(['header', 'cookie', 'query']);

const FIELD_CARRIER_SET = new Set<TrafficCarrierType>([
  'form_field',
  'multipart_field',
  'header',
  'cookie',
  'query',
]);

const MAX_WIRE_FRAME_BYTES = 5 * 1024 * 1024;
const MAX_NON_BODY_CARRIER_BYTES = 4 * 1024;
const MAX_ENCODED_BODY_HARD_LIMIT = 12 * 1024 * 1024;

export function isBodyCarrier(carrier?: TrafficCarrierType): boolean {
  return Boolean(carrier && BODY_CARRIER_SET.has(carrier));
}

export function isNonBodyCarrier(carrier?: TrafficCarrierType): boolean {
  return Boolean(carrier && NON_BODY_CARRIER_SET.has(carrier));
}

export function carrierNeedsFieldName(carrier?: TrafficCarrierType): boolean {
  return Boolean(carrier && FIELD_CARRIER_SET.has(carrier));
}

export function isRequestCarrierAllowed(
  method: TrafficRequestSpec['method'],
  carrier: TrafficCarrierType
): boolean {
  if (method === 'GET' && isBodyCarrier(carrier)) return false;
  return REQUEST_CARRIERS.includes(carrier);
}

export function isEncodingAllowedForCarrier(
  carrier: TrafficCarrierType,
  encoding: TrafficEncoding
): boolean {
  switch (carrier) {
    case 'raw_body':
    case 'multipart_field':
      return true;
    case 'template':
      return encoding !== 'raw';
    case 'form_field':
    case 'header':
    case 'cookie':
    case 'query':
      return encoding !== 'raw' && encoding !== 'base64';
    default:
      return false;
  }
}

export function defaultEncodingForCarrier(carrier: TrafficCarrierType): TrafficEncoding {
  switch (carrier) {
    case 'raw_body':
    case 'multipart_field':
      return 'raw';
    case 'template':
      return 'base64';
    case 'form_field':
    case 'header':
    case 'cookie':
    case 'query':
      return 'base64url';
  }
}

function defaultCarrierFields(carrier: TrafficCarrier, isRequest: boolean): TrafficCarrier {
  const next: TrafficCarrier = { ...carrier };
  if (next.type === 'template') {
    if (!next.template || !next.template.includes('{{payload}}')) {
      next.template = '{"data":"{{payload}}"}';
    }
    return next;
  }
  if (carrierNeedsFieldName(next.type)) {
    if (!next.field_name?.trim()) {
      switch (next.type) {
        case 'header':
          next.field_name = isRequest ? 'X-Trace-Payload' : 'X-Trace-Ack';
          break;
        case 'cookie':
          next.field_name = isRequest ? 'nn_req' : 'nn_resp';
          break;
        case 'query':
          next.field_name = 'payload';
          break;
        case 'form_field':
          next.field_name = 'payload';
          break;
        case 'multipart_field':
          next.field_name = 'file';
          if (!next.file_name?.trim()) next.file_name = 'blob.bin';
          break;
      }
    } else if (next.type === 'multipart_field' && !next.file_name?.trim()) {
      next.file_name = 'blob.bin';
    }
  }
  return next;
}

export function sanitizeTrafficProfile(profile: TrafficProfile): TrafficProfile {
  const isWS = effectiveTrafficProtocol(profile) === 'ws';
  const method = isWS ? 'POST' : profile.request.method;

  let reqCarrierType = profile.request.carrier.type;
  if (isWS) {
    if (!WS_REQUEST_CARRIERS.includes(reqCarrierType)) {
      reqCarrierType = 'raw_body';
    }
  } else if (!isRequestCarrierAllowed(method, reqCarrierType)) {
    reqCarrierType = 'header';
  }
  let reqEncoding = profile.request.encoding;
  if (!isEncodingAllowedForCarrier(reqCarrierType, reqEncoding)) {
    reqEncoding = defaultEncodingForCarrier(reqCarrierType);
  }
  const reqCarrier = defaultCarrierFields(
    { ...profile.request.carrier, type: reqCarrierType },
    true
  );

  let respCarrierType = profile.response.carrier.type;
  if (isWS) {
    if (!WS_RESPONSE_CARRIERS.includes(respCarrierType)) {
      respCarrierType = 'raw_body';
    }
  } else if (!RESPONSE_CARRIERS.includes(respCarrierType)) {
    respCarrierType = 'raw_body';
  }
  let respEncoding = profile.response.encoding;
  if (!isEncodingAllowedForCarrier(respCarrierType, respEncoding)) {
    respEncoding = defaultEncodingForCarrier(respCarrierType);
  }
  const respCarrier = defaultCarrierFields(
    { ...profile.response.carrier, type: respCarrierType },
    false
  );

  const matchRules = isWS
    ? (profile.request.match || []).filter((rule) => rule.location !== 'content_type')
    : profile.request.match;

  return {
    ...profile,
    request: {
      ...profile.request,
      method,
      match: matchRules,
      carrier: reqCarrier,
      encoding: reqEncoding,
    },
    response: {
      ...profile.response,
      carrier: respCarrier,
      encoding: respEncoding,
    },
  };
}

export function estimateMaxEncodedBytes(
  encoding: TrafficEncoding,
  carrierType: TrafficCarrierType,
  templateLen = 0
): number {
  if (isNonBodyCarrier(carrierType)) {
    return MAX_NON_BODY_CARRIER_BYTES;
  }
  let encoded = MAX_WIRE_FRAME_BYTES;
  if (encoding === 'base64' || encoding === 'base64url') {
    encoded = Math.floor((MAX_WIRE_FRAME_BYTES + 2) / 3) * 4;
  } else if (encoding === 'hex') {
    encoded = MAX_WIRE_FRAME_BYTES * 2;
  }
  let overhead = Math.max(0, templateLen);
  if (carrierType === 'multipart_field') overhead += 64 * 1024;
  else if (carrierType === 'form_field') overhead += 8 * 1024;
  else if (carrierType === 'template') overhead += 4 * 1024;
  return Math.min(MAX_ENCODED_BODY_HARD_LIMIT, encoded + overhead);
}

export function formatTrafficByteLimit(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
  if (bytes >= 1024 * 1024) {
    const mib = bytes / (1024 * 1024);
    const fixed = Number.isInteger(mib) ? String(mib) : mib.toFixed(2).replace(/\.?0+$/, '');
    return `${fixed} MiB`;
  }
  if (bytes >= 1024) {
    const kib = bytes / 1024;
    const fixed = Number.isInteger(kib) ? String(kib) : kib.toFixed(2).replace(/\.?0+$/, '');
    return `${fixed} KiB`;
  }
  return `${bytes} B`;
}

export function isJsonContentType(contentType?: string): boolean {
  if (!contentType) return false;
  return contentType.toLowerCase().includes('json');
}

export function isJsonProfile(profile?: TrafficProfile): boolean {
  if (!profile) return false;
  return (
    isJsonContentType(profile.request.content_type) ||
    isJsonContentType(profile.response.content_type)
  );
}

export function shortContractHash(hash?: string, length = 12): string {
  if (!hash) return '';
  return hash.slice(0, length);
}

export function hasTrafficProfileDrift(site?: Pick<Site, 'traffic_profile_hash' | 'deployed_traffic_hash'> | null): boolean {
  if (!site?.traffic_profile_hash || !site?.deployed_traffic_hash) return false;
  return site.traffic_profile_hash !== site.deployed_traffic_hash;
}

export function isSiteNonBodyCarrier(site?: Pick<Site, 'traffic_profile'> | null): boolean {
  return isNonBodyCarrier(site?.traffic_profile?.request.carrier.type);
}

export function createBlankTrafficProfile(
  name: string,
  description = '',
  protocol: TrafficProfileProtocol = 'http'
): TrafficProfile {
  if (protocol === 'ws') {
    return {
      id: '',
      name: name.trim(),
      description: description.trim() || undefined,
      protocol: 'ws',
      builtin: false,
      hash: '',
      request: {
        method: 'POST',
        content_type: 'application/octet-stream',
        headers: { 'X-WS-Channel': 'live' },
        carrier: {
          type: 'raw_body',
        },
        encoding: 'raw',
        match: [{ location: 'header', name: 'X-WS-Channel', op: 'exact', value: 'live' }],
      },
      response: {
        status_code: 200,
        content_type: 'application/octet-stream',
        carrier: {
          type: 'raw_body',
        },
        encoding: 'raw',
        fallback_status: 200,
        fallback_content_type: 'application/json',
        fallback_body: '{"status":"ok"}',
      },
    };
  }
  return {
    id: '',
    name: name.trim(),
    description: description.trim() || undefined,
    protocol: 'http',
    builtin: false,
    hash: '',
    request: {
      method: 'POST',
      content_type: 'application/json',
      carrier: {
        type: 'template',
        template: '{"payload":"{{payload}}"}',
      },
      encoding: 'base64url',
      match: [],
    },
    response: {
      status_code: 200,
      content_type: 'application/json',
      carrier: {
        type: 'template',
        template: '{"result":"{{payload}}"}',
      },
      encoding: 'base64url',
      fallback_status: 200,
      fallback_content_type: 'application/json',
      fallback_body: '{"status":"ok"}',
    },
  };
}

export function cloneTrafficProfile(
  profile: TrafficProfile,
  name: string,
  description?: string
): TrafficProfile {
  return {
    ...profile,
    id: '',
    name: name.trim(),
    description: description !== undefined ? description.trim() || undefined : profile.description,
    builtin: false,
    hash: '',
    request: {
      ...profile.request,
      match: profile.request.match ? profile.request.match.map((rule) => ({ ...rule })) : [],
      headers: profile.request.headers ? { ...profile.request.headers } : undefined,
      query_params: profile.request.query_params ? { ...profile.request.query_params } : undefined,
      cookies: profile.request.cookies ? { ...profile.request.cookies } : undefined,
      carrier: {
        ...profile.request.carrier,
        extra_fields: profile.request.carrier.extra_fields
          ? { ...profile.request.carrier.extra_fields }
          : undefined,
      },
    },
    response: {
      ...profile.response,
      headers: profile.response.headers ? { ...profile.response.headers } : undefined,
      carrier: {
        ...profile.response.carrier,
        extra_fields: profile.response.carrier.extra_fields
          ? { ...profile.response.carrier.extra_fields }
          : undefined,
      },
    },
  };
}

export function serializeTrafficProfile(profile?: TrafficProfile): string {
  return profile ? JSON.stringify(profile, null, 2) : '';
}

export function parseTrafficProfileJSON(raw: string): TrafficProfile | undefined {
  const trimmed = raw.trim();
  if (!trimmed) return undefined;
  const value = JSON.parse(trimmed) as TrafficProfile;
  if (!value || typeof value !== 'object' || !value.request || !value.response) {
    throw new Error('Traffic profile must include request and response objects.');
  }
  return value;
}

export function suggestCloneName(baseName: string, locale: 'en' | 'zh'): string {
  const clean = baseName.replace(/\s*\((copy|副本)\)\s*$/i, '').trim() || 'Traffic Profile';
  return locale === 'zh' ? `${clean} 自定义` : `${clean} Custom`;
}
