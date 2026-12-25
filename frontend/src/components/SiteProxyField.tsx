import React, { useMemo } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowRight01Icon, Route01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ProxyUrlField } from '@/components/site-config/ProxyUrlField';
import { Badge } from '@/components/ui/badge';
import { Field, FieldDescription, FieldError, FieldLabel } from '@/components/ui/field';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { useI18n } from '@/lib/i18n';
import {
  computeSiteProxyChain,
  DEFAULT_MAX_HOP_DEPTH,
  filterSiteProxyCandidates,
  inferSiteHopTierLabel,
} from '@/lib/siteProxy';
import type { Site, SiteProxyMode } from '@/types';

interface SiteProxyFieldProps {
  inputId: string;
  currentSiteId?: string | null;
  allSites: readonly Site[];
  maxHopDepth?: number;
  proxyMode: SiteProxyMode;
  proxyUrl: string;
  proxySiteId: string;
  onChangeProxyMode: (mode: SiteProxyMode) => void;
  onChangeProxyUrl: (url: string) => void;
  onChangeProxySiteId: (siteId: string) => void;
  onManagePresets?: () => void;
}

export const SiteProxyField: React.FC<SiteProxyFieldProps> = ({
  inputId,
  currentSiteId = null,
  allSites,
  maxHopDepth = DEFAULT_MAX_HOP_DEPTH,
  proxyMode,
  proxyUrl,
  proxySiteId,
  onChangeProxyMode,
  onChangeProxyUrl,
  onChangeProxySiteId,
  onManagePresets,
}) => {
  const { t } = useI18n();

  const candidates = useMemo(
    () =>
      filterSiteProxyCandidates({
        currentSiteId,
        allSites,
        maxHopDepth,
      }),
    [currentSiteId, allSites, maxHopDepth]
  );

  const selectedSiteOption = useMemo(
    () => (proxySiteId ? allSites.find((s) => s.id === proxySiteId) || null : null),
    [allSites, proxySiteId]
  );

  const chain = useMemo(
    () =>
      proxyMode === 'site_proxy'
        ? computeSiteProxyChain(proxySiteId, allSites, { currentSiteId, maxHopDepth })
        : { hops: [], depth: 0, hasCycle: false, exceedsDepth: false },
    [proxyMode, proxySiteId, allSites, currentSiteId, maxHopDepth]
  );

  const selectOptions = useMemo(() => {
    if (
      selectedSiteOption &&
      !candidates.eligible.some((item) => item.id === selectedSiteOption.id)
    ) {
      return [selectedSiteOption, ...candidates.eligible];
    }
    return candidates.eligible;
  }, [candidates.eligible, selectedSiteOption]);

  const handleModeSwitch = (nextRaw: string) => {
    const next = nextRaw as SiteProxyMode;
    onChangeProxyMode(next);
    if (next === 'direct') {
      onChangeProxyUrl('');
      onChangeProxySiteId('');
    } else if (next === 'external_proxy') {
      onChangeProxySiteId('');
    } else if (next === 'site_proxy') {
      onChangeProxyUrl('');
    }
  };

  const handleUrlInputChange = (nextUrl: string) => {
    onChangeProxyUrl(nextUrl);
    if (nextUrl.trim()) {
      if (proxyMode !== 'external_proxy') {
        onChangeProxyMode('external_proxy');
      }
      if (proxySiteId) {
        onChangeProxySiteId('');
      }
    } else if (proxyMode === 'external_proxy') {
      onChangeProxyMode('direct');
    }
  };

  return (
    <div className="flex flex-col gap-3" data-testid="site-proxy-field">
      <Field>
        <FieldLabel>{t('site_proxy.mode_label')}</FieldLabel>
        <SegmentedControl
          size="xs"
          value={proxyMode}
          onValueChange={handleModeSwitch}
          aria-label={t('site_proxy.mode_label')}
          data-testid="site-proxy-mode-control"
        >
          <SegmentedControlItem value="direct" data-testid="site-proxy-mode-direct">
            {t('site_proxy.mode_direct')}
          </SegmentedControlItem>
          <SegmentedControlItem value="external_proxy" data-testid="site-proxy-mode-external_proxy">
            {t('site_proxy.mode_external')}
          </SegmentedControlItem>
          <SegmentedControlItem value="site_proxy" data-testid="site-proxy-mode-site_proxy">
            {t('site_proxy.mode_site')}
          </SegmentedControlItem>
        </SegmentedControl>
        {proxyMode === 'direct' && (
          <FieldDescription>{t('site_proxy.direct_desc')}</FieldDescription>
        )}
      </Field>

      {proxyMode !== 'site_proxy' ? (
        <div
          className={cn(
            'flex flex-col gap-2 rounded-xl border p-3 transition-opacity',
            proxyMode === 'direct'
              ? 'border-border/60 bg-muted/15 opacity-75 hover:opacity-100 focus-within:opacity-100'
              : 'border-border bg-card'
          )}
          data-testid="site-proxy-external-panel"
        >
          {proxyMode === 'direct' && (
            <p
              className="text-caption text-muted-foreground"
              data-testid="site-proxy-direct-inactive-hint"
            >
              {t('sites.proxy_direct_inactive_hint')}
            </p>
          )}
          <ProxyUrlField
            inputId={inputId}
            value={proxyUrl}
            onChange={handleUrlInputChange}
            onManagePresets={onManagePresets}
          />
        </div>
      ) : (
        <div
          className="flex flex-col gap-3 rounded-xl border border-border bg-muted/20 p-4"
          data-testid="site-proxy-selector-panel"
        >
          <Field>
            <FieldLabel htmlFor={`${inputId}-site-select`}>
              {t('site_proxy.select_label')}
            </FieldLabel>
            <NativeSelect
              id={`${inputId}-site-select`}
              size="sm"
              className="w-full"
              data-testid="site-proxy-site-select"
              value={proxySiteId}
              onChange={(e) => onChangeProxySiteId(e.target.value)}
            >
              <NativeSelectOption value="">{t('site_proxy.select_placeholder')}</NativeSelectOption>
              {selectOptions.map((item) => (
                <NativeSelectOption key={item.id} value={item.id}>
                  {item.name} ({inferSiteHopTierLabel(item)})
                </NativeSelectOption>
              ))}
            </NativeSelect>
            {candidates.eligible.length === 0 && (
              <FieldDescription data-testid="site-proxy-no-candidates">
                {t('site_proxy.no_candidates')}
              </FieldDescription>
            )}
            {chain.hasCycle && (
              <FieldError data-testid="site-proxy-cycle-error">
                {t('site_proxy.chain_cycle_error')}
              </FieldError>
            )}
            {!chain.hasCycle && chain.exceedsDepth && (
              <FieldError data-testid="site-proxy-depth-error">
                {t('site_proxy.chain_depth_error', { max: maxHopDepth })}
              </FieldError>
            )}
          </Field>

          {chain.hops.length > 0 && (
            <div className="flex flex-col gap-2" data-testid="site-proxy-chain-preview">
              <div className="flex flex-wrap items-center justify-between gap-2 text-caption text-muted-foreground">
                <span className="inline-flex items-center gap-1 font-medium text-foreground">
                  <HugeiconsIcon
                    icon={Route01Icon}
                    strokeWidth={2}
                    className="size-4 text-primary"
                  />
                  <span>{t('site_proxy.chain_label')}</span>
                </span>
                <Badge variant="secondary" data-testid="site-proxy-chain-depth">
                  <span>
                    {chain.depth === 1
                      ? t('site_proxy.chain_hops_one')
                      : t('site_proxy.chain_hops_many', { count: chain.depth })}
                  </span>
                </Badge>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                {chain.hops.map((hop, idx) => (
                  <React.Fragment key={hop.id}>
                    {idx > 0 && (
                      <HugeiconsIcon
                        icon={ArrowRight01Icon}
                        strokeWidth={2}
                        className="size-3 text-muted-foreground"
                      />
                    )}
                    <Badge variant="outline" data-testid={`site-proxy-chain-hop-${hop.id}`}>
                      <span className="max-w-44 truncate">
                        {hop.name} · {inferSiteHopTierLabel(hop)}
                      </span>
                    </Badge>
                  </React.Fragment>
                ))}
              </div>
            </div>
          )}
        </div>
      )}
    </div>
  );
};
