import { normalizeJavaOptionsForState } from '../../lib/java/javaProbe.ts';
import { getDefaultBuiltinProfileId } from '../../lib/runtimeMeta.ts';
import { normalizeDotNetTargetVersion } from '../../lib/site/siteProxy.ts';
import {
  isDubboEndpointUrl,
  isSoapTrafficProfileCompatible,
  isWebSocketEndpointUrl,
} from '../../lib/traffic/trafficProfile.ts';
import type {
  DotNetGenMode,
  DotNetGenOptions,
  DotNetTargetVersion,
  GeneratorHistoryEntry,
  JavaComponent,
  JavaContainer,
  JavaGenOptions,
  RuntimeType,
  Site,
} from '../../types.ts';

const SITE_GENERATOR_PREFS_KEY = 'noone_site_generator_prefs_v1';
const MAX_SAVED_SITE_PREFS = 100;

export interface SiteGeneratorPreference {
  runtime: RuntimeType;
  scriptProfile?: string;
  dotnetTargetVersion?: DotNetTargetVersion;
  dotnetGenMode?: DotNetGenMode;
  dotnetOpts?: DotNetGenOptions;
  javaGenMode?: 'builtin' | 'advanced';
  javaOpts?: JavaGenOptions;
  updatedAt?: number;
}

export interface ResolvedSiteScriptDefaults {
  scriptProfile: string;
  dotnetTargetVersion: DotNetTargetVersion;
  dotnetGenMode: DotNetGenMode;
  dotnetOpts: DotNetGenOptions;
  javaGenMode: 'builtin' | 'advanced';
  javaOpts: JavaGenOptions;
  explicitRequest: boolean;
}

function makeDefaultDotNetOptions(mode: DotNetGenMode = 'builtin'): DotNetGenOptions {
  return {
    mode,
    container: 'iis_aspnet',
    component: 'http_module',
    target_version: 'net35',
    packer: 'aspx',
    async: false,
    url_pattern: '/api/noone',
  };
}

function makeDefaultJavaOptions(
  container: JavaContainer = 'tomcat',
  component: JavaComponent = 'filter'
): JavaGenOptions {
  return {
    container,
    component,
    server_version: '',
    target_jdk: 8,
    shrink: true,
    static_initialize: true,
    debug: false,
    by_pass_java_module: false,
    lambda_suffix: false,
    obfuscation: { enabled: false },
    obfuscation_scope: 'ALL',
    packer: 'DefaultBase64',
    shell_tool: 'noone',
    probe: { enabled: false, method: 'ResponseBody', resp_header_name: '' },
    url_pattern:
      component === 'raw_websocket' ? '/ws' : component === 'dubbo_filter' ? undefined : '/*',
    traffic_match: {
      mode: 'header',
      name: 'User-Agent',
      value: '',
    },
  };
}

let pendingPairGeneratorPreference: SiteGeneratorPreference | null = null;

export function stashPendingPairGeneratorPreference(pref: SiteGeneratorPreference | null): void {
  pendingPairGeneratorPreference = pref ? { ...pref, updatedAt: Date.now() } : null;
}

export function consumePendingPairGeneratorPreference(
  expectedRuntime?: RuntimeType
): SiteGeneratorPreference | null {
  const current = pendingPairGeneratorPreference;
  pendingPairGeneratorPreference = null;
  if (!current) return null;
  if (expectedRuntime && current.runtime !== expectedRuntime) return null;
  return current;
}

function readPrefsStore(): Record<string, SiteGeneratorPreference> {
  if (typeof window === 'undefined' || !window.localStorage) return {};
  try {
    const raw = window.localStorage.getItem(SITE_GENERATOR_PREFS_KEY);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    return parsed as Record<string, SiteGeneratorPreference>;
  } catch {
    return {};
  }
}

function writePrefsStore(store: Record<string, SiteGeneratorPreference>): void {
  if (typeof window === 'undefined' || !window.localStorage) return;
  try {
    const entries = Object.entries(store);
    if (entries.length > MAX_SAVED_SITE_PREFS) {
      entries.sort((a, b) => (b[1].updatedAt ?? 0) - (a[1].updatedAt ?? 0));
      store = Object.fromEntries(entries.slice(0, MAX_SAVED_SITE_PREFS));
    }
    window.localStorage.setItem(SITE_GENERATOR_PREFS_KEY, JSON.stringify(store));
  } catch {}
}

export function loadSiteGeneratorPreference(siteId: string): SiteGeneratorPreference | null {
  if (!siteId) return null;
  const store = readPrefsStore();
  return store[siteId] ?? null;
}

export function saveSiteGeneratorPreference(siteId: string, pref: SiteGeneratorPreference): void {
  if (!siteId) return;
  const store = readPrefsStore();
  store[siteId] = { ...pref, updatedAt: Date.now() };
  writePrefsStore(store);
}

function inferDotNetMajorVersion(versionText: string): number | null {
  const trimmed = versionText.trim();
  if (!trimmed) return null;
  const match = trimmed.match(/(?:\.NET\s+|net)?(\d+)(?:\.(\d+))?/i);
  if (!match) return null;
  const major = Number.parseInt(match[1], 10);
  return Number.isFinite(major) ? major : null;
}

function inferDotNetIisTargetVersion(versionText: string): DotNetTargetVersion {
  if (/(?:^|\D)4\.[5-9]|net45/i.test(versionText)) return 'net45';
  return 'net35';
}

function inferSiteIsAspNetCore(site: Site): boolean {
  const hostHints = [
    site.runtime_info?.container,
    site.runtime_info?.sapi_or_host,
    site.capabilities?.runtime?.container,
    site.capabilities?.capabilities?.host_track,
    site.mount_type,
  ]
    .filter(Boolean)
    .join(' ')
    .toLowerCase();
  if (/aspnet[-_\s]?core|kestrel/.test(hostHints)) return true;

  const osHints = [site.host_os?.os_family, site.host_os?.os_name, site.capabilities?.runtime?.os]
    .filter(Boolean)
    .join(' ')
    .toLowerCase();
  if (/\b(?:linux|darwin|macos|unix)\b/.test(osHints)) return true;

  const versionText = site.runtime_info?.version || site.capabilities?.runtime?.version || '';
  const major = inferDotNetMajorVersion(versionText);
  if (major !== null && major >= 5) return true;
  return false;
}

function findMatchingHistoryEntry(
  site: Site,
  history: readonly GeneratorHistoryEntry[]
): GeneratorHistoryEntry | null {
  const siteProfileHash = site.traffic_profile_hash || site.traffic_profile?.hash || '';
  const siteProfileId = site.traffic_profile_id || site.traffic_profile?.id || '';
  const candidates = history.filter((entry) => {
    if (entry.runtime !== site.runtime) return false;
    if (
      entry.runtime === 'java' &&
      entry.mode === 'javagen' &&
      entry.java_options?.shell_tool === 'suo5'
    ) {
      return false;
    }
    if (
      siteProfileHash &&
      entry.traffic_profile_hash &&
      entry.traffic_profile_hash === siteProfileHash
    ) {
      return true;
    }
    if (siteProfileId && entry.traffic_profile_id && entry.traffic_profile_id === siteProfileId) {
      return true;
    }
    return false;
  });
  return candidates[0] ?? null;
}

export function resolveSiteScriptDefaults(
  site: Site,
  options?: {
    savedPref?: SiteGeneratorPreference | null;
    history?: readonly GeneratorHistoryEntry[];
    javaGenAvailable?: boolean;
  }
): ResolvedSiteScriptDefaults {
  const defaultBuiltin = getDefaultBuiltinProfileId(site.runtime);
  const base: ResolvedSiteScriptDefaults = {
    scriptProfile: defaultBuiltin,
    dotnetTargetVersion: normalizeDotNetTargetVersion(defaultBuiltin),
    dotnetGenMode: 'builtin',
    dotnetOpts: makeDefaultDotNetOptions(),
    javaGenMode: 'builtin',
    javaOpts: makeDefaultJavaOptions(),
    explicitRequest: false,
  };

  const saved = options?.savedPref;
  if (saved && saved.runtime === site.runtime) {
    if (site.runtime === 'java' && saved.javaGenMode === 'advanced' && saved.javaOpts) {
      return {
        ...base,
        javaGenMode: options?.javaGenAvailable === false ? 'builtin' : 'advanced',
        javaOpts: normalizeJavaOptionsForState({ ...saved.javaOpts, shell_tool: 'noone' }),
        explicitRequest: options?.javaGenAvailable !== false,
      };
    }
    if (site.runtime === 'dotnet' && saved.dotnetGenMode === 'advanced' && saved.dotnetOpts) {
      return {
        ...base,
        dotnetGenMode: 'advanced',
        dotnetOpts: { ...saved.dotnetOpts, mode: 'advanced' },
        explicitRequest: true,
      };
    }
    const nextBuiltin = saved.scriptProfile || defaultBuiltin;
    return {
      ...base,
      scriptProfile: nextBuiltin,
      dotnetTargetVersion: normalizeDotNetTargetVersion(nextBuiltin, saved.dotnetTargetVersion),
      explicitRequest: true,
    };
  }

  const endpoint = (site.endpoint || '').trim().toLowerCase();
  const matchedHistory = options?.history ? findMatchingHistoryEntry(site, options.history) : null;

  if (site.runtime === 'dotnet') {
    if (matchedHistory?.mode === 'dotnetgen' && matchedHistory.dotnet_options) {
      return {
        ...base,
        dotnetGenMode: 'advanced',
        dotnetOpts: { ...matchedHistory.dotnet_options, mode: 'advanced' },
        explicitRequest: true,
      };
    }
    if (inferSiteIsAspNetCore(site)) {
      return {
        ...base,
        scriptProfile: 'aspnet-core',
        dotnetTargetVersion: 'net8',
        explicitRequest: true,
      };
    }
    const versionText = site.runtime_info?.version || site.capabilities?.runtime?.version || '';
    const iisVersion = inferDotNetIisTargetVersion(versionText);
    if (endpoint.endsWith('.asmx') || isSoapTrafficProfileCompatible(site.traffic_profile)) {
      return {
        ...base,
        scriptProfile: 'iis-asmx',
        dotnetTargetVersion: iisVersion,
        explicitRequest: true,
      };
    }
    if (endpoint.endsWith('.ashx')) {
      return {
        ...base,
        scriptProfile: 'iis-ashx',
        dotnetTargetVersion: iisVersion,
        explicitRequest: true,
      };
    }
    if (matchedHistory?.mode === 'builtin' && matchedHistory.profile_id) {
      return {
        ...base,
        scriptProfile: matchedHistory.profile_id,
        dotnetTargetVersion: normalizeDotNetTargetVersion(
          matchedHistory.profile_id,
          matchedHistory.dotnet_options?.target_version ?? iisVersion
        ),
        explicitRequest: true,
      };
    }
    return {
      ...base,
      scriptProfile: 'iis-aspx',
      dotnetTargetVersion: iisVersion,
      explicitRequest: iisVersion !== 'net35',
    };
  }

  if (site.runtime === 'java') {
    const looksLikeBuiltinPage = endpoint.endsWith('.jsp') || endpoint.endsWith('.jspx');
    if (
      matchedHistory?.mode === 'javagen' &&
      matchedHistory.java_options &&
      !looksLikeBuiltinPage &&
      options?.javaGenAvailable !== false
    ) {
      return {
        ...base,
        javaGenMode: 'advanced',
        javaOpts: normalizeJavaOptionsForState({
          ...matchedHistory.java_options,
          shell_tool: 'noone',
        }),
        explicitRequest: true,
      };
    }
    if (isDubboEndpointUrl(site.endpoint) && options?.javaGenAvailable !== false) {
      return {
        ...base,
        javaGenMode: 'advanced',
        javaOpts: makeDefaultJavaOptions('dubbo', 'dubbo_filter'),
        explicitRequest: true,
      };
    }
    if (
      (isWebSocketEndpointUrl(site.endpoint) ||
        site.capabilities?.capabilities?.host_track === 'java_raw_ws') &&
      options?.javaGenAvailable !== false
    ) {
      return {
        ...base,
        javaGenMode: 'advanced',
        javaOpts: makeDefaultJavaOptions('tomcat', 'raw_websocket'),
        explicitRequest: true,
      };
    }
    if (endpoint.endsWith('.jspx')) {
      return { ...base, scriptProfile: 'jspx', explicitRequest: true };
    }
    return base;
  }

  if (site.runtime === 'php' && matchedHistory?.mode === 'builtin' && matchedHistory.profile_id) {
    return { ...base, scriptProfile: matchedHistory.profile_id, explicitRequest: true };
  }
  if (
    site.runtime === 'nodejs' &&
    matchedHistory?.mode === 'builtin' &&
    matchedHistory.profile_id
  ) {
    return { ...base, scriptProfile: matchedHistory.profile_id, explicitRequest: true };
  }

  return base;
}
