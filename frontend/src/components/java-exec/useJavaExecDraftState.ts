import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { formatBytes } from '@/components/diagnostics/formatters';
import type { JarInvokePrefill } from '@/components/java-exec/JavaExecJarPanel';
import type { NativePanelPrefill } from '@/components/java-exec/JavaExecNativePanel';
import type { JavaWorkbenchHistoryItem } from '@/components/workbench/JavaWorkbenchShell';
import { pushToast } from '@/components/ui/toast';
import type { TranslateFn } from '@/lib/i18n';
import {
  buildJarCallTemplate,
  buildJavaExecParentSpec,
  bytesToBase64,
  canSendSnippetToBytecode,
  decodeBase64Header,
  decodeHexHeader,
  detectDroppedCodeFileKind,
  inspectClassBytesHeader,
  mapHistoryEntryToRefill,
  parseJarIdList,
  parseJavaExecParams,
  type ClassHeaderInfo,
  type SnippetHandoffArtifact,
} from '@/lib/java/javaExecHelpers';
import { formatRecipeDefaultParams, getRecipeById } from '@/lib/java/javaRecipes';
import type {
  JavaExecBridgeTarget,
  JavaExecHistoryEntry,
  JavaExecPanelId,
  JavaExecParentSpec,
} from '@/types';

import type { JavaExecUiAction } from './javaExecUiReducer';
import type { JavaExecWorkbenchParentMode } from './useJavaExecRunner';

const DEFAULT_JAVA_SOURCE = `return "user=" + System.getProperty("user.name") + " java=" + System.getProperty("java.version");`;

interface UseJavaExecDraftStateParams {
  siteId: string;
  bridgeTarget?: JavaExecBridgeTarget | null;
  historyEntries: JavaExecHistoryEntry[];
  selectPanel: (panel: JavaExecPanelId | 'secrets', action?: string) => void;
  setNativeSubTab: (tab: 'jna' | 'ffm' | 'shellcode' | 'pe' | 'bof') => void;
  setErrorBanner: (msg: string | null) => void;
  setInfoNotice: (
    notice: { message: string; openJarTab?: boolean; openPluginsTab?: boolean } | null
  ) => void;
  dispatchUi: React.Dispatch<JavaExecUiAction>;
  t: TranslateFn;
}

export function useJavaExecDraftState({
  siteId,
  bridgeTarget,
  historyEntries,
  selectPanel,
  setNativeSubTab,
  setErrorBanner,
  setInfoNotice,
  dispatchUi,
  t,
}: UseJavaExecDraftStateParams) {
  const [codeMode, setCodeMode] = useState<'source' | 'bytecode'>('source');
  const [codeSource, setCodeSource] = useState(DEFAULT_JAVA_SOURCE);
  const [codeSourceFileName, setCodeSourceFileName] = useState('');
  const [parentMode, setParentMode] = useState<JavaExecWorkbenchParentMode>('tccl');
  const [selectedJarIds, setSelectedJarIds] = useState<string[]>([]);
  const [manualJarIds, setManualJarIds] = useState('');
  const [parentLoaderId, setParentLoaderId] = useState('');
  const [objectHandle, setObjectHandle] = useState('');
  const [targetRelease, setTargetRelease] = useState<string>('auto');
  const [timeoutMS, setTimeoutMS] = useState('10000');
  const [methodName, setMethodName] = useState('');
  const [argsText, setArgsText] = useState('');
  const [paramsText, setParamsText] = useState('');

  const [bcEncoding, setBcEncoding] = useState<'b64' | 'hex'>('b64');
  const [bcPayload, setBcPayload] = useState('');
  const [bcFileLabel, setBcFileLabel] = useState('');
  const [bcClassName, setBcClassName] = useState('');
  const [bcHeader, setBcHeader] = useState<ClassHeaderInfo | null>(null);
  const [bcPrefill, setBcPrefill] = useState<{ artifactId: string; className: string } | null>(
    null
  );

  const [jarInvokePrefill, setJarInvokePrefill] = useState<JarInvokePrefill | null>(null);
  const [nativePrefill, setNativePrefill] = useState<NativePanelPrefill | null>(null);
  const [selectedRecipeId, setSelectedRecipeId] = useState('');

  const mountedRef = useRef(true);
  const lastBridgeNonceRef = useRef<number>(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, [siteId]);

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
  }, [bridgeTarget, selectPanel, setErrorBanner, setInfoNotice, t]);

  const hasLiveObjectHandle = codeMode === 'source' && objectHandle.trim().length > 0;
  const effectiveParentMode: JavaExecWorkbenchParentMode =
    parentMode === 'object' && !hasLiveObjectHandle
      ? parentLoaderId.trim()
        ? 'loader'
        : 'tccl'
      : parentMode;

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

  const handleClearObjectHandle = useCallback(() => {
    setObjectHandle('');
    setParentMode((prev) =>
      prev === 'object' ? (parentLoaderId.trim() ? 'loader' : 'tccl') : prev
    );
  }, [parentLoaderId]);

  const loadCodeFile = useCallback(async (file: File, controlsDisabled: boolean) => {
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
  }, []);

  const toggleJarSelection = useCallback((jarId: string) => {
    setSelectedJarIds((prev) =>
      prev.includes(jarId) ? prev.filter((id) => id !== jarId) : [...prev, jarId]
    );
  }, []);

  const inspectSnippetInBytecode = useCallback((snippetArtifact: SnippetHandoffArtifact | null) => {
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
  }, []);

  const handleConstructJarCallInCode = useCallback(
    (jarId: string, className: string) => {
      setCodeMode('source');
      setParentMode('jars');
      setSelectedJarIds([jarId]);
      setManualJarIds('');
      setCodeSource(buildJarCallTemplate(className));
      dispatchUi({ type: 'SET_ENV_OPEN', open: true });
      setInfoNotice(null);
      selectPanel('code');
    },
    [dispatchUi, selectPanel, setInfoNotice]
  );

  const handleApplyRecipe = useCallback(
    (recipeId: string) => {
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
        dispatchUi({ type: 'SET_ENV_OPEN', open: true });
      }
      setErrorBanner(null);
      pushToast(t('je.recipe_applied_toast', { name: t(recipe.nameKey) }), 'info', 2200);
    },
    [dispatchUi, setErrorBanner, t]
  );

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
    [historyEntries, selectPanel, setErrorBanner, setInfoNotice, setNativeSubTab, t]
  );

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

  return {
    codeMode,
    setCodeMode,
    codeSource,
    setCodeSource,
    codeSourceFileName,
    parentMode,
    setParentMode,
    effectiveParentMode,
    selectedJarIds,
    manualJarIds,
    setManualJarIds,
    parentLoaderId,
    setParentLoaderId,
    objectHandle,
    hasLiveObjectHandle,
    targetRelease,
    setTargetRelease,
    timeoutMS,
    setTimeoutMS,
    methodName,
    setMethodName,
    argsText,
    setArgsText,
    paramsText,
    setParamsText,
    bcEncoding,
    setBcEncoding,
    bcPayload,
    setBcPayload,
    bcFileLabel,
    bcClassName,
    setBcClassName,
    setBcHeader,
    bcPrefill,
    setBcPrefill,
    jarInvokePrefill,
    nativePrefill,
    selectedRecipeId,
    resolvedParent,
    effectiveSelectedJarIds,
    parsedParams,
    derivedHeader,
    estimatedBytecodeLen,
    parentSummaryLabel,
    handleClearObjectHandle,
    loadCodeFile,
    toggleJarSelection,
    inspectSnippetInBytecode,
    handleConstructJarCallInCode,
    handleApplyRecipe,
    handleRefillHistory,
  };
}
