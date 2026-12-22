import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Alert, AlertDescription } from '@/components/ui/alert';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import type { TranslateFn } from '@/lib/i18n';
import type { PortScanResponse } from '@/types';
import { CATEGORY_LABEL_KEY, RiskLevelBadge } from './portScanUi';
import { PortScanEnhancedSections } from './PortScanEnhancedSections';

interface Props {
  response: PortScanResponse;
  t: TranslateFn;
  className?: string;
}

function resolveServiceLabel(service: string, t: TranslateFn): string {
  if (!service || service.trim().toLowerCase() === 'unknown') {
    return t('portscan.service_unknown');
  }
  return service;
}

function resolveCategoryLabel(category: string, t: TranslateFn): string {
  const key = CATEGORY_LABEL_KEY[category];
  if (key) return t(key);
  return category || t('portscan.cat_custom');
}

const MetricCard: React.FC<{ label: string; value: string }> = ({ label, value }) => (
  <div className="flex flex-col gap-1 rounded-md border border-border bg-muted/20 p-2">
    <span className="text-[11px] text-muted-foreground">{label}</span>
    <span className="min-w-0 break-all font-mono text-xs font-semibold tabular-nums text-foreground">
      {value}
    </span>
  </div>
);

export const PortScanResponseDetail: React.FC<Props> = ({ response, t, className }) => {
  const { summary } = response;
  const openPorts = response.open_ports ?? [];
  const findings = response.findings ?? [];

  return (
    <div className={cn('flex flex-col gap-2', className)} data-testid="portscan-response-detail">
      <div className="grid grid-cols-2 gap-2 @md:grid-cols-4">
        <MetricCard label={t('portscan.result_target')} value={response.ip} />
        <MetricCard
          label={t('portscan.summary_checked')}
          value={t('portscan.response_checked_ratio', {
            checked: summary.checked_count,
            total: summary.total_requested,
          })}
        />
        <MetricCard
          label={t('portscan.summary_duration')}
          value={t('portscan.response_duration_ms', { ms: response.duration_ms })}
        />
        <MetricCard label={t('portscan.summary_open')} value={String(summary.open_count)} />
      </div>

      {response.backend && (
        <div className="flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground">
          <span>{t('portscan.summary_backend')}:</span>
          <span className="font-mono text-foreground">{response.backend}</span>
        </div>
      )}

      {response.truncated && (
        <Alert className="rounded-md py-2">
          <HugeiconsIcon icon={Alert02Icon} size={15} strokeWidth={2} />
          <AlertDescription className="text-xs">
            {t('portscan.truncated_banner', {
              checked: summary.checked_count,
              total: summary.total_requested,
            })}
          </AlertDescription>
        </Alert>
      )}

      <div className="flex flex-col gap-1">
        <span className="text-xs font-semibold text-foreground">
          {t('portscan.open_ports_list')}
        </span>
        {openPorts.length === 0 ? (
          <span className="text-[11px] text-muted-foreground">{t('common.none')}</span>
        ) : (
          <span className="font-mono text-[11px] break-all text-foreground select-text">
            {openPorts.join(', ')}
          </span>
        )}
      </div>

      <div className="flex flex-col gap-1">
        <span className="text-xs font-semibold text-foreground">
          {`${t('portscan.findings_title')} (${findings.length})`}
        </span>
        {findings.length === 0 ? (
          <span className="text-[11px] text-muted-foreground">{t('common.none')}</span>
        ) : (
          <ScrollArea
            orientation="both"
            className="max-h-56 rounded-md border border-border"
            viewportClassName="pe-4 pb-4"
            viewportProps={{ 'data-testid': 'portscan-response-findings-scroll' }}
          >
            <Table containerClassName="overflow-visible">
              <TableHeader className="sticky top-0 z-10 bg-card">
                <TableRow>
                  <TableHead align="end" className="w-20">
                    {t('portscan.col_port')}
                  </TableHead>
                  <TableHead>{t('portscan.col_service')}</TableHead>
                  <TableHead>{t('portscan.col_category')}</TableHead>
                  <TableHead className="w-28">{t('portscan.col_risk')}</TableHead>
                  <TableHead className="w-32">{t('portscan.col_source')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {findings.map((finding) => (
                  <TableRow key={finding.port}>
                    <TableCell
                      align="end"
                      className="font-mono font-semibold tabular-nums text-foreground"
                    >
                      {finding.port}
                    </TableCell>
                    <TableCell className="font-medium text-foreground">
                      {resolveServiceLabel(finding.service, t)}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {resolveCategoryLabel(finding.category, t)}
                    </TableCell>
                    <TableCell>
                      <RiskLevelBadge level={finding.risk_level} t={t} />
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {finding.common_risk
                        ? t('portscan.source_common')
                        : t('portscan.source_custom')}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </ScrollArea>
        )}
      </div>

      <PortScanEnhancedSections result={response} t={t} />

      <details
        className="rounded-md border border-border bg-muted/20 p-2"
        data-testid="portscan-response-raw"
      >
        <summary className="cursor-pointer text-xs text-muted-foreground">
          {t('portscan.raw_json')}
        </summary>
        <ScrollArea
          as="pre"
          className="mt-2 max-h-56"
          viewportClassName="pr-4 font-mono text-[11px] whitespace-pre-wrap break-all text-foreground select-text"
          padContent={false}
        >
          {JSON.stringify(response, null, 2)}
        </ScrollArea>
      </details>
    </div>
  );
};
