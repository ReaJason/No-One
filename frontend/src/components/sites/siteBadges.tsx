import type { TranslateFn } from '@/lib/i18n';
import { TooltipLabel } from '@/components/ui/tooltip';
import type { Site } from '@/types';

export function renderStatusBadge(site: Site, t: TranslateFn) {
  switch (site.status) {
    case 'connected':
      return (
        <span
          className="inline-flex items-center gap-1.5 text-xs font-medium text-status-ok"
          data-testid={`site-status-${site.id}`}
        >
          <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-status-ok" />
          {t('sites.status_connected')}
        </span>
      );
    case 'offline':
      return (
        <span
          className="inline-flex items-center gap-1.5 text-xs font-medium text-destructive"
          data-testid={`site-status-${site.id}`}
        >
          <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-destructive" />
          {t('sites.status_offline')}
        </span>
      );
    case 'archived':
      return (
        <span
          className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"
          data-testid={`site-status-${site.id}`}
        >
          <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-muted-foreground/40" />
          {t('sites.status_archived')}
        </span>
      );
    case 'credential_unbound':
      return (
        <span
          className="inline-flex items-center gap-1.5 text-xs font-medium text-status-warn"
          data-testid={`site-status-${site.id}`}
        >
          <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-status-warn" />
          {t('sites.status_rebind')}
        </span>
      );
    default:
      return (
        <span
          className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"
          data-testid={`site-status-${site.id}`}
        >
          <span aria-hidden="true" className="size-1.5 shrink-0 rounded-full bg-primary" />
          {t('sites.status_pending')}
        </span>
      );
  }
}

export function renderTLSBadge(site: Site, t: TranslateFn) {
  switch (site.tls_mode) {
    case 'http':
      return (
        <span className="font-mono text-xs text-muted-foreground" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_http')}
        </span>
      );
    case 'https_insecure':
      return (
        <span className="font-mono text-xs text-status-warn" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_insecure')}
        </span>
      );
    case 'https_custom_ca':
      return (
        <span className="font-mono text-xs text-status-ok" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_custom_ca')}
        </span>
      );
    case 'https_strict':
      return (
        <span className="font-mono text-xs text-status-ok" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_strict')}
        </span>
      );
    default:
      return (
        <span className="font-mono text-xs text-muted-foreground" data-testid={`site-tls-${site.id}`}>
          {t('sites.tls_none')}
        </span>
      );
  }
}

export function renderProxyBadge(site: Site, t: TranslateFn) {
  const display = site.proxy_display?.trim();
  if (!display) return null;
  const scheme = display.split('://')[0]?.toUpperCase() || 'PROXY';
  const normalizedScheme = scheme.startsWith('SOCKS5') ? 'SOCKS5' : scheme;
  return (
    <TooltipLabel content={display} side="top" touchBehavior="tap">
      <span
        tabIndex={0}
        className="rounded-xs font-mono text-xs text-sidebar-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
        data-testid={`site-proxy-${site.id}`}
      >
        {t('sites.proxy_badge', { scheme: normalizedScheme })}
      </span>
    </TooltipLabel>
  );
}
