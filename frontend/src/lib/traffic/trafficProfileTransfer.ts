import type {
  TrafficCarrierType,
  TrafficEncoding,
  TrafficProfile,
  TrafficProfileProtocol,
  TrafficRequestSpec,
} from '../../types.ts';
import { validateJA3Input, type JA3ValidationCode } from '../tlsFingerprint.ts';
import {
  effectiveTrafficProtocol,
  REQUEST_CARRIERS,
  REQUEST_METHODS,
  RESPONSE_CARRIERS,
  TRAFFIC_ENCODINGS,
  suggestCloneName,
} from './trafficProfile.ts';

export type TrafficProfileConflictKind = 'custom' | 'builtin' | 'locked';

export type TrafficProfileConflictPolicy = 'update_existing' | 'rename_copy' | 'skip_existing';

export type TrafficProfilePasswordMode = 'keep' | 'regenerate';

export type TrafficProfileItemErrorCode = 'not_object' | 'missing_request_response' | 'invalid_ja3';

export interface ParsedTrafficProfileTransferItem {
  index: number;
  valid: boolean;
  profile?: TrafficProfile;
  sourceHash?: string;
  protocol: TrafficProfileProtocol;
  hasPassword: boolean;
  errorCode?: TrafficProfileItemErrorCode;
  ja3ErrorCode?: JA3ValidationCode;
}

export interface ParsedTrafficProfileTransferResult {
  empty: boolean;
  syntaxError: string | null;
  items: ParsedTrafficProfileTransferItem[];
}

export type ResolvedTrafficProfileImportAction = 'create' | 'update' | 'rename' | 'skip';

export interface PlannedTrafficProfileImportItem {
  index: number;
  sourceName: string;
  targetName: string;
  action: ResolvedTrafficProfileImportAction;
  conflictKind?: TrafficProfileConflictKind;
  existingProfile?: TrafficProfile;
  payload: TrafficProfile;
  rotatePasswordAfterUpdate: boolean;
}

export interface TrafficProfileImportPlan {
  items: PlannedTrafficProfileImportItem[];
  conflictCount: number;
  customConflictCount: number;
  builtinConflictCount: number;
}

const CODE_FENCE_RE = /^```(?:json|jsonc)?\s*\r?\n([\s\S]*?)\r?\n```$/i;

const VALID_METHODS = new Set<string>(REQUEST_METHODS);
const VALID_REQUEST_CARRIERS = new Set<string>(REQUEST_CARRIERS);
const VALID_RESPONSE_CARRIERS = new Set<string>(RESPONSE_CARRIERS);
const VALID_ENCODINGS = new Set<string>(TRAFFIC_ENCODINGS);

export function stripOptionalJsonCodeFence(rawText: string): string {
  const trimmed = rawText.trim();
  const match = CODE_FENCE_RE.exec(trimmed);
  return match ? match[1].trim() : trimmed;
}

export function serializeTrafficProfileForClipboard(profile: TrafficProfile): string {
  return JSON.stringify(profile, null, 2);
}

function isPlainRecord(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === 'object' && !Array.isArray(value);
}

function parseSingleCandidate(
  candidate: unknown,
  index: number,
  fallbackLabelPrefix: string
): ParsedTrafficProfileTransferItem {
  if (!isPlainRecord(candidate)) {
    return {
      index,
      valid: false,
      protocol: 'http',
      hasPassword: false,
      errorCode: 'not_object',
    };
  }

  const req = candidate.request;
  const resp = candidate.response;
  if (!isPlainRecord(req) || !isPlainRecord(resp)) {
    return {
      index,
      valid: false,
      protocol: 'http',
      hasPassword: false,
      errorCode: 'missing_request_response',
    };
  }

  const reqCarrier = req.carrier;
  const respCarrier = resp.carrier;
  if (
    !isPlainRecord(reqCarrier) ||
    !isPlainRecord(respCarrier) ||
    typeof reqCarrier.type !== 'string' ||
    !VALID_REQUEST_CARRIERS.has(reqCarrier.type) ||
    typeof respCarrier.type !== 'string' ||
    !VALID_RESPONSE_CARRIERS.has(respCarrier.type)
  ) {
    return {
      index,
      valid: false,
      protocol: 'http',
      hasPassword: false,
      errorCode: 'missing_request_response',
    };
  }

  const rawProtocolValue =
    typeof candidate.protocol === 'string' ? candidate.protocol.trim().toLowerCase() : '';
  const rawProtocol: TrafficProfileProtocol =
    rawProtocolValue === 'ws' || rawProtocolValue === 'dubbo' ? rawProtocolValue : 'http';
  const rawMethod = typeof req.method === 'string' ? req.method.trim().toUpperCase() : 'POST';
  const reqEncoding = typeof req.encoding === 'string' ? req.encoding.trim().toLowerCase() : '';
  const respEncoding = typeof resp.encoding === 'string' ? resp.encoding.trim().toLowerCase() : '';

  if (
    (rawProtocol === 'http' && !VALID_METHODS.has(rawMethod)) ||
    !VALID_ENCODINGS.has(reqEncoding) ||
    !VALID_ENCODINGS.has(respEncoding)
  ) {
    return {
      index,
      valid: false,
      protocol: rawProtocol,
      hasPassword: false,
      errorCode: 'missing_request_response',
    };
  }

  const tlsFingerprint =
    typeof candidate.tls_fingerprint === 'string' ? candidate.tls_fingerprint.trim() : '';
  const tlsJA3 = typeof candidate.tls_ja3 === 'string' ? candidate.tls_ja3.trim() : '';
  if (tlsFingerprint.toLowerCase() === 'custom') {
    const ja3Err = validateJA3Input(tlsJA3);
    if (ja3Err !== null) {
      return {
        index,
        valid: false,
        protocol: rawProtocol,
        hasPassword: false,
        errorCode: 'invalid_ja3',
        ja3ErrorCode: ja3Err,
      };
    }
  }

  const rawName = typeof candidate.name === 'string' ? candidate.name.trim() : '';
  const name = rawName || `${fallbackLabelPrefix} ${index + 1}`;
  const description =
    typeof candidate.description === 'string' && candidate.description.trim()
      ? candidate.description.trim()
      : undefined;
  const password =
    typeof candidate.password === 'string' && candidate.password.trim()
      ? candidate.password.trim()
      : undefined;
  const pskHex =
    typeof candidate.psk_hex === 'string' && candidate.psk_hex.trim()
      ? candidate.psk_hex.trim()
      : undefined;
  const sourceHash =
    typeof candidate.hash === 'string' && candidate.hash.trim() ? candidate.hash.trim() : undefined;

  const rawRandom = isPlainRecord(req.random) ? req.random : undefined;
  const sanitizedRandom = (() => {
    if (!rawRandom || rawRandom.enabled !== true) return undefined;
    const queryParams =
      typeof rawRandom.query_params === 'number' && Number.isFinite(rawRandom.query_params)
        ? Math.max(0, Math.min(8, Math.trunc(rawRandom.query_params)))
        : 0;
    const headers =
      typeof rawRandom.headers === 'number' && Number.isFinite(rawRandom.headers)
        ? Math.max(0, Math.min(8, Math.trunc(rawRandom.headers)))
        : 0;
    const cookies =
      typeof rawRandom.cookies === 'number' && Number.isFinite(rawRandom.cookies)
        ? Math.max(0, Math.min(8, Math.trunc(rawRandom.cookies)))
        : 0;
    const useDubboDefaultCounts =
      rawProtocol === 'dubbo' && queryParams === 0 && headers === 0 && cookies === 0;
    return {
      enabled: true,
      query_params: useDubboDefaultCounts ? 0 : queryParams,
      headers: useDubboDefaultCounts ? 1 : headers,
      cookies: useDubboDefaultCounts ? 0 : cookies,
      name_length:
        typeof rawRandom.name_length === 'number' && Number.isFinite(rawRandom.name_length)
          ? Math.max(4, Math.min(32, Math.trunc(rawRandom.name_length)))
          : 8,
      value_length:
        typeof rawRandom.value_length === 'number' && Number.isFinite(rawRandom.value_length)
          ? Math.max(1, Math.min(512, Math.trunc(rawRandom.value_length)))
          : 12,
      alphabet:
        typeof rawRandom.alphabet === 'string' && rawRandom.alphabet.trim()
          ? rawRandom.alphabet.trim()
          : undefined,
    };
  })();

  const typedCandidate = candidate as unknown as TrafficProfile;
  const profile: TrafficProfile = {
    ...typedCandidate,
    id: '',
    name,
    description,
    protocol: rawProtocol,
    password,
    psk_hex: pskHex,
    tls_fingerprint: tlsFingerprint || undefined,
    tls_ja3: tlsFingerprint.toLowerCase() === 'custom' ? tlsJA3 : undefined,
    builtin: false,
    hash: '',
    request: {
      ...typedCandidate.request,
      method: (rawProtocol === 'ws' ? 'POST' : rawMethod) as TrafficRequestSpec['method'],
      carrier: {
        ...typedCandidate.request.carrier,
        type: reqCarrier.type as TrafficCarrierType,
      },
      encoding: reqEncoding as TrafficEncoding,
      random: sanitizedRandom,
    },
    response: {
      ...typedCandidate.response,
      status_code:
        typeof resp.status_code === 'number' && Number.isFinite(resp.status_code)
          ? resp.status_code
          : 200,
      content_type:
        typeof resp.content_type === 'string' && resp.content_type.trim()
          ? resp.content_type
          : 'application/octet-stream',
      carrier: {
        ...typedCandidate.response.carrier,
        type: respCarrier.type as TrafficCarrierType,
      },
      encoding: respEncoding as TrafficEncoding,
    },
  };

  return {
    index,
    valid: true,
    profile,
    sourceHash,
    protocol: effectiveTrafficProtocol(profile),
    hasPassword: Boolean(password || pskHex),
  };
}

export function parseTrafficProfileTransferText(
  rawText: string,
  fallbackLabelPrefix = 'Imported Profile'
): ParsedTrafficProfileTransferResult {
  const cleaned = stripOptionalJsonCodeFence(rawText);
  if (!cleaned) {
    return { empty: true, syntaxError: null, items: [] };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(cleaned);
  } catch (err) {
    return {
      empty: false,
      syntaxError: err instanceof Error ? err.message : String(err),
      items: [],
    };
  }

  let rawItems: unknown[];
  if (Array.isArray(parsed)) {
    rawItems = parsed;
  } else if (isPlainRecord(parsed) && Array.isArray(parsed.traffic_profiles)) {
    rawItems = parsed.traffic_profiles;
  } else {
    rawItems = [parsed];
  }

  if (rawItems.length === 0) {
    return { empty: false, syntaxError: null, items: [] };
  }

  const items = rawItems.map((entry, idx) => parseSingleCandidate(entry, idx, fallbackLabelPrefix));
  return { empty: false, syntaxError: null, items };
}

export function suggestUniqueTrafficProfileName(
  baseName: string,
  usedNames: ReadonlySet<string>,
  locale: 'en' | 'zh'
): string {
  const trimmed = baseName.trim() || 'Traffic Profile';
  if (!usedNames.has(trimmed)) {
    return trimmed;
  }
  const cloneBase = suggestCloneName(trimmed, locale);
  if (!usedNames.has(cloneBase)) {
    return cloneBase;
  }
  let suffix = 2;
  while (usedNames.has(`${cloneBase} ${suffix}`)) {
    suffix += 1;
  }
  return `${cloneBase} ${suffix}`;
}

function applyPasswordMode(
  profile: TrafficProfile,
  passwordMode: TrafficProfilePasswordMode
): TrafficProfile {
  if (passwordMode === 'regenerate') {
    return {
      ...profile,
      password: undefined,
      psk_hex: undefined,
    };
  }
  return profile;
}

export function resolveTrafficProfileImportPlan(params: {
  profiles: TrafficProfile[];
  existingProfiles: TrafficProfile[];
  lockedProfileIds?: ReadonlySet<string>;
  conflictPolicy: TrafficProfileConflictPolicy;
  passwordMode: TrafficProfilePasswordMode;
  singleNameOverride?: string;
  locale: 'en' | 'zh';
}): TrafficProfileImportPlan {
  const {
    profiles,
    existingProfiles,
    lockedProfileIds,
    conflictPolicy,
    passwordMode,
    singleNameOverride,
    locale,
  } = params;

  const existingByName = new Map<string, TrafficProfile>();
  const usedNames = new Set<string>();
  for (const existing of existingProfiles) {
    const cleanName = existing.name.trim();
    if (!cleanName) continue;
    existingByName.set(cleanName, existing);
    usedNames.add(cleanName);
  }

  const plannedItems: PlannedTrafficProfileImportItem[] = [];
  let conflictCount = 0;
  let customConflictCount = 0;
  let builtinConflictCount = 0;

  const isSingle = profiles.length === 1;

  for (let i = 0; i < profiles.length; i++) {
    const item = profiles[i];
    const desiredName =
      isSingle && singleNameOverride !== undefined && singleNameOverride.trim() !== ''
        ? singleNameOverride.trim()
        : item.name.trim() || `Imported Profile ${i + 1}`;

    const existing = existingByName.get(desiredName);
    const basePayload = applyPasswordMode(item, passwordMode);

    if (existing) {
      conflictCount += 1;
      const isLockedCustom = !existing.builtin && Boolean(lockedProfileIds?.has(existing.id));
      const conflictKind: TrafficProfileConflictKind = existing.builtin
        ? 'builtin'
        : isLockedCustom
          ? 'locked'
          : 'custom';
      if (existing.builtin) {
        builtinConflictCount += 1;
      } else if (!isLockedCustom) {
        customConflictCount += 1;
      }

      if (conflictPolicy === 'skip_existing') {
        plannedItems.push({
          index: i,
          sourceName: desiredName,
          targetName: existing.name,
          action: 'skip',
          conflictKind,
          existingProfile: existing,
          payload: { ...basePayload, name: existing.name },
          rotatePasswordAfterUpdate: false,
        });
        continue;
      }

      if (!existing.builtin && !isLockedCustom && conflictPolicy === 'update_existing') {
        plannedItems.push({
          index: i,
          sourceName: desiredName,
          targetName: existing.name,
          action: 'update',
          conflictKind: 'custom',
          existingProfile: existing,
          payload: {
            ...basePayload,
            id: existing.id,
            name: existing.name,
            builtin: false,
            hash: '',
          },
          rotatePasswordAfterUpdate: passwordMode === 'regenerate',
        });
        continue;
      }

      const disambiguated = suggestUniqueTrafficProfileName(desiredName, usedNames, locale);
      usedNames.add(disambiguated);
      plannedItems.push({
        index: i,
        sourceName: desiredName,
        targetName: disambiguated,
        action: 'rename',
        conflictKind,
        existingProfile: existing,
        payload: {
          ...basePayload,
          id: '',
          name: disambiguated,
          builtin: false,
          hash: '',
        },
        rotatePasswordAfterUpdate: false,
      });
      continue;
    }

    if (usedNames.has(desiredName)) {
      const disambiguated = suggestUniqueTrafficProfileName(desiredName, usedNames, locale);
      usedNames.add(disambiguated);
      plannedItems.push({
        index: i,
        sourceName: desiredName,
        targetName: disambiguated,
        action: 'rename',
        payload: {
          ...basePayload,
          id: '',
          name: disambiguated,
          builtin: false,
          hash: '',
        },
        rotatePasswordAfterUpdate: false,
      });
      continue;
    }

    usedNames.add(desiredName);
    plannedItems.push({
      index: i,
      sourceName: desiredName,
      targetName: desiredName,
      action: 'create',
      payload: {
        ...basePayload,
        id: '',
        name: desiredName,
        builtin: false,
        hash: '',
      },
      rotatePasswordAfterUpdate: false,
    });
  }

  return {
    items: plannedItems,
    conflictCount,
    customConflictCount,
    builtinConflictCount,
  };
}
