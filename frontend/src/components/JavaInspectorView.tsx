import React, { useCallback, useEffect, useRef, useState } from 'react';

import { api, classifyError, formatErrorMessage, type AppError } from '@/api';
import { ErrorDetailsDisclosure } from '@/components/ErrorDetailsDisclosure';
import { isAppErrorValue, type InlineErrorValue } from '@/components/InlineErrorAlert';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import {
  JavaInspectorClassesPanel,
  type ClassDetailTab,
} from '@/components/java-inspector/JavaInspectorClassesPanel';
import { JavaInspectorHeapPanel } from '@/components/java-inspector/JavaInspectorHeapPanel';
import { JavaInspectorHistoryDrawer } from '@/components/java-inspector/JavaInspectorHistoryDrawer';
import {
  DEFAULT_OBJECT_LIMITS,
  JavaInspectorObjectsPanel,
  type ObjectInspectSnapshot,
  type ObjectTraversalLimits,
} from '@/components/java-inspector/JavaInspectorObjectsPanel';
import { JavaInspectorThreadsPanel } from '@/components/java-inspector/JavaInspectorThreadsPanel';
import { JavaInspectorTopBar } from '@/components/java-inspector/JavaInspectorTopBar';
import { asArray, asRecord, asStr } from '@/components/java-inspector/shared';
import { PluginLiveRunStatus } from '@/components/plugins/PluginRunLogPanel';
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
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import {
  base64ToUint8Array,
  collectAllClassloaderIds,
  formatObjectPathSegments,
  isBootstrapClassloaderId,
  normalizeJavaInspectorView,
  sanitizeClassFilename,
  type JavaInspectorObjectPreset,
  type ThreadStatePill,
} from '@/lib/java/javaInspectorHelpers';
import { buildReflectionCallTemplate } from '@/lib/java/javaRecipes';
import { saveFileWithPicker } from '@/lib/saveFile';
import type {
  JavaInspectorBridgeTarget,
  JavaInspectorClassBytecodeData,
  JavaInspectorClassDecompileData,
  JavaInspectorClassInfoData,
  JavaInspectorClassItem,
  JavaInspectorClassTamperCheckData,
  JavaInspectorClassloaderNode,
  JavaInspectorClassloadersTreeData,
  JavaInspectorDeadlockData,
  JavaInspectorEnvelope,
  JavaInspectorHeapDumpData,
  JavaInspectorHeapHistogramData,
  JavaInspectorHeapInfoData,
  JavaInspectorHistoryEntry,
  JavaInspectorObjectFieldItem,
  JavaInspectorObjectPathSegment,
  JavaInspectorObjectRootItem,
  JavaInspectorObjectSearchHit,
  JavaInspectorPanelId,
  JavaInspectorPrimaryView,
  JavaInspectorThreadItem,
  JavaInspectorThreadStackData,
  JavaInspectorThreadsListData,
  Site,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  latestSnapData?: SysInfoSnapshotData | null;
  initialPanel?: JavaInspectorPanelId;
  initialAction?: string;
  bridgeTarget?: JavaInspectorBridgeTarget | null;
  onPanelChange?: (panel: JavaInspectorPanelId, action?: string) => void;
  onCacheSummaryChange?: () => void;
  onNavigateToFiles?: (dirPath: string) => void;
  onExecuteWithLoader?: (loaderId: string) => void;
  onConstructCallInExec?: (payload: {
    source: string;
    loaderId?: string;
    method?: string;
    objectHandle?: string;
  }) => void;
}

function parseObjectRootsPayload(data: Record<string, unknown>): JavaInspectorObjectRootItem[] {
  return [
    ...asArray<JavaInspectorObjectRootItem>(data.roots),
    ...asArray<Record<string, unknown>>(data.servlet_contexts).map((r) => ({
      kind: 'servlet_context',
      context_path: asStr(r.context_path),
      label: asStr(r.display_name || r.context_path),
      class_name: asStr(r.class_name),
      loader_id: asStr(r.loader_id),
    })),
    ...asArray<Record<string, unknown>>(data.spring_contexts).map((r) => ({
      kind: 'spring_context',
      id: asStr(r.id),
      context_path: asStr(r.context_path),
      label: asStr(r.display_name || r.id),
      class_name: asStr(r.class_name),
      loader_id: asStr(r.loader_id),
    })),
    ...asArray<Record<string, unknown>>(data.threads).map((r) => ({
      kind: 'thread',
      thread_id: Number(r.id ?? 0),
      thread_name: asStr(r.name),
      label: asStr(r.name),
      state: asStr(r.state),
      group: asStr(r.group),
      tccl_loader_id: asStr(r.tccl_loader_id),
    })),
    ...asArray<Record<string, unknown>>(data.classloaders).map((r) => ({
      kind: 'classloader',
      loader_id: asStr(r.loader_id),
      class_name: asStr(r.class_name),
      label: asStr(r.class_name),
      sources: asArray<string>(r.sources),
      jar_id: asStr(r.jar_id),
      jar_label: asStr(r.jar_label),
    })),
  ];
}

function parseObjectInspectSnapshot(data: Record<string, unknown>): ObjectInspectSnapshot {
  const inaccFields = asArray(data.inaccessible_fields);
  return {
    class_name: typeof data.class_name === 'string' ? data.class_name : undefined,
    loader_id: typeof data.loader_id === 'string' ? data.loader_id : undefined,
    identity_hash_hex:
      typeof data.identity_hash_hex === 'string' ? data.identity_hash_hex : undefined,
    object_handle: typeof data.object_handle === 'string' ? data.object_handle : undefined,
    object_handle_expires_at_ms:
      typeof data.object_handle_expires_at_ms === 'number'
        ? data.object_handle_expires_at_ms
        : undefined,
    value: typeof data.value === 'string' ? data.value : undefined,
    preview: typeof data.preview === 'string' ? data.preview : undefined,
    inaccessible: Boolean(data.inaccessible) || inaccFields.length > 0,
    fields: asArray<JavaInspectorObjectFieldItem>(data.fields),
    elements: asArray<JavaInspectorObjectFieldItem>(data.elements),
  };
}

export const JavaInspectorView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  initialPanel = 'classes',
  initialAction,
  bridgeTarget,
  onPanelChange,
  onCacheSummaryChange,
  onNavigateToFiles,
  onExecuteWithLoader,
  onConstructCallInExec,
}) => {
  const { t, locale } = useI18n();
  const [activeView, setActiveView] = useState<JavaInspectorPrimaryView>(() =>
    normalizeJavaInspectorView(initialPanel)
  );
  const [errorBanner, setErrorBanner] = useState<InlineErrorValue>(null);

  const [activeEnvelope, setActiveEnvelope] = useState<JavaInspectorEnvelope | null>(null);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string | null>(null);
  const [historyOpen, setHistoryOpen] = useState<boolean>(offlineCachedMode);
  const [historyEntries, setHistoryEntries] = useState<JavaInspectorHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);

  // Per-channel running states so parallel auto-loads never clobber each other
  const [runningTasks, setRunningTasks] = useState<
    Record<string, { plugin: string; startedAt: number }>
  >({});

  // View 1: Classes & Loaders state
  const [clTreeData, setClTreeData] = useState<JavaInspectorClassloadersTreeData | null>(null);
  const [clExpandedIds, setClExpandedIds] = useState<Set<string>>(() => new Set());
  const [selectedLoader, setSelectedLoader] = useState<JavaInspectorClassloaderNode | null>(null);
  const [clsPattern, setClsPattern] = useState('');
  const [clsMatch, setClsMatch] = useState('contains');
  const [clsSource, setClsSource] = useState('all');
  const [clsLoaderId, setClsLoaderId] = useState('');
  const [clsItems, setClsItems] = useState<JavaInspectorClassItem[]>([]);
  const [selectedClass, setSelectedClass] = useState<JavaInspectorClassItem | null>(null);
  const [clsInfo, setClsInfo] = useState<JavaInspectorClassInfoData | null>(null);
  const [clsBytecode, setClsBytecode] = useState<JavaInspectorClassBytecodeData | null>(null);
  const [clsDecompile, setClsDecompile] = useState<JavaInspectorClassDecompileData | null>(null);
  const [clsTamper, setClsTamper] = useState<JavaInspectorClassTamperCheckData | null>(null);
  const [hotswappedAtByClass, setHotswappedAtByClass] = useState<Record<string, number>>({});
  const [bytecodeSource, setBytecodeSource] = useState<'auto' | 'memory' | 'disk'>('auto');
  const [hotswapping, setHotswapping] = useState(false);
  const [detailTabRequest, setDetailTabRequest] = useState<{
    tab: ClassDetailTab;
    nonce: number;
  } | null>(null);
  const [downloadingClass, setDownloadingClass] = useState(false);

  // View 2: Memory Objects state
  const [objRoots, setObjRoots] = useState<JavaInspectorObjectRootItem[]>([]);
  const [objRootKind, setObjRootKind] = useState('thread');
  const [objContextPath, setObjContextPath] = useState('');
  const [objContextId, setObjContextId] = useState('');
  const [objThreadId, setObjThreadId] = useState('');
  const [objLoaderId, setObjLoaderId] = useState('');
  const [objClassFilter, setObjClassFilter] = useState('');
  const [objFieldFilter, setObjFieldFilter] = useState('');
  const [objValueFilter, setObjValueFilter] = useState('');
  const [objLimits, setObjLimits] = useState<ObjectTraversalLimits>(DEFAULT_OBJECT_LIMITS);
  const [objHits, setObjHits] = useState<JavaInspectorObjectSearchHit[]>([]);
  const [objInspectPath, setObjInspectPath] = useState<JavaInspectorObjectPathSegment[]>([]);
  const [objInspectData, setObjInspectData] = useState<ObjectInspectSnapshot | null>(null);
  const [objInspectCache, setObjInspectCache] = useState<Record<string, ObjectInspectSnapshot>>({});
  const [objLoadingPaths, setObjLoadingPaths] = useState<Set<string>>(() => new Set());

  // View 3: Threads & Locks state
  const [thStatePill, setThStatePill] = useState<ThreadStatePill>('ALL');
  const [thFilterQuery, setThFilterQuery] = useState('');
  const [thDaemonFilter, setThDaemonFilter] = useState('');
  const [thSort, setThSort] = useState('id');
  const [thPage, setThPage] = useState(1);
  const [threadsData, setThreadsData] = useState<JavaInspectorThreadsListData | null>(null);
  const [selectedThreadId, setSelectedThreadId] = useState<number | null>(null);
  const [threadStackData, setThreadStackData] = useState<JavaInspectorThreadStackData | null>(null);
  const [deadlockData, setDeadlockData] = useState<JavaInspectorDeadlockData | null>(null);
  const [interruptTarget, setInterruptTarget] = useState<JavaInspectorThreadItem | null>(null);
  const [interruptReason, setInterruptReason] = useState('');

  // View 4: Heap & Memory state
  const [heapInfo, setHeapInfo] = useState<JavaInspectorHeapInfoData | null>(null);
  const [heapHist, setHeapHist] = useState<JavaInspectorHeapHistogramData | null>(null);
  const [heapDump, setHeapDump] = useState<JavaInspectorHeapDumpData | null>(null);
  const [histConfirm, setHistConfirm] = useState<{ top: number; liveOnly: boolean } | null>(null);

  const reqSeqRef = useRef<Record<string, number>>({});
  const historyAbortRef = useRef<AbortController | null>(null);
  const historyRefreshTimerRef = useRef<number | null>(null);
  const autoLoadedRef = useRef<Set<string>>(new Set());
  const initialActionDoneRef = useRef(false);
  const lastBridgeNonceRef = useRef<number>(0);
  const pendingObjectSearchRef = useRef<{ classFilter: string; match: string } | null>(null);
  const handleObjectsSearchRef = useRef<
    | ((overrides?: {
        rootKind?: string;
        contextPath?: string;
        threadId?: string;
        loaderId?: string;
        classFilter?: string;
        match?: string;
        includeSubtypes?: boolean;
      }) => Promise<void>)
    | null
  >(null);
  const objRootKindRef = useRef(objRootKind);
  objRootKindRef.current = objRootKind;
  const objLoaderIdRef = useRef(objLoaderId);
  objLoaderIdRef.current = objLoaderId;
  const objContextPathRef = useRef(objContextPath);
  objContextPathRef.current = objContextPath;
  const objThreadIdRef = useRef(objThreadId);
  objThreadIdRef.current = objThreadId;

  const isJavaSite = site.runtime === 'java';
  const activeTaskEntries = Object.values(runningTasks);
  const activeLiveTask = activeTaskEntries[0] ?? null;
  const liveDisabled = offlineCachedMode || !isJavaSite;

  const selectView = useCallback(
    (next: JavaInspectorPrimaryView, action?: string) => {
      setActiveView(next);
      onPanelChange?.(next, action);
    },
    [onPanelChange]
  );

  const applyEnvelopeData = useCallback((env: JavaInspectorEnvelope) => {
    setActiveEnvelope(env);
    const data = asRecord(env.data);
    if (env.panel === 'threads') {
      if (env.action === 'list') {
        setThreadsData(data);
      } else if (env.action === 'stack') {
        setThreadStackData(data);
      } else if (env.action === 'deadlock') {
        setDeadlockData(data);
      }
      return;
    }
    if (env.panel === 'objects') {
      if (env.action === 'roots') {
        const parsedRoots = parseObjectRootsPayload(data);
        setObjRoots(parsedRoots);
        // Auto-select best single root if none has been configured yet
        const hasWeb = parsedRoots.find(
          (r) => r.kind === 'spring_context' || r.kind === 'servlet_context'
        );
        const hasRunnableThread = parsedRoots.find(
          (r) =>
            r.kind === 'thread' &&
            (r.thread_id ?? 0) > 0 &&
            (r.state || '').toUpperCase() === 'RUNNABLE'
        );
        const hasAnyThread = parsedRoots.find((r) => r.kind === 'thread' && (r.thread_id ?? 0) > 0);
        const hasLoader = parsedRoots.find(
          (r) => r.kind === 'classloader' && r.loader_id && !isBootstrapClassloaderId(r.loader_id)
        );
        let effectiveKind = objRootKindRef.current;
        let effectiveCtx = objContextPathRef.current;
        let effectiveTid = objThreadIdRef.current;
        let effectiveLid = objLoaderIdRef.current;
        if (!effectiveLid && !effectiveCtx && !effectiveTid) {
          if (hasWeb) {
            effectiveKind = hasWeb.kind;
            effectiveCtx = hasWeb.context_path || '/';
            setObjRootKind(effectiveKind);
            setObjContextPath(effectiveCtx);
            setObjContextId(hasWeb.id || '');
            setObjLoaderId(hasWeb.loader_id || '');
          } else if (hasRunnableThread ?? hasAnyThread) {
            const th = hasRunnableThread ?? hasAnyThread;
            effectiveKind = 'thread';
            effectiveTid = th?.thread_id ? String(th.thread_id) : '';
            setObjRootKind(effectiveKind);
            if (effectiveTid) setObjThreadId(effectiveTid);
          } else if (hasLoader?.loader_id) {
            effectiveKind = 'classloader';
            effectiveLid = hasLoader.loader_id;
            setObjRootKind(effectiveKind);
            setObjLoaderId(effectiveLid);
          }
        }
        const pendingSearch = pendingObjectSearchRef.current;
        const resolvedRootReady =
          (effectiveKind === 'classloader' && effectiveLid.trim().length > 0) ||
          ((effectiveKind === 'thread' || effectiveKind === 'thread_tccl') &&
            Number(effectiveTid) > 0) ||
          effectiveKind === 'servlet_context' ||
          effectiveKind === 'spring_context';
        if (pendingSearch && resolvedRootReady) {
          pendingObjectSearchRef.current = null;
          void handleObjectsSearchRef.current?.({
            rootKind: effectiveKind,
            contextPath: effectiveCtx,
            threadId: effectiveTid,
            loaderId: effectiveLid,
            classFilter: pendingSearch.classFilter,
            match: pendingSearch.match,
          });
        }
      } else if (env.action === 'search') {
        setObjHits(asArray<JavaInspectorObjectSearchHit>(data.hits ?? data.results));
      } else if (env.action === 'inspect') {
        setObjInspectData(parseObjectInspectSnapshot(data));
      }
      return;
    }
    if (env.panel === 'classes') {
      if (env.action === 'search') {
        setClsItems(asArray<JavaInspectorClassItem>(data.items ?? data.classes));
      } else if (env.action === 'info') {
        const infoData = data as JavaInspectorClassInfoData;
        setClsInfo(infoData);
        if (infoData.class_name) {
          setClsItems((prev) =>
            prev.some((c) => c.class_name === infoData.class_name)
              ? prev
              : [
                  {
                    class_name: infoData.class_name,
                    loader_id: infoData.loader_id,
                    source: 'loaded',
                  },
                  ...prev,
                ]
          );
        }
      } else if (env.action === 'bytecode') {
        setClsBytecode(data as unknown as JavaInspectorClassBytecodeData);
      } else if (env.action === 'decompile') {
        setClsDecompile(data as unknown as JavaInspectorClassDecompileData);
      } else if (env.action === 'tamper_check') {
        const tamperData = data as unknown as JavaInspectorClassTamperCheckData;
        setClsTamper({
          ...tamperData,
          checked_at: tamperData.checked_at || env.finished_at || new Date().toISOString(),
        });
      }
      return;
    }
    if (env.panel === 'classloaders') {
      const tree = data as JavaInspectorClassloadersTreeData;
      setClTreeData(tree);
      const ids = collectAllClassloaderIds(asArray<JavaInspectorClassloaderNode>(tree.roots));
      setClExpandedIds(new Set(ids));
      return;
    }
    if (env.panel === 'heap') {
      if (env.action === 'info') {
        setHeapInfo(data);
      } else if (env.action === 'histogram') {
        setHeapHist(data);
      } else if (env.action === 'dump') {
        setHeapDump(data);
      }
    }
  }, []);

  const loadHistory = useCallback(
    async (modeOverride?: 'all' | 'none') => {
      historyAbortRef.current?.abort();
      const ctrl = new AbortController();
      historyAbortRef.current = ctrl;
      const includeResponse = modeOverride ?? (offlineCachedMode || historyOpen ? 'all' : 'none');
      setHistoryLoading(true);
      try {
        const res = await api.listJavaInspectorHistory(
          site.id,
          {
            limit: 40,
            includeResponse,
          },
          ctrl.signal
        );
        if (ctrl.signal.aborted) return;
        const entries = res.entries ?? [];
        setHistoryEntries(entries);
        if (offlineCachedMode) {
          // Hydrate latest cached snapshot per panel on offline open
          const hydrated = new Set<string>();
          for (const entry of entries) {
            const key = `${entry.panel}.${entry.action}`;
            if (hydrated.has(key) || !entry.response?.data) continue;
            hydrated.add(key);
            if (entry.panel === 'classloaders') {
              const tree = asRecord(entry.response.data) as JavaInspectorClassloadersTreeData;
              setClTreeData((prev) => prev ?? tree);
              setClExpandedIds((prev) =>
                prev.size > 0
                  ? prev
                  : new Set(
                      collectAllClassloaderIds(asArray<JavaInspectorClassloaderNode>(tree.roots))
                    )
              );
            } else if (entry.panel === 'classes' && entry.action === 'search') {
              setClsItems((prev) =>
                prev.length > 0
                  ? prev
                  : asArray<JavaInspectorClassItem>(
                      asRecord(entry.response!.data).items ?? asRecord(entry.response!.data).classes
                    )
              );
            } else if (entry.panel === 'objects' && entry.action === 'roots') {
              setObjRoots((prev) =>
                prev.length > 0 ? prev : parseObjectRootsPayload(asRecord(entry.response!.data))
              );
            } else if (entry.panel === 'threads' && entry.action === 'list') {
              setThreadsData((prev) => prev ?? asRecord(entry.response!.data));
            } else if (entry.panel === 'heap' && entry.action === 'info') {
              setHeapInfo((prev) => prev ?? asRecord(entry.response!.data));
            } else if (entry.panel === 'heap' && entry.action === 'histogram') {
              setHeapHist((prev) => prev ?? asRecord(entry.response!.data));
            }
          }
        }
      } catch (err) {
        if (ctrl.signal.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
          return;
        }
        // keep existing list
      } finally {
        if (historyAbortRef.current === ctrl) {
          setHistoryLoading(false);
        }
      }
    },
    [historyOpen, offlineCachedMode, site.id]
  );

  const scheduleHistoryRefresh = useCallback(() => {
    if (historyRefreshTimerRef.current !== null) {
      window.clearTimeout(historyRefreshTimerRef.current);
    }
    historyRefreshTimerRef.current = window.setTimeout(() => {
      historyRefreshTimerRef.current = null;
      void loadHistory();
    }, 250);
  }, [loadHistory]);

  useEffect(() => {
    return () => {
      historyAbortRef.current?.abort();
      if (historyRefreshTimerRef.current !== null) {
        window.clearTimeout(historyRefreshTimerRef.current);
        historyRefreshTimerRef.current = null;
      }
    };
  }, [site.id]);

  const runChannel = useCallback(
    async <T,>(
      channel: string,
      pluginLabel: string,
      fn: () => Promise<JavaInspectorEnvelope<T>>,
      options?: { silentError?: boolean; skipApply?: boolean; background?: boolean }
    ): Promise<JavaInspectorEnvelope<T> | null> => {
      const nextSeq = (reqSeqRef.current[channel] ?? 0) + 1;
      reqSeqRef.current[channel] = nextSeq;
      if (!options?.silentError) {
        setErrorBanner(null);
      }
      if (!options?.background) {
        setRunningTasks((prev) => ({
          ...prev,
          [channel]: { plugin: pluginLabel, startedAt: Date.now() },
        }));
      }
      try {
        const env = await fn();
        if (reqSeqRef.current[channel] !== nextSeq) return null;
        if (!options?.skipApply) {
          applyEnvelopeData(env as unknown as JavaInspectorEnvelope);
        } else {
          setActiveEnvelope(env as unknown as JavaInspectorEnvelope);
        }
        scheduleHistoryRefresh();
        onCacheSummaryChange?.();
        return env;
      } catch (err) {
        if (reqSeqRef.current[channel] !== nextSeq) return null;
        if (!options?.silentError) {
          setErrorBanner(classifyError(err, locale, { context: 'java_inspector' }));
        }
        scheduleHistoryRefresh();
        onCacheSummaryChange?.();
        return null;
      } finally {
        if (!options?.background && reqSeqRef.current[channel] === nextSeq) {
          setRunningTasks((prev) => {
            const next = { ...prev };
            delete next[channel];
            return next;
          });
        }
      }
    },
    [applyEnvelopeData, locale, onCacheSummaryChange, scheduleHistoryRefresh]
  );

  // Reset per-site auto-load tracking when site switches
  useEffect(() => {
    autoLoadedRef.current = new Set();
    setHotswappedAtByClass({});
  }, [site.id]);

  useEffect(() => {
    void loadHistory();
  }, [loadHistory]);

  // Core action handlers
  const handleClassloadersTree = useCallback(async () => {
    if (!isJavaSite || offlineCachedMode) return;
    await runChannel('classloaders', 'java.inspector.classloaders', () =>
      api.inspectJavaClassloaders(site.id, {
        include_urls: true,
        include_thread_refs: true,
        include_context_refs: true,
      })
    );
  }, [isJavaSite, offlineCachedMode, runChannel, site.id]);

  const handleClassesSearch = useCallback(
    async (overrides?: {
      pattern?: string;
      match?: string;
      source?: string;
      loaderId?: string;
    }) => {
      if (!isJavaSite || offlineCachedMode) return;
      const rawLoader = overrides?.loaderId !== undefined ? overrides.loaderId : clsLoaderId;
      const effectiveLoaderId = isBootstrapClassloaderId(rawLoader) ? '' : rawLoader.trim();
      const rawPattern = (overrides?.pattern !== undefined ? overrides.pattern : clsPattern).trim();
      const effectivePattern = rawPattern || (effectiveLoaderId ? '*' : '');
      if (!effectivePattern) return;
      const effectiveMatch = rawPattern.length > 0 ? (overrides?.match ?? clsMatch) : 'glob';
      const effectiveSource = overrides?.source ?? clsSource;

      await runChannel('classes_search', 'java.inspector.classes', () =>
        api.inspectJavaClasses(site.id, {
          action: 'search',
          pattern: effectivePattern,
          match: effectiveMatch,
          source: effectiveSource,
          loader_id: effectiveLoaderId || undefined,
          page: 1,
          page_size: 200,
        })
      );
    },
    [
      clsLoaderId,
      clsMatch,
      clsPattern,
      clsSource,
      isJavaSite,
      offlineCachedMode,
      runChannel,
      site.id,
    ]
  );

  const handleSelectClass = useCallback(
    async (item: JavaInspectorClassItem) => {
      setSelectedClass(item);
      setClsInfo(null);
      setClsBytecode(null);
      setClsDecompile(null);
      setClsTamper(null);
      if (offlineCachedMode || !isJavaSite) return;
      const rawLoader = item.loader_id || clsLoaderId;
      const effectiveLoaderId = isBootstrapClassloaderId(rawLoader) ? '' : rawLoader.trim();
      await runChannel('classes_info', 'java.inspector.classes', () =>
        api.inspectJavaClasses(site.id, {
          action: 'info',
          class_name: item.class_name,
          loader_id: effectiveLoaderId || undefined,
          max_members: 200,
        })
      );
    },
    [clsLoaderId, isJavaSite, offlineCachedMode, runChannel, site.id]
  );

  const handleDecompileClass = useCallback(
    async (
      overrideTarget?: { class_name: string; loader_id?: string },
      overrideSource?: 'auto' | 'memory' | 'disk'
    ) => {
      const target = overrideTarget ?? selectedClass;
      if (!target || offlineCachedMode || !isJavaSite) return;
      const rawLoader = target.loader_id || clsLoaderId;
      const effectiveLoaderId = isBootstrapClassloaderId(rawLoader) ? '' : rawLoader.trim();
      await runChannel('classes_decompile', 'java.inspector.classes', () =>
        api.decompileJavaClass(site.id, {
          class_name: target.class_name,
          loader_id: effectiveLoaderId || undefined,
          bytecode_source: overrideSource ?? bytecodeSource,
        })
      );
    },
    [bytecodeSource, clsLoaderId, isJavaSite, offlineCachedMode, runChannel, selectedClass, site.id]
  );

  const handleDownloadDecompiledJava = useCallback(async () => {
    if (!clsDecompile?.source_code) return;
    const filename = sanitizeClassFilename(
      clsDecompile.class_name || selectedClass?.class_name || 'Class'
    ).replace(/\.class$/i, '.java');
    const encodedSize = new TextEncoder().encode(clsDecompile.source_code).length;
    try {
      await saveFileWithPicker({
        filename,
        content: clsDecompile.source_code,
        encoding: 'utf8',
        contentType: 'text/x-java-source;charset=utf-8',
      });
      pushToast(
        t('ji.classes_decompile_saved_java', { name: filename, size: encodedSize }),
        'success',
        2400
      );
    } catch (err) {
      setErrorBanner(classifyError(err, locale, { context: 'java_inspector' }));
    }
  }, [clsDecompile, locale, selectedClass?.class_name, t]);

  const handleInspectClassName = useCallback(
    async (className: string, loaderId?: string, options?: { autoDecompile?: boolean }) => {
      const trimmed = className.trim();
      if (!trimmed) return;
      const cleanLoader = loaderId && !isBootstrapClassloaderId(loaderId) ? loaderId : '';
      selectView('classes');
      setClsPattern(trimmed);
      setClsMatch('exact');
      setSelectedClass({ class_name: trimmed, loader_id: cleanLoader || undefined });
      setClsInfo(null);
      setClsBytecode(null);
      setClsDecompile(null);
      setClsTamper(null);
      if (options?.autoDecompile) {
        setDetailTabRequest({ tab: 'decompile', nonce: Date.now() });
      }
      if (offlineCachedMode || !isJavaSite) return;
      const tasks: Promise<unknown>[] = [
        runChannel('classes_info', 'java.inspector.classes', () =>
          api.inspectJavaClasses(site.id, {
            action: 'info',
            class_name: trimmed,
            loader_id: cleanLoader || undefined,
            max_members: 200,
          })
        ),
        runChannel(
          'classes_search',
          'java.inspector.classes',
          () =>
            api.inspectJavaClasses(site.id, {
              action: 'search',
              pattern: trimmed,
              match: 'exact',
              source: 'loaded',
              loader_id: cleanLoader || undefined,
              page: 1,
              page_size: 50,
            }),
          { silentError: true, background: true }
        ),
      ];
      if (options?.autoDecompile) {
        tasks.push(
          handleDecompileClass({ class_name: trimmed, loader_id: cleanLoader || undefined })
        );
      }
      await Promise.all(tasks);
    },
    [handleDecompileClass, isJavaSite, offlineCachedMode, runChannel, selectView, site.id]
  );

  const handleFetchBytecode = useCallback(
    async (overrideSource?: 'auto' | 'memory' | 'disk') => {
      if (!selectedClass || offlineCachedMode || !isJavaSite) return;
      const rawLoader = selectedClass.loader_id || clsLoaderId;
      const effectiveLoaderId = isBootstrapClassloaderId(rawLoader) ? '' : rawLoader.trim();
      await runChannel('classes_bytecode', 'java.inspector.classes', () =>
        api.inspectJavaClasses(site.id, {
          action: 'bytecode',
          class_name: selectedClass.class_name,
          loader_id: effectiveLoaderId || undefined,
          bytecode_source: overrideSource ?? bytecodeSource,
        })
      );
    },
    [bytecodeSource, clsLoaderId, isJavaSite, offlineCachedMode, runChannel, selectedClass, site.id]
  );

  const handleChangeBytecodeSource = useCallback(
    (nextSource: 'auto' | 'memory' | 'disk') => {
      setBytecodeSource(nextSource);
      if (!selectedClass || offlineCachedMode || !isJavaSite) return;
      if (clsDecompile && clsDecompile.class_name === selectedClass.class_name) {
        void handleDecompileClass(undefined, nextSource);
      }
      if (clsBytecode && clsBytecode.class_name === selectedClass.class_name) {
        void handleFetchBytecode(nextSource);
      }
    },
    [
      clsBytecode,
      clsDecompile,
      handleDecompileClass,
      handleFetchBytecode,
      isJavaSite,
      offlineCachedMode,
      selectedClass,
    ]
  );

  const handleTamperCheck = useCallback(async () => {
    if (!selectedClass || offlineCachedMode || !isJavaSite) return;
    const rawLoader = selectedClass.loader_id || clsLoaderId;
    const effectiveLoaderId = isBootstrapClassloaderId(rawLoader) ? '' : rawLoader.trim();
    setDetailTabRequest({ tab: 'tamper', nonce: Date.now() });
    await runChannel('classes_tamper', 'java.inspector.classes', () =>
      api.tamperCheckJavaClass(site.id, {
        class_name: selectedClass.class_name,
        loader_id: effectiveLoaderId || undefined,
      })
    );
  }, [clsLoaderId, isJavaSite, offlineCachedMode, runChannel, selectedClass, site.id]);

  const handleHotSwap = useCallback(
    async (payload: { source?: string; classBytesB64?: string }): Promise<boolean> => {
      if (!selectedClass || offlineCachedMode || !isJavaSite) return false;
      const rawLoader = selectedClass.loader_id || clsLoaderId;
      const effectiveLoaderId = isBootstrapClassloaderId(rawLoader) ? '' : rawLoader.trim();
      setHotswapping(true);
      setErrorBanner(null);
      try {
        let artifactId: string | undefined;
        let classBytesB64 = payload.classBytesB64?.trim() || undefined;
        if (payload.source !== undefined) {
          const compileRes = await api.compileJavaSnippet(site.id, {
            template: 'class',
            source: payload.source,
            class_name: selectedClass.class_name,
            auto_stub: true,
          });
          if (compileRes.status !== 'ok' || !compileRes.data) {
            setErrorBanner(
              classifyError(
                {
                  code: compileRes.error_code || 'compile_failed',
                  message: compileRes.error_message || 'Compile failed',
                  context: 'java_inspector',
                },
                locale
              )
            );
            return false;
          }
          const matchedClass =
            compileRes.data.classes?.find((item) => item.class_name === selectedClass.class_name) ??
            compileRes.data.classes?.[0];
          artifactId = compileRes.data.artifact_id;
          if (!artifactId && matchedClass?.class_bytes_b64) {
            classBytesB64 = matchedClass.class_bytes_b64;
          }
          if (!artifactId && !classBytesB64) {
            const firstErr = compileRes.data.diagnostics?.find((d) =>
              d.kind.toUpperCase().includes('ERROR')
            );
            setErrorBanner(firstErr?.message || 'Compilation produced no class artifact.');
            return false;
          }
        }
        const env = await api.manageJavaExecInstrument(site.id, {
          action: 'hotswap',
          class_name: selectedClass.class_name,
          loader_id: effectiveLoaderId || undefined,
          artifact_id: artifactId,
          class_bytes_b64: classBytesB64,
        });
        if (env.status !== 'ok') {
          setErrorBanner(
            classifyError(
              {
                code: env.error_code || 'plugin_exec_failed',
                message: env.error_message || 'HotSwap failed',
                context: 'java_inspector',
              },
              locale
            )
          );
          return false;
        }
        const nowMs = Date.now();
        setHotswappedAtByClass((prev) => ({
          ...prev,
          [`${selectedClass.class_name}::${effectiveLoaderId}`]: nowMs,
          [`${selectedClass.class_name}::`]: nowMs,
        }));
        pushToast(
          t('ji.classes_hotswap_success', {
            className: selectedClass.class_name,
            bytes: env.data?.bytes_len ?? 0,
          }),
          'success',
          3200
        );
        onCacheSummaryChange?.();
        void handleDecompileClass(undefined, 'memory');
        return true;
      } catch (err) {
        setErrorBanner(classifyError(err, locale, { context: 'java_inspector' }));
        return false;
      } finally {
        setHotswapping(false);
      }
    },
    [
      clsLoaderId,
      handleDecompileClass,
      isJavaSite,
      locale,
      offlineCachedMode,
      onCacheSummaryChange,
      selectedClass,
      site.id,
      t,
    ]
  );

  const handleDownloadClass = useCallback(async () => {
    if (!selectedClass || offlineCachedMode || !isJavaSite) return;
    setDownloadingClass(true);
    try {
      const rawLoader = selectedClass.loader_id || clsLoaderId;
      const effectiveLoaderId = isBootstrapClassloaderId(rawLoader) ? '' : rawLoader.trim();
      const decompileLoader = isBootstrapClassloaderId(clsDecompile?.loader_id)
        ? ''
        : (clsDecompile?.loader_id ?? '').trim();
      const decompileSourceMatches = (clsDecompile?.bytecode_source || 'auto') === bytecodeSource;
      const decompileLoaderMatches =
        !effectiveLoaderId || !decompileLoader || effectiveLoaderId === decompileLoader;
      if (
        clsDecompile &&
        clsDecompile.class_name === selectedClass.class_name &&
        clsDecompile.bytes_base64 &&
        decompileSourceMatches &&
        decompileLoaderMatches
      ) {
        const bytes = base64ToUint8Array(clsDecompile.bytes_base64);
        const filename = sanitizeClassFilename(clsDecompile.class_name);
        await saveFileWithPicker({
          filename,
          content: clsDecompile.bytes_base64,
          encoding: 'base64',
          contentType: 'application/java-vm',
        });
        pushToast(
          t('ji.classes_downloaded', { name: filename, size: bytes.length }),
          'success',
          2400
        );
        return;
      }
      const env = await runChannel('classes_bytecode', 'java.inspector.classes', () =>
        api.inspectJavaClasses(site.id, {
          action: 'bytecode',
          class_name: selectedClass.class_name,
          loader_id: effectiveLoaderId || undefined,
          bytecode_source: bytecodeSource,
        })
      );
      const data = env?.data as JavaInspectorClassBytecodeData | undefined;
      if (data?.bytes_base64) {
        const bytes = base64ToUint8Array(data.bytes_base64);
        const filename = sanitizeClassFilename(data.class_name || selectedClass.class_name);
        await saveFileWithPicker({
          filename,
          content: data.bytes_base64,
          encoding: 'base64',
          contentType: 'application/java-vm',
        });
        pushToast(
          t('ji.classes_downloaded', { name: filename, size: bytes.length }),
          'success',
          2400
        );
      }
    } catch (err) {
      setErrorBanner(classifyError(err, locale, { context: 'java_inspector' }));
    } finally {
      setDownloadingClass(false);
    }
  }, [
    bytecodeSource,
    clsDecompile,
    clsLoaderId,
    isJavaSite,
    locale,
    offlineCachedMode,
    runChannel,
    selectedClass,
    site.id,
    t,
  ]);

  const handleSelectLoader = useCallback(
    (node: JavaInspectorClassloaderNode | null) => {
      setSelectedLoader(node);
      const nextLoaderId = node?.loader_id ?? '';
      setClsLoaderId(nextLoaderId);
      if (offlineCachedMode || !isJavaSite) return;
      if (!node) {
        if (clsPattern.trim()) {
          void handleClassesSearch({ loaderId: '' });
        }
        return;
      }
      if (isBootstrapClassloaderId(node.loader_id)) {
        if (clsPattern.trim()) {
          void handleClassesSearch({ loaderId: '' });
        }
        return;
      }
      // Auto-trigger search bound to clicked loader (supports mounted JARs & webapps without typing!)
      void handleClassesSearch({
        loaderId: node.loader_id,
        source: node.jar_id ? 'all' : clsSource,
      });
    },
    [clsPattern, clsSource, handleClassesSearch, isJavaSite, offlineCachedMode]
  );

  // Objects handlers
  const handleObjectsRoots = useCallback(async () => {
    if (!isJavaSite || offlineCachedMode) return;
    await runChannel('objects_roots', 'java.inspector.objects', () =>
      api.inspectJavaObjects(site.id, { action: 'roots' })
    );
  }, [isJavaSite, offlineCachedMode, runChannel, site.id]);

  const handleObjectsSearch = useCallback(
    async (overrides?: {
      rootKind?: string;
      contextPath?: string;
      threadId?: string;
      loaderId?: string;
      classFilter?: string;
      match?: string;
      includeSubtypes?: boolean;
    }) => {
      if (!isJavaSite || offlineCachedMode) return;
      const rk = (overrides?.rootKind ?? objRootKind).trim() || 'thread';
      const ctxPath = (overrides?.contextPath ?? objContextPath).trim();
      const lid = (overrides?.loaderId ?? objLoaderId).trim();
      const tidNum = Number(overrides?.threadId ?? objThreadId);
      const clsFilter = (overrides?.classFilter ?? objClassFilter).trim();
      const matchMode = overrides?.match ?? objLimits.match;
      const incSubtypes = overrides?.includeSubtypes ?? objLimits.includeSubtypes;

      const arrLimit = Number(objLimits.maxArrayElements) || 128;
      const mapLimit = Number(objLimits.maxMapEntries) || 128;
      const effectiveArrayLen = Math.max(arrLimit, mapLimit);

      const isWebRoot = rk === 'servlet_context' || rk === 'spring_context';
      const isThreadRoot = rk === 'thread' || rk === 'thread_tccl';
      const isLoaderRoot = rk === 'classloader';

      await runChannel('objects_search', 'java.inspector.objects', () =>
        api.inspectJavaObjects(site.id, {
          action: 'search',
          root_kind: rk,
          context_path: isWebRoot && ctxPath ? ctxPath : undefined,
          thread_id: isThreadRoot && Number.isFinite(tidNum) && tidNum > 0 ? tidNum : undefined,
          loader_id: isLoaderRoot && lid ? lid : undefined,
          class_filter: clsFilter || undefined,
          match: matchMode || 'glob',
          include_subtypes: incSubtypes,
          field_filter: objFieldFilter.trim() || undefined,
          value_filter: objValueFilter.trim() || undefined,
          value_match: objLimits.valueMatch || 'contains',
          include_meta_objects: objLimits.includeMeta,
          max_depth: Number(objLimits.maxDepth) || 8,
          max_nodes: Number(objLimits.maxNodes) || 20000,
          max_results: Number(objLimits.maxResults) || 100,
          max_array_length: effectiveArrayLen,
          max_string_length: Number(objLimits.maxStringLength) || 512,
          timeout_ms: Number(objLimits.timeoutMs) || 3000,
        })
      );
    },
    [
      isJavaSite,
      objClassFilter,
      objContextPath,
      objFieldFilter,
      objLimits,
      objLoaderId,
      objRootKind,
      objThreadId,
      objValueFilter,
      offlineCachedMode,
      runChannel,
      site.id,
    ]
  );

  handleObjectsSearchRef.current = handleObjectsSearch;

  const handleApplyObjectPreset = useCallback(
    (preset: JavaInspectorObjectPreset) => {
      setObjClassFilter(preset.classFilter);
      setObjLimits((prev) => ({
        ...prev,
        match: preset.match,
        includeSubtypes: preset.includeSubtypes,
      }));
      const hasValidRoot =
        (objRootKind === 'classloader' && objLoaderId.trim().length > 0) ||
        ((objRootKind === 'thread' || objRootKind === 'thread_tccl') && Number(objThreadId) > 0) ||
        objRootKind === 'servlet_context' ||
        objRootKind === 'spring_context';
      if (hasValidRoot && !offlineCachedMode && isJavaSite) {
        void handleObjectsSearch({
          classFilter: preset.classFilter,
          match: preset.match,
          includeSubtypes: preset.includeSubtypes,
        });
      }
    },
    [handleObjectsSearch, isJavaSite, objLoaderId, objRootKind, objThreadId, offlineCachedMode]
  );

  const handleObjectsInspect = useCallback(
    async (path: JavaInspectorObjectPathSegment[]) => {
      if (offlineCachedMode || !isJavaSite) return;
      setObjInspectPath(path);
      const tid = Number(objThreadId);
      const arrLimit = Math.max(
        Number(objLimits.maxArrayElements) || 100,
        Number(objLimits.maxMapEntries) || 100
      );
      const rk = objRootKind.trim() || 'thread';
      const isWebRoot = rk === 'servlet_context' || rk === 'spring_context';
      const isThreadRoot = rk === 'thread' || rk === 'thread_tccl';
      const isLoaderRoot = rk === 'classloader';
      const env = await runChannel('objects_inspect', 'java.inspector.objects', () =>
        api.inspectJavaObjects(site.id, {
          action: 'inspect',
          root_kind: rk,
          context_path: isWebRoot && objContextPath.trim() ? objContextPath.trim() : undefined,
          thread_id: isThreadRoot && Number.isFinite(tid) && tid > 0 ? tid : undefined,
          loader_id: isLoaderRoot && objLoaderId.trim() ? objLoaderId.trim() : undefined,
          path,
          max_fields: 200,
          max_array_length: Math.min(256, arrLimit),
          max_string_length: Number(objLimits.maxStringLength) || 512,
        })
      );
      if (env?.data) {
        const key = formatObjectPathSegments(path);
        setObjInspectCache((prev) => ({
          ...prev,
          [key]: parseObjectInspectSnapshot(asRecord(env.data)),
        }));
      }
    },
    [
      isJavaSite,
      objContextPath,
      objLimits.maxArrayElements,
      objLimits.maxMapEntries,
      objLimits.maxStringLength,
      objLoaderId,
      objRootKind,
      objThreadId,
      offlineCachedMode,
      runChannel,
      site.id,
    ]
  );

  const handleObjectsLazyExpand = useCallback(
    async (path: JavaInspectorObjectPathSegment[]) => {
      if (offlineCachedMode || !isJavaSite) return;
      const key = formatObjectPathSegments(path);
      setObjLoadingPaths((prev) => new Set(prev).add(key));
      try {
        const tid = Number(objThreadId);
        const arrLimit = Math.max(
          Number(objLimits.maxArrayElements) || 100,
          Number(objLimits.maxMapEntries) || 100
        );
        const rk = objRootKind.trim() || 'thread';
        const isWebRoot = rk === 'servlet_context' || rk === 'spring_context';
        const isThreadRoot = rk === 'thread' || rk === 'thread_tccl';
        const isLoaderRoot = rk === 'classloader';
        const env = await runChannel(
          `objects_lazy_${key}`,
          'java.inspector.objects',
          () =>
            api.inspectJavaObjects(site.id, {
              action: 'inspect',
              root_kind: rk,
              context_path: isWebRoot && objContextPath.trim() ? objContextPath.trim() : undefined,
              thread_id: isThreadRoot && Number.isFinite(tid) && tid > 0 ? tid : undefined,
              loader_id: isLoaderRoot && objLoaderId.trim() ? objLoaderId.trim() : undefined,
              path,
              max_fields: 200,
              max_array_length: Math.min(256, arrLimit),
              max_string_length: Number(objLimits.maxStringLength) || 512,
            }),
          { skipApply: true }
        );
        if (env?.data) {
          setObjInspectCache((prev) => ({
            ...prev,
            [key]: parseObjectInspectSnapshot(asRecord(env.data)),
          }));
        }
      } finally {
        setObjLoadingPaths((prev) => {
          const next = new Set(prev);
          next.delete(key);
          return next;
        });
      }
    },
    [
      isJavaSite,
      objContextPath,
      objLimits.maxArrayElements,
      objLimits.maxMapEntries,
      objLimits.maxStringLength,
      objLoaderId,
      objRootKind,
      objThreadId,
      offlineCachedMode,
      runChannel,
      site.id,
    ]
  );

  // Threads handlers
  const handleThreadsList = useCallback(
    async (pageOverride?: number, overrides?: { daemonFilter?: string; sort?: string }) => {
      if (!isJavaSite || offlineCachedMode) return;
      const targetPage = pageOverride ?? thPage;
      if (pageOverride !== undefined) setThPage(pageOverride);
      const effDaemon = overrides?.daemonFilter ?? thDaemonFilter;
      const effSort = overrides?.sort ?? thSort;
      const daemonVal = effDaemon === '1' ? true : effDaemon === '0' ? false : undefined;
      await runChannel('threads_list', 'java.inspector.threads', () =>
        api.inspectJavaThreads(site.id, {
          action: 'list',
          daemon: daemonVal,
          sort: effSort || 'id',
          page: targetPage,
          page_size: 200,
        })
      );
    },
    [isJavaSite, offlineCachedMode, runChannel, site.id, thDaemonFilter, thPage, thSort]
  );

  const handleThreadStack = useCallback(
    async (thread: JavaInspectorThreadItem) => {
      setSelectedThreadId(thread.id);
      if (offlineCachedMode || !isJavaSite) return;
      await runChannel('threads_stack', 'java.inspector.threads', () =>
        api.inspectJavaThreads(site.id, {
          action: 'stack',
          thread_id: thread.id,
          max_frames: 120,
          include_locks: true,
        })
      );
    },
    [isJavaSite, offlineCachedMode, runChannel, site.id]
  );

  const handleSelectThreadById = useCallback(
    (threadId: number) => {
      const list = asArray<JavaInspectorThreadItem>(
        asRecord(threadsData).threads ?? threadsData?.items
      );
      const found = list.find((item) => item.id === threadId);
      if (found) {
        void handleThreadStack(found);
      } else {
        setSelectedThreadId(threadId);
        if (!offlineCachedMode && isJavaSite) {
          void runChannel('threads_stack', 'java.inspector.threads', () =>
            api.inspectJavaThreads(site.id, {
              action: 'stack',
              thread_id: threadId,
              max_frames: 120,
              include_locks: true,
            })
          );
        }
      }
    },
    [handleThreadStack, isJavaSite, offlineCachedMode, runChannel, site.id, threadsData]
  );

  const handleThreadsDeadlock = useCallback(async () => {
    if (!isJavaSite || offlineCachedMode) return;
    await runChannel('threads_deadlock', 'java.inspector.threads', () =>
      api.inspectJavaThreads(site.id, {
        action: 'deadlock',
        include_stacks: true,
        max_frames: 60,
      })
    );
  }, [isJavaSite, offlineCachedMode, runChannel, site.id]);

  const handleConfirmInterrupt = useCallback(async () => {
    if (!interruptTarget) return;
    const tid = interruptTarget.id;
    const reason = interruptReason.trim() || undefined;
    setInterruptTarget(null);
    setInterruptReason('');
    const env = await runChannel('threads_interrupt', 'java.inspector.thread_interrupt', () =>
      api.interruptJavaThread(site.id, { thread_id: tid, reason })
    );
    if (env && env.status === 'ok') {
      pushToast(`${t('ji.threads_interrupt')} #${tid}`, 'success', 2200);
    }
  }, [interruptReason, interruptTarget, runChannel, site.id, t]);

  // Heap handlers
  const handleHeapInfo = useCallback(async () => {
    if (!isJavaSite || offlineCachedMode) return;
    await runChannel('heap_info', 'java.memory_dump', () => api.inspectJavaHeapInfo(site.id));
  }, [isJavaSite, offlineCachedMode, runChannel, site.id]);

  const handleConfirmHistogram = useCallback(async () => {
    const req = histConfirm;
    setHistConfirm(null);
    if (!req || !isJavaSite || offlineCachedMode) return;
    await runChannel('heap_hist', 'java.memory_dump', () =>
      api.histogramJavaHeap(site.id, {
        top: req.top,
        all_objects: !req.liveOnly,
      })
    );
  }, [histConfirm, isJavaSite, offlineCachedMode, runChannel, site.id]);

  const handleExecuteHeapDump = useCallback(
    async (params: {
      path?: string;
      live: boolean;
      compress: boolean;
      overwrite: boolean;
      timeout_ms: number;
    }) => {
      if (!isJavaSite || offlineCachedMode) return;
      await runChannel('heap_dump', 'java.memory_dump', () =>
        api.dumpJavaHeap(site.id, {
          path: params.path,
          live: params.live,
          overwrite: params.overwrite,
          timeout_ms: params.timeout_ms,
        })
      );
    },
    [isJavaSite, offlineCachedMode, runChannel, site.id]
  );

  // Cross-view handoff helpers
  const handleHandoffLoaderToObjects = useCallback(
    (loaderId: string) => {
      setObjRootKind('classloader');
      setObjLoaderId(loaderId);
      selectView('objects');
    },
    [selectView]
  );

  const handleSearchObjectsForClass = useCallback(
    (className: string) => {
      setObjClassFilter(className);
      setObjLimits((prev) => ({ ...prev, match: 'contains' }));
      selectView('objects');
      const hasValidRoot =
        (objRootKind === 'classloader' && objLoaderId.trim().length > 0) ||
        ((objRootKind === 'thread' || objRootKind === 'thread_tccl') && Number(objThreadId) > 0) ||
        objRootKind === 'servlet_context' ||
        objRootKind === 'spring_context';
      if (!offlineCachedMode && isJavaSite) {
        if (hasValidRoot) {
          pendingObjectSearchRef.current = null;
          void handleObjectsSearch({ classFilter: className, match: 'contains' });
        } else {
          pendingObjectSearchRef.current = { classFilter: className, match: 'contains' };
          if (objRoots.length === 0) {
            autoLoadedRef.current.add('objects');
            void handleObjectsRoots();
          }
        }
      }
    },
    [
      handleObjectsRoots,
      handleObjectsSearch,
      isJavaSite,
      objLoaderId,
      objRootKind,
      objRoots.length,
      objThreadId,
      offlineCachedMode,
      selectView,
    ]
  );

  const handleInspectLoaderFromThread = useCallback(
    (loaderId: string) => {
      selectView('classes');
      if (!isBootstrapClassloaderId(loaderId)) {
        setClsLoaderId(loaderId);
      }
    },
    [selectView]
  );

  const handleConstructMethodCall = useCallback(
    (payload: {
      className: string;
      methodName: string;
      params?: string[];
      modifiers?: string;
      returnType?: string;
      loaderId?: string;
    }) => {
      if (!onConstructCallInExec) return;
      const cleanLoader =
        payload.loaderId && !isBootstrapClassloaderId(payload.loaderId)
          ? payload.loaderId
          : undefined;
      const source = buildReflectionCallTemplate({
        className: payload.className,
        methodName: payload.methodName,
        params: payload.params,
        modifiers: payload.modifiers,
        returnType: payload.returnType,
        loaderId: cleanLoader,
      });
      onConstructCallInExec({ source, loaderId: cleanLoader });
    },
    [onConstructCallInExec]
  );

  const handleConstructObjectCall = useCallback(
    (payload: {
      className: string;
      objectPath: string;
      rootKind: string;
      loaderId?: string;
      objectHandle?: string;
    }) => {
      if (!onConstructCallInExec) return;
      const cleanLoader =
        payload.loaderId && !isBootstrapClassloaderId(payload.loaderId)
          ? payload.loaderId
          : undefined;
      const cleanHandle = payload.objectHandle?.trim() || undefined;
      const source = buildReflectionCallTemplate({
        className: payload.className,
        objectPath: payload.objectPath,
        rootKind: payload.rootKind,
        loaderId: cleanLoader,
        objectHandle: cleanHandle,
      });
      onConstructCallInExec({ source, loaderId: cleanLoader, objectHandle: cleanHandle });
    },
    [onConstructCallInExec]
  );

  // Consume cross-workbench bridge targets from JavaContainerView or sibling views
  useEffect(() => {
    if (!bridgeTarget || bridgeTarget.nonce === lastBridgeNonceRef.current) return;
    lastBridgeNonceRef.current = bridgeTarget.nonce;
    if (bridgeTarget.kind === 'decompile_class') {
      void handleInspectClassName(bridgeTarget.className, bridgeTarget.loaderId, {
        autoDecompile: true,
      });
    } else if (bridgeTarget.kind === 'inspect_object') {
      setObjClassFilter(bridgeTarget.classFilter);
      setObjLimits((prev) => ({ ...prev, match: 'contains' }));
      selectView('objects');
      if (!offlineCachedMode && isJavaSite) {
        const hasValidRoot =
          (objRootKind === 'classloader' && objLoaderId.trim().length > 0) ||
          ((objRootKind === 'thread' || objRootKind === 'thread_tccl') &&
            Number(objThreadId) > 0) ||
          objRootKind === 'servlet_context' ||
          objRootKind === 'spring_context';
        if (hasValidRoot) {
          pendingObjectSearchRef.current = null;
          void handleObjectsSearch({ classFilter: bridgeTarget.classFilter, match: 'contains' });
        } else {
          pendingObjectSearchRef.current = {
            classFilter: bridgeTarget.classFilter,
            match: 'contains',
          };
          if (objRoots.length === 0) {
            autoLoadedRef.current.add('objects');
            void handleObjectsRoots();
          }
        }
      }
    }
  }, [
    bridgeTarget,
    handleInspectClassName,
    handleObjectsRoots,
    handleObjectsSearch,
    isJavaSite,
    objLoaderId,
    objRootKind,
    objRoots.length,
    objThreadId,
    offlineCachedMode,
    selectView,
  ]);

  // Online first-screen auto-loading per view (skipped in offlineCachedMode; environment probing lives in System Diagnostics)
  useEffect(() => {
    if (!isJavaSite || offlineCachedMode) return;

    if (activeView === 'classes' && !autoLoadedRef.current.has('classes')) {
      autoLoadedRef.current.add('classes');
      void handleClassloadersTree();
    } else if (activeView === 'objects' && !autoLoadedRef.current.has('objects')) {
      autoLoadedRef.current.add('objects');
      void handleObjectsRoots();
    } else if (activeView === 'threads' && !autoLoadedRef.current.has('threads')) {
      autoLoadedRef.current.add('threads');
      void handleThreadsList(1);
    } else if (activeView === 'heap' && !autoLoadedRef.current.has('heap')) {
      autoLoadedRef.current.add('heap');
      void handleHeapInfo();
    }
  }, [
    activeView,
    handleClassloadersTree,
    handleHeapInfo,
    handleObjectsRoots,
    handleThreadsList,
    isJavaSite,
    offlineCachedMode,
  ]);

  // Honor initialAction once on mount
  useEffect(() => {
    if (initialActionDoneRef.current) return;
    initialActionDoneRef.current = true;
    if (initialAction) {
      const normalized = normalizeJavaInspectorView(initialPanel);
      onPanelChange?.(normalized, initialAction);
      if (isJavaSite && !offlineCachedMode) {
        if (normalized === 'threads' && initialAction === 'deadlock') {
          void handleThreadsDeadlock();
        }
      }
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (!isJavaSite) {
    return (
      <div
        className="flex h-full min-h-0 flex-1 items-center justify-center p-6"
        data-testid="java-inspector-unsupported-runtime"
      >
        <EmptyState
          size="page"
          title={t('ji.unsupported_title')}
          description={t('ji.unsupported_desc', { runtime: site.runtime })}
          icon={{ name: 'alert', tone: 'neutral' }}
        />
      </div>
    );
  }

  const tamperStale = (() => {
    if (!selectedClass || !clsTamper || clsTamper.class_name !== selectedClass.class_name) {
      return false;
    }
    const rawLoader = selectedClass.loader_id || clsLoaderId;
    const loaderKey = isBootstrapClassloaderId(rawLoader) ? '' : rawLoader.trim();
    const hotswappedAt =
      hotswappedAtByClass[`${selectedClass.class_name}::${loaderKey}`] ??
      hotswappedAtByClass[`${selectedClass.class_name}::`];
    if (!hotswappedAt) return false;
    const checkedAtMs = clsTamper.checked_at ? Date.parse(clsTamper.checked_at) : 0;
    return !Number.isFinite(checkedAtMs) || checkedAtMs < hotswappedAt;
  })();

  return (
    <div
      className="flex h-full min-h-0 flex-1 flex-col gap-3 p-4 overflow-hidden"
      data-testid="java-inspector-view"
    >
      {/* Clean single-row 4-view navigation + History & Logs drawer toggle */}
      <JavaInspectorTopBar
        activeView={activeView}
        onSelectView={(v) => selectView(v)}
        offlineCachedMode={offlineCachedMode}
        historyOpen={historyOpen}
        historyCount={historyEntries.length}
        isRunning={activeTaskEntries.length > 0}
        onToggleHistory={() => setHistoryOpen((prev) => !prev)}
      />

      {errorBanner &&
        (() => {
          const structured: AppError | null = isAppErrorValue(errorBanner) ? errorBanner : null;
          return (
            <div
              role="alert"
              data-testid="ji-error-banner"
              className="flex shrink-0 items-start justify-between gap-2 rounded-lg border border-status-danger-border bg-status-danger-subtle px-3 py-2 text-xs text-status-danger-fg"
            >
              <div className="flex min-w-0 flex-1 flex-col gap-1 break-words">
                <span>
                  {structured
                    ? formatErrorMessage(structured, locale, { includeDetail: true })
                    : typeof errorBanner === 'string'
                      ? errorBanner
                      : ''}
                </span>
                {structured?.technicalDetail && <ErrorDetailsDisclosure error={structured} />}
              </div>
              <Button
                type="button"
                size="xs"
                variant="ghost"
                aria-label={t('ji.dismiss_error')}
                onClick={() => setErrorBanner(null)}
                className="shrink-0"
              >
                {t('ji.dismiss_error')}
              </Button>
            </div>
          );
        })()}

      {/* Body split: active primary view + collapsible right History & Logs drawer */}
      <div className="flex min-h-0 flex-1 gap-3 overflow-hidden">
        <div className="flex min-h-0 min-w-0 flex-1 flex-col gap-3 overflow-hidden">
          {activeLiveTask && (
            <PluginLiveRunStatus
              pluginId={activeLiveTask.plugin}
              startedAtMs={activeLiveTask.startedAt}
            />
          )}

          {activeView === 'classes' && (
            <JavaInspectorClassesPanel
              siteId={site.id}
              liveDisabled={liveDisabled}
              loadersLoading={Boolean(runningTasks.classloaders)}
              classesLoading={Boolean(runningTasks.classes_search)}
              clTreeData={clTreeData}
              clExpandedIds={clExpandedIds}
              onToggleExpandLoader={(id) =>
                setClExpandedIds((prev) => {
                  const next = new Set(prev);
                  if (next.has(id)) next.delete(id);
                  else next.add(id);
                  return next;
                })
              }
              selectedLoader={selectedLoader}
              onSelectLoader={handleSelectLoader}
              onRefreshLoaders={() => void handleClassloadersTree()}
              onHandoffLoaderToObjects={handleHandoffLoaderToObjects}
              onExecuteWithLoader={onExecuteWithLoader}
              clsPattern={clsPattern}
              onChangePattern={setClsPattern}
              clsMatch={clsMatch}
              onChangeMatch={setClsMatch}
              clsSource={clsSource}
              onChangeSource={(nextSrc) => {
                setClsSource(nextSrc);
                if (!offlineCachedMode && isJavaSite && (clsPattern.trim() || clsLoaderId)) {
                  void handleClassesSearch({ source: nextSrc });
                }
              }}
              clsLoaderId={clsLoaderId}
              onClearLoaderFilter={() => handleSelectLoader(null)}
              clsItems={clsItems}
              onSearchClasses={() => void handleClassesSearch()}
              selectedClass={selectedClass}
              clsInfo={clsInfo}
              clsBytecode={clsBytecode}
              clsDecompile={clsDecompile}
              clsTamper={clsTamper}
              tamperStale={tamperStale}
              bytecodeSource={bytecodeSource}
              onChangeBytecodeSource={handleChangeBytecodeSource}
              loadingBytecode={Boolean(runningTasks.classes_bytecode)}
              loadingDecompile={Boolean(runningTasks.classes_decompile)}
              loadingTamper={Boolean(runningTasks.classes_tamper)}
              hotswapping={hotswapping}
              downloadingClass={downloadingClass}
              detailTabRequest={detailTabRequest}
              onSelectClass={(item) => void handleSelectClass(item)}
              onInspectClassName={(cn, lid) => void handleInspectClassName(cn, lid)}
              onFetchBytecode={() => void handleFetchBytecode()}
              onDecompileClass={() => void handleDecompileClass()}
              onTamperCheck={() => void handleTamperCheck()}
              onHotSwap={handleHotSwap}
              onDownloadDecompiledJava={() => void handleDownloadDecompiledJava()}
              onDownloadClass={() => void handleDownloadClass()}
              onSearchObjectsForClass={handleSearchObjectsForClass}
              onConstructMethodCall={onConstructCallInExec ? handleConstructMethodCall : undefined}
            />
          )}

          {activeView === 'objects' && (
            <JavaInspectorObjectsPanel
              liveDisabled={liveDisabled}
              offlineCachedMode={offlineCachedMode}
              rootsLoading={Boolean(runningTasks.objects_roots)}
              searching={Boolean(runningTasks.objects_search)}
              objRoots={objRoots}
              classloaderRoots={clTreeData?.roots}
              objRootKind={objRootKind}
              objContextPath={objContextPath}
              objContextId={objContextId}
              objThreadId={objThreadId}
              objLoaderId={objLoaderId}
              onChangeRootSelection={(patch) => {
                if (patch.rootKind !== undefined) setObjRootKind(patch.rootKind);
                if (patch.contextPath !== undefined) setObjContextPath(patch.contextPath);
                if (patch.contextId !== undefined) setObjContextId(patch.contextId);
                if (patch.threadId !== undefined) setObjThreadId(patch.threadId);
                if (patch.loaderId !== undefined) setObjLoaderId(patch.loaderId);
              }}
              objClassFilter={objClassFilter}
              onChangeClassFilter={setObjClassFilter}
              objFieldFilter={objFieldFilter}
              onChangeFieldFilter={setObjFieldFilter}
              objValueFilter={objValueFilter}
              onChangeValueFilter={setObjValueFilter}
              limits={objLimits}
              onChangeLimits={(patch) => setObjLimits((prev) => ({ ...prev, ...patch }))}
              onResetLimits={() => setObjLimits(DEFAULT_OBJECT_LIMITS)}
              onRefreshRoots={() => void handleObjectsRoots()}
              onApplyPreset={handleApplyObjectPreset}
              onSearch={() => void handleObjectsSearch()}
              objHits={objHits}
              objInspectPath={objInspectPath}
              objInspectData={objInspectData}
              inspectCache={objInspectCache}
              loadingPaths={objLoadingPaths}
              onInspectPath={(path) => void handleObjectsInspect(path)}
              onLazyExpandPath={(path) => void handleObjectsLazyExpand(path)}
              onInspectClassName={(cn) => void handleInspectClassName(cn)}
              onConstructObjectCall={onConstructCallInExec ? handleConstructObjectCall : undefined}
            />
          )}

          {activeView === 'threads' && (
            <JavaInspectorThreadsPanel
              siteId={site.id}
              liveDisabled={liveDisabled}
              threadsLoading={Boolean(runningTasks.threads_list)}
              deadlockLoading={Boolean(runningTasks.threads_deadlock)}
              threadsData={threadsData}
              selectedStatePill={thStatePill}
              onSelectStatePill={setThStatePill}
              filterQuery={thFilterQuery}
              onChangeFilterQuery={setThFilterQuery}
              thDaemonFilter={thDaemonFilter}
              onChangeDaemonFilter={(nextVal) => {
                setThDaemonFilter(nextVal);
                if (!offlineCachedMode && isJavaSite) {
                  void handleThreadsList(1, { daemonFilter: nextVal });
                }
              }}
              thSort={thSort}
              onChangeSort={(nextVal) => {
                setThSort(nextVal);
                if (!offlineCachedMode && isJavaSite) {
                  void handleThreadsList(1, { sort: nextVal });
                }
              }}
              thPage={thPage}
              onRefreshThreads={(page) => void handleThreadsList(page)}
              onCheckDeadlocks={() => void handleThreadsDeadlock()}
              onDismissDeadlock={() => setDeadlockData(null)}
              selectedThreadId={selectedThreadId}
              threadStackData={threadStackData}
              deadlockData={deadlockData}
              onSelectThread={(th) => void handleThreadStack(th)}
              onSelectThreadById={handleSelectThreadById}
              onRequestInterrupt={setInterruptTarget}
              onInspectClassFromFrame={(cn, lid) => void handleInspectClassName(cn, lid)}
              onInspectLoaderFromThread={handleInspectLoaderFromThread}
            />
          )}

          {activeView === 'heap' && (
            <JavaInspectorHeapPanel
              liveDisabled={liveDisabled}
              heapInfoLoading={Boolean(runningTasks.heap_info)}
              heapHistLoading={Boolean(runningTasks.heap_hist)}
              heapDumpLoading={Boolean(runningTasks.heap_dump)}
              heapInfo={heapInfo}
              heapHist={heapHist}
              heapDump={heapDump}
              onRefreshInfo={() => void handleHeapInfo()}
              onRequestHistogram={(params) => setHistConfirm(params)}
              onExecuteDump={(params) => void handleExecuteHeapDump(params)}
              onNavigateToFiles={onNavigateToFiles}
              onInspectClassFromHistogram={(cn) => void handleInspectClassName(cn)}
              onSearchObjectsFromHistogram={handleSearchObjectsForClass}
            />
          )}
        </div>

        {/* Right collapsible History & Run Logs drawer */}
        <JavaInspectorHistoryDrawer
          open={historyOpen}
          entries={historyEntries}
          loading={historyLoading}
          activeEnvelope={activeEnvelope}
          selectedEntryId={selectedHistoryId}
          onRefresh={() => void loadHistory()}
          onClose={() => setHistoryOpen(false)}
          onSelectEntry={(entry) => {
            setSelectedHistoryId(entry.id);
            if (
              entry.panel === 'threads' ||
              entry.panel === 'objects' ||
              entry.panel === 'classes' ||
              entry.panel === 'heap' ||
              entry.panel === 'classloaders'
            ) {
              selectView(normalizeJavaInspectorView(entry.panel), entry.action);
            }
            if (entry.response) {
              applyEnvelopeData(entry.response);
            }
          }}
        />
      </div>

      {/* Thread interrupt confirmation dialog */}
      <AlertDialog
        open={Boolean(interruptTarget)}
        onOpenChange={(open) => {
          if (!open) {
            setInterruptTarget(null);
            setInterruptReason('');
          }
        }}
      >
        <AlertDialogContent data-testid="ji-interrupt-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('ji.threads_interrupt_title', { id: interruptTarget?.id ?? 0 })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('ji.threads_interrupt_desc', { name: interruptTarget?.name ?? '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {interruptTarget && (
            <div className="flex flex-col gap-1 rounded-md border border-border bg-muted/40 p-2 font-mono text-2xs text-muted-foreground">
              <div>
                #{interruptTarget.id} · {interruptTarget.name} · {interruptTarget.state}
              </div>
              <div>{t('opsec.op_java_inspector_thread_interrupt_desc')}</div>
            </div>
          )}
          <Field>
            <FieldLabel>{t('ji.threads_interrupt_reason')}</FieldLabel>
            <Input
              size="sm"
              value={interruptReason}
              onChange={(e) => setInterruptReason(e.target.value)}
              placeholder={t('ji.threads_interrupt_reason_placeholder')}
            />
          </Field>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('ji.common_cancel')}</AlertDialogCancel>
            <AlertDialogAction
              data-testid="ji-interrupt-confirm-btn"
              onClick={() => void handleConfirmInterrupt()}
            >
              {t('ji.common_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Heap histogram confirmation dialog */}
      <AlertDialog
        open={Boolean(histConfirm)}
        onOpenChange={(open) => {
          if (!open) setHistConfirm(null);
        }}
      >
        <AlertDialogContent data-testid="ji-heap-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('ji.heap_confirm_hist_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {histConfirm?.liveOnly
                ? t('ji.heap_confirm_hist_live')
                : t('ji.heap_confirm_hist_all')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {histConfirm && (
            <div className="flex flex-col gap-1 rounded-md border border-border bg-muted/40 p-2 font-mono text-2xs text-muted-foreground break-all">
              <div>
                {`top=${histConfirm.top} · all_objects=${histConfirm.liveOnly ? '0' : '1'}`}
              </div>
              <div>{t('opsec.op_java_inspector_heap_histogram_desc')}</div>
            </div>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel>{t('ji.common_cancel')}</AlertDialogCancel>
            <AlertDialogAction
              data-testid="ji-heap-confirm-btn"
              onClick={() => void handleConfirmHistogram()}
            >
              {t('ji.common_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
