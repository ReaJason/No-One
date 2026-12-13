import type { Site } from '@/types';

export type HomeAttentionReason = 'offline' | 'drift' | 'rebind';

export interface HomeSiteMetrics {
  total: number;
  activeTotal: number;
  archived: number;
  connected: number;
  offline: number;
  pending: number;
  connectedPct: number;
  offlinePct: number;
  drift: number;
  rebind: number;
  attentionSites: Site[];
}

function hasSiteTrafficDrift(site: Site): boolean {
  const active = (site.traffic_profile_hash || '').trim();
  const deployed = (site.deployed_traffic_hash || '').trim();
  return Boolean(active && deployed && active !== deployed);
}

export function getHomeAttentionReasons(site: Site): HomeAttentionReason[] {
  if (site.archived_at || site.status === 'archived') return [];
  const reasons: HomeAttentionReason[] = [];
  if (site.status === 'credential_unbound') reasons.push('rebind');
  if (site.status === 'offline') reasons.push('offline');
  if (hasSiteTrafficDrift(site)) reasons.push('drift');
  return reasons;
}

export function computeHomeSiteMetrics(sites: Site[]): HomeSiteMetrics {
  let archived = 0;
  let connected = 0;
  let offline = 0;
  let pending = 0;
  let drift = 0;
  let rebind = 0;
  const attentionSites: Site[] = [];

  for (const s of sites) {
    if (s.archived_at || s.status === 'archived') {
      archived++;
      continue;
    }
    if (s.status === 'connected') connected++;
    else if (s.status === 'offline') offline++;
    else pending++;

    const reasons = getHomeAttentionReasons(s);
    if (reasons.includes('drift')) drift++;
    if (reasons.includes('rebind')) rebind++;
    if (reasons.length > 0) attentionSites.push(s);
  }

  const activeTotal = sites.length - archived;
  const connectedPct = activeTotal > 0 ? Math.round((connected / activeTotal) * 100) : 0;
  const offlinePct = activeTotal > 0 ? Math.round((offline / activeTotal) * 100) : 0;

  return {
    total: sites.length,
    activeTotal,
    archived,
    connected,
    offline,
    pending,
    connectedPct,
    offlinePct,
    drift,
    rebind,
    attentionSites,
  };
}
