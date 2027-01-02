import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  ArrowUp01Icon,
  RefreshIcon,
  Shield01Icon,
  ShieldOffIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { classifyError, formatErrorMessage } from '@/api';
import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import { PrivilegeBadge } from '@/components/PrivilegeBadge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Spinner } from '@/components/ui/spinner';
import { TooltipLabel } from '@/components/ui/tooltip';
import type { SitePrivilegeController } from '@/hooks/useSitePrivilege';
import { useI18n, type TranslateFn } from '@/lib/i18n';
import { formatUnixMtime } from '@/lib/time';
import type { PrivilegeChainCandidate, PrivilegeChainAttempt } from '@/types';

interface Props {
  controller: SitePrivilegeController;
  embedded: boolean;
}

function candidateReason(
  candidate: PrivilegeChainCandidate,
  allowFileDrop: boolean,
  t: TranslateFn
): string {
  if (candidate.reason === 'file_drop_disabled' && allowFileDrop) {
    return t('priv.reason_available_on_request');
  }
  switch (candidate.reason) {
    case 'file_drop_disabled':
      return t('priv.reason_file_drop_disabled');
    case 'windows_build_out_of_range':
      return t('priv.reason_build_out_of_range');
    case 'windows_build_not_supported':
      return t('priv.reason_build_not_supported');
    case 'windows_target_required':
      return t('priv.reason_windows_required');
    case 'unknown_windows_build':
      return t('priv.reason_unknown_build');
    case 'no_impersonation_privilege':
      return t('priv.reason_no_impersonation');
    case 'elevation_unsupported':
      return t('priv.badge_unsupported');
    case 'not_selected':
      return t('priv.reason_not_selected');
    default:
      if (candidate.runtime_build_discovery) {
        return t('priv.reason_runtime_build_discovery');
      }
      return candidate.reason || t('priv.reason_eligible');
  }
}

function candidateSelectable(candidate: PrivilegeChainCandidate, allowFileDrop: boolean): boolean {
  if (candidate.risk_class === 'file_drop' && !allowFileDrop) return false;
  if (candidate.eligible) return true;
  return candidate.reason === 'file_drop_disabled' && allowFileDrop;
}

function attemptStatusTone(status: string): string {
  if (status === 'success') return 'text-status-ok';
  if (status === 'running') return 'text-primary';
  return 'text-destructive';
}

function AttemptRow({ attempt }: { attempt: PrivilegeChainAttempt }) {
  return (
    <div
      data-testid="privilege-chain-attempt"
      className="flex flex-wrap items-center gap-x-2 gap-y-1 rounded-sm border border-border/60 bg-background/70 px-2 py-2 font-mono text-2xs"
    >
      <span className={cn('font-semibold', attemptStatusTone(attempt.status))}>
        {attempt.status}
      </span>
      <span className="text-foreground">{attempt.chain_id}</span>
      {attempt.error_code && <span className="text-destructive">{attempt.error_code}</span>}
      {attempt.error_message && (
        <span className="min-w-0 text-muted-foreground break-words">{attempt.error_message}</span>
      )}
      {attempt.duration_ms > 0 && (
        <span className="ml-auto tabular-nums text-muted-foreground">{attempt.duration_ms} ms</span>
      )}
    </div>
  );
}

export const PrivilegeBar: React.FC<Props> = ({ controller, embedded }) => {
  const { t, locale } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const allowFileDrop = controller.preferences.allow_file_drop;
  const selectedChains = controller.preferences.selected_chains;
  const view = controller.view;
  const status = view?.status;
  const candidates = view?.candidates ?? [];
  const hasFileDropCandidates = candidates.some(
    (candidate) => candidate.risk_class === 'file_drop'
  );
  const unsupported = status === 'unsupported';
  const elevated = status === 'elevated';
  const existingRoot = elevated && view?.executor_kind === 'existing_root';
  const canElevate = !unsupported && !elevated;
  const canUnelevate = elevated && !existingRoot;
  const actionBusy = controller.busy !== 'idle';

  function toggleAllowFileDrop(checked: boolean) {
    const nextChains = checked
      ? selectedChains
      : selectedChains.filter((chainID) => {
          const candidate = candidates.find((item) => item.chain_id === chainID);
          return candidate?.risk_class !== 'file_drop';
        });
    void controller.savePreferences({
      allow_file_drop: checked,
      selected_chains: nextChains,
    });
  }

  function toggleChain(chainID: string, checked: boolean) {
    const nextChains = checked
      ? selectedChains.includes(chainID)
        ? selectedChains
        : [...selectedChains, chainID]
      : selectedChains.filter((item) => item !== chainID);
    void controller.savePreferences({ selected_chains: nextChains });
  }

  async function runElevate() {
    const chains = candidates
      .map((candidate) => candidate.chain_id)
      .filter((chainID) => selectedChains.includes(chainID));
    await controller.elevate({ allow_file_drop: allowFileDrop, chains });
  }

  async function runUnelevate() {
    await controller.unelevate();
  }

  function renderCandidate(candidate: PrivilegeChainCandidate) {
    const selectable = candidateSelectable(candidate, allowFileDrop);
    const reason = candidateReason(candidate, allowFileDrop, t);
    const checkboxID = `priv-chain-${candidate.chain_id}`;
    return (
      <div
        key={candidate.chain_id}
        data-testid={`privilege-chain-${candidate.chain_id}`}
        className={cn(
          'flex items-start gap-2 rounded-md border border-border/60 px-2 py-2',
          !selectable && 'bg-muted/25 opacity-75'
        )}
      >
        <Checkbox
          id={checkboxID}
          data-testid={`privilege-chain-select-${candidate.chain_id}`}
          checked={selectedChains.includes(candidate.chain_id)}
          disabled={!selectable || actionBusy}
          onCheckedChange={(checked) => toggleChain(candidate.chain_id, checked)}
        />
        <div className="flex min-w-0 flex-1 flex-col gap-1">
          <div className="flex flex-wrap items-baseline gap-2">
            <label
              htmlFor={checkboxID}
              className="font-mono text-2xs font-semibold text-foreground"
            >
              {candidate.chain_id}
            </label>
            <span className="font-mono text-2xs text-muted-foreground">{candidate.technique}</span>
            <span
              className={cn(
                'rounded-sm px-2 py-1 font-mono text-3xs',
                candidate.risk_class === 'file_drop'
                  ? 'bg-status-warn/15 text-status-warn'
                  : 'bg-primary/10 text-primary'
              )}
            >
              {candidate.risk_class}
            </span>
            <span className="font-mono text-3xs text-muted-foreground">
              {candidate.runtime_build_discovery
                ? t('priv.priority_build_runtime', { priority: candidate.priority })
                : candidate.supported_builds && candidate.supported_builds.length > 0
                  ? t('priv.priority_builds', {
                      priority: candidate.priority,
                      builds: candidate.supported_builds.join(', '),
                    })
                  : t('priv.priority_build', {
                      priority: candidate.priority,
                      min: candidate.min_build,
                      max: candidate.max_build,
                    })}
            </span>
          </div>
          <span className="text-2xs text-muted-foreground">{reason}</span>
        </div>
      </div>
    );
  }

  return (
    <section
      data-testid="privilege-bar"
      className={cn(
        'flex shrink-0 flex-col gap-2',
        embedded
          ? 'border-b border-border/70 pb-2'
          : 'rounded-xl border border-border bg-card px-3 py-2'
      )}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <PrivilegeBadge view={view} />
          {controller.loading && <Spinner className="size-4" />}
          {view?.scope && (
            <span className="font-mono text-2xs text-muted-foreground">
              {t('priv.meta_scope', { scope: view.scope })}
            </span>
          )}
          {view?.chain_id && (
            <TooltipLabel content={view.chain_id}>
              <span
                data-testid="privilege-current-chain"
                className="max-w-64 truncate font-mono text-2xs text-muted-foreground"
              >
                {t('priv.meta_chain', { chain: view.chain_id })}
              </span>
            </TooltipLabel>
          )}
          {view?.technique && (
            <TooltipLabel content={view.executor_kind || view.technique}>
              <span className="font-mono text-2xs text-muted-foreground">
                {t('priv.meta_technique', { technique: view.technique })}
              </span>
            </TooltipLabel>
          )}
          {selectedChains.length > 0 && (
            <TooltipLabel content={selectedChains.join(', ')}>
              <span
                data-testid="privilege-selected-chains"
                className="max-w-64 truncate font-mono text-2xs text-muted-foreground"
              >
                {t('priv.selected_chains', { chains: selectedChains.join(', ') })}
              </span>
            </TooltipLabel>
          )}
          {view?.idle_expires_at ? (
            <span className="font-mono text-2xs text-muted-foreground">
              {t('priv.meta_idle_expiry', { time: formatUnixMtime(view.idle_expires_at) })}
            </span>
          ) : null}
          {view?.status !== 'unsupported' && view?.windows_build ? (
            <span className="font-mono text-3xs text-muted-foreground">
              {t('priv.meta_windows_build', { build: view.windows_build })}
            </span>
          ) : null}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {!unsupported && canElevate && (
            <Button
              type="button"
              size="sm"
              data-testid="privilege-elevate-btn"
              disabled={controller.loading || actionBusy}
              onClick={() => void runElevate()}
            >
              {controller.busy === 'elevating' ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={Shield01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              {status === 'expired' ? t('priv.action_reelevate') : t('priv.action_elevate')}
            </Button>
          )}

          {canUnelevate && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              data-testid="privilege-unelevate-btn"
              disabled={actionBusy}
              onClick={() => void runUnelevate()}
            >
              {controller.busy === 'unelevating' ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={ShieldOffIcon} strokeWidth={2} data-icon="inline-start" />
              )}
              {t('priv.action_unelevate')}
            </Button>
          )}

          {!unsupported && (
            <TooltipLabel content={t('priv.options_toggle')}>
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                aria-label={t('priv.options_toggle')}
                aria-expanded={expanded}
                data-testid="privilege-options-toggle"
                onClick={() => setExpanded((value) => !value)}
              >
                <HugeiconsIcon
                  icon={expanded ? ArrowUp01Icon : ArrowDown01Icon}
                  strokeWidth={2}
                  className="size-4"
                />
              </Button>
            </TooltipLabel>
          )}

          <TooltipLabel content={t('priv.refresh')}>
            <Button
              type="button"
              size="icon-sm"
              variant="ghost"
              aria-label={t('priv.refresh')}
              data-testid="privilege-refresh-btn"
              disabled={controller.loading}
              onClick={() => void controller.refresh()}
            >
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} className="size-4" />
            </Button>
          </TooltipLabel>
        </div>
      </div>

      {(controller.error || view?.last_error_code || view?.last_error_message) &&
        (() => {
          const classified = controller.error
            ? classifyError(controller.error, locale, { context: 'privilege' })
            : classifyError(
                {
                  code: view?.last_error_code || 'elevation_failed',
                  message: view?.last_error_message || '',
                  context: 'privilege',
                },
                locale
              );
          const extraLastError =
            controller.error &&
            view?.last_error_message &&
            !classified.technicalDetail.includes(view.last_error_message)
              ? [view.last_error_code, view.last_error_message].filter(Boolean).join(' · ')
              : '';
          return (
            <div
              role="alert"
              data-testid="privilege-error"
              className="flex items-start gap-2 rounded-md border border-destructive/30 bg-destructive/8 px-2 py-2 text-xs text-destructive"
            >
              <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="mt-1 size-4 shrink-0" />
              <div className="flex min-w-0 flex-1 flex-col gap-1 break-words">
                <span>{formatErrorMessage(classified, locale, { includeDetail: true })}</span>
                {extraLastError && (
                  <span className="font-mono text-2xs text-destructive/85">{extraLastError}</span>
                )}
                {classified.technicalDetail && <ErrorDetailsDisclosure error={classified} />}
              </div>
            </div>
          );
        })()}

      {expanded && !unsupported && (
        <div
          data-testid="privilege-options"
          className="flex flex-col gap-2 border-t border-border/70 pt-2"
        >
          {(hasFileDropCandidates || selectedChains.length > 0) && (
            <div className="flex flex-wrap items-center justify-between gap-2">
              {hasFileDropCandidates && (
                <label
                  htmlFor="privilege-allow-file-drop"
                  className="flex cursor-pointer items-start gap-2 text-xs"
                >
                  <Checkbox
                    id="privilege-allow-file-drop"
                    data-testid="privilege-allow-file-drop"
                    checked={allowFileDrop}
                    disabled={actionBusy}
                    onCheckedChange={(checked) => toggleAllowFileDrop(checked)}
                  />
                  <span className="flex flex-col gap-1">
                    <span className="font-medium text-foreground">{t('priv.allow_file_drop')}</span>
                    <span className="text-2xs text-muted-foreground">
                      {t('priv.allow_file_drop_desc')}
                    </span>
                  </span>
                </label>
              )}
              {selectedChains.length > 0 && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  disabled={actionBusy}
                  onClick={() => void controller.savePreferences({ selected_chains: [] })}
                >
                  {t('priv.clear_chain_selection')}
                </Button>
              )}
            </div>
          )}
          <div className="text-2xs text-muted-foreground">{t('priv.chain_selection_hint')}</div>
          <div className="grid grid-cols-1 gap-2 xl:grid-cols-2">
            {candidates.length > 0 ? (
              candidates.map(renderCandidate)
            ) : (
              <div className="text-xs text-muted-foreground">{t('priv.no_candidates')}</div>
            )}
          </div>
        </div>
      )}

      {controller.attempts.length > 0 && (
        <div className="flex flex-col gap-1 border-t border-border/70 pt-2">
          <span className="text-2xs font-medium text-muted-foreground">
            {t('priv.attempts_title')}
          </span>
          <div className="flex flex-col gap-1">
            {controller.attempts.map((attempt, index) => (
              <AttemptRow key={`${attempt.chain_id}-${index}`} attempt={attempt} />
            ))}
          </div>
        </div>
      )}
    </section>
  );
};
