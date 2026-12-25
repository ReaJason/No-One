import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  CodeIcon,
  CpuIcon,
  Database01Icon,
  Download01Icon,
  Folder01Icon,
  HistoryIcon,
  Layers01Icon,
  PlayIcon,
  RefreshIcon,
  Search01Icon,
  SparklesIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorMessage } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { extractParentDirectory } from '@/components/plugins/pluginCatalog';
import { PluginLiveRunStatus, PluginRunLogPanel } from '@/components/plugins/PluginRunLogPanel';
import { PluginSchemaForm } from '@/components/plugins/PluginSchemaForm';
import { Alert, AlertDescription } from '@/components/ui/alert';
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
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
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
import { useI18n } from '@/lib/i18n';
import {
  base64ToUint8Array,
  collectAllClassloaderIds,
  flattenClassloaderTree,
  formatObjectPathSegments,
  sanitizeClassFilename,
} from '@/lib/javaInspectorHelpers';
import { saveFileWithPicker } from '@/lib/saveFile';
import { formatLocalDateTime } from '@/lib/time';
import type {
  JavaInspectorClassBytecodeData,
  JavaInspectorClassInfoData,
  JavaInspectorClassItem,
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
  JavaInspectorProbeData,
  JavaInspectorThreadItem,
  JavaInspectorThreadStackData,
  JavaInspectorThreadsListData,
  PluginArgDefinition,
  Site,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  initialPanel?: JavaInspectorPanelId;
  initialAction?: string;
  onPanelChange?: (panel: JavaInspectorPanelId, action?: string) => void;
  onCacheSummaryChange?: () => void;
  onNavigateToFiles?: (dirPath: string) => void;
}

const PANEL_ITEMS: Array<{
  id: JavaInspectorPanelId;
  labelKey:
    | 'ji.nav_threads'
    | 'ji.nav_objects'
    | 'ji.nav_classes'
    | 'ji.nav_heap'
    | 'ji.nav_classloaders';
  icon: typeof CpuIcon;
}> = [
  { id: 'threads', labelKey: 'ji.nav_threads', icon: CpuIcon },
  { id: 'objects', labelKey: 'ji.nav_objects', icon: Search01Icon },
  { id: 'classes', labelKey: 'ji.nav_classes', icon: CodeIcon },
  { id: 'heap', labelKey: 'ji.nav_heap', icon: Database01Icon },
  { id: 'classloaders', labelKey: 'ji.nav_classloaders', icon: Layers01Icon },
];

const THREAD_STATES = ['', 'RUNNABLE', 'BLOCKED', 'WAITING', 'TIMED_WAITING', 'NEW', 'TERMINATED'];

const CAPABILITY_KEYS = [
  'thread_mxbean',
  'deadlock_detection',
  'lock_details',
  'thread_cpu_time',
  'diagnostic_command',
  'heap_dump',
  'module_access_restricted',
  'classloader_classes_readable',
  'thread_locals_readable',
];

const MEMDUMP_SCHEMA: PluginArgDefinition[] = [
  {
    key: 'action',
    type: 'select',
    label: 'plugins.schema.memdump_action',
    description: 'plugins.schema.memdump_action_desc',
    required: true,
    default: 'info',
    options: [
      { value: 'info', label: 'plugins.schema.memdump_action_info' },
      { value: 'histogram', label: 'plugins.schema.memdump_action_histogram' },
      { value: 'dump', label: 'plugins.schema.memdump_action_dump' },
    ],
  },
  {
    key: 'top',
    type: 'number',
    label: 'plugins.schema.memdump_top',
    description: 'plugins.schema.memdump_top_desc',
    default: '100',
    minimum: 1,
    maximum: 1000,
    step: 1,
    integer: true,
    visible_when: [{ key: 'action', equals: ['histogram'] }],
  },
  {
    key: 'all_objects',
    type: 'boolean',
    label: 'plugins.schema.memdump_all_objects',
    description: 'plugins.schema.memdump_all_objects_desc',
    default: '1',
    visible_when: [{ key: 'action', equals: ['histogram'] }],
  },
  {
    key: 'class_filter',
    type: 'string',
    label: 'plugins.schema.memdump_class_filter',
    description: 'plugins.schema.memdump_class_filter_desc',
    placeholder: 'com.example.',
    visible_when: [{ key: 'action', equals: ['histogram'] }],
  },
  {
    key: 'path',
    type: 'string',
    label: 'plugins.schema.memdump_path',
    description: 'plugins.schema.memdump_path_desc',
    placeholder: '/tmp/heap.hprof',
    visible_when: [{ key: 'action', equals: ['dump'] }],
  },
  {
    key: 'live',
    type: 'boolean',
    label: 'plugins.schema.memdump_live',
    description: 'plugins.schema.memdump_live_desc',
    default: '1',
    visible_when: [{ key: 'action', equals: ['dump'] }],
  },
  {
    key: 'overwrite',
    type: 'boolean',
    label: 'plugins.schema.memdump_overwrite',
    description: 'plugins.schema.memdump_overwrite_desc',
    default: '1',
    visible_when: [{ key: 'action', equals: ['dump'] }],
  },
  {
    key: 'timeout_ms',
    type: 'number',
    label: 'plugins.schema.memdump_timeout_ms',
    description: 'plugins.schema.memdump_timeout_ms_desc',
    default: '180000',
    minimum: 10000,
    maximum: 600000,
    step: 1000,
    integer: true,
    visible_when: [{ key: 'action', equals: ['dump'] }],
  },
];

function asRecord(v: unknown): Record<string, unknown> {
  return v && typeof v === 'object' ? (v as Record<string, unknown>) : {};
}

function asArray<T>(v: unknown): T[] {
  return Array.isArray(v) ? (v as T[]) : [];
}

function asStr(v: unknown, fallback = ''): string {
  if (typeof v === 'string') return v;
  if (typeof v === 'number' || typeof v === 'boolean' || typeof v === 'bigint') {
    return String(v);
  }
  return fallback;
}

function formatNumBytes(raw: unknown): string {
  const n = Number(raw);
  if (!Number.isFinite(n) || n < 0) return asStr(raw, '-');
  return formatBytes(n);
}

function formatUptimeMs(raw: unknown): string {
  const ms = Number(raw);
  if (!Number.isFinite(ms) || ms < 0) return '-';
  const sec = Math.floor(ms / 1000);
  if (sec < 60) return `${sec}s`;
  const min = Math.floor(sec / 60);
  const remSec = sec % 60;
  if (min < 60) return `${min}m ${remSec}s`;
  const hrs = Math.floor(min / 60);
  return `${hrs}h ${min % 60}m`;
}

function formatContextRef(
  cr: string | { context_path?: string; type?: string; [key: string]: unknown }
): string {
  if (typeof cr === 'string') return cr;
  const ctxPath = cr.context_path ?? '';
  const kind = cr.type ?? '';
  if (ctxPath && kind) return `${ctxPath} (${kind})`;
  return ctxPath || kind || '-';
}

export const JavaInspectorView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  initialPanel = 'threads',
  initialAction,
  onPanelChange,
  onCacheSummaryChange,
  onNavigateToFiles,
}) => {
  const { t, locale } = useI18n();
  const [panel, setPanel] = useState<JavaInspectorPanelId>(initialPanel);
  const [probeData, setProbeData] = useState<JavaInspectorProbeData | null>(null);
  const [probing, setProbing] = useState(false);
  const [errorBanner, setErrorBanner] = useState<string | null>(null);

  const [activeEnvelope, setActiveEnvelope] = useState<JavaInspectorEnvelope | null>(null);
  const [runningPluginId, setRunningPluginId] = useState<string | null>(null);
  const [runningStartedAt, setRunningStartedAt] = useState<number>(0);

  const [historyEntries, setHistoryEntries] = useState<JavaInspectorHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);

  // Threads state
  const [thNameFilter, setThNameFilter] = useState('');
  const [thStateFilter, setThStateFilter] = useState('');
  const [thDaemonFilter, setThDaemonFilter] = useState('');
  const [thGroupFilter, setThGroupFilter] = useState('');
  const [thSort, setThSort] = useState('id');
  const [thPage, setThPage] = useState(1);
  const [threadsData, setThreadsData] = useState<JavaInspectorThreadsListData | null>(null);
  const [selectedThreadId, setSelectedThreadId] = useState<number | null>(null);
  const [threadStackData, setThreadStackData] = useState<JavaInspectorThreadStackData | null>(null);
  const [deadlockData, setDeadlockData] = useState<JavaInspectorDeadlockData | null>(null);
  const [interruptTarget, setInterruptTarget] = useState<JavaInspectorThreadItem | null>(null);
  const [interruptReason, setInterruptReason] = useState('');

  // Objects state
  const [objRoots, setObjRoots] = useState<JavaInspectorObjectRootItem[]>([]);
  const [objRootKind, setObjRootKind] = useState('thread');
  const [objContextPath, setObjContextPath] = useState('');
  const [objThreadId, setObjThreadId] = useState('');
  const [objLoaderId, setObjLoaderId] = useState('');
  const [objClassFilter, setObjClassFilter] = useState('');
  const [objMatch, setObjMatch] = useState('glob');
  const [objIncludeSubtypes, setObjIncludeSubtypes] = useState(false);
  const [objFieldFilter, setObjFieldFilter] = useState('');
  const [objValueFilter, setObjValueFilter] = useState('');
  const [objValueMatch, setObjValueMatch] = useState('contains');
  const [objIncludeMeta, setObjIncludeMeta] = useState(false);
  const [objMaxDepth, setObjMaxDepth] = useState('5');
  const [objMaxResults, setObjMaxResults] = useState('50');
  const [objHits, setObjHits] = useState<JavaInspectorObjectSearchHit[]>([]);
  const [objInspectPath, setObjInspectPath] = useState<JavaInspectorObjectPathSegment[]>([]);
  const [objInspectData, setObjInspectData] = useState<{
    class_name?: string;
    value?: string;
    preview?: string;
    inaccessible?: boolean;
    fields?: JavaInspectorObjectFieldItem[];
    elements?: JavaInspectorObjectFieldItem[];
  } | null>(null);

  // Classes state
  const [clsPattern, setClsPattern] = useState('');
  const [clsMatch, setClsMatch] = useState('contains');
  const [clsSource, setClsSource] = useState('all');
  const [clsLoaderId, setClsLoaderId] = useState('');
  const [clsItems, setClsItems] = useState<JavaInspectorClassItem[]>([]);
  const [selectedClass, setSelectedClass] = useState<JavaInspectorClassItem | null>(null);
  const [clsInfo, setClsInfo] = useState<JavaInspectorClassInfoData | null>(null);
  const [downloadingClass, setDownloadingClass] = useState(false);

  // Heap state
  const [heapInfo, setHeapInfo] = useState<JavaInspectorHeapInfoData | null>(null);
  const [heapHist, setHeapHist] = useState<JavaInspectorHeapHistogramData | null>(null);
  const [heapDump, setHeapDump] = useState<JavaInspectorHeapDumpData | null>(null);
  const [heapConfirmPayload, setHeapConfirmPayload] = useState<{
    action: 'histogram' | 'dump';
    args: Record<string, string>;
  } | null>(null);

  // ClassLoaders state
  const [clFocusId, setClFocusId] = useState('');
  const [clTreeData, setClTreeData] = useState<JavaInspectorClassloadersTreeData | null>(null);
  const [clExpandedIds, setClExpandedIds] = useState<Set<string>>(() => new Set());
  const [selectedLoader, setSelectedLoader] = useState<JavaInspectorClassloaderNode | null>(null);

  const probeDoneRef = useRef(false);
  const initialActionDoneRef = useRef(false);
  const runSeqRef = useRef(0);
  const probeDataRef = useRef<JavaInspectorProbeData | null>(null);
  probeDataRef.current = probeData;

  const isJavaSite = site.runtime === 'java';
  const liveDisabled = offlineCachedMode || !isJavaSite || Boolean(runningPluginId);

  const selectPanel = useCallback(
    (next: JavaInspectorPanelId, action?: string) => {
      setPanel(next);
      onPanelChange?.(next, action);
    },
    [onPanelChange]
  );

  const applyEnvelopeData = useCallback((env: JavaInspectorEnvelope) => {
    setActiveEnvelope(env);
    const data = asRecord(env.data);
    if (env.panel === 'runtime' && env.action === 'probe') {
      setProbeData(data);
      return;
    }
    if (env.panel === 'threads') {
      if (env.action === 'list') {
        setThreadsData(data);
        setDeadlockData(null);
      } else if (env.action === 'stack') {
        setThreadStackData(data);
      } else if (env.action === 'deadlock') {
        setDeadlockData(data);
      }
      return;
    }
    if (env.panel === 'objects') {
      if (env.action === 'roots') {
        const parsedRoots: JavaInspectorObjectRootItem[] = [
          ...asArray<JavaInspectorObjectRootItem>(data.roots),
          ...asArray<Record<string, unknown>>(data.servlet_contexts).map((r) => ({
            kind: 'servlet_context',
            context_path: asStr(r.context_path),
            label: asStr(r.display_name || r.context_path),
          })),
          ...asArray<Record<string, unknown>>(data.spring_contexts).map((r) => ({
            kind: 'spring_context',
            context_path: asStr(r.context_path),
            label: asStr(r.display_name || r.id),
          })),
          ...asArray<Record<string, unknown>>(data.threads).map((r) => ({
            kind: 'thread',
            thread_id: Number(r.id ?? 0),
            thread_name: asStr(r.name),
            label: asStr(r.name),
          })),
          ...asArray<Record<string, unknown>>(data.classloaders).map((r) => ({
            kind: 'classloader',
            loader_id: asStr(r.loader_id),
            label: asStr(r.class_name),
          })),
        ];
        setObjRoots(parsedRoots);
        setObjThreadId((prev) => {
          if (prev.trim()) return prev;
          const th = parsedRoots.find((r) => r.kind === 'thread' && (r.thread_id ?? 0) > 0);
          return th?.thread_id ? String(th.thread_id) : prev;
        });
        setObjLoaderId((prev) => {
          if (prev.trim()) return prev;
          const cl = parsedRoots.find((r) => r.kind === 'classloader' && r.loader_id);
          return cl?.loader_id || prev;
        });
      } else if (env.action === 'search') {
        const hits = asArray<JavaInspectorObjectSearchHit>(data.hits ?? data.results);
        setObjHits(hits);
      } else if (env.action === 'inspect') {
        const inaccFields = asArray(data.inaccessible_fields);
        setObjInspectData({
          class_name: typeof data.class_name === 'string' ? data.class_name : undefined,
          value: typeof data.value === 'string' ? data.value : undefined,
          preview: typeof data.preview === 'string' ? data.preview : undefined,
          inaccessible: Boolean(data.inaccessible) || inaccFields.length > 0,
          fields: asArray<JavaInspectorObjectFieldItem>(data.fields),
          elements: asArray<JavaInspectorObjectFieldItem>(data.elements),
        });
      }
      return;
    }
    if (env.panel === 'classes') {
      if (env.action === 'search') {
        setClsItems(asArray<JavaInspectorClassItem>(data.items ?? data.classes));
      } else if (env.action === 'info') {
        setClsInfo(data as JavaInspectorClassInfoData);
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

  const loadHistory = useCallback(async () => {
    setHistoryLoading(true);
    try {
      const res = await api.listJavaInspectorHistory(site.id, {
        limit: 30,
        includeResponse: 'all',
      });
      const entries = res.entries ?? [];
      setHistoryEntries(entries);
      if (offlineCachedMode && !probeDataRef.current) {
        const probeEntry = entries.find(
          (e) => e.panel === 'runtime' && e.action === 'probe' && e.response?.data
        );
        if (probeEntry?.response?.data) {
          setProbeData(asRecord(probeEntry.response.data));
        }
      }
    } catch {
      // keep existing list
    } finally {
      setHistoryLoading(false);
    }
  }, [offlineCachedMode, site.id]);

  const runProbe = useCallback(async () => {
    if (!isJavaSite || offlineCachedMode) return;
    const seq = ++runSeqRef.current;
    setProbing(true);
    setErrorBanner(null);
    setRunningPluginId('java.inspector');
    setRunningStartedAt(Date.now());
    try {
      const env = await api.probeJavaInspector(site.id);
      if (seq !== runSeqRef.current) return;
      applyEnvelopeData(env);
      await loadHistory();
      onCacheSummaryChange?.();
    } catch (err) {
      if (seq !== runSeqRef.current) return;
      setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
    } finally {
      if (seq === runSeqRef.current) {
        setProbing(false);
        setRunningPluginId(null);
      }
    }
  }, [
    applyEnvelopeData,
    isJavaSite,
    loadHistory,
    locale,
    offlineCachedMode,
    onCacheSummaryChange,
    site.id,
  ]);

  useEffect(() => {
    void loadHistory();
  }, [loadHistory]);

  useEffect(() => {
    if (!isJavaSite || offlineCachedMode || probeDoneRef.current) return;
    probeDoneRef.current = true;
    void runProbe();
  }, [isJavaSite, offlineCachedMode, runProbe]);

  const runTracked = useCallback(
    async <T,>(
      pluginLabel: string,
      fn: () => Promise<JavaInspectorEnvelope<T>>
    ): Promise<JavaInspectorEnvelope<T> | null> => {
      const seq = ++runSeqRef.current;
      setErrorBanner(null);
      setRunningPluginId(pluginLabel);
      setRunningStartedAt(Date.now());
      try {
        const env = await fn();
        if (seq !== runSeqRef.current) return null;
        applyEnvelopeData(env as unknown as JavaInspectorEnvelope);
        await loadHistory();
        onCacheSummaryChange?.();
        return env;
      } catch (err) {
        if (seq !== runSeqRef.current) return null;
        setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
        await loadHistory();
        onCacheSummaryChange?.();
        return null;
      } finally {
        if (seq === runSeqRef.current) {
          setRunningPluginId(null);
        }
      }
    },
    [applyEnvelopeData, loadHistory, locale, onCacheSummaryChange]
  );

  // Threads handlers
  const handleThreadsList = useCallback(
    async (pageOverride?: number) => {
      const targetPage = pageOverride ?? thPage;
      if (pageOverride !== undefined) setThPage(pageOverride);
      const daemonVal = thDaemonFilter === '1' ? true : thDaemonFilter === '0' ? false : undefined;
      await runTracked('java.inspector.threads', () =>
        api.inspectJavaThreads(site.id, {
          action: 'list',
          name_contains: thNameFilter.trim() || undefined,
          state: thStateFilter || undefined,
          daemon: daemonVal,
          group_contains: thGroupFilter.trim() || undefined,
          sort: thSort || 'id',
          page: targetPage,
          page_size: 200,
        })
      );
    },
    [
      runTracked,
      site.id,
      thDaemonFilter,
      thGroupFilter,
      thNameFilter,
      thPage,
      thSort,
      thStateFilter,
    ]
  );

  const handleThreadStack = useCallback(
    async (thread: JavaInspectorThreadItem) => {
      setSelectedThreadId(thread.id);
      if (offlineCachedMode) return;
      await runTracked('java.inspector.threads', () =>
        api.inspectJavaThreads(site.id, {
          action: 'stack',
          thread_id: thread.id,
          max_frames: 120,
          include_locks: true,
        })
      );
    },
    [offlineCachedMode, runTracked, site.id]
  );

  const handleThreadsDeadlock = useCallback(async () => {
    await runTracked('java.inspector.threads', () =>
      api.inspectJavaThreads(site.id, {
        action: 'deadlock',
        include_stacks: true,
        max_frames: 60,
      })
    );
  }, [runTracked, site.id]);

  const handleConfirmInterrupt = useCallback(async () => {
    if (!interruptTarget) return;
    const tid = interruptTarget.id;
    const reason = interruptReason.trim() || undefined;
    setInterruptTarget(null);
    setInterruptReason('');
    const env = await runTracked('java.inspector.thread_interrupt', () =>
      api.interruptJavaThread(site.id, { thread_id: tid, reason })
    );
    if (env && env.status === 'ok') {
      pushToast(`${t('ji.threads_interrupt')} #${tid}`, 'success', 2200);
    }
  }, [interruptReason, interruptTarget, runTracked, site.id, t]);

  // Objects handlers
  const handleObjectsRoots = useCallback(async () => {
    await runTracked('java.inspector.objects', () =>
      api.inspectJavaObjects(site.id, { action: 'roots' })
    );
  }, [runTracked, site.id]);

  const handleObjectsSearch = useCallback(async () => {
    const tid = Number(objThreadId);
    await runTracked('java.inspector.objects', () =>
      api.inspectJavaObjects(site.id, {
        action: 'search',
        root_kind: objRootKind.trim() || 'thread',
        context_path: objContextPath.trim() || undefined,
        thread_id: Number.isFinite(tid) && tid > 0 ? tid : undefined,
        loader_id: objLoaderId.trim() || undefined,
        class_filter: objClassFilter.trim() || undefined,
        match: objMatch || 'glob',
        include_subtypes: objIncludeSubtypes,
        field_filter: objFieldFilter.trim() || undefined,
        value_filter: objValueFilter.trim() || undefined,
        value_match: objValueMatch || 'contains',
        include_meta_objects: objIncludeMeta,
        max_depth: Number(objMaxDepth) || 5,
        max_results: Number(objMaxResults) || 50,
      })
    );
  }, [
    objClassFilter,
    objContextPath,
    objFieldFilter,
    objIncludeMeta,
    objIncludeSubtypes,
    objLoaderId,
    objMatch,
    objMaxDepth,
    objMaxResults,
    objRootKind,
    objThreadId,
    objValueFilter,
    objValueMatch,
    runTracked,
    site.id,
  ]);

  const handleObjectsInspect = useCallback(
    async (path: JavaInspectorObjectPathSegment[]) => {
      if (offlineCachedMode) return;
      setObjInspectPath(path);
      const tid = Number(objThreadId);
      await runTracked('java.inspector.objects', () =>
        api.inspectJavaObjects(site.id, {
          action: 'inspect',
          root_kind: objRootKind.trim() || 'thread',
          context_path: objContextPath.trim() || undefined,
          thread_id: Number.isFinite(tid) && tid > 0 ? tid : undefined,
          loader_id: objLoaderId.trim() || undefined,
          path,
          max_fields: 200,
          max_array_length: 100,
          max_string_length: 512,
        })
      );
    },
    [objContextPath, objLoaderId, objRootKind, objThreadId, offlineCachedMode, runTracked, site.id]
  );

  // Classes handlers
  const handleClassesSearch = useCallback(async () => {
    const trimmed = clsPattern.trim();
    if (!trimmed) return;
    await runTracked('java.inspector.classes', () =>
      api.inspectJavaClasses(site.id, {
        action: 'search',
        pattern: trimmed,
        match: clsMatch,
        source: clsSource,
        loader_id: clsLoaderId.trim() || undefined,
        page: 1,
        page_size: 200,
      })
    );
  }, [clsLoaderId, clsMatch, clsPattern, clsSource, runTracked, site.id]);

  const handleSelectClass = useCallback(
    async (item: JavaInspectorClassItem) => {
      setSelectedClass(item);
      if (offlineCachedMode) return;
      await runTracked('java.inspector.classes', () =>
        api.inspectJavaClasses(site.id, {
          action: 'info',
          class_name: item.class_name,
          loader_id: item.loader_id || clsLoaderId.trim() || undefined,
          max_members: 200,
        })
      );
    },
    [clsLoaderId, offlineCachedMode, runTracked, site.id]
  );

  const handleDownloadClass = useCallback(async () => {
    if (!selectedClass || offlineCachedMode) return;
    setDownloadingClass(true);
    try {
      const env = await runTracked('java.inspector.classes', () =>
        api.inspectJavaClasses(site.id, {
          action: 'bytecode',
          class_name: selectedClass.class_name,
          loader_id: selectedClass.loader_id || clsLoaderId.trim() || undefined,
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
      setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
    } finally {
      setDownloadingClass(false);
    }
  }, [clsLoaderId, locale, offlineCachedMode, runTracked, selectedClass, site.id, t]);

  // Heap handlers
  const handleHeapInfo = useCallback(async () => {
    await runTracked('java.memory_dump', () => api.inspectJavaHeapInfo(site.id));
  }, [runTracked, site.id]);

  const handleConfirmHeapAction = useCallback(async () => {
    const payload = heapConfirmPayload;
    setHeapConfirmPayload(null);
    if (!payload) return;
    if (payload.action === 'histogram') {
      const allObj = payload.args.all_objects !== '0' && payload.args.all_objects !== 'false';
      await runTracked('java.memory_dump', () =>
        api.histogramJavaHeap(site.id, {
          top: Number(payload.args.top) || 100,
          all_objects: allObj,
          class_filter: payload.args.class_filter?.trim() || undefined,
        })
      );
    } else if (payload.action === 'dump') {
      const live = payload.args.live !== '0' && payload.args.live !== 'false';
      const overwrite = payload.args.overwrite !== '0' && payload.args.overwrite !== 'false';
      await runTracked('java.memory_dump', () =>
        api.dumpJavaHeap(site.id, {
          path: payload.args.path?.trim() || undefined,
          live,
          overwrite,
          timeout_ms: Number(payload.args.timeout_ms) || 180000,
        })
      );
    }
  }, [heapConfirmPayload, runTracked, site.id]);

  // ClassLoaders handlers
  const handleClassloadersTree = useCallback(async () => {
    await runTracked('java.inspector.classloaders', () =>
      api.inspectJavaClassloaders(site.id, {
        focus_loader_id: clFocusId.trim() || undefined,
        include_urls: true,
        include_thread_refs: true,
        include_context_refs: true,
      })
    );
  }, [clFocusId, runTracked, site.id]);

  // Honor initialAction once on mount (after probe has initialized)
  useEffect(() => {
    if (initialActionDoneRef.current) return;
    initialActionDoneRef.current = true;
    if (initialAction) {
      onPanelChange?.(initialPanel, initialAction);
      if (isJavaSite && !offlineCachedMode) {
        if (initialPanel === 'threads' && initialAction === 'deadlock') {
          void handleThreadsDeadlock();
        } else if (initialPanel === 'objects' && initialAction === 'roots') {
          void handleObjectsRoots();
        } else if (initialPanel === 'heap' && initialAction === 'info') {
          void handleHeapInfo();
        } else if (initialPanel === 'classloaders' && initialAction === 'tree') {
          void handleClassloadersTree();
        }
      }
    }
    // run once for initial URL
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const threadItems = useMemo(
    () => asArray<JavaInspectorThreadItem>(asRecord(threadsData).threads ?? threadsData?.items),
    [threadsData]
  );
  const threadStateCounts = useMemo(() => {
    const raw = asRecord(asRecord(threadsData).state_counts);
    return Object.entries(raw).filter(([, v]) => Number(v) > 0);
  }, [threadsData]);
  const threadFilteredTotal = Number(
    asRecord(threadsData).filtered_total ?? threadsData?.total ?? threadItems.length
  );
  const threadPageSize = Number(asRecord(threadsData).page_size ?? 200) || 200;
  const threadTotalPages = Math.max(1, Math.ceil(threadFilteredTotal / threadPageSize));

  const flattenedLoaders = useMemo(
    () =>
      flattenClassloaderTree(
        asArray<JavaInspectorClassloaderNode>(clTreeData?.roots),
        clExpandedIds
      ),
    [clExpandedIds, clTreeData]
  );

  const threadVirtual = useVirtualTableRows({
    items: threadItems,
    getItemId: (item, idx) => `${item.id}:${idx}`,
    estimatedRowHeight: 36,
    overscan: 8,
    headerHeight: 36,
    defaultViewportHeight: 320,
    resetKey: `${site.id}:threads:${threadItems.length}:${thPage}`,
  });

  const classVirtual = useVirtualTableRows({
    items: clsItems,
    getItemId: (item, idx) => `${item.class_name}:${item.loader_id ?? ''}:${idx}`,
    estimatedRowHeight: 36,
    overscan: 8,
    headerHeight: 36,
    defaultViewportHeight: 320,
    resetKey: `${site.id}:classes:${clsItems.length}`,
  });

  const loaderVirtual = useVirtualTableRows({
    items: flattenedLoaders,
    getItemId: (row) => row.node.loader_id,
    estimatedRowHeight: 36,
    overscan: 8,
    headerHeight: 36,
    defaultViewportHeight: 360,
    resetKey: `${site.id}:cl:${flattenedLoaders.length}`,
  });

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

  const probeRec = asRecord(probeData);
  const probeCaps = asRecord(probeData?.capabilities);
  const selectedThread = threadItems.find((x) => x.id === selectedThreadId) ?? null;
  const startTimeMs = Number(probeRec.start_time_ms);
  const startTimeDisplay =
    Number.isFinite(startTimeMs) && startTimeMs > 0
      ? formatLocalDateTime(new Date(startTimeMs).toISOString())
      : '';
  const confirmAllObjects =
    heapConfirmPayload?.args.all_objects !== '0' &&
    heapConfirmPayload?.args.all_objects !== 'false';

  return (
    <div
      className="flex h-full min-h-0 flex-1 flex-col overflow-hidden"
      data-testid="java-inspector-view"
    >
      {/* Main split */}
      <div className="flex min-h-0 flex-1 overflow-hidden">
        {/* Left rail */}
        <aside className="flex w-64 shrink-0 flex-col gap-2 border-r border-border bg-card p-3 overflow-hidden">
          <div
            className="flex flex-col gap-2 rounded-lg border border-border bg-muted/40 p-3"
            data-testid="ji-runtime-summary"
          >
            <div className="flex items-center justify-between gap-2">
              <span className="text-xs font-semibold text-foreground">
                {t('ji.runtime_summary')}
              </span>
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="ji-probe-btn"
                disabled={liveDisabled || probing}
                onClick={() => void runProbe()}
              >
                {probing ? (
                  <Spinner className="size-3" />
                ) : (
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                )}
                <span>{probing ? t('ji.probing') : t('ji.probe_btn')}</span>
              </Button>
            </div>
            {probeData ? (
              <div className="flex flex-col gap-1 text-2xs">
                <div className="font-mono text-foreground">{probeData.java_version || '-'}</div>
                <div className="text-muted-foreground break-all">
                  {asStr(probeRec.java_vm_name || probeData.vm_name, '-')}
                </div>
                {(probeRec.java_vendor || probeData.vm_vendor) && (
                  <div className="text-muted-foreground break-all">
                    {asStr(probeRec.java_vendor || probeData.vm_vendor)}
                  </div>
                )}
                <div className="flex flex-wrap gap-x-2 gap-y-1 font-mono text-3xs text-muted-foreground">
                  {probeData.pid && <span>PID {probeData.pid}</span>}
                  {probeData.uptime_ms !== undefined && (
                    <span>up {formatUptimeMs(probeData.uptime_ms)}</span>
                  )}
                </div>
                {startTimeDisplay && (
                  <div className="font-mono text-3xs text-muted-foreground">{startTimeDisplay}</div>
                )}
                <div className="flex flex-wrap gap-1 pt-1">
                  {CAPABILITY_KEYS.map((key) => {
                    const ok = Boolean(probeCaps[key]);
                    return (
                      <Badge key={key} variant={ok ? 'outline' : 'secondary'} className="text-3xs">
                        <span>{key}</span>
                      </Badge>
                    );
                  })}
                </div>
              </div>
            ) : (
              <p className="text-2xs text-muted-foreground">{t('ji.probe_empty')}</p>
            )}
          </div>

          <nav className="flex flex-col gap-1" aria-label={t('ji.title')}>
            {PANEL_ITEMS.map((item) => (
              <Button
                key={item.id}
                type="button"
                variant={panel === item.id ? 'secondary' : 'ghost'}
                size="sm"
                className="justify-start gap-2"
                data-testid={`ji-nav-${item.id}`}
                onClick={() => selectPanel(item.id)}
              >
                <HugeiconsIcon icon={item.icon} strokeWidth={2} />
                <span>{t(item.labelKey)}</span>
              </Button>
            ))}
          </nav>

          <div className="flex min-h-0 flex-1 flex-col gap-2 border-t border-border pt-3 overflow-hidden">
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-1 text-xs font-semibold text-foreground">
                <HugeiconsIcon icon={HistoryIcon} strokeWidth={2} className="size-3" />
                <span>{t('ji.history_title')}</span>
                <Badge variant="secondary" className="text-3xs">
                  <span>{historyEntries.length}</span>
                </Badge>
              </div>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={t('ji.history_refresh')}
                disabled={historyLoading}
                onClick={() => void loadHistory()}
              >
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} />
              </Button>
            </div>
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="pe-4"
              data-testid="ji-history-list"
            >
              {historyEntries.length === 0 ? (
                <p className="text-2xs text-muted-foreground py-2">{t('ji.history_empty')}</p>
              ) : (
                <div className="flex flex-col gap-1">
                  {historyEntries.map((entry) => (
                    <button
                      key={entry.id}
                      type="button"
                      data-testid="ji-history-item"
                      onClick={() => {
                        if (
                          entry.panel === 'threads' ||
                          entry.panel === 'objects' ||
                          entry.panel === 'classes' ||
                          entry.panel === 'heap' ||
                          entry.panel === 'classloaders'
                        ) {
                          selectPanel(entry.panel, entry.action);
                        }
                        if (entry.response) {
                          applyEnvelopeData(entry.response);
                        }
                      }}
                      className="flex flex-col gap-1 rounded-md border border-border/60 bg-background p-2 text-left hover:bg-muted/60"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <span className="font-mono text-2xs font-medium text-foreground">
                          {entry.panel}.{entry.action}
                        </span>
                        <Badge
                          variant={entry.status === 'ok' ? 'outline' : 'destructive'}
                          className="text-3xs"
                        >
                          <span>{entry.status}</span>
                        </Badge>
                      </div>
                      {entry.target_summary && (
                        <span className="font-mono text-3xs text-muted-foreground break-all">
                          {entry.target_summary}
                        </span>
                      )}
                      <span className="font-mono text-3xs text-muted-foreground">
                        {entry.duration_ms} ms
                      </span>
                    </button>
                  ))}
                </div>
              )}
            </ScrollArea>
          </div>
        </aside>

        {/* Center / Detail */}
        <div className="flex min-w-0 flex-1 flex-col gap-3 p-4 overflow-hidden">
          {offlineCachedMode && (
            <Alert data-testid="ji-offline-banner">
              <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} />
              <AlertDescription className="text-xs">{t('ji.offline_banner')}</AlertDescription>
            </Alert>
          )}

          {errorBanner && (
            <Alert variant="destructive" data-testid="ji-error-banner">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription className="font-mono text-xs break-all">
                {errorBanner}
              </AlertDescription>
            </Alert>
          )}

          {/* THREADS PANEL */}
          {panel === 'threads' && (
            <div
              className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
              data-testid="ji-panel-threads"
            >
              <div className="flex flex-wrap items-end gap-2 rounded-lg border border-border bg-card p-3">
                <Field className="w-40">
                  <FieldLabel>{t('ji.threads_name_filter')}</FieldLabel>
                  <Input
                    size="sm"
                    disabled={liveDisabled}
                    value={thNameFilter}
                    onChange={(e) => setThNameFilter(e.target.value)}
                    placeholder={t('ji.threads_name_placeholder')}
                  />
                </Field>
                <Field className="w-36">
                  <FieldLabel>{t('ji.threads_state_filter')}</FieldLabel>
                  <NativeSelect
                    size="sm"
                    disabled={liveDisabled}
                    value={thStateFilter}
                    onChange={(e) => setThStateFilter(e.target.value)}
                  >
                    {THREAD_STATES.map((st) => (
                      <NativeSelectOption key={st || 'all'} value={st}>
                        {st || t('ji.threads_state_all')}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
                <Field className="w-32">
                  <FieldLabel>{t('ji.threads_daemon_filter')}</FieldLabel>
                  <NativeSelect
                    size="sm"
                    disabled={liveDisabled}
                    value={thDaemonFilter}
                    onChange={(e) => setThDaemonFilter(e.target.value)}
                  >
                    <NativeSelectOption value="">{t('ji.threads_daemon_all')}</NativeSelectOption>
                    <NativeSelectOption value="1">{t('ji.threads_daemon_true')}</NativeSelectOption>
                    <NativeSelectOption value="0">
                      {t('ji.threads_daemon_false')}
                    </NativeSelectOption>
                  </NativeSelect>
                </Field>
                <Field className="w-36">
                  <FieldLabel>{t('ji.threads_group_filter')}</FieldLabel>
                  <Input
                    size="sm"
                    disabled={liveDisabled}
                    value={thGroupFilter}
                    onChange={(e) => setThGroupFilter(e.target.value)}
                    placeholder={t('ji.threads_group_placeholder')}
                  />
                </Field>
                <Field className="w-28">
                  <FieldLabel>{t('ji.threads_sort')}</FieldLabel>
                  <NativeSelect
                    size="sm"
                    disabled={liveDisabled}
                    value={thSort}
                    onChange={(e) => setThSort(e.target.value)}
                  >
                    <NativeSelectOption value="id">{t('ji.threads_sort_id')}</NativeSelectOption>
                    <NativeSelectOption value="name">
                      {t('ji.threads_sort_name')}
                    </NativeSelectOption>
                    <NativeSelectOption value="cpu_time">
                      {t('ji.threads_sort_cpu')}
                    </NativeSelectOption>
                  </NativeSelect>
                </Field>
                <Button
                  type="button"
                  size="sm"
                  data-testid="ji-threads-run-btn"
                  disabled={liveDisabled}
                  onClick={() => void handleThreadsList(1)}
                >
                  <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('ji.threads_action_list')}</span>
                </Button>
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="ji-threads-deadlock-btn"
                  disabled={liveDisabled}
                  onClick={() => void handleThreadsDeadlock()}
                >
                  <HugeiconsIcon icon={SparklesIcon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('ji.threads_action_deadlock')}</span>
                </Button>
              </div>

              {(threadStateCounts.length > 0 || threadTotalPages > 1) && (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1">
                    {threadStateCounts.map(([st, cnt]) => (
                      <Badge key={st} variant="outline" className="font-mono text-3xs">
                        <span>
                          {st}: {asStr(cnt)}
                        </span>
                      </Badge>
                    ))}
                  </div>
                  {threadTotalPages > 1 && (
                    <div className="flex items-center gap-2 text-2xs font-mono text-muted-foreground">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={liveDisabled || thPage <= 1}
                        onClick={() => void handleThreadsList(thPage - 1)}
                      >
                        {t('ji.threads_page_prev')}
                      </Button>
                      <span>
                        {thPage} / {threadTotalPages}
                      </span>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={liveDisabled || thPage >= threadTotalPages}
                        onClick={() => void handleThreadsList(thPage + 1)}
                      >
                        {t('ji.threads_page_next')}
                      </Button>
                    </div>
                  )}
                </div>
              )}

              <div className="flex min-h-0 flex-1 gap-3 overflow-hidden">
                <ScrollArea
                  orientation="both"
                  className="min-h-0 min-w-0 flex-1 rounded-lg border border-border bg-card"
                  viewportRef={threadVirtual.viewportCallbackRef}
                  viewportClassName="pe-4 pb-4"
                >
                  <Table containerClassName="overflow-visible" className="min-w-[680px]">
                    <TableHeader>
                      <TableRow>
                        <TableHead className="w-16">{t('ji.threads_col_id')}</TableHead>
                        <TableHead>{t('ji.threads_col_name')}</TableHead>
                        <TableHead className="w-32">{t('ji.threads_col_state')}</TableHead>
                        <TableHead className="w-28">{t('ji.threads_col_group')}</TableHead>
                        <TableHead className="w-24">{t('ji.threads_col_flags')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody ref={threadVirtual.tbodyRef}>
                      {threadVirtual.virtualLayout.topSpacerHeight > 0 && (
                        <TableRow aria-hidden="true">
                          <TableCell
                            colSpan={5}
                            style={{
                              height: threadVirtual.virtualLayout.topSpacerHeight,
                              padding: 0,
                            }}
                          />
                        </TableRow>
                      )}
                      {threadItems
                        .slice(
                          threadVirtual.virtualLayout.startIndex,
                          threadVirtual.virtualLayout.endIndex
                        )
                        .map((th) => (
                          <TableRow
                            key={th.id}
                            data-testid="ji-thread-row"
                            className={cn(
                              'cursor-pointer',
                              selectedThreadId === th.id && 'bg-muted/70'
                            )}
                            onClick={() => void handleThreadStack(th)}
                          >
                            <TableCell className="font-mono text-xs">{th.id}</TableCell>
                            <TableCell className="font-mono text-xs break-all">{th.name}</TableCell>
                            <TableCell>
                              <Badge variant="outline" className="text-3xs">
                                <span>{th.state}</span>
                              </Badge>
                            </TableCell>
                            <TableCell className="font-mono text-xs">{th.group || '-'}</TableCell>
                            <TableCell>
                              {th.protected && (
                                <Badge variant="secondary" className="text-3xs">
                                  <span>{t('ji.threads_protected')}</span>
                                </Badge>
                              )}
                            </TableCell>
                          </TableRow>
                        ))}
                      {threadVirtual.virtualLayout.bottomSpacerHeight > 0 && (
                        <TableRow aria-hidden="true">
                          <TableCell
                            colSpan={5}
                            style={{
                              height: threadVirtual.virtualLayout.bottomSpacerHeight,
                              padding: 0,
                            }}
                          />
                        </TableRow>
                      )}
                    </TableBody>
                  </Table>
                </ScrollArea>

                <div
                  className="flex w-96 shrink-0 flex-col gap-3 rounded-lg border border-border bg-card p-4 overflow-hidden"
                  data-testid="ji-thread-detail"
                >
                  {deadlockData ? (
                    <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                      <div className="flex flex-col gap-2">
                        <div className="text-xs font-semibold text-foreground">
                          {t('ji.threads_action_deadlock')}
                        </div>
                        {Number(
                          asRecord(deadlockData).deadlocked_count ??
                            deadlockData.deadlocked_ids?.length ??
                            0
                        ) === 0 ? (
                          <p className="text-xs text-muted-foreground">
                            {t('ji.threads_deadlocks_none')}
                          </p>
                        ) : (
                          <pre className="font-mono text-2xs whitespace-pre-wrap break-all text-foreground">
                            {JSON.stringify(deadlockData, null, 2)}
                          </pre>
                        )}
                      </div>
                    </ScrollArea>
                  ) : selectedThread ? (
                    <>
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <div className="font-mono text-xs font-semibold break-all text-foreground">
                            #{selectedThread.id} {selectedThread.name}
                          </div>
                          <div className="font-mono text-2xs text-muted-foreground">
                            {selectedThread.state} · {selectedThread.tccl_loader_id || '-'}
                          </div>
                        </div>
                        <Button
                          type="button"
                          size="xs"
                          variant="destructive"
                          data-testid="ji-thread-interrupt-btn"
                          disabled={liveDisabled || Boolean(selectedThread.protected)}
                          title={selectedThread.protected_reason || undefined}
                          onClick={() => setInterruptTarget(selectedThread)}
                        >
                          <span>{t('ji.threads_interrupt')}</span>
                        </Button>
                      </div>
                      {selectedThread.protected && selectedThread.protected_reason && (
                        <p className="text-2xs text-muted-foreground">
                          {selectedThread.protected_reason}
                        </p>
                      )}
                      {(() => {
                        const stackObj = asRecord(threadStackData?.thread ?? threadStackData);
                        const lockName =
                          typeof stackObj.lock_name === 'string' ? stackObj.lock_name : '';
                        const ownerId =
                          typeof stackObj.lock_owner_id === 'number' ? stackObj.lock_owner_id : -1;
                        return (
                          <>
                            {lockName && (
                              <p className="font-mono text-2xs text-muted-foreground break-all">
                                {t('ji.threads_lock_owner', { lock: lockName, owner: ownerId })}
                              </p>
                            )}
                            <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                              <div className="flex flex-col gap-1 font-mono text-2xs">
                                {asArray(stackObj.frames).map((f, idx) => {
                                  const fr = asRecord(f);
                                  return (
                                    <div key={idx} className="break-all text-foreground">
                                      {asStr(fr.class_name)}.{asStr(fr.method_name)}(
                                      {asStr(fr.file_name, 'Unknown')}:{asStr(fr.line_number, '-1')}
                                      )
                                    </div>
                                  );
                                })}
                              </div>
                            </ScrollArea>
                          </>
                        );
                      })()}
                    </>
                  ) : (
                    <p className="text-xs text-muted-foreground">{t('ji.threads_stack_empty')}</p>
                  )}
                </div>
              </div>
            </div>
          )}

          {/* OBJECTS PANEL */}
          {panel === 'objects' && (
            <div
              className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
              data-testid="ji-panel-objects"
            >
              <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3">
                <div className="flex flex-wrap items-end gap-2">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="ji-objects-roots-btn"
                    disabled={liveDisabled}
                    onClick={() => void handleObjectsRoots()}
                  >
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                    <span>{t('ji.objects_roots_btn')}</span>
                  </Button>
                  <Field className="w-40">
                    <FieldLabel>{t('ji.objects_root_kind')}</FieldLabel>
                    <NativeSelect
                      size="sm"
                      disabled={liveDisabled}
                      value={objRootKind}
                      onChange={(e) => setObjRootKind(e.target.value)}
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
                  <Field className="w-44">
                    <FieldLabel>{t('ji.objects_loader_id')}</FieldLabel>
                    <Input
                      size="sm"
                      disabled={liveDisabled}
                      data-testid="ji-objects-loader-input"
                      value={objLoaderId}
                      onChange={(e) => setObjLoaderId(e.target.value)}
                      placeholder="loader_id"
                    />
                  </Field>
                  <Field className="w-28">
                    <FieldLabel>{t('ji.objects_context_path')}</FieldLabel>
                    <Input
                      size="sm"
                      disabled={liveDisabled}
                      value={objContextPath}
                      onChange={(e) => setObjContextPath(e.target.value)}
                      placeholder="/"
                    />
                  </Field>
                  <Field className="w-24">
                    <FieldLabel>{t('ji.objects_thread_id')}</FieldLabel>
                    <Input
                      size="sm"
                      disabled={liveDisabled}
                      value={objThreadId}
                      onChange={(e) => setObjThreadId(e.target.value)}
                      placeholder="1"
                    />
                  </Field>
                  <Field className="w-40">
                    <FieldLabel>{t('ji.objects_class_filter')}</FieldLabel>
                    <Input
                      size="sm"
                      disabled={liveDisabled}
                      value={objClassFilter}
                      onChange={(e) => setObjClassFilter(e.target.value)}
                      placeholder={t('ji.objects_class_placeholder')}
                    />
                  </Field>
                  <Field className="w-28">
                    <FieldLabel>{t('ji.objects_match')}</FieldLabel>
                    <NativeSelect
                      size="sm"
                      disabled={liveDisabled}
                      value={objMatch}
                      onChange={(e) => setObjMatch(e.target.value)}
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
                  <Field className="w-32">
                    <FieldLabel>{t('ji.objects_field_filter')}</FieldLabel>
                    <Input
                      size="sm"
                      disabled={liveDisabled}
                      value={objFieldFilter}
                      onChange={(e) => setObjFieldFilter(e.target.value)}
                      placeholder={t('ji.objects_field_placeholder')}
                    />
                  </Field>
                  <Field className="w-32">
                    <FieldLabel>{t('ji.objects_value_filter')}</FieldLabel>
                    <Input
                      size="sm"
                      disabled={liveDisabled}
                      value={objValueFilter}
                      onChange={(e) => setObjValueFilter(e.target.value)}
                      placeholder={t('ji.objects_value_placeholder')}
                    />
                  </Field>
                  <Field className="w-28">
                    <FieldLabel>{t('ji.objects_value_match')}</FieldLabel>
                    <NativeSelect
                      size="sm"
                      disabled={liveDisabled}
                      value={objValueMatch}
                      onChange={(e) => setObjValueMatch(e.target.value)}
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
                  <Field className="w-20">
                    <FieldLabel>{t('ji.objects_max_depth')}</FieldLabel>
                    <Input
                      size="sm"
                      disabled={liveDisabled}
                      value={objMaxDepth}
                      onChange={(e) => setObjMaxDepth(e.target.value)}
                    />
                  </Field>
                  <Field className="w-20">
                    <FieldLabel>{t('ji.objects_max_results')}</FieldLabel>
                    <Input
                      size="sm"
                      disabled={liveDisabled}
                      value={objMaxResults}
                      onChange={(e) => setObjMaxResults(e.target.value)}
                    />
                  </Field>
                  <div className="flex items-center gap-2 pb-1">
                    <Switch
                      disabled={liveDisabled}
                      checked={objIncludeSubtypes}
                      onCheckedChange={setObjIncludeSubtypes}
                    />
                    <span className="text-2xs text-muted-foreground">
                      {t('ji.objects_include_subtypes')}
                    </span>
                  </div>
                  <div className="flex items-center gap-2 pb-1">
                    <Switch
                      disabled={liveDisabled}
                      checked={objIncludeMeta}
                      onCheckedChange={setObjIncludeMeta}
                    />
                    <span className="text-2xs text-muted-foreground">
                      {t('ji.objects_include_meta')}
                    </span>
                  </div>
                  <Button
                    type="button"
                    size="sm"
                    data-testid="ji-objects-search-btn"
                    disabled={liveDisabled}
                    onClick={() => void handleObjectsSearch()}
                  >
                    <HugeiconsIcon icon={Search01Icon} strokeWidth={2} data-icon="inline-start" />
                    <span>{t('ji.objects_search_btn')}</span>
                  </Button>
                </div>

                {objRoots.length > 0 && (
                  <div className="flex flex-wrap items-center gap-1 border-t border-border/60 pt-2">
                    <span className="text-3xs font-semibold text-muted-foreground pe-1">
                      {t('ji.objects_discovered_roots')}:
                    </span>
                    {objRoots.slice(0, 12).map((rt, idx) => (
                      <Button
                        key={`${rt.kind}:${idx}`}
                        type="button"
                        size="xs"
                        variant="outline"
                        disabled={liveDisabled}
                        onClick={() => {
                          setObjRootKind(rt.kind);
                          if (rt.context_path) setObjContextPath(rt.context_path);
                          if (rt.thread_id) setObjThreadId(String(rt.thread_id));
                          if (rt.loader_id) setObjLoaderId(rt.loader_id);
                        }}
                      >
                        <span className="font-mono text-3xs">
                          {rt.kind}: {rt.label || rt.context_path || rt.thread_id || rt.loader_id}
                        </span>
                      </Button>
                    ))}
                  </div>
                )}
              </div>

              <div className="flex min-h-0 flex-1 gap-3 overflow-hidden">
                <ScrollArea
                  className="min-h-0 min-w-0 flex-1 rounded-lg border border-border bg-card"
                  viewportClassName="p-4"
                >
                  <div className="flex flex-col gap-2">
                    <div className="text-xs font-semibold text-foreground">
                      {t('ji.objects_hits')} ({objHits.length})
                    </div>
                    {objHits.length === 0 ? (
                      <p className="text-xs text-muted-foreground">{t('ji.common_empty')}</p>
                    ) : (
                      objHits.map((hit, idx) => (
                        <button
                          key={idx}
                          type="button"
                          onClick={() => void handleObjectsInspect(hit.path ?? [])}
                          className="flex flex-col gap-1 rounded-md border border-border p-2 text-left hover:bg-muted/60"
                        >
                          <div className="font-mono text-xs font-semibold text-foreground break-all">
                            {hit.class_name || 'Object'}
                          </div>
                          <div className="font-mono text-2xs text-muted-foreground break-all">
                            {hit.path_display || formatObjectPathSegments(hit.path ?? [])}
                          </div>
                          {(() => {
                            const hitRec = asRecord(hit);
                            const previewText = asStr(
                              hitRec.value || hitRec.reference_preview || hit.preview
                            );
                            return previewText ? (
                              <div className="font-mono text-2xs text-foreground break-all">
                                {previewText}
                              </div>
                            ) : null;
                          })()}
                        </button>
                      ))
                    )}
                  </div>
                </ScrollArea>

                <div
                  className="flex w-96 shrink-0 flex-col gap-3 rounded-lg border border-border bg-card p-4 overflow-hidden"
                  data-testid="ji-object-inspect-pane"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-semibold text-foreground">
                      {t('ji.objects_inspect')}
                    </span>
                    {objInspectData?.inaccessible && (
                      <Badge variant="secondary" className="text-3xs">
                        <span>{t('ji.objects_inaccessible')}</span>
                      </Badge>
                    )}
                  </div>
                  <div className="flex flex-wrap items-center gap-1 font-mono text-2xs text-muted-foreground">
                    <button
                      type="button"
                      disabled={liveDisabled || objInspectPath.length === 0}
                      className="underline-offset-2 hover:underline disabled:no-underline"
                      onClick={() => void handleObjectsInspect([])}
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
                          onClick={() => void handleObjectsInspect(objInspectPath.slice(0, i + 1))}
                        >
                          {formatObjectPathSegments([seg]).replace(/^\$root\.?/, '')}
                        </button>
                      </React.Fragment>
                    ))}
                  </div>
                  {objInspectData ? (
                    <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                      <div className="flex flex-col gap-2">
                        <div className="font-mono text-xs font-semibold text-foreground break-all">
                          {objInspectData.class_name || '-'}
                        </div>
                        {objInspectData.value !== undefined && (
                          <div className="rounded-md bg-muted/40 p-2 font-mono text-2xs break-all text-foreground">
                            {objInspectData.value}
                          </div>
                        )}
                        <div className="flex flex-col gap-1">
                          {[
                            ...(objInspectData.elements ?? []),
                            ...(objInspectData.fields ?? []),
                          ].map((f, idx) => {
                            const fRec = asRecord(f);
                            const memberLabel = f.name || asStr(fRec.label, `#${idx}`);
                            const displayVal = asStr(f.value || fRec.reference_preview, '-');
                            const canExpand =
                              Boolean(f.segment) &&
                              (Boolean(f.expandable) ||
                                (!f.inaccessible && fRec.is_scalar === false));
                            return (
                              <div
                                key={`${memberLabel}:${idx}`}
                                className="flex flex-col gap-1 border-b border-border/60 py-1 text-2xs"
                              >
                                <div className="flex items-center justify-between gap-2">
                                  <span className="font-mono font-medium text-foreground">
                                    {memberLabel}
                                  </span>
                                  {f.inaccessible ? (
                                    <Badge variant="secondary" className="text-3xs">
                                      <span>{t('ji.objects_inaccessible')}</span>
                                    </Badge>
                                  ) : (
                                    <span className="font-mono text-3xs text-muted-foreground">
                                      {f.type || asStr(fRec.value_class)}
                                    </span>
                                  )}
                                </div>
                                <div className="font-mono text-foreground break-all">
                                  {displayVal}
                                </div>
                                {canExpand && f.segment && !offlineCachedMode && (
                                  <Button
                                    type="button"
                                    size="xs"
                                    variant="ghost"
                                    className="self-start"
                                    onClick={() =>
                                      void handleObjectsInspect([...objInspectPath, f.segment!])
                                    }
                                  >
                                    <HugeiconsIcon icon={ArrowRight01Icon} strokeWidth={2} />
                                    <span>{t('ji.common_detail')}</span>
                                  </Button>
                                )}
                              </div>
                            );
                          })}
                        </div>
                      </div>
                    </ScrollArea>
                  ) : (
                    <p className="text-xs text-muted-foreground">{t('ji.objects_inspect_empty')}</p>
                  )}
                </div>
              </div>
            </div>
          )}

          {/* CLASSES PANEL */}
          {panel === 'classes' && (
            <div
              className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
              data-testid="ji-panel-classes"
            >
              <div className="flex flex-wrap items-end gap-2 rounded-lg border border-border bg-card p-3">
                <Field className="w-60">
                  <FieldLabel>{t('ji.classes_pattern')}</FieldLabel>
                  <Input
                    size="sm"
                    disabled={liveDisabled}
                    value={clsPattern}
                    onChange={(e) => setClsPattern(e.target.value)}
                    placeholder={t('ji.classes_pattern_placeholder')}
                  />
                </Field>
                <Field className="w-32">
                  <FieldLabel>{t('ji.classes_match')}</FieldLabel>
                  <NativeSelect
                    size="sm"
                    disabled={liveDisabled}
                    value={clsMatch}
                    onChange={(e) => setClsMatch(e.target.value)}
                  >
                    <NativeSelectOption value="contains">
                      {t('ji.classes_match_contains')}
                    </NativeSelectOption>
                    <NativeSelectOption value="exact">
                      {t('ji.classes_match_exact')}
                    </NativeSelectOption>
                    <NativeSelectOption value="prefix">
                      {t('ji.classes_match_prefix')}
                    </NativeSelectOption>
                    <NativeSelectOption value="glob">
                      {t('ji.classes_match_glob')}
                    </NativeSelectOption>
                  </NativeSelect>
                </Field>
                <Field className="w-32">
                  <FieldLabel>{t('ji.classes_source')}</FieldLabel>
                  <NativeSelect
                    size="sm"
                    disabled={liveDisabled}
                    value={clsSource}
                    onChange={(e) => setClsSource(e.target.value)}
                  >
                    <NativeSelectOption value="all">
                      {t('ji.classes_source_all')}
                    </NativeSelectOption>
                    <NativeSelectOption value="loaded">
                      {t('ji.classes_source_loaded')}
                    </NativeSelectOption>
                    <NativeSelectOption value="observed">
                      {t('ji.classes_source_observed')}
                    </NativeSelectOption>
                    <NativeSelectOption value="classpath">
                      {t('ji.classes_source_classpath')}
                    </NativeSelectOption>
                  </NativeSelect>
                </Field>
                <Field className="w-48">
                  <FieldLabel>{t('ji.classes_loader_id')}</FieldLabel>
                  <Input
                    size="sm"
                    disabled={liveDisabled}
                    data-testid="ji-classes-loader-input"
                    value={clsLoaderId}
                    onChange={(e) => setClsLoaderId(e.target.value)}
                    placeholder="loader_id"
                  />
                </Field>
                <Button
                  type="button"
                  size="sm"
                  data-testid="ji-classes-search-btn"
                  disabled={liveDisabled || clsPattern.trim().length === 0}
                  onClick={() => void handleClassesSearch()}
                >
                  <HugeiconsIcon icon={Search01Icon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('ji.search_btn')}</span>
                </Button>
              </div>

              <div className="flex min-h-0 flex-1 gap-3 overflow-hidden">
                <ScrollArea
                  orientation="both"
                  className="min-h-0 min-w-0 flex-1 rounded-lg border border-border bg-card"
                  viewportRef={classVirtual.viewportCallbackRef}
                  viewportClassName="pe-4 pb-4"
                >
                  <Table containerClassName="overflow-visible" className="min-w-[680px]">
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('ji.classes_col_name')}</TableHead>
                        <TableHead className="w-28">{t('ji.classes_col_source')}</TableHead>
                        <TableHead className="w-48">{t('ji.classes_col_loader')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody ref={classVirtual.tbodyRef}>
                      {classVirtual.virtualLayout.topSpacerHeight > 0 && (
                        <TableRow aria-hidden="true">
                          <TableCell
                            colSpan={3}
                            style={{
                              height: classVirtual.virtualLayout.topSpacerHeight,
                              padding: 0,
                            }}
                          />
                        </TableRow>
                      )}
                      {clsItems
                        .slice(
                          classVirtual.virtualLayout.startIndex,
                          classVirtual.virtualLayout.endIndex
                        )
                        .map((item, idx) => (
                          <TableRow
                            key={`${item.class_name}:${item.loader_id ?? ''}:${idx}`}
                            className={cn(
                              'cursor-pointer',
                              selectedClass?.class_name === item.class_name &&
                                selectedClass?.loader_id === item.loader_id &&
                                'bg-muted/70'
                            )}
                            onClick={() => void handleSelectClass(item)}
                          >
                            <TableCell className="font-mono text-xs break-all">
                              {item.class_name}
                            </TableCell>
                            <TableCell className="font-mono text-xs">
                              {asStr(asRecord(item).index_source || item.source, '-')}
                            </TableCell>
                            <TableCell className="font-mono text-xs break-all">
                              {item.loader_id || '-'}
                            </TableCell>
                          </TableRow>
                        ))}
                      {classVirtual.virtualLayout.bottomSpacerHeight > 0 && (
                        <TableRow aria-hidden="true">
                          <TableCell
                            colSpan={3}
                            style={{
                              height: classVirtual.virtualLayout.bottomSpacerHeight,
                              padding: 0,
                            }}
                          />
                        </TableRow>
                      )}
                    </TableBody>
                  </Table>
                </ScrollArea>

                <div
                  className="flex w-96 shrink-0 flex-col gap-3 rounded-lg border border-border bg-card p-4 overflow-hidden"
                  data-testid="ji-class-detail"
                >
                  {selectedClass ? (
                    <>
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0 font-mono text-xs font-semibold break-all text-foreground">
                          {selectedClass.class_name}
                        </div>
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
                          onClick={() => void handleDownloadClass()}
                        >
                          <HugeiconsIcon
                            icon={Download01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          <span>
                            {downloadingClass
                              ? t('ji.classes_downloading')
                              : t('ji.classes_download')}
                          </span>
                        </Button>
                      </div>
                      <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                        {clsInfo ? (
                          <div className="flex flex-col gap-2 text-2xs">
                            <div>
                              <span className="text-muted-foreground">
                                {t('ji.classes_super')}:{' '}
                              </span>
                              <span className="font-mono break-all text-foreground">
                                {asStr(asRecord(clsInfo).superclass || clsInfo.super_class, '-')}
                              </span>
                            </div>
                            <div>
                              <span className="text-muted-foreground">
                                {t('ji.classes_codesource')}:{' '}
                              </span>
                              <span className="font-mono break-all text-foreground">
                                {clsInfo.code_source || '-'}
                              </span>
                            </div>
                            <div className="font-semibold text-foreground pt-1">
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
                            <div className="font-semibold text-foreground pt-1">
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
                          <p className="text-xs text-muted-foreground">
                            {t('ji.classes_detail_empty')}
                          </p>
                        )}
                      </ScrollArea>
                    </>
                  ) : (
                    <p className="text-xs text-muted-foreground">{t('ji.classes_detail_empty')}</p>
                  )}
                </div>
              </div>
            </div>
          )}

          {/* HEAP PANEL */}
          {panel === 'heap' && (
            <ScrollArea
              className="min-h-0 flex-1"
              viewportClassName="pe-4"
              data-testid="ji-panel-heap"
            >
              <div className="flex flex-col gap-4">
                <div className="flex items-center justify-between gap-2 rounded-lg border border-border bg-card p-4">
                  <div className="text-xs font-semibold text-foreground">
                    {t('ji.heap_info_btn')}
                  </div>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="ji-heap-info-btn"
                    disabled={liveDisabled}
                    onClick={() => void handleHeapInfo()}
                  >
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                    <span>{t('ji.heap_info_btn')}</span>
                  </Button>
                </div>

                <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
                  <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4">
                    <div className="text-xs font-semibold text-foreground">
                      {t('ji.heap_hist_btn')}
                    </div>
                    <PluginSchemaForm
                      pluginId="java.memory_dump.histogram"
                      schema={MEMDUMP_SCHEMA}
                      lockedAction="histogram"
                      hideActionField
                      disabled={liveDisabled}
                      executing={runningPluginId === 'java.memory_dump'}
                      submitLabel={t('ji.heap_hist_btn')}
                      submitTestId="ji-heap-hist-btn"
                      submitVariant="outline"
                      onExecute={({ args }) => setHeapConfirmPayload({ action: 'histogram', args })}
                    />
                  </div>
                  <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4">
                    <div className="text-xs font-semibold text-foreground">
                      {t('ji.heap_dump_btn')}
                    </div>
                    <PluginSchemaForm
                      pluginId="java.memory_dump.dump"
                      schema={MEMDUMP_SCHEMA}
                      lockedAction="dump"
                      hideActionField
                      disabled={liveDisabled}
                      executing={runningPluginId === 'java.memory_dump'}
                      submitLabel={t('ji.heap_dump_btn')}
                      submitTestId="ji-heap-dump-btn"
                      submitVariant="destructive"
                      onExecute={({ args }) => setHeapConfirmPayload({ action: 'dump', args })}
                    />
                  </div>
                </div>

                {heapInfo && (
                  <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4">
                    <div className="grid grid-cols-2 gap-3 md:grid-cols-4 text-xs">
                      <div>
                        <div className="text-muted-foreground">{t('ji.heap_used')}</div>
                        <div className="font-mono font-semibold text-foreground">
                          {formatNumBytes(heapInfo.heap_used)}
                        </div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">{t('ji.heap_committed')}</div>
                        <div className="font-mono font-semibold text-foreground">
                          {formatNumBytes(heapInfo.heap_committed)}
                        </div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">{t('ji.heap_max')}</div>
                        <div className="font-mono font-semibold text-foreground">
                          {formatNumBytes(heapInfo.heap_max)}
                        </div>
                      </div>
                      <div>
                        <div className="text-muted-foreground">{t('ji.heap_non_heap')}</div>
                        <div className="font-mono font-semibold text-foreground">
                          {formatNumBytes(heapInfo.non_heap_used)}
                        </div>
                      </div>
                    </div>

                    {asArray(heapInfo.pools).length > 0 && (
                      <div className="flex flex-col gap-2 border-t border-border/60 pt-3">
                        <div className="text-xs font-semibold text-foreground">
                          {t('ji.heap_pools')}
                        </div>
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>{t('ji.threads_col_name')}</TableHead>
                              <TableHead className="w-28">{t('ji.objects_col_type')}</TableHead>
                              <TableHead className="w-28 text-right">{t('ji.heap_used')}</TableHead>
                              <TableHead className="w-28 text-right">
                                {t('ji.heap_committed')}
                              </TableHead>
                              <TableHead className="w-28 text-right">{t('ji.heap_max')}</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {asArray<Record<string, unknown>>(heapInfo.pools).map((p, idx) => (
                              <TableRow key={idx}>
                                <TableCell className="font-mono text-xs">
                                  {asStr(p.name, '-')}
                                </TableCell>
                                <TableCell className="font-mono text-2xs">
                                  {asStr(p.type, '-')}
                                </TableCell>
                                <TableCell className="font-mono text-xs text-right">
                                  {formatNumBytes(p.used)}
                                </TableCell>
                                <TableCell className="font-mono text-xs text-right">
                                  {formatNumBytes(p.committed)}
                                </TableCell>
                                <TableCell className="font-mono text-xs text-right">
                                  {formatNumBytes(p.max)}
                                </TableCell>
                              </TableRow>
                            ))}
                          </TableBody>
                        </Table>
                      </div>
                    )}

                    {asArray(heapInfo.gc).length > 0 && (
                      <div className="flex flex-col gap-2 border-t border-border/60 pt-3">
                        <div className="text-xs font-semibold text-foreground">
                          {t('ji.heap_gc')}
                        </div>
                        <div className="flex flex-wrap gap-2">
                          {asArray<Record<string, unknown>>(heapInfo.gc).map((g, idx) => (
                            <Badge key={idx} variant="outline" className="font-mono text-2xs">
                              <span>
                                {`${asStr(g.name, '-')} · ${asStr(g.count, '0')}x (${asStr(g.time_ms, '0')} ms)`}
                              </span>
                            </Badge>
                          ))}
                        </div>
                      </div>
                    )}
                  </div>
                )}

                {heapDump && (
                  <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4 text-xs">
                    <div className="font-mono break-all text-foreground">
                      {heapDump.path || '-'}
                    </div>
                    <div className="text-muted-foreground">
                      {t('ji.heap_file_size')}:{' '}
                      <span className="font-mono text-foreground">
                        {formatNumBytes(heapDump.file_size)}
                      </span>
                    </div>
                    {heapDump.sha256 && (
                      <div className="font-mono text-2xs break-all text-muted-foreground">
                        SHA-256: {heapDump.sha256}
                      </div>
                    )}
                    {heapDump.path && onNavigateToFiles && (
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        className="self-start"
                        data-testid="ji-heap-open-files-btn"
                        onClick={() => onNavigateToFiles(extractParentDirectory(heapDump.path!))}
                      >
                        <HugeiconsIcon
                          icon={Folder01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        <span>{t('ji.heap_open_files')}</span>
                      </Button>
                    )}
                  </div>
                )}

                {heapHist && (
                  <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4">
                    <div className="text-xs font-semibold text-foreground">
                      {t('ji.heap_hist_btn')}
                    </div>
                    <Table>
                      <TableHeader>
                        <TableRow>
                          <TableHead>{t('ji.heap_col_class')}</TableHead>
                          <TableHead className="w-28 text-right">
                            {t('ji.heap_col_instances')}
                          </TableHead>
                          <TableHead className="w-32 text-right">
                            {t('ji.heap_col_bytes')}
                          </TableHead>
                        </TableRow>
                      </TableHeader>
                      <TableBody>
                        {asArray(
                          asRecord(heapHist).classes ?? asRecord(heapHist).entries ?? heapHist.rows
                        ).map((r, idx) => {
                          const row = asRecord(r);
                          return (
                            <TableRow key={idx}>
                              <TableCell className="font-mono text-xs break-all">
                                {asStr(row.display_name || row.class_name)}
                              </TableCell>
                              <TableCell className="font-mono text-xs text-right">
                                {asStr(row.instances, '0')}
                              </TableCell>
                              <TableCell className="font-mono text-xs text-right">
                                {formatNumBytes(row.bytes)}
                              </TableCell>
                            </TableRow>
                          );
                        })}
                      </TableBody>
                    </Table>
                  </div>
                )}
              </div>
            </ScrollArea>
          )}

          {/* CLASSLOADERS PANEL */}
          {panel === 'classloaders' && (
            <div
              className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden"
              data-testid="ji-panel-classloaders"
            >
              <div className="flex flex-wrap items-end gap-2 rounded-lg border border-border bg-card p-3">
                <Field className="w-64">
                  <FieldLabel>{t('ji.cl_focus')}</FieldLabel>
                  <Input
                    size="sm"
                    disabled={liveDisabled}
                    value={clFocusId}
                    onChange={(e) => setClFocusId(e.target.value)}
                    placeholder={t('ji.cl_focus_placeholder')}
                  />
                </Field>
                <Button
                  type="button"
                  size="sm"
                  data-testid="ji-classloaders-run-btn"
                  disabled={liveDisabled}
                  onClick={() => void handleClassloadersTree()}
                >
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('ji.cl_refresh')}</span>
                </Button>
              </div>

              <div className="flex min-h-0 flex-1 gap-3 overflow-hidden">
                <ScrollArea
                  orientation="both"
                  className="min-h-0 min-w-0 flex-1 rounded-lg border border-border bg-card"
                  viewportRef={loaderVirtual.viewportCallbackRef}
                  viewportClassName="pe-4 pb-4"
                >
                  <Table containerClassName="overflow-visible" className="min-w-[540px]">
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('ji.classes_col_loader')}</TableHead>
                        <TableHead className="w-48">ID</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody ref={loaderVirtual.tbodyRef}>
                      {loaderVirtual.virtualLayout.topSpacerHeight > 0 && (
                        <TableRow aria-hidden="true">
                          <TableCell
                            colSpan={2}
                            style={{
                              height: loaderVirtual.virtualLayout.topSpacerHeight,
                              padding: 0,
                            }}
                          />
                        </TableRow>
                      )}
                      {flattenedLoaders
                        .slice(
                          loaderVirtual.virtualLayout.startIndex,
                          loaderVirtual.virtualLayout.endIndex
                        )
                        .map((row) => (
                          <TableRow
                            key={row.node.loader_id}
                            data-testid="ji-cl-row"
                            className={cn(
                              'cursor-pointer',
                              selectedLoader?.loader_id === row.node.loader_id && 'bg-muted/70'
                            )}
                            onClick={() => setSelectedLoader(row.node)}
                          >
                            <TableCell className="font-mono text-xs">
                              <div
                                className="flex items-center gap-1"
                                style={{ paddingLeft: `${row.depth * 16}px` }}
                              >
                                {row.hasChildren ? (
                                  <button
                                    type="button"
                                    className="p-1 text-muted-foreground hover:text-foreground"
                                    onClick={(e) => {
                                      e.stopPropagation();
                                      setClExpandedIds((prev) => {
                                        const next = new Set(prev);
                                        if (next.has(row.node.loader_id))
                                          next.delete(row.node.loader_id);
                                        else next.add(row.node.loader_id);
                                        return next;
                                      });
                                    }}
                                  >
                                    <HugeiconsIcon
                                      icon={row.expanded ? ArrowDown01Icon : ArrowRight01Icon}
                                      strokeWidth={2}
                                      className="size-3"
                                    />
                                  </button>
                                ) : (
                                  <span className="inline-block w-4" />
                                )}
                                <span className="break-all">{row.node.class_name}</span>
                              </div>
                            </TableCell>
                            <TableCell className="font-mono text-xs break-all">
                              {row.node.loader_id}
                            </TableCell>
                          </TableRow>
                        ))}
                      {loaderVirtual.virtualLayout.bottomSpacerHeight > 0 && (
                        <TableRow aria-hidden="true">
                          <TableCell
                            colSpan={2}
                            style={{
                              height: loaderVirtual.virtualLayout.bottomSpacerHeight,
                              padding: 0,
                            }}
                          />
                        </TableRow>
                      )}
                    </TableBody>
                  </Table>
                </ScrollArea>

                <div
                  className="flex w-96 shrink-0 flex-col gap-3 rounded-lg border border-border bg-card p-4 overflow-hidden"
                  data-testid="ji-cl-detail"
                >
                  {selectedLoader ? (
                    <>
                      <div className="font-mono text-xs font-semibold break-all text-foreground">
                        {selectedLoader.class_name}
                      </div>
                      <div className="font-mono text-2xs text-muted-foreground break-all">
                        {selectedLoader.loader_id}
                      </div>
                      <div className="flex flex-wrap gap-2">
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="ji-cl-handoff-classes"
                          onClick={() => {
                            setClsLoaderId(selectedLoader.loader_id);
                            selectPanel('classes');
                          }}
                        >
                          <span>{t('ji.cl_handoff_classes')}</span>
                        </Button>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="ji-cl-handoff-objects"
                          onClick={() => {
                            setObjLoaderId(selectedLoader.loader_id);
                            selectPanel('objects');
                          }}
                        >
                          <span>{t('ji.cl_handoff_objects')}</span>
                        </Button>
                      </div>
                      <ScrollArea className="min-h-0 flex-1" viewportClassName="pe-4">
                        <div className="flex flex-col gap-2 text-2xs">
                          <div className="font-semibold text-foreground">
                            {t('ji.cl_urls')} ({selectedLoader.urls?.length ?? 0})
                          </div>
                          {(selectedLoader.urls ?? []).map((u, i) => (
                            <div key={i} className="font-mono break-all text-foreground">
                              {u}
                            </div>
                          ))}
                          <div className="font-semibold text-foreground pt-1">
                            {t('ji.cl_thread_refs')} (
                            {Array.isArray(selectedLoader.thread_refs)
                              ? selectedLoader.thread_refs.length
                              : asArray(asRecord(selectedLoader.thread_refs).threads).length}
                            )
                          </div>
                          {(Array.isArray(selectedLoader.thread_refs)
                            ? selectedLoader.thread_refs
                            : asArray<Record<string, unknown>>(
                                asRecord(selectedLoader.thread_refs).threads
                              )
                          ).map((tr, i) => (
                            <div key={i} className="font-mono break-all text-foreground">
                              #{asStr(tr.id, '?')} {asStr(tr.name)}
                            </div>
                          ))}
                          <div className="font-semibold text-foreground pt-1">
                            {t('ji.cl_context_refs')} ({selectedLoader.context_refs?.length ?? 0})
                          </div>
                          {(selectedLoader.context_refs ?? []).map((cr, i) => (
                            <div key={i} className="font-mono break-all text-foreground">
                              {formatContextRef(cr)}
                            </div>
                          ))}
                        </div>
                      </ScrollArea>
                    </>
                  ) : (
                    <p className="text-xs text-muted-foreground">{t('ji.cl_detail_empty')}</p>
                  )}
                </div>
              </div>
            </div>
          )}

          {/* Bottom status & log panel */}
          {runningPluginId && (
            <PluginLiveRunStatus pluginId={runningPluginId} startedAtMs={runningStartedAt} />
          )}

          {activeEnvelope && (
            <div className="flex flex-col gap-2 border-t border-border pt-2">
              <div className="flex flex-wrap items-center gap-3 font-mono text-2xs text-muted-foreground">
                <Badge
                  variant={activeEnvelope.status === 'ok' ? 'outline' : 'destructive'}
                  className="text-3xs"
                >
                  <span>
                    {activeEnvelope.status === 'ok' ? t('ji.status_ok') : t('ji.status_error')}
                  </span>
                </Badge>
                <span>
                  {activeEnvelope.plugin_id}
                  {activeEnvelope.layer_id && activeEnvelope.layer_id !== activeEnvelope.plugin_id
                    ? ` (${activeEnvelope.layer_id})`
                    : ''}
                  {activeEnvelope.plugin_ver ? ` v${activeEnvelope.plugin_ver}` : ''}
                </span>
                {activeEnvelope.run_id && <span>{`run=${activeEnvelope.run_id}`}</span>}
                <span>
                  {t('ji.status_cache_hit', { val: activeEnvelope.cache_hit ? '1' : '0' })}
                </span>
                <span>{activeEnvelope.duration_ms} ms</span>
                {activeEnvelope.truncated && (
                  <Badge variant="secondary" className="text-3xs">
                    <span>
                      {t('ji.status_truncated')}
                      {activeEnvelope.truncated_reason
                        ? `: ${activeEnvelope.truncated_reason}`
                        : ''}
                    </span>
                  </Badge>
                )}
              </div>
              {activeEnvelope.logs && activeEnvelope.logs.length > 0 && (
                <details className="flex flex-col gap-2">
                  <summary className="cursor-pointer text-2xs text-muted-foreground hover:text-foreground">
                    {t('plugins.runlog_title')} ({activeEnvelope.logs.length})
                  </summary>
                  <PluginRunLogPanel
                    logs={activeEnvelope.logs}
                    status={activeEnvelope.status}
                    runId={activeEnvelope.run_id}
                    startedAt={activeEnvelope.started_at}
                  />
                </details>
              )}
            </div>
          )}
        </div>
      </div>

      {/* Interrupt confirmation dialog */}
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

      {/* Heap confirmation dialog */}
      <AlertDialog
        open={Boolean(heapConfirmPayload)}
        onOpenChange={(open) => {
          if (!open) setHeapConfirmPayload(null);
        }}
      >
        <AlertDialogContent data-testid="ji-heap-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {heapConfirmPayload?.action === 'dump'
                ? t('ji.heap_confirm_dump_title')
                : t('ji.heap_confirm_hist_title')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {heapConfirmPayload?.action === 'dump'
                ? t('ji.heap_confirm_dump_desc')
                : confirmAllObjects
                  ? t('ji.heap_confirm_hist_all')
                  : t('ji.heap_confirm_hist_live')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {heapConfirmPayload && (
            <div className="flex flex-col gap-1 rounded-md border border-border bg-muted/40 p-2 font-mono text-2xs text-muted-foreground break-all">
              {heapConfirmPayload.action === 'dump' ? (
                <>
                  <div>
                    {`path=${heapConfirmPayload.args.path || '(auto)'} · live=${heapConfirmPayload.args.live ?? '1'} · overwrite=${heapConfirmPayload.args.overwrite ?? '1'} · timeout_ms=${heapConfirmPayload.args.timeout_ms ?? '180000'}`}
                  </div>
                  <div>{t('opsec.op_java_inspector_heap_dump_desc')}</div>
                </>
              ) : (
                <>
                  <div>
                    {`top=${heapConfirmPayload.args.top ?? '100'} · all_objects=${heapConfirmPayload.args.all_objects ?? '1'}${
                      heapConfirmPayload.args.class_filter
                        ? ` · class_filter=${heapConfirmPayload.args.class_filter}`
                        : ''
                    }`}
                  </div>
                  <div>{t('opsec.op_java_inspector_heap_histogram_desc')}</div>
                </>
              )}
            </div>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel>{t('ji.common_cancel')}</AlertDialogCancel>
            <AlertDialogAction
              data-testid="ji-heap-confirm-btn"
              onClick={() => void handleConfirmHeapAction()}
            >
              {t('ji.common_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
