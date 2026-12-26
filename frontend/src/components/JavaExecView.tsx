import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  CheckmarkCircle02Icon,
  CodeIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  Layers01Icon,
  PlayIcon,
  PlusSignIcon,
  PuzzleIcon,
  RefreshIcon,
  Settings01Icon,
  Tick02Icon,
  Upload01Icon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorMessage } from '@/api';
import { formatBytes, type SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import {
  JavaExecConfirmDialog,
  type JavaExecConfirmState,
} from '@/components/java-exec/JavaExecConfirmDialog';
import { JavaExecFfmPanel } from '@/components/java-exec/JavaExecFfmPanel';
import { JavaExecInstrumentBar } from '@/components/java-exec/JavaExecInstrumentBar';
import { JavaExecJarPanel, type JarInvokePrefill } from '@/components/java-exec/JavaExecJarPanel';
import { JavaExecJnaPanel } from '@/components/java-exec/JavaExecJnaPanel';
import {
  JavaExecNativePanel,
  type NativePanelPrefill,
} from '@/components/java-exec/JavaExecNativePanel';
import { JavaExecSecretsPanel } from '@/components/java-exec/JavaExecSecretsPanel';
import {
  JavaWorkbenchShell,
  type JavaWorkbenchHistoryItem,
  type JavaWorkbenchNavTab,
} from '@/components/workbench/JavaWorkbenchShell';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Kbd } from '@/components/ui/kbd';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import {
  JAVA_EXEC_RECIPES,
  formatRecipeDefaultParams,
  getRecipeById,
  notifyScriptedPluginsChanged,
} from '@/lib/javaRecipes';
import {
  buildJarCallTemplate,
  buildJavaExecParentSpec,
  bytesToBase64,
  canSendSnippetToBytecode,
  classifyJavaExecSource,
  decodeBase64Header,
  decodeHexHeader,
  deriveJavaTargetEnvFromDiagnostics,
  detectDroppedCodeFileKind,
  formatJavaMajorVersion,
  inspectClassBytesHeader,
  mapHistoryEntryToRefill,
  parseJarIdList,
  parseJavaExecParams,
  resolveJavaExecInitialAction,
  type ClassHeaderInfo,
  type JavaExecInitialActionKind,
  type JavaExecUiParentMode,
  type SnippetHandoffArtifact,
} from '@/lib/javaExecHelpers';
import type {
  JavaBytecodeRunData,
  JavaExecBridgeTarget,
  JavaExecEnvelope,
  JavaExecHistoryEntry,
  JavaExecPanelId,
  JavaExecParentSpec,
  JavaJARHandle,
  JavaSnippetCompileData,
  JavaSnippetRunData,
  PluginArgType,
  Site,
} from '@/types';

type JavaExecWorkbenchParentMode = JavaExecUiParentMode | 'object';
type JavaExecWorkbenchTab = JavaExecPanelId | 'secrets';

interface ScriptPluginParamDraft {
  key: string;
  label: string;
  type: PluginArgType;
  defaultValue: string;
  options: string;
  required: boolean;
}

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  latestSnapData?: SysInfoSnapshotData | null;
  initialPanel?: JavaExecPanelId;
  initialAction?: string;
  bridgeTarget?: JavaExecBridgeTarget | null;
  onPanelChange?: (panel: JavaExecPanelId, action?: string) => void;
  onCacheSummaryChange?: () => void;
  onOpenPluginsTab?: () => void;
}

const DEFAULT_JAVA_SOURCE = `return "user=" + System.getProperty("user.name") + " java=" + System.getProperty("java.version");`;

function parseNonEmptyLines(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

export const JavaExecView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  latestSnapData = null,
  initialPanel = 'code',
  initialAction,
  bridgeTarget,
  onPanelChange,
  onCacheSummaryChange,
  onOpenPluginsTab,
}) => {
  const { t, locale } = useI18n();
  const isMac = useMemo(() => /mac/i.test(navigator.platform || navigator.userAgent), []);
  const runShortcutLabel = isMac ? '⌘↵' : 'Ctrl+↵';

  const [panel, setPanel] = useState<JavaExecWorkbenchTab>(initialPanel);
  const [nativeSubTab, setNativeSubTab] = useState<'jna' | 'ffm' | 'shellcode' | 'pe' | 'bof'>(
    'jna'
  );
  const [errorBanner, setErrorBanner] = useState<string | null>(null);
  const [infoNotice, setInfoNotice] = useState<{
    message: string;
    openJarTab?: boolean;
    openPluginsTab?: boolean;
  } | null>(null);

  // Unified envelope & live run status
  const [activeEnvelope, setActiveEnvelope] = useState<JavaExecEnvelope | null>(null);
  const [runningPluginId, setRunningPluginId] = useState<string | null>(null);
  const [runningStartedAt, setRunningStartedAt] = useState<number>(0);
  const [jarHandles, setJarHandles] = useState<JavaJARHandle[]>([]);
  const [confirmState, setConfirmState] = useState<JavaExecConfirmState | null>(null);
  const [jarBusy, setJarBusy] = useState(false);
  const [jnaBusy, setJnaBusy] = useState(false);
  const [ffmBusy, setFfmBusy] = useState(false);
  const [nativeBusy, setNativeBusy] = useState(false);
  const [mountingJar, setMountingJar] = useState(false);
  const [pendingSubAction, setPendingSubAction] = useState<Exclude<
    JavaExecInitialActionKind,
    'mode_bytecode' | 'tab_jna' | 'open_history'
  > | null>(null);

  // History & Run Logs drawer state
  const [historyOpen, setHistoryOpen] = useState(false);
  const [historyFilter, setHistoryFilter] = useState<string>('all');
  const [historyEntries, setHistoryEntries] = useState<JavaExecHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string | null>(null);

  // Main View 1: Java Exec (merged Source + Bytecode)
  const [codeMode, setCodeMode] = useState<'source' | 'bytecode'>('source');
  const [codeDragActive, setCodeDragActive] = useState(false);
  const [codeSource, setCodeSource] = useState(DEFAULT_JAVA_SOURCE);
  const [codeSourceFileName, setCodeSourceFileName] = useState('');
  const [envOpen, setEnvOpen] = useState(false);

  // Shared execution environment & parameters
  const [parentMode, setParentMode] = useState<JavaExecWorkbenchParentMode>('tccl');
  const [selectedJarIds, setSelectedJarIds] = useState<string[]>([]);
  const [manualJarIds, setManualJarIds] = useState('');
  const [parentLoaderId, setParentLoaderId] = useState('');
  const [objectHandle, setObjectHandle] = useState('');
  const [autoStub, setAutoStub] = useState(true);
  const [targetRelease, setTargetRelease] = useState<string>('auto');
  const [timeoutMS, setTimeoutMS] = useState('10000');
  const [methodName, setMethodName] = useState('');
  const [argsText, setArgsText] = useState('');
  const [paramsText, setParamsText] = useState('');

  // Bytecode sub-mode state
  const [bcEncoding, setBcEncoding] = useState<'b64' | 'hex'>('b64');
  const [bcPayload, setBcPayload] = useState('');
  const [bcFileLabel, setBcFileLabel] = useState('');
  const [bcClassName, setBcClassName] = useState('');
  const [bcHeader, setBcHeader] = useState<ClassHeaderInfo | null>(null);
  const [bcPrefill, setBcPrefill] = useState<{ artifactId: string; className: string } | null>(
    null
  );

  // Execution results
  const [compileResult, setCompileResult] = useState<JavaSnippetCompileData | null>(null);
  const [compiledSourceKey, setCompiledSourceKey] = useState<string>('');
  const [snippetRunResult, setSnippetRunResult] = useState<JavaSnippetRunData | null>(null);
  const [bytecodeRunResult, setBytecodeRunResult] = useState<JavaBytecodeRunData | null>(null);
  const [stagedJarArtifact, setStagedJarArtifact] = useState<SnippetHandoffArtifact | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  // Cross-panel refills
  const [jarInvokePrefill, setJarInvokePrefill] = useState<JarInvokePrefill | null>(null);
  const [nativePrefill, setNativePrefill] = useState<NativePanelPrefill | null>(null);

  // Practical templates & Save as Scripted Plugin modal state
  const [selectedRecipeId, setSelectedRecipeId] = useState('');
  const [saveScriptOpen, setSaveScriptOpen] = useState(false);
  const [scriptName, setScriptName] = useState('');
  const [scriptDesc, setScriptDesc] = useState('');
  const [scriptMethod, setScriptMethod] = useState('');
  const [scriptParams, setScriptParams] = useState<ScriptPluginParamDraft[]>([]);
  const [scriptSaveError, setScriptSaveError] = useState('');

  const codeFileInputRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);
  const lastBridgeNonceRef = useRef<number>(0);
  const historyRefreshTimerRef = useRef<number | null>(null);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (historyRefreshTimerRef.current !== null) {
        window.clearTimeout(historyRefreshTimerRef.current);
        historyRefreshTimerRef.current = null;
      }
    };
  }, [site.id]);

  const selectPanel = useCallback(
    (next: JavaExecWorkbenchTab, action?: string) => {
      setPanel(next);
      if (next !== 'secrets') {
        onPanelChange?.(next, action);
      }
    },
    [onPanelChange]
  );

  useEffect(() => {
    if (initialPanel && initialPanel !== panel) {
      setPanel(initialPanel);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialPanel]);

  useEffect(() => {
    if (offlineCachedMode) return;
    void api.syncLegacyJavaScriptedPlugins().catch(() => {});
  }, [offlineCachedMode]);

  useEffect(() => {
    if (!bridgeTarget || bridgeTarget.nonce === lastBridgeNonceRef.current) return;
    lastBridgeNonceRef.current = bridgeTarget.nonce;
    selectPanel('code');
    setCodeMode('source');
    setErrorBanner(null);
    if (bridgeTarget.kind === 'use_loader') {
      setParentMode('loader');
      setParentLoaderId(bridgeTarget.loaderId);
      setObjectHandle('');
      setInfoNotice({
        message: t('je.handoff_loader_bound', { loaderId: bridgeTarget.loaderId }),
      });
    } else if (bridgeTarget.kind === 'construct_call') {
      setCodeSource(bridgeTarget.source);
      setCodeSourceFileName('');
      setMethodName(bridgeTarget.method ?? '');
      const nextHandle = bridgeTarget.objectHandle?.trim() ?? '';
      setObjectHandle(nextHandle);
      if (bridgeTarget.loaderId) {
        setParentLoaderId(bridgeTarget.loaderId);
      } else if (!nextHandle) {
        setParentLoaderId('');
      }
      if (nextHandle) {
        setParentMode('object');
      } else if (bridgeTarget.loaderId) {
        setParentMode('loader');
      } else {
        setParentMode((prev) => (prev === 'object' ? 'tccl' : prev));
      }
      setInfoNotice({
        message: nextHandle
          ? t('je.handoff_object_handle_bound', { handle: nextHandle })
          : t('je.handoff_call_loaded'),
      });
    }
  }, [bridgeTarget, selectPanel, t]);

  const refreshJarHandlesSilent = useCallback(async () => {
    if (offlineCachedMode) return;
    try {
      const env = await api.javaExecJARInspect(site.id, { action: 'list_jars' });
      if (!mountedRef.current) return;
      if (env.status === 'ok' && Array.isArray(env.data?.jars)) {
        setJarHandles(env.data.jars as JavaJARHandle[]);
      }
    } catch {
      // ignore silent handle refresh failures
    }
  }, [offlineCachedMode, site.id]);

  const loadHistory = useCallback(
    async (filterPanel = historyFilter, modeOverride?: 'all' | 'none') => {
      setHistoryLoading(true);
      try {
        const res = await api.listJavaExecHistory(site.id, {
          limit: 100,
          panel: filterPanel,
          includeResponse: modeOverride ?? (offlineCachedMode || historyOpen ? 'all' : 'none'),
        });
        if (!mountedRef.current) return;
        setHistoryEntries(res.entries ?? []);
      } catch (err) {
        if (mountedRef.current) {
          setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
        }
      } finally {
        if (mountedRef.current) {
          setHistoryLoading(false);
        }
      }
    },
    [historyFilter, historyOpen, locale, offlineCachedMode, site.id]
  );

  const scheduleHistoryRefresh = useCallback(
    (filterPanel = historyFilter) => {
      if (historyRefreshTimerRef.current !== null) {
        window.clearTimeout(historyRefreshTimerRef.current);
      }
      historyRefreshTimerRef.current = window.setTimeout(() => {
        historyRefreshTimerRef.current = null;
        void loadHistory(filterPanel);
      }, 250);
    },
    [historyFilter, loadHistory]
  );

  useEffect(() => {
    void loadHistory(historyFilter);
  }, [historyFilter, loadHistory]);

  const handlePanelEnvelope = useCallback(
    (env: JavaExecEnvelope) => {
      setActiveEnvelope(env);
      onCacheSummaryChange?.();
      scheduleHistoryRefresh(historyFilter);
    },
    [historyFilter, onCacheSummaryChange, scheduleHistoryRefresh]
  );

  const isBusy =
    Boolean(runningPluginId) || jarBusy || jnaBusy || ffmBusy || nativeBusy || mountingJar;
  const controlsDisabled = offlineCachedMode || isBusy;

  // Consume one-shot initial action hint and immediately clean the URL query param
  const actionHandledRef = useRef(false);
  useEffect(() => {
    if (!initialAction) {
      actionHandledRef.current = false;
      return;
    }
    if (actionHandledRef.current) return;
    actionHandledRef.current = true;

    const resolved = resolveJavaExecInitialAction(
      panel === 'secrets' ? 'code' : panel,
      initialAction
    );
    if (resolved.targetPanel !== panel) {
      setPanel(resolved.targetPanel);
    }
    onPanelChange?.(resolved.targetPanel, undefined);

    if (!resolved.kind) return;
    if (resolved.kind === 'open_history') {
      setHistoryOpen(true);
      return;
    }
    if (resolved.kind === 'mode_bytecode') {
      setCodeMode('bytecode');
      return;
    }
    if (resolved.kind === 'tab_jna') {
      setNativeSubTab('jna');
      return;
    }
    if (offlineCachedMode) return;
    if (resolved.kind === 'jna_status') {
      setNativeSubTab('jna');
      setPendingSubAction('jna_status');
    } else {
      setPendingSubAction(resolved.kind);
    }
  }, [initialAction, offlineCachedMode, onPanelChange, panel]);

  const clearPendingSubAction = useCallback(() => {
    setPendingSubAction(null);
  }, []);

  const hasLiveObjectHandle = codeMode === 'source' && objectHandle.trim().length > 0;
  const effectiveParentMode: JavaExecWorkbenchParentMode =
    parentMode === 'object' && !hasLiveObjectHandle
      ? parentLoaderId.trim()
        ? 'loader'
        : 'tccl'
      : parentMode;

  const handleClearObjectHandle = useCallback(() => {
    setObjectHandle('');
    setParentMode((prev) =>
      prev === 'object' ? (parentLoaderId.trim() ? 'loader' : 'tccl') : prev
    );
  }, [parentLoaderId]);

  // Derived parent spec and validation
  const resolvedParent = useMemo<{
    spec: JavaExecParentSpec | null;
    error?: 'missing_jar_ids' | 'missing_loader_id';
  }>(() => {
    if (parentMode === 'object') {
      if (codeMode === 'source' && objectHandle.trim().length > 0) {
        return { spec: { kind: 'object' } };
      }
      const fallbackLoader = parentLoaderId.trim();
      return fallbackLoader
        ? { spec: { kind: 'loader', loader_id: fallbackLoader } }
        : { spec: { kind: 'tccl' } };
    }
    return buildJavaExecParentSpec({
      mode: parentMode,
      jarIds: selectedJarIds,
      manualJarIds,
      loaderId: parentLoaderId,
    });
  }, [codeMode, manualJarIds, objectHandle, parentLoaderId, parentMode, selectedJarIds]);

  const effectiveSelectedJarIds = useMemo(
    () => parseJarIdList(manualJarIds, selectedJarIds),
    [manualJarIds, selectedJarIds]
  );

  const parsedParams = useMemo(() => parseJavaExecParams(paramsText), [paramsText]);

  // Derived classfile header preview
  const derivedHeader = useMemo(() => {
    if (bcHeader) return bcHeader;
    if (!bcPayload.trim()) return null;
    return bcEncoding === 'hex' ? decodeHexHeader(bcPayload) : decodeBase64Header(bcPayload);
  }, [bcEncoding, bcHeader, bcPayload]);

  const estimatedBytecodeLen = useMemo(() => {
    const clean = bcPayload.replace(/\s+/g, '');
    if (!clean) return 0;
    if (bcEncoding === 'hex') {
      const trimmed = clean.toLowerCase().startsWith('0x') ? clean.slice(2) : clean;
      return Math.floor(trimmed.length / 2);
    }
    return Math.floor((clean.length * 3) / 4);
  }, [bcEncoding, bcPayload]);

  const handleCodeFileLoaded = useCallback(
    async (file: File) => {
      if (controlsDisabled) return;
      const buf = new Uint8Array(await file.arrayBuffer());
      if (!mountedRef.current) return;
      const kind = detectDroppedCodeFileKind(file.name, buf);
      if (kind === 'bytecode') {
        setCodeMode('bytecode');
        setBcEncoding('b64');
        setBcPayload(bytesToBase64(buf));
        setBcHeader(inspectClassBytesHeader(buf));
        setBcFileLabel(`${file.name} (${formatBytes(buf.byteLength)})`);
        setBcPrefill(null);
      } else {
        setCodeMode('source');
        setCodeSource(new TextDecoder().decode(buf));
        setCodeSourceFileName(file.name);
      }
    },
    [controlsDisabled]
  );

  const handleCodeFileInputChange = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (file) void handleCodeFileLoaded(file);
  };

  const toggleJarSelection = (jarId: string) => {
    setSelectedJarIds((prev) =>
      prev.includes(jarId) ? prev.filter((id) => id !== jarId) : [...prev, jarId]
    );
  };

  const snippetArtifact = useMemo<SnippetHandoffArtifact | null>(() => {
    const c = snippetRunResult?.compile ?? compileResult;
    if (!c || !c.artifact_id || c.classes.length === 0) return null;
    const single = c.classes.length === 1 ? c.classes[0].class_bytes_b64 : undefined;
    return {
      artifactId: c.artifact_id,
      primaryClass: c.primary_class ?? c.classes[0].class_name,
      targetRelease: c.target_release,
      classes: c.classes,
      singleClassBytesB64: single,
    };
  }, [compileResult, snippetRunResult]);

  const currentSourceKey = useMemo(
    () =>
      `${codeSource}\0${codeSourceFileName}\0${targetRelease}\0${
        parentMode === 'jars' ? effectiveSelectedJarIds.join(',') : ''
      }`,
    [codeSource, codeSourceFileName, effectiveSelectedJarIds, parentMode, targetRelease]
  );

  const handleCompileSource = useCallback(async (): Promise<JavaSnippetCompileData | null> => {
    if (controlsDisabled || !codeSource.trim()) return null;
    if (resolvedParent.error) return null;
    setErrorBanner(null);
    setInfoNotice(null);
    setRunningPluginId('java.snippet');
    setRunningStartedAt(Date.now());
    try {
      const targetRel = targetRelease === 'auto' ? 0 : Number.parseInt(targetRelease, 10) || 0;
      const env = await api.compileJavaSnippet(site.id, {
        mode: 'auto',
        source: codeSource,
        source_name: codeSourceFileName || undefined,
        target_release: targetRel > 0 ? targetRel : undefined,
        auto_stub: autoStub,
        parent_jar_id:
          parentMode === 'jars' && effectiveSelectedJarIds.length === 1
            ? effectiveSelectedJarIds[0]
            : undefined,
        parent_jar_ids:
          parentMode === 'jars' && effectiveSelectedJarIds.length > 0
            ? effectiveSelectedJarIds
            : undefined,
      });
      if (!mountedRef.current) return null;
      setActiveEnvelope(env);
      setCompileResult(env.data ?? null);
      setSnippetRunResult(null);
      if (env.status === 'ok' && env.data?.artifact_id) {
        setCompiledSourceKey(currentSourceKey);
      } else {
        setCompiledSourceKey('');
      }
      if (env.status === 'error' && env.error_message) {
        setErrorBanner(env.error_message);
      }
      onCacheSummaryChange?.();
      void loadHistory(historyFilter);
      return env.status === 'ok' ? (env.data ?? null) : null;
    } catch (err) {
      if (mountedRef.current) {
        setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
      }
      return null;
    } finally {
      if (mountedRef.current) {
        setRunningPluginId(null);
      }
    }
  }, [
    autoStub,
    codeSource,
    codeSourceFileName,
    controlsDisabled,
    currentSourceKey,
    effectiveSelectedJarIds,
    historyFilter,
    loadHistory,
    locale,
    onCacheSummaryChange,
    parentMode,
    resolvedParent.error,
    site.id,
    targetRelease,
  ]);

  const handleRunSource = useCallback(async () => {
    if (controlsDisabled || !codeSource.trim()) return;
    if (!resolvedParent.spec) return;
    if (parsedParams.error) {
      setErrorBanner(t('je.params_invalid_json'));
      return;
    }
    setErrorBanner(null);
    setInfoNotice(null);
    setRunningPluginId('java.snippet');
    setRunningStartedAt(Date.now());
    try {
      const targetRel = targetRelease === 'auto' ? 0 : Number.parseInt(targetRelease, 10) || 0;
      const timeoutVal = Number.parseInt(timeoutMS, 10);
      const env = await api.runJavaSnippet(site.id, {
        mode: 'auto',
        source: codeSource,
        source_name: codeSourceFileName || undefined,
        method: methodName.trim() || undefined,
        args: parseNonEmptyLines(argsText),
        params: parsedParams.params,
        parent: resolvedParent.spec,
        object_handle: objectHandle.trim() || undefined,
        auto_stub: autoStub,
        target_release: targetRel > 0 ? targetRel : undefined,
        timeout_ms: Number.isFinite(timeoutVal) && timeoutVal > 0 ? timeoutVal : undefined,
      });
      if (!mountedRef.current) return;
      setActiveEnvelope(env);
      setSnippetRunResult(env.data ?? null);
      setCompileResult(env.data?.compile ?? null);
      if (env.data?.compile?.artifact_id) {
        setCompiledSourceKey(currentSourceKey);
      }
      if (env.status === 'error' && env.error_message) {
        setErrorBanner(env.error_message);
      }
      onCacheSummaryChange?.();
      void loadHistory(historyFilter);
    } catch (err) {
      if (mountedRef.current) {
        setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
      }
    } finally {
      if (mountedRef.current) {
        setRunningPluginId(null);
      }
    }
  }, [
    argsText,
    autoStub,
    codeSource,
    codeSourceFileName,
    controlsDisabled,
    currentSourceKey,
    historyFilter,
    loadHistory,
    locale,
    methodName,
    objectHandle,
    onCacheSummaryChange,
    parsedParams.error,
    parsedParams.params,
    resolvedParent.spec,
    site.id,
    t,
    targetRelease,
    timeoutMS,
  ]);

  const handleRunBytecode = useCallback(async () => {
    if (controlsDisabled) return;
    if (!bcPayload.trim() && !bcPrefill?.artifactId) return;
    if (!resolvedParent.spec) return;
    setErrorBanner(null);
    setInfoNotice(null);
    setRunningPluginId('java.bytecode');
    setRunningStartedAt(Date.now());
    try {
      const timeoutVal = Number.parseInt(timeoutMS, 10);
      const env = await api.runJavaBytecode(site.id, {
        class_bytes_b64: bcEncoding === 'b64' && bcPayload.trim() ? bcPayload.trim() : undefined,
        class_bytes_hex: bcEncoding === 'hex' && bcPayload.trim() ? bcPayload.trim() : undefined,
        artifact_id: !bcPayload.trim() && bcPrefill ? bcPrefill.artifactId : undefined,
        artifact_class_name: !bcPayload.trim() && bcPrefill ? bcPrefill.className : undefined,
        class_name: bcClassName.trim() || undefined,
        method: methodName.trim() || undefined,
        args: argsText.length > 0 ? argsText : undefined,
        parent: resolvedParent.spec,
        timeout_ms: Number.isFinite(timeoutVal) && timeoutVal > 0 ? timeoutVal : undefined,
      });
      if (!mountedRef.current) return;
      setActiveEnvelope(env);
      setBytecodeRunResult(env.data ?? null);
      if (env.status === 'error' && env.error_message) {
        setErrorBanner(env.error_message);
      }
      onCacheSummaryChange?.();
      void loadHistory(historyFilter);
    } catch (err) {
      if (mountedRef.current) {
        setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
      }
    } finally {
      if (mountedRef.current) {
        setRunningPluginId(null);
      }
    }
  }, [
    argsText,
    bcClassName,
    bcEncoding,
    bcPayload,
    bcPrefill,
    controlsDisabled,
    historyFilter,
    loadHistory,
    locale,
    methodName,
    onCacheSummaryChange,
    resolvedParent.spec,
    site.id,
    timeoutMS,
  ]);

  const handleMountMemoryJar = useCallback(async () => {
    if (controlsDisabled || !codeSource.trim()) return;
    setMountingJar(true);
    setErrorBanner(null);
    setInfoNotice(null);
    try {
      const canReuseArtifact =
        Boolean(snippetArtifact?.artifactId) && compiledSourceKey === currentSourceKey;
      let targetArtifactId = canReuseArtifact ? (snippetArtifact?.artifactId ?? '') : '';
      let targetPrimary = canReuseArtifact ? (snippetArtifact?.primaryClass ?? '') : '';
      if (!targetArtifactId) {
        const compiled = await handleCompileSource();
        if (!mountedRef.current || !compiled?.artifact_id) return;
        targetArtifactId = compiled.artifact_id;
        targetPrimary = compiled.primary_class ?? compiled.classes[0]?.class_name ?? 'snippet';
      }
      const jarLabel = `${targetPrimary.split('.').pop() || 'snippet'}.jar`;
      const jarParent =
        parentMode === 'jars' && effectiveSelectedJarIds.length > 0
          ? { kind: 'jars' as const, jar_ids: effectiveSelectedJarIds }
          : parentMode === 'loader' && parentLoaderId.trim()
            ? { kind: 'loader' as const, loader_id: parentLoaderId.trim() }
            : parentMode === 'object'
              ? parentLoaderId.trim()
                ? { kind: 'loader' as const, loader_id: parentLoaderId.trim() }
                : { kind: 'target_tccl' as const }
              : parentMode === 'system'
                ? { kind: 'target_system' as const }
                : parentMode === 'tccl'
                  ? { kind: 'target_tccl' as const }
                  : { kind: 'jdk_only' as const };
      const env = await api.javaExecJARLoad(site.id, {
        action: 'load_memory',
        artifact_id: targetArtifactId,
        label: jarLabel,
        parent: jarParent,
      });
      if (!mountedRef.current) return;
      setActiveEnvelope(env);
      if (env.status === 'ok') {
        const jid = typeof env.data?.jar_id === 'string' ? env.data.jar_id : jarLabel;
        if (snippetArtifact) {
          setStagedJarArtifact(snippetArtifact);
        }
        setInfoNotice({
          message: t('je.mounted_jar_notice', { jarId: jid, label: jarLabel }),
          openJarTab: true,
        });
        await refreshJarHandlesSilent();
      } else {
        setErrorBanner(`${env.error_code}: ${env.error_message}`);
      }
      onCacheSummaryChange?.();
      void loadHistory(historyFilter);
    } catch (err) {
      if (mountedRef.current) {
        setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
      }
    } finally {
      if (mountedRef.current) {
        setMountingJar(false);
      }
    }
  }, [
    codeSource,
    compiledSourceKey,
    controlsDisabled,
    currentSourceKey,
    effectiveSelectedJarIds,
    handleCompileSource,
    historyFilter,
    loadHistory,
    locale,
    onCacheSummaryChange,
    parentLoaderId,
    parentMode,
    refreshJarHandlesSilent,
    site.id,
    snippetArtifact,
    t,
  ]);

  const handlePrimaryExecute = useCallback(() => {
    if (codeMode === 'source') {
      void handleRunSource();
    } else {
      void handleRunBytecode();
    }
  }, [codeMode, handleRunBytecode, handleRunSource]);

  const handleEditorKeyDown = (e: React.KeyboardEvent) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      handlePrimaryExecute();
    }
  };

  const handleDownloadArtifact = async (artifact: SnippetHandoffArtifact, className?: string) => {
    try {
      const simple = (className ?? artifact.primaryClass).split('.').pop() || 'snippet';
      const fallback =
        className || artifact.classes.length === 1 ? `${simple}.class` : `${simple}.jar`;
      await api.downloadJavaExecArtifact(site.id, artifact.artifactId, fallback, className);
    } catch (err) {
      setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
    }
  };

  const handleInspectInBytecode = () => {
    if (!snippetArtifact || !canSendSnippetToBytecode(snippetArtifact)) return;
    setBcEncoding('b64');
    setBcPayload(snippetArtifact.singleClassBytesB64 ?? '');
    setBcHeader(null);
    setBcClassName(snippetArtifact.primaryClass);
    setBcFileLabel(`${snippetArtifact.primaryClass}.class`);
    setBcPrefill({
      artifactId: snippetArtifact.artifactId,
      className: snippetArtifact.primaryClass,
    });
    setCodeMode('bytecode');
  };

  const handleConstructJarCallInCode = useCallback(
    (jarId: string, className: string) => {
      setCodeMode('source');
      setParentMode('jars');
      setSelectedJarIds([jarId]);
      setManualJarIds('');
      setCodeSource(buildJarCallTemplate(className));
      setEnvOpen(true);
      setInfoNotice(null);
      selectPanel('code');
    },
    [selectPanel]
  );

  const handleApplyRecipe = (recipeId: string) => {
    setSelectedRecipeId(recipeId);
    if (!recipeId) return;
    const recipe = getRecipeById(recipeId);
    if (!recipe) return;
    setCodeMode('source');
    setCodeSource(recipe.source);
    setCodeSourceFileName('');
    setMethodName('');
    const nextParams = formatRecipeDefaultParams(recipe.defaultParams);
    setParamsText(nextParams);
    if (nextParams) {
      setEnvOpen(true);
    }
    setErrorBanner(null);
    pushToast(t('je.recipe_applied_toast', { name: t(recipe.nameKey) }), 'info', 2200);
  };

  const handleOpenSaveScriptDialog = () => {
    const activeRecipe = selectedRecipeId ? getRecipeById(selectedRecipeId) : undefined;
    setScriptName(activeRecipe ? t(activeRecipe.nameKey) : '');
    setScriptDesc(activeRecipe ? t(activeRecipe.descKey) : '');
    setScriptMethod(methodName.trim());
    const initialDrafts: ScriptPluginParamDraft[] = Object.entries(parsedParams.params).map(
      ([k, v]) => ({
        key: k,
        label: k,
        type: 'string',
        defaultValue: v,
        options: '',
        required: false,
      })
    );
    setScriptParams(initialDrafts);
    setScriptSaveError('');
    setSaveScriptOpen(true);
  };

  const handleSaveScriptPlugin = async (e: React.FormEvent) => {
    e.preventDefault();
    const trimmedName = scriptName.trim();
    if (!trimmedName) {
      setScriptSaveError(t('je.script_plugin_name_required'));
      return;
    }
    const targetRel = targetRelease === 'auto' ? 0 : Number.parseInt(targetRelease, 10) || 0;
    const savedParentSpec: JavaExecParentSpec =
      resolvedParent.spec?.kind === 'object'
        ? parentLoaderId.trim()
          ? { kind: 'loader', loader_id: parentLoaderId.trim() }
          : { kind: 'tccl' }
        : (resolvedParent.spec ?? { kind: 'tccl' });
    try {
      await api.createJavaScriptedPlugin({
        name: trimmedName,
        description: scriptDesc.trim(),
        source: codeSource,
        method: scriptMethod.trim() || undefined,
        parent_spec: savedParentSpec,
        target_release: targetRel > 0 ? targetRel : 0,
        args_schema: scriptParams
          .filter((row) => row.key.trim().length > 0)
          .map((row) => {
            const parsedOptions =
              row.type === 'select'
                ? row.options
                    .split(',')
                    .map((opt) => opt.trim())
                    .filter((opt) => opt.length > 0)
                : undefined;
            return {
              key: row.key.trim(),
              label: row.label.trim() || row.key.trim(),
              type: row.type,
              default: row.defaultValue.trim() || undefined,
              required: row.required || undefined,
              ...(parsedOptions && parsedOptions.length > 0 ? { options: parsedOptions } : {}),
            };
          }),
      });
      notifyScriptedPluginsChanged();
      setSaveScriptOpen(false);
      setInfoNotice({
        message: t('je.script_plugin_saved_toast', { name: trimmedName }),
        openPluginsTab: Boolean(onOpenPluginsTab),
      });
      pushToast(t('je.script_plugin_saved_toast', { name: trimmedName }), 'success', 2600);
    } catch (err) {
      setScriptSaveError(formatErrorMessage(classifyError(err, locale), locale));
    }
  };

  const handleCopyText = async (key: string, value: string) => {
    try {
      await navigator.clipboard.writeText(value);
      setCopiedKey(key);
      window.setTimeout(() => {
        if (mountedRef.current) {
          setCopiedKey((prev) => (prev === key ? null : prev));
        }
      }, 1400);
    } catch {
      // ignore clipboard errors
    }
  };

  const handleRefillHistory = useCallback(
    (item: JavaWorkbenchHistoryItem) => {
      const entry = historyEntries.find((e) => e.id === item.id);
      const mapped = mapHistoryEntryToRefill(entry);
      if (!mapped) return;
      setErrorBanner(null);
      if (mapped.kind === 'code_source') {
        selectPanel('code');
        setCodeMode('source');
        setCodeSource(mapped.source);
        setMethodName(mapped.method);
        setArgsText(mapped.argsText);
        setParamsText(mapped.paramsText);
        setTargetRelease(mapped.targetRelease);
        setTimeoutMS(mapped.timeoutMs);
        setParentMode(mapped.parent.mode);
        setSelectedJarIds(mapped.parent.jarIds);
        setManualJarIds('');
        setParentLoaderId(mapped.parent.loaderId);
      } else if (mapped.kind === 'code_bytecode') {
        selectPanel('code');
        setCodeMode('bytecode');
        setBcClassName(mapped.className);
        setMethodName(mapped.method);
        setArgsText(mapped.argsText);
        setTimeoutMS(mapped.timeoutMs);
        setParentMode(mapped.parent.mode);
        setSelectedJarIds(mapped.parent.jarIds);
        setManualJarIds('');
        setParentLoaderId(mapped.parent.loaderId);
        if (mapped.classBytesB64) {
          setBcEncoding('b64');
          setBcPayload(mapped.classBytesB64);
          setBcHeader(null);
        } else if (mapped.classBytesHex) {
          setBcEncoding('hex');
          setBcPayload(mapped.classBytesHex);
          setBcHeader(null);
        }
        setBcPrefill(
          mapped.artifactId
            ? { artifactId: mapped.artifactId, className: mapped.className || 'Snippet' }
            : null
        );
      } else if (mapped.kind === 'jar_invoke') {
        selectPanel('jar');
        setJarInvokePrefill({
          nonce: Date.now(),
          jarId: mapped.jarId,
          className: mapped.className,
          method: mapped.method,
        });
      } else if (mapped.kind === 'native_shellcode') {
        selectPanel('native');
        setNativeSubTab('shellcode');
        setNativePrefill({
          nonce: Date.now(),
          mode: 'shellcode',
          declaredOs: mapped.declaredOs,
          declaredArch: mapped.declaredArch,
          declaredBits: mapped.declaredBits,
          executionMode: mapped.executionMode,
          payloadPath: mapped.payloadPath,
          argText: mapped.argText,
        });
      } else if (mapped.kind === 'native_pe') {
        selectPanel('native');
        setNativeSubTab('pe');
        setNativePrefill({
          nonce: Date.now(),
          mode: 'pe',
          payloadPath: mapped.payloadPath,
          exportName: mapped.exportName,
          argText: mapped.argText,
        });
      }
      setInfoNotice({ message: t('je.history_refilled', { id: item.id }) });
    },
    [historyEntries, selectPanel, t]
  );

  // Target JVM / OS / arch defaults sourced directly from System Diagnostics (latestSnapData + site capabilities)
  const targetEnv = useMemo(
    () => deriveJavaTargetEnvFromDiagnostics(site, latestSnapData),
    [latestSnapData, site]
  );
  const recommendedRel = targetEnv.recommendedTargetRelease;

  const navTabs = useMemo<JavaWorkbenchNavTab<JavaExecWorkbenchTab>[]>(
    () => [
      {
        id: 'code',
        label: t('je.tab_code'),
        icon: CodeIcon,
        testId: 'java-exec-tab-code',
      },
      {
        id: 'jar',
        label: t('je.tab_jar'),
        icon: Layers01Icon,
        badge: jarHandles.length > 0 ? jarHandles.length : undefined,
        testId: 'java-exec-tab-jar',
      },
      {
        id: 'native',
        label: t('je.tab_native'),
        icon: Wrench01Icon,
        testId: 'java-exec-tab-native',
      },
      {
        id: 'secrets',
        label: t('je.tab_secrets'),
        icon: Settings01Icon,
        testId: 'java-exec-tab-secrets',
      },
    ],
    [jarHandles.length, t]
  );

  const historyItems = useMemo<JavaWorkbenchHistoryItem[]>(
    () =>
      historyEntries.map((entry) => {
        const src = classifyJavaExecSource(entry.source);
        return {
          id: entry.id,
          createdAt: entry.created_at,
          status: entry.status,
          panel: entry.panel,
          action: entry.action,
          sourceLabel: src.label,
          sourceVariant: src.variant,
          summary: entry.target_summary || entry.plugin_id || entry.id,
          pluginId: entry.plugin_id,
          layerId: entry.layer_id,
          runId: entry.run_id,
          hostId: entry.host_id,
          durationMs: entry.duration_ms,
          cacheHit: entry.cache_hit,
          truncated: entry.truncated,
          errorCode: entry.error_code,
          errorMessage: entry.error_message,
          logs: entry.response?.logs,
          request: entry.request,
          response: entry.response,
          canRefill: Boolean(mapHistoryEntryToRefill(entry)),
        };
      }),
    [historyEntries]
  );

  const historyFilters = useMemo(
    () => [
      { value: 'all', label: t('je.history_filter_all') },
      { value: 'snippet', label: t('je.panel_snippet') },
      { value: 'bytecode', label: t('je.panel_bytecode') },
      { value: 'jar', label: t('je.panel_jar') },
      { value: 'jna', label: t('je.panel_jna') },
      { value: 'native', label: t('je.panel_native') },
      { value: 'instrument', label: t('je.history_filter_instrument') },
      { value: 'secrets', label: t('je.history_filter_secrets') },
      { value: 'probe', label: t('je.panel_probe') },
    ],
    [t]
  );

  const shellLabels = useMemo(
    () => ({
      historyBtn: t('je.history_drawer_btn'),
      historyDrawerTitle: t('je.history_drawer_title'),
      historyClose: t('je.history_close'),
      historyRefresh: t('je.history_refresh'),
      historyReadonlyNote: t('je.history_readonly_note'),
      historyEmpty: t('je.history_empty'),
      historyRefillBtn: t('je.history_refill_btn'),
      historyTabTimeline: t('je.history_tab_timeline'),
      historyTabActiveLogs: t('je.history_tab_active_logs'),
      historyRequestJson: t('je.history_request_json'),
      historyResponseJson: t('je.history_response_json'),
      historyNoActiveLogs: t('je.history_no_active_logs'),
      cacheHitLabel: t('je.status_hit'),
      cacheMissLabel: t('je.status_miss'),
      truncatedLabel: t('je.truncated_badge'),
      offlineBanner: t('je.cached_readonly'),
      dismissError: t('je.dismiss_error'),
    }),
    [t]
  );

  const activeCompile = snippetRunResult?.compile ?? compileResult;
  const parentSummaryLabel = useMemo(() => {
    switch (effectiveParentMode) {
      case 'tccl':
        return t('je.parent_tccl_short');
      case 'system':
        return t('je.parent_system_short');
      case 'jdk_only':
        return t('je.parent_jdk_only_short');
      case 'jars':
        return t('je.parent_selected_jars', { count: String(effectiveSelectedJarIds.length) });
      case 'loader':
        return parentLoaderId.trim()
          ? t('je.parent_loader_id_tab')
          : `${t('je.parent_loader_id_tab')}*`;
      case 'object':
        return t('je.parent_object_short');
    }
  }, [effectiveParentMode, effectiveSelectedJarIds.length, parentLoaderId, t]);

  const activeRunOutput = useMemo(() => {
    if (codeMode === 'source' && snippetRunResult) {
      return {
        className: snippetRunResult.class_name,
        method: snippetRunResult.method,
        parentKind: snippetRunResult.parent_kind,
        result: snippetRunResult.result,
        stdout: snippetRunResult.stdout ?? snippetRunResult.buffered_output ?? '',
        stderr: snippetRunResult.stderr ?? '',
        stdoutTruncated: Boolean(snippetRunResult.stdout_truncated),
        stderrTruncated: Boolean(snippetRunResult.stderr_truncated),
        exceptionClass: snippetRunResult.exception_class,
        exceptionMessage: snippetRunResult.exception_message,
        stackTrace: snippetRunResult.stack_trace,
        timedOut: snippetRunResult.timed_out,
        truncated: snippetRunResult.truncated,
        chunkedUpload: false,
      };
    }
    if (codeMode === 'bytecode' && bytecodeRunResult) {
      return {
        className: bytecodeRunResult.class_name,
        method: bytecodeRunResult.method,
        parentKind: bytecodeRunResult.parent_kind,
        result: bytecodeRunResult.result,
        stdout: bytecodeRunResult.stdout || '',
        stderr: bytecodeRunResult.stderr || '',
        stdoutTruncated: Boolean(bytecodeRunResult.stdout_truncated),
        stderrTruncated: Boolean(bytecodeRunResult.stderr_truncated),
        exceptionClass: bytecodeRunResult.exception_class,
        exceptionMessage: bytecodeRunResult.exception_message,
        stackTrace: bytecodeRunResult.stack_trace,
        timedOut: false,
        truncated: Boolean(
          bytecodeRunResult.truncated ||
          bytecodeRunResult.stdout_truncated ||
          bytecodeRunResult.stderr_truncated
        ),
        chunkedUpload: bytecodeRunResult.chunked_upload,
      };
    }
    return null;
  }, [bytecodeRunResult, codeMode, snippetRunResult]);

  const canRunCurrent =
    codeMode === 'source'
      ? !controlsDisabled &&
        Boolean(codeSource.trim()) &&
        !resolvedParent.error &&
        !parsedParams.error
      : !controlsDisabled &&
        Boolean(bcPayload.trim() || bcPrefill?.artifactId) &&
        !resolvedParent.error;

  return (
    <>
      <JavaWorkbenchShell<JavaExecWorkbenchTab>
        testId="java-exec-view"
        tabs={navTabs}
        activeTab={panel}
        onTabChange={(next) => selectPanel(next)}
        offlineCachedMode={offlineCachedMode}
        offlineBannerTestId="java-exec-offline-banner"
        errorBanner={errorBanner}
        errorBannerTestId="java-exec-error-banner"
        onDismissError={() => setErrorBanner(null)}
        liveRun={
          runningPluginId ? { pluginId: runningPluginId, startedAtMs: runningStartedAt } : null
        }
        historyOpen={historyOpen}
        onHistoryOpenChange={setHistoryOpen}
        historyToggleTestId="java-exec-history-toggle-btn"
        historyPanelTestId="java-exec-history-panel"
        historyListTestId="java-exec-history-list"
        historyDetailTestId="java-exec-history-detail"
        historyItems={historyItems}
        historyLoading={historyLoading}
        historyFilter={historyFilter}
        historyFilters={historyFilters}
        onHistoryFilterChange={setHistoryFilter}
        onRefreshHistory={() => void loadHistory(historyFilter)}
        selectedHistoryId={selectedHistoryId}
        onSelectHistoryId={setSelectedHistoryId}
        onRefillHistoryItem={handleRefillHistory}
        activeRunLogs={
          activeEnvelope?.logs
            ? {
                logs: activeEnvelope.logs,
                status: activeEnvelope.status === 'ok' ? 'success' : 'error',
                runId: activeEnvelope.run_id,
              }
            : null
        }
        labels={shellLabels}
      >
        <JavaExecInstrumentBar
          key={site.id}
          siteId={site.id}
          offlineCachedMode={offlineCachedMode}
          onEnvelope={handlePanelEnvelope}
          onError={setErrorBanner}
        />
        {infoNotice && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-status-ok-border bg-status-ok-subtle px-3 py-2 text-xs text-status-ok-fg">
            <div className="flex items-center gap-2">
              <HugeiconsIcon
                icon={CheckmarkCircle02Icon}
                strokeWidth={2}
                className="size-4 shrink-0"
              />
              <span>{infoNotice.message}</span>
            </div>
            <div className="flex items-center gap-2">
              {infoNotice.openJarTab && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  onClick={() => selectPanel('jar')}
                >
                  {t('je.open_jar_tab')}
                </Button>
              )}
              {infoNotice.openPluginsTab && onOpenPluginsTab && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="java-exec-open-plugins-btn"
                  onClick={onOpenPluginsTab}
                >
                  {t('je.open_plugins_tab')}
                </Button>
              )}
              <Button type="button" size="xs" variant="ghost" onClick={() => setInfoNotice(null)}>
                {t('je.dismiss_error')}
              </Button>
            </div>
          </div>
        )}

        {/* MAIN VIEW 1: JAVA EXEC (MERGED SOURCE + BYTECODE) */}
        {panel === 'code' && (
          <section
            className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
            data-testid="java-exec-code-panel"
            onKeyDown={handleEditorKeyDown}
            onDragOver={(e) => {
              e.preventDefault();
              if (!controlsDisabled) setCodeDragActive(true);
            }}
            onDragLeave={() => setCodeDragActive(false)}
            onDrop={(e) => {
              e.preventDefault();
              setCodeDragActive(false);
              if (controlsDisabled) return;
              const file = e.dataTransfer.files?.[0];
              if (file) void handleCodeFileLoaded(file);
            }}
          >
            {/* Editor Header: Inline Source/Bytecode Switch + File Import */}
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <SegmentedControl
                  size="sm"
                  value={codeMode}
                  disabled={controlsDisabled}
                  onValueChange={(v) => setCodeMode(v === 'bytecode' ? 'bytecode' : 'source')}
                >
                  <SegmentedControlItem value="source" data-testid="java-exec-code-mode-source">
                    {t('je.code_mode_source')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="bytecode" data-testid="java-exec-code-mode-bytecode">
                    {t('je.code_mode_bytecode')}
                  </SegmentedControlItem>
                </SegmentedControl>

                <input
                  ref={codeFileInputRef}
                  type="file"
                  accept=".java,.class"
                  className="hidden"
                  disabled={controlsDisabled}
                  onChange={handleCodeFileInputChange}
                  data-testid="java-exec-code-file-input"
                />
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={controlsDisabled}
                  onClick={() => codeFileInputRef.current?.click()}
                >
                  <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('je.code_import_file')}
                </Button>

                {hasLiveObjectHandle && (
                  <div
                    className="flex items-center gap-2 rounded-md border border-border bg-muted px-2 py-1 text-xs"
                    data-testid="java-exec-object-handle-badge"
                  >
                    <span className="font-mono text-foreground">
                      {t('je.object_handle_bound', { handle: objectHandle.trim() })}
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      disabled={controlsDisabled}
                      data-testid="java-exec-object-handle-clear"
                      onClick={handleClearObjectHandle}
                    >
                      {t('je.object_handle_clear')}
                    </Button>
                  </div>
                )}

                {codeMode === 'source' && (
                  <>
                    <NativeSelect
                      size="sm"
                      className="w-56"
                      aria-label={t('je.recipes_select_aria')}
                      data-testid="java-exec-recipe-select"
                      disabled={controlsDisabled}
                      value={selectedRecipeId}
                      onChange={(e) => handleApplyRecipe(e.target.value)}
                    >
                      <NativeSelectOption value="">
                        {t('je.recipes_select_placeholder')}
                      </NativeSelectOption>
                      {JAVA_EXEC_RECIPES.map((recipe) => (
                        <NativeSelectOption key={recipe.id} value={recipe.id}>
                          {t(recipe.nameKey)}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>

                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={!codeSource.trim()}
                      data-testid="java-exec-save-script-plugin-btn"
                      onClick={handleOpenSaveScriptDialog}
                    >
                      <HugeiconsIcon icon={PuzzleIcon} strokeWidth={2} data-icon="inline-start" />
                      <span>{t('je.save_script_plugin_btn')}</span>
                    </Button>
                  </>
                )}

                {codeMode === 'source' && codeSourceFileName && (
                  <Badge variant="outline" className="font-mono text-2xs">
                    <span className="truncate">{codeSourceFileName}</span>
                  </Badge>
                )}
                {codeMode === 'bytecode' && estimatedBytecodeLen > 512 * 1024 && (
                  <Badge variant="secondary" className="font-mono text-2xs">
                    <span className="truncate">
                      {t('je.chunked_badge', { size: formatBytes(estimatedBytecodeLen) })}
                    </span>
                  </Badge>
                )}
              </div>

              <span className="text-2xs text-muted-foreground">{t('je.code_drop_hint')}</span>
            </div>

            {/* Editor Surface */}
            <div
              className={cn(
                'flex flex-col gap-3 rounded-lg border p-3 transition-colors',
                codeDragActive ? 'border-primary bg-primary/5' : 'border-border/70 bg-background/60'
              )}
            >
              {codeMode === 'source' ? (
                <Field>
                  <FieldLabel htmlFor="je-code-editor">{t('je.code_editor_label')}</FieldLabel>
                  <Textarea
                    id="je-code-editor"
                    rows={12}
                    className="font-mono text-xs"
                    disabled={controlsDisabled}
                    value={codeSource}
                    onChange={(e) => setCodeSource(e.target.value)}
                    placeholder={t('je.code_editor_ph')}
                    data-testid="java-exec-code-editor"
                  />
                </Field>
              ) : (
                <FieldGroup>
                  {bcPrefill && (
                    <div className="flex items-center justify-between gap-2 rounded-lg border border-primary/30 bg-primary/5 px-3 py-2 text-xs">
                      <span className="truncate font-mono">
                        {t('je.prefilled_from_snippet', {
                          artifactId: bcPrefill.artifactId,
                          className: bcPrefill.className,
                        })}
                      </span>
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        disabled={controlsDisabled}
                        onClick={() => setBcPrefill(null)}
                      >
                        {t('je.clear_prefill')}
                      </Button>
                    </div>
                  )}

                  <Field>
                    <div className="flex items-center justify-between gap-2">
                      <FieldLabel htmlFor="je-bc-payload">{t('je.class_bytes')}</FieldLabel>
                      <SegmentedControl
                        size="sm"
                        disabled={controlsDisabled}
                        value={bcEncoding}
                        onValueChange={(v) => setBcEncoding(v === 'hex' ? 'hex' : 'b64')}
                      >
                        <SegmentedControlItem value="b64">
                          {t('je.encoding_b64')}
                        </SegmentedControlItem>
                        <SegmentedControlItem value="hex">
                          {t('je.encoding_hex')}
                        </SegmentedControlItem>
                      </SegmentedControl>
                    </div>
                    <Textarea
                      id="je-bc-payload"
                      rows={6}
                      className="font-mono text-xs"
                      disabled={controlsDisabled}
                      value={bcPayload}
                      onChange={(e) => {
                        setBcPayload(e.target.value);
                        setBcHeader(null);
                      }}
                      placeholder={bcEncoding === 'hex' ? 'cafebabe00000034...' : 'yv66vgAAADQ...'}
                      data-testid="java-exec-bytecode-payload"
                    />
                    {(bcFileLabel || derivedHeader) && (
                      <FieldDescription className="font-mono text-2xs">
                        {bcFileLabel ? `${bcFileLabel} · ` : ''}
                        {derivedHeader
                          ? derivedHeader.valid
                            ? t('je.class_header_valid', {
                                release: derivedHeader.javaRelease,
                                major: String(derivedHeader.majorVersion),
                              })
                            : t('je.class_header_invalid_magic', {
                                magic: derivedHeader.magic || '?',
                              })
                          : ''}
                      </FieldDescription>
                    )}
                  </Field>

                  <Field>
                    <FieldLabel htmlFor="je-bc-class">{t('je.class_name')}</FieldLabel>
                    <Input
                      id="je-bc-class"
                      size="sm"
                      className="font-mono"
                      disabled={controlsDisabled}
                      value={bcClassName}
                      onChange={(e) => setBcClassName(e.target.value)}
                      placeholder={t('je.class_name_ph')}
                    />
                  </Field>
                </FieldGroup>
              )}
            </div>

            {/* Collapsible Execution Environment & Parameters Bar */}
            <Collapsible open={envOpen} onOpenChange={setEnvOpen}>
              <div className="flex flex-col gap-2 rounded-lg border border-border bg-muted/20 p-3">
                <CollapsibleTrigger
                  className="flex w-full flex-wrap items-center justify-between gap-2 text-left text-xs"
                  data-testid="java-exec-env-toggle"
                >
                  <div className="flex items-center gap-2 font-medium text-foreground">
                    <HugeiconsIcon
                      icon={envOpen ? ArrowDown01Icon : ArrowRight01Icon}
                      strokeWidth={2}
                      className="size-4 shrink-0 text-muted-foreground"
                    />
                    <HugeiconsIcon
                      icon={Settings01Icon}
                      strokeWidth={2}
                      className="size-4 shrink-0 text-muted-foreground"
                    />
                    <span>{t('je.code_env_toggle')}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1">
                    <Badge variant="outline" className="font-mono text-3xs">
                      <span className="truncate">{parentSummaryLabel}</span>
                    </Badge>
                    {codeMode === 'source' && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span className="truncate">
                          {targetRelease === 'auto'
                            ? t('je.target_auto', { release: String(recommendedRel) })
                            : t('je.java_release_option', { release: targetRelease })}
                        </span>
                      </Badge>
                    )}
                    <Badge variant="outline" className="font-mono text-3xs">
                      <span className="truncate">{timeoutMS}ms</span>
                    </Badge>
                    {methodName.trim() && (
                      <Badge variant="secondary" className="font-mono text-3xs">
                        <span className="truncate">#{methodName.trim()}</span>
                      </Badge>
                    )}
                  </div>
                </CollapsibleTrigger>

                <CollapsibleContent>
                  <div className="flex flex-col gap-3 border-t border-border/60 pt-3">
                    {/* Parent ClassLoader */}
                    <Field>
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <FieldLabel>{t('je.parent_loader')}</FieldLabel>
                        {parentMode === 'jars' && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            disabled={controlsDisabled}
                            onClick={() => void refreshJarHandlesSilent()}
                          >
                            <HugeiconsIcon
                              icon={RefreshIcon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('je.jar_refresh_handles')}
                          </Button>
                        )}
                      </div>
                      <SegmentedControl
                        size="sm"
                        disabled={controlsDisabled}
                        value={effectiveParentMode}
                        onValueChange={(next) => {
                          setParentMode(next);
                          if (next === 'jars' && jarHandles.length === 0 && !offlineCachedMode) {
                            void refreshJarHandlesSilent();
                          }
                        }}
                      >
                        <SegmentedControlItem value="tccl" data-testid="java-exec-parent-tccl">
                          {t('je.parent_tccl_short')}
                        </SegmentedControlItem>
                        <SegmentedControlItem value="system" data-testid="java-exec-parent-system">
                          {t('je.parent_system_short')}
                        </SegmentedControlItem>
                        <SegmentedControlItem
                          value="jdk_only"
                          data-testid="java-exec-parent-jdk-only"
                        >
                          {t('je.parent_jdk_only_short')}
                        </SegmentedControlItem>
                        <SegmentedControlItem value="jars" data-testid="java-exec-parent-jars">
                          {t('je.parent_jars_label')}
                        </SegmentedControlItem>
                        <SegmentedControlItem value="loader" data-testid="java-exec-parent-loader">
                          {t('je.parent_loader_id_tab')}
                        </SegmentedControlItem>
                        {hasLiveObjectHandle && (
                          <SegmentedControlItem
                            value="object"
                            data-testid="java-exec-parent-object"
                          >
                            {t('je.parent_object_short')}
                          </SegmentedControlItem>
                        )}
                      </SegmentedControl>
                    </Field>

                    {effectiveParentMode === 'jars' && (
                      <div className="flex flex-col gap-2">
                        {jarHandles.length > 0 ? (
                          <div
                            className="flex flex-wrap items-center gap-2"
                            data-testid="java-exec-parent-jar-chips"
                          >
                            {jarHandles.map((h) => {
                              const selected = selectedJarIds.includes(h.jar_id);
                              return (
                                <button
                                  key={h.jar_id}
                                  type="button"
                                  disabled={controlsDisabled}
                                  aria-pressed={selected}
                                  data-testid={`java-exec-parent-jar-chip-${h.jar_id}`}
                                  onClick={() => toggleJarSelection(h.jar_id)}
                                  className={cn(
                                    'inline-flex items-center gap-1 rounded-md border px-2 py-1 font-mono text-2xs transition-colors',
                                    selected
                                      ? 'border-primary bg-primary/10 text-foreground'
                                      : 'border-border bg-background text-muted-foreground hover:bg-muted'
                                  )}
                                >
                                  {selected && (
                                    <HugeiconsIcon
                                      icon={Tick02Icon}
                                      strokeWidth={2}
                                      className="size-3 shrink-0 text-primary"
                                    />
                                  )}
                                  <span>{h.label || h.jar_id}</span>
                                  <span className="text-3xs text-muted-foreground">
                                    ({h.jar_id})
                                  </span>
                                </button>
                              );
                            })}
                          </div>
                        ) : (
                          <p className="text-2xs text-muted-foreground">
                            {t('je.parent_jars_empty')}
                          </p>
                        )}
                        <Input
                          size="sm"
                          className="font-mono"
                          disabled={controlsDisabled}
                          value={manualJarIds}
                          onChange={(e) => setManualJarIds(e.target.value)}
                          placeholder={t('je.parent_jars_manual_ph')}
                          aria-label={t('je.parent_jar_id_label')}
                          data-testid="java-exec-parent-jar-manual"
                        />
                      </div>
                    )}

                    {effectiveParentMode === 'loader' && (
                      <Field>
                        <FieldLabel htmlFor="je-parent-loader-id">
                          {t('je.parent_loader_id_label')}
                        </FieldLabel>
                        <Input
                          id="je-parent-loader-id"
                          size="sm"
                          className="font-mono"
                          disabled={controlsDisabled}
                          value={parentLoaderId}
                          onChange={(e) => {
                            if (parentMode === 'object') {
                              setParentMode('loader');
                            }
                            setParentLoaderId(e.target.value);
                          }}
                          placeholder={t('je.parent_loader_id_ph')}
                          data-testid="java-exec-parent-loader-id"
                        />
                      </Field>
                    )}

                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                      {codeMode === 'source' && (
                        <Field>
                          <FieldLabel htmlFor="je-target-release">
                            {t('je.target_release')}
                          </FieldLabel>
                          <NativeSelect
                            id="je-target-release"
                            size="sm"
                            className="w-full font-mono"
                            data-testid="java-exec-target-release"
                            disabled={controlsDisabled}
                            value={targetRelease}
                            onChange={(e) => setTargetRelease(e.target.value)}
                          >
                            <NativeSelectOption value="auto">
                              {t('je.target_auto', { release: String(recommendedRel) })}
                            </NativeSelectOption>
                            {[5, 6, 7, 8, 11, 17, 21, 25].map((rel) => (
                              <NativeSelectOption key={rel} value={String(rel)}>
                                {t('je.java_release_option', { release: String(rel) })}
                              </NativeSelectOption>
                            ))}
                          </NativeSelect>
                        </Field>
                      )}

                      <Field>
                        <FieldLabel htmlFor="je-timeout">{t('je.timeout_ms')}</FieldLabel>
                        <Input
                          id="je-timeout"
                          size="sm"
                          className="font-mono"
                          disabled={controlsDisabled}
                          value={timeoutMS}
                          onChange={(e) => setTimeoutMS(e.target.value)}
                        />
                      </Field>

                      <Field className={codeMode === 'bytecode' ? 'sm:col-span-2' : undefined}>
                        <FieldLabel htmlFor="je-method">{t('je.method_name')}</FieldLabel>
                        <Input
                          id="je-method"
                          size="sm"
                          className="font-mono"
                          disabled={controlsDisabled}
                          value={methodName}
                          onChange={(e) => setMethodName(e.target.value)}
                          placeholder={t('je.method_auto_ph')}
                          data-testid="java-exec-method-input"
                        />
                      </Field>
                    </div>

                    {codeMode === 'source' && (
                      <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/60 bg-background px-3 py-2">
                        <div className="flex flex-col gap-1">
                          <span className="text-xs font-medium text-foreground">
                            {t('je.auto_stub_label')}
                          </span>
                          <span className="text-2xs text-muted-foreground">
                            {t('je.auto_stub_hint')}
                          </span>
                        </div>
                        <Switch
                          checked={autoStub}
                          onCheckedChange={setAutoStub}
                          disabled={controlsDisabled}
                          data-testid="java-exec-auto-stub-switch"
                        />
                      </div>
                    )}

                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Field>
                        <FieldLabel htmlFor="je-args">{t('je.snippet_args')}</FieldLabel>
                        <Textarea
                          id="je-args"
                          rows={2}
                          className="font-mono text-xs"
                          disabled={controlsDisabled}
                          value={argsText}
                          onChange={(e) => setArgsText(e.target.value)}
                        />
                      </Field>

                      {codeMode === 'source' && (
                        <Field>
                          <FieldLabel htmlFor="je-params">{t('je.params_json_or_kv')}</FieldLabel>
                          <Textarea
                            id="je-params"
                            rows={2}
                            className="font-mono text-xs"
                            disabled={controlsDisabled}
                            value={paramsText}
                            onChange={(e) => setParamsText(e.target.value)}
                            placeholder={t('je.params_json_or_kv_ph')}
                            data-testid="java-exec-params-input"
                          />
                          {parsedParams.error && (
                            <FieldDescription className="text-destructive">
                              {t('je.params_invalid_json')}
                            </FieldDescription>
                          )}
                        </Field>
                      )}
                    </div>
                  </div>
                </CollapsibleContent>
              </div>
            </Collapsible>

            {/* Primary & Secondary Action Buttons */}
            <div className="flex flex-wrap items-center justify-end gap-2">
              {codeMode === 'source' && (
                <>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={
                      controlsDisabled || !codeSource.trim() || Boolean(resolvedParent.error)
                    }
                    onClick={() => void handleCompileSource()}
                    data-testid="java-exec-code-compile-btn"
                  >
                    {t('je.compile_only')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={
                      controlsDisabled || !codeSource.trim() || Boolean(resolvedParent.error)
                    }
                    onClick={() => void handleMountMemoryJar()}
                    data-testid="java-exec-mount-jar-btn"
                  >
                    <HugeiconsIcon icon={Layers01Icon} strokeWidth={2} data-icon="inline-start" />
                    {mountingJar ? t('je.mounting_jar') : t('je.mount_memory_jar')}
                  </Button>
                </>
              )}
              <Button
                type="button"
                size="sm"
                disabled={!canRunCurrent}
                onClick={handlePrimaryExecute}
                data-testid="java-exec-code-run-btn"
              >
                <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                <span>
                  {runningPluginId === 'java.snippet' || runningPluginId === 'java.bytecode'
                    ? t('je.running')
                    : codeMode === 'source'
                      ? t('je.compile_and_run')
                      : t('je.run_bytecode')}
                </span>
                <Kbd className="ms-1 border-primary-foreground/30 bg-primary-foreground/15 text-primary-foreground">
                  {runShortcutLabel}
                </Kbd>
              </Button>
            </div>

            {/* Result Panel: Return Value, Reserved stdout/stderr, Exception Stack, Compiled Classes */}
            {activeRunOutput && (
              <div
                className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3 text-xs"
                data-testid="java-exec-code-result"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-semibold text-foreground">{t('je.result_title')}</span>
                    {activeRunOutput.className && (
                      <code className="font-mono text-2xs text-muted-foreground">
                        {activeRunOutput.className}
                        {activeRunOutput.method ? `#${activeRunOutput.method}` : ''}
                      </code>
                    )}
                    {activeRunOutput.parentKind && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        <span className="truncate">{activeRunOutput.parentKind}</span>
                      </Badge>
                    )}
                    {activeRunOutput.chunkedUpload && (
                      <Badge variant="secondary" className="text-3xs">
                        <span className="truncate">{t('je.chunked_label')}</span>
                      </Badge>
                    )}
                    {activeRunOutput.timedOut && (
                      <Badge variant="destructive" className="text-3xs">
                        <span className="truncate">{t('je.timed_out_badge')}</span>
                      </Badge>
                    )}
                    {activeRunOutput.truncated && (
                      <Badge variant="destructive" className="text-3xs">
                        <span className="truncate">{t('je.truncated_badge')}</span>
                      </Badge>
                    )}
                  </div>
                  {activeRunOutput.result !== undefined && activeRunOutput.result !== '' && (
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      onClick={() => void handleCopyText('result', activeRunOutput.result ?? '')}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      {copiedKey === 'result' ? t('je.copied_output') : t('je.copy_output')}
                    </Button>
                  )}
                </div>

                {activeRunOutput.result !== undefined && activeRunOutput.result !== '' && (
                  <div className="flex flex-col gap-1">
                    <span className="text-2xs font-medium text-muted-foreground">
                      {t('je.result_return_value')}
                    </span>
                    <pre className="whitespace-pre-wrap break-all rounded-md bg-background p-2 font-mono text-xs text-foreground">
                      {activeRunOutput.result}
                    </pre>
                  </div>
                )}

                {/* Thread-level stdout / stderr plaintext output sections */}
                <div className="grid grid-cols-1 gap-2 md:grid-cols-2">
                  <div
                    className="flex flex-col gap-1 rounded-md border border-border/60 bg-background/70 p-2"
                    data-testid="java-exec-result-stdout"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="font-mono text-3xs font-medium text-muted-foreground">
                          {t('je.result_stdout')}
                        </span>
                        {activeRunOutput.stdoutTruncated && (
                          <Badge variant="destructive" className="text-3xs">
                            <span className="truncate">{t('je.truncated_badge')}</span>
                          </Badge>
                        )}
                      </div>
                      {activeRunOutput.stdout && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() => void handleCopyText('stdout', activeRunOutput.stdout)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {copiedKey === 'stdout' ? t('je.copied_output') : t('je.copy_output')}
                        </Button>
                      )}
                    </div>
                    {activeRunOutput.stdout ? (
                      <ScrollArea variant="compact" className="max-h-56" viewportClassName="p-1">
                        <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-foreground">
                          {activeRunOutput.stdout}
                        </pre>
                      </ScrollArea>
                    ) : (
                      <span className="font-mono text-3xs text-muted-foreground">
                        {t('je.result_stream_empty')}
                      </span>
                    )}
                  </div>
                  <div
                    className="flex flex-col gap-1 rounded-md border border-border/60 bg-background/70 p-2"
                    data-testid="java-exec-result-stderr"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="font-mono text-3xs font-medium text-muted-foreground">
                          {t('je.result_stderr')}
                        </span>
                        {activeRunOutput.stderrTruncated && (
                          <Badge variant="destructive" className="text-3xs">
                            <span className="truncate">{t('je.truncated_badge')}</span>
                          </Badge>
                        )}
                      </div>
                      {activeRunOutput.stderr && (
                        <Button
                          type="button"
                          size="xs"
                          variant="ghost"
                          onClick={() => void handleCopyText('stderr', activeRunOutput.stderr)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {copiedKey === 'stderr' ? t('je.copied_output') : t('je.copy_output')}
                        </Button>
                      )}
                    </div>
                    {activeRunOutput.stderr ? (
                      <ScrollArea variant="compact" className="max-h-56" viewportClassName="p-1">
                        <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-destructive">
                          {activeRunOutput.stderr}
                        </pre>
                      </ScrollArea>
                    ) : (
                      <span className="font-mono text-3xs text-muted-foreground">
                        {t('je.result_stream_empty')}
                      </span>
                    )}
                  </div>
                </div>

                {(activeRunOutput.exceptionClass || activeRunOutput.stackTrace) && (
                  <div className="flex flex-col gap-1">
                    <span className="font-semibold text-destructive">
                      {t('je.exception_title')}: {activeRunOutput.exceptionClass}{' '}
                      {activeRunOutput.exceptionMessage}
                    </span>
                    {activeRunOutput.stackTrace && (
                      <ScrollArea
                        variant="compact"
                        className="max-h-64 rounded-md bg-status-danger-subtle"
                        viewportClassName="p-2"
                      >
                        <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-status-danger-fg">
                          {activeRunOutput.stackTrace}
                        </pre>
                      </ScrollArea>
                    )}
                  </div>
                )}
              </div>
            )}

            {/* Compiled Classes & Diagnostics */}
            {codeMode === 'source' && activeCompile && (
              <div
                className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3 text-xs"
                data-testid="java-exec-compile-info"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="outline" className="font-mono text-3xs">
                      <span className="truncate">
                        {t('je.ecj_target_badge', {
                          release: String(activeCompile.target_release),
                        })}
                      </span>
                    </Badge>
                    <span className="font-mono text-2xs text-muted-foreground">
                      {t('je.compile_summary', {
                        count: String(activeCompile.class_count),
                        size: formatBytes(activeCompile.total_bytes),
                        ms: String(activeCompile.compile_ms),
                      })}
                    </span>
                  </div>
                  {snippetArtifact && (
                    <div className="flex flex-wrap items-center gap-2">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        onClick={() => void handleDownloadArtifact(snippetArtifact)}
                        data-testid="java-exec-download-artifact-btn"
                      >
                        <HugeiconsIcon
                          icon={Download01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {t('je.download_artifact')}
                      </Button>
                      {canSendSnippetToBytecode(snippetArtifact) && (
                        <Button
                          type="button"
                          size="xs"
                          variant="secondary"
                          disabled={controlsDisabled}
                          onClick={handleInspectInBytecode}
                          data-testid="java-exec-inspect-bytecode-btn"
                        >
                          {t('je.switch_to_bytecode')}
                        </Button>
                      )}
                    </div>
                  )}
                </div>

                {activeCompile.classes.length > 0 && snippetArtifact && (
                  <div className="flex flex-col gap-1" data-testid="java-exec-compiled-classes">
                    <span className="text-2xs font-semibold text-foreground">
                      {t('je.compiled_classes_title', {
                        count: String(activeCompile.classes.length),
                      })}
                    </span>
                    <div className="flex flex-col gap-1">
                      {activeCompile.classes.map((cls) => (
                        <div
                          key={cls.class_name}
                          className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-border/60 bg-background px-2 py-1 font-mono text-2xs"
                        >
                          <div className="flex min-w-0 flex-wrap items-center gap-2">
                            <span className="truncate text-foreground">{cls.class_name}</span>
                            <Badge variant="outline" className="text-3xs">
                              <span className="truncate">
                                {formatJavaMajorVersion(cls.major_version)}
                              </span>
                            </Badge>
                            <span className="text-3xs text-muted-foreground">
                              {formatBytes(cls.size_bytes)}
                            </span>
                          </div>
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            onClick={() =>
                              void handleDownloadArtifact(snippetArtifact, cls.class_name)
                            }
                            data-testid={`java-exec-download-class-${cls.simple_name}`}
                          >
                            <HugeiconsIcon
                              icon={Download01Icon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('je.download_class_btn')}
                          </Button>
                        </div>
                      ))}
                    </div>
                  </div>
                )}

                {(activeCompile.generated_stub_classes?.length ?? 0) > 0 && (
                  <div
                    className="flex flex-col gap-1 rounded-md border border-status-info-border bg-status-info-subtle p-2 text-2xs text-status-info-fg"
                    data-testid="java-exec-generated-stubs"
                  >
                    <div className="flex flex-wrap items-center gap-2 font-semibold">
                      <span>
                        {t('je.stub_classes_badge', {
                          count: activeCompile.generated_stub_classes!.length,
                          ms: activeCompile.stub_fetch_ms ?? 0,
                        })}
                      </span>
                    </div>
                    <div className="flex flex-wrap gap-1 font-mono text-3xs">
                      <span className="text-muted-foreground">{t('je.stub_classes_list')}:</span>
                      {activeCompile.generated_stub_classes!.map((stubName) => (
                        <Badge key={stubName} variant="outline" className="font-mono text-3xs">
                          <span>{stubName}</span>
                        </Badge>
                      ))}
                    </div>
                  </div>
                )}

                {activeCompile.diagnostics.length > 0 && (
                  <div className="flex flex-col gap-1">
                    <span className="font-semibold text-foreground">
                      {t('je.diagnostics_title')}
                    </span>
                    <ul className="flex flex-col gap-1 font-mono text-2xs">
                      {activeCompile.diagnostics.map((d, idx) => (
                        <li
                          key={`${d.line}-${d.column}-${idx}`}
                          className={cn(
                            'rounded-sm px-2 py-1',
                            d.kind === 'ERROR'
                              ? 'bg-status-danger-subtle text-status-danger-fg'
                              : 'bg-muted text-muted-foreground'
                          )}
                        >
                          [{d.kind}] L{d.user_line || d.line}:{d.column} {d.message}
                        </li>
                      ))}
                    </ul>
                  </div>
                )}

                {activeCompile.generated_source && activeCompile.template === 'body' && (
                  <details className="text-2xs text-muted-foreground">
                    <summary className="cursor-pointer select-none">
                      {t('je.generated_source')}
                    </summary>
                    <ScrollArea
                      variant="compact"
                      className="mt-1 max-h-56 rounded-md bg-background"
                      viewportClassName="p-2"
                    >
                      <pre className="font-mono text-2xs text-foreground">
                        {activeCompile.generated_source}
                      </pre>
                    </ScrollArea>
                  </details>
                )}
              </div>
            )}
          </section>
        )}

        {/* MAIN VIEW 2: DEPENDENCIES (JAR) */}
        {panel === 'jar' && (
          <JavaExecJarPanel
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            stagedArtifact={stagedJarArtifact}
            handles={jarHandles}
            onHandlesChange={setJarHandles}
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onRequestConfirm={setConfirmState}
            onDownloadArtifact={handleDownloadArtifact}
            onConstructInCode={handleConstructJarCallInCode}
            onBusyChange={setJarBusy}
            initialAction={pendingSubAction === 'jar_list' ? 'jar_list' : undefined}
            onInitialActionHandled={clearPendingSubAction}
            invokePrefill={jarInvokePrefill}
          />
        )}

        {/* MAIN VIEW 3: NATIVE & FFI (JNA | FFM | SHELLCODE | WINDOWS PE | BOF) */}
        {panel === 'native' && (
          <div className="flex flex-col gap-3" data-testid="java-exec-native-workbench">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <SegmentedControl
                size="sm"
                value={nativeSubTab}
                disabled={controlsDisabled}
                onValueChange={(v) =>
                  setNativeSubTab(
                    v === 'ffm' || v === 'shellcode' || v === 'pe' || v === 'bof' ? v : 'jna'
                  )
                }
              >
                <SegmentedControlItem value="jna" data-testid="native-tab-jna">
                  {t('je.native_tab_jna')}
                </SegmentedControlItem>
                <SegmentedControlItem value="ffm" data-testid="native-tab-ffm">
                  {t('je.native_tab_ffm')}
                </SegmentedControlItem>
                <SegmentedControlItem value="shellcode" data-testid="native-tab-shellcode">
                  {t('je.native_tab_shellcode')}
                </SegmentedControlItem>
                <SegmentedControlItem value="pe" data-testid="native-tab-pe">
                  {t('je.native_tab_pe')}
                </SegmentedControlItem>
                <SegmentedControlItem value="bof" data-testid="native-tab-bof">
                  {t('je.native_tab_bof')}
                </SegmentedControlItem>
              </SegmentedControl>
            </div>

            {nativeSubTab === 'jna' ? (
              <JavaExecJnaPanel
                siteId={site.id}
                offlineCachedMode={offlineCachedMode}
                onEnvelope={handlePanelEnvelope}
                onError={setErrorBanner}
                onRequestConfirm={setConfirmState}
                onBusyChange={setJnaBusy}
                initialAction={pendingSubAction === 'jna_status' ? 'jna_status' : undefined}
                onInitialActionHandled={clearPendingSubAction}
              />
            ) : nativeSubTab === 'ffm' ? (
              <JavaExecFfmPanel
                siteId={site.id}
                offlineCachedMode={offlineCachedMode}
                targetEnv={targetEnv}
                probeData={
                  activeEnvelope?.panel === 'probe' && activeEnvelope.data
                    ? (activeEnvelope.data as Record<string, unknown>)
                    : null
                }
                onEnvelope={handlePanelEnvelope}
                onError={setErrorBanner}
                onBusyChange={setFfmBusy}
              />
            ) : (
              <JavaExecNativePanel
                siteId={site.id}
                activeMode={nativeSubTab}
                offlineCachedMode={offlineCachedMode}
                targetEnv={targetEnv}
                onEnvelope={handlePanelEnvelope}
                onError={setErrorBanner}
                onRequestConfirm={setConfirmState}
                onBusyChange={setNativeBusy}
                prefill={nativePrefill}
              />
            )}
          </div>
        )}

        {/* MAIN VIEW 4: SECRETS & REDIS */}
        {panel === 'secrets' && (
          <JavaExecSecretsPanel
            key={site.id}
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onAfterRun={() => void loadHistory(historyFilter)}
          />
        )}
      </JavaWorkbenchShell>

      <JavaExecConfirmDialog
        state={confirmState}
        busy={isBusy}
        onClose={() => setConfirmState(null)}
      />

      {/* Save as Scripted Plugin Dialog */}
      <Dialog open={saveScriptOpen} onOpenChange={setSaveScriptOpen}>
        <DialogContent className="sm:max-w-2xl" data-testid="java-exec-save-script-dialog">
          <DialogHeader>
            <DialogTitle>{t('je.save_script_plugin_title')}</DialogTitle>
            <DialogDescription>{t('je.save_script_plugin_desc')}</DialogDescription>
          </DialogHeader>

          <form onSubmit={handleSaveScriptPlugin} className="flex flex-col gap-4">
            {scriptSaveError && (
              <div
                role="alert"
                className="rounded-md border border-status-danger-border bg-status-danger-subtle px-3 py-2 text-xs text-status-danger-fg"
              >
                {scriptSaveError}
              </div>
            )}

            <FieldGroup>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="je-script-name">{t('je.script_plugin_name')}</FieldLabel>
                  <Input
                    id="je-script-name"
                    size="sm"
                    data-testid="java-exec-script-name-input"
                    value={scriptName}
                    onChange={(e) => {
                      setScriptName(e.target.value);
                      setScriptSaveError('');
                    }}
                    placeholder={t('je.script_plugin_name_ph')}
                    required
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="je-script-method">{t('je.script_plugin_method')}</FieldLabel>
                  <Input
                    id="je-script-method"
                    size="sm"
                    className="font-mono"
                    value={scriptMethod}
                    onChange={(e) => setScriptMethod(e.target.value)}
                    placeholder={t('je.method_auto_ph')}
                  />
                </Field>
              </div>
              <Field>
                <FieldLabel htmlFor="je-script-desc">{t('je.script_plugin_desc')}</FieldLabel>
                <Input
                  id="je-script-desc"
                  size="sm"
                  value={scriptDesc}
                  onChange={(e) => setScriptDesc(e.target.value)}
                  placeholder={t('je.script_plugin_desc_ph')}
                />
              </Field>
            </FieldGroup>

            <div className="flex flex-col gap-2">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-foreground">
                  {t('je.script_plugin_params_title')}
                </span>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="java-exec-script-add-param-btn"
                  onClick={() =>
                    setScriptParams((prev) => [
                      ...prev,
                      {
                        key: '',
                        label: '',
                        type: 'string',
                        defaultValue: '',
                        options: '',
                        required: false,
                      },
                    ])
                  }
                >
                  <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
                  <span>{t('je.script_plugin_add_param')}</span>
                </Button>
              </div>

              {scriptParams.length === 0 ? (
                <p className="rounded-md border border-dashed border-border p-3 text-2xs text-muted-foreground">
                  {t('je.script_plugin_params_empty')}
                </p>
              ) : (
                <ScrollArea
                  variant="compact"
                  className="max-h-52 rounded-md border border-border/70"
                  viewportClassName="flex flex-col gap-2 p-2"
                >
                  {scriptParams.map((row, idx) => (
                    <div
                      key={idx}
                      data-testid={`java-exec-script-param-row-${idx}`}
                      className="grid grid-cols-1 gap-2 rounded-md border border-border/60 bg-background p-2 sm:grid-cols-[1fr_1fr_104px_1fr_auto_auto]"
                    >
                      <Input
                        size="sm"
                        className="font-mono"
                        aria-label={t('je.script_plugin_param_key')}
                        placeholder={t('je.script_plugin_param_key')}
                        value={row.key}
                        onChange={(e) => {
                          const next = scriptParams.slice();
                          next[idx] = { ...row, key: e.target.value };
                          setScriptParams(next);
                        }}
                      />
                      <Input
                        size="sm"
                        aria-label={t('je.script_plugin_param_label')}
                        placeholder={t('je.script_plugin_param_label')}
                        value={row.label}
                        onChange={(e) => {
                          const next = scriptParams.slice();
                          next[idx] = { ...row, label: e.target.value };
                          setScriptParams(next);
                        }}
                      />
                      <NativeSelect
                        size="sm"
                        aria-label={t('je.script_plugin_param_type')}
                        value={row.type}
                        onChange={(e) => {
                          const next = scriptParams.slice();
                          next[idx] = { ...row, type: e.target.value as PluginArgType };
                          setScriptParams(next);
                        }}
                      >
                        <NativeSelectOption value="string">
                          {t('je.script_param_type_string')}
                        </NativeSelectOption>
                        <NativeSelectOption value="textarea">
                          {t('je.script_param_type_textarea')}
                        </NativeSelectOption>
                        <NativeSelectOption value="number">
                          {t('je.script_param_type_number')}
                        </NativeSelectOption>
                        <NativeSelectOption value="boolean">
                          {t('je.script_param_type_boolean')}
                        </NativeSelectOption>
                        <NativeSelectOption value="select">
                          {t('je.script_param_type_select')}
                        </NativeSelectOption>
                      </NativeSelect>
                      <Input
                        size="sm"
                        className="font-mono"
                        aria-label={t('je.script_plugin_param_default')}
                        placeholder={t('je.script_plugin_param_default')}
                        value={row.defaultValue}
                        onChange={(e) => {
                          const next = scriptParams.slice();
                          next[idx] = { ...row, defaultValue: e.target.value };
                          setScriptParams(next);
                        }}
                      />
                      <label className="flex items-center gap-1 px-1 text-2xs text-foreground">
                        <Checkbox
                          checked={row.required}
                          onCheckedChange={(checked) => {
                            const next = scriptParams.slice();
                            next[idx] = { ...row, required: checked };
                            setScriptParams(next);
                          }}
                        />
                        <span>{t('je.script_plugin_param_required')}</span>
                      </label>
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label={t('je.script_plugin_param_remove')}
                        onClick={() => setScriptParams(scriptParams.filter((_, i) => i !== idx))}
                      >
                        <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                      </Button>
                      {row.type === 'select' && (
                        <Input
                          size="sm"
                          className="font-mono sm:col-span-full"
                          aria-label={t('je.script_plugin_param_options')}
                          placeholder={t('je.script_plugin_param_options')}
                          data-testid={`java-exec-script-param-options-${idx}`}
                          value={row.options}
                          onChange={(e) => {
                            const next = scriptParams.slice();
                            next[idx] = { ...row, options: e.target.value };
                            setScriptParams(next);
                          }}
                        />
                      )}
                    </div>
                  ))}
                </ScrollArea>
              )}
            </div>

            <DialogFooter>
              <Button
                type="button"
                size="sm"
                variant="outline"
                onClick={() => setSaveScriptOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button type="submit" size="sm" data-testid="java-exec-script-save-submit">
                {t('common.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
};

export { formatJavaMajorVersion };
