import { cn } from 'cn';

import type { TranslateFn } from '@/lib/i18n';
import { computeSiteProxyChain } from '@/lib/site/siteProxy';
import { isDubboEndpointUrl, isNativeWebSocketSite } from '@/lib/traffic/trafficProfile';
import { TooltipLabel } from '@/components/ui/tooltip';
import type { Site } from '@/types';

export interface StatusBadgeOptions {
  cachedMode?: boolean;
  testId?: string;
  className?: string;
}

export function renderStatusBadge(site: Site, t: TranslateFn, options?: StatusBadgeOptions) {
  const testId = options?.testId ?? `site-status-${site.id}`;
  if (options?.cachedMode) {
    return (
      <span
        className={cn(
          'inline-flex items-center gap-2 text-xs font-medium text-status-warn',
          options.className
        )}
        data-testid={testId}
      >
        <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-status-warn" />
        {t('ws.cached_badge')}
      </span>
    );
  }
  switch (site.status) {
    case 'connected':
      return (
        <span
          className={cn(
            'inline-flex items-center gap-2 text-xs font-medium text-status-ok',
            options?.className
          )}
          data-testid={testId}
        >
          <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-status-ok" />
          {t('sites.status_connected')}
        </span>
      );
    case 'offline':
      return (
        <span
          className={cn(
            'inline-flex items-center gap-2 text-xs font-medium text-destructive',
            options?.className
          )}
          data-testid={testId}
        >
          <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-destructive" />
          {t('sites.status_offline')}
        </span>
      );
    case 'archived':
      return (
        <span
          className={cn(
            'inline-flex items-center gap-2 text-xs font-medium text-muted-foreground',
            options?.className
          )}
          data-testid={testId}
        >
          <span
            aria-hidden="true"
            className="size-2 shrink-0 rounded-full bg-muted-foreground/40"
          />
          {t('sites.status_archived')}
        </span>
      );
    case 'credential_unbound':
      return (
        <span
          className={cn(
            'inline-flex items-center gap-2 text-xs font-medium text-status-warn',
            options?.className
          )}
          data-testid={testId}
        >
          <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-status-warn" />
          {t('sites.status_rebind')}
        </span>
      );
    default:
      return (
        <span
          className={cn(
            'inline-flex items-center gap-2 text-xs font-medium text-muted-foreground',
            options?.className
          )}
          data-testid={testId}
        >
          <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-primary" />
          {t('sites.status_pending')}
        </span>
      );
  }
}

export function isPlaintextTransportSite(site: Site): boolean {
  if (site.tls_mode === 'http' || site.tls_mode === 'ws' || site.tls_mode === 'dubbo') {
    return true;
  }
  if (
    site.tls_mode === 'https_insecure' ||
    site.tls_mode === 'https_custom_ca' ||
    site.tls_mode === 'https_strict' ||
    site.tls_mode === 'wss_insecure' ||
    site.tls_mode === 'wss_custom_ca' ||
    site.tls_mode === 'wss_strict'
  ) {
    return false;
  }
  if (site.protocol === 'http' || site.protocol === 'ws' || site.protocol === 'dubbo') {
    return true;
  }
  const ep = (site.endpoint || '').trim().toLowerCase();
  return ep.startsWith('http://') || ep.startsWith('ws://') || ep.startsWith('dubbo://');
}

export interface SiteCustomHeadersPartition {
  userHeaders: string[];
  profileGateHeaders: string[];
}

export function partitionSiteCustomHeaders(site: Site): SiteCustomHeadersPartition {
  const names = site.custom_header_names || [];
  if (names.length === 0) {
    return { userHeaders: [], profileGateHeaders: [] };
  }
  const profileHeaderSet = new Set<string>();
  const req = site.traffic_profile?.request;
  if (req) {
    for (const rule of req.match || []) {
      if (rule.location === 'header' && rule.name?.trim()) {
        profileHeaderSet.add(rule.name.trim().toLowerCase());
      }
    }
    for (const key of Object.keys(req.headers || {})) {
      if (key.trim()) {
        profileHeaderSet.add(key.trim().toLowerCase());
      }
    }
    if (req.carrier?.type === 'header' && req.carrier.field_name?.trim()) {
      profileHeaderSet.add(req.carrier.field_name.trim().toLowerCase());
    }
  }
  const userHeaders: string[] = [];
  const profileGateHeaders: string[] = [];
  for (const name of names) {
    const trimmed = name.trim();
    if (!trimmed) continue;
    if (profileHeaderSet.has(trimmed.toLowerCase())) {
      profileGateHeaders.push(trimmed);
    } else {
      userHeaders.push(trimmed);
    }
  }
  return { userHeaders, profileGateHeaders };
}

export function renderCustomHeadersBadge(site: Site, t: TranslateFn) {
  const { userHeaders, profileGateHeaders } = partitionSiteCustomHeaders(site);
  if (userHeaders.length > 0) {
    const tooltip =
      profileGateHeaders.length > 0
        ? `${t('sites.custom_headers_tooltip', { headers: userHeaders.join(', ') })} · ${t('sites.profile_gate_headers_tooltip', { headers: profileGateHeaders.join(', ') })}`
        : t('sites.custom_headers_tooltip', { headers: userHeaders.join(', ') });
    return (
      <TooltipLabel content={tooltip} touchBehavior="tap">
        <span
          tabIndex={0}
          className="rounded-sm font-mono text-2xs tabular-nums text-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
          data-testid={`site-headers-${site.id}`}
        >
          +{userHeaders.length}{' '}
          {userHeaders.length === 1 ? t('sites.header_one') : t('sites.header_many')}
        </span>
      </TooltipLabel>
    );
  }
  if (profileGateHeaders.length > 0) {
    return (
      <TooltipLabel
        content={t('sites.profile_gate_headers_tooltip', {
          headers: profileGateHeaders.join(', '),
        })}
        touchBehavior="tap"
      >
        <span
          tabIndex={0}
          className="rounded-sm font-mono text-2xs text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
          data-testid={`site-profile-gate-${site.id}`}
        >
          {t('sites.profile_gate_badge')}
        </span>
      </TooltipLabel>
    );
  }
  return null;
}

export function renderTLSBadge(site: Site, t: TranslateFn, options?: { detail?: boolean }) {
  const detail = Boolean(options?.detail);
  switch (site.tls_mode) {
    case 'http':
      return (
        <span
          className="font-mono text-xs text-muted-foreground"
          data-testid={`site-tls-${site.id}`}
        >
          {detail ? t('ws.tls_plaintext_http') : t('sites.tls_http')}
        </span>
      );
    case 'ws':
      return (
        <span
          className="font-mono text-xs text-muted-foreground"
          data-testid={`site-tls-${site.id}`}
        >
          {detail ? t('ws.tls_plaintext_ws') : t('sites.tls_ws')}
        </span>
      );
    case 'dubbo':
      return (
        <span
          className="font-mono text-xs text-muted-foreground"
          data-testid={`site-tls-${site.id}`}
        >
          {detail ? t('ws.tls_plaintext_dubbo') : t('sites.tls_dubbo')}
        </span>
      );
    case 'https_insecure':
      return (
        <span className="font-mono text-xs text-status-warn" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_insecure')}
        </span>
      );
    case 'wss_insecure':
      return (
        <span className="font-mono text-xs text-status-warn" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_wss_insecure')}
        </span>
      );
    case 'https_custom_ca':
      return (
        <span className="font-mono text-xs text-status-ok" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_custom_ca')}
        </span>
      );
    case 'wss_custom_ca':
      return (
        <span className="font-mono text-xs text-status-ok" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_wss_custom_ca')}
        </span>
      );
    case 'https_strict':
      return (
        <span className="font-mono text-xs text-status-ok" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_strict')}
        </span>
      );
    case 'wss_strict':
      return (
        <span className="font-mono text-xs text-status-ok" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_wss_strict')}
        </span>
      );
    default:
      return (
        <span
          className="font-mono text-xs text-muted-foreground"
          data-testid={`site-tls-${site.id}`}
        >
          {t('sites.tls_none')}
        </span>
      );
  }
}

export function renderProxyBadge(site: Site, t: TranslateFn, allSites: readonly Site[] = []) {
  const proxySiteId = site.proxy_site_id?.trim();
  if (proxySiteId) {
    const chain = computeSiteProxyChain(proxySiteId, allSites, { currentSiteId: site.id });
    const firstHopName = chain.hops[0]?.name || proxySiteId;
    const depth = site.proxy_chain_depth || chain.depth || 1;
    const chainTooltip =
      chain.hops.length > 0 ? chain.hops.map((h) => h.name).join(' → ') : proxySiteId;
    return (
      <TooltipLabel content={chainTooltip} side="top" touchBehavior="tap">
        <span
          tabIndex={0}
          className="rounded-sm bg-primary/10 px-2 py-0 font-mono text-xs text-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
          data-testid={`site-proxy-${site.id}`}
        >
          {depth > 1
            ? t('site_proxy.badge_site_proxy_depth', { depth, name: firstHopName })
            : t('site_proxy.badge_site_proxy', { name: firstHopName })}
        </span>
      </TooltipLabel>
    );
  }
  const display = site.proxy_display?.trim();
  if (!display) return null;
  const scheme = display.split('://')[0]?.toUpperCase() || 'PROXY';
  const normalizedScheme = scheme.startsWith('SOCKS5') ? 'SOCKS5' : scheme;
  return (
    <TooltipLabel content={display} side="top" touchBehavior="tap">
      <span
        tabIndex={0}
        aria-label={t('sites.proxy_aria', { scheme: normalizedScheme, proxy: display })}
        className="rounded-sm font-mono text-xs text-sidebar-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
        data-testid={`site-proxy-${site.id}`}
      >
        {t('sites.proxy_badge', { scheme: normalizedScheme })}
      </span>
    </TooltipLabel>
  );
}

export function formatTransportLabel(transport: string | undefined, t: TranslateFn): string {
  switch (transport) {
    case 'websocket':
      return t('sites.transport_websocket');
    case 'grpc_stream':
      return t('sites.transport_grpc_stream');
    case 'http_duplex':
      return t('sites.transport_http_duplex');
    case 'dubbo_unary':
      return t('sites.transport_dubbo');
    default:
      return t('sites.transport_unary_http');
  }
}

export function renderCapabilityBadges(site: Site, t: TranslateFn) {
  const cap = site.capabilities;
  if (!cap) return null;
  const resident = cap.capabilities.memory_resident;
  const cacheStore = cap.capabilities.local_cache_store;
  const reactive = Boolean(cap.runtime.reactive);
  const transport = isDubboEndpointUrl(site.endpoint)
    ? 'dubbo_unary'
    : site.active_transport || (isNativeWebSocketSite(site) ? 'websocket' : 'unary_http');

  return (
    <span className="inline-flex items-center gap-1" data-testid={`site-capabilities-${site.id}`}>
      <span
        className="rounded-sm bg-muted px-2 py-1 font-mono text-xs text-muted-foreground"
        data-testid={`site-cap-mode-${site.id}`}
      >
        {resident ? t('sites.cap_resident') : t('sites.cap_stateless')}
      </span>
      <span
        className={
          transport === 'unary_http'
            ? 'rounded-sm bg-muted px-2 py-1 font-mono text-xs text-muted-foreground'
            : 'rounded-sm bg-primary/15 px-2 py-1 font-mono text-xs font-medium text-primary'
        }
        data-testid={`site-cap-transport-${site.id}`}
      >
        {formatTransportLabel(transport, t)}
      </span>
      {cacheStore && cacheStore !== 'none' && (
        <span
          className="rounded-sm bg-muted px-2 py-1 font-mono text-xs text-muted-foreground"
          data-testid={`site-cap-cache-${site.id}`}
        >
          {t('sites.cap_cache', { store: cacheStore })}
        </span>
      )}
      {reactive && (
        <span
          className="rounded-sm bg-primary/15 px-2 py-1 font-mono text-xs font-medium text-primary"
          data-testid={`site-cap-reactive-${site.id}`}
        >
          {t('sites.cap_reactive')}
        </span>
      )}
    </span>
  );
}
