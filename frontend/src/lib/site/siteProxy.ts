import { ApiError } from '../errors.ts';
import type {
  DotNetTargetVersion,
  RuntimeType,
  Site,
  SiteProxyMode,
  TunnelSettings,
} from '../../types.ts';

export const DEFAULT_MAX_HOP_DEPTH = 4;

export const DEFAULT_TUNNEL_SETTINGS: TunnelSettings = {
  default_connect_timeout_ms: 15000,
  default_idle_timeout_ms: 300000,
  max_hop_depth: 4,
  global_max_streams: 512,
  auto_upgrade_site_proxy: true,
  drain_timeout_ms: 30000,
  allowed_listen_hosts: [],
};

export interface DotNetTargetVersionRule {
  defaultVersion: DotNetTargetVersion;
  allowed: readonly DotNetTargetVersion[];
  disabled: readonly DotNetTargetVersion[];
}

export const DOTNET_TARGET_VERSION_ORDER: readonly DotNetTargetVersion[] = [
  'net8',
  'net45',
  'net35',
];

export function getDotNetTargetVersionConfig(profileId?: string): DotNetTargetVersionRule {
  if (profileId === 'aspnet-core') {
    return {
      defaultVersion: 'net8',
      allowed: ['net8', 'net35'],
      disabled: ['net45'],
    };
  }
  return {
    defaultVersion: 'net35',
    allowed: ['net35', 'net45'],
    disabled: ['net8'],
  };
}

export function normalizeDotNetTargetVersion(
  profileId: string | undefined,
  current?: DotNetTargetVersion
): DotNetTargetVersion {
  const cfg = getDotNetTargetVersionConfig(profileId);
  if (current && cfg.allowed.includes(current)) {
    return current;
  }
  return cfg.defaultVersion;
}

export function isTunnelCapableRuntime(runtime: RuntimeType): boolean {
  return runtime !== 'php' && runtime !== 'asp';
}

export function supportsSiteProxyOutlet(
  site: Pick<Site, 'runtime' | 'archived_at' | 'credential_bound' | 'endpoint'>
): boolean {
  if (!isTunnelCapableRuntime(site.runtime)) return false;
  if (site.archived_at) return false;
  if (!site.credential_bound) return false;
  if (!site.endpoint?.trim()) return false;
  return true;
}

export function resolveSiteProxyMode(
  site?: Pick<Site, 'proxy_mode' | 'proxy_url' | 'proxy_site_id'> | null
): SiteProxyMode {
  if (!site) return 'direct';
  if (
    site.proxy_mode === 'direct' ||
    site.proxy_mode === 'external_proxy' ||
    site.proxy_mode === 'site_proxy'
  ) {
    return site.proxy_mode;
  }
  if (site.proxy_site_id?.trim()) return 'site_proxy';
  if (site.proxy_url?.trim()) return 'external_proxy';
  return 'direct';
}

export interface ProxyChainResolution {
  hops: Site[];
  depth: number;
  hasCycle: boolean;
  exceedsDepth: boolean;
}

export function computeSiteProxyChain(
  firstHopSiteId: string | undefined,
  allSites: readonly Site[],
  options: { currentSiteId?: string | null; maxHopDepth?: number } = {}
): ProxyChainResolution {
  const maxHopDepth = options.maxHopDepth ?? DEFAULT_MAX_HOP_DEPTH;
  const trimmed = firstHopSiteId?.trim();
  if (!trimmed) {
    return { hops: [], depth: 0, hasCycle: false, exceedsDepth: false };
  }
  const byId = new Map(allSites.map((s) => [s.id, s]));
  const seen = new Set<string>();
  if (options.currentSiteId) {
    seen.add(options.currentSiteId);
  }
  const hops: Site[] = [];
  let cursor: string | undefined = trimmed;
  let hasCycle = false;

  while (cursor) {
    if (seen.has(cursor)) {
      hasCycle = true;
      break;
    }
    seen.add(cursor);
    const hop = byId.get(cursor);
    if (!hop) break;
    hops.push(hop);
    cursor = hop.proxy_site_id?.trim() || undefined;
  }

  return {
    hops,
    depth: hops.length,
    hasCycle,
    exceedsDepth: hops.length > maxHopDepth,
  };
}

export type SiteProxyExclusionReason =
  | 'self'
  | 'unsupported_runtime'
  | 'unavailable'
  | 'cycle'
  | 'max_depth';

export interface SiteProxyCandidateFilterResult {
  eligible: Site[];
  excluded: Array<{ site: Site; reason: SiteProxyExclusionReason }>;
}

export function filterSiteProxyCandidates(params: {
  currentSiteId?: string | null;
  allSites: readonly Site[];
  maxHopDepth?: number;
}): SiteProxyCandidateFilterResult {
  const { currentSiteId = null, allSites, maxHopDepth = DEFAULT_MAX_HOP_DEPTH } = params;
  const eligible: Site[] = [];
  const excluded: Array<{ site: Site; reason: SiteProxyExclusionReason }> = [];

  // Compute max downstream chain depth rooted at currentSiteId so selecting an upstream hop
  // cannot cause any existing downstream site's chain to exceed maxHopDepth.
  const downstreamDepth = currentSiteId ? computeMaxDownstreamDepth(currentSiteId, allSites) : 0;

  for (const candidate of allSites) {
    if (currentSiteId && candidate.id === currentSiteId) {
      excluded.push({ site: candidate, reason: 'self' });
      continue;
    }
    if (!isTunnelCapableRuntime(candidate.runtime)) {
      excluded.push({ site: candidate, reason: 'unsupported_runtime' });
      continue;
    }
    if (!supportsSiteProxyOutlet(candidate)) {
      excluded.push({ site: candidate, reason: 'unavailable' });
      continue;
    }
    const chain = computeSiteProxyChain(candidate.id, allSites, {
      currentSiteId,
      maxHopDepth,
    });
    if (chain.hasCycle) {
      excluded.push({ site: candidate, reason: 'cycle' });
      continue;
    }
    if (chain.exceedsDepth || chain.hops.length + downstreamDepth > maxHopDepth) {
      excluded.push({ site: candidate, reason: 'max_depth' });
      continue;
    }
    eligible.push(candidate);
  }

  return { eligible, excluded };
}

function computeMaxDownstreamDepth(rootSiteId: string, allSites: readonly Site[]): number {
  const childrenByParent = new Map<string, string[]>();
  for (const s of allSites) {
    const parent = (s.proxy_site_id || '').trim();
    if (!parent) continue;
    const list = childrenByParent.get(parent);
    if (list) list.push(s.id);
    else childrenByParent.set(parent, [s.id]);
  }
  const visited = new Set<string>([rootSiteId]);
  const dfs = (id: string): number => {
    const children = childrenByParent.get(id);
    if (!children || children.length === 0) return 0;
    let best = 0;
    for (const child of children) {
      if (visited.has(child)) continue;
      visited.add(child);
      const d = 1 + dfs(child);
      if (d > best) best = d;
    }
    return best;
  };
  return dfs(rootSiteId);
}

export function formatCipherSuiteLabel(suite?: number): string {
  switch (suite) {
    case 1:
      return 'AES-128-GCM';
    case 2:
      return 'AES-128-CTR-HMAC';
    case 3:
      return 'ChaCha20-Poly1305';
    case 4:
      return 'ChaCha20-HMAC';
    default:
      return '';
  }
}

export function inferSiteHopTierLabel(site: Site): string {
  const version = site.capabilities?.runtime?.version || site.runtime_info?.version || '';
  if (site.runtime === 'java') {
    const match = version.match(/^1\.(\d+)|^(\d+)/);
    const major = match ? Number(match[1] || match[2]) : 0;
    if (major >= 8) return 'JDK 8+ · AES-128-GCM';
    if (major > 0) return 'Java 5 · AES-128-CTR-HMAC';
    return 'Java';
  }
  if (site.runtime === 'dotnet') {
    if (/^8\.|^9\.|net8/i.test(version)) return '.NET 8 · AES-128-GCM';
    if (/^4\.[5-9]|net45/i.test(version)) return '.NET 4.5+ · AES-128-CTR-HMAC';
    return '.NET 3.5 · AES-128-CTR-HMAC';
  }
  if (site.runtime === 'nodejs') {
    return 'Node.js · AES-128-GCM';
  }
  return site.runtime.toUpperCase();
}

export function isValidLoopbackListenHost(raw: string): boolean {
  const trimmed = raw.trim();
  return trimmed === '127.0.0.1' || trimmed === '::1';
}

export function canonicalizeTunnelBridgeIp(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed || trimmed.includes('%') || trimmed.includes('/') || /\s/.test(trimmed)) {
    return null;
  }
  if (/^(?:0|[1-9]\d{0,2})(?:\.(?:0|[1-9]\d{0,2})){3}$/.test(trimmed)) {
    const octets = trimmed.split('.').map((part) => Number.parseInt(part, 10));
    if (octets.some((n) => !Number.isFinite(n) || n < 0 || n > 255)) {
      return null;
    }
    if (octets[0] === 0 && octets[1] === 0 && octets[2] === 0 && octets[3] === 0) {
      return null;
    }
    if (octets[0] === 255 && octets[1] === 255 && octets[2] === 255 && octets[3] === 255) {
      return null;
    }
    if (octets[0] >= 224 && octets[0] <= 239) {
      return null;
    }
    return `${octets[0]}.${octets[1]}.${octets[2]}.${octets[3]}`;
  }
  if (
    trimmed.includes(':') &&
    !trimmed.includes('.') &&
    !trimmed.startsWith('[') &&
    !trimmed.endsWith(']')
  ) {
    try {
      const parsed = new URL(`http://[${trimmed}]/`);
      const host = parsed.hostname;
      if (!host.startsWith('[') || !host.endsWith(']')) {
        return null;
      }
      const canonical = host.slice(1, -1).toLowerCase();
      if (!canonical || canonical === '::' || canonical.startsWith('ff')) {
        return null;
      }
      if (/^::ffff:[0-9a-f]{1,4}:[0-9a-f]{1,4}$/.test(canonical)) {
        return null;
      }
      return canonical;
    } catch {
      return null;
    }
  }
  return null;
}

export interface AllowedListenHostsValidation {
  valid: boolean;
  hosts: string[];
  invalidEntry?: string;
}

export function parseAllowedListenHostsInput(raw: string): AllowedListenHostsValidation {
  const trimmed = raw.trim();
  if (!trimmed) {
    return { valid: true, hosts: [] };
  }
  const seen = new Set<string>();
  const hosts: string[] = [];
  for (const token of trimmed.split(/[\s,]+/)) {
    if (!token) continue;
    const canonical = canonicalizeTunnelBridgeIp(token);
    if (!canonical) {
      return { valid: false, hosts: [], invalidEntry: token };
    }
    if (isValidLoopbackListenHost(canonical)) {
      continue;
    }
    if (!seen.has(canonical)) {
      seen.add(canonical);
      hosts.push(canonical);
    }
  }
  return { valid: true, hosts };
}

export function isValidTunnelListenHost(
  raw: string,
  allowedListenHosts: readonly string[] = []
): boolean {
  const trimmed = raw.trim();
  if (isValidLoopbackListenHost(trimmed)) {
    return true;
  }
  const canonical = canonicalizeTunnelBridgeIp(trimmed);
  if (!canonical) {
    return false;
  }
  for (const candidate of allowedListenHosts) {
    if (canonicalizeTunnelBridgeIp(candidate) === canonical) {
      return true;
    }
  }
  return false;
}

export function validateTunnelProxyCredentialsDraft(username: string, password: string): boolean {
  const trimmedUser = username.trim();
  if ((trimmedUser !== '') !== (password !== '')) {
    return false;
  }
  if (trimmedUser === '' && password === '') {
    return true;
  }
  if (trimmedUser.includes(':')) {
    return false;
  }
  for (const s of [trimmedUser, password]) {
    for (let i = 0; i < s.length; i++) {
      const code = s.charCodeAt(i);
      if (code < 0x20 || code === 0x7f) {
        return false;
      }
    }
  }
  return true;
}

export function msToSecondsDraft(ms: number): string {
  if (!Number.isFinite(ms)) return '';
  return String(Math.round(ms / 1000));
}

export function secondsToMs(seconds: number): number {
  return Math.round(seconds * 1000);
}

export interface IntegerRangeValidation {
  valid: boolean;
  value: number | null;
}

export function validateIntegerRange(
  raw: string,
  min: number,
  max: number
): IntegerRangeValidation {
  const trimmed = raw.trim();
  if (!/^\d+$/.test(trimmed)) {
    return { valid: false, value: null };
  }
  const parsed = Number.parseInt(trimmed, 10);
  if (!Number.isFinite(parsed) || parsed < min || parsed > max) {
    return { valid: false, value: null };
  }
  return { valid: true, value: parsed };
}

export function formatListenAddress(host: string, port: number): string {
  const trimmed = host.trim();
  if (trimmed.includes(':')) {
    return `[${trimmed}]:${port}`;
  }
  return `${trimmed}:${port}`;
}

export interface HopUpgradeConflict {
  siteIds: string[];
  siteNames: string[];
  message: string;
}

export function extractHopUpgradeConflict(
  err: unknown,
  allSites: readonly Site[] = []
): HopUpgradeConflict | null {
  if (!(err instanceof ApiError)) return null;
  if (
    err.status !== 409 ||
    (err.code !== 'tunnel_hop_upgrade_required' && err.code !== 'proxy_hop_not_staged')
  ) {
    return null;
  }
  const details = err.details || {};
  const rawIds = Array.isArray(details.upgrade_required_site_ids)
    ? details.upgrade_required_site_ids.filter(
        (v): v is string => typeof v === 'string' && Boolean(v.trim())
      )
    : [];
  const rawNames = Array.isArray(details.upgrade_required_site_names)
    ? details.upgrade_required_site_names.filter(
        (v): v is string => typeof v === 'string' && Boolean(v.trim())
      )
    : [];
  const byId = new Map(allSites.map((s) => [s.id, s.name]));
  const resolvedNames = rawNames.length > 0 ? rawNames : rawIds.map((id) => byId.get(id) || id);
  return {
    siteIds: rawIds,
    siteNames: resolvedNames,
    message: err.message,
  };
}

export interface SiteReferenceItem {
  id: string;
  name: string;
}

export interface SiteInUseConflict {
  referencingSites: SiteReferenceItem[];
  referencingProxies: SiteReferenceItem[];
  message: string;
}

function parseRefList(raw: unknown): SiteReferenceItem[] {
  if (!Array.isArray(raw)) return [];
  const out: SiteReferenceItem[] = [];
  for (const item of raw) {
    if (item && typeof item === 'object') {
      const rec = item as Record<string, unknown>;
      const id = typeof rec.id === 'string' ? rec.id : '';
      const name = typeof rec.name === 'string' ? rec.name : id;
      if (id || name) {
        out.push({ id: id || name, name: name || id });
      }
    } else if (typeof item === 'string' && item.trim()) {
      out.push({ id: item.trim(), name: item.trim() });
    }
  }
  return out;
}

export function extractSiteInUseConflict(err: unknown): SiteInUseConflict | null {
  if (!(err instanceof ApiError)) return null;
  if (err.status !== 409 || err.code !== 'site_in_use_as_proxy') return null;
  const details = err.details || {};
  return {
    referencingSites: parseRefList(details.referencing_sites),
    referencingProxies: parseRefList(details.referencing_proxies),
    message: err.message,
  };
}
