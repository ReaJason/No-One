import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  CodeIcon,
  Copy01Icon,
  RefreshIcon,
  Search01Icon,
  SlidersHorizontalIcon,
  SparklesIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import {
  NativeSelect,
  NativeSelectOptGroup,
  NativeSelectOption,
} from '@/components/ui/native-select';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n, type I18nKey } from '@/lib/i18n';
import {
  JAVA_INSPECTOR_OBJECT_PRESETS,
  buildObjectRootGroups,
  findObjectRootOptionValue,
  formatObjectPathSegments,
  getObjectRootOptionByValue,
  type JavaInspectorObjectPreset,
  type ObjectRootGroupKey,
} from '@/lib/java/javaInspectorHelpers';
import type {
  JavaInspectorClassloaderNode,
  JavaInspectorObjectFieldItem,
  JavaInspectorObjectPathSegment,
  JavaInspectorObjectRootItem,
  JavaInspectorObjectSearchHit,
} from '@/types';

import { asRecord, asStr } from './shared';

export interface ObjectInspectSnapshot {
  class_name?: string;
  loader_id?: string;
  identity_hash_hex?: string;
  object_handle?: string;
  object_handle_expires_at_ms?: number;
  value?: string;
  preview?: string;
  inaccessible?: boolean;
  fields?: JavaInspectorObjectFieldItem[];
  elements?: JavaInspectorObjectFieldItem[];
}

export interface ObjectTraversalLimits {
  maxDepth: string;
  maxNodes: string;
  maxResults: string;
  maxArrayElements: string;
  maxMapEntries: string;
  maxStringLength: string;
  timeoutMs: string;
  match: string;
  includeSubtypes: boolean;
  valueMatch: string;
  includeMeta: boolean;
}

export const DEFAULT_OBJECT_LIMITS: ObjectTraversalLimits = {
  maxDepth: '8',
  maxNodes: '20000',
  maxResults: '100',
  maxArrayElements: '128',
  maxMapEntries: '128',
  maxStringLength: '512',
  timeoutMs: '3000',
  match: 'glob',
  includeSubtypes: false,
  valueMatch: 'contains',
  includeMeta: false,
};

const ROOT_GROUP_LABEL_KEY: Record<ObjectRootGroupKey, I18nKey> = {
  web_contexts: 'ji.objects_root_group_web',
  mounted_jars: 'ji.objects_root_group_jars',
  classloaders: 'ji.objects_root_group_classloaders',
  active_threads: 'ji.objects_root_group_active_threads',
  all_threads: 'ji.objects_root_group_all_threads',
};

interface Props {
  liveDisabled: boolean;
  offlineCachedMode: boolean;
  rootsLoading: boolean;
  searching: boolean;
  objRoots: JavaInspectorObjectRootItem[];
  classloaderRoots?: JavaInspectorClassloaderNode[];
  objRootKind: string;
  objContextPath: string;
  objContextId?: string;
  objThreadId: string;
  objLoaderId: string;
  onChangeRootSelection: (patch: {
    rootKind?: string;
    contextPath?: string;
    contextId?: string;
    threadId?: string;
    loaderId?: string;
  }) => void;
  objClassFilter: string;
  onChangeClassFilter: (val: string) => void;
  objFieldFilter: string;
  onChangeFieldFilter: (val: string) => void;
  objValueFilter: string;
  onChangeValueFilter: (val: string) => void;
  limits: ObjectTraversalLimits;
  onChangeLimits: (patch: Partial<ObjectTraversalLimits>) => void;
  onResetLimits: () => void;
  onRefreshRoots: () => void;
  onApplyPreset: (preset: JavaInspectorObjectPreset) => void;
  onSearch: () => void;

  objHits: JavaInspectorObjectSearchHit[];
  objInspectPath: JavaInspectorObjectPathSegment[];
  objInspectData: ObjectInspectSnapshot | null;
  inspectCache: Record<string, ObjectInspectSnapshot>;
  loadingPaths: ReadonlySet<string>;
  onInspectPath: (path: JavaInspectorObjectPathSegment[]) => void;
  onLazyExpandPath: (path: JavaInspectorObjectPathSegment[]) => void;
  onInspectClassName: (className: string) => void;
  onConstructObjectCall?: (payload: {
    className: string;
    objectPath: string;
    rootKind: string;
    loaderId?: string;
    objectHandle?: string;
  }) => void;
}

export const JavaInspectorObjectsPanel: React.FC<Props> = ({
  liveDisabled,
  offlineCachedMode,
  rootsLoading,
  searching,
  objRoots,
  classloaderRoots,
  objRootKind,
  objContextPath,
  objContextId = '',
  objThreadId,
  objLoaderId,
  onChangeRootSelection,
  objClassFilter,
  onChangeClassFilter,
  objFieldFilter,
  onChangeFieldFilter,
  objValueFilter,
  onChangeValueFilter,
  limits,
  onChangeLimits,
  onResetLimits,
  onRefreshRoots,
  onApplyPreset,
  onSearch,
  objHits,
  objInspectPath,
  objInspectData,
  inspectCache,
  loadingPaths,
  onInspectPath,
  onLazyExpandPath,
  onInspectClassName,
  onConstructObjectCall,
}) => {
  const { t } = useI18n();
  const [manualRootOpen, setManualRootOpen] = useState(false);
  const [expandedNodes, setExpandedNodes] = useState<Set<string>>(() => new Set());

  const rootGroups = useMemo(
    () => buildObjectRootGroups(objRoots, classloaderRoots),
    [classloaderRoots, objRoots]
  );

  const selectedRootValue = useMemo(
    () =>
      findObjectRootOptionValue(rootGroups, {
        rootKind: objRootKind,
        contextPath: objContextPath,
        contextId: objContextId,
        threadId: objThreadId,
        loaderId: objLoaderId,
      }),
    [objContextId, objContextPath, objLoaderId, objRootKind, objThreadId, rootGroups]
  );

  const activePresetId = useMemo(() => {
    const matched = JAVA_INSPECTOR_OBJECT_PRESETS.find(
      (p) =>
        p.classFilter === objClassFilter.trim() &&
        p.includeSubtypes === limits.includeSubtypes &&
        p.match === limits.match
    );
    return matched?.id ?? null;
  }, [limits.includeSubtypes, limits.match, objClassFilter]);

  const customizedLimitsCount = useMemo(() => {
    let n = 0;
    if (limits.maxDepth !== DEFAULT_OBJECT_LIMITS.maxDepth) n++;
    if (limits.maxNodes !== DEFAULT_OBJECT_LIMITS.maxNodes) n++;
    if (limits.maxResults !== DEFAULT_OBJECT_LIMITS.maxResults) n++;
    if (limits.maxArrayElements !== DEFAULT_OBJECT_LIMITS.maxArrayElements) n++;
    if (limits.maxMapEntries !== DEFAULT_OBJECT_LIMITS.maxMapEntries) n++;
    if (limits.maxStringLength !== DEFAULT_OBJECT_LIMITS.maxStringLength) n++;
    if (limits.timeoutMs !== DEFAULT_OBJECT_LIMITS.timeoutMs) n++;
    if (limits.match !== DEFAULT_OBJECT_LIMITS.match) n++;
    if (limits.includeSubtypes !== DEFAULT_OBJECT_LIMITS.includeSubtypes) n++;
    if (limits.valueMatch !== DEFAULT_OBJECT_LIMITS.valueMatch) n++;
    if (limits.includeMeta !== DEFAULT_OBJECT_LIMITS.includeMeta) n++;
    return n;
  }, [limits]);

  const handleCopy = async (text: string) => {
    if (!text) return;
    const ok = await copyText(text);
    if (ok) pushToast(t('ji.copied'), 'success', 1600);
  };

  const handleSelectVisualRoot = (val: string) => {
    const opt = getObjectRootOptionByValue(rootGroups, val);
    if (!opt) return;
    onChangeRootSelection({
      rootKind: opt.rootKind,
      contextPath: opt.contextPath ?? '',
      contextId: opt.contextId ?? '',
      threadId: opt.threadId ? String(opt.threadId) : '',
      loaderId: opt.loaderId ?? '',
    });
  };

  const toggleTreeNode = (childPath: JavaInspectorObjectPathSegment[]) => {
    const key = formatObjectPathSegments(childPath);
    setExpandedNodes((prev) => {
      const next = new Set(prev);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
        if (!inspectCache[key] && !offlineCachedMode) {
          onLazyExpandPath(childPath);
        }
      }
      return next;
    });
  };

  const renderFieldTree = (
    members: JavaInspectorObjectFieldItem[],
    parentPath: JavaInspectorObjectPathSegment[],
    depth: number
  ): React.ReactNode => {
    return members.map((f, idx) => {
      const fRec = asRecord(f);
      const memberLabel = f.name || asStr(fRec.label, `#${idx}`);
      const displayVal = asStr(f.value ?? fRec.reference_preview, '-');
      const childPath = f.segment ? [...parentPath, f.segment] : null;
      const pathText = childPath
        ? formatObjectPathSegments(childPath)
        : `${formatObjectPathSegments(parentPath)}.${memberLabel}`;
      const canExpand =
        Boolean(childPath) &&
        (Boolean(f.expandable) || (!f.inaccessible && fRec.is_scalar === false));
      const isExpanded = Boolean(childPath && expandedNodes.has(pathText));
      const childSnapshot = childPath ? inspectCache[pathText] : undefined;
      const isChildLoading = Boolean(childPath && loadingPaths.has(pathText));
      const nestedMembers = childSnapshot
        ? [...(childSnapshot.elements ?? []), ...(childSnapshot.fields ?? [])]
        : [];

      return (
        <div
          key={`${pathText}:${idx}`}
          className="flex flex-col gap-1 border-b border-border/60 py-1 text-2xs"
          style={depth > 0 ? { paddingLeft: `${Math.min(depth, 5) * 12}px` } : undefined}
        >
          <div className="flex items-start justify-between gap-2">
            <div className="flex min-w-0 flex-1 items-center gap-1">
              {canExpand && childPath && !offlineCachedMode ? (
                <button
                  type="button"
                  className="shrink-0 p-1 text-muted-foreground hover:text-foreground"
                  aria-label={t('ji.common_detail')}
                  onClick={() => toggleTreeNode(childPath)}
                >
                  {isChildLoading ? (
                    <Spinner className="size-3" />
                  ) : (
                    <HugeiconsIcon
                      icon={isExpanded ? ArrowDown01Icon : ArrowRight01Icon}
                      strokeWidth={2}
                      className="size-3"
                    />
                  )}
                </button>
              ) : (
                <span className="inline-block w-4 shrink-0" />
              )}
              <span className="font-mono font-medium text-foreground break-all">{memberLabel}</span>
            </div>
            <div className="flex shrink-0 items-center gap-1">
              {f.inaccessible ? (
                <Badge variant="secondary" className="text-3xs">
                  <span>{t('ji.objects_inaccessible')}</span>
                </Badge>
              ) : (
                <span className="max-w-32 truncate font-mono text-3xs text-muted-foreground">
                  {f.type || asStr(fRec.value_class)}
                </span>
              )}
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                title={t('ji.copy_value')}
                aria-label={t('ji.copy_value')}
                onClick={() => void handleCopy(displayVal)}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
              </Button>
              {canExpand && childPath && !offlineCachedMode && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  onClick={() => onInspectPath(childPath)}
                >
                  <span>{t('ji.objects_focus_node')}</span>
                </Button>
              )}
            </div>
          </div>

          <div className="flex items-start justify-between gap-2 ps-4">
            <div className="min-w-0 flex-1 font-mono text-foreground break-all">{displayVal}</div>
            <button
              type="button"
              className="shrink-0 font-mono text-3xs text-muted-foreground hover:text-foreground"
              onClick={() => void handleCopy(pathText)}
            >
              {t('ji.copy_path')}
            </button>
          </div>

          {isExpanded && childPath && childSnapshot && (
            <div className="flex flex-col gap-1 border-l border-border/60 ps-2">
              {childSnapshot.value !== undefined && nestedMembers.length === 0 && (
                <div className="rounded-sm bg-muted/40 p-2 font-mono text-3xs break-all text-foreground">
                  {childSnapshot.value}
                </div>
              )}
              {nestedMembers.length > 0 && renderFieldTree(nestedMembers, childPath, depth + 1)}
            </div>
          )}
        </div>
      );
    });
  };

  return (
    <div
      className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
      data-testid="ji-panel-objects"
    >
      {/* Presets + Visual Root Selector + Search Controls */}
      <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3">
        {/* Row 1: 5 Practical Presets */}
        <div className="flex flex-wrap items-center gap-2" data-testid="ji-objects-presets">
          <div className="flex items-center gap-1 text-2xs font-medium text-muted-foreground">
            <HugeiconsIcon icon={SparklesIcon} strokeWidth={2} className="size-3" />
            <span>{t('ji.objects_presets_label')}</span>
          </div>
          {JAVA_INSPECTOR_OBJECT_PRESETS.map((preset) => {
            const active = activePresetId === preset.id;
            return (
              <Button
                key={preset.id}
                type="button"
                size="xs"
                variant={active ? 'secondary' : 'outline'}
                data-testid={`ji-objects-preset-${preset.id}`}
                disabled={liveDisabled}
                onClick={() => onApplyPreset(preset)}
              >
                <span>{t(preset.labelKey)}</span>
              </Button>
            );
          })}
        </div>

        {/* Row 2: Visual Grouped Root Selector + Search Filters + Advanced Limits Popover */}
        <div className="flex flex-wrap items-end gap-2">
          <Field className="min-w-64 flex-1">
            <FieldLabel>{t('ji.objects_root_selector')}</FieldLabel>
            <div className="flex items-center gap-1">
              <NativeSelect
                size="sm"
                className="min-w-0 flex-1"
                disabled={liveDisabled}
                data-testid="ji-objects-root-select"
                value={selectedRootValue}
                onChange={(e) => handleSelectVisualRoot(e.target.value)}
              >
                <NativeSelectOption value="">{t('ji.objects_root_placeholder')}</NativeSelectOption>
                {rootGroups.map((group) => (
                  <NativeSelectOptGroup key={group.key} label={t(ROOT_GROUP_LABEL_KEY[group.key])}>
                    {group.options.map((opt) => (
                      <NativeSelectOption key={opt.value} value={opt.value}>
                        {opt.label}
                      </NativeSelectOption>
                    ))}
                  </NativeSelectOptGroup>
                ))}
              </NativeSelect>
              <Button
                type="button"
                size="icon-sm"
                variant="outline"
                data-testid="ji-objects-roots-btn"
                aria-label={t('ji.objects_roots_btn')}
                title={t('ji.objects_roots_btn')}
                disabled={liveDisabled || rootsLoading}
                onClick={onRefreshRoots}
              >
                {rootsLoading ? (
                  <Spinner className="size-3" />
                ) : (
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
                )}
              </Button>
            </div>
          </Field>

          <Field className="w-52">
            <FieldLabel>{t('ji.objects_class_filter')}</FieldLabel>
            <Input
              size="sm"
              disabled={liveDisabled}
              data-testid="ji-objects-class-input"
              value={objClassFilter}
              onChange={(e) => onChangeClassFilter(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !liveDisabled) onSearch();
              }}
              placeholder={t('ji.objects_class_placeholder')}
            />
          </Field>

          <Field className="w-36">
            <FieldLabel>{t('ji.objects_field_filter')}</FieldLabel>
            <Input
              size="sm"
              disabled={liveDisabled}
              value={objFieldFilter}
              onChange={(e) => onChangeFieldFilter(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !liveDisabled) onSearch();
              }}
              placeholder={t('ji.objects_field_placeholder')}
            />
          </Field>

          <Field className="w-36">
            <FieldLabel>{t('ji.objects_value_filter')}</FieldLabel>
            <Input
              size="sm"
              disabled={liveDisabled}
              value={objValueFilter}
              onChange={(e) => onChangeValueFilter(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !liveDisabled) onSearch();
              }}
              placeholder={t('ji.objects_value_placeholder')}
            />
          </Field>

          {/* Compact Advanced Traversal Limits Popover */}
          <Popover>
            <PopoverTrigger
              render={
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="ji-objects-limits-btn"
                  disabled={liveDisabled}
                />
              }
            >
              <HugeiconsIcon
                icon={SlidersHorizontalIcon}
                strokeWidth={2}
                data-icon="inline-start"
              />
              <span>{t('ji.objects_limits_btn')}</span>
              {customizedLimitsCount > 0 && (
                <Badge variant="info" className="font-mono text-3xs">
                  <span>{customizedLimitsCount}</span>
                </Badge>
              )}
            </PopoverTrigger>
            <PopoverContent
              align="end"
              size="sm"
              className="w-96"
              data-testid="ji-objects-limits-popover"
            >
              <div className="flex flex-col gap-3">
                <div className="flex items-center justify-between gap-2 border-b border-border pb-2">
                  <span className="text-xs font-semibold text-foreground">
                    {t('ji.objects_limits_title')}
                  </span>
                  <Button type="button" size="xs" variant="ghost" onClick={onResetLimits}>
                    <span>{t('ji.objects_limits_reset')}</span>
                  </Button>
                </div>
                <div className="grid grid-cols-2 gap-3">
                  <Field>
                    <FieldLabel>{t('ji.objects_max_depth')}</FieldLabel>
                    <Input
                      size="sm"
                      value={limits.maxDepth}
                      onChange={(e) => onChangeLimits({ maxDepth: e.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel>{t('ji.objects_max_nodes')}</FieldLabel>
                    <Input
                      size="sm"
                      value={limits.maxNodes}
                      onChange={(e) => onChangeLimits({ maxNodes: e.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel>{t('ji.objects_max_results')}</FieldLabel>
                    <Input
                      size="sm"
                      value={limits.maxResults}
                      onChange={(e) => onChangeLimits({ maxResults: e.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel>{t('ji.objects_max_array_elements')}</FieldLabel>
                    <Input
                      size="sm"
                      value={limits.maxArrayElements}
                      onChange={(e) => onChangeLimits({ maxArrayElements: e.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel>{t('ji.objects_max_map_entries')}</FieldLabel>
                    <Input
                      size="sm"
                      value={limits.maxMapEntries}
                      onChange={(e) => onChangeLimits({ maxMapEntries: e.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel>{t('ji.objects_max_string_length')}</FieldLabel>
                    <Input
                      size="sm"
                      value={limits.maxStringLength}
                      onChange={(e) => onChangeLimits({ maxStringLength: e.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel>{t('ji.objects_timeout_ms')}</FieldLabel>
                    <Input
                      size="sm"
                      value={limits.timeoutMs}
                      onChange={(e) => onChangeLimits({ timeoutMs: e.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel>{t('ji.objects_match')}</FieldLabel>
                    <NativeSelect
                      size="sm"
                      className="w-full"
                      value={limits.match}
                      onChange={(e) => onChangeLimits({ match: e.target.value })}
                    >
                      <NativeSelectOption value="glob">
                        {t('ji.classes_match_glob')}
                      </NativeSelectOption>
                      <NativeSelectOption value="contains">
                        {t('ji.classes_match_contains')}
                      </NativeSelectOption>
                      <NativeSelectOption value="prefix">
                        {t('ji.classes_match_prefix')}
                      </NativeSelectOption>
                      <NativeSelectOption value="exact">
                        {t('ji.classes_match_exact')}
                      </NativeSelectOption>
                    </NativeSelect>
                  </Field>
                  <Field className="col-span-2">
                    <FieldLabel>{t('ji.objects_value_match')}</FieldLabel>
                    <NativeSelect
                      size="sm"
                      className="w-full"
                      value={limits.valueMatch}
                      onChange={(e) => onChangeLimits({ valueMatch: e.target.value })}
                    >
                      <NativeSelectOption value="contains">
                        {t('ji.classes_match_contains')}
                      </NativeSelectOption>
                      <NativeSelectOption value="equals">
                        {t('ji.classes_match_exact')}
                      </NativeSelectOption>
                      <NativeSelectOption value="prefix">
                        {t('ji.classes_match_prefix')}
                      </NativeSelectOption>
                    </NativeSelect>
                  </Field>
                </div>
                <div className="flex flex-col gap-2 border-t border-border pt-2">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-2xs text-foreground">
                      {t('ji.objects_include_subtypes')}
                    </span>
                    <Switch
                      checked={limits.includeSubtypes}
                      onCheckedChange={(checked) => onChangeLimits({ includeSubtypes: checked })}
                    />
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-2xs text-foreground">{t('ji.objects_include_meta')}</span>
                    <Switch
                      checked={limits.includeMeta}
                      onCheckedChange={(checked) => onChangeLimits({ includeMeta: checked })}
                    />
                  </div>
                </div>
              </div>
            </PopoverContent>
          </Popover>

          <Button
            type="button"
            size="sm"
            data-testid="ji-objects-search-btn"
            disabled={liveDisabled || searching}
            onClick={onSearch}
          >
            {searching ? (
              <Spinner className="size-3" />
            ) : (
              <HugeiconsIcon icon={Search01Icon} strokeWidth={2} data-icon="inline-start" />
            )}
            <span>{t('ji.objects_search_btn')}</span>
          </Button>
        </div>

        {/* Row 3: Collapsible Advanced / Manual Root Specification */}
        <Collapsible open={manualRootOpen} onOpenChange={setManualRootOpen}>
          <CollapsibleTrigger
            className="flex items-center gap-1 text-2xs text-muted-foreground hover:text-foreground"
            data-testid="ji-objects-manual-root-toggle"
          >
            <HugeiconsIcon
              icon={manualRootOpen ? ArrowDown01Icon : ArrowRight01Icon}
              strokeWidth={2}
              className="size-3"
            />
            <span>{t('ji.objects_manual_root_toggle')}</span>
            <span className="font-mono text-3xs text-muted-foreground">
              ({objRootKind}
              {objLoaderId
                ? ` · ${objLoaderId}`
                : objContextPath
                  ? ` · ${objContextPath}`
                  : objThreadId
                    ? ` · #${objThreadId}`
                    : ''}
              )
            </span>
          </CollapsibleTrigger>
          <CollapsibleContent className="pt-2">
            <div className="flex flex-wrap items-end gap-2 border-t border-border/60 pt-2">
              <Field className="w-40">
                <FieldLabel>{t('ji.objects_root_kind')}</FieldLabel>
                <NativeSelect
                  size="sm"
                  className="w-full"
                  disabled={liveDisabled}
                  value={objRootKind}
                  onChange={(e) => onChangeRootSelection({ rootKind: e.target.value })}
                >
                  {[
                    'thread',
                    'thread_tccl',
                    'classloader',
                    'servlet_context',
                    'spring_context',
                  ].map((rk) => (
                    <NativeSelectOption key={rk} value={rk}>
                      {rk}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </Field>
              <Field className="w-48">
                <FieldLabel>{t('ji.objects_loader_id')}</FieldLabel>
                <Input
                  size="sm"
                  disabled={liveDisabled}
                  data-testid="ji-objects-loader-input"
                  value={objLoaderId}
                  onChange={(e) => onChangeRootSelection({ loaderId: e.target.value })}
                  placeholder="loader_id"
                />
              </Field>
              <Field className="w-32">
                <FieldLabel>{t('ji.objects_context_path')}</FieldLabel>
                <Input
                  size="sm"
                  disabled={liveDisabled}
                  value={objContextPath}
                  onChange={(e) => onChangeRootSelection({ contextPath: e.target.value })}
                  placeholder="/"
                />
              </Field>
              <Field className="w-24">
                <FieldLabel>{t('ji.objects_thread_id')}</FieldLabel>
                <Input
                  size="sm"
                  disabled={liveDisabled}
                  value={objThreadId}
                  onChange={(e) => onChangeRootSelection({ threadId: e.target.value })}
                  placeholder="1"
                />
              </Field>
            </div>
          </CollapsibleContent>
        </Collapsible>
      </div>

      {/* Results Split: Hits List + Lazy-Expandable Object Field Tree */}
      <div className="flex min-h-0 flex-1 gap-3 overflow-hidden">
        <ScrollArea
          className="min-h-0 min-w-0 flex-1 rounded-lg border border-border bg-card"
          viewportClassName="p-4"
        >
          <div className="flex flex-col gap-2">
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-foreground">
                {t('ji.objects_hits')} ({objHits.length})
              </span>
            </div>
            {objHits.length === 0 ? (
              <p className="text-xs text-muted-foreground">{t('ji.common_empty')}</p>
            ) : (
              objHits.map((hit, idx) => {
                const hitRec = asRecord(hit);
                const pathDisplay = hit.path_display || formatObjectPathSegments(hit.path ?? []);
                const previewText = asStr(hitRec.value || hitRec.reference_preview || hit.preview);
                const isSelected = formatObjectPathSegments(objInspectPath) === pathDisplay;
                return (
                  <div
                    key={idx}
                    data-testid="ji-object-hit-item"
                    className={cn(
                      'flex flex-col gap-1 rounded-md border border-border p-2 transition-colors hover:bg-muted/60',
                      isSelected && 'border-primary/50 bg-muted/60'
                    )}
                  >
                    <button
                      type="button"
                      onClick={() => {
                        setExpandedNodes(new Set());
                        onInspectPath(hit.path ?? []);
                      }}
                      className="flex flex-col gap-1 text-left"
                    >
                      <div className="font-mono text-xs font-semibold text-foreground break-all">
                        {hit.class_name || 'Object'}
                      </div>
                      <div className="font-mono text-2xs text-muted-foreground break-all">
                        {pathDisplay}
                      </div>
                      {previewText && (
                        <div className="font-mono text-2xs text-foreground break-all">
                          {previewText}
                        </div>
                      )}
                    </button>
                    <div className="flex items-center justify-end gap-2">
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        onClick={() => void handleCopy(pathDisplay)}
                      >
                        <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                        <span>{t('ji.copy_path')}</span>
                      </Button>
                      {previewText && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() => void handleCopy(previewText)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          <span>{t('ji.copy_value')}</span>
                        </Button>
                      )}
                      {onConstructObjectCall && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() =>
                            onConstructObjectCall({
                              className: hit.class_name || 'java.lang.Object',
                              objectPath: pathDisplay,
                              rootKind: objRootKind,
                              loaderId: hit.loader_id || objLoaderId || undefined,
                              objectHandle: hit.object_handle || undefined,
                            })
                          }
                        >
                          <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                          <span>{t('ji.objects_construct_call')}</span>
                        </Button>
                      )}
                    </div>
                  </div>
                );
              })
            )}
          </div>
        </ScrollArea>

        <div
          className="flex w-96 shrink-0 flex-col gap-3 rounded-lg border border-border bg-card p-4 overflow-hidden"
          data-testid="ji-object-inspect-pane"
        >
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold text-foreground">{t('ji.objects_inspect')}</span>
            <div className="flex items-center gap-1">
              {objInspectData?.inaccessible && (
                <Badge variant="secondary" className="text-3xs">
                  <span>{t('ji.objects_inaccessible')}</span>
                </Badge>
              )}
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                title={t('ji.copy_path')}
                aria-label={t('ji.copy_path')}
                onClick={() => void handleCopy(formatObjectPathSegments(objInspectPath))}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
              </Button>
              {objInspectData && onConstructObjectCall && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="ji-object-construct-call-btn"
                  onClick={() =>
                    onConstructObjectCall({
                      className: objInspectData.class_name || 'java.lang.Object',
                      objectPath: formatObjectPathSegments(objInspectPath),
                      rootKind: objRootKind,
                      loaderId: objInspectData.loader_id || objLoaderId || undefined,
                      objectHandle: objInspectData.object_handle || undefined,
                    })
                  }
                >
                  <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('ji.objects_construct_call')}</span>
                </Button>
              )}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1 font-mono text-2xs text-muted-foreground">
            <button
              type="button"
              disabled={liveDisabled || objInspectPath.length === 0}
              className="underline-offset-2 hover:underline disabled:no-underline"
              onClick={() => {
                setExpandedNodes(new Set());
                onInspectPath([]);
              }}
            >
              {t('ji.objects_breadcrumb_root')}
            </button>
            {objInspectPath.map((seg, i) => (
              <React.Fragment key={i}>
                <span>/</span>
                <button
                  type="button"
                  disabled={liveDisabled || i === objInspectPath.length - 1}
                  className="break-all underline-offset-2 hover:underline disabled:no-underline"
                  onClick={() => {
                    setExpandedNodes(new Set());
                    onInspectPath(objInspectPath.slice(0, i + 1));
                  }}
                >
                  {formatObjectPathSegments([seg]).replace(/^\$root\.?/, '')}
                </button>
              </React.Fragment>
            ))}
          </div>

          {objInspectData ? (
            <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
              <div className="flex flex-col gap-2">
                <div className="flex items-start justify-between gap-2">
                  {objInspectData.class_name ? (
                    <button
                      type="button"
                      className="font-mono text-xs font-semibold text-primary underline-offset-2 hover:underline break-all text-left"
                      onClick={() => onInspectClassName(objInspectData.class_name!)}
                    >
                      {objInspectData.class_name}
                    </button>
                  ) : (
                    <span className="font-mono text-xs font-semibold text-foreground">-</span>
                  )}
                </div>
                {objInspectData.value !== undefined && (
                  <div className="flex items-start justify-between gap-2 rounded-md bg-muted/40 p-2 font-mono text-2xs text-foreground">
                    <span className="min-w-0 flex-1 break-all">{objInspectData.value}</span>
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      title={t('ji.copy_value')}
                      aria-label={t('ji.copy_value')}
                      onClick={() => void handleCopy(objInspectData.value!)}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                    </Button>
                  </div>
                )}
                <div className="flex flex-col gap-1">
                  {renderFieldTree(
                    [...(objInspectData.elements ?? []), ...(objInspectData.fields ?? [])],
                    objInspectPath,
                    0
                  )}
                </div>
              </div>
            </ScrollArea>
          ) : (
            <p className="text-xs text-muted-foreground">{t('ji.objects_inspect_empty')}</p>
          )}
        </div>
      </div>
    </div>
  );
};
