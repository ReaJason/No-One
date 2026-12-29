import { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  Cancel01Icon,
  Copy01Icon,
  Database01Icon,
  Link01Icon,
  RefreshIcon,
  Tick02Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Separator } from '@/components/ui/separator';
import { Spinner } from '@/components/ui/spinner';
import { TooltipLabel } from '@/components/ui/tooltip';
import { pushToast } from '@/components/ui/toast';
import {
  formatTransportLabel,
  isPlaintextTransportSite,
  renderStatusBadge,
  renderTLSBadge,
} from '@/components/sites/siteBadges';
import { copyText } from '@/lib/clipboard';
import type { TranslateFn } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { canShareSite, copySiteShareLinks } from '@/lib/site/siteShare';
import { formatTLSFingerprintLabel } from '@/lib/tlsFingerprint';
import {
  effectiveTrafficProtocol,
  isNativeWebSocketSite,
  shortContractHash,
} from '@/lib/traffic/trafficProfile';
import type { Site } from '@/types';

interface Props {
  site: Site;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  gateState: 'none' | 'probing' | 'connected' | 'failed' | 'cached';
  cachedMode: boolean;
  gateActive: boolean;
  liveRttMs: number | null;
  refreshing: boolean;
  reconnecting: boolean;
  transportChanging: boolean;
  siteHasDrift: boolean;
  inspectorError: string;
  shortcutLabel: string;
  ariaKeyShortcut: string;
  onDismissInspectorError: () => void;
  onRefreshStatus: () => void;
  onReconnect: () => void;
  onEnterCachedMode: () => void;
  onOpenSettings: () => void;
  onUpgradeTransport: () => void;
  onDowngradeTransport: () => void;
  t: TranslateFn;
}

export function ConnectionInspectorPopover({
  site,
  open,
  onOpenChange,
  gateState,
  cachedMode,
  gateActive,
  liveRttMs,
  refreshing,
  reconnecting,
  transportChanging,
  siteHasDrift,
  inspectorError,
  shortcutLabel,
  ariaKeyShortcut,
  onDismissInspectorError,
  onRefreshStatus,
  onReconnect,
  onEnterCachedMode,
  onOpenSettings,
  onUpgradeTransport,
  onDowngradeTransport,
  t,
}: Props) {
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const copyTimerRef = useRef<number | null>(null);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  const handleCopy = useCallback(
    async (key: string, label: string, value: string) => {
      const ok = await copyText(value);
      if (!ok) {
        pushToast(t('ws.copy_failed', { label }), 'error');
        return;
      }
      setCopiedKey(key);
      if (copyTimerRef.current !== null) {
        window.clearTimeout(copyTimerRef.current);
      }
      copyTimerRef.current = window.setTimeout(() => {
        setCopiedKey(null);
        copyTimerRef.current = null;
      }, 1500);
      pushToast(t('ws.copied_field', { label }), 'success');
    },
    [t]
  );

  const isProbing = gateState === 'probing';
  const activeTransport =
    site.active_transport || (isNativeWebSocketSite(site) ? 'websocket' : 'unary_http');
  const isStreamTransport = activeTransport !== 'unary_http';
  const activeTransportLabel = formatTransportLabel(activeTransport, t);
  const canSwitchStream =
    gateState === 'connected' &&
    site.status === 'connected' &&
    !site.archived_at &&
    !isNativeWebSocketSite(site) &&
    Boolean(site.capabilities?.capabilities.memory_resident) &&
    (site.candidate_transports?.length ?? 0) > 0;
  const candidateModeLabel = site.candidate_transports?.length
    ? site.candidate_transports.map((mode) => formatTransportLabel(mode, t)).join(' / ')
    : '';
  let upgradeButtonLabel = t('ws.upgrade_transport');
  if (transportChanging) {
    upgradeButtonLabel = t('ws.transport_changing');
  } else if (candidateModeLabel) {
    upgradeButtonLabel = t('ws.upgrade_transport_to', { mode: candidateModeLabel });
  }
  const downgradeButtonLabel = transportChanging
    ? t('ws.transport_changing')
    : t('ws.downgrade_transport');
  const isInsecureTls = site.tls_mode === 'https_insecure' || site.tls_mode === 'wss_insecure';
  const isPlaintextTls = isPlaintextTransportSite(site) || site.tls_mode === 'none';
  const cacheHintKey =
    site.runtime === 'dotnet'
      ? 'ws.cap_cache_hint_dotnet'
      : site.runtime === 'nodejs'
        ? 'ws.cap_cache_hint_nodejs'
        : site.runtime === 'java'
          ? 'ws.cap_cache_hint'
          : 'ws.cap_cache_hint_generic';
  const contractHash = site.traffic_profile_hash || site.traffic_profile?.hash || '';
  const activeDriftHash = site.traffic_profile_hash || '';
  const deployedDriftHash = site.deployed_traffic_hash || '';
  const cap = site.capabilities;
  const cacheStore = cap?.capabilities.local_cache_store;
  const showCacheStore = Boolean(cacheStore && cacheStore !== 'none');
  const reactive = Boolean(cap?.runtime.reactive);

  const togglePopoverFromBadge = () => {
    onOpenChange(!open);
  };

  let triggerStatusNode = renderStatusBadge(site, t);
  if (isProbing) {
    triggerStatusNode = (
      <span
        className="inline-flex items-center gap-2 text-xs font-medium text-muted-foreground"
        data-testid={`site-status-${site.id}`}
      >
        <Spinner className="size-3 text-primary" />
        {t('ws.connecting')}
      </span>
    );
  } else if (cachedMode) {
    triggerStatusNode = (
      <span
        className="inline-flex items-center gap-2 text-xs font-medium text-status-warn"
        data-testid="site-cached-badge"
      >
        <span aria-hidden="true" className="size-2 shrink-0 rounded-full bg-status-warn" />
        {t('ws.cached_badge')}
      </span>
    );
  }

  let headerActionButton: React.ReactNode;
  if (cachedMode) {
    headerActionButton = (
      <Button
        type="button"
        size="xs"
        variant="ghost"
        disabled={reconnecting}
        data-testid="site-refresh-status-btn"
        onClick={onReconnect}
      >
        {reconnecting ? (
          <Spinner data-icon="inline-start" />
        ) : (
          <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
        )}
        {reconnecting ? t('ws.reconnecting') : t('ws.reconnect')}
      </Button>
    );
  } else {
    const busy = refreshing || isProbing;
    headerActionButton = (
      <Button
        type="button"
        size="xs"
        variant="ghost"
        disabled={busy}
        data-testid="site-refresh-status-btn"
        onClick={onRefreshStatus}
      >
        {busy ? (
          <Spinner data-icon="inline-start" />
        ) : (
          <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
        )}
        {busy ? t('ws.conn_checking') : t('ws.conn_check')}
      </Button>
    );
  }

  const showEnterCachedFooter = !gateActive && !cachedMode;
  const canShare = canShareSite(site);
  const showFooter = showEnterCachedFooter || canShare;

  return (
    <div className="flex min-w-0 items-center gap-2">
      {siteHasDrift && (
        <Button
          type="button"
          size="xs"
          variant="ghost"
          aria-label={t('sites.profile_drift')}
          aria-haspopup="dialog"
          aria-expanded={open}
          className="bg-status-warn/15 text-status-warn hover:bg-status-warn/25 hover:text-status-warn"
          data-testid="site-header-drift-badge"
          onPointerDown={(e) => e.stopPropagation()}
          onClick={togglePopoverFromBadge}
        >
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} data-icon="inline-start" />
          <span className="hidden sm:inline">{t('sites.profile_drift')}</span>
        </Button>
      )}

      {isInsecureTls && (
        <Button
          type="button"
          size="xs"
          variant="ghost"
          aria-label={t('ws.tls_unverified_short')}
          aria-haspopup="dialog"
          aria-expanded={open}
          className="bg-status-warn/15 text-status-warn hover:bg-status-warn/25 hover:text-status-warn"
          data-testid="site-header-tls-warn-badge"
          onPointerDown={(e) => e.stopPropagation()}
          onClick={togglePopoverFromBadge}
        >
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} data-icon="inline-start" />
          <span className="hidden md:inline">{t('ws.tls_unverified_short')}</span>
        </Button>
      )}

      {isStreamTransport && (
        <Button
          type="button"
          size="xs"
          variant="ghost"
          aria-label={`${t('ws.field_transport')}: ${activeTransportLabel}`}
          aria-haspopup="dialog"
          aria-expanded={open}
          className="bg-primary/15 font-mono text-primary hover:bg-primary/25 hover:text-primary"
          data-testid="site-header-stream-badge"
          onPointerDown={(e) => e.stopPropagation()}
          onClick={togglePopoverFromBadge}
        >
          {activeTransportLabel}
        </Button>
      )}

      <Popover open={open} onOpenChange={onOpenChange}>
        <TooltipLabel
          content={
            <span className="inline-flex items-center gap-2">
              <span>{t('ws.conn_trigger_label')}</span>
              <kbd className="inline-flex items-center rounded-sm border border-border/80 bg-muted/60 px-1 font-mono text-xs leading-none text-muted-foreground">
                {shortcutLabel.startsWith('⌘') && shortcutLabel.length > 1 ? (
                  <>
                    <span>⌘</span>
                    <span aria-hidden="true" className="inline-block w-px" />
                    <span>{shortcutLabel.slice(1)}</span>
                  </>
                ) : (
                  shortcutLabel
                )}
              </kbd>
            </span>
          }
          side="bottom"
        >
          <PopoverTrigger
            render={
              <Button
                type="button"
                size="sm"
                variant="outline"
                aria-keyshortcuts={ariaKeyShortcut}
                data-testid="site-connection-trigger"
                className="gap-2 border-border/80 bg-background/80 px-2"
              />
            }
          >
            {triggerStatusNode}
            {liveRttMs !== null && gateState === 'connected' && !cachedMode && (
              <>
                <span aria-hidden="true" className="text-border">
                  ·
                </span>
                <span
                  className="font-mono text-xs tabular-nums text-muted-foreground"
                  data-testid="site-live-rtt"
                >
                  {liveRttMs} ms
                </span>
              </>
            )}
            <span className="sr-only"> — {t('ws.conn_trigger_label')}</span>
            <HugeiconsIcon
              icon={ArrowDown01Icon}
              strokeWidth={2}
              className={cn(
                'size-4 text-muted-foreground transition-transform duration-150',
                open && 'rotate-180'
              )}
            />
          </PopoverTrigger>
        </TooltipLabel>

        <PopoverContent
          align="end"
          side="bottom"
          sideOffset={6}
          data-testid="site-connection-popover"
          className="flex max-h-[min(80vh,560px)] w-[min(360px,calc(100vw-32px))] flex-col overflow-hidden p-0"
        >
          <div className="flex shrink-0 items-center justify-between gap-2 px-3 py-3">
            <div className="flex min-w-0 items-center gap-2">
              <span className="truncate font-heading text-xs font-semibold text-foreground">
                {t('ws.conn_inspector_title')}
              </span>
              {cachedMode && renderStatusBadge(site, t)}
            </div>
            {headerActionButton}
          </div>

          <Separator />

          <ScrollArea className="min-h-0 flex-1" variant="menu" padContent={false}>
            {inspectorError && (
              <>
                <div
                  className="flex items-start gap-2 bg-destructive/10 py-2 pr-4 pl-3 text-xs text-destructive"
                  role="alert"
                  data-testid="site-inspector-error"
                >
                  <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-4 shrink-0" />
                  <div className="flex min-w-0 flex-1 flex-col gap-1">
                    <span className="wrap-anywhere">{inspectorError}</span>
                    <div>
                      <Button
                        type="button"
                        size="xs"
                        variant="link"
                        className="h-auto px-0 text-destructive"
                        onClick={() => {
                          onOpenChange(false);
                          onOpenSettings();
                        }}
                      >
                        {t('ws.connection_settings')}
                      </Button>
                    </div>
                  </div>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={t('ws.dismiss_error')}
                    onClick={onDismissInspectorError}
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
                  </Button>
                </div>
                <Separator />
              </>
            )}

            <div className="flex flex-col gap-3 py-3 pr-4 pl-3 text-xs">
              <div className="text-xs font-medium text-foreground">{t('ws.section_target')}</div>

              <PropertyList className="grid-cols-2 gap-x-4">
                <PropertyItem label={t('ws.target_runtime')} valueClassName="font-mono">
                  <span data-testid="site-target-runtime">
                    {getRuntimeMeta(site.runtime, t).label}
                  </span>
                </PropertyItem>

                <PropertyItem label={t('ws.field_tls')}>
                  {renderTLSBadge(site, t, { detail: true })}
                </PropertyItem>

                <PropertyItem label={t('ws.target_tls_fp')} wide valueClassName="font-mono">
                  <span
                    data-testid="site-target-tls-fp"
                    className={cn(isPlaintextTls && 'font-sans text-muted-foreground')}
                  >
                    {isPlaintextTls
                      ? t('ws.tls_fp_disabled_plaintext')
                      : formatTLSFingerprintLabel(
                          site.effective_tls_fingerprint || site.tls_fingerprint,
                          site.effective_tls_ja3_hash
                        )}
                  </span>
                </PropertyItem>

                <PropertyItem label={t('ws.target_endpoint')} wide stacked>
                  <div className="flex items-start gap-1">
                    <span
                      className="min-w-0 flex-1 font-mono break-all select-text"
                      data-testid="site-target-endpoint"
                    >
                      {site.endpoint || t('common.not_configured')}
                    </span>
                    {site.endpoint && (
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        className="shrink-0"
                        aria-label={t('ws.copy_field', { label: t('ws.target_endpoint') })}
                        data-testid="copy-target-endpoint-btn"
                        onClick={() =>
                          void handleCopy('endpoint', t('ws.target_endpoint'), site.endpoint)
                        }
                      >
                        <HugeiconsIcon
                          icon={copiedKey === 'endpoint' ? Tick02Icon : Copy01Icon}
                          strokeWidth={2}
                          className={cn(copiedKey === 'endpoint' && 'text-status-ok')}
                        />
                      </Button>
                    )}
                  </div>
                </PropertyItem>

                {site.proxy_display && (
                  <PropertyItem label={t('ws.target_proxy')} wide stacked>
                    <div className="flex items-start gap-1">
                      <span
                        className="min-w-0 flex-1 font-mono break-all select-text"
                        data-testid="site-target-proxy"
                      >
                        {site.proxy_display}
                      </span>
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        className="shrink-0"
                        aria-label={t('ws.copy_field', { label: t('ws.target_proxy') })}
                        data-testid="copy-target-proxy-btn"
                        onClick={() =>
                          void handleCopy('proxy', t('ws.target_proxy'), site.proxy_display || '')
                        }
                      >
                        <HugeiconsIcon
                          icon={copiedKey === 'proxy' ? Tick02Icon : Copy01Icon}
                          strokeWidth={2}
                          className={cn(copiedKey === 'proxy' && 'text-status-ok')}
                        />
                      </Button>
                    </div>
                  </PropertyItem>
                )}

                {site.traffic_profile && (
                  <PropertyItem
                    label={t('ws.target_profile')}
                    wide
                    stacked
                    data-testid="site-target-traffic-profile"
                    valueClassName="flex flex-col gap-1"
                  >
                    <span className="font-medium select-text">{site.traffic_profile.name}</span>
                    <span className="font-mono text-muted-foreground select-text">
                      {effectiveTrafficProtocol(site.traffic_profile) === 'ws'
                        ? 'WS'
                        : site.traffic_profile.request.method}{' '}
                      · {site.traffic_profile.request.carrier.type} →{' '}
                      {site.traffic_profile.response.carrier.type}
                    </span>
                  </PropertyItem>
                )}

                {site.traffic_profile && contractHash && (
                  <PropertyItem
                    label={t('ws.target_hash')}
                    wide
                    valueClassName="flex items-center justify-between gap-2"
                  >
                    <span className="font-mono text-muted-foreground select-text">
                      {shortContractHash(contractHash)}
                    </span>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t('ws.copy_field', { label: t('ws.target_hash') })}
                      data-testid="copy-contract-hash-btn"
                      onClick={() => void handleCopy('hash', t('ws.target_hash'), contractHash)}
                    >
                      <HugeiconsIcon
                        icon={copiedKey === 'hash' ? Tick02Icon : Copy01Icon}
                        strokeWidth={2}
                        className={cn(copiedKey === 'hash' && 'text-status-ok')}
                      />
                    </Button>
                  </PropertyItem>
                )}
              </PropertyList>

              {siteHasDrift && (
                <div
                  className="-mx-3 flex flex-col gap-3 border-y border-status-warn/30 bg-status-warn/10 px-3 py-3 text-xs"
                  data-testid="site-target-drift-badge"
                >
                  <div className="font-medium text-status-warn">{t('sites.profile_drift')}</div>
                  <div className="text-foreground">{t('ws.drift_popover_hint')}</div>
                  <PropertyList>
                    <PropertyItem
                      label={t('ws.drift_active_hash')}
                      valueClassName="flex items-center justify-between gap-2 font-mono"
                    >
                      <span>{shortContractHash(activeDriftHash)}</span>
                      {activeDriftHash && (
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          aria-label={t('ws.copy_field', { label: t('ws.drift_active_hash') })}
                          onClick={() =>
                            void handleCopy(
                              'drift-active',
                              t('ws.drift_active_hash'),
                              activeDriftHash
                            )
                          }
                        >
                          <HugeiconsIcon
                            icon={copiedKey === 'drift-active' ? Tick02Icon : Copy01Icon}
                            strokeWidth={2}
                            className={cn(copiedKey === 'drift-active' && 'text-status-ok')}
                          />
                        </Button>
                      )}
                    </PropertyItem>
                    <PropertyItem
                      label={t('ws.drift_deployed_hash')}
                      valueClassName="flex items-center justify-between gap-2 font-mono"
                    >
                      <span>{shortContractHash(deployedDriftHash)}</span>
                      {deployedDriftHash && (
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          aria-label={t('ws.copy_field', { label: t('ws.drift_deployed_hash') })}
                          onClick={() =>
                            void handleCopy(
                              'drift-deployed',
                              t('ws.drift_deployed_hash'),
                              deployedDriftHash
                            )
                          }
                        >
                          <HugeiconsIcon
                            icon={copiedKey === 'drift-deployed' ? Tick02Icon : Copy01Icon}
                            strokeWidth={2}
                            className={cn(copiedKey === 'drift-deployed' && 'text-status-ok')}
                          />
                        </Button>
                      )}
                    </PropertyItem>
                  </PropertyList>
                  <div className="flex justify-end">
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => {
                        onOpenChange(false);
                        onOpenSettings();
                      }}
                    >
                      {t('ws.connection_settings')}
                    </Button>
                  </div>
                </div>
              )}
            </div>

            <Separator />

            <div className="flex flex-col gap-3 px-3 py-3 text-xs">
              <div className="text-xs font-medium text-foreground">{t('ws.section_transport')}</div>

              <PropertyList>
                <PropertyItem
                  label={t('ws.field_transport')}
                  valueClassName={cn(
                    'font-mono',
                    isStreamTransport ? 'font-medium text-primary' : 'text-foreground'
                  )}
                >
                  <span data-testid={`site-cap-transport-${site.id}`}>{activeTransportLabel}</span>
                </PropertyItem>
              </PropertyList>

              {canSwitchStream && (
                <div className="flex flex-col gap-1">
                  <div className="flex items-center justify-end">
                    {activeTransport === 'unary_http' ? (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="site-upgrade-transport-btn"
                        disabled={transportChanging}
                        onClick={onUpgradeTransport}
                      >
                        {transportChanging && <Spinner data-icon="inline-start" />}
                        {upgradeButtonLabel}
                      </Button>
                    ) : (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="site-downgrade-transport-btn"
                        disabled={transportChanging}
                        onClick={onDowngradeTransport}
                      >
                        {transportChanging && <Spinner data-icon="inline-start" />}
                        {downgradeButtonLabel}
                      </Button>
                    )}
                  </div>
                  <div className="text-xs text-muted-foreground">
                    {activeTransport === 'unary_http'
                      ? t('ws.upgrade_transport_hint')
                      : t('ws.downgrade_transport_hint')}
                  </div>
                </div>
              )}

              {cap && (
                <div data-testid={`site-capabilities-${site.id}`}>
                  <PropertyList>
                    <PropertyItem
                      label={
                        <span className="flex flex-col gap-1">
                          <span>{t('ws.field_runtime_mode')}</span>
                          <span className="text-2xs text-muted-foreground">
                            {cap.capabilities.memory_resident
                              ? t('ws.cap_resident_hint')
                              : t('ws.cap_stateless_hint')}
                          </span>
                        </span>
                      }
                      wide
                      valueClassName="text-end font-mono"
                    >
                      <span data-testid={`site-cap-mode-${site.id}`}>
                        {cap.capabilities.memory_resident
                          ? t('sites.cap_resident')
                          : t('sites.cap_stateless')}
                      </span>
                    </PropertyItem>

                    {showCacheStore && (
                      <PropertyItem
                        label={
                          <span className="flex flex-col gap-1">
                            <span>{t('ws.field_cache_store')}</span>
                            <span className="text-2xs text-muted-foreground">
                              {t(cacheHintKey)}
                            </span>
                          </span>
                        }
                        wide
                        valueClassName="text-end font-mono select-text"
                      >
                        <span data-testid={`site-cap-cache-${site.id}`}>{cacheStore}</span>
                      </PropertyItem>
                    )}

                    {reactive && (
                      <PropertyItem
                        label={
                          <span className="flex flex-col gap-1">
                            <span>{t('ws.field_reactive')}</span>
                            <span className="text-2xs text-muted-foreground">
                              {t('ws.cap_reactive_hint')}
                            </span>
                          </span>
                        }
                        wide
                        valueClassName="text-end font-mono font-medium text-primary"
                      >
                        <span data-testid={`site-cap-reactive-${site.id}`}>
                          {t('sites.cap_reactive')}
                        </span>
                      </PropertyItem>
                    )}
                  </PropertyList>
                </div>
              )}
            </div>
          </ScrollArea>

          {showFooter && (
            <>
              <Separator />
              <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 rounded-b-lg bg-muted/30 px-3 py-2">
                {showEnterCachedFooter ? (
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    data-testid="site-enter-cached-btn"
                    onClick={() => {
                      onOpenChange(false);
                      onEnterCachedMode();
                    }}
                  >
                    <HugeiconsIcon icon={Database01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('ws.switch_to_cached_short')}
                  </Button>
                ) : (
                  <span />
                )}
                {canShare && (
                  <Button
                    type="button"
                    size="xs"
                    variant="ghost"
                    data-testid="workspace-share-site-btn"
                    onClick={() => {
                      onOpenChange(false);
                      void copySiteShareLinks([site], t);
                    }}
                  >
                    <HugeiconsIcon icon={Link01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('share.copy_link')}
                  </Button>
                )}
              </div>
            </>
          )}
        </PopoverContent>
      </Popover>
    </div>
  );
}
