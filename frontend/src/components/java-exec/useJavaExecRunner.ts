import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { api, classifyError, formatErrorMessage } from '@/api';
import { usePendingAction } from '@/hooks/usePendingAction';
import type { TranslateFn, useI18n } from '@/lib/i18n';
import type { JavaExecUiParentMode, SnippetHandoffArtifact } from '@/lib/java/javaExecHelpers';
import type {
  JavaBytecodeRunData,
  JavaExecEnvelope,
  JavaExecParentSpec,
  JavaSnippetCompileData,
  JavaSnippetRunData,
} from '@/types';

export type JavaExecWorkbenchParentMode = JavaExecUiParentMode | 'object';

function parseNonEmptyLines(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

interface UseJavaExecRunnerParams {
  siteId: string;
  controlsDisabled: boolean;
  codeSource: string;
  codeSourceFileName: string;
  autoStub: boolean;
  targetRelease: string;
  timeoutMS: string;
  methodName: string;
  argsText: string;
  parsedParams: { params: Record<string, string>; error?: string };
  parentMode: JavaExecWorkbenchParentMode;
  effectiveSelectedJarIds: string[];
  parentLoaderId: string;
  objectHandle: string;
  resolvedParent: {
    spec: JavaExecParentSpec | null;
    error?: 'missing_jar_ids' | 'missing_loader_id';
  };
  bcEncoding: 'b64' | 'hex';
  bcPayload: string;
  bcClassName: string;
  bcPrefill: { artifactId: string; className: string } | null;
  historyFilter: string;
  loadHistory: (filterPanel?: string) => Promise<void>;
  refreshJarHandlesSilent: () => Promise<void>;
  onCacheSummaryChange?: () => void;
  setErrorBanner: (msg: string | null) => void;
  setInfoNotice: (
    notice: { message: string; openJarTab?: boolean; openPluginsTab?: boolean } | null
  ) => void;
  locale: ReturnType<typeof useI18n>['locale'];
  t: TranslateFn;
}

export function useJavaExecRunner({
  siteId,
  controlsDisabled,
  codeSource,
  codeSourceFileName,
  autoStub,
  targetRelease,
  timeoutMS,
  methodName,
  argsText,
  parsedParams,
  parentMode,
  effectiveSelectedJarIds,
  parentLoaderId,
  objectHandle,
  resolvedParent,
  bcEncoding,
  bcPayload,
  bcClassName,
  bcPrefill,
  historyFilter,
  loadHistory,
  refreshJarHandlesSilent,
  onCacheSummaryChange,
  setErrorBanner,
  setInfoNotice,
  locale,
  t,
}: UseJavaExecRunnerParams) {
  const [activeEnvelope, setActiveEnvelope] = useState<JavaExecEnvelope | null>(null);
  const [runningPluginId, setRunningPluginId] = useState<string | null>(null);
  const [runningStartedAt, setRunningStartedAt] = useState<number>(0);
  const [compileResult, setCompileResult] = useState<JavaSnippetCompileData | null>(null);
  const [compiledSourceKey, setCompiledSourceKey] = useState<string>('');
  const [snippetRunResult, setSnippetRunResult] = useState<JavaSnippetRunData | null>(null);
  const [bytecodeRunResult, setBytecodeRunResult] = useState<JavaBytecodeRunData | null>(null);
  const [stagedJarArtifact, setStagedJarArtifact] = useState<SnippetHandoffArtifact | null>(null);
  const mountJarAction = usePendingAction();

  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, [siteId]);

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
      const env = await api.compileJavaSnippet(siteId, {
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
    setErrorBanner,
    setInfoNotice,
    siteId,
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
      const env = await api.runJavaSnippet(siteId, {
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
    setErrorBanner,
    setInfoNotice,
    siteId,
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
      const env = await api.runJavaBytecode(siteId, {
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
    setErrorBanner,
    setInfoNotice,
    siteId,
    timeoutMS,
  ]);

  const handleMountMemoryJar = useCallback(async () => {
    if (controlsDisabled || !codeSource.trim()) return;
    await mountJarAction.run(async () => {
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
        const env = await api.javaExecJARLoad(siteId, {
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
      }
    });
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
    mountJarAction,
    onCacheSummaryChange,
    parentLoaderId,
    parentMode,
    refreshJarHandlesSilent,
    setErrorBanner,
    setInfoNotice,
    siteId,
    snippetArtifact,
    t,
  ]);

  const handleDownloadArtifact = useCallback(
    async (artifact: SnippetHandoffArtifact, className?: string) => {
      try {
        const simple = (className ?? artifact.primaryClass).split('.').pop() || 'snippet';
        const fallback =
          className || artifact.classes.length === 1 ? `${simple}.class` : `${simple}.jar`;
        await api.downloadJavaExecArtifact(siteId, artifact.artifactId, fallback, className);
      } catch (err) {
        setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
      }
    },
    [locale, setErrorBanner, siteId]
  );

  return {
    activeEnvelope,
    setActiveEnvelope,
    runningPluginId,
    runningStartedAt,
    compileResult,
    snippetRunResult,
    bytecodeRunResult,
    stagedJarArtifact,
    snippetArtifact,
    mountingJar: mountJarAction.pending,
    handleCompileSource,
    handleRunSource,
    handleRunBytecode,
    handleMountMemoryJar,
    handleDownloadArtifact,
  };
}
