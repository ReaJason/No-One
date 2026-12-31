import type {
  RuntimeType,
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
export const DEFAULT_SOAP_TRAFFIC_PROFILE_ID = 'nnep-soap-v1';
export const DEFAULT_WS_TRAFFIC_PROFILE_ID = 'nnep-ws-channel-v1';
export const DEFAULT_DUBBO_TRAFFIC_PROFILE_ID = 'nnep-dubbo-tcp-v1';
export const DUBBO_ENDPOINT_PLACEHOLDER = 'dubbo://127.0.0.1:20880';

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

export const RESPONSE_CARRIERS: TrafficCarrierType[] = ['raw_body', 'template', 'header', 'cookie'];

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
export const DUBBO_MATCH_LOCATIONS: TrafficMatchLocation[] = ['header'];

export function effectiveTrafficProtocol(
  profile?: Pick<TrafficProfile, 'protocol'> | null
): TrafficProfileProtocol {
  if (profile?.protocol === 'ws') return 'ws';
  if (profile?.protocol === 'dubbo') return 'dubbo';
  return 'http';
}

export function isRawWebSocketComponent(component?: string): boolean {
  return component === 'raw_websocket' || component === 'jakarta_raw_websocket';
}

export function isNativeDubboComponent(component?: string): boolean {
  return (
    component === 'dubbo_filter' || component === 'dubbo_exporter' || component === 'dubbo_service'
  );
}

export function isWebSocketEndpointUrl(endpoint?: string): boolean {
  return /^wss?:\/\//i.test((endpoint || '').trim());
}

export function isDubboEndpointUrl(endpoint?: string): boolean {
  return /^dubbo:\/\//i.test((endpoint || '').trim());
}

export function trafficProtocolForEndpoint(
  endpoint?: string,
  rawWebSocketComponent = false
): TrafficProfileProtocol {
  if (isDubboEndpointUrl(endpoint)) return 'dubbo';
  if (isWebSocketEndpointUrl(endpoint) || rawWebSocketComponent) return 'ws';
  return 'http';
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

const SOAP_ENVELOPE_NAMESPACES = new Set([
  'http://schemas.xmlsoap.org/soap/envelope/',
  'http://www.w3.org/2003/05/soap-envelope',
]);

const SOAP_GATE_LOCATIONS = new Set(['header', 'query', 'cookie', 'path']);

const XML_PREDEFINED_ENTITIES: Record<string, string> = {
  amp: '&',
  lt: '<',
  gt: '>',
  quot: '"',
  apos: "'",
};

function isXmlName(value: string): boolean {
  return /^[A-Za-z_:][A-Za-z0-9_.:-]*$/.test(value);
}

function isXmlCodePoint(value: number): boolean {
  return (
    value === 0x9 ||
    value === 0xa ||
    value === 0xd ||
    (value >= 0x20 && value <= 0xd7ff) ||
    (value >= 0xe000 && value <= 0xfffd) ||
    (value >= 0x10000 && value <= 0x10ffff)
  );
}

function hasInvalidXmlCharacter(value: string): boolean {
  for (const character of value) {
    const codePoint = character.codePointAt(0);
    if (codePoint === undefined || !isXmlCodePoint(codePoint)) return true;
  }
  return false;
}

function decodeXmlEntities(value: string): string | null {
  let output = '';
  let offset = 0;
  while (offset < value.length) {
    const start = value.indexOf('&', offset);
    if (start < 0) {
      output += value.slice(offset);
      break;
    }
    output += value.slice(offset, start);
    const end = value.indexOf(';', start + 1);
    if (end < 0) return null;
    const reference = value.slice(start + 1, end);
    if (reference.startsWith('#x')) {
      const digits = reference.slice(2);
      if (!/^[0-9A-Fa-f]+$/.test(digits)) return null;
      const codePoint = Number.parseInt(digits, 16);
      if (!isXmlCodePoint(codePoint)) return null;
      output += String.fromCodePoint(codePoint);
    } else if (reference.startsWith('#')) {
      const digits = reference.slice(1);
      if (!/^[0-9]+$/.test(digits)) return null;
      const codePoint = Number.parseInt(digits, 10);
      if (!isXmlCodePoint(codePoint)) return null;
      output += String.fromCodePoint(codePoint);
    } else if (Object.hasOwn(XML_PREDEFINED_ENTITIES, reference)) {
      output += XML_PREDEFINED_ENTITIES[reference];
    } else {
      return null;
    }
    offset = end + 1;
  }
  return output;
}

function replaceSoapPlaceholders(template: string): string | null {
  let output = '';
  let offset = 0;
  while (offset < template.length) {
    const start = template.indexOf('{{', offset);
    if (start < 0) {
      output += template.slice(offset);
      break;
    }
    output += template.slice(offset, start);
    const end = template.indexOf('}}', start + 2);
    if (end < 0) return null;
    output += 'payload';
    offset = end + 2;
  }
  return output;
}

function isXmlContentType(contentType?: string): boolean {
  const mediaType = (contentType || '').split(';', 1)[0].trim().toLowerCase();
  return (
    mediaType === 'text/xml' ||
    mediaType === 'application/xml' ||
    mediaType === 'application/soap+xml' ||
    (mediaType.length > 4 && mediaType.endsWith('+xml'))
  );
}

function isSoapEnvelopeTemplate(template: string): boolean {
  const xml = replaceSoapPlaceholders(template);
  if (xml === null || hasInvalidXmlCharacter(xml)) return false;
  const stack: Array<{ rawName: string; namespaces: Map<string, string> }> = [];
  let rootSeen = false;
  let bodySeen = false;
  let rootNamespace = '';
  let cursor = 0;
  while (cursor < xml.length) {
    if (xml[cursor] !== '<') {
      const next = xml.indexOf('<', cursor);
      const end = next < 0 ? xml.length : next;
      const text = xml.slice(cursor, end);
      if (stack.length === 0 && text.trim() !== '') return false;
      if (text.includes(']]>') || decodeXmlEntities(text) === null) return false;
      cursor = end;
      continue;
    }
    if (xml.startsWith('<!--', cursor)) {
      const end = xml.indexOf('-->', cursor + 4);
      if (end < 0) return false;
      const body = xml.slice(cursor + 4, end);
      if (body.includes('--') || body.endsWith('-')) return false;
      cursor = end + 3;
      continue;
    }
    if (xml.startsWith('<![CDATA[', cursor)) {
      if (stack.length === 0) return false;
      const end = xml.indexOf(']]>', cursor + 9);
      if (end < 0) return false;
      cursor = end + 3;
      continue;
    }
    if (xml.startsWith('<?', cursor)) {
      const end = xml.indexOf('?>', cursor + 2);
      if (end < 0) return false;
      const target = xml.slice(cursor + 2, end).split(/\s/, 1)[0];
      if (!isXmlName(target)) return false;
      cursor = end + 2;
      continue;
    }
    if (xml.startsWith('<!', cursor)) return false;
    if (xml[cursor + 1] === '/') {
      let nameCursor = cursor + 2;
      const nameStart = nameCursor;
      while (nameCursor < xml.length && !/\s/.test(xml[nameCursor]) && xml[nameCursor] !== '>') {
        nameCursor++;
      }
      const rawName = xml.slice(nameStart, nameCursor);
      while (nameCursor < xml.length && /\s/.test(xml[nameCursor])) nameCursor++;
      if (!rawName || xml[nameCursor] !== '>') return false;
      const open = stack.pop();
      if (!open || open.rawName !== rawName) return false;
      cursor = nameCursor + 1;
      continue;
    }

    let tagCursor = cursor + 1;
    const nameStart = tagCursor;
    while (
      tagCursor < xml.length &&
      !/\s/.test(xml[tagCursor]) &&
      xml[tagCursor] !== '/' &&
      xml[tagCursor] !== '>'
    ) {
      tagCursor++;
    }
    const rawName = xml.slice(nameStart, tagCursor);
    if (!isXmlName(rawName)) return false;
    const attributes = new Map<string, string>();
    let selfClosing = false;
    while (true) {
      while (tagCursor < xml.length && /\s/.test(xml[tagCursor])) tagCursor++;
      if (tagCursor >= xml.length) return false;
      if (xml[tagCursor] === '>') {
        tagCursor++;
        break;
      }
      if (xml[tagCursor] === '/') {
        if (xml[tagCursor + 1] !== '>') return false;
        selfClosing = true;
        tagCursor += 2;
        break;
      }
      const attributeStart = tagCursor;
      while (
        tagCursor < xml.length &&
        !/\s/.test(xml[tagCursor]) &&
        xml[tagCursor] !== '=' &&
        xml[tagCursor] !== '/' &&
        xml[tagCursor] !== '>'
      ) {
        tagCursor++;
      }
      const attributeName = xml.slice(attributeStart, tagCursor);
      if (!isXmlName(attributeName)) return false;
      while (tagCursor < xml.length && /\s/.test(xml[tagCursor])) tagCursor++;
      if (xml[tagCursor] !== '=') return false;
      tagCursor++;
      while (tagCursor < xml.length && /\s/.test(xml[tagCursor])) tagCursor++;
      const quote = xml[tagCursor];
      if (quote !== '"' && quote !== "'") return false;
      const valueStart = tagCursor + 1;
      const valueEnd = xml.indexOf(quote, valueStart);
      if (valueEnd < 0) return false;
      const value = xml.slice(valueStart, valueEnd);
      const decoded = decodeXmlEntities(value);
      if (decoded === null || value.includes('<') || attributes.has(attributeName)) return false;
      attributes.set(attributeName, decoded);
      tagCursor = valueEnd + 1;
    }

    const parent = stack[stack.length - 1];
    const namespaces = new Map<string, string>(parent?.namespaces);
    for (const [name, value] of attributes) {
      if (name === 'xmlns') {
        namespaces.set('', value);
      } else if (name.startsWith('xmlns:')) {
        const prefix = name.slice(6);
        if (!prefix) return false;
        namespaces.set(prefix, value);
      }
    }
    const separator = rawName.indexOf(':');
    const prefix = separator >= 0 ? rawName.slice(0, separator) : '';
    const localName = separator >= 0 ? rawName.slice(separator + 1) : rawName;
    if (!localName || localName.includes(':')) return false;
    const namespaceUri = prefix ? namespaces.get(prefix) || '' : namespaces.get('') || '';
    if (stack.length === 0) {
      if (rootSeen || localName !== 'Envelope' || !SOAP_ENVELOPE_NAMESPACES.has(namespaceUri)) {
        return false;
      }
      rootSeen = true;
      rootNamespace = namespaceUri;
    } else if (stack.length === 1 && localName === 'Body' && namespaceUri === rootNamespace) {
      bodySeen = true;
    }
    if (!selfClosing) stack.push({ rawName, namespaces });
    cursor = tagCursor;
  }
  return rootSeen && bodySeen && stack.length === 0;
}

export function isSoapTrafficProfileCompatible(
  profile?: Pick<TrafficProfile, 'protocol' | 'request' | 'response'> | null
): boolean {
  if (!profile || effectiveTrafficProtocol(profile) !== 'http') return false;
  const { request, response } = profile;
  if (request.method.toUpperCase() !== 'POST' || !isXmlContentType(request.content_type)) {
    return false;
  }
  if (request.carrier.type !== 'template' || response.carrier.type !== 'template') return false;
  if (
    !(request.match || []).some((rule) =>
      SOAP_GATE_LOCATIONS.has((rule.location || '').trim().toLowerCase())
    )
  ) {
    return false;
  }
  const requestTemplate = request.carrier.template;
  const responseTemplate = response.carrier.template;
  if (typeof requestTemplate !== 'string' || typeof responseTemplate !== 'string') return false;
  return isSoapEnvelopeTemplate(requestTemplate) && isSoapEnvelopeTemplate(responseTemplate);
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
    }
  }
  return next;
}

export function sanitizeTrafficProfile(profile: TrafficProfile): TrafficProfile {
  const isWS = effectiveTrafficProtocol(profile) === 'ws';
  const isDubbo = effectiveTrafficProtocol(profile) === 'dubbo';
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

  let matchRules = profile.request.match;
  if (isWS) {
    matchRules = (profile.request.match || []).filter((rule) => rule.location !== 'content_type');
  } else if (isDubbo) {
    matchRules = (profile.request.match || []).filter((rule) => rule.location === 'header');
  }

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

export function hasTrafficProfileDrift(
  site?: Pick<Site, 'traffic_profile_hash' | 'deployed_traffic_hash'> | null
): boolean {
  if (!site?.traffic_profile_hash || !site?.deployed_traffic_hash) return false;
  return site.traffic_profile_hash !== site.deployed_traffic_hash;
}

export function isSiteNonBodyCarrier(site?: Pick<Site, 'traffic_profile'> | null): boolean {
  return isNonBodyCarrier(site?.traffic_profile?.request.carrier.type);
}

export function isNonBodyResponseCarrier(carrier?: TrafficCarrierType): boolean {
  return carrier === 'header' || carrier === 'cookie';
}

export function isSiteNonBodyResponseCarrier(site?: Pick<Site, 'traffic_profile'> | null): boolean {
  return isNonBodyResponseCarrier(site?.traffic_profile?.response.carrier.type);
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
  if (protocol === 'dubbo') {
    return {
      id: '',
      name: name.trim(),
      description: description.trim() || undefined,
      protocol: 'dubbo',
      builtin: false,
      hash: '',
      request: {
        method: 'POST',
        content_type: 'application/octet-stream',
        headers: { 'X-Dubbo-Channel': 'nnep' },
        carrier: {
          type: 'raw_body',
        },
        encoding: 'raw',
        match: [{ location: 'header', name: 'X-Dubbo-Channel', op: 'exact', value: 'nnep' }],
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
    password: undefined,
    psk_hex: undefined,
    builtin: false,
    hash: '',
    request: {
      ...profile.request,
      match: profile.request.match ? profile.request.match.map((rule) => ({ ...rule })) : [],
      headers: profile.request.headers ? { ...profile.request.headers } : undefined,
      query_params: profile.request.query_params ? { ...profile.request.query_params } : undefined,
      cookies: profile.request.cookies ? { ...profile.request.cookies } : undefined,
      random: profile.request.random ? { ...profile.request.random } : undefined,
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

export function isRuntimeWebSocketSupported(runtime?: RuntimeType | null): boolean {
  return runtime !== 'php' && runtime !== 'asp';
}

export interface GeneratorTrafficProfileFilterOptions {
  runtime: RuntimeType;
  desiredProtocol: TrafficProfileProtocol;
  isAsmxMode?: boolean;
}

export function isTrafficProfileCompatibleWithRuntime(
  profile: Pick<TrafficProfile, 'protocol' | 'request' | 'response'>,
  options: GeneratorTrafficProfileFilterOptions
): boolean {
  if (options.isAsmxMode) {
    return isSoapTrafficProfileCompatible(profile);
  }
  const proto = effectiveTrafficProtocol(profile);
  if (options.desiredProtocol === 'dubbo') {
    return proto === 'dubbo';
  }
  if (options.desiredProtocol === 'ws') {
    return isRuntimeWebSocketSupported(options.runtime) && proto === 'ws';
  }
  if (proto === 'dubbo') return false;
  if (proto === 'ws' && !isRuntimeWebSocketSupported(options.runtime)) return false;
  return true;
}

export function filterGeneratorTrafficProfiles(
  profiles: readonly TrafficProfile[],
  options: GeneratorTrafficProfileFilterOptions
): TrafficProfile[] {
  return profiles.filter((profile) => isTrafficProfileCompatibleWithRuntime(profile, options));
}

export type CustomizerRequestLocation = 'body' | 'query' | 'header';
export type CustomizerResponseLocation = 'header' | 'body';

export function resolveCustomizerRequestLocation(
  carrierType?: TrafficCarrierType
): CustomizerRequestLocation | null {
  if (!carrierType) return null;
  if (isBodyCarrier(carrierType)) return 'body';
  if (carrierType === 'query') return 'query';
  if (carrierType === 'header') return 'header';
  return null;
}

export function resolveCustomizerResponseLocation(
  carrierType?: TrafficCarrierType
): CustomizerResponseLocation | null {
  if (!carrierType) return null;
  if (carrierType === 'header') return 'header';
  if (carrierType === 'raw_body' || carrierType === 'template') return 'body';
  return null;
}

export function allowedCustomizerRequestEncodings(
  location: CustomizerRequestLocation,
  carrierType?: TrafficCarrierType
): TrafficEncoding[] {
  const base: TrafficEncoding[] =
    location === 'body'
      ? ['raw', 'base64', 'base64url', 'hex']
      : location === 'header'
        ? ['base64', 'base64url', 'hex']
        : ['base64url', 'hex'];
  if (!carrierType) return base;
  const filtered = base.filter((enc) => isEncodingAllowedForCarrier(carrierType, enc));
  return filtered.length > 0 ? filtered : base;
}

export function allowedCustomizerResponseEncodings(
  location: CustomizerResponseLocation,
  carrierType?: TrafficCarrierType
): TrafficEncoding[] {
  const base: TrafficEncoding[] =
    location === 'header' ? ['base64url', 'hex'] : ['raw', 'base64', 'base64url', 'hex'];
  if (!carrierType) return base;
  const filtered = base.filter((enc) => isEncodingAllowedForCarrier(carrierType, enc));
  return filtered.length > 0 ? filtered : base;
}

export const BUILTIN_TRAFFIC_PROFILE_DESC_KEYS: Readonly<Record<string, string>> = {
  'nnep-http-raw-v1': 'tp.builtin_desc_http_raw',
  'nnep-json-api-v1': 'tp.builtin_desc_json_api',
  'nnep-json-stealth-v1': 'tp.builtin_desc_json_stealth',
  'nnep-form-submit-v1': 'tp.builtin_desc_form_submit',
  'nnep-multipart-upload-v1': 'tp.builtin_desc_multipart_upload',
  'nnep-get-header-v1': 'tp.builtin_desc_get_header',
  'nnep-soap-v1': 'tp.builtin_desc_soap',
  'nnep-dubbo-tcp-v1': 'tp.builtin_desc_dubbo',
  'nnep-ws-channel-v1': 'tp.builtin_desc_ws',
};

export function suggestCloneName(
  baseName: string,
  locale: 'en' | 'zh',
  existingNames?: readonly string[]
): string {
  const clean =
    baseName
      .replace(/\s*(?:\((?:copy|副本)\)|(?:Copy|Custom|副本|自定义))(?:\s+\d+)?\s*$/i, '')
      .trim() || 'Traffic Profile';
  const suffix = locale === 'zh' ? '副本' : 'Copy';
  const candidate = `${clean} ${suffix}`;
  if (!existingNames || existingNames.length === 0) {
    return candidate;
  }
  const taken = new Set(existingNames.map((item) => item.trim().toLowerCase()));
  if (!taken.has(candidate.toLowerCase())) {
    return candidate;
  }
  let index = 2;
  while (taken.has(`${candidate} ${index}`.toLowerCase())) {
    index++;
  }
  return `${candidate} ${index}`;
}
