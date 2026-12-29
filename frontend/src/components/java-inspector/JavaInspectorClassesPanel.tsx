import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  CodeIcon,
  Copy01Icon,
  Download01Icon,
  Layers01Icon,
  PanelLeftCloseIcon,
  PanelLeftOpenIcon,
  PlayIcon,
  RefreshIcon,
  Search01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldLabel } from '@/components/ui/field';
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
import { Textarea } from '@/components/ui/textarea';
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
} from '@/lib/java/javaInspectorHelpers';
import { formatLocalDateTime } from '@/lib/time';
import type {
  JavaInspectorClassBytecodeData,
  JavaInspectorClassDecompileData,
  JavaInspectorClassInfoData,
  JavaInspectorClassItem,
  JavaInspectorClassTamperCheckData,
  JavaInspectorClassloaderNode,
  JavaInspectorClassloadersTreeData,
  JavaInspectorStaticFieldItem,
  JavaInspectorTamperStatus,
} from '@/types';

import {
  asArray,
  asRecord,
  asStr,
  formatContextRef,
  simpleClassName,
  splitJavaClassName,
} from './shared';

export type ClassDetailTab = 'overview' | 'bytecode' | 'decompile' | 'statics' | 'tamper';

interface SourceDiffRow {
  lineNumber: number;
  diskLine: string;
  memoryLine: string;
  changed: boolean;
}

function buildSourceDiffRows(diskSource?: string, memorySource?: string): SourceDiffRow[] {
  const diskLines = (diskSource ?? '').replace(/\r\n/g, '\n').split('\n');
  const memLines = (memorySource ?? '').replace(/\r\n/g, '\n').split('\n');
  const maxLen = Math.max(diskLines.length, memLines.length);
  const rows: SourceDiffRow[] = [];
  for (let i = 0; i < maxLen; i += 1) {
    const diskLine = diskLines[i] ?? '';
    const memoryLine = memLines[i] ?? '';
    rows.push({
      lineNumber: i + 1,
      diskLine,
      memoryLine,
      changed: diskLine !== memoryLine,
    });
  }
  return rows;
}

function normalizeComparableLoaderId(loaderId?: string): string {
  const trimmed = (loaderId ?? '').trim();
  if (!trimmed || isBootstrapClassloaderId(trimmed)) return '';
  return trimmed;
}

function matchesSelectedLoader(expected?: string, actual?: string): boolean {
  const exp = normalizeComparableLoaderId(expected);
  const act = normalizeComparableLoaderId(actual);
  if (!exp || !act) return true;
  return exp === act;
}

function resolveTamperStatus(data: JavaInspectorClassTamperCheckData): JavaInspectorTamperStatus {
  if (
    data.tamper_status === 'clean' ||
    data.tamper_status === 'reconstituted_equivalent' ||
    data.tamper_status === 'tampered' ||
    data.tamper_status === 'partial'
  ) {
    return data.tamper_status;
  }
  if (!data.memory_available || !data.disk_available) {
    return 'partial';
  }
  if (data.tampered) {
    return 'tampered';
  }
  const rawDiff =
    data.raw_bytes_differ ??
    (Boolean(data.memory_sha256) &&
      Boolean(data.disk_sha256) &&
      data.memory_sha256 !== data.disk_sha256);
  if (rawDiff && data.semantic_match !== false) {
    return 'reconstituted_equivalent';
  }
  return 'clean';
}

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
  onExecuteWithLoader?: (loaderId: string) => void;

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
  clsDecompile: JavaInspectorClassDecompileData | null;
  clsTamper: JavaInspectorClassTamperCheckData | null;
  tamperStale?: boolean;
  bytecodeSource: 'auto' | 'memory' | 'disk';
  onChangeBytecodeSource: (src: 'auto' | 'memory' | 'disk') => void;
  loadingBytecode: boolean;
  loadingDecompile: boolean;
  loadingTamper: boolean;
  hotswapping: boolean;
  downloadingClass: boolean;
  detailTabRequest?: { tab: ClassDetailTab; nonce: number } | null;
  onSelectClass: (item: JavaInspectorClassItem) => void;
  onInspectClassName: (className: string, loaderId?: string) => void;
  onFetchBytecode: () => void;
  onDecompileClass: () => void;
  onTamperCheck: () => void;
  onHotSwap: (payload: { source?: string; classBytesB64?: string }) => Promise<boolean>;
  onDownloadDecompiledJava: () => void;
  onDownloadClass: () => void;
  onSearchObjectsForClass: (className: string) => void;
  onConstructMethodCall?: (payload: {
    className: string;
    methodName: string;
    params?: string[];
    modifiers?: string;
    returnType?: string;
    loaderId?: string;
  }) => void;
}

const SIMPLE_VALUE_CLASSES = new Set([
  'java.lang.String',
  'java.lang.Integer',
  'java.lang.Long',
  'java.lang.Boolean',
  'java.lang.Short',
  'java.lang.Byte',
  'java.lang.Double',
  'java.lang.Float',
  'java.lang.Character',
]);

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
  onExecuteWithLoader,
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
  clsDecompile,
  clsTamper,
  tamperStale = false,
  bytecodeSource,
  onChangeBytecodeSource,
  loadingBytecode,
  loadingDecompile,
  loadingTamper,
  hotswapping,
  downloadingClass,
  detailTabRequest,
  onSelectClass,
  onInspectClassName,
  onFetchBytecode,
  onDecompileClass,
  onTamperCheck,
  onHotSwap,
  onDownloadDecompiledJava,
  onDownloadClass,
  onSearchObjectsForClass,
  onConstructMethodCall,
}) => {
  const { t } = useI18n();
  const [treeCollapsed, setTreeCollapsed] = useState(false);
  const [loaderFilter, setLoaderFilter] = useState('');
  const [clMetaOpen, setClMetaOpen] = useState(false);
  const [detailTab, setDetailTab] = useState<ClassDetailTab>('overview');
  const [diffOnlyChanges, setDiffOnlyChanges] = useState(true);
  const [hotswapOpen, setHotswapOpen] = useState(false);
  const [hotswapMode, setHotswapMode] = useState<'source' | 'bytecode'>('source');
  const [hotswapSource, setHotswapSource] = useState('');
  const [hotswapB64, setHotswapB64] = useState('');
  const autoDecompileKeyRef = useRef('');
  const bytecodeUnavailable = asRecord(clsInfo).bytecode_available === false;

  useEffect(() => {
    if (detailTabRequest) {
      setDetailTab(detailTabRequest.tab);
    }
  }, [detailTabRequest]);

  // Auto-decompile newly selected class when staying on the Decompile (CFR) tab
  useEffect(() => {
    if (!selectedClass) {
      autoDecompileKeyRef.current = '';
      return;
    }
    if (detailTab !== 'decompile') return;
    if (liveDisabled || loadingDecompile || bytecodeUnavailable) return;
    if (clsDecompile && clsDecompile.class_name === selectedClass.class_name) return;
    const key = `${selectedClass.class_name}::${selectedClass.loader_id ?? ''}`;
    if (autoDecompileKeyRef.current === key) return;
    autoDecompileKeyRef.current = key;
    onDecompileClass();
  }, [
    bytecodeUnavailable,
    clsDecompile,
    detailTab,
    liveDisabled,
    loadingDecompile,
    onDecompileClass,
    selectedClass,
  ]);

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
    estimatedRowHeight: 46,
    overscan: 8,
    headerHeight: 36,
    defaultViewportHeight: 360,
    resetKey: `${siteId}:classes:${visibleClasses.length}:${clsLoaderId}`,
  });

  const activeBytecode = useMemo(() => {
    if (!selectedClass || !clsBytecode) return null;
    if (clsBytecode.class_name !== selectedClass.class_name) return null;
    if (!matchesSelectedLoader(selectedClass.loader_id, clsBytecode.loader_id)) return null;
    return clsBytecode;
  }, [clsBytecode, selectedClass]);

  const bytecodeHex = useMemo(() => {
    if (!activeBytecode?.bytes_base64) return '';
    try {
      const bytes = base64ToUint8Array(activeBytecode.bytes_base64);
      return formatBytecodeHexPreview(bytes, 512);
    } catch {
      return '';
    }
  }, [activeBytecode?.bytes_base64]);

  const activeDecompile = useMemo(() => {
    if (!selectedClass || !clsDecompile) return null;
    if (clsDecompile.class_name !== selectedClass.class_name) return null;
    if (!matchesSelectedLoader(selectedClass.loader_id, clsDecompile.loader_id)) return null;
    return clsDecompile;
  }, [clsDecompile, selectedClass]);

  const decompiledLines = useMemo(() => {
    if (!activeDecompile?.source_code) return [];
    return activeDecompile.source_code.replace(/\r\n/g, '\n').split('\n');
  }, [activeDecompile?.source_code]);

  const activeTamper = useMemo(() => {
    if (!selectedClass || !clsTamper) return null;
    if (clsTamper.class_name !== selectedClass.class_name) return null;
    if (!matchesSelectedLoader(selectedClass.loader_id, clsTamper.loader_id)) return null;
    return clsTamper;
  }, [clsTamper, selectedClass]);

  const tamperStatus = useMemo(
    () => (activeTamper ? resolveTamperStatus(activeTamper) : null),
    [activeTamper]
  );

  const tamperDiskSource = useMemo(() => {
    if (!activeTamper) return '';
    return (
      activeTamper.disk_source_path ||
      activeTamper.disk_source_kind ||
      asStr(asRecord(activeTamper).disk_source, '') ||
      clsInfo?.code_source ||
      clsInfo?.resource_path ||
      ''
    );
  }, [activeTamper, clsInfo?.code_source, clsInfo?.resource_path]);

  const tamperDiffRows = useMemo(() => {
    if (!activeTamper) return [];
    return buildSourceDiffRows(activeTamper.disk_source, activeTamper.memory_source);
  }, [activeTamper]);

  const visibleTamperDiffRows = useMemo(
    () => (diffOnlyChanges ? tamperDiffRows.filter((row) => row.changed) : tamperDiffRows),
    [diffOnlyChanges, tamperDiffRows]
  );

  const staticFieldRows = useMemo<JavaInspectorStaticFieldItem[]>(() => {
    if (Array.isArray(clsInfo?.static_fields)) {
      return clsInfo.static_fields;
    }
    return (clsInfo?.fields ?? [])
      .filter((f) => (f.modifiers || '').split(/\s+/).includes('static'))
      .map((f) => ({
        name: f.name,
        type: f.type || '-',
        modifiers: f.modifiers || 'static',
        value_preview: '-',
        is_null: false,
      }));
  }, [clsInfo?.fields, clsInfo?.static_fields]);

  const handleDetailTabChange = (nextVal: string) => {
    if (
      nextVal !== 'overview' &&
      nextVal !== 'bytecode' &&
      nextVal !== 'decompile' &&
      nextVal !== 'statics' &&
      nextVal !== 'tamper'
    ) {
      return;
    }
    setDetailTab(nextVal);
    if (
      nextVal === 'decompile' &&
      selectedClass &&
      !liveDisabled &&
      !loadingDecompile &&
      !bytecodeUnavailable &&
      activeDecompile === null
    ) {
      onDecompileClass();
    }
  };

  const handleOpenHotswap = () => {
    setHotswapSource(activeDecompile?.source_code ?? '');
    setHotswapB64(clsBytecode?.bytes_base64 ?? activeDecompile?.bytes_base64 ?? '');
    setHotswapMode(activeDecompile?.source_code ? 'source' : 'bytecode');
    setHotswapOpen(true);
  };

  const handleSubmitHotswap = async () => {
    if (hotswapMode === 'source') {
      if (!hotswapSource.trim()) {
        pushToast(t('ji.classes_hotswap_empty_input'), 'error', 2600);
        return;
      }
      const ok = await onHotSwap({ source: hotswapSource });
      if (ok) setHotswapOpen(false);
      return;
    }
    if (!hotswapB64.trim()) {
      pushToast(t('ji.classes_hotswap_empty_input'), 'error', 2600);
      return;
    }
    const ok = await onHotSwap({ classBytesB64: hotswapB64.trim() });
    if (ok) setHotswapOpen(false);
  };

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
        <div className="flex shrink-0 flex-col items-center gap-1 rounded-xl border border-border bg-card p-2">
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
          className="flex w-56 shrink-0 flex-col gap-2 rounded-xl border border-border bg-card p-3 overflow-hidden xl:w-64"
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
            <div className="flex shrink-0 items-center gap-1">
              <Button
                type="button"
                size="icon-xs"
                variant="outline"
                title={t('ji.cl_refresh')}
                aria-label={t('ji.cl_refresh')}
                data-testid="ji-classloaders-run-btn"
                disabled={liveDisabled || loadersLoading}
                onClick={onRefreshLoaders}
              >
                {loadersLoading ? (
                  <Spinner className="size-3" />
                ) : (
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
                )}
              </Button>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                title={t('ji.cl_toggle_pane')}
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
            aria-label={t('ji.cl_filter_placeholder')}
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
                const isBootstrap = isBootstrapClassloaderId(node.loader_id);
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
                    <div className="flex items-start gap-1">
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
                      {!isBootstrap && onExecuteWithLoader && (
                        <Button
                          type="button"
                          size="icon-xs"
                          variant="ghost"
                          className="shrink-0"
                          title={t('ji.cl_exec_with_loader')}
                          aria-label={t('ji.cl_exec_with_loader')}
                          data-testid={`ji-cl-row-exec-${node.loader_id}`}
                          onClick={(e) => {
                            e.stopPropagation();
                            onExecuteWithLoader(node.loader_id);
                          }}
                        >
                          <HugeiconsIcon icon={PlayIcon} strokeWidth={2} />
                        </Button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          </ScrollArea>

          {/* Selected loader quick actions (always visible) + collapsible metadata drawer */}
          {selectedLoader && (
            <div
              className="flex shrink-0 flex-col gap-2 border-t border-border pt-2"
              data-testid="ji-cl-detail"
            >
              <div className="flex items-center justify-between gap-1">
                <button
                  type="button"
                  aria-expanded={clMetaOpen}
                  data-testid="ji-cl-detail-toggle"
                  onClick={() => setClMetaOpen((prev) => !prev)}
                  className="flex min-w-0 flex-1 items-center gap-1 text-left text-2xs font-semibold text-foreground select-none hover:text-primary"
                >
                  <HugeiconsIcon
                    icon={clMetaOpen ? ArrowDown01Icon : ArrowRight01Icon}
                    strokeWidth={2}
                    className="size-3 shrink-0 text-muted-foreground"
                  />
                  <span className="truncate">{t('ji.cl_meta_title')}</span>
                  <span className="ms-auto shrink-0 font-mono text-3xs font-normal text-muted-foreground">
                    {selectedLoader.urls?.length ?? 0} URL
                  </span>
                </button>
                <Button
                  type="button"
                  size="icon-xs"
                  variant="ghost"
                  aria-label={t('ji.copy_btn')}
                  title={selectedLoader.loader_id}
                  onClick={() => void handleCopy(selectedLoader.loader_id)}
                >
                  <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                </Button>
              </div>

              {!isBootstrapClassloaderId(selectedLoader.loader_id) && (
                <div className="flex flex-wrap items-center gap-1">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="ji-cl-handoff-objects"
                    onClick={() => onHandoffLoaderToObjects(selectedLoader.loader_id)}
                  >
                    <span>{t('ji.cl_handoff_objects')}</span>
                  </Button>
                  {onExecuteWithLoader && (
                    <Button
                      type="button"
                      size="xs"
                      variant="secondary"
                      data-testid="ji-cl-exec-with-loader"
                      onClick={() => onExecuteWithLoader(selectedLoader.loader_id)}
                    >
                      <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                      <span>{t('ji.cl_exec_with_loader')}</span>
                    </Button>
                  )}
                </div>
              )}

              {clMetaOpen && (
                <ScrollArea variant="compact" className="max-h-28" viewportClassName="pe-2">
                  <div className="flex flex-col gap-1 font-mono text-3xs">
                    <div className="break-all text-muted-foreground">
                      {selectedLoader.loader_id}
                    </div>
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
              )}
            </div>
          )}
        </aside>
      )}

      {/* Center pane: Class search bar + results table */}
      <div className="flex min-w-48 flex-1 flex-col gap-3 overflow-hidden">
        <div className="flex flex-col gap-2 rounded-xl border border-border bg-card p-3">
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
              aria-label={t('ji.classes_pattern_placeholder')}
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
          className="min-h-0 min-w-0 flex-1 rounded-xl border border-border bg-card"
          viewportRef={classVirtual.viewportCallbackRef}
          viewportClassName="pe-4 pb-4"
        >
          {visibleClasses.length === 0 ? (
            <div
              data-testid="ji-classes-empty-guidance"
              className="flex min-h-48 flex-col items-center justify-center gap-2 p-6 text-center"
            >
              <HugeiconsIcon
                icon={Search01Icon}
                strokeWidth={1.8}
                className="size-6 text-muted-foreground/70"
              />
              <p className="max-w-sm text-xs leading-relaxed text-muted-foreground">
                {t('ji.classes_list_empty_hint')}
              </p>
            </div>
          ) : (
            <Table containerClassName="overflow-visible" className="w-full table-fixed">
              <TableHeader>
                <TableRow>
                  <TableHead>{t('ji.classes_col_name')}</TableHead>
                  <TableHead className="w-16">{t('ji.classes_col_source')}</TableHead>
                  <TableHead className="w-24">{t('ji.classes_col_loader')}</TableHead>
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
                  .map((item, idx) => {
                    const rawSource = asStr(asRecord(item).index_source || item.source, '-');
                    const compactSource =
                      rawSource === 'loaded_vector'
                        ? 'loaded'
                        : rawSource === 'loader_resource'
                          ? 'classpath'
                          : rawSource === 'fat_jar'
                            ? 'fat-jar'
                            : rawSource;
                    const rawLoader =
                      item.jar_label || item.jar_id || item.loader_class || item.loader_id || '-';
                    const compactLoader =
                      item.jar_label ||
                      item.jar_id ||
                      (item.loader_class
                        ? simpleClassName(item.loader_class)
                        : item.loader_id
                          ? simpleClassName(item.loader_id.split('@')[0])
                          : '-');
                    const { simpleName, packageName } = splitJavaClassName(item.class_name);
                    return (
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
                        <TableCell className="font-mono text-xs" title={item.class_name}>
                          <div className="flex min-w-0 flex-col">
                            <span className="truncate font-semibold text-foreground">
                              {simpleName}
                            </span>
                            {packageName && (
                              <span className="truncate text-3xs text-muted-foreground">
                                {packageName}
                              </span>
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="whitespace-nowrap font-mono text-2xs">
                          <Badge
                            variant="outline"
                            className="max-w-full px-2 text-3xs"
                            title={rawSource}
                          >
                            <span className="truncate">{compactSource}</span>
                          </Badge>
                        </TableCell>
                        <TableCell
                          className="whitespace-nowrap font-mono text-2xs text-muted-foreground"
                          title={rawLoader}
                        >
                          <div className="truncate">{compactLoader}</div>
                        </TableCell>
                      </TableRow>
                    );
                  })}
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
          )}
        </ScrollArea>
      </div>

      {/* Right pane: Class details with CFR Decompile & Live Static Fields */}
      <div
        className="flex w-[380px] min-w-0 max-w-full shrink flex-col gap-3 rounded-xl border border-border bg-card p-4 overflow-hidden xl:w-[460px] xl:shrink-0"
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
                  disabled={liveDisabled || downloadingClass || bytecodeUnavailable}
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
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="ji-class-tamper-check-btn"
                  disabled={liveDisabled || loadingTamper}
                  onClick={onTamperCheck}
                >
                  {loadingTamper ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  <span>
                    {loadingTamper ? t('ji.classes_tamper_running') : t('ji.classes_tamper_btn')}
                  </span>
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="ji-class-hotswap-btn"
                  disabled={liveDisabled || hotswapping}
                  onClick={handleOpenHotswap}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('ji.classes_hotswap_btn')}</span>
                </Button>
              </div>
            </div>

            <Tabs
              value={detailTab}
              onValueChange={handleDetailTabChange}
              className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
            >
              <TabsList size="sm" className="h-auto w-full flex-wrap justify-start gap-1">
                <TabsTrigger
                  value="overview"
                  className="flex-none shrink-0"
                  data-testid="ji-class-tab-overview"
                >
                  <span>{t('ji.classes_tab_overview')}</span>
                </TabsTrigger>
                <TabsTrigger
                  value="decompile"
                  className="flex-none shrink-0"
                  data-testid="ji-class-tab-decompile"
                >
                  <span>{t('ji.classes_tab_decompile_cfr')}</span>
                </TabsTrigger>
                <TabsTrigger
                  value="statics"
                  className="flex-none shrink-0"
                  data-testid="ji-class-tab-statics"
                >
                  <span>{t('ji.classes_tab_statics')}</span>
                </TabsTrigger>
                <TabsTrigger
                  value="bytecode"
                  className="flex-none shrink-0"
                  data-testid="ji-class-tab-bytecode"
                >
                  <span>{t('ji.classes_tab_bytecode')}</span>
                </TabsTrigger>
                <TabsTrigger
                  value="tamper"
                  className="flex-none shrink-0"
                  data-testid="ji-class-tab-tamper"
                >
                  <span>{t('ji.classes_tab_tamper')}</span>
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
                          <div
                            key={i}
                            className="flex items-start justify-between gap-1 rounded-sm px-1 py-1 hover:bg-muted/50"
                          >
                            <span className="min-w-0 flex-1 break-all text-foreground">
                              {m.modifiers ? `${m.modifiers} ` : ''}
                              {m.return_type} {m.name}({(m.params ?? []).join(', ')})
                            </span>
                            {onConstructMethodCall && (
                              <Button
                                type="button"
                                size="icon-xs"
                                variant="ghost"
                                className="shrink-0"
                                title={t('ji.classes_construct_call')}
                                aria-label={t('ji.classes_construct_call')}
                                data-testid={`ji-method-construct-call-${m.name}`}
                                onClick={() =>
                                  onConstructMethodCall({
                                    className: clsInfo.class_name,
                                    methodName: m.name,
                                    params: m.params,
                                    modifiers: m.modifiers,
                                    returnType: m.return_type,
                                    loaderId: clsInfo.loader_id || selectedClass.loader_id,
                                  })
                                }
                              >
                                <HugeiconsIcon icon={CodeIcon} strokeWidth={2} />
                              </Button>
                            )}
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
                value="decompile"
                className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
                data-testid="ji-class-decompile-panel"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1">
                    <Button
                      type="button"
                      size="xs"
                      variant={activeDecompile ? 'outline' : 'default'}
                      data-testid="ji-class-decompile-run-btn"
                      disabled={liveDisabled || loadingDecompile || bytecodeUnavailable}
                      onClick={onDecompileClass}
                    >
                      {loadingDecompile ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                      )}
                      <span>
                        {activeDecompile
                          ? t('ji.classes_decompile_rerun')
                          : t('ji.classes_decompile_run')}
                      </span>
                    </Button>
                    {activeDecompile?.source_code && (
                      <>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="ji-class-decompile-copy-btn"
                          onClick={() => void handleCopy(activeDecompile.source_code)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          <span>{t('ji.classes_decompile_copy')}</span>
                        </Button>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="ji-class-decompile-download-java-btn"
                          onClick={onDownloadDecompiledJava}
                        >
                          <HugeiconsIcon
                            icon={Download01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          <span>{t('ji.classes_decompile_download_java')}</span>
                        </Button>
                      </>
                    )}
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-2xs text-muted-foreground">
                      {t('ji.classes_source_label')}
                    </span>
                    <SegmentedControl
                      size="sm"
                      value={bytecodeSource}
                      onValueChange={(val) => {
                        if (val === 'auto' || val === 'memory' || val === 'disk') {
                          onChangeBytecodeSource(val);
                        }
                      }}
                      aria-label={t('ji.classes_source_label')}
                      data-testid="ji-class-bytecode-source-control"
                    >
                      <SegmentedControlItem value="auto">
                        {t('ji.classes_source_auto')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="memory">
                        {t('ji.classes_source_memory')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="disk">
                        {t('ji.classes_source_disk')}
                      </SegmentedControlItem>
                    </SegmentedControl>
                  </div>
                </div>

                {activeDecompile && (
                  <div className="flex flex-wrap items-center gap-1 text-3xs">
                    <Badge variant="secondary" className="font-mono text-3xs">
                      <span className="truncate">{activeDecompile.decompiler || 'CFR'}</span>
                    </Badge>
                    {activeDecompile.size > 0 && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span>{activeDecompile.size} B</span>
                      </Badge>
                    )}
                    {activeDecompile.sha256 && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span className="truncate">{activeDecompile.sha256.slice(0, 12)}</span>
                      </Badge>
                    )}
                    {activeDecompile.effective_source && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span>
                          {t('ji.classes_effective_source', {
                            source: activeDecompile.effective_source,
                          })}
                        </span>
                      </Badge>
                    )}
                    {activeDecompile.memory_engine && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span>
                          {t('ji.classes_memory_engine', {
                            engine: activeDecompile.memory_engine,
                          })}
                        </span>
                      </Badge>
                    )}
                    {(activeDecompile.inner_classes?.length ?? 0) > 0 && (
                      <Badge variant="info" className="font-mono text-3xs">
                        <span>
                          {t('ji.classes_decompile_inner_classes', {
                            count: activeDecompile.inner_classes!.length,
                          })}
                        </span>
                      </Badge>
                    )}
                  </div>
                )}
                {activeDecompile?.memory_unavailable_reason && (
                  <div className="rounded-md border border-status-warn-border bg-status-warn-subtle p-2 text-2xs text-status-warn-fg">
                    {t('ji.classes_memory_unavailable', {
                      reason: activeDecompile.memory_unavailable_reason,
                    })}
                  </div>
                )}

                {activeDecompile?.warnings && activeDecompile.warnings.length > 0 && (
                  <div
                    data-testid="ji-class-decompile-warnings"
                    className="flex flex-col gap-1 rounded-md border border-status-warn-border bg-status-warn-subtle p-2 text-2xs text-status-warn-fg"
                  >
                    <div className="flex items-center gap-1 font-semibold">
                      <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                      <span>{t('ji.classes_decompile_warnings')}</span>
                    </div>
                    {activeDecompile.warnings.map((w, idx) => (
                      <div key={idx} className="font-mono text-3xs break-words">
                        {w}
                      </div>
                    ))}
                  </div>
                )}

                {bytecodeUnavailable ? (
                  <p className="text-2xs text-muted-foreground">
                    {t('ji.classes_decompile_unavailable')}
                  </p>
                ) : loadingDecompile && !activeDecompile ? (
                  <div className="flex items-center gap-2 rounded-md border border-border bg-muted/20 p-4 text-xs text-muted-foreground">
                    <Spinner className="size-4" />
                    <span>{t('ji.classes_decompile_loading')}</span>
                  </div>
                ) : activeDecompile && decompiledLines.length > 0 ? (
                  <ScrollArea
                    orientation="both"
                    className="min-h-0 flex-1 rounded-md border border-border bg-background"
                    viewportClassName="p-4"
                  >
                    <div
                      className="flex flex-col font-mono text-2xs leading-relaxed"
                      data-testid="ji-class-decompile-source"
                    >
                      {decompiledLines.map((line, idx) => (
                        <div key={idx} className="flex items-start gap-3">
                          <span
                            aria-hidden="true"
                            className="w-8 shrink-0 text-right font-mono tabular-nums text-muted-foreground/70 select-none"
                          >
                            {idx + 1}
                          </span>
                          <span className="whitespace-pre text-foreground">
                            {line.length > 0 ? line : ' '}
                          </span>
                        </div>
                      ))}
                    </div>
                  </ScrollArea>
                ) : (
                  <p className="text-2xs text-muted-foreground">
                    {t('ji.classes_decompile_empty')}
                  </p>
                )}
              </TabsContent>

              <TabsContent
                value="statics"
                className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
                data-testid="ji-class-statics-panel"
              >
                <div className="flex items-center justify-between gap-2 text-2xs text-muted-foreground">
                  <span className="font-mono">
                    {t('ji.classes_statics_count', { count: staticFieldRows.length })}
                  </span>
                </div>

                {staticFieldRows.length === 0 ? (
                  <p className="text-2xs text-muted-foreground">{t('ji.classes_statics_none')}</p>
                ) : (
                  <ScrollArea
                    orientation="both"
                    className="min-h-0 flex-1 rounded-md border border-border bg-background"
                    viewportClassName="pe-4 pb-4"
                  >
                    <Table containerClassName="overflow-visible" className="min-w-[440px]">
                      <TableHeader>
                        <TableRow>
                          <TableHead>{t('ji.classes_statics_col_name')}</TableHead>
                          <TableHead>{t('ji.classes_statics_col_type')}</TableHead>
                          <TableHead>{t('ji.classes_statics_col_modifiers')}</TableHead>
                          <TableHead>{t('ji.classes_statics_col_value')}</TableHead>
                          <TableHead align="end">{t('ji.classes_statics_col_actions')}</TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {staticFieldRows.map((sf, idx) => {
                          const targetSearchClass =
                            sf.value_class && !SIMPLE_VALUE_CLASSES.has(sf.value_class)
                              ? sf.value_class
                              : selectedClass.class_name;
                          return (
                            <TableRow
                              key={`${sf.name}:${idx}`}
                              data-testid={`ji-static-field-row-${sf.name}`}
                            >
                              <TableCell className="align-top font-mono text-2xs font-medium break-all text-foreground">
                                {sf.name}
                              </TableCell>
                              <TableCell className="align-top font-mono text-3xs break-all text-muted-foreground">
                                {sf.type}
                              </TableCell>
                              <TableCell className="align-top font-mono text-3xs text-muted-foreground">
                                {sf.modifiers || 'static'}
                              </TableCell>
                              <TableCell className="align-top font-mono text-2xs break-all text-foreground">
                                {sf.is_null ? (
                                  <Badge variant="outline" className="font-mono text-3xs">
                                    <span>{t('ji.classes_statics_null')}</span>
                                  </Badge>
                                ) : (
                                  <div className="flex flex-col gap-1">
                                    <span>{sf.value_preview}</span>
                                    {sf.value_class && sf.value_class !== sf.type && (
                                      <span className="text-3xs text-muted-foreground">
                                        {sf.value_class}
                                      </span>
                                    )}
                                  </div>
                                )}
                              </TableCell>
                              <TableCell align="end" className="align-top whitespace-nowrap">
                                <div className="flex items-center justify-end gap-1">
                                  <Button
                                    type="button"
                                    size="icon-xs"
                                    variant="ghost"
                                    title={t('ji.copy_value')}
                                    aria-label={t('ji.copy_value')}
                                    onClick={() =>
                                      void handleCopy(sf.is_null ? 'null' : sf.value_preview)
                                    }
                                  >
                                    <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} />
                                  </Button>
                                  <Button
                                    type="button"
                                    size="icon-xs"
                                    variant="ghost"
                                    title={t('ji.classes_statics_search_objects')}
                                    aria-label={t('ji.classes_statics_search_objects')}
                                    data-testid={`ji-static-field-search-${sf.name}`}
                                    onClick={() => onSearchObjectsForClass(targetSearchClass)}
                                  >
                                    <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
                                  </Button>
                                </div>
                              </TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  </ScrollArea>
                )}
              </TabsContent>

              <TabsContent
                value="bytecode"
                className="flex min-h-0 flex-1 flex-col overflow-hidden"
              >
                <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                  <div className="flex flex-col gap-3">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="ji-class-fetch-bytecode-btn"
                        disabled={liveDisabled || loadingBytecode || bytecodeUnavailable}
                        onClick={onFetchBytecode}
                      >
                        {loadingBytecode ? (
                          <Spinner className="size-3" />
                        ) : (
                          <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                        )}
                        <span>{t('ji.classes_load_bytecode')}</span>
                      </Button>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-2xs text-muted-foreground">
                          {t('ji.classes_source_label')}
                        </span>
                        <SegmentedControl
                          size="sm"
                          value={bytecodeSource}
                          onValueChange={(val) => {
                            if (val === 'auto' || val === 'memory' || val === 'disk') {
                              onChangeBytecodeSource(val);
                            }
                          }}
                          aria-label={t('ji.classes_source_label')}
                          data-testid="ji-class-bytecode-source-control"
                        >
                          <SegmentedControlItem value="auto">
                            {t('ji.classes_source_auto')}
                          </SegmentedControlItem>
                          <SegmentedControlItem value="memory">
                            {t('ji.classes_source_memory')}
                          </SegmentedControlItem>
                          <SegmentedControlItem value="disk">
                            {t('ji.classes_source_disk')}
                          </SegmentedControlItem>
                        </SegmentedControl>
                      </div>
                    </div>

                    {activeBytecode ? (
                      <div className="flex flex-col gap-2 text-2xs">
                        <div className="flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2 font-mono">
                          <div className="text-muted-foreground">
                            {t('ji.classes_bytecode_preview_note', {
                              shown: Math.min(activeBytecode.size, 512),
                              total: activeBytecode.size,
                              major: activeBytecode.classfile_major ?? 0,
                              minor: activeBytecode.classfile_minor ?? 0,
                            })}
                          </div>
                          {activeBytecode.sha256 && (
                            <div className="break-all text-3xs text-muted-foreground">
                              SHA-256: {activeBytecode.sha256}
                            </div>
                          )}
                          {(activeBytecode.effective_source || activeBytecode.memory_engine) && (
                            <div className="flex flex-wrap gap-2 text-3xs text-muted-foreground">
                              {activeBytecode.effective_source && (
                                <span>
                                  {t('ji.classes_effective_source', {
                                    source: activeBytecode.effective_source,
                                  })}
                                </span>
                              )}
                              {activeBytecode.memory_engine && (
                                <span>
                                  {t('ji.classes_memory_engine', {
                                    engine: activeBytecode.memory_engine,
                                  })}
                                </span>
                              )}
                            </div>
                          )}
                          {activeBytecode.memory_unavailable_reason && (
                            <div className="text-3xs text-status-warn-fg">
                              {t('ji.classes_memory_unavailable', {
                                reason: activeBytecode.memory_unavailable_reason,
                              })}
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
                value="tamper"
                className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden"
                data-testid="ji-class-tamper-panel"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="ji-class-tamper-rerun-btn"
                    disabled={liveDisabled || loadingTamper}
                    onClick={onTamperCheck}
                  >
                    {loadingTamper ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} data-icon="inline-start" />
                    )}
                    <span>
                      {loadingTamper ? t('ji.classes_tamper_running') : t('ji.classes_tamper_btn')}
                    </span>
                  </Button>
                  {activeTamper && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => setDiffOnlyChanges((v) => !v)}
                    >
                      <span>
                        {diffOnlyChanges
                          ? t('ji.classes_tamper_diff_all_lines')
                          : t('ji.classes_tamper_diff_only_changes')}
                      </span>
                    </Button>
                  )}
                </div>

                <p className="text-2xs text-muted-foreground">
                  {t('ji.classes_tamper_source_note')}
                </p>

                {tamperStale && activeTamper && (
                  <div
                    role="status"
                    data-testid="ji-tamper-stale-banner"
                    className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-status-warn-border bg-status-warn-subtle px-3 py-2 text-2xs text-status-warn-fg"
                  >
                    <div className="flex min-w-0 flex-1 items-center gap-2">
                      <HugeiconsIcon
                        icon={Alert02Icon}
                        strokeWidth={2}
                        className="size-4 shrink-0"
                      />
                      <span>{t('ji.classes_tamper_stale_notice')}</span>
                    </div>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={liveDisabled || loadingTamper}
                      onClick={onTamperCheck}
                    >
                      <span>{t('ji.classes_tamper_rerun_now')}</span>
                    </Button>
                  </div>
                )}

                {loadingTamper && !activeTamper ? (
                  <div className="flex items-center gap-2 rounded-md border border-border bg-muted/20 p-4 text-xs text-muted-foreground">
                    <Spinner className="size-4" />
                    <span>{t('ji.classes_tamper_running')}</span>
                  </div>
                ) : activeTamper && tamperStatus ? (
                  <div className="flex min-h-0 flex-1 flex-col gap-2 overflow-hidden">
                    <div className="flex flex-wrap items-center gap-2">
                      {tamperStatus === 'tampered' ? (
                        <Badge
                          variant="destructive"
                          data-tamper-status="tampered"
                          className="gap-1 text-2xs"
                        >
                          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                          <span>{t('ji.classes_tamper_status_tampered')}</span>
                        </Badge>
                      ) : tamperStatus === 'reconstituted_equivalent' ? (
                        <Badge
                          variant="info"
                          data-tamper-status="reconstituted_equivalent"
                          className="gap-1 text-2xs"
                        >
                          <HugeiconsIcon
                            icon={CheckmarkCircle02Icon}
                            strokeWidth={2}
                            className="size-3"
                          />
                          <span>{t('ji.classes_tamper_status_reconstituted')}</span>
                        </Badge>
                      ) : tamperStatus === 'clean' ? (
                        <Badge
                          variant="success"
                          data-tamper-status="clean"
                          className="gap-1 text-2xs"
                        >
                          <HugeiconsIcon
                            icon={CheckmarkCircle02Icon}
                            strokeWidth={2}
                            className="size-3"
                          />
                          <span>{t('ji.classes_tamper_status_clean')}</span>
                        </Badge>
                      ) : (
                        <Badge variant="warning" data-tamper-status="partial" className="text-2xs">
                          <span>{t('ji.classes_tamper_status_partial')}</span>
                        </Badge>
                      )}
                      {activeTamper.memory_engine && (
                        <Badge variant="outline" className="font-mono text-3xs">
                          <span>
                            {t('ji.classes_memory_engine', { engine: activeTamper.memory_engine })}
                          </span>
                        </Badge>
                      )}
                    </div>

                    <div
                      className={cn(
                        'rounded-md border px-3 py-2 text-2xs',
                        tamperStatus === 'tampered'
                          ? 'border-status-danger-border bg-status-danger-subtle text-status-danger-fg'
                          : tamperStatus === 'partial'
                            ? 'border-status-warn-border bg-status-warn-subtle text-status-warn-fg'
                            : 'border-border bg-muted/30 text-muted-foreground'
                      )}
                    >
                      {tamperStatus === 'tampered'
                        ? t('ji.classes_tamper_explain_tampered')
                        : tamperStatus === 'reconstituted_equivalent'
                          ? t('ji.classes_tamper_explain_reconstituted')
                          : tamperStatus === 'clean'
                            ? t('ji.classes_tamper_explain_clean')
                            : t('ji.classes_tamper_explain_partial')}
                    </div>

                    <div className="flex flex-col gap-1 rounded-md border border-border bg-muted/30 p-2 font-mono text-3xs">
                      {activeTamper.checked_at && (
                        <div className="text-muted-foreground">
                          {t('ji.classes_tamper_checked_at', {
                            time: formatLocalDateTime(activeTamper.checked_at),
                          })}
                        </div>
                      )}
                      {tamperDiskSource && (
                        <div className="break-all text-muted-foreground">
                          {t('ji.classes_tamper_disk_source', {
                            source: tamperDiskSource,
                          })}
                        </div>
                      )}
                      <div className="break-all">
                        <span className="font-semibold text-foreground">
                          {t('ji.classes_tamper_memory_sha', {
                            bytes: activeTamper.memory_bytes_len ?? 0,
                          })}
                          {': '}
                        </span>
                        <span className="text-muted-foreground">
                          {activeTamper.memory_available
                            ? activeTamper.memory_sha256 || '-'
                            : t('ji.classes_tamper_unavailable')}
                        </span>
                      </div>
                      <div className="break-all">
                        <span className="font-semibold text-foreground">
                          {t('ji.classes_tamper_disk_sha', {
                            bytes: activeTamper.disk_bytes_len ?? 0,
                          })}
                          {': '}
                        </span>
                        <span className="text-muted-foreground">
                          {activeTamper.disk_available
                            ? activeTamper.disk_sha256 || '-'
                            : t('ji.classes_tamper_unavailable')}
                        </span>
                      </div>
                      {activeTamper.memory_unavailable_reason && (
                        <div className="text-status-warn-fg">
                          {t('ji.classes_memory_unavailable', {
                            reason: activeTamper.memory_unavailable_reason,
                          })}
                        </div>
                      )}
                    </div>

                    {(activeTamper.memory_source || activeTamper.disk_source) && (
                      <ScrollArea
                        orientation="both"
                        className="min-h-0 flex-1 rounded-md border border-border bg-background"
                        viewportClassName="p-4"
                      >
                        {visibleTamperDiffRows.length === 0 ? (
                          <div className="text-2xs text-muted-foreground">
                            {t('ji.classes_tamper_diff_identical')}
                          </div>
                        ) : (
                          <div className="flex min-w-[640px] flex-col gap-1 font-mono text-2xs">
                            <div className="grid grid-cols-2 gap-2 border-b border-border pb-1 font-sans text-2xs font-semibold text-muted-foreground">
                              <span>{t('ji.classes_tamper_diff_disk')}</span>
                              <span>{t('ji.classes_tamper_diff_memory')}</span>
                            </div>
                            {visibleTamperDiffRows.map((row) => (
                              <div
                                key={row.lineNumber}
                                className={cn(
                                  'grid grid-cols-2 gap-2 rounded-xs px-1',
                                  row.changed && 'bg-status-warn-subtle/40'
                                )}
                              >
                                <div
                                  className={cn(
                                    'flex items-start gap-2 whitespace-pre',
                                    row.changed && 'text-status-danger-fg'
                                  )}
                                >
                                  <span className="w-7 shrink-0 text-right tabular-nums text-muted-foreground/70">
                                    {row.lineNumber}
                                  </span>
                                  <span>{row.diskLine || ' '}</span>
                                </div>
                                <div
                                  className={cn(
                                    'flex items-start gap-2 whitespace-pre',
                                    row.changed && 'text-status-ok-fg'
                                  )}
                                >
                                  <span className="w-7 shrink-0 text-right tabular-nums text-muted-foreground/70">
                                    {row.lineNumber}
                                  </span>
                                  <span>{row.memoryLine || ' '}</span>
                                </div>
                              </div>
                            ))}
                          </div>
                        )}
                      </ScrollArea>
                    )}
                  </div>
                ) : (
                  <p className="text-2xs text-muted-foreground">{t('ji.classes_tamper_empty')}</p>
                )}
              </TabsContent>
            </Tabs>
          </>
        ) : (
          <p className="text-xs text-muted-foreground">{t('ji.classes_detail_empty')}</p>
        )}
      </div>

      <Dialog open={hotswapOpen} onOpenChange={setHotswapOpen}>
        <DialogContent className="max-w-2xl">
          <DialogHeader>
            <DialogTitle>
              {t('ji.classes_hotswap_title', {
                className: selectedClass?.class_name ?? '',
              })}
            </DialogTitle>
            <DialogDescription>{t('ji.classes_hotswap_desc')}</DialogDescription>
          </DialogHeader>

          <div className="flex flex-col gap-3">
            <SegmentedControl
              size="sm"
              value={hotswapMode}
              onValueChange={(val) => {
                if (val === 'source' || val === 'bytecode') setHotswapMode(val);
              }}
            >
              <SegmentedControlItem value="source">
                {t('ji.classes_hotswap_mode_source')}
              </SegmentedControlItem>
              <SegmentedControlItem value="bytecode">
                {t('ji.classes_hotswap_mode_bytecode')}
              </SegmentedControlItem>
            </SegmentedControl>

            {hotswapMode === 'source' ? (
              <Field>
                <FieldLabel htmlFor="ji-hotswap-source">
                  {t('ji.classes_hotswap_source_label')}
                </FieldLabel>
                <Textarea
                  id="ji-hotswap-source"
                  value={hotswapSource}
                  onChange={(e) => setHotswapSource(e.target.value)}
                  rows={14}
                  className="font-mono text-xs"
                  data-testid="ji-hotswap-source-input"
                />
              </Field>
            ) : (
              <Field>
                <FieldLabel htmlFor="ji-hotswap-b64">
                  {t('ji.classes_hotswap_b64_label')}
                </FieldLabel>
                <Textarea
                  id="ji-hotswap-b64"
                  value={hotswapB64}
                  onChange={(e) => setHotswapB64(e.target.value)}
                  placeholder={t('ji.classes_hotswap_b64_ph')}
                  rows={8}
                  className="font-mono text-xs"
                  data-testid="ji-hotswap-b64-input"
                />
              </Field>
            )}
          </div>

          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={hotswapping}
              onClick={() => setHotswapOpen(false)}
            >
              {t('common.cancel')}
            </Button>
            <Button
              type="button"
              size="sm"
              disabled={hotswapping || liveDisabled}
              data-testid="ji-hotswap-submit-btn"
              onClick={() => void handleSubmitHotswap()}
            >
              {hotswapping && <Spinner data-icon="inline-start" />}
              <span>
                {hotswapping ? t('ji.classes_hotswap_running') : t('ji.classes_hotswap_submit')}
              </span>
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
};
