import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Database01Icon,
  Delete02Icon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ApiError, api, classifyError, type AppError } from '@/api';
import {
  ContainerDetailList,
  ContainerDetailRow,
} from '@/components/container/ContainerInspectorShared';
import { EmptyState } from '@/components/empty/EmptyState';
import { isOfflineError } from '@/components/empty/FailedState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { useVirtualTableRows } from '@/hooks/useVirtualTableRows';
import { copyText } from '@/lib/clipboard';
import {
  buildVisibleDotNetComponentTypes,
  dotnetComponentMatchesEndpoint,
  dotnetContainerFilterLabelKey,
  dotnetContainerReasonLabelKey,
  dotnetContainerTypeCount,
  dotnetTypeBadgeVariant,
  filterDotNetContainerComponents,
  type DotNetContainerTypeFilter,
} from '@/lib/dotnet/dotnetContainerHelpers';
import { useI18n, type I18nKey, type TranslateFn } from '@/lib/i18n';
import { formatLocalDateTime } from '@/lib/time';
import type {
  DotNetContainerComponent,
  DotNetContainerContextInfo,
  DotNetContainerHistoryEntry,
  DotNetContainerSnapshotResponse,
  DotNetContainerSummary,
  Site,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  onCacheSummaryChange?: () => void;
  onOpenSettings?: () => void;
  onReconnect?: () => void;
  reconnecting?: boolean;
}

const EMPTY_SUMMARY: DotNetContainerSummary = {
  context_count: 0,
  total_count: 0,
  http_module_count: 0,
  http_handler_count: 0,
  http_handler_factory_count: 0,
  mvc_route_count: 0,
  mvc_controller_count: 0,
  mvc_action_count: 0,
  mvc_filter_count: 0,
  virtual_path_provider_count: 0,
  middleware_count: 0,
  endpoint_count: 0,
  startup_filter_count: 0,
  suspicious_count: 0,
  counts_by_type: {},
};

const EMPTY_COMPONENTS: readonly DotNetContainerComponent[] = [];

function extractRollbackGuide(err: unknown): string {
  if (!(err instanceof ApiError)) return '';
  const guide = err.details?.rollback_guide;
  return typeof guide === 'string' ? guide.trim() : '';
}

function historyActionKey(entry: DotNetContainerHistoryEntry): I18nKey {
  if (entry.action === 'remove') return 'dc.action_remove';
  if (entry.action === 'disable') return 'dc.action_disable';
  return 'dc.action_list';
}

function DotNetContextAttributes({
  title,
  attributes,
}: {
  title: string;
  attributes: ReadonlyArray<[string, string]>;
}) {
  const [open, setOpen] = useState(false);
  if (attributes.length === 0) return null;
  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="rounded-sm border border-border/60 bg-background/60 px-2 py-1"
    >
      <CollapsibleTrigger className="flex w-full items-center justify-between gap-2 text-start text-2xs font-medium text-foreground">
        <span>{`${title} (${attributes.length})`}</span>
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          size={12}
          strokeWidth={2}
          className={cn(
            'shrink-0 text-muted-foreground transition-transform duration-150',
            open && 'rotate-180'
          )}
        />
      </CollapsibleTrigger>
      <CollapsibleContent>
        {open && (
          <div className="flex flex-col gap-1 pt-1 font-mono text-2xs">
            {attributes.map(([key, value]) => (
              <div key={key} className="break-all">
                <span className="font-semibold text-foreground">{key}</span>
                <span className="text-muted-foreground"> = </span>
                <span className="text-foreground">{value}</span>
              </div>
            ))}
          </div>
        )}
      </CollapsibleContent>
    </Collapsible>
  );
}

function ContextDetailsStrip({
  contexts,
  t,
}: {
  contexts: readonly DotNetContainerContextInfo[];
  t: TranslateFn;
}) {
  const [open, setOpen] = useState(true);
  if (contexts.length === 0) return null;
  return (
    <Collapsible
      open={open}
      onOpenChange={setOpen}
      className="shrink-0 border-b border-border bg-card"
      data-testid="dotnet-container-context-details"
    >
      <CollapsibleTrigger className="flex w-full items-center justify-between gap-2 px-4 py-2 text-start transition-colors hover:bg-muted/30">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs font-semibold text-foreground">
            {t('dc.context_details_title')}
          </span>
          <span className="text-2xs text-muted-foreground">
            {t('dc.contexts_count', { count: contexts.length })}
          </span>
        </div>
        <HugeiconsIcon
          icon={ArrowDown01Icon}
          strokeWidth={2}
          className={cn(
            'size-4',
            'shrink-0 text-muted-foreground transition-transform duration-150',
            open && 'rotate-180'
          )}
        />
      </CollapsibleTrigger>
      <CollapsibleContent>
        <ScrollArea
          className="max-h-64 border-t border-border/50"
          viewportClassName="flex flex-col gap-2 px-4 py-3"
        >
          <div className="grid grid-cols-1 gap-2 lg:grid-cols-2">
            {contexts.map((context) => {
              const attributes = Object.entries(context.attributes ?? {});
              return (
                <div
                  key={context.application_path}
                  className="flex flex-col gap-1 rounded-md border border-border/70 bg-muted/20 p-2"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-mono text-xs font-semibold text-foreground">
                      {context.application_path}
                    </span>
                    {context.state && <Badge variant="outline">{context.state}</Badge>}
                    {context.framework && <Badge variant="secondary">{context.framework}</Badge>}
                    {context.version && <Badge variant="outline">{context.version}</Badge>}
                  </div>
                  <div className="grid grid-cols-1 gap-1 text-xs text-muted-foreground sm:grid-cols-2">
                    {context.display_name && (
                      <span className="break-all">
                        {`${t('dc.detail_display_name')}: ${context.display_name}`}
                      </span>
                    )}
                    {context.app_domain && (
                      <span className="break-all">
                        {`${t('dc.detail_app_domain')}: ${context.app_domain}`}
                      </span>
                    )}
                  </div>
                  <DotNetContextAttributes title={t('dc.ctx_attributes')} attributes={attributes} />
                </div>
              );
            })}
          </div>
        </ScrollArea>
      </CollapsibleContent>
    </Collapsible>
  );
}

const getDotNetComponentId = (component: DotNetContainerComponent): string => component.id;

const DotNetContainerTableRow = memo(function DotNetContainerTableRow({
  component,
  active,
  removeDisabled,
  t,
  onSelect,
  onRequestRemove,
}: {
  component: DotNetContainerComponent;
  active: boolean;
  removeDisabled: boolean;
  t: TranslateFn;
  onSelect: (id: string) => void;
  onRequestRemove: (component: DotNetContainerComponent) => void;
}) {
  const readonly = component.removal_mode === 'readonly';
  const actionLabel =
    component.removal_mode === 'disable'
      ? t('dc.disable')
      : readonly
        ? t('dc.readonly')
        : t('dc.remove');
  const mappings = [
    component.url_pattern ? `url:${component.url_pattern}` : '',
    component.route_pattern ? `route:${component.route_pattern}` : '',
  ].filter(Boolean);

  return (
    <TableRow
      data-testid="dotnet-container-row"
      data-vrow-id={component.id}
      selected={active}
      onActivate={() => onSelect(component.id)}
      className={cn(active && 'bg-accent/50', component.suspicious && 'bg-destructive/5')}
    >
      <TableCell className="align-top">
        <div className="flex min-w-0 flex-col items-start gap-1">
          <Badge variant={dotnetTypeBadgeVariant(component.type)}>
            {t(`dc.type_${component.type}`)}
            {component.order > 0 ? ` #${component.order}` : ''}
          </Badge>
          <span className="max-w-full truncate font-mono text-xs text-muted-foreground">
            {component.application_path}
          </span>
        </div>
      </TableCell>
      <TableCell className="align-top">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-1">
            <span className="break-all font-mono text-xs font-semibold text-foreground">
              {component.name || component.class_name}
            </span>
            {component.active_endpoint && (
              <Badge variant="secondary">{t('dc.active_endpoint')}</Badge>
            )}
            {component.declared && <Badge variant="outline">{t('dc.declared_badge')}</Badge>}
            {component.runtime_registered && (
              <Badge variant="outline">{t('dc.runtime_badge')}</Badge>
            )}
          </div>
          <span className="break-all font-mono text-xs text-muted-foreground">
            {component.class_name}
          </span>
        </div>
      </TableCell>
      <TableCell className="align-top">
        <div className="flex min-w-0 flex-wrap gap-1">
          {mappings.map((mapping) => (
            <Badge
              key={mapping}
              variant="outline"
              className="max-w-full font-mono text-xs"
              title={mapping}
            >
              <span className="truncate">{mapping}</span>
            </Badge>
          ))}
          {(component.http_methods ?? []).map((method) => (
            <Badge key={method} variant="secondary" className="font-mono text-xs">
              {method}
            </Badge>
          ))}
        </div>
      </TableCell>
      <TableCell className="align-top">
        <div className="flex min-w-0 flex-col items-start gap-1">
          <div className="flex flex-wrap items-center gap-1">
            {component.assembly_on_disk ? (
              <Badge variant="outline" className="gap-1 text-xs">
                <HugeiconsIcon
                  icon={CheckmarkCircle02Icon}
                  strokeWidth={2}
                  className="size-3 text-status-ok"
                />
                {t('dc.on_disk')}
              </Badge>
            ) : (
              <Badge variant="destructive" className="gap-1 text-xs">
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                {t('dc.assembly_missing')}
              </Badge>
            )}
            {component.is_dynamic && (
              <Badge variant="destructive" className="text-xs">
                {t('dc.dynamic_badge')}
              </Badge>
            )}
          </div>
          {(component.assembly_name || component.assembly_path) && (
            <span
              className="max-w-full truncate font-mono text-xs text-muted-foreground"
              title={component.assembly_path || component.assembly_name}
            >
              {component.assembly_name || component.assembly_path}
            </span>
          )}
          {(component.anomaly_reasons ?? []).map((reason) => {
            const reasonKey = dotnetContainerReasonLabelKey(reason);
            return (
              <Badge key={reason} variant="destructive" className="text-xs">
                {reasonKey ? t(reasonKey) : reason}
              </Badge>
            );
          })}
        </div>
      </TableCell>
      <TableCell
        align="end"
        className="align-top whitespace-nowrap"
        onClick={(event) => event.stopPropagation()}
      >
        <div className="flex items-center justify-end gap-1">
          <Button size="sm" variant="ghost" onClick={() => onSelect(component.id)}>
            {t('dc.inspect')}
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={removeDisabled || readonly}
            title={readonly ? t('dc.disabled_readonly_tip') : undefined}
            data-testid={`dotnet-container-remove-${component.type}`}
            onClick={() => onRequestRemove(component)}
          >
            <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
            {actionLabel}
          </Button>
        </div>
      </TableCell>
    </TableRow>
  );
});

export function DotNetContainerView({
  site,
  offlineCachedMode = false,
  onCacheSummaryChange,
  onOpenSettings,
  onReconnect,
  reconnecting = false,
}: Props): React.JSX.Element {
  const { t, locale } = useI18n();
  const [snapshot, setSnapshot] = useState<DotNetContainerSnapshotResponse | null>(null);
  const [history, setHistory] = useState<DotNetContainerHistoryEntry[]>([]);
  const [activeHistoryId, setActiveHistoryId] = useState('');
  const [loading, setLoading] = useState(false);
  const [historyLoaded, setHistoryLoaded] = useState(false);
  const [errorInfo, setErrorInfo] = useState<AppError | null>(null);
  const [rollbackGuide, setRollbackGuide] = useState('');
  const [applicationPath, setApplicationPath] = useState('/');
  const [typeFilter, setTypeFilter] = useState<DotNetContainerTypeFilter>('all');
  const [suspiciousOnly, setSuspiciousOnly] = useState(false);
  const [search, setSearch] = useState('');
  const [selectedId, setSelectedId] = useState('');
  const [removeTarget, setRemoveTarget] = useState<DotNetContainerComponent | null>(null);
  const [forceConfirmed, setForceConfirmed] = useState(false);
  const [removing, setRemoving] = useState(false);

  const scanAbortRef = useRef<AbortController | null>(null);
  const historyAbortRef = useRef<AbortController | null>(null);
  const historyResponsesRef = useRef<Map<string, DotNetContainerSnapshotResponse>>(new Map());

  const loadHistory = useCallback(
    async (includeResponse: 'latest' | 'none', signal?: AbortSignal) => {
      try {
        const response = await api.listDotNetContainerHistory(
          site.id,
          { limit: 50, includeResponse },
          signal
        );
        if (signal?.aborted) return [];
        const entries = response.entries ?? [];
        for (const entry of entries) {
          if (entry.response) historyResponsesRef.current.set(entry.id, entry.response);
        }
        setHistory(entries);
        return entries;
      } catch {
        return [];
      }
    },
    [site.id]
  );

  const loadHistoryRef = useRef(loadHistory);
  loadHistoryRef.current = loadHistory;

  useEffect(() => {
    let active = true;
    const controller = new AbortController();
    scanAbortRef.current?.abort();
    historyAbortRef.current?.abort();
    historyResponsesRef.current.clear();
    setSnapshot(null);
    setHistory([]);
    setActiveHistoryId('');
    setErrorInfo(null);
    setRollbackGuide('');
    setHistoryLoaded(false);
    setApplicationPath('/');
    setTypeFilter('all');
    setSuspiciousOnly(false);
    setSearch('');
    setSelectedId('');
    void (async () => {
      const entries = await loadHistoryRef.current('latest', controller.signal);
      if (!active || controller.signal.aborted) return;
      setHistoryLoaded(true);
      const latestWithResponse = entries.find((entry) => Boolean(entry.response));
      if (latestWithResponse?.response) {
        setSnapshot(latestWithResponse.response);
        setActiveHistoryId(latestWithResponse.id);
      }
    })();
    return () => {
      active = false;
      controller.abort();
      scanAbortRef.current?.abort();
      historyAbortRef.current?.abort();
    };
  }, [site.id]);

  const handleScan = useCallback(async () => {
    if (offlineCachedMode) return;
    scanAbortRef.current?.abort();
    historyAbortRef.current?.abort();
    const controller = new AbortController();
    scanAbortRef.current = controller;
    setLoading(true);
    setErrorInfo(null);
    setRollbackGuide('');
    try {
      const response = await api.inspectDotNetContainer(
        site.id,
        { application_path: applicationPath.trim() || '/' },
        controller.signal
      );
      if (controller.signal.aborted) return;
      setSnapshot(response);
      setSelectedId('');
      setActiveHistoryId('');
      const entries = await loadHistory('none', controller.signal);
      if (controller.signal.aborted) return;
      if (entries.length > 0 && (entries[0].has_response || entries[0].response)) {
        historyResponsesRef.current.set(entries[0].id, response);
        setActiveHistoryId(entries[0].id);
      }
      onCacheSummaryChange?.();
    } catch (err) {
      if (controller.signal.aborted) return;
      setErrorInfo(classifyError(err, locale));
      setRollbackGuide(extractRollbackGuide(err));
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [applicationPath, loadHistory, locale, offlineCachedMode, onCacheSummaryChange, site.id]);

  const handleSelectHistory = useCallback(
    (entryId: string) => {
      if (!entryId) return;
      const found = history.find((entry) => entry.id === entryId);
      if (!found || (!found.has_response && !found.response)) return;
      setActiveHistoryId(entryId);
      const cached = historyResponsesRef.current.get(entryId) ?? found.response;
      if (cached) {
        setSnapshot(cached);
        setSelectedId('');
        setTypeFilter('all');
        setErrorInfo(null);
        setRollbackGuide('');
        return;
      }
      historyAbortRef.current?.abort();
      const controller = new AbortController();
      historyAbortRef.current = controller;
      void (async () => {
        try {
          const response = await api.listDotNetContainerHistory(
            site.id,
            { entryId },
            controller.signal
          );
          if (controller.signal.aborted) return;
          const loaded = response.entries?.[0]?.response;
          if (loaded) {
            historyResponsesRef.current.set(entryId, loaded);
            setSnapshot(loaded);
            setSelectedId('');
            setTypeFilter('all');
            setErrorInfo(null);
            setRollbackGuide('');
          }
        } catch (err) {
          if (controller.signal.aborted) return;
          setErrorInfo(classifyError(err, locale));
          setRollbackGuide(extractRollbackGuide(err));
        }
      })();
    },
    [history, locale, site.id]
  );

  const handleRequestRemove = useCallback((component: DotNetContainerComponent) => {
    setForceConfirmed(false);
    setRemoveTarget(component);
  }, []);

  const handleConfirmRemove = useCallback(async () => {
    if (!removeTarget || offlineCachedMode || removing) return;
    setRemoving(true);
    setErrorInfo(null);
    setRollbackGuide('');
    try {
      const force = removeTarget.active_endpoint ? forceConfirmed : false;
      const response = await api.removeDotNetComponent(site.id, {
        type: removeTarget.type,
        application_path: removeTarget.application_path,
        scope: removeTarget.scope || undefined,
        name: removeTarget.name || undefined,
        class_name: removeTarget.class_name || undefined,
        url_pattern: removeTarget.url_pattern || undefined,
        route_pattern: removeTarget.route_pattern || undefined,
        force,
      });
      setSnapshot(response);
      if (selectedId === removeTarget.id) setSelectedId('');
      const action =
        removeTarget.removal_mode === 'disable' ? t('dc.action_disable') : t('dc.action_remove');
      const componentName = removeTarget.name || removeTarget.class_name;
      pushToast(
        t('dc.removed_toast', {
          action,
          type: t(`dc.type_${removeTarget.type}`),
          name: componentName,
          context: removeTarget.application_path,
        }),
        'success',
        3500
      );
      setRemoveTarget(null);
      setForceConfirmed(false);
      const entries = await loadHistory('none');
      if (entries.length > 0 && (entries[0].has_response || entries[0].response)) {
        historyResponsesRef.current.set(entries[0].id, response);
        setActiveHistoryId(entries[0].id);
      }
      onCacheSummaryChange?.();
    } catch (err) {
      setErrorInfo(classifyError(err, locale));
      setRollbackGuide(extractRollbackGuide(err));
      setRemoveTarget(null);
      setForceConfirmed(false);
    } finally {
      setRemoving(false);
    }
  }, [
    forceConfirmed,
    loadHistory,
    locale,
    offlineCachedMode,
    onCacheSummaryChange,
    removeTarget,
    removing,
    selectedId,
    site.id,
    t,
  ]);

  const handleCopy = useCallback(
    async (value: string) => {
      if (await copyText(value)) {
        pushToast(t('dc.copied'), 'success', 1800);
        return;
      }
      pushToast(t('dc.copy_failed'), 'error', 2500);
    },
    [t]
  );

  const summary = snapshot?.summary ?? EMPTY_SUMMARY;
  const components = snapshot?.components ?? EMPTY_COMPONENTS;
  const searchTrimmed = search.trim();
  const filteredComponents = useMemo(
    () => filterDotNetContainerComponents(components, typeFilter, suspiciousOnly, searchTrimmed),
    [components, searchTrimmed, suspiciousOnly, typeFilter]
  );
  const { viewportCallbackRef, tbodyRef, virtualLayout } = useVirtualTableRows({
    items: filteredComponents,
    getItemId: getDotNetComponentId,
    estimatedRowHeight: 76,
    overscan: 10,
    headerHeight: 36,
    defaultViewportHeight: 640,
  });
  const renderedComponents = useMemo(
    () => filteredComponents.slice(virtualLayout.startIndex, virtualLayout.endIndex),
    [filteredComponents, virtualLayout.endIndex, virtualLayout.startIndex]
  );
  const visibleTypes = useMemo(
    () => buildVisibleDotNetComponentTypes(snapshot, typeFilter),
    [snapshot, typeFilter]
  );
  const selectedComponent = useMemo(
    () =>
      selectedId ? (components.find((component) => component.id === selectedId) ?? null) : null,
    [components, selectedId]
  );
  const selfLockoutRisk = removeTarget
    ? dotnetComponentMatchesEndpoint(removeTarget, site.endpoint)
    : false;
  const hasFilters = typeFilter !== 'all' || suspiciousOnly || searchTrimmed.length > 0;
  const removeGloballyDisabled = offlineCachedMode || removing;
  const canConfirmRemove = !removing && (!removeTarget?.active_endpoint || forceConfirmed);

  return (
    <div
      className="flex h-full min-h-0 flex-col overflow-hidden bg-background"
      data-testid="dotnet-container-view"
    >
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-3">
        <div className="flex min-w-0 flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold text-foreground">{t('dc.title')}</h2>
            {snapshot && (
              <Badge variant="outline" className="font-mono text-xs">
                {snapshot.container_type}
              </Badge>
            )}
            {snapshot?.server_info && (
              <Badge variant="secondary" className="font-mono text-xs">
                {snapshot.server_info}
              </Badge>
            )}
            {snapshot && (
              <span className="text-xs tabular-nums whitespace-nowrap text-muted-foreground">
                {t('dc.contexts_count', { count: summary.context_count })}
              </span>
            )}
            {snapshot && (
              <span className="text-xs tabular-nums whitespace-nowrap text-muted-foreground">
                {t('dc.duration_ms', { ms: snapshot.duration_ms })}
              </span>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Input
            size="sm"
            aria-label={t('dc.detail_application_path')}
            data-testid="dotnet-container-application-path"
            className="w-36 font-mono text-xs"
            value={applicationPath}
            onChange={(event) => setApplicationPath(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === 'Enter' && !offlineCachedMode) void handleScan();
            }}
          />

          {history.length > 0 && (
            <NativeSelect
              size="sm"
              aria-label={t('dc.history_placeholder')}
              data-testid="dotnet-container-history-select"
              value={activeHistoryId}
              onChange={(event) => handleSelectHistory(event.target.value)}
            >
              <NativeSelectOption value="">{t('dc.history_placeholder')}</NativeSelectOption>
              {history.map((entry) => (
                <NativeSelectOption
                  key={entry.id}
                  value={entry.id}
                  disabled={!entry.has_response && !entry.response}
                >
                  {`${t(historyActionKey(entry))} · ${formatLocalDateTime(entry.created_at)} (${entry.total_count})`}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          )}

          <Button
            size="sm"
            disabled={loading || offlineCachedMode}
            data-testid="dotnet-container-scan-btn"
            onClick={() => void handleScan()}
          >
            {loading ? (
              <Spinner className="size-3" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            {loading ? t('dc.scanning') : t('dc.scan')}
          </Button>
        </div>
      </div>

      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border bg-muted/30 px-4 py-2">
        <div className="flex flex-wrap items-center gap-1" role="group" aria-label={t('dc.title')}>
          {visibleTypes.map((type) => {
            const active = typeFilter === type;
            const count = dotnetContainerTypeCount(snapshot?.summary, type, components);
            return (
              <Button
                key={type}
                type="button"
                size="sm"
                variant={active ? 'default' : 'outline'}
                aria-pressed={active}
                data-testid={`dotnet-container-filter-${type}`}
                onClick={() => setTypeFilter(type)}
              >
                <span>{t(dotnetContainerFilterLabelKey(type))}</span>
                {snapshot && (
                  <span
                    className={cn(
                      'rounded-xs px-1 font-mono text-2xs leading-4 tabular-nums',
                      active
                        ? 'bg-primary-foreground/15 font-semibold text-primary-foreground'
                        : 'bg-muted text-foreground/85'
                    )}
                  >
                    {count}
                  </span>
                )}
              </Button>
            );
          })}
        </div>

        <Button
          type="button"
          size="sm"
          variant={suspiciousOnly ? 'destructive' : 'outline'}
          aria-pressed={suspiciousOnly}
          data-testid="dotnet-container-suspicious-toggle"
          onClick={() => setSuspiciousOnly((value) => !value)}
        >
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} data-icon="inline-start" />
          {t('dc.suspicious_only')}
          {snapshot && <span className="font-mono text-2xs">{summary.suspicious_count}</span>}
        </Button>

        <div className="relative ml-auto min-w-56 flex-1">
          <HugeiconsIcon
            icon={Search01Icon}
            strokeWidth={2}
            className="pointer-events-none absolute top-1/2 left-2 size-4 -translate-y-1/2 text-muted-foreground"
          />
          <Input
            size="sm"
            data-testid="dotnet-container-search-input"
            aria-label={t('dc.search_placeholder')}
            className={cn('pl-8 text-xs', search && 'pr-8')}
            value={search}
            placeholder={t('dc.search_placeholder')}
            onChange={(event) => setSearch(event.target.value)}
          />
          {search && (
            <button
              type="button"
              aria-label={t('dc.clear_search')}
              data-testid="dotnet-container-search-clear"
              onClick={() => setSearch('')}
              className="absolute top-1/2 right-1 inline-flex size-5 -translate-y-1/2 cursor-pointer items-center justify-center rounded-xs text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
            >
              <HugeiconsIcon icon={Cancel01Icon} className="size-3" strokeWidth={2} />
            </button>
          )}
        </div>
      </div>

      <ContextDetailsStrip contexts={snapshot?.contexts ?? []} t={t} />

      {errorInfo &&
        (() => {
          const isSiteConnErr =
            offlineCachedMode ||
            isOfflineError(errorInfo) ||
            errorInfo.category === 'auth_failed' ||
            errorInfo.category === 'script_not_deployed' ||
            errorInfo.category === 'credential_rebind';
          return (
            <div
              className="flex shrink-0 flex-col gap-2 px-4 pt-3"
              data-testid="dotnet-container-error"
            >
              <ErrorFeedbackPanel error={errorInfo} compact onDismiss={() => setErrorInfo(null)} />
              {rollbackGuide && (
                <div
                  className="rounded-md border border-status-warn/40 bg-status-warn/8 px-3 py-2"
                  data-testid="dotnet-container-rollback-guide"
                >
                  <div className="mb-1 text-xs font-medium text-foreground">
                    {t('dc.rollback_guide')}
                  </div>
                  <div className="font-mono text-xs break-all text-muted-foreground select-text">
                    {rollbackGuide}
                  </div>
                </div>
              )}
              <div className="flex flex-wrap items-center gap-2">
                {!offlineCachedMode && (
                  <Button size="sm" variant="outline" onClick={() => void handleScan()}>
                    {t('dc.scan')}
                  </Button>
                )}
                {isSiteConnErr && onReconnect && (
                  <Button size="sm" variant="outline" disabled={reconnecting} onClick={onReconnect}>
                    {t('common.retry')}
                  </Button>
                )}
                {isSiteConnErr && onOpenSettings && (
                  <Button size="sm" variant="ghost" onClick={onOpenSettings}>
                    {t('nav.settings')}
                  </Button>
                )}
              </div>
            </div>
          );
        })()}

      <div className="flex min-h-0 flex-1 overflow-hidden">
        <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
          {!snapshot && !loading && historyLoaded ? (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex min-h-full items-center justify-center p-6"
              padContent={false}
            >
              <EmptyState
                size="card"
                picture={<DiagnosticsWireframe accent={false} locked={offlineCachedMode} />}
                title={offlineCachedMode ? t('dc.empty_title') : t('dc.manual_scan_title')}
                description={
                  offlineCachedMode ? t('dc.empty_cached_desc') : t('dc.manual_scan_desc')
                }
                actions={
                  offlineCachedMode
                    ? undefined
                    : [
                        {
                          label: t('dc.scan'),
                          onClick: () => void handleScan(),
                          variant: 'primary',
                        },
                      ]
                }
              />
            </ScrollArea>
          ) : snapshot && components.length === 0 ? (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex min-h-full items-center justify-center p-6"
              padContent={false}
            >
              <EmptyState
                size="card"
                title={t('dc.empty_title')}
                description={t('dc.no_components_in_snapshot')}
              />
            </ScrollArea>
          ) : filteredComponents.length === 0 && snapshot ? (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="flex min-h-full items-center justify-center p-6"
              padContent={false}
            >
              <EmptyState
                size="card"
                title={t('dc.filtered_empty')}
                actions={
                  hasFilters
                    ? [
                        {
                          label: t('dc.clear_filters'),
                          onClick: () => {
                            setTypeFilter('all');
                            setSuspiciousOnly(false);
                            setSearch('');
                          },
                          variant: 'secondary',
                        },
                      ]
                    : undefined
                }
              />
            </ScrollArea>
          ) : (
            <ScrollArea
              orientation="both"
              className="min-h-0 flex-1"
              viewportRef={viewportCallbackRef}
              viewportClassName="pr-4 pb-4"
              viewportProps={{ 'data-testid': 'dotnet-container-table-scroll' }}
            >
              <Table className="min-w-[760px] table-fixed" containerClassName="overflow-visible">
                <colgroup>
                  <col style={{ width: '168px' }} />
                  <col style={{ width: 'calc((100% - 336px) * 0.34)' }} />
                  <col style={{ width: 'calc((100% - 336px) * 0.25)' }} />
                  <col style={{ width: 'calc((100% - 336px) * 0.41)' }} />
                  <col style={{ width: '168px' }} />
                </colgroup>
                <TableHeader className="sticky top-0 z-10 bg-background/95 backdrop-blur-xs">
                  <TableRow>
                    <TableHead>{t('dc.col_type')}</TableHead>
                    <TableHead>{t('dc.col_name')}</TableHead>
                    <TableHead>{t('dc.col_mappings')}</TableHead>
                    <TableHead>{t('dc.col_origin')}</TableHead>
                    <TableHead align="end">{t('dc.col_actions')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody ref={tbodyRef}>
                  {virtualLayout.topSpacerHeight > 0 && (
                    <tr aria-hidden="true" style={{ height: `${virtualLayout.topSpacerHeight}px` }}>
                      <td colSpan={5} className="border-0 p-0" />
                    </tr>
                  )}
                  {renderedComponents.map((component) => (
                    <DotNetContainerTableRow
                      key={component.id}
                      component={component}
                      active={selectedId === component.id}
                      removeDisabled={removeGloballyDisabled}
                      t={t}
                      onSelect={setSelectedId}
                      onRequestRemove={handleRequestRemove}
                    />
                  ))}
                  {virtualLayout.bottomSpacerHeight > 0 && (
                    <tr
                      aria-hidden="true"
                      style={{ height: `${virtualLayout.bottomSpacerHeight}px` }}
                    >
                      <td colSpan={5} className="border-0 p-0" />
                    </tr>
                  )}
                </TableBody>
              </Table>
            </ScrollArea>
          )}
        </div>

        {selectedComponent && (
          <aside
            className="flex min-h-0 w-80 shrink-0 flex-col overflow-hidden border-l border-border bg-card lg:w-96"
            data-testid="dotnet-container-detail-aside"
          >
            <div className="flex shrink-0 items-center justify-between gap-2 border-b border-border/60 px-4 py-3">
              <div className="flex items-center gap-2">
                <HugeiconsIcon
                  icon={Database01Icon}
                  strokeWidth={2}
                  className="size-4 text-muted-foreground"
                />
                <h3 className="text-sm font-semibold text-foreground">{t('dc.detail_title')}</h3>
              </div>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label={t('dc.detail_close')}
                onClick={() => setSelectedId('')}
              >
                <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} />
              </Button>
            </div>

            <ScrollArea className="min-h-0 flex-1" viewportClassName="flex flex-col gap-2 p-4">
              <div className="flex flex-wrap items-center gap-1 border-b border-border/60 pb-2">
                <Badge variant={dotnetTypeBadgeVariant(selectedComponent.type)}>
                  {t(`dc.type_${selectedComponent.type}`)}
                </Badge>
                {selectedComponent.suspicious && (
                  <Badge variant="destructive">{t('dc.suspicious_only')}</Badge>
                )}
                {selectedComponent.active_endpoint && (
                  <Badge variant="secondary">{t('dc.active_endpoint')}</Badge>
                )}
              </div>
              <ContainerDetailRow
                label={t('dc.detail_display_name')}
                value={selectedComponent.name || t('dc.detail_none')}
                onCopy={
                  selectedComponent.name ? () => void handleCopy(selectedComponent.name) : undefined
                }
                copyLabel={t('dc.copy')}
              />
              <ContainerDetailRow
                label={t('dc.detail_class_name')}
                value={selectedComponent.class_name || t('dc.detail_none')}
                onCopy={
                  selectedComponent.class_name
                    ? () => void handleCopy(selectedComponent.class_name)
                    : undefined
                }
                copyLabel={t('dc.copy')}
              />
              <ContainerDetailRow
                label={t('dc.detail_assembly_name')}
                value={selectedComponent.assembly_name || t('dc.detail_none')}
                onCopy={
                  selectedComponent.assembly_name
                    ? () => void handleCopy(selectedComponent.assembly_name || '')
                    : undefined
                }
                copyLabel={t('dc.copy')}
              />
              <ContainerDetailRow
                label={t('dc.detail_assembly_path')}
                value={selectedComponent.assembly_path || t('dc.detail_none')}
                onCopy={
                  selectedComponent.assembly_path
                    ? () => void handleCopy(selectedComponent.assembly_path || '')
                    : undefined
                }
                copyLabel={t('dc.copy')}
              />
              <ContainerDetailRow
                label={t('dc.detail_application_path')}
                value={selectedComponent.application_path}
              />
              <ContainerDetailRow label={t('dc.detail_scope')} value={selectedComponent.scope} />
              <ContainerDetailRow
                label={t('dc.detail_order')}
                value={String(selectedComponent.order)}
              />
              <ContainerDetailRow
                label={t('dc.detail_declared')}
                value={selectedComponent.declared ? t('dc.detail_yes') : t('dc.detail_no')}
              />
              <ContainerDetailRow
                label={t('dc.detail_runtime_registered')}
                value={
                  selectedComponent.runtime_registered ? t('dc.detail_yes') : t('dc.detail_no')
                }
              />
              <ContainerDetailRow
                label={t('dc.detail_assembly_on_disk')}
                value={selectedComponent.assembly_on_disk ? t('dc.detail_yes') : t('dc.detail_no')}
              />
              <ContainerDetailRow
                label={t('dc.detail_dynamic')}
                value={selectedComponent.is_dynamic ? t('dc.detail_yes') : t('dc.detail_no')}
              />
              <ContainerDetailRow
                label={t('dc.detail_removal_mode')}
                value={selectedComponent.removal_mode}
              />
              <ContainerDetailRow
                label={t('dc.detail_active_endpoint')}
                value={selectedComponent.active_endpoint ? t('dc.detail_yes') : t('dc.detail_no')}
              />
              {selectedComponent.url_pattern && (
                <ContainerDetailRow
                  label={t('dc.detail_url_pattern')}
                  value={selectedComponent.url_pattern}
                />
              )}
              {selectedComponent.route_pattern && (
                <ContainerDetailRow
                  label={t('dc.detail_route_pattern')}
                  value={selectedComponent.route_pattern}
                />
              )}
              {(selectedComponent.http_methods?.length ?? 0) > 0 && (
                <ContainerDetailList
                  label={t('dc.detail_http_methods')}
                  items={selectedComponent.http_methods ?? []}
                />
              )}
              {(selectedComponent.anomaly_reasons?.length ?? 0) > 0 && (
                <ContainerDetailList
                  label={t('dc.detail_anomalies')}
                  items={(selectedComponent.anomaly_reasons ?? []).map((reason) => {
                    const key = dotnetContainerReasonLabelKey(reason);
                    return key ? t(key) : reason;
                  })}
                />
              )}
            </ScrollArea>
          </aside>
        )}
      </div>

      <AlertDialog
        open={Boolean(removeTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setRemoveTarget(null);
            setForceConfirmed(false);
          }
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {removeTarget?.removal_mode === 'disable'
                ? t('dc.confirm_title_disable')
                : t('dc.confirm_title_remove')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {removeTarget
                ? t(
                    removeTarget.removal_mode === 'disable'
                      ? 'dc.confirm_desc_disable'
                      : 'dc.confirm_desc_remove',
                    { type: t(`dc.type_${removeTarget.type}`) }
                  )
                : ''}
            </AlertDialogDescription>
          </AlertDialogHeader>

          {removeTarget && (
            <div className="flex flex-col gap-2 rounded-md border border-border bg-muted/40 p-3 font-mono text-xs">
              <div className="break-all">
                {`${t(`dc.type_${removeTarget.type}`)} · ${removeTarget.application_path} (${removeTarget.scope})`}
              </div>
              <div className="break-all font-semibold text-foreground">
                {removeTarget.name || removeTarget.class_name}
              </div>
              <div className="break-all text-muted-foreground">{removeTarget.class_name}</div>
              {selfLockoutRisk && (
                <div className="rounded-md border border-destructive/50 bg-destructive/10 p-2 font-sans text-xs text-destructive">
                  {t('dc.confirm_self_lockout', { path: site.endpoint || '/' })}
                </div>
              )}
              {removeTarget.active_endpoint && (
                <div className="flex flex-col gap-2 rounded-md border border-destructive/50 bg-destructive/10 p-2 font-sans text-xs text-destructive">
                  <div>{t('dc.confirm_force_hint')}</div>
                  <label className="flex items-start gap-2">
                    <Checkbox
                      checked={forceConfirmed}
                      onCheckedChange={(checked) => setForceConfirmed(checked)}
                      disabled={removing}
                      data-testid="dotnet-container-confirm-force"
                    />
                    <span>{t('dc.confirm_force_checkbox')}</span>
                  </label>
                </div>
              )}
            </div>
          )}

          <AlertDialogFooter>
            <AlertDialogCancel disabled={removing}>{t('dc.confirm_cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={!canConfirmRemove}
              data-testid="dotnet-container-confirm-action"
              onClick={(event) => {
                event.preventDefault();
                void handleConfirmRemove();
              }}
            >
              {removing
                ? t('dc.removing')
                : removeTarget?.removal_mode === 'disable'
                  ? t('dc.confirm_action_disable')
                  : t('dc.confirm_action_remove')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
