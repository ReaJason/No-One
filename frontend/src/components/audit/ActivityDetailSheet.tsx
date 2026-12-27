import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Copy01Icon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  formatAuditActionLabel,
  formatAuditActorLabel,
  formatAuditDecisionLabel,
  formatAuditResultCodeLabel,
} from '@/components/audit/auditLabels';
import {
  formatDetailValue,
  hasNonEmptyRecord,
  isHighRiskActivity,
} from '@/components/audit/auditMeta';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
import { pushToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import type { ActivityEntry } from '@/types';

interface CollapsibleSectionProps {
  title: string;
  defaultOpen?: boolean;
  testId: string;
  badge?: string;
  children: React.ReactNode;
}

const CollapsibleSection: React.FC<CollapsibleSectionProps> = ({
  title,
  defaultOpen = false,
  testId,
  badge,
  children,
}) => {
  const [openState, setOpenState] = useState<{ defaultOpen: boolean; open: boolean }>({
    defaultOpen,
    open: defaultOpen,
  });
  const open = openState.defaultOpen === defaultOpen ? openState.open : defaultOpen;

  return (
    <section className="border-t border-border/60" data-testid={testId}>
      <button
        type="button"
        className="flex w-full items-center justify-between gap-2 py-2 text-start text-xs font-medium text-foreground hover:text-primary"
        onClick={() =>
          setOpenState((prev) => {
            const current = prev.defaultOpen === defaultOpen ? prev.open : defaultOpen;
            return { defaultOpen, open: !current };
          })
        }
        aria-expanded={open}
      >
        <span className="flex items-center gap-2">
          <HugeiconsIcon
            icon={open ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-4 text-muted-foreground rtl:-scale-x-100"
          />
          <span>{title}</span>
        </span>
        {badge && (
          <span className="font-mono text-2xs font-normal text-muted-foreground">{badge}</span>
        )}
      </button>
      {open && <div className="pb-4">{children}</div>}
    </section>
  );
};

interface KeyValueTableProps {
  record: Record<string, unknown>;
}

const KeyValueTable: React.FC<KeyValueTableProps> = ({ record }) => {
  const entries = Object.entries(record).filter(([, value]) => value !== undefined && value !== '');
  return (
    <dl className="flex flex-col gap-2">
      {entries.map(([key, value]) => {
        const formatted = formatDetailValue(value);
        const isMultiline = formatted.includes('\n') || formatted.length > 72;
        return (
          <div
            key={key}
            className={cn(
              'grid gap-1 text-xs',
              isMultiline
                ? 'grid-cols-1'
                : 'grid-cols-[minmax(110px,36%)_1fr] items-baseline gap-x-3'
            )}
          >
            <dt className="font-mono text-2xs text-muted-foreground">{key}</dt>
            <dd
              className={cn(
                'font-mono text-xs wrap-anywhere text-foreground',
                isMultiline && 'rounded-md bg-muted/30 px-2 py-2 whitespace-pre-wrap'
              )}
            >
              {formatted}
            </dd>
          </div>
        );
      })}
    </dl>
  );
};

interface Props {
  entry: ActivityEntry | null;
  siteName?: string;
  onClose: () => void;
  onFilterRequestId: (requestId: string) => void;
}

export const ActivityDetailSheet: React.FC<Props> = ({
  entry,
  siteName,
  onClose,
  onFilterRequestId,
}) => {
  const { t, locale } = useI18n();

  async function copyValue(label: string, value: string) {
    if (await copyText(value)) {
      pushToast(t('common.copied_item', { label }), 'success');
    }
  }

  const highRisk = entry ? isHighRiskActivity(entry) : false;
  const actionLabel = entry ? formatAuditActionLabel(entry.action, t) : '';
  const actorLabel = entry ? formatAuditActorLabel(entry.actor_type, t) : '';
  const decisionLabel = entry ? formatAuditDecisionLabel(entry.decision, t) : '';
  const resultCodeLabel = entry ? formatAuditResultCodeLabel(entry.result_code, t) : '';
  const details = entry?.details;
  const targetPath = details?.target_path || entry?.target_path || '';
  const requestedPath =
    typeof details?.params?.requested_path === 'string' ? details.params.requested_path : '';
  const resolvedPath =
    typeof details?.result?.resolved_path === 'string' ? details.result.resolved_path : '';
  const hasParams = hasNonEmptyRecord(details?.params);
  const hasResult = hasNonEmptyRecord(details?.result);
  const hasAuthScope = Boolean(details?.auth_scope);
  const hasTargetInfo = Boolean(targetPath || requestedPath || resolvedPath);
  const hasStructuredDetails = hasParams || hasResult || hasAuthScope || hasTargetInfo;
  const rawJSON = entry ? JSON.stringify(entry, null, 2) : '';

  return (
    <Sheet open={Boolean(entry)} onOpenChange={(open) => !open && onClose()}>
      <SheetContent
        side="right"
        className="w-full sm:max-w-xl overflow-hidden p-0"
        data-testid="activity-detail-sheet"
      >
        {entry && (
          <div className="flex h-full flex-col">
            <SheetHeader className="border-b border-border/70 px-6 py-4 pe-8">
              <div className="flex flex-wrap items-center gap-2">
                <SheetTitle className="text-sm" data-testid="activity-detail-action">
                  {actionLabel}
                </SheetTitle>
                {actionLabel !== entry.action && (
                  <span className="font-mono text-2xs text-muted-foreground">{entry.action}</span>
                )}
                {highRisk && (
                  <Badge
                    variant="destructive"
                    className="gap-1 px-2 py-0 text-3xs"
                    data-testid="activity-detail-high-risk"
                  >
                    <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                    {t('local.high_risk')}
                  </Badge>
                )}
                <Badge
                  variant={entry.decision === 'allow' ? 'secondary' : 'destructive'}
                  className={cn('text-3xs', entry.decision === 'allow' && 'text-status-ok')}
                >
                  {decisionLabel}
                </Badge>
                <span className="text-2xs text-muted-foreground">{resultCodeLabel}</span>
                {(decisionLabel !== entry.decision || resultCodeLabel !== entry.result_code) && (
                  <span className="font-mono text-2xs text-muted-foreground">
                    ({entry.decision} · {entry.result_code})
                  </span>
                )}
              </div>
              <SheetDescription>{details?.summary || t('local.detail_title')}</SheetDescription>
            </SheetHeader>

            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="px-6 py-4 select-text"
              padContent={false}
            >
              <div className="flex flex-col gap-6">
                <PropertyList className="sm:grid-cols-2">
                  <PropertyItem
                    label={t('local.detail_timestamp')}
                    stacked
                    valueClassName="flex flex-col gap-1"
                  >
                    <span className="font-mono tabular-nums">
                      {formatLocalDateTime(entry.created_at)}
                    </span>
                    <span className="font-mono text-2xs text-muted-foreground">
                      {formatRelativeTime(entry.created_at, locale)}
                    </span>
                  </PropertyItem>

                  <PropertyItem
                    label={t('local.detail_utc_time')}
                    stacked
                    valueClassName="font-mono text-2xs wrap-anywhere"
                  >
                    {entry.created_at}
                  </PropertyItem>

                  <PropertyItem
                    label={t('local.detail_actor')}
                    stacked
                    valueClassName="flex flex-col gap-1"
                  >
                    <span className="font-medium">{actorLabel}</span>
                    {actorLabel !== entry.actor_type && (
                      <span className="font-mono text-2xs text-muted-foreground">
                        {entry.actor_type}
                      </span>
                    )}
                  </PropertyItem>

                  <PropertyItem label={t('local.detail_site')} stacked>
                    {siteName ? (
                      <span className="flex flex-col gap-1">
                        <span className="font-medium">{siteName}</span>
                        <span className="font-mono text-2xs text-muted-foreground">
                          {entry.target_site_id}
                        </span>
                      </span>
                    ) : (
                      <span className="font-mono">{entry.target_site_id || '-'}</span>
                    )}
                  </PropertyItem>

                  {entry.client_id && (
                    <PropertyItem
                      label={t('local.detail_client_id')}
                      stacked
                      valueClassName="font-mono text-2xs wrap-anywhere"
                    >
                      {entry.client_id}
                    </PropertyItem>
                  )}

                  <PropertyItem label={t('local.detail_request_id')} wide stacked>
                    <div className="flex items-start justify-between gap-2">
                      <span className="font-mono wrap-anywhere">{entry.request_id}</span>
                      <div className="flex shrink-0 items-center gap-1">
                        <TooltipLabel content={t('common.copy')}>
                          <Button
                            size="icon-xs"
                            variant="ghost"
                            aria-label={t('common.copy')}
                            onClick={() =>
                              copyValue(t('local.detail_request_id'), entry.request_id)
                            }
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                          </Button>
                        </TooltipLabel>
                        <TooltipLabel content={t('local.detail_filter_by_req_id')}>
                          <Button
                            size="icon-xs"
                            variant="ghost"
                            aria-label={t('local.detail_filter_by_req_id')}
                            data-testid="activity-detail-filter-request-id"
                            onClick={() => {
                              onFilterRequestId(entry.request_id);
                              onClose();
                            }}
                          >
                            <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
                          </Button>
                        </TooltipLabel>
                      </div>
                    </div>
                  </PropertyItem>
                </PropertyList>

                {hasTargetInfo && (
                  <CollapsibleSection
                    key={`${entry.id}-target`}
                    title={t('local.detail_target_path')}
                    defaultOpen={true}
                    testId="activity-detail-target-section"
                  >
                    <div className="flex flex-col gap-3">
                      {targetPath && (
                        <div className="flex items-start justify-between gap-2">
                          <div className="font-mono text-xs wrap-anywhere text-foreground">
                            {targetPath}
                          </div>
                          <TooltipLabel content={t('common.copy')}>
                            <Button
                              type="button"
                              size="icon-xs"
                              variant="ghost"
                              aria-label={t('common.copy')}
                              className="shrink-0"
                              onClick={() => copyValue(t('local.detail_target_path'), targetPath)}
                            >
                              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                            </Button>
                          </TooltipLabel>
                        </div>
                      )}
                      <PropertyList>
                        {requestedPath && requestedPath !== targetPath && (
                          <PropertyItem
                            label={t('local.detail_requested_path')}
                            stacked
                            valueClassName="font-mono wrap-anywhere"
                          >
                            {requestedPath}
                          </PropertyItem>
                        )}
                        {resolvedPath && resolvedPath !== targetPath && (
                          <PropertyItem
                            label={t('local.detail_resolved_path')}
                            stacked
                            valueClassName="font-mono wrap-anywhere"
                          >
                            {resolvedPath}
                          </PropertyItem>
                        )}
                      </PropertyList>
                    </div>
                  </CollapsibleSection>
                )}

                {hasParams && details?.params && (
                  <CollapsibleSection
                    key={`${entry.id}-params`}
                    title={t('local.detail_params')}
                    defaultOpen={highRisk || hasParams}
                    badge={`${Object.keys(details.params).length}`}
                    testId="activity-detail-params-section"
                  >
                    <KeyValueTable record={details.params} />
                  </CollapsibleSection>
                )}

                {hasAuthScope && details?.auth_scope && (
                  <CollapsibleSection
                    key={`${entry.id}-auth`}
                    title={t('local.detail_auth_scope')}
                    defaultOpen={highRisk || entry.decision === 'deny'}
                    badge={details.auth_scope.required_scope}
                    testId="activity-detail-auth-section"
                  >
                    <PropertyList>
                      {details.auth_scope.required_scope && (
                        <PropertyItem
                          label={t('local.detail_required_scope')}
                          valueClassName="font-mono"
                        >
                          {details.auth_scope.required_scope}
                        </PropertyItem>
                      )}

                      {details.auth_scope.scopes !== undefined && (
                        <PropertyItem
                          label={t('local.detail_granted_scopes')}
                          valueClassName="font-mono wrap-anywhere"
                        >
                          {details.auth_scope.scopes.length > 0
                            ? details.auth_scope.scopes.join(', ')
                            : t('local.detail_none')}
                        </PropertyItem>
                      )}

                      {details.auth_scope.allowed_roots !== undefined && (
                        <PropertyItem
                          label={t('local.detail_allowed_roots')}
                          stacked
                          valueClassName="flex flex-col gap-1"
                        >
                          {details.auth_scope.allowed_roots.length > 0 ? (
                            details.auth_scope.allowed_roots.map((root) => (
                              <span key={root} className="font-mono text-2xs wrap-anywhere">
                                {root}
                              </span>
                            ))
                          ) : (
                            <span className="text-2xs text-muted-foreground">
                              {t('local.detail_unrestricted')}
                            </span>
                          )}
                        </PropertyItem>
                      )}

                      {details.auth_scope.expires_at && (
                        <PropertyItem
                          label={t('local.detail_expires_at')}
                          valueClassName="flex flex-wrap items-center gap-2 font-mono"
                        >
                          <span>{formatLocalDateTime(details.auth_scope.expires_at)}</span>
                          {details.auth_scope.expired && (
                            <span className="font-sans font-medium text-destructive">
                              {t('local.detail_expired')}
                            </span>
                          )}
                        </PropertyItem>
                      )}
                    </PropertyList>
                  </CollapsibleSection>
                )}

                {hasResult && details?.result && (
                  <CollapsibleSection
                    key={`${entry.id}-result`}
                    title={t('local.detail_result')}
                    defaultOpen={true}
                    badge={entry.result_code}
                    testId="activity-detail-result-section"
                  >
                    <KeyValueTable record={details.result} />
                  </CollapsibleSection>
                )}

                {!hasStructuredDetails && (
                  <p className="py-4 text-xs text-muted-foreground">{t('local.detail_no_extra')}</p>
                )}

                <CollapsibleSection
                  key={`${entry.id}-raw`}
                  title={t('local.detail_raw_json')}
                  defaultOpen={false}
                  testId="activity-detail-raw-section"
                >
                  <div className="flex flex-col gap-2">
                    <div className="flex justify-end">
                      <Button
                        size="xs"
                        variant="ghost"
                        onClick={async () => {
                          if (await copyText(rawJSON)) {
                            pushToast(t('local.detail_copied_json'), 'success');
                          }
                        }}
                      >
                        <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                        {t('local.detail_copy_json')}
                      </Button>
                    </div>
                    <ScrollArea
                      as="pre"
                      orientation="both"
                      className="max-h-72 rounded-md bg-muted/30"
                      viewportClassName="noone-log-text p-3 pe-4 pb-4 font-mono leading-relaxed text-foreground"
                      padContent={false}
                    >
                      {rawJSON}
                    </ScrollArea>
                  </div>
                </CollapsibleSection>
              </div>
            </ScrollArea>
          </div>
        )}
      </SheetContent>
    </Sheet>
  );
};
