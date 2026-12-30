import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArrowDataTransferHorizontalIcon,
  Cancel01Icon,
  CodeIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  PlayIcon,
  PlusSignIcon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { ApiError, api, classifyError, formatErrorHint } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { RelayInputsEditor } from '@/components/relay-pipelines/RelayInputsEditor';
import { RelayStepEditor } from '@/components/relay-pipelines/RelayStepEditor';
import { RelayTestRunPanel } from '@/components/relay-pipelines/RelayTestRunPanel';
import {
  cloneRelayPipeline,
  createBlankRelayPipeline,
  formatIntCSV,
  formatStringCSV,
  parseIntCSV,
  parseRelayPipelineJSON,
  parseStringCSV,
  serializeRelayPipeline,
  suggestRelayCloneName,
} from '@/components/relay-pipelines/relayPipelineUtils';
import { Alert, AlertAction, AlertDescription } from '@/components/ui/alert';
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
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea, scrollElementIntoViewport } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedAction, useDelayedLoading } from '@/hooks/useDelayedLoading';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import type { RelayConcurrency, RelayPipelineSpec, RelayRetryPolicySpec, Site } from '@/types';

interface Props {
  sites: Site[];
  onRefreshSites?: () => Promise<void>;
}

export const RelayPipelinesView: React.FC<Props> = ({ sites, onRefreshSites }) => {
  const { t, locale } = useI18n();

  const [pipelines, setPipelines] = useState<RelayPipelineSpec[]>([]);
  const [loading, setLoading] = useState(true);
  const [selectedId, setSelectedId] = useState('');
  const [concurrencyFilter, setConcurrencyFilter] = useState<'all' | RelayConcurrency>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [error, setError] = useState('');
  const [errorRaw, setErrorRaw] = useState<unknown>(null);

  const listScrollRef = useRef<HTMLDivElement | null>(null);
  const detailScrollRef = useRef<HTMLDivElement | null>(null);
  const pendingScrollCardIdRef = useRef<string | null>(null);
  const selectedIdRef = useRef(selectedId);
  selectedIdRef.current = selectedId;

  // Editor state
  const [editMode, setEditMode] = useState<'visual' | 'json'>('visual');
  const [draft, setDraft] = useState<RelayPipelineSpec | null>(null);
  const [rawJSON, setRawJSON] = useState('');
  const [lastValidJSON, setLastValidJSON] = useState('');
  const [jsonError, setJsonError] = useState('');
  const [testPanelOpen, setTestPanelOpen] = useState(false);

  // Actions state
  const [savingAction, setSavingAction] = useState<'none' | 'save' | 'create' | 'import'>('none');
  const [deleting, setDeleting] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<RelayPipelineSpec | null>(null);
  const [pendingSelectPipeline, setPendingSelectPipeline] = useState<RelayPipelineSpec | null>(
    null
  );

  // Create / Clone dialog
  const [nameDialogMode, setNameDialogMode] = useState<'none' | 'create' | 'clone'>('none');
  const [cloneSource, setCloneSource] = useState<RelayPipelineSpec | null>(null);
  const [dialogName, setDialogName] = useState('');
  const [dialogDesc, setDialogDesc] = useState('');
  const [dialogError, setDialogError] = useState('');
  const dialogNameInputRef = useRef<HTMLInputElement>(null);

  // Import JSON dialog
  const [importOpen, setImportOpen] = useState(false);
  const [importRaw, setImportRaw] = useState('');
  const [importError, setImportError] = useState('');

  const showRefreshSpin = useDelayedLoading(loading);
  const showSavingSpinner = useDelayedAction(savingAction, 'none');
  const showDeletingSpinner = useDelayedLoading(deleting);

  const classifiedError = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  const siteRefCountByPipelineId = useMemo(() => {
    const counts = new Map<string, number>();
    for (const s of sites) {
      const pid = s.relay_pipeline_id || s.relay_pipeline?.id;
      if (!pid) continue;
      counts.set(pid, (counts.get(pid) || 0) + 1);
    }
    return counts;
  }, [sites]);

  const getBoundSiteCount = useCallback(
    (pipeline: RelayPipelineSpec) =>
      Math.max(pipeline.site_count || 0, siteRefCountByPipelineId.get(pipeline.id) || 0),
    [siteRefCountByPipelineId]
  );

  const selectedPipeline = useMemo(
    () => pipelines.find((p) => p.id === selectedId) || null,
    [pipelines, selectedId]
  );

  const isSelectedReadOnly = Boolean(selectedPipeline?.is_builtin);
  const selectedBoundCount = selectedPipeline ? getBoundSiteCount(selectedPipeline) : 0;

  const isDirty = useMemo(() => {
    if (!selectedPipeline || isSelectedReadOnly) return false;
    return rawJSON !== serializeRelayPipeline(selectedPipeline);
  }, [selectedPipeline, isSelectedReadOnly, rawJSON]);

  const loadEditorFromPipeline = useCallback((pipeline: RelayPipelineSpec | null) => {
    if (!pipeline) {
      setDraft(null);
      setRawJSON('');
      setLastValidJSON('');
      setJsonError('');
      return;
    }
    const serialized = serializeRelayPipeline(pipeline);
    setDraft(JSON.parse(serialized) as RelayPipelineSpec);
    setRawJSON(serialized);
    setLastValidJSON(serialized);
    setJsonError('');
  }, []);

  const loadPipelines = useCallback(
    async (preferId?: string) => {
      setLoading(true);
      setError('');
      setErrorRaw(null);
      try {
        const res = await api.listRelayPipelines();
        const list = res.relay_pipelines || [];
        setPipelines(list);
        const targetId = preferId || selectedIdRef.current;
        const found = list.find((p) => p.id === targetId) || list[0] || null;
        setSelectedId(found?.id || '');
        loadEditorFromPipeline(found);
      } catch (err) {
        setErrorRaw(err);
        setError(formatErrorHint(err));
      } finally {
        setLoading(false);
      }
    },
    [loadEditorFromPipeline]
  );

  useEffect(() => {
    void loadPipelines();
  }, [loadPipelines]);

  const normalizedQuery = searchQuery.trim().toLowerCase();
  const visiblePipelines = useMemo(() => {
    return pipelines.filter((item) => {
      if (concurrencyFilter !== 'all' && item.concurrency !== concurrencyFilter) {
        return false;
      }
      if (!normalizedQuery) return true;
      const haystack = [item.name, item.description || '', item.id, item.concurrency]
        .join(' ')
        .toLowerCase();
      return haystack.includes(normalizedQuery);
    });
  }, [pipelines, concurrencyFilter, normalizedQuery]);

  const builtinPipelines = useMemo(
    () => visiblePipelines.filter((item) => item.is_builtin),
    [visiblePipelines]
  );
  const customPipelines = useMemo(
    () => visiblePipelines.filter((item) => !item.is_builtin),
    [visiblePipelines]
  );

  const isFiltered = Boolean(normalizedQuery) || concurrencyFilter !== 'all';

  useEffect(() => {
    if (loading || pipelines.length === 0 || isDirty || visiblePipelines.length === 0) return;
    if (!selectedPipeline || !visiblePipelines.some((p) => p.id === selectedPipeline.id)) {
      const first = visiblePipelines[0];
      setSelectedId(first.id);
      setError('');
      setEditMode('visual');
      loadEditorFromPipeline(first);
    }
  }, [
    loading,
    pipelines.length,
    isDirty,
    selectedPipeline,
    visiblePipelines,
    loadEditorFromPipeline,
  ]);

  useEffect(() => {
    if (detailScrollRef.current) {
      detailScrollRef.current.scrollTop = 0;
    }
  }, [selectedId]);

  useEffect(() => {
    const targetId = pendingScrollCardIdRef.current;
    if (!targetId || selectedId !== targetId) return;
    pendingScrollCardIdRef.current = null;
    const listEl = listScrollRef.current;
    if (!listEl) return;
    const escapedId =
      typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
        ? CSS.escape(targetId)
        : targetId;
    const cardEl = listEl.querySelector<HTMLElement>(
      `[data-testid="relay-pipeline-card-${escapedId}"]`
    );
    if (cardEl) {
      scrollElementIntoViewport(listEl, cardEl, { targetFraction: 0.3, durationMs: 220 });
    }
  }, [selectedId, pipelines]);

  function commitSelectPipeline(pipeline: RelayPipelineSpec) {
    setSelectedId(pipeline.id);
    setError('');
    setEditMode('visual');
    loadEditorFromPipeline(pipeline);
  }

  function handleSelectPipeline(pipeline: RelayPipelineSpec) {
    if (pipeline.id === selectedId) return;
    if (isDirty) {
      setPendingSelectPipeline(pipeline);
      return;
    }
    commitSelectPipeline(pipeline);
  }

  function updateDraft(next: RelayPipelineSpec) {
    const serialized = serializeRelayPipeline(next);
    setDraft(next);
    setRawJSON(serialized);
    setLastValidJSON(serialized);
    setJsonError('');
  }

  function updateRetryPolicy(patch: Partial<RelayRetryPolicySpec>) {
    if (!draft) return;
    const merged: RelayRetryPolicySpec = {
      ...draft.retry_policy,
      ...patch,
    };
    const isEmpty =
      (!merged.on_status || merged.on_status.length === 0) &&
      (!merged.on_body_contains || merged.on_body_contains.length === 0) &&
      !merged.max_retries &&
      !merged.backoff_ms;
    updateDraft({
      ...draft,
      retry_policy: isEmpty ? undefined : merged,
    });
  }

  function handleChangeRawJSON(nextRaw: string) {
    setRawJSON(nextRaw);
    if (!nextRaw.trim()) {
      setJsonError(t('relay.json_empty_error'));
      return;
    }
    try {
      const parsed = parseRelayPipelineJSON(nextRaw);
      const preserved: RelayPipelineSpec = {
        ...parsed,
        id: selectedPipeline?.id || parsed.id,
        is_builtin: selectedPipeline?.is_builtin ?? parsed.is_builtin,
      };
      setDraft(preserved);
      setLastValidJSON(nextRaw);
      setJsonError('');
    } catch (err) {
      setJsonError(err instanceof Error ? err.message : String(err));
    }
  }

  function handleFormatJSON() {
    if (!draft || jsonError) return;
    const formatted = serializeRelayPipeline(draft);
    setRawJSON(formatted);
    setLastValidJSON(formatted);
  }

  function handleResetJSON() {
    setRawJSON(lastValidJSON);
    setJsonError('');
    try {
      setDraft(parseRelayPipelineJSON(lastValidJSON));
    } catch {
      // keep existing draft
    }
  }

  async function handleExportJSON() {
    const target = draft || selectedPipeline;
    if (!target) return;
    const ok = await copyText(serializeRelayPipeline(target));
    if (ok) {
      pushToast(t('relay.toast_exported', { name: target.name }), 'success');
    }
  }

  async function handleSaveCustom() {
    if (!selectedPipeline || selectedPipeline.is_builtin || !draft || jsonError) return;
    if (!draft.name.trim()) {
      setError(t('relay.name_required'));
      return;
    }
    setSavingAction('save');
    setError('');
    try {
      const payload: RelayPipelineSpec = {
        ...draft,
        id: selectedPipeline.id,
        name: draft.name.trim(),
        description: draft.description?.trim() || undefined,
        is_builtin: false,
      };
      const res = await api.updateRelayPipeline(selectedPipeline.id, payload);
      const updated = res.relay_pipeline;
      setPipelines((prev) => prev.map((item) => (item.id === updated.id ? updated : item)));
      loadEditorFromPipeline(updated);
      pushToast(t('relay.toast_saved', { name: updated.name }), 'success');
      if (onRefreshSites) await onRefreshSites();
    } catch (err) {
      setError(formatErrorHint(err));
    } finally {
      setSavingAction('none');
    }
  }

  function openCreateDialog() {
    setNameDialogMode('create');
    setCloneSource(null);
    setDialogName('');
    setDialogDesc('');
    setDialogError('');
  }

  function openCloneDialog(source: RelayPipelineSpec) {
    setNameDialogMode('clone');
    setCloneSource(source);
    setDialogName(
      suggestRelayCloneName(
        source.name,
        t('relay.clone_suffix'),
        pipelines.map((item) => item.name)
      )
    );
    setDialogDesc(source.description || '');
    setDialogError('');
  }

  async function handleNameDialogSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!dialogName.trim()) return;
    setSavingAction('create');
    setDialogError('');
    try {
      const payload =
        nameDialogMode === 'clone' && cloneSource
          ? cloneRelayPipeline(cloneSource, dialogName, dialogDesc)
          : createBlankRelayPipeline(dialogName, dialogDesc);
      const res = await api.createRelayPipeline(payload);
      const created = res.relay_pipeline;
      pendingScrollCardIdRef.current = created.id;
      setPipelines((prev) => [...prev.filter((item) => item.id !== created.id), created]);
      setSelectedId(created.id);
      setEditMode('visual');
      loadEditorFromPipeline(created);
      setNameDialogMode('none');
      pushToast(t('relay.toast_created', { name: created.name }), 'success');
    } catch (err) {
      setDialogError(formatErrorHint(err));
    } finally {
      setSavingAction('none');
    }
  }

  async function handleImportSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!importRaw.trim()) {
      setImportError(t('relay.json_empty_error'));
      return;
    }
    let parsed: RelayPipelineSpec;
    try {
      parsed = parseRelayPipelineJSON(importRaw);
    } catch (err) {
      setImportError(err instanceof Error ? err.message : String(err));
      return;
    }
    setSavingAction('import');
    setImportError('');
    try {
      const payload: RelayPipelineSpec = {
        ...parsed,
        is_builtin: false,
      };
      const res = await api.importRelayPipeline(payload);
      const imported = res.relay_pipeline;
      pendingScrollCardIdRef.current = imported.id;
      await loadPipelines(imported.id);
      setImportOpen(false);
      setImportRaw('');
      pushToast(t('relay.toast_imported', { name: imported.name }), 'success');
    } catch (err) {
      setImportError(formatErrorHint(err));
    } finally {
      setSavingAction('none');
    }
  }

  async function handleConfirmDelete() {
    if (!deleteTarget || deleteTarget.is_builtin) return;
    const target = deleteTarget;
    setDeleting(true);
    setError('');
    try {
      await api.deleteRelayPipeline(target.id);
      const remaining = pipelines.filter((p) => p.id !== target.id);
      setPipelines(remaining);
      setDeleteTarget(null);
      if (selectedId === target.id) {
        const next = remaining[0] || null;
        setSelectedId(next?.id || '');
        loadEditorFromPipeline(next);
      }
      pushToast(t('relay.toast_deleted', { name: target.name }), 'info');
      if (onRefreshSites) await onRefreshSites();
    } catch (err) {
      setDeleteTarget(null);
      if (err instanceof ApiError && err.code === 'relay_pipeline_in_use') {
        const msg = t('relay.error_in_use', { name: target.name });
        setError(msg);
        pushToast(msg, 'error');
      } else {
        const msg = formatErrorHint(err);
        setError(msg);
        pushToast(msg, 'error');
      }
    } finally {
      setDeleting(false);
    }
  }

  function renderPipelineCard(pipeline: RelayPipelineSpec) {
    const active = pipeline.id === selectedId;
    const boundCount = getBoundSiteCount(pipeline);
    const preCount = pipeline.pre_request?.length || 0;
    const postCount = pipeline.post_response?.length || 0;

    return (
      <div
        key={pipeline.id}
        role="button"
        tabIndex={0}
        aria-current={active ? 'true' : undefined}
        data-testid={`relay-pipeline-card-${pipeline.id}`}
        onClick={() => handleSelectPipeline(pipeline)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            handleSelectPipeline(pipeline);
          }
        }}
        className={cn(
          'flex cursor-pointer flex-col gap-2 rounded-xl border p-3 text-start transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
          active
            ? 'border-primary bg-primary/5'
            : 'border-border/70 bg-card hover:border-border hover:bg-muted/30'
        )}
      >
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2">
            <TruncatedTooltip
              focusable={false}
              className="text-xs font-semibold text-foreground"
              content={pipeline.name}
            >
              {pipeline.name}
            </TruncatedTooltip>
            <Badge variant={pipeline.is_builtin ? 'secondary' : 'info'}>
              {pipeline.is_builtin ? t('relay.builtin_badge') : t('relay.custom_badge')}
            </Badge>
          </div>
          <span
            className={cn(
              'shrink-0 font-mono text-3xs tabular-nums',
              boundCount > 0 ? 'font-medium text-foreground' : 'text-muted-foreground'
            )}
          >
            {t('relay.bound_sites_count', { count: boundCount })}
          </span>
        </div>

        {pipeline.description && (
          <TruncatedTooltip
            as="p"
            focusable={false}
            className="text-2xs text-muted-foreground"
            content={pipeline.description}
          >
            {pipeline.description}
          </TruncatedTooltip>
        )}

        <div className="flex items-center justify-between gap-2">
          <Badge variant={pipeline.concurrency === 'serial' ? 'warning' : 'outline'}>
            {pipeline.concurrency === 'serial'
              ? t('relay.concurrency_serial')
              : t('relay.concurrency_independent')}
          </Badge>
          <span className="font-mono text-3xs tabular-nums text-muted-foreground">
            {t('relay.step_counts_summary', { pre: preCount, post: postCount })}
          </span>
        </div>
      </div>
    );
  }

  const workingPipeline = draft || selectedPipeline;

  return (
    <div
      className="flex h-full min-h-0 flex-1 flex-col overflow-hidden"
      data-testid="relay-pipelines-view"
    >
      {loading && pipelines.length === 0 ? (
        <div
          className="grid h-full min-h-0 flex-1 grid-cols-1 gap-4 lg:grid-cols-[336px_minmax(0,1fr)] lg:gap-6 xl:grid-cols-[360px_minmax(0,1fr)]"
          data-testid="relay-loading-skeleton"
        >
          <div className="flex flex-col gap-3 lg:border-r lg:border-border/70 lg:pr-4">
            <Skeleton className="h-8 w-full rounded-md" />
            <Skeleton className="h-8 w-full rounded-md" />
            {[0, 1, 2, 3].map((idx) => (
              <Skeleton key={idx} className="h-20 w-full rounded-xl" />
            ))}
          </div>
          <div className="flex min-w-0 flex-col gap-4">
            <Skeleton className="h-8 w-64 rounded-md" />
            <Skeleton className="h-32 w-full rounded-xl" />
            <Skeleton className="h-64 w-full rounded-xl" />
          </div>
        </div>
      ) : classifiedError && pipelines.length === 0 ? (
        <FailedState
          size="page"
          error={classifiedError}
          title={t('relay.load_failed')}
          reassurance={t('relay.load_failed_safe')}
          onRetry={() => void loadPipelines()}
          retrying={loading}
        />
      ) : (
        <div className="grid h-full min-h-0 flex-1 grid-cols-1 grid-rows-[minmax(168px,34%)_minmax(0,1fr)] gap-4 overflow-hidden lg:grid-cols-[336px_minmax(0,1fr)] lg:grid-rows-1 lg:gap-6 xl:grid-cols-[360px_minmax(0,1fr)]">
          {/* Left Library Column */}
          <div className="flex min-h-0 flex-col overflow-hidden border-b border-border/70 pb-3 lg:border-r lg:border-b-0 lg:pr-4 lg:pb-0">
            <div className="flex shrink-0 flex-col gap-2 border-b border-border/60 pb-3">
              <div className="flex min-h-8 items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2">
                  <h2 className="flex min-w-0 items-center gap-2 font-heading text-sm font-semibold text-foreground">
                    <HugeiconsIcon
                      icon={ArrowDataTransferHorizontalIcon}
                      strokeWidth={2}
                      className="size-4 shrink-0 text-primary"
                    />
                    <span className="truncate">
                      <ZhHeadingText>{t('relay.library_title')}</ZhHeadingText>
                    </span>
                  </h2>
                  <Badge variant="secondary" className="font-mono text-2xs tabular-nums">
                    {isFiltered
                      ? `${visiblePipelines.length}/${pipelines.length}`
                      : pipelines.length}
                  </Badge>
                </div>

                <TooltipGroup
                  tight
                  side="bottom"
                  sideOffset={4}
                  className="flex shrink-0 items-center gap-1"
                >
                  <TooltipLabel content={t('common.refresh')} side="bottom">
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      aria-label={t('common.refresh')}
                      data-testid="relay-pipeline-refresh-btn"
                      disabled={loading}
                      onClick={() => void loadPipelines()}
                    >
                      <HugeiconsIcon
                        icon={RefreshIcon}
                        strokeWidth={2}
                        className={cn(showRefreshSpin && 'animate-spin')}
                      />
                    </Button>
                  </TooltipLabel>
                  <TooltipLabel content={t('relay.import_json')} side="bottom">
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      aria-label={t('relay.import_json')}
                      data-testid="relay-pipeline-import-btn"
                      onClick={() => {
                        setImportRaw('');
                        setImportError('');
                        setImportOpen(true);
                      }}
                    >
                      <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
                    </Button>
                  </TooltipLabel>
                  <TooltipLabel content={t('relay.new_pipeline')} side="bottom">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      aria-label={t('relay.new_pipeline')}
                      data-testid="relay-pipeline-new-btn"
                      onClick={openCreateDialog}
                    >
                      <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
                      {t('nav.new')}
                    </Button>
                  </TooltipLabel>
                </TooltipGroup>
              </div>

              <div className="grid grid-cols-[minmax(0,1fr)_136px] items-center gap-2">
                <div className="relative min-w-0">
                  <HugeiconsIcon
                    icon={Search01Icon}
                    strokeWidth={2}
                    className="pointer-events-none absolute top-1/2 left-2 size-4 -translate-y-1/2 text-muted-foreground"
                  />
                  <Input
                    size="sm"
                    value={searchQuery}
                    onChange={(e) => setSearchQuery(e.target.value)}
                    placeholder={t('relay.search_placeholder')}
                    aria-label={t('relay.search_placeholder')}
                    data-testid="relay-library-search-input"
                    className={cn('pl-8 text-xs', searchQuery && 'pr-8')}
                  />
                  {searchQuery && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={t('common.clear')}
                      onClick={() => setSearchQuery('')}
                      className="absolute inset-y-0 right-1 my-auto rounded-sm text-muted-foreground hover:bg-transparent hover:text-foreground"
                    >
                      <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                    </Button>
                  )}
                </div>

                <NativeSelect
                  size="sm"
                  className="w-full"
                  aria-label={t('relay.concurrency_filter_aria')}
                  value={concurrencyFilter}
                  onChange={(e) => setConcurrencyFilter(e.target.value as 'all' | RelayConcurrency)}
                >
                  <NativeSelectOption value="all">{t('relay.filter_all')}</NativeSelectOption>
                  <NativeSelectOption value="serial">
                    {t('relay.concurrency_serial')}
                  </NativeSelectOption>
                  <NativeSelectOption value="independent">
                    {t('relay.concurrency_independent')}
                  </NativeSelectOption>
                </NativeSelect>
              </div>
            </div>

            <ScrollArea
              className="min-h-0 flex-1"
              viewportRef={listScrollRef}
              groupSelector="[data-scroll-group]"
              viewportClassName="flex flex-col gap-4 pt-3 pr-4 pb-6"
              viewportProps={{ 'data-testid': 'relay-library-scroll' }}
            >
              {builtinPipelines.length > 0 && (
                <section
                  data-scroll-group={t('relay.group_builtin')}
                  className="flex flex-col gap-2"
                >
                  <div className="flex items-center justify-between gap-2 px-1">
                    <h3 className="text-2xs font-semibold text-muted-foreground">
                      <ZhHeadingText>{t('relay.group_builtin')}</ZhHeadingText>
                    </h3>
                    <span className="font-mono text-3xs tabular-nums text-muted-foreground">
                      {builtinPipelines.length}
                    </span>
                  </div>
                  <div className="flex flex-col gap-2">
                    {builtinPipelines.map(renderPipelineCard)}
                  </div>
                </section>
              )}

              {customPipelines.length > 0 && (
                <section
                  data-scroll-group={t('relay.group_custom')}
                  className="flex flex-col gap-2"
                >
                  <div className="flex items-center justify-between gap-2 px-1">
                    <h3 className="text-2xs font-semibold text-muted-foreground">
                      <ZhHeadingText>{t('relay.group_custom')}</ZhHeadingText>
                    </h3>
                    <span className="font-mono text-3xs tabular-nums text-muted-foreground">
                      {customPipelines.length}
                    </span>
                  </div>
                  <div className="flex flex-col gap-2">
                    {customPipelines.map(renderPipelineCard)}
                  </div>
                </section>
              )}

              {visiblePipelines.length === 0 && (
                <EmptyState
                  size="card"
                  announce
                  icon={{ name: 'search', tone: 'accent' }}
                  title={t('relay.empty_filtered_title')}
                  description={t('relay.empty_filtered_desc')}
                  actions={
                    isFiltered
                      ? [
                          {
                            label: t('common.reset_filters'),
                            onClick: () => {
                              setSearchQuery('');
                              setConcurrencyFilter('all');
                            },
                            variant: 'secondary',
                          },
                        ]
                      : undefined
                  }
                />
              )}
            </ScrollArea>
          </div>

          {/* Right Editor Workspace */}
          <div className="flex min-h-0 min-w-0 flex-col overflow-hidden">
            {!selectedPipeline || !workingPipeline ? (
              <EmptyState
                size="page"
                icon={{ name: 'puzzle', tone: 'neutral' }}
                title={t('relay.select_hint')}
                description={t('relay.subtitle')}
              />
            ) : (
              <>
                <div className="flex shrink-0 flex-col gap-3 border-b border-border/70 pb-3">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="flex max-w-full min-w-0 flex-col gap-1">
                      <div className="flex min-h-8 min-w-0 flex-wrap items-center gap-2">
                        <TruncatedTooltip
                          as="h3"
                          className="max-w-full font-heading text-sm font-semibold text-foreground"
                          content={selectedPipeline.name}
                        >
                          {selectedPipeline.name}
                        </TruncatedTooltip>
                        <Badge variant={selectedPipeline.is_builtin ? 'secondary' : 'info'}>
                          {selectedPipeline.is_builtin
                            ? t('relay.builtin_badge')
                            : t('relay.custom_badge')}
                        </Badge>
                        <Badge
                          variant={workingPipeline.concurrency === 'serial' ? 'warning' : 'outline'}
                        >
                          {workingPipeline.concurrency === 'serial'
                            ? t('relay.concurrency_serial')
                            : t('relay.concurrency_independent')}
                        </Badge>
                        {selectedBoundCount > 0 && (
                          <Badge variant="outline">
                            {t('relay.bound_sites_count', { count: selectedBoundCount })}
                          </Badge>
                        )}
                        {isDirty && <Badge variant="warning">{t('tp.unsaved_badge')}</Badge>}
                      </div>
                      {selectedPipeline.is_builtin && selectedPipeline.description && (
                        <p className="max-w-prose text-2xs leading-relaxed font-prose text-muted-foreground">
                          {selectedPipeline.description}
                        </p>
                      )}
                    </div>

                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      {selectedPipeline.is_builtin ? (
                        <Button
                          type="button"
                          size="sm"
                          data-testid="relay-pipeline-clone-btn"
                          onClick={() => openCloneDialog(workingPipeline)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('relay.clone_to_customize')}
                        </Button>
                      ) : (
                        <>
                          <Button
                            type="button"
                            size="sm"
                            data-testid="relay-pipeline-save-btn"
                            disabled={
                              savingAction === 'save' ||
                              Boolean(jsonError) ||
                              !workingPipeline.name.trim()
                            }
                            onClick={() => void handleSaveCustom()}
                          >
                            {showSavingSpinner === 'save' && <Spinner data-icon="inline-start" />}
                            {t('tp.save_changes')}
                          </Button>
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            data-testid="relay-pipeline-clone-btn"
                            onClick={() => openCloneDialog(workingPipeline)}
                          >
                            <HugeiconsIcon
                              icon={Copy01Icon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('common.clone')}
                          </Button>
                        </>
                      )}

                      <Button
                        type="button"
                        size="sm"
                        variant={testPanelOpen ? 'secondary' : 'outline'}
                        data-testid="relay-pipeline-test-btn"
                        disabled={Boolean(jsonError)}
                        onClick={() => setTestPanelOpen((v) => !v)}
                      >
                        <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                        {t('relay.test_run_toggle')}
                      </Button>

                      <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        data-testid="relay-pipeline-export-btn"
                        disabled={Boolean(jsonError)}
                        onClick={() => void handleExportJSON()}
                      >
                        <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                        {t('relay.export_json')}
                      </Button>

                      <DisabledTooltipWrapper
                        reason={
                          selectedPipeline.is_builtin ? t('relay.builtin_cannot_delete') : undefined
                        }
                      >
                        <Button
                          type="button"
                          size="sm"
                          variant="destructive-ghost"
                          data-testid="relay-pipeline-delete-btn"
                          disabled={selectedPipeline.is_builtin || deleting}
                          onClick={() => setDeleteTarget(selectedPipeline)}
                        >
                          <HugeiconsIcon
                            icon={Delete02Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('common.delete')}
                        </Button>
                      </DisabledTooltipWrapper>
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <SegmentedControl
                      size="sm"
                      value={editMode}
                      onValueChange={(val) => setEditMode(val)}
                      aria-label={t('relay.editor_mode_aria')}
                    >
                      <SegmentedControlItem value="visual" data-testid="relay-pipeline-mode-visual">
                        {t('relay.mode_visual')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="json" data-testid="relay-pipeline-mode-json">
                        {t('relay.mode_json')}
                      </SegmentedControlItem>
                    </SegmentedControl>

                    <span className="font-mono text-2xs text-muted-foreground">
                      {selectedPipeline.id}
                    </span>
                  </div>

                  {error && (
                    <Alert variant="destructive">
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>{error}</AlertDescription>
                    </Alert>
                  )}
                </div>

                <ScrollArea
                  className="min-h-0 flex-1"
                  viewportRef={detailScrollRef}
                  viewportClassName="flex flex-col gap-4 pt-3 pr-4 pb-8"
                  viewportProps={{ 'data-testid': 'relay-detail-scroll' }}
                >
                  {testPanelOpen && (
                    <RelayTestRunPanel
                      pipeline={workingPipeline}
                      sites={sites}
                      disabled={Boolean(jsonError)}
                      onClose={() => setTestPanelOpen(false)}
                    />
                  )}

                  {selectedPipeline.is_builtin && (
                    <Alert
                      className="border-status-info-border bg-status-info-subtle"
                      data-testid="relay-builtin-readonly-banner"
                    >
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>{t('relay.builtin_readonly_notice')}</AlertDescription>
                      <AlertAction>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          onClick={() => openCloneDialog(workingPipeline)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('relay.clone_to_customize')}
                        </Button>
                      </AlertAction>
                    </Alert>
                  )}

                  {editMode === 'visual' ? (
                    <div className="flex flex-col gap-4">
                      {/* Metadata Card */}
                      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
                        <h4 className="text-xs font-semibold text-foreground">
                          {t('relay.metadata_title')}
                        </h4>
                        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                          <Field>
                            <FieldLabel htmlFor="relay-meta-name">
                              {t('relay.pipeline_name')}
                            </FieldLabel>
                            <Input
                              id="relay-meta-name"
                              size="sm"
                              data-testid="relay-edit-name"
                              disabled={isSelectedReadOnly}
                              value={workingPipeline.name}
                              onChange={(e) =>
                                updateDraft({ ...workingPipeline, name: e.target.value })
                              }
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="relay-meta-concurrency">
                              {t('relay.concurrency_label')}
                            </FieldLabel>
                            <NativeSelect
                              id="relay-meta-concurrency"
                              size="sm"
                              className="w-full"
                              data-testid="relay-edit-concurrency"
                              disabled={isSelectedReadOnly}
                              value={workingPipeline.concurrency}
                              onChange={(e) =>
                                updateDraft({
                                  ...workingPipeline,
                                  concurrency: e.target.value as RelayConcurrency,
                                })
                              }
                            >
                              <NativeSelectOption value="serial">
                                {t('relay.concurrency_serial_desc')}
                              </NativeSelectOption>
                              <NativeSelectOption value="independent">
                                {t('relay.concurrency_independent_desc')}
                              </NativeSelectOption>
                            </NativeSelect>
                          </Field>
                        </div>
                        <Field>
                          <FieldLabel htmlFor="relay-meta-desc">
                            {t('relay.pipeline_desc')}
                          </FieldLabel>
                          <Input
                            id="relay-meta-desc"
                            size="sm"
                            data-testid="relay-edit-desc"
                            disabled={isSelectedReadOnly}
                            value={workingPipeline.description || ''}
                            onChange={(e) =>
                              updateDraft({
                                ...workingPipeline,
                                description: e.target.value || undefined,
                              })
                            }
                          />
                        </Field>
                      </section>

                      {/* Retry Policy Card */}
                      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
                        <h4 className="text-xs font-semibold text-foreground">
                          {t('relay.retry_policy_title')}
                        </h4>
                        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                          <Field>
                            <FieldLabel htmlFor="relay-retry-status">
                              {t('relay.retry_on_status')}
                            </FieldLabel>
                            <Input
                              id="relay-retry-status"
                              size="sm"
                              disabled={isSelectedReadOnly}
                              className="font-mono text-xs"
                              placeholder="401, 403, 419"
                              value={formatIntCSV(workingPipeline.retry_policy?.on_status)}
                              onChange={(e) => {
                                const list = parseIntCSV(e.target.value);
                                updateRetryPolicy({
                                  on_status: list.length > 0 ? list : undefined,
                                });
                              }}
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="relay-retry-body">
                              {t('relay.retry_on_body')}
                            </FieldLabel>
                            <Input
                              id="relay-retry-body"
                              size="sm"
                              disabled={isSelectedReadOnly}
                              className="font-mono text-xs"
                              placeholder={t('relay.retry_on_body_placeholder')}
                              value={formatStringCSV(
                                workingPipeline.retry_policy?.on_body_contains
                              )}
                              onChange={(e) => {
                                const list = parseStringCSV(e.target.value);
                                updateRetryPolicy({
                                  on_body_contains: list.length > 0 ? list : undefined,
                                });
                              }}
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="relay-retry-max">
                              {t('relay.retry_max_retries')}
                            </FieldLabel>
                            <Input
                              id="relay-retry-max"
                              size="sm"
                              type="number"
                              disabled={isSelectedReadOnly}
                              className="font-mono text-xs"
                              value={workingPipeline.retry_policy?.max_retries ?? ''}
                              onChange={(e) => {
                                const num = Number.parseInt(e.target.value, 10);
                                updateRetryPolicy({
                                  max_retries: Number.isFinite(num) && num > 0 ? num : undefined,
                                });
                              }}
                            />
                          </Field>
                          <Field>
                            <FieldLabel htmlFor="relay-retry-backoff">
                              {t('relay.retry_backoff_ms')}
                            </FieldLabel>
                            <Input
                              id="relay-retry-backoff"
                              size="sm"
                              type="number"
                              disabled={isSelectedReadOnly}
                              className="font-mono text-xs"
                              value={workingPipeline.retry_policy?.backoff_ms ?? ''}
                              onChange={(e) => {
                                const num = Number.parseInt(e.target.value, 10);
                                updateRetryPolicy({
                                  backoff_ms: Number.isFinite(num) && num > 0 ? num : undefined,
                                });
                              }}
                            />
                          </Field>
                        </div>
                      </section>

                      {/* Inputs */}
                      <RelayInputsEditor
                        inputs={workingPipeline.inputs || []}
                        readOnly={isSelectedReadOnly}
                        onChange={(nextInputs) =>
                          updateDraft({
                            ...workingPipeline,
                            inputs: nextInputs.length > 0 ? nextInputs : undefined,
                          })
                        }
                      />

                      {/* Pre-Request Steps */}
                      <RelayStepEditor
                        phase="pre_request"
                        title={t('relay.pre_request_title')}
                        steps={workingPipeline.pre_request || []}
                        readOnly={isSelectedReadOnly}
                        onChange={(nextSteps) =>
                          updateDraft({
                            ...workingPipeline,
                            pre_request: nextSteps.length > 0 ? nextSteps : undefined,
                          })
                        }
                      />

                      {/* Post-Response Steps */}
                      <RelayStepEditor
                        phase="post_response"
                        title={t('relay.post_response_title')}
                        steps={workingPipeline.post_response || []}
                        readOnly={isSelectedReadOnly}
                        onChange={(nextSteps) =>
                          updateDraft({
                            ...workingPipeline,
                            post_response: nextSteps.length > 0 ? nextSteps : undefined,
                          })
                        }
                      />
                    </div>
                  ) : (
                    <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="text-xs font-semibold text-foreground">
                          {t('relay.json_editor_title')}
                        </span>
                        <div className="flex items-center gap-2">
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={isSelectedReadOnly || Boolean(jsonError)}
                            onClick={handleFormatJSON}
                          >
                            {t('relay.format_json')}
                          </Button>
                          {!isSelectedReadOnly && jsonError && (
                            <Button
                              type="button"
                              size="sm"
                              variant="ghost"
                              onClick={handleResetJSON}
                            >
                              {t('relay.reset_json')}
                            </Button>
                          )}
                        </div>
                      </div>

                      {jsonError && (
                        <Alert variant="destructive" data-testid="relay-json-error">
                          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                          <AlertDescription className="font-mono text-xs">
                            {jsonError}
                          </AlertDescription>
                        </Alert>
                      )}

                      <Textarea
                        readOnly={isSelectedReadOnly}
                        data-testid="relay-json-textarea"
                        className="min-h-96 font-mono text-xs"
                        value={rawJSON}
                        onChange={(e) => handleChangeRawJSON(e.target.value)}
                      />
                    </section>
                  )}
                </ScrollArea>
              </>
            )}
          </div>
        </div>
      )}

      {/* Create / Clone Dialog */}
      <Dialog
        open={nameDialogMode !== 'none'}
        onOpenChange={(open) => {
          if (!open && savingAction !== 'create') setNameDialogMode('none');
        }}
      >
        <DialogContent
          initialFocus={dialogNameInputRef}
          className="sm:max-w-md"
          data-testid="relay-name-dialog"
        >
          <DialogHeader>
            <DialogTitle>
              {nameDialogMode === 'clone' ? t('relay.clone_dialog_title') : t('relay.new_pipeline')}
            </DialogTitle>
          </DialogHeader>
          <form onSubmit={(e) => void handleNameDialogSubmit(e)} className="flex flex-col gap-4">
            {dialogError && (
              <Alert variant="destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription>{dialogError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup className="gap-3">
              <Field>
                <FieldLabel htmlFor="relay-dialog-name">{t('relay.pipeline_name')}</FieldLabel>
                <Input
                  id="relay-dialog-name"
                  ref={dialogNameInputRef}
                  size="sm"
                  data-testid="relay-dialog-name-input"
                  value={dialogName}
                  onChange={(e) => setDialogName(e.target.value)}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="relay-dialog-desc">{t('relay.pipeline_desc')}</FieldLabel>
                <Input
                  id="relay-dialog-desc"
                  size="sm"
                  data-testid="relay-dialog-desc-input"
                  value={dialogDesc}
                  onChange={(e) => setDialogDesc(e.target.value)}
                />
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={savingAction === 'create'}
                onClick={() => setNameDialogMode('none')}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="relay-dialog-submit-btn"
                disabled={savingAction === 'create' || !dialogName.trim()}
              >
                {showSavingSpinner === 'create' && <Spinner data-icon="inline-start" />}
                {nameDialogMode === 'clone' ? t('common.clone') : t('relay.create_btn')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Import JSON Dialog */}
      <Dialog
        open={importOpen}
        onOpenChange={(open) => {
          if (!open && savingAction !== 'import') setImportOpen(false);
        }}
      >
        <DialogContent className="sm:max-w-lg" data-testid="relay-import-dialog">
          <DialogHeader>
            <DialogTitle>{t('relay.import_json')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={(e) => void handleImportSubmit(e)} className="flex flex-col gap-4">
            {importError && (
              <Alert variant="destructive">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription className="font-mono text-xs">{importError}</AlertDescription>
              </Alert>
            )}
            <Field>
              <FieldLabel htmlFor="relay-import-textarea">
                {t('relay.import_json_label')}
              </FieldLabel>
              <Textarea
                id="relay-import-textarea"
                data-testid="relay-import-textarea"
                className="min-h-48 font-mono text-xs"
                value={importRaw}
                onChange={(e) => setImportRaw(e.target.value)}
                placeholder="{ ... }"
              />
              <FieldDescription>{t('relay.import_json_hint')}</FieldDescription>
            </Field>
            <DialogFooter>
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={savingAction === 'import'}
                onClick={() => setImportOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="relay-import-submit-btn"
                disabled={savingAction === 'import' || !importRaw.trim()}
              >
                {showSavingSpinner === 'import' && <Spinner data-icon="inline-start" />}
                {t('relay.import_submit_btn')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete Confirm Dialog */}
      <AlertDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deleting) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent data-testid="relay-delete-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('relay.delete_title', { name: deleteTarget?.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>{t('relay.delete_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="relay-confirm-delete-btn"
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault();
                void handleConfirmDelete();
              }}
            >
              {showDeletingSpinner && <Spinner data-icon="inline-start" />}
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Unsaved Changes Confirm Dialog */}
      <AlertDialog
        open={Boolean(pendingSelectPipeline)}
        onOpenChange={(open) => {
          if (!open) setPendingSelectPipeline(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('relay.unsaved_switch_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('relay.unsaved_switch_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              onClick={() => {
                if (pendingSelectPipeline) {
                  commitSelectPipeline(pendingSelectPipeline);
                  setPendingSelectPipeline(null);
                }
              }}
            >
              {t('relay.discard_changes')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
