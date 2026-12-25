import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  Cancel01Icon,
  CodeIcon,
  Copy01Icon,
  Download01Icon,
  Layers01Icon,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { pushToast } from '@/components/ui/toast';
import { useVirtualTableRows } from '@/hooks/useVirtualTableRows';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  base64ToUint8Array,
  filterClassloaderTree,
  flattenClassloaderTree,
  formatBytecodeHexPreview,
  isBootstrapClassloaderId,
} from '@/lib/javaInspectorHelpers';
import type {
  JavaInspectorClassBytecodeData,
  JavaInspectorClassInfoData,
  JavaInspectorClassItem,
  JavaInspectorClassloaderNode,
  JavaInspectorClassloadersTreeData,
} from '@/types';

import { asArray, asRecord, asStr, formatContextRef, simpleClassName } from './shared';

interface Props {
  siteId: string;
  liveDisabled: boolean;
  loadersLoading: boolean;
  classesLoading: boolean;
  clTreeData: JavaInspectorClassloadersTreeData | null;
  clExpandedIds: Set<string>;
  onToggleExpandLoader: (loaderId: string) => void;
  selectedLoader: JavaInspectorClassloaderNode | null;
  onSelectLoader: (node: JavaInspectorClassloaderNode | null) => void;
  onRefreshLoaders: () => void;
  onHandoffLoaderToObjects: (loaderId: string) => void;

  clsPattern: string;
  onChangePattern: (val: string) => void;
  clsMatch: string;
  onChangeMatch: (val: string) => void;
  clsSource: string;
  onChangeSource: (val: string) => void;
  clsLoaderId: string;
  onClearLoaderFilter: () => void;
  clsItems: JavaInspectorClassItem[];
  onSearchClasses: () => void;

  selectedClass: JavaInspectorClassItem | null;
  clsInfo: JavaInspectorClassInfoData | null;
  clsBytecode: JavaInspectorClassBytecodeData | null;
  loadingBytecode: boolean;
  downloadingClass: boolean;
  onSelectClass: (item: JavaInspectorClassItem) => void;
  onInspectClassName: (className: string, loaderId?: string) => void;
  onFetchBytecode: () => void;
  onDownloadClass: () => void;
  onSearchObjectsForClass: (className: string) => void;
}

export const JavaInspectorClassesPanel: React.FC<Props> = ({
  siteId,
  liveDisabled,
  loadersLoading,
  classesLoading,
  clTreeData,
  clExpandedIds,
  onToggleExpandLoader,
  selectedLoader,
  onSelectLoader,
  onRefreshLoaders,
  onHandoffLoaderToObjects,
  clsPattern,
  onChangePattern,
  clsMatch,
  onChangeMatch,
  clsSource,
  onChangeSource,
  clsLoaderId,
  onClearLoaderFilter,
  clsItems,
  onSearchClasses,
  selectedClass,
  clsInfo,
  clsBytecode,
  loadingBytecode,
  downloadingClass,
  onSelectClass,
  onInspectClassName,
  onFetchBytecode,
  onDownloadClass,
  onSearchObjectsForClass,
}) => {
  const { t } = useI18n();
  const [treeCollapsed, setTreeCollapsed] = useState(false);
  const [loaderFilter, setLoaderFilter] = useState('');
  const [detailTab, setDetailTab] = useState<'overview' | 'bytecode' | 'decompile' | 'statics'>(
    'overview'
  );

  const filteredRoots = useMemo(
    () =>
      filterClassloaderTree(asArray<JavaInspectorClassloaderNode>(clTreeData?.roots), loaderFilter),
    [clTreeData?.roots, loaderFilter]
  );

  const flattenedLoaders = useMemo(
    () => flattenClassloaderTree(filteredRoots, loaderFilter.trim() ? undefined : clExpandedIds),
    [clExpandedIds, filteredRoots, loaderFilter]
  );

  const visibleClasses = useMemo(() => {
    if (selectedLoader && isBootstrapClassloaderId(selectedLoader.loader_id)) {
      return clsItems.filter(
        (item) =>
          isBootstrapClassloaderId(item.loader_id) ||
          (item.loader_class || '').toLowerCase() === 'bootstrap'
      );
    }
    return clsItems;
  }, [clsItems, selectedLoader]);

  const classVirtual = useVirtualTableRows({
    items: visibleClasses,
    getItemId: (item, idx) => `${item.class_name}:${item.loader_id ?? ''}:${idx}`,
    estimatedRowHeight: 36,
    overscan: 8,
    headerHeight: 36,
    defaultViewportHeight: 360,
    resetKey: `${siteId}:classes:${visibleClasses.length}:${clsLoaderId}`,
  });

  const bytecodeHex = useMemo(() => {
    if (!clsBytecode?.bytes_base64) return '';
    try {
      const bytes = base64ToUint8Array(clsBytecode.bytes_base64);
      return formatBytecodeHexPreview(bytes, 512);
    } catch {
      return '';
    }
  }, [clsBytecode?.bytes_base64]);

  const staticFields = useMemo(
    () =>
      (clsInfo?.fields ?? []).filter((f) => (f.modifiers || '').split(/\s+/).includes('static')),
    [clsInfo?.fields]
  );

  const handleCopy = async (text: string) => {
    if (!text) return;
    const ok = await copyText(text);
    if (ok) pushToast(t('ji.copied'), 'success', 1600);
  };

  const selectedLoaderThreadRefs = useMemo(() => {
    if (!selectedLoader?.thread_refs) return [];
    if (Array.isArray(selectedLoader.thread_refs)) return selectedLoader.thread_refs;
    return asArray<Record<string, unknown>>(asRecord(selectedLoader.thread_refs).threads);
  }, [selectedLoader]);

  const activeLoaderLabel = useMemo(() => {
    if (!selectedLoader && !clsLoaderId) return '';
    if (selectedLoader) {
      return (
        selectedLoader.jar_label ||
        selectedLoader.jar_id ||
        selectedLoader.display_name ||
        simpleClassName(selectedLoader.class_name) ||
        selectedLoader.loader_id
      );
    }
    return clsLoaderId;
  }, [clsLoaderId, selectedLoader]);

  const sourceSegmentValue =
    clsSource === 'classpath' ? 'classpath' : clsSource === 'loaded' ? 'loaded' : 'all';

  return (
    <div className="flex min-h-0 flex-1 gap-3 overflow-hidden" data-testid="ji-panel-classes">
      {/* Left pane: Collapsible ClassLoader hierarchy tree */}
      {treeCollapsed ? (
        <div className="flex shrink-0 flex-col items-center gap-1 rounded-lg border border-border bg-card p-2">
          <Button
            type="button"
            size="icon-sm"
            variant="ghost"
            aria-label={t('ji.cl_toggle_pane')}
            data-testid="ji-cl-expand-btn"
            onClick={() => setTreeCollapsed(false)}
          >
            <HugeiconsIcon icon={PanelLeftOpenIcon} strokeWidth={2} />
          </Button>
          <HugeiconsIcon
            icon={Layers01Icon}
            strokeWidth={2}
            className="size-4 text-muted-foreground"
          />
        </div>
      ) : (
        <aside
          className="flex w-72 shrink-0 flex-col gap-2 rounded-lg border border-border bg-card p-3 overflow-hidden"
          data-testid="ji-cl-tree-pane"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1 text-xs font-semibold text-foreground">
              <HugeiconsIcon
                icon={Layers01Icon}
                strokeWidth={2}
                className="size-4 text-muted-foreground"
              />
              <span>{t('ji.cl_title')}</span>
              {clTreeData?.total_loaders !== undefined && (
                <Badge variant="secondary" className="font-mono text-3xs">
                  <span>{clTreeData.total_loaders}</span>
                </Badge>
              )}
            </div>
            <div className="flex items-center gap-1">
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="ji-classloaders-run-btn"
                disabled={liveDisabled || loadersLoading}
                onClick={onRefreshLoaders}
              >
                {loadersLoading ? (
                  <Spinner className="size-3" />
                ) : (
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                )}
                <span>{t('ji.cl_refresh')}</span>
              </Button>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('ji.cl_toggle_pane')}
                data-testid="ji-cl-collapse-btn"
                onClick={() => setTreeCollapsed(true)}
              >
                <HugeiconsIcon icon={PanelLeftCloseIcon} strokeWidth={2} />
              </Button>
            </div>
          </div>

          <Input
            size="sm"
            value={loaderFilter}
            onChange={(e) => setLoaderFilter(e.target.value)}
            placeholder={t('ji.cl_filter_placeholder')}
            data-testid="ji-cl-filter-input"
          />

          <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
            <div className="flex flex-col gap-1">
              {/* Root "All Loaders" pseudo-node */}
              <button
                type="button"
                data-testid="ji-cl-all-node"
                onClick={() => onSelectLoader(null)}
                className={cn(
                  'flex items-center justify-between gap-2 rounded-md px-2 py-1 text-left text-xs transition-colors hover:bg-muted/60',
                  !selectedLoader && !clsLoaderId && 'bg-muted font-medium text-foreground'
                )}
              >
                <span className="truncate">{t('ji.cl_all_loaders')}</span>
                {clTreeData?.total_loaders !== undefined && (
                  <span className="font-mono text-3xs text-muted-foreground">
                    {clTreeData.total_loaders}
                  </span>
                )}
              </button>

              {flattenedLoaders.map((row) => {
                const node = row.node;
                const isSelected =
                  selectedLoader?.loader_id === node.loader_id ||
                  (!selectedLoader && clsLoaderId === node.loader_id);
                const ctxCount = node.context_refs?.length ?? 0;
                const firstCtx = ctxCount > 0 ? formatContextRef(node.context_refs![0]) : '';
                const hasJar =
                  Boolean(node.jar_id) ||
                  Boolean(node.jar_label) ||
                  node.loader_id.startsWith('jar_');
                const primaryLabel =
                  node.jar_label ||
                  node.display_name ||
                  simpleClassName(node.class_name) ||
                  node.loader_id;

                return (
                  <div
                    key={node.loader_id}
                    data-testid="ji-cl-row"
                    style={{ paddingLeft: `${Math.min(row.depth, 6) * 12}px` }}
                    className={cn(
                      'flex flex-col gap-1 rounded-md px-2 py-1 transition-colors hover:bg-muted/60',
                      isSelected && 'bg-muted/80 ring-1 ring-border'
                    )}
                  >
                    <div className="flex items-center gap-1">
                      {row.hasChildren ? (
                        <button
                          type="button"
                          className="shrink-0 p-1 text-muted-foreground hover:text-foreground"
                          onClick={(e) => {
                            e.stopPropagation();
                            onToggleExpandLoader(node.loader_id);
                          }}
                        >
                          <HugeiconsIcon
                            icon={row.expanded ? ArrowDown01Icon : ArrowRight01Icon}
                            strokeWidth={2}
                            className="size-3"
                          />
                        </button>
                      ) : (
                        <span className="inline-block w-4 shrink-0" />
                      )}
                      <button
                        type="button"
                        onClick={() => onSelectLoader(node)}
                        title={`${node.class_name} (${node.loader_id})`}
                        className="flex min-w-0 flex-1 flex-col gap-1 text-left"
                      >
                        <div className="flex items-center gap-1">
                          <span className="min-w-0 flex-1 truncate font-mono text-2xs font-medium text-foreground">
                            {primaryLabel}
                          </span>
                          {typeof node.loaded_classes_count === 'number' &&
                            node.loaded_classes_count >= 0 && (
                              <span className="shrink-0 font-mono text-3xs text-muted-foreground">
                                {node.loaded_classes_count}
                              </span>
                            )}
                        </div>
                        <div className="flex flex-wrap items-center gap-1">
                          {hasJar && (
                            <Badge variant="info" className="font-mono text-3xs">
                              <span className="max-w-32 truncate">
                                {node.jar_id || t('ji.cl_jar_badge')}
                              </span>
                            </Badge>
                          )}
                          {ctxCount > 0 && (
                            <Badge variant="success" className="font-mono text-3xs">
                              <span className="max-w-28 truncate">
                                {firstCtx || t('ji.cl_web_badge')}
                              </span>
                            </Badge>
                          )}
                          <span className="truncate font-mono text-3xs text-muted-foreground">
                            {node.loader_id}
                          </span>
                        </div>
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          </ScrollArea>

          {/* Compact selected loader metadata drawer */}
          {selectedLoader && (
            <details
              className="flex shrink-0 flex-col gap-2 border-t border-border pt-2"
              data-testid="ji-cl-detail"
            >
              <summary className="flex cursor-pointer items-center justify-between gap-2 text-2xs font-semibold text-foreground select-none">
                <span className="truncate">{t('ji.cl_meta_title')}</span>
                <span className="font-mono text-3xs text-muted-foreground">
                  {selectedLoader.urls?.length ?? 0} URL
                </span>
              </summary>
              <div className="flex flex-col gap-2 pt-2 text-3xs">
                <div className="flex items-center justify-between gap-1">
                  <span className="truncate font-mono text-muted-foreground">
                    {selectedLoader.loader_id}
                  </span>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={t('ji.copy_btn')}
                    onClick={() => void handleCopy(selectedLoader.loader_id)}
                  >
                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                  </Button>
                </div>
                {!isBootstrapClassloaderId(selectedLoader.loader_id) && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    className="self-start"
                    data-testid="ji-cl-handoff-objects"
                    onClick={() => onHandoffLoaderToObjects(selectedLoader.loader_id)}
                  >
                    <span>{t('ji.cl_handoff_objects')}</span>
                  </Button>
                )}
                <ScrollArea variant="compact" className="max-h-36" viewportClassName="pe-2">
                  <div className="flex flex-col gap-1 font-mono">
                    {selectedLoader.jar_id && (
                      <div className="break-all text-foreground">
                        {`${selectedLoader.jar_id}${selectedLoader.jar_label ? ` (${selectedLoader.jar_label})` : ''}`}
                      </div>
                    )}
                    {(selectedLoader.context_refs ?? []).length > 0 && (
                      <>
                        <div className="font-sans font-semibold text-muted-foreground">
                          {t('ji.cl_context_refs')} ({selectedLoader.context_refs!.length})
                        </div>
                        {selectedLoader.context_refs!.map((cr, idx) => (
                          <div key={idx} className="break-all text-foreground">
                            {formatContextRef(cr)}
                          </div>
                        ))}
                      </>
                    )}
                    {selectedLoaderThreadRefs.length > 0 && (
                      <>
                        <div className="font-sans font-semibold text-muted-foreground">
                          {t('ji.cl_thread_refs')} ({selectedLoaderThreadRefs.length})
                        </div>
                        {selectedLoaderThreadRefs.slice(0, 8).map((tr, idx) => (
                          <div key={idx} className="break-all text-foreground">
                            #{asStr(tr.id, '?')} {asStr(tr.name)}
                          </div>
                        ))}
                      </>
                    )}
                    {(selectedLoader.urls ?? []).length > 0 && (
                      <>
                        <div className="font-sans font-semibold text-muted-foreground">
                          {t('ji.cl_urls')} ({selectedLoader.urls!.length})
                        </div>
                        {selectedLoader.urls!.slice(0, 12).map((u, idx) => (
                          <div key={idx} className="break-all text-foreground">
                            {u}
                          </div>
                        ))}
                      </>
                    )}
                  </div>
                </ScrollArea>
              </div>
            </details>
          )}
        </aside>
      )}

      {/* Center pane: Class search bar + results table */}
      <div className="flex min-w-0 flex-1 flex-col gap-3 overflow-hidden">
        <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3">
          <div className="flex flex-wrap items-center gap-2">
            <SegmentedControl
              size="sm"
              value={sourceSegmentValue}
              onValueChange={(v) => {
                if (v === 'loaded' || v === 'classpath' || v === 'all') {
                  onChangeSource(v);
                }
              }}
              aria-label={t('ji.classes_source')}
            >
              <SegmentedControlItem value="loaded" data-testid="ji-classes-source-loaded">
                <span>{t('ji.classes_source_loaded')}</span>
              </SegmentedControlItem>
              <SegmentedControlItem value="classpath" data-testid="ji-classes-source-classpath">
                <span>{t('ji.classes_source_classpath')}</span>
              </SegmentedControlItem>
              <SegmentedControlItem value="all" data-testid="ji-classes-source-all">
                <span>{t('ji.classes_source_all')}</span>
              </SegmentedControlItem>
            </SegmentedControl>

            <NativeSelect
              size="sm"
              className="w-28"
              disabled={liveDisabled}
              value={clsMatch}
              aria-label={t('ji.classes_match')}
              onChange={(e) => onChangeMatch(e.target.value)}
            >
              <NativeSelectOption value="contains">
                {t('ji.classes_match_contains')}
              </NativeSelectOption>
              <NativeSelectOption value="glob">{t('ji.classes_match_glob')}</NativeSelectOption>
              <NativeSelectOption value="exact">{t('ji.classes_match_exact')}</NativeSelectOption>
              <NativeSelectOption value="prefix">{t('ji.classes_match_prefix')}</NativeSelectOption>
            </NativeSelect>

            <Input
              size="sm"
              className="min-w-44 flex-1"
              disabled={liveDisabled}
              data-testid="ji-classes-pattern-input"
              value={clsPattern}
              onChange={(e) => onChangePattern(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !liveDisabled && clsPattern.trim()) {
                  onSearchClasses();
                }
              }}
              placeholder={t('ji.classes_pattern_placeholder')}
            />

            <Button
              type="button"
              size="sm"
              data-testid="ji-classes-search-btn"
              disabled={
                liveDisabled || classesLoading || (clsPattern.trim().length === 0 && !clsLoaderId)
              }
              onClick={onSearchClasses}
            >
              {classesLoading ? (
                <Spinner className="size-3" />
              ) : (
                <HugeiconsIcon icon={Search01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              <span>{t('ji.search_btn')}</span>
            </Button>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-2 text-2xs">
            <div className="flex flex-wrap items-center gap-2">
              {activeLoaderLabel && (
                <Badge
                  variant="info"
                  className="font-mono text-3xs"
                  data-testid="ji-classes-active-loader"
                >
                  <span className="max-w-56 truncate">
                    {t('ji.classes_loader_bound')}: {activeLoaderLabel}
                  </span>
                  <button
                    type="button"
                    className="ms-1 text-current hover:opacity-75"
                    aria-label={t('ji.classes_loader_clear')}
                    onClick={onClearLoaderFilter}
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                  </button>
                </Badge>
              )}
            </div>
            <span className="font-mono text-muted-foreground">
              {t('ji.classes_results_count', { count: visibleClasses.length })}
            </span>
          </div>
        </div>

        <ScrollArea
          orientation="both"
          className="min-h-0 min-w-0 flex-1 rounded-lg border border-border bg-card"
          viewportRef={classVirtual.viewportCallbackRef}
          viewportClassName="pe-4 pb-4"
        >
          <Table containerClassName="overflow-visible" className="min-w-[540px]">
            <TableHeader>
              <TableRow>
                <TableHead>{t('ji.classes_col_name')}</TableHead>
                <TableHead className="w-28">{t('ji.classes_col_source')}</TableHead>
                <TableHead className="w-44">{t('ji.classes_col_loader')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody ref={classVirtual.tbodyRef}>
              {classVirtual.virtualLayout.topSpacerHeight > 0 && (
                <TableRow aria-hidden="true">
                  <TableCell
                    colSpan={3}
                    style={{ height: classVirtual.virtualLayout.topSpacerHeight, padding: 0 }}
                  />
                </TableRow>
              )}
              {visibleClasses
                .slice(classVirtual.virtualLayout.startIndex, classVirtual.virtualLayout.endIndex)
                .map((item, idx) => (
                  <TableRow
                    key={`${item.class_name}:${item.loader_id ?? ''}:${idx}`}
                    data-testid="ji-class-row"
                    className={cn(
                      'cursor-pointer',
                      selectedClass?.class_name === item.class_name &&
                        selectedClass?.loader_id === item.loader_id &&
                        'bg-muted/70'
                    )}
                    onClick={() => onSelectClass(item)}
                  >
                    <TableCell className="font-mono text-xs break-all">{item.class_name}</TableCell>
                    <TableCell className="font-mono text-2xs">
                      <Badge variant="outline" className="text-3xs">
                        <span>{asStr(asRecord(item).index_source || item.source, '-')}</span>
                      </Badge>
                    </TableCell>
                    <TableCell className="font-mono text-2xs break-all text-muted-foreground">
                      {item.jar_label || item.jar_id || item.loader_id || '-'}
                    </TableCell>
                  </TableRow>
                ))}
              {classVirtual.virtualLayout.bottomSpacerHeight > 0 && (
                <TableRow aria-hidden="true">
                  <TableCell
                    colSpan={3}
                    style={{ height: classVirtual.virtualLayout.bottomSpacerHeight, padding: 0 }}
                  />
                </TableRow>
              )}
            </TableBody>
          </Table>
        </ScrollArea>
      </div>

      {/* Right pane: Class details with Stage 3 reserved tabs */}
      <div
        className="flex w-96 shrink-0 flex-col gap-3 rounded-lg border border-border bg-card p-4 overflow-hidden"
        data-testid="ji-class-detail"
      >
        {selectedClass ? (
          <>
            <div className="flex flex-col gap-2">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 font-mono text-xs font-semibold break-all text-foreground">
                  {selectedClass.class_name}
                </div>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  aria-label={t('ji.copy_btn')}
                  onClick={() => void handleCopy(selectedClass.class_name)}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                </Button>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="ji-class-download-btn"
                  disabled={
                    liveDisabled ||
                    downloadingClass ||
                    asRecord(clsInfo).bytecode_available === false
                  }
                  onClick={onDownloadClass}
                >
                  <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                  <span>
                    {downloadingClass ? t('ji.classes_downloading') : t('ji.classes_download')}
                  </span>
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="ji-class-search-objects-btn"
                  onClick={() => onSearchObjectsForClass(selectedClass.class_name)}
                >
                  <HugeiconsIcon icon={Search01Icon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('ji.classes_search_objects')}</span>
                </Button>
              </div>
            </div>

            <Tabs
              value={detailTab}
              onValueChange={(v) => {
                if (v === 'overview' || v === 'bytecode' || v === 'decompile' || v === 'statics') {
                  setDetailTab(v);
                }
              }}
              className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
            >
              <TabsList size="sm" className="w-full">
                <TabsTrigger value="overview" data-testid="ji-class-tab-overview">
                  <span>{t('ji.classes_tab_overview')}</span>
                </TabsTrigger>
                <TabsTrigger value="bytecode" data-testid="ji-class-tab-bytecode">
                  <span>{t('ji.classes_tab_bytecode')}</span>
                </TabsTrigger>
                <TabsTrigger value="decompile" data-testid="ji-class-tab-decompile">
                  <span>{t('ji.classes_tab_decompile')}</span>
                </TabsTrigger>
                <TabsTrigger value="statics" data-testid="ji-class-tab-statics">
                  <span>{t('ji.classes_tab_statics')}</span>
                </TabsTrigger>
              </TabsList>

              <TabsContent
                value="overview"
                className="flex min-h-0 flex-1 flex-col overflow-hidden"
              >
                <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                  {clsInfo ? (
                    <div className="flex flex-col gap-2 text-2xs">
                      <div className="flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2">
                        <div>
                          <span className="text-muted-foreground">{t('ji.classes_super')}: </span>
                          {(() => {
                            const superName = asStr(
                              asRecord(clsInfo).superclass || clsInfo.super_class,
                              ''
                            );
                            if (!superName) return <span className="font-mono">-</span>;
                            return (
                              <button
                                type="button"
                                className="font-mono text-primary underline-offset-2 hover:underline break-all text-left"
                                onClick={() => onInspectClassName(superName, clsInfo.loader_id)}
                              >
                                {superName}
                              </button>
                            );
                          })()}
                        </div>
                        {(clsInfo.interfaces ?? []).length > 0 && (
                          <div className="flex flex-wrap items-center gap-1">
                            <span className="text-muted-foreground">
                              {t('ji.classes_interfaces')}:
                            </span>
                            {clsInfo.interfaces!.map((iface) => (
                              <button
                                key={iface}
                                type="button"
                                className="font-mono text-primary underline-offset-2 hover:underline break-all"
                                onClick={() => onInspectClassName(iface, clsInfo.loader_id)}
                              >
                                {iface}
                              </button>
                            ))}
                          </div>
                        )}
                        <div className="flex items-start justify-between gap-1">
                          <div className="min-w-0 break-all">
                            <span className="text-muted-foreground">
                              {t('ji.classes_codesource')}:{' '}
                            </span>
                            <span className="font-mono text-foreground">
                              {clsInfo.code_source || '-'}
                            </span>
                          </div>
                          {clsInfo.code_source && (
                            <Button
                              type="button"
                              size="icon-xs"
                              variant="ghost"
                              aria-label={t('ji.copy_btn')}
                              onClick={() => void handleCopy(clsInfo.code_source!)}
                            >
                              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                            </Button>
                          )}
                        </div>
                      </div>

                      {(clsInfo.constructors ?? []).length > 0 && (
                        <>
                          <div className="pt-1 font-semibold text-foreground">
                            {t('ji.classes_constructors')} ({clsInfo.constructors!.length})
                          </div>
                          <div className="flex flex-col gap-1 font-mono">
                            {clsInfo.constructors!.map((c, idx) => (
                              <div key={idx} className="break-all text-foreground">
                                {c.modifiers ? `${c.modifiers} ` : ''}
                                {simpleClassName(clsInfo.class_name)}({(c.params ?? []).join(', ')})
                              </div>
                            ))}
                          </div>
                        </>
                      )}

                      <div className="pt-1 font-semibold text-foreground">
                        {t('ji.classes_fields')} ({clsInfo.fields?.length ?? 0})
                      </div>
                      <div className="flex flex-col gap-1 font-mono">
                        {(clsInfo.fields ?? []).map((f, i) => (
                          <div key={i} className="break-all text-foreground">
                            {f.modifiers ? `${f.modifiers} ` : ''}
                            {f.type} {f.name}
                          </div>
                        ))}
                      </div>

                      <div className="pt-1 font-semibold text-foreground">
                        {t('ji.classes_methods')} ({clsInfo.methods?.length ?? 0})
                      </div>
                      <div className="flex flex-col gap-1 font-mono">
                        {(clsInfo.methods ?? []).map((m, i) => (
                          <div key={i} className="break-all text-foreground">
                            {m.modifiers ? `${m.modifiers} ` : ''}
                            {m.return_type} {m.name}({(m.params ?? []).join(', ')})
                          </div>
                        ))}
                      </div>
                    </div>
                  ) : (
                    <p className="text-xs text-muted-foreground">{t('ji.classes_detail_empty')}</p>
                  )}
                </ScrollArea>
              </TabsContent>

              <TabsContent
                value="bytecode"
                className="flex min-h-0 flex-1 flex-col overflow-hidden"
              >
                <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                  <div className="flex flex-col gap-3">
                    <div className="flex items-center gap-2">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="ji-class-fetch-bytecode-btn"
                        disabled={
                          liveDisabled ||
                          loadingBytecode ||
                          asRecord(clsInfo).bytecode_available === false
                        }
                        onClick={onFetchBytecode}
                      >
                        {loadingBytecode ? (
                          <Spinner className="size-3" />
                        ) : (
                          <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                        )}
                        <span>{t('ji.classes_load_bytecode')}</span>
                      </Button>
                    </div>

                    {clsBytecode && clsBytecode.class_name === selectedClass.class_name ? (
                      <div className="flex flex-col gap-2 text-2xs">
                        <div className="flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2 font-mono">
                          <div className="text-muted-foreground">
                            {t('ji.classes_bytecode_preview_note', {
                              shown: Math.min(clsBytecode.size, 512),
                              total: clsBytecode.size,
                              major: clsBytecode.classfile_major ?? 0,
                              minor: clsBytecode.classfile_minor ?? 0,
                            })}
                          </div>
                          {clsBytecode.sha256 && (
                            <div className="break-all text-3xs text-muted-foreground">
                              SHA-256: {clsBytecode.sha256}
                            </div>
                          )}
                        </div>
                        {bytecodeHex && (
                          <pre className="rounded-md bg-muted/40 p-2 font-mono text-3xs whitespace-pre overflow-hidden text-foreground">
                            {bytecodeHex}
                          </pre>
                        )}
                      </div>
                    ) : (
                      <p className="text-2xs text-muted-foreground">
                        {t('ji.classes_bytecode_empty')}
                      </p>
                    )}
                  </div>
                </ScrollArea>
              </TabsContent>

              <TabsContent
                value="decompile"
                className="flex min-h-0 flex-1 flex-col overflow-hidden"
                data-testid="ji-class-decompile-slot"
              >
                <div className="flex flex-col gap-2 rounded-lg border border-dashed border-border bg-muted/30 p-4 text-xs">
                  <div className="font-semibold text-foreground">
                    {t('ji.classes_decompile_stage3_title')}
                  </div>
                  <p className="text-2xs text-muted-foreground">
                    {t('ji.classes_decompile_stage3_desc')}
                  </p>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    className="self-start"
                    disabled={
                      liveDisabled ||
                      downloadingClass ||
                      asRecord(clsInfo).bytecode_available === false
                    }
                    onClick={onDownloadClass}
                  >
                    <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                    <span>{t('ji.classes_download')}</span>
                  </Button>
                </div>
              </TabsContent>

              <TabsContent
                value="statics"
                className="flex min-h-0 flex-1 flex-col overflow-hidden"
                data-testid="ji-class-statics-slot"
              >
                <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                  <div className="flex flex-col gap-3">
                    <div className="flex flex-col gap-1 rounded-lg border border-dashed border-border bg-muted/30 p-3 text-2xs">
                      <div className="font-semibold text-foreground">
                        {t('ji.classes_statics_stage3_title')}
                      </div>
                      <p className="text-muted-foreground">{t('ji.classes_statics_stage3_desc')}</p>
                    </div>
                    {staticFields.length === 0 ? (
                      <p className="text-2xs text-muted-foreground">
                        {t('ji.classes_statics_none')}
                      </p>
                    ) : (
                      <div className="flex flex-col gap-1 font-mono text-2xs">
                        {staticFields.map((f, idx) => (
                          <div
                            key={idx}
                            className="rounded-md border border-border/60 bg-background p-2 break-all text-foreground"
                          >
                            {f.modifiers ? `${f.modifiers} ` : ''}
                            {f.type} {f.name}
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                </ScrollArea>
              </TabsContent>
            </Tabs>
          </>
        ) : (
          <p className="text-xs text-muted-foreground">{t('ji.classes_detail_empty')}</p>
        )}
      </div>
    </div>
  );
};
