import React, { useEffect, useState } from 'react';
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
  formatDetailValue,
  hasNonEmptyRecord,
  isHighRiskActivity,
} from '@/components/audit/auditMeta';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Separator } from '@/components/ui/separator';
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
  const [open, setOpen] = useState(defaultOpen);

  useEffect(() => {
    setOpen(defaultOpen);
  }, [defaultOpen]);

  return (
    <section
      className="overflow-hidden rounded-2xl border border-border/70 bg-muted/20"
      data-testid={testId}
    >
      <button
        type="button"
        className="flex w-full items-center justify-between gap-2 px-3 py-2 text-left text-xs font-medium text-foreground hover:bg-muted/40"
        onClick={() => setOpen((prev) => !prev)}
        aria-expanded={open}
      >
        <span className="flex items-center gap-2">
          <HugeiconsIcon
            icon={open ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-3.5 text-muted-foreground"
          />
          <span>{title}</span>
        </span>
        {badge && (
          <span className="font-mono text-[11px] font-normal text-muted-foreground">{badge}</span>
        )}
      </button>
      {open && <div className="border-t border-border/60 p-3">{children}</div>}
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
            <dt className="font-mono text-[11px] text-muted-foreground">{key}</dt>
            <dd
              className={cn(
                'font-mono text-xs wrap-anywhere text-foreground',
                isMultiline &&
                  'rounded-md bg-background/80 px-2 py-2 whitespace-pre-wrap border border-border/60'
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
            <SheetHeader className="border-b border-border/70 px-6 py-4 pr-8">
              <div className="flex flex-wrap items-center gap-2">
                <SheetTitle className="font-mono text-sm" data-testid="activity-detail-action">
                  {entry.action}
                </SheetTitle>
                {highRisk && (
                  <Badge
                    variant="destructive"
                    className="gap-1 px-2 py-0 text-[10px]"
                    data-testid="activity-detail-high-risk"
                  >
                    <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                    {t('local.high_risk')}
                  </Badge>
                )}
                <Badge
                  variant={entry.decision === 'allow' ? 'secondary' : 'destructive'}
                  className={cn(
                    'font-mono text-[10px]',
                    entry.decision === 'allow' && 'text-status-ok'
                  )}
                >
                  {entry.decision}
                </Badge>
                <span className="font-mono text-[11px] text-muted-foreground">
                  {entry.result_code}
                </span>
              </div>
              <SheetDescription>{details?.summary || t('local.detail_title')}</SheetDescription>
            </SheetHeader>

            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="px-6 py-4 select-text"
              padContent={false}
            >
              <div className="flex flex-col gap-6">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 rounded-xl border border-border/70 bg-muted/20 p-4">
                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('local.detail_timestamp')}
                    </span>
                    <span className="font-mono text-xs tabular-nums text-foreground">
                      {formatLocalDateTime(entry.created_at)}
                    </span>
                    <span className="font-mono text-[11px] text-muted-foreground">
                      {formatRelativeTime(entry.created_at, locale)}
                    </span>
                  </div>

                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('local.detail_utc_time')}
                    </span>
                    <span className="font-mono text-[11px] wrap-anywhere text-foreground">
                      {entry.created_at}
                    </span>
                  </div>

                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('local.detail_actor')}
                    </span>
                    <span className="font-mono text-xs text-foreground">{entry.actor_type}</span>
                    {entry.client_id && (
                      <span className="font-mono text-[11px] text-muted-foreground">
                        {t('local.detail_client_id')}: {entry.client_id}
                      </span>
                    )}
                  </div>

                  <div className="flex flex-col gap-1">
                    <span className="text-[11px] text-muted-foreground">
                      {t('local.detail_site')}
                    </span>
                    {siteName ? (
                      <>
                        <span className="text-xs font-medium text-foreground">{siteName}</span>
                        <span className="font-mono text-[11px] text-muted-foreground">
                          {entry.target_site_id}
                        </span>
                      </>
                    ) : (
                      <span className="font-mono text-xs text-foreground">
                        {entry.target_site_id || '-'}
                      </span>
                    )}
                  </div>

                  <div className="sm:col-span-2 flex flex-col gap-1 pt-1 border-t border-border/50">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[11px] text-muted-foreground">
                        {t('local.detail_request_id')}
                      </span>
                      <div className="flex items-center gap-1">
                        <Button
                          size="xs"
                          variant="ghost"
                          onClick={() => copyValue(t('local.detail_request_id'), entry.request_id)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('common.copy')}
                        </Button>
                        <Button
                          size="xs"
                          variant="ghost"
                          data-testid="activity-detail-filter-request-id"
                          onClick={() => {
                            onFilterRequestId(entry.request_id);
                            onClose();
                          }}
                        >
                          <HugeiconsIcon
                            icon={Search01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('local.detail_filter_by_req_id')}
                        </Button>
                      </div>
                    </div>
                    <span className="font-mono text-xs wrap-anywhere text-foreground">
                      {entry.request_id}
                    </span>
                  </div>
                </div>

                {hasTargetInfo && (
                  <CollapsibleSection
                    key={`${entry.id}-target`}
                    title={t('local.detail_target_path')}
                    defaultOpen={true}
                    testId="activity-detail-target-section"
                  >
                    <div className="flex flex-col gap-2">
                      {targetPath && (
                        <div className="flex items-start justify-between gap-2">
                          <div className="font-mono text-xs wrap-anywhere text-foreground">
                            {targetPath}
                          </div>
                          <TooltipLabel content={t('common.copy')}>
                            <button
                              type="button"
                              aria-label={t('common.copy')}
                              className="shrink-0 text-muted-foreground hover:text-foreground"
                              onClick={() => copyValue(t('local.detail_target_path'), targetPath)}
                            >
                              <HugeiconsIcon
                                icon={Copy01Icon}
                                strokeWidth={2}
                                className="size-3.5"
                              />
                            </button>
                          </TooltipLabel>
                        </div>
                      )}
                      {requestedPath && requestedPath !== targetPath && (
                        <div className="text-[11px] text-muted-foreground">
                          <span>{t('local.detail_requested_path')}: </span>
                          <span className="font-mono wrap-anywhere text-foreground">
                            {requestedPath}
                          </span>
                        </div>
                      )}
                      {resolvedPath && resolvedPath !== targetPath && (
                        <div className="text-[11px] text-muted-foreground">
                          <span>{t('local.detail_resolved_path')}: </span>
                          <span className="font-mono wrap-anywhere text-foreground">
                            {resolvedPath}
                          </span>
                        </div>
                      )}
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
                    <dl className="flex flex-col gap-3 text-xs">
                      {details.auth_scope.required_scope && (
                        <div className="grid grid-cols-[minmax(110px,36%)_1fr] items-baseline gap-x-3">
                          <dt className="text-[11px] text-muted-foreground">
                            {t('local.detail_required_scope')}
                          </dt>
                          <dd>
                            <Badge variant="outline" className="font-mono text-[11px]">
                              {details.auth_scope.required_scope}
                            </Badge>
                          </dd>
                        </div>
                      )}

                      {details.auth_scope.scopes !== undefined && (
                        <div className="grid grid-cols-[minmax(110px,36%)_1fr] items-baseline gap-x-3">
                          <dt className="text-[11px] text-muted-foreground">
                            {t('local.detail_granted_scopes')}
                          </dt>
                          <dd className="flex flex-wrap gap-1">
                            {details.auth_scope.scopes.length > 0 ? (
                              details.auth_scope.scopes.map((scope) => (
                                <Badge
                                  key={scope}
                                  variant="secondary"
                                  className="font-mono text-[11px]"
                                >
                                  {scope}
                                </Badge>
                              ))
                            ) : (
                              <span className="font-mono text-muted-foreground">
                                {t('local.detail_none')}
                              </span>
                            )}
                          </dd>
                        </div>
                      )}

                      {details.auth_scope.allowed_roots !== undefined && (
                        <div className="grid grid-cols-[minmax(110px,36%)_1fr] items-start gap-x-3">
                          <dt className="text-[11px] text-muted-foreground">
                            {t('local.detail_allowed_roots')}
                          </dt>
                          <dd className="flex flex-col gap-1">
                            {details.auth_scope.allowed_roots.length > 0 ? (
                              details.auth_scope.allowed_roots.map((root) => (
                                <span
                                  key={root}
                                  className="rounded-sm border border-border/60 bg-background/80 px-2 py-1 font-mono text-[11px] wrap-anywhere text-foreground"
                                >
                                  {root}
                                </span>
                              ))
                            ) : (
                              <span className="text-[11px] text-muted-foreground">
                                {t('local.detail_unrestricted')}
                              </span>
                            )}
                          </dd>
                        </div>
                      )}

                      {details.auth_scope.expires_at && (
                        <div className="grid grid-cols-[minmax(110px,36%)_1fr] items-baseline gap-x-3">
                          <dt className="text-[11px] text-muted-foreground">
                            {t('local.detail_expires_at')}
                          </dt>
                          <dd className="flex flex-wrap items-center gap-2 font-mono text-xs text-foreground">
                            <span>{formatLocalDateTime(details.auth_scope.expires_at)}</span>
                            {details.auth_scope.expired && (
                              <Badge variant="destructive" className="text-[10px]">
                                {t('local.detail_expired')}
                              </Badge>
                            )}
                          </dd>
                        </div>
                      )}
                    </dl>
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
                  <p className="rounded-md border border-dashed border-border/70 px-3 py-4 text-center text-xs text-muted-foreground">
                    {t('local.detail_no_extra')}
                  </p>
                )}

                <Separator />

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
                      className="max-h-72 rounded-md border border-border/60 bg-background/80"
                      viewportClassName="noone-log-text p-3 pr-4 pb-4 font-mono leading-relaxed text-foreground"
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
