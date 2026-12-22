import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Radar01Icon, RefreshIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState, type EmptyAction, type EmptyStateProps } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { ReconForm, type ReconFormSubmitPayload } from '@/components/plugins/ReconForm';
import { ReconResultCard, type ReconResultState } from '@/components/plugins/ReconResultCard';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { useI18n } from '@/lib/i18n';
import type { Site } from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  onOpenSettings?: () => void;
  onBackToDiagnostics?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
}

function buildEmptyActions(
  first: EmptyAction | false | undefined,
  second?: EmptyAction | false
): EmptyStateProps['actions'] {
  if (first && second) return [first, second];
  if (first) return [first];
  if (second) return [second];
  return undefined;
}

async function executeReconRequest(
  siteId: string,
  payload: ReconFormSubmitPayload,
  signal: AbortSignal
): Promise<ReconResultState> {
  switch (payload.action) {
    case 'dns_bulk':
      return {
        action: 'dns_bulk',
        response: await api.reconDNSBulk(siteId, payload.request, signal),
      };
    case 'dns_query':
      return {
        action: 'dns_query',
        response: await api.reconDNSQuery(siteId, payload.request, signal),
      };
    case 'tcp_probe':
      return {
        action: 'tcp_probe',
        response: await api.reconTCPProbe(siteId, payload.request, signal),
      };
    case 'icmp_probe':
      return {
        action: 'icmp_probe',
        response: await api.reconICMPProbe(siteId, payload.request, signal),
      };
    case 'udp_probe':
      return {
        action: 'udp_probe',
        response: await api.reconUDPProbe(siteId, payload.request, signal),
      };
    case 'smb_probe':
      return {
        action: 'smb_probe',
        response: await api.reconSMBProbe(siteId, payload.request, signal),
      };
    case 'netbios_probe':
      return {
        action: 'netbios_probe',
        response: await api.reconNetBIOSProbe(siteId, payload.request, signal),
      };
    case 'oxid_probe':
      return {
        action: 'oxid_probe',
        response: await api.reconOXIDProbe(siteId, payload.request, signal),
      };
    case 'ms17_probe':
      return {
        action: 'ms17_probe',
        response: await api.reconMS17Probe(siteId, payload.request, signal),
      };
  }
}

export const ReconView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  onOpenSettings,
  onBackToDiagnostics,
  onReconnect,
  reconnecting = false,
}) => {
  const { t, locale } = useI18n();
  const [executing, setExecuting] = useState(false);
  const [result, setResult] = useState<ReconResultState | null>(null);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);
  const abortRef = useRef<AbortController | null>(null);
  const error = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  async function handleExecute(payload: ReconFormSubmitPayload) {
    if (offlineCachedMode) return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setExecuting(true);
    setErrorRaw(null);
    try {
      const next = await executeReconRequest(site.id, payload, controller.signal);
      if (!controller.signal.aborted) setResult(next);
    } catch (err) {
      if (!(err instanceof DOMException && err.name === 'AbortError')) {
        setErrorRaw(err);
      }
    } finally {
      if (abortRef.current === controller) abortRef.current = null;
      setExecuting(false);
    }
  }

  if (site.archived_at && !offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        picture={<DiagnosticsWireframe accent={false} locked />}
        title={t('empty.locked_archived', { tool: t('nav.recon') })}
        description={t('empty.locked_archived_desc')}
        actions={buildEmptyActions(
          onOpenSettings && {
            label: t('empty.open_site_settings'),
            onClick: onOpenSettings,
            variant: 'primary',
          },
          onBackToDiagnostics && {
            label: t('empty.back_to_diagnostics'),
            onClick: onBackToDiagnostics,
            variant: 'ghost',
          }
        )}
      />
    );
  }

  if (offlineCachedMode) {
    return (
      <EmptyState
        size="page"
        data-testid="recon-cached-empty"
        icon={{ name: 'offline', tone: 'accent' }}
        title={t('recon.cached_empty_title')}
        description={t('recon.cached_empty_desc')}
        actions={
          onReconnect
            ? [
                {
                  label: t('ws.reconnect'),
                  onClick: onReconnect,
                  variant: 'secondary',
                  icon: RefreshIcon,
                  busy: reconnecting,
                },
              ]
            : undefined
        }
      />
    );
  }

  return (
    <div className={cn('flex min-w-0 flex-col gap-4')} data-testid="recon-view">
      <ToolPageHeader icon={Radar01Icon} title={t('recon.title')} subtitle={t('recon.subtitle')} />
      <div className="rounded-xl border border-border bg-card p-4">
        <ReconForm disabled={false} executing={executing} onExecute={handleExecute} />
      </div>
      {error && <ErrorFeedbackPanel error={error} compact />}
      {result && <ReconResultCard state={result} />}
    </div>
  );
};
