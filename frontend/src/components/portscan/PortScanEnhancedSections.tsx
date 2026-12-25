import React from 'react';

import { ScrollArea } from '@/components/ui/scroll-area';
import type { TranslateFn } from '@/lib/i18n';
import { isEnhancedScanResponse } from '@/lib/portScanHistory';
import type { PortScanResponse } from '@/types';

interface Props {
  result: PortScanResponse;
  t: TranslateFn;
  className?: string;
}

const MetaRow: React.FC<{ label: string; value: string }> = ({ label, value }) => (
  <div className="flex items-start justify-between gap-3 border-b border-border/50 py-1 text-caption last:border-b-0">
    <span className="shrink-0 text-muted-foreground">{label}</span>
    <span className="min-w-0 break-all text-right font-mono text-foreground select-text">
      {value}
    </span>
  </div>
);

const PlainTextBlock: React.FC<{ label: string; value: string }> = ({ label, value }) => (
  <div className="flex flex-col gap-1">
    <span className="text-caption text-muted-foreground">{label}</span>
    <ScrollArea
      as="pre"
      className="max-h-32 rounded-sm border border-border bg-muted/40"
      viewportClassName="p-2 pr-4 font-mono text-caption whitespace-pre-wrap break-all text-foreground select-text"
      padContent={false}
    >
      {value}
    </ScrollArea>
  </div>
);

function formatPresent(value: string | number | undefined, empty: string): string {
  if (value === undefined || value === '') return empty;
  return String(value);
}

export const PortScanEnhancedSections: React.FC<Props> = ({ result, t, className }) => {
  if (!isEnhancedScanResponse(result)) return null;

  const banners = result.banners ?? [];
  const fingerprints = result.fingerprints ?? [];
  const udpProbes = result.udp_probes ?? [];
  const respondedPorts = result.responded_udp_ports ?? [];
  const showBanners = result.banners !== undefined || (result.summary.banner_count ?? 0) > 0;
  const showFingerprints =
    result.fingerprints !== undefined || (result.summary.fingerprint_count ?? 0) > 0;
  const showUDP = result.udp_probes !== undefined || (result.summary.udp_probe_count ?? 0) > 0;
  const hasAnySection = showBanners || showFingerprints || showUDP;

  return (
    <div
      data-testid="portscan-enhanced-sections"
      className={`flex shrink-0 flex-col gap-2 rounded-2xl border border-border bg-card p-3 ${className ?? ''}`}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-xs font-semibold text-foreground">{t('portscan.enh_title')}</span>
        <div className="flex flex-wrap items-center gap-2 font-mono text-caption tabular-nums text-muted-foreground">
          <span>{`${t('portscan.enh_banners')}: ${banners.length}`}</span>
          <span>{`${t('portscan.enh_fingerprints')}: ${fingerprints.length}`}</span>
          <span>{`${t('portscan.enh_udp')}: ${udpProbes.length}`}</span>
        </div>
      </div>

      {!hasAnySection ? (
        <span className="text-caption text-muted-foreground">{t('portscan.enh_empty')}</span>
      ) : (
        <ScrollArea
          orientation="both"
          className="max-h-48 rounded-md border border-border bg-muted/20"
          viewportClassName="flex flex-col gap-3 p-3 pr-4 pb-4"
          padContent={false}
          viewportProps={{ 'data-testid': 'portscan-enhanced-scroll' }}
        >
          {showBanners && (
            <section className="flex flex-col gap-2" data-testid="portscan-enhanced-banners">
              <div className="text-caption font-semibold text-foreground">
                {`${t('portscan.enh_banners')} (${banners.length})`}
              </div>
              {banners.length === 0 ? (
                <span className="text-caption text-muted-foreground">{t('common.none')}</span>
              ) : (
                banners.map((item) => (
                  <div
                    key={`banner-${item.port}`}
                    className="flex flex-col gap-2 rounded-md border border-border bg-background/50 p-2"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-caption text-foreground">
                      <span className="font-semibold">
                        {`${t('portscan.enh_port')} ${item.port}`}
                      </span>
                      <span className="text-muted-foreground">
                        {`${t('portscan.enh_duration')} ${item.duration_ms} ms`}
                      </span>
                    </div>
                    <div className="flex flex-col">
                      <MetaRow
                        label={t('portscan.enh_bytes_read')}
                        value={String(item.bytes_read)}
                      />
                      {item.error_code && (
                        <MetaRow label={t('portscan.enh_error_code')} value={item.error_code} />
                      )}
                      {item.error_message && (
                        <MetaRow
                          label={t('portscan.enh_error_message')}
                          value={item.error_message}
                        />
                      )}
                    </div>
                    <PlainTextBlock label={t('portscan.enh_banner')} value={item.banner} />
                    {item.raw_hex && (
                      <PlainTextBlock label={t('portscan.enh_raw_hex')} value={item.raw_hex} />
                    )}
                  </div>
                ))
              )}
            </section>
          )}

          {showFingerprints && (
            <section className="flex flex-col gap-2" data-testid="portscan-enhanced-fingerprints">
              <div className="text-caption font-semibold text-foreground">
                {`${t('portscan.enh_fingerprints')} (${fingerprints.length})`}
              </div>
              {fingerprints.length === 0 ? (
                <span className="text-caption text-muted-foreground">{t('common.none')}</span>
              ) : (
                fingerprints.map((item) => (
                  <div
                    key={`fp-${item.port}-${item.service}`}
                    className="flex flex-col gap-2 rounded-md border border-border bg-background/50 p-2"
                  >
                    <div className="font-mono text-caption font-semibold text-foreground">
                      {`${t('portscan.enh_port')} ${item.port}`}
                    </div>
                    <div className="flex flex-col">
                      <MetaRow label={t('portscan.enh_service')} value={item.service} />
                      {item.product && (
                        <MetaRow label={t('portscan.enh_product')} value={item.product} />
                      )}
                      {item.version && (
                        <MetaRow label={t('portscan.enh_version')} value={item.version} />
                      )}
                      <MetaRow label={t('portscan.enh_confidence')} value={item.confidence} />
                    </div>
                    {item.evidence && item.evidence.length > 0 && (
                      <PlainTextBlock
                        label={t('portscan.enh_evidence')}
                        value={item.evidence.join('\n')}
                      />
                    )}
                  </div>
                ))
              )}
            </section>
          )}

          {showUDP && (
            <section className="flex flex-col gap-2" data-testid="portscan-enhanced-udp">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-caption font-semibold text-foreground">
                  {`${t('portscan.enh_udp')} (${udpProbes.length})`}
                </span>
                {respondedPorts.length > 0 && (
                  <span className="font-mono text-caption text-muted-foreground">
                    {`${t('portscan.enh_responded_udp')}: ${respondedPorts.join(', ')}`}
                  </span>
                )}
              </div>
              {udpProbes.length === 0 ? (
                <span className="text-caption text-muted-foreground">{t('common.none')}</span>
              ) : (
                udpProbes.map((item) => (
                  <div
                    key={`udp-${item.host ?? ''}-${item.port}`}
                    className="flex flex-col gap-2 rounded-md border border-border bg-background/50 p-2"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-caption text-foreground">
                      <span className="font-semibold">
                        {`${t('portscan.enh_port')} ${item.port}`}
                      </span>
                      <span className="text-muted-foreground">{item.status}</span>
                    </div>
                    <div className="flex flex-col">
                      {item.host && <MetaRow label={t('portscan.enh_host')} value={item.host} />}
                      {item.service && (
                        <MetaRow label={t('portscan.enh_service')} value={item.service} />
                      )}
                      {item.source && (
                        <MetaRow label={t('portscan.enh_source')} value={item.source} />
                      )}
                      <MetaRow
                        label={t('portscan.enh_sent_bytes')}
                        value={String(item.sent_bytes)}
                      />
                      {item.sent_hex && (
                        <MetaRow label={t('portscan.enh_sent_hex')} value={item.sent_hex} />
                      )}
                      <MetaRow
                        label={t('portscan.enh_response_bytes')}
                        value={String(item.response_bytes)}
                      />
                      <MetaRow
                        label={t('portscan.enh_duration')}
                        value={`${item.duration_ms} ms`}
                      />
                      {item.error_code && (
                        <MetaRow label={t('portscan.enh_error_code')} value={item.error_code} />
                      )}
                      {item.error_message && (
                        <MetaRow
                          label={t('portscan.enh_error_message')}
                          value={formatPresent(item.error_message, '')}
                        />
                      )}
                    </div>
                    {item.response_hex && (
                      <PlainTextBlock
                        label={t('portscan.enh_response_hex')}
                        value={item.response_hex}
                      />
                    )}
                    {item.response_base64 && (
                      <PlainTextBlock
                        label={t('portscan.enh_response_base64')}
                        value={item.response_base64}
                      />
                    )}
                    {item.response_text && (
                      <PlainTextBlock
                        label={t('portscan.enh_response_text')}
                        value={item.response_text}
                      />
                    )}
                  </div>
                ))
              )}
            </section>
          )}
        </ScrollArea>
      )}
    </div>
  );
};
