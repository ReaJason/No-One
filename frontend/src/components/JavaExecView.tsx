import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  CodeIcon,
  Download01Icon,
  FileScriptIcon,
  HistoryIcon,
  Layers01Icon,
  PlayIcon,
  RefreshIcon,
  SparklesIcon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorMessage } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import {
  JavaExecConfirmDialog,
  type JavaExecConfirmState,
} from '@/components/java-exec/JavaExecConfirmDialog';
import { JavaExecJarPanel } from '@/components/java-exec/JavaExecJarPanel';
import { JavaExecJnaPanel } from '@/components/java-exec/JavaExecJnaPanel';
import { JavaExecNativePanel } from '@/components/java-exec/JavaExecNativePanel';
import { PluginLiveRunStatus, PluginRunLogPanel } from '@/components/plugins/PluginRunLogPanel';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';
import {
  bytesToBase64,
  canSendSnippetToBytecode,
  classifyJavaExecSource,
  decodeBase64Header,
  decodeHexHeader,
  formatJavaMajorVersion,
  inspectClassBytesHeader,
  resolveJavaExecInitialAction,
  shouldStageSnippetInJar,
  type ClassHeaderInfo,
  type JavaExecInitialActionKind,
  type SnippetHandoffArtifact,
} from '@/lib/javaExecHelpers';
import type {
  JavaBytecodeRunData,
  JavaExecEnvelope,
  JavaExecHistoryEntry,
  JavaExecPanelId,
  JavaExecProbeData,
  JavaJARHandle,
  JavaSnippetCompileData,
  JavaSnippetRunData,
  Site,
} from '@/types';

interface Props {
  site: Site;
  offlineCachedMode?: boolean;
  initialPanel?: JavaExecPanelId;
  initialAction?: string;
  onPanelChange?: (panel: JavaExecPanelId, action?: string) => void;
  onCacheSummaryChange?: () => void;
}

const DEFAULT_BODY_SNIPPET = `return "user=" + System.getProperty("user.name") + " java=" + System.getProperty("java.version");`;
const DEFAULT_CLASS_SNIPPET = `public class SnippetTask {
    public String toString() {
        return "java=" + System.getProperty("java.version");
    }
}`;

function parseKeyValueLines(raw: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const line of raw.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed) continue;
    const eq = trimmed.indexOf('=');
    if (eq <= 0) continue;
    out[trimmed.slice(0, eq).trim()] = trimmed.slice(eq + 1).trim();
  }
  return out;
}

function parseNonEmptyLines(raw: string): string[] {
  return raw
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

const PANEL_ITEMS: Array<{
  id: JavaExecPanelId;
  labelKey:
    | 'je.panel_bytecode'
    | 'je.panel_snippet'
    | 'je.panel_jna'
    | 'je.panel_jar'
    | 'je.panel_native'
    | 'je.panel_history';
  icon: typeof CodeIcon;
}> = [
  { id: 'bytecode', labelKey: 'je.panel_bytecode', icon: CodeIcon },
  { id: 'snippet', labelKey: 'je.panel_snippet', icon: FileScriptIcon },
  { id: 'jna', labelKey: 'je.panel_jna', icon: SparklesIcon },
  { id: 'jar', labelKey: 'je.panel_jar', icon: Layers01Icon },
  { id: 'native', labelKey: 'je.panel_native', icon: Wrench01Icon },
  { id: 'history', labelKey: 'je.panel_history', icon: HistoryIcon },
];

export const JavaExecView: React.FC<Props> = ({
  site,
  offlineCachedMode = false,
  initialPanel = 'bytecode',
  initialAction,
  onPanelChange,
  onCacheSummaryChange,
}) => {
  const { t, locale } = useI18n();
  const [panel, setPanel] = useState<JavaExecPanelId>(initialPanel);
  const [probeData, setProbeData] = useState<JavaExecProbeData | null>(null);
  const [probing, setProbing] = useState(false);
  const [errorBanner, setErrorBanner] = useState<string | null>(null);

  // Unified envelope & live run status
  const [activeEnvelope, setActiveEnvelope] = useState<JavaExecEnvelope | null>(null);
  const [runningPluginId, setRunningPluginId] = useState<string | null>(null);
  const [runningStartedAt, setRunningStartedAt] = useState<number>(0);
  const [jarHandles, setJarHandles] = useState<JavaJARHandle[]>([]);
  const [confirmState, setConfirmState] = useState<JavaExecConfirmState | null>(null);
  const [jarBusy, setJarBusy] = useState(false);
  const [jnaBusy, setJnaBusy] = useState(false);
  const [nativeBusy, setNativeBusy] = useState(false);
  const [pendingSubAction, setPendingSubAction] = useState<Exclude<
    JavaExecInitialActionKind,
    'probe'
  > | null>(null);

  // Bytecode panel state
  const [bcEncoding, setBcEncoding] = useState<'b64' | 'hex'>('b64');
  const [bcPayload, setBcPayload] = useState('');
  const [bcFileLabel, setBcFileLabel] = useState('');
  const [bcClassName, setBcClassName] = useState('');
  const [bcMethod, setBcMethod] = useState('run');
  const [bcArgs, setBcArgs] = useState('');
  const [bcParentKind, setBcParentKind] = useState<'tccl' | 'jdk_only' | 'jar'>('tccl');
  const [bcParentJarId, setBcParentJarId] = useState('');
  const [bcTimeoutMS, setBcTimeoutMS] = useState('30000');
  const [bcHeader, setBcHeader] = useState<ClassHeaderInfo | null>(null);
  const [bcResult, setBcResult] = useState<JavaBytecodeRunData | null>(null);
  const [bcPrefill, setBcPrefill] = useState<{ artifactId: string; className: string } | null>(
    null
  );

  // Snippet panel state
  const [snMode, setSnMode] = useState<'body' | 'class'>('body');
  const [snImports, setSnImports] = useState('');
  const [snBody, setSnBody] = useState(DEFAULT_BODY_SNIPPET);
  const [snSource, setSnSource] = useState(DEFAULT_CLASS_SNIPPET);
  const [snTargetRelease, setSnTargetRelease] = useState<string>('auto');
  const [snParentKind, setSnParentKind] = useState<'tccl' | 'jdk_only' | 'jar'>('tccl');
  const [snParentJarId, setSnParentJarId] = useState('');
  const [snArgs, setSnArgs] = useState('');
  const [snParams, setSnParams] = useState('');
  const [snTimeoutMS, setSnTimeoutMS] = useState('10000');
  const [snAllowDefaultToString, setSnAllowDefaultToString] = useState(false);
  const [snCompileResult, setSnCompileResult] = useState<JavaSnippetCompileData | null>(null);
  const [snRunResult, setSnRunResult] = useState<JavaSnippetRunData | null>(null);
  const [stagedJarArtifact, setStagedJarArtifact] = useState<SnippetHandoffArtifact | null>(null);

  // History panel state
  const [historyFilter, setHistoryFilter] = useState<string>('all');
  const [historyEntries, setHistoryEntries] = useState<JavaExecHistoryEntry[]>([]);
  const [historyLoading, setHistoryLoading] = useState(false);
  const [selectedHistoryId, setSelectedHistoryId] = useState<string | null>(null);

  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const selectPanel = useCallback(
    (next: JavaExecPanelId, action?: string) => {
      setPanel(next);
      onPanelChange?.(next, action);
    },
    [onPanelChange]
  );

  useEffect(() => {
    if (initialPanel && initialPanel !== panel) {
      setPanel(initialPanel);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [initialPanel]);

  const loadHistory = useCallback(
    async (filterPanel = historyFilter) => {
      setHistoryLoading(true);
      try {
        const res = await api.listJavaExecHistory(site.id, {
          limit: 100,
          panel: filterPanel,
          includeResponse: 'all',
        });
        if (!mountedRef.current) return;
        setHistoryEntries(res.entries ?? []);
        if (filterPanel === 'all' && !probeData) {
          const latestProbe = (res.entries ?? []).find(
            (e) => e.panel === 'probe' && e.status === 'ok' && e.response?.data
          );
          if (latestProbe?.response?.data) {
            setProbeData(latestProbe.response.data as JavaExecProbeData);
          }
        }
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
    [historyFilter, locale, probeData, site.id]
  );

  useEffect(() => {
    void loadHistory(historyFilter);
  }, [historyFilter, loadHistory]);

  const handlePanelEnvelope = useCallback(
    (env: JavaExecEnvelope) => {
      setActiveEnvelope(env);
      onCacheSummaryChange?.();
      void loadHistory(historyFilter);
    },
    [historyFilter, loadHistory, onCacheSummaryChange]
  );

  const isBusy = Boolean(runningPluginId) || probing || jarBusy || jnaBusy || nativeBusy;
  const controlsDisabled = offlineCachedMode || isBusy;

  const handleProbe = useCallback(async () => {
    if (controlsDisabled) return;
    setErrorBanner(null);
    setProbing(true);
    setRunningPluginId('java.code_exec.host');
    setRunningStartedAt(Date.now());
    try {
      const env = await api.probeJavaExec(site.id);
      if (!mountedRef.current) return;
      setActiveEnvelope(env);
      if (env.status === 'ok' && env.data) {
        setProbeData(env.data);
      } else if (env.error_message) {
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
        setProbing(false);
        setRunningPluginId(null);
      }
    }
  }, [controlsDisabled, historyFilter, loadHistory, locale, onCacheSummaryChange, site.id]);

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

  const handleBytecodeFileChange = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    const buf = new Uint8Array(await file.arrayBuffer());
    setBcEncoding('b64');
    setBcPayload(bytesToBase64(buf));
    setBcHeader(inspectClassBytesHeader(buf));
    setBcFileLabel(`${file.name} (${formatBytes(buf.byteLength)})`);
    setBcPrefill(null);
  };

  const handleRunBytecode = async (e: React.FormEvent) => {
    e.preventDefault();
    if (controlsDisabled) return;
    if (!bcPayload.trim() && !bcPrefill?.artifactId) return;
    setErrorBanner(null);
    setRunningPluginId('java.bytecode');
    setRunningStartedAt(Date.now());
    try {
      const timeoutVal = Number.parseInt(bcTimeoutMS, 10);
      const env = await api.runJavaBytecode(site.id, {
        class_bytes_b64: bcEncoding === 'b64' && bcPayload.trim() ? bcPayload.trim() : undefined,
        class_bytes_hex: bcEncoding === 'hex' && bcPayload.trim() ? bcPayload.trim() : undefined,
        artifact_id: !bcPayload.trim() && bcPrefill ? bcPrefill.artifactId : undefined,
        artifact_class_name: !bcPayload.trim() && bcPrefill ? bcPrefill.className : undefined,
        class_name: bcClassName.trim() || undefined,
        method: bcMethod.trim() || 'run',
        args: bcArgs.length > 0 ? bcArgs : undefined,
        parent:
          bcParentKind === 'jar'
            ? { kind: 'jar', jar_id: bcParentJarId.trim() }
            : { kind: bcParentKind },
        timeout_ms: Number.isFinite(timeoutVal) && timeoutVal > 0 ? timeoutVal : undefined,
      });
      if (!mountedRef.current) return;
      setActiveEnvelope(env);
      setBcResult(env.data ?? null);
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
  };

  const snippetArtifact = useMemo<SnippetHandoffArtifact | null>(() => {
    const c = snRunResult?.compile ?? snCompileResult;
    if (!c || !c.artifact_id || c.classes.length === 0) return null;
    const single = c.classes.length === 1 ? c.classes[0].class_bytes_b64 : undefined;
    return {
      artifactId: c.artifact_id,
      primaryClass: c.primary_class ?? c.classes[0].class_name,
      targetRelease: c.target_release,
      classes: c.classes,
      singleClassBytesB64: single,
    };
  }, [snCompileResult, snRunResult]);

  const handleCompileSnippet = async () => {
    if (controlsDisabled) return;
    setErrorBanner(null);
    setRunningPluginId('java.snippet');
    setRunningStartedAt(Date.now());
    try {
      const targetRel = snTargetRelease === 'auto' ? 0 : Number.parseInt(snTargetRelease, 10) || 0;
      const env = await api.compileJavaSnippet(site.id, {
        template: snMode,
        imports: snMode === 'body' ? parseNonEmptyLines(snImports) : undefined,
        body: snMode === 'body' ? snBody : undefined,
        source: snMode === 'class' ? snSource : undefined,
        target_release: targetRel > 0 ? targetRel : undefined,
        parent_jar_id: snParentKind === 'jar' ? snParentJarId.trim() : undefined,
      });
      if (!mountedRef.current) return;
      setActiveEnvelope(env);
      setSnCompileResult(env.data ?? null);
      setSnRunResult(null);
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
  };

  const handleRunSnippet = async () => {
    if (controlsDisabled) return;
    setErrorBanner(null);
    setRunningPluginId('java.snippet');
    setRunningStartedAt(Date.now());
    try {
      const targetRel = snTargetRelease === 'auto' ? 0 : Number.parseInt(snTargetRelease, 10) || 0;
      const timeoutVal = Number.parseInt(snTimeoutMS, 10);
      const env = await api.runJavaSnippet(site.id, {
        template: snMode,
        imports: snMode === 'body' ? parseNonEmptyLines(snImports) : undefined,
        body: snMode === 'body' ? snBody : undefined,
        source: snMode === 'class' ? snSource : undefined,
        args: parseNonEmptyLines(snArgs),
        params: parseKeyValueLines(snParams),
        parent:
          snParentKind === 'jar'
            ? { kind: 'jar', jar_id: snParentJarId.trim() }
            : { kind: snParentKind },
        target_release: targetRel > 0 ? targetRel : undefined,
        allow_default_to_string: snAllowDefaultToString,
        timeout_ms: Number.isFinite(timeoutVal) && timeoutVal > 0 ? timeoutVal : undefined,
      });
      if (!mountedRef.current) return;
      setActiveEnvelope(env);
      setSnRunResult(env.data ?? null);
      setSnCompileResult(env.data?.compile ?? null);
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
  };

  const handleDownloadArtifact = async (artifact: SnippetHandoffArtifact) => {
    try {
      const simple = artifact.primaryClass.split('.').pop() || 'snippet';
      const fallback = artifact.classes.length > 1 ? `${simple}.jar` : `${simple}.class`;
      await api.downloadJavaExecArtifact(site.id, artifact.artifactId, fallback);
    } catch (err) {
      setErrorBanner(formatErrorMessage(classifyError(err, locale), locale));
    }
  };

  const handleSendToBytecode = () => {
    if (!snippetArtifact || !canSendSnippetToBytecode(snippetArtifact)) return;
    setBcEncoding('b64');
    setBcPayload(snippetArtifact.singleClassBytesB64 ?? '');
    setBcHeader(null);
    setBcClassName(snippetArtifact.primaryClass);
    setBcMethod('toString');
    setBcFileLabel(`${snippetArtifact.primaryClass}.class`);
    setBcPrefill({
      artifactId: snippetArtifact.artifactId,
      className: snippetArtifact.primaryClass,
    });
    selectPanel('bytecode');
  };

  const handleStageInJar = () => {
    if (!snippetArtifact || !shouldStageSnippetInJar(snippetArtifact)) return;
    setStagedJarArtifact(snippetArtifact);
    selectPanel('jar');
  };

  const clearPendingSubAction = useCallback(() => {
    setPendingSubAction(null);
  }, []);

  const activeCompile = snRunResult?.compile ?? snCompileResult;
  const recommendedRel = probeData?.recommended_target_release ?? 8;
  const selectedHistory = useMemo(
    () => historyEntries.find((e) => e.id === selectedHistoryId) ?? historyEntries[0] ?? null,
    [historyEntries, selectedHistoryId]
  );

  // Consume one-shot initial action hint and immediately clean the URL query param
  const actionHandledRef = useRef(false);
  useEffect(() => {
    if (!initialAction) {
      actionHandledRef.current = false;
      return;
    }
    if (actionHandledRef.current) return;
    actionHandledRef.current = true;

    const resolved = resolveJavaExecInitialAction(panel, initialAction);
    if (resolved.targetPanel !== panel) {
      setPanel(resolved.targetPanel);
    }
    onPanelChange?.(resolved.targetPanel, undefined);

    if (offlineCachedMode || !resolved.kind) return;
    if (resolved.kind === 'probe') {
      void handleProbe();
    } else {
      setPendingSubAction(resolved.kind);
    }
  }, [handleProbe, initialAction, offlineCachedMode, onPanelChange, panel]);

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col gap-3 p-4" data-testid="java-exec-view">
      {/* Top Runtime Summary Bar */}
      <section className="flex flex-col gap-2 rounded-xl border border-border bg-card p-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <h2 className="text-sm font-semibold text-foreground">{t('je.title')}</h2>
            {probeData?.java_version ? (
              <Badge variant="secondary" className="font-mono text-2xs">
                <span className="truncate">
                  {t('je.java_ver_badge', {
                    version: probeData.java_version,
                    major: String(probeData.class_major || '?'),
                  })}
                </span>
              </Badge>
            ) : (
              <Badge variant="outline" className="text-2xs">
                <span className="truncate">{t('je.not_probed')}</span>
              </Badge>
            )}
            {probeData?.os_name && (
              <Badge variant="outline" className="font-mono text-2xs">
                <span className="truncate">
                  {probeData.os_name}/{probeData.os_arch}
                  {probeData.bits ? ` (${t('je.arch_bits', { bits: probeData.bits })})` : ''}
                </span>
              </Badge>
            )}
            {probeData && (
              <Badge
                variant={probeData.compiler.available ? 'secondary' : 'destructive'}
                className="text-2xs"
              >
                <span className="truncate">
                  {probeData.compiler.available
                    ? t('je.compiler_ready', { engine: probeData.compiler.engine.toUpperCase() })
                    : t('je.compiler_unavailable')}
                </span>
              </Badge>
            )}
            {probeData && (
              <>
                <Badge
                  variant="outline"
                  className="font-mono text-2xs"
                  data-testid="java-exec-summary-host"
                >
                  <span className="truncate">
                    {t('je.summary_host')}: {probeData.host_id || '-'}
                  </span>
                </Badge>
                <Badge
                  variant="outline"
                  className="font-mono text-2xs"
                  data-testid="java-exec-summary-jna"
                >
                  <span className="truncate">
                    {t('je.summary_jna')}: {probeData.jna_status || '-'}
                  </span>
                </Badge>
                <Badge
                  variant="secondary"
                  className="text-2xs"
                  data-testid="java-exec-summary-jars"
                >
                  <span className="truncate">
                    {t('je.summary_jars')}:{' '}
                    {String(Math.max(probeData.active_jars, jarHandles.length))}
                  </span>
                </Badge>
                <Badge
                  variant="outline"
                  className="font-mono text-2xs"
                  data-testid="java-exec-summary-uploads"
                >
                  <span className="truncate">
                    {t('je.summary_uploads')}: {String(probeData.active_uploads)}
                  </span>
                </Badge>
                <Badge
                  variant={probeData.helper_available ? 'secondary' : 'outline'}
                  className="text-2xs"
                  data-testid="java-exec-summary-helper"
                >
                  <span className="truncate">
                    {t('je.summary_helper')}:{' '}
                    {probeData.helper_available ? t('je.helper_ready') : t('je.helper_na')}
                  </span>
                </Badge>
              </>
            )}
            {(probeData?.staging_noexec === '1' || probeData?.staging_noexec === 'true') && (
              <Badge
                variant="destructive"
                className="text-2xs"
                data-testid="java-exec-summary-noexec"
              >
                <span className="truncate">{t('je.noexec_warning')}</span>
              </Badge>
            )}
          </div>
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={controlsDisabled}
              onClick={handleProbe}
              data-testid="java-exec-probe-btn"
            >
              {probing ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              )}
              {probing ? t('je.probing') : t('je.probe_btn')}
            </Button>
          </div>
        </div>
        {offlineCachedMode && (
          <div
            data-testid="java-exec-offline-banner"
            className="flex items-center gap-2 rounded-md border border-border bg-muted/50 px-3 py-2 text-xs text-muted-foreground"
          >
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4 shrink-0" />
            <span>{t('je.cached_readonly')}</span>
          </div>
        )}
        {probeData?.tmp_dir && (
          <div className="flex flex-wrap items-center gap-4 font-mono text-2xs text-muted-foreground">
            <span>{t('je.meta_tmpdir', { path: probeData.tmp_dir })}</span>
            {probeData.staging_dir && (
              <span>
                {t('je.meta_staging', {
                  path: probeData.staging_dir,
                  mode: probeData.staging_writable ? t('je.meta_mode_rw') : t('je.meta_mode_ro'),
                })}
              </span>
            )}
            {probeData.host_id && <span>{t('je.meta_host', { id: probeData.host_id })}</span>}
          </div>
        )}
      </section>

      {errorBanner && (
        <div
          role="alert"
          data-testid="java-exec-error-banner"
          className="flex items-start justify-between gap-2 rounded-lg border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive"
        >
          <span className="break-words">{errorBanner}</span>
          <Button
            size="xs"
            variant="ghost"
            aria-label={t('je.dismiss_error')}
            onClick={() => setErrorBanner(null)}
            className="shrink-0"
          >
            {t('je.dismiss_error')}
          </Button>
        </div>
      )}

      {/* Main Split Workbench */}
      <div className="flex min-h-0 flex-1 flex-col gap-3 md:flex-row">
        {/* Secondary Sidebar */}
        <aside
          aria-label={t('je.title')}
          className="flex shrink-0 flex-row gap-1 rounded-xl border border-border bg-card p-2 md:w-44 md:flex-col"
        >
          <ScrollArea
            orientation="horizontal"
            variant="compact"
            className="min-w-0 flex-1 md:hidden"
            viewportClassName="flex flex-row gap-1"
          >
            {PANEL_ITEMS.map((item) => {
              const active = panel === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  data-testid={`java-exec-mobile-panel-${item.id}`}
                  aria-current={active ? 'page' : undefined}
                  onClick={() => selectPanel(item.id)}
                  className={cn(
                    'flex shrink-0 items-center gap-2 rounded-lg px-3 py-2 text-start text-xs font-medium transition-colors',
                    active ? 'bg-primary text-primary-foreground' : 'text-foreground hover:bg-muted'
                  )}
                >
                  <HugeiconsIcon icon={item.icon} strokeWidth={2} className="size-4 shrink-0" />
                  <span className="truncate">{t(item.labelKey)}</span>
                </button>
              );
            })}
          </ScrollArea>
          <div className="hidden md:flex md:flex-col md:gap-1">
            {PANEL_ITEMS.map((item) => {
              const active = panel === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  data-testid={`java-exec-panel-${item.id}`}
                  aria-current={active ? 'page' : undefined}
                  onClick={() => selectPanel(item.id)}
                  className={cn(
                    'flex items-center gap-2 rounded-lg px-3 py-2 text-start text-xs font-medium transition-colors',
                    active ? 'bg-primary text-primary-foreground' : 'text-foreground hover:bg-muted'
                  )}
                >
                  <HugeiconsIcon icon={item.icon} strokeWidth={2} className="size-4 shrink-0" />
                  <span className="min-w-0 flex-1 truncate">{t(item.labelKey)}</span>
                </button>
              );
            })}
          </div>
        </aside>

        {/* Active Panel Content */}
        <ScrollArea className="min-h-0 min-w-0 flex-1" viewportClassName="flex flex-col gap-3 pb-4">
          {runningPluginId && (
            <PluginLiveRunStatus pluginId={runningPluginId} startedAtMs={runningStartedAt} />
          )}

          {/* BYTECODE PANEL */}
          {panel === 'bytecode' && (
            <form
              onSubmit={handleRunBytecode}
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
              data-testid="java-exec-bytecode-form"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h3 className="text-sm font-semibold text-foreground">
                    {t('je.bytecode_heading', { label: t('je.panel_bytecode') })}
                  </h3>
                  <p className="text-xs text-muted-foreground">{t('je.bytecode_desc')}</p>
                </div>
                {estimatedBytecodeLen > 512 * 1024 && (
                  <Badge variant="secondary" className="font-mono text-2xs">
                    <span className="truncate">
                      {t('je.chunked_badge', { size: formatBytes(estimatedBytecodeLen) })}
                    </span>
                  </Badge>
                )}
              </div>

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

              <FieldGroup>
                <Field>
                  <FieldLabel htmlFor="je-bc-file">{t('je.class_file')}</FieldLabel>
                  <Input
                    id="je-bc-file"
                    size="sm"
                    type="file"
                    accept=".class"
                    disabled={controlsDisabled}
                    onChange={handleBytecodeFileChange}
                    data-testid="java-exec-bytecode-file"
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
                  <div className="flex items-center justify-between gap-2">
                    <FieldLabel htmlFor="je-bc-payload">{t('je.class_bytes')}</FieldLabel>
                    <SegmentedControl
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
                    rows={4}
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
                </Field>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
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
                  <Field>
                    <FieldLabel htmlFor="je-bc-method">{t('je.method_name')}</FieldLabel>
                    <Input
                      id="je-bc-method"
                      size="sm"
                      className="font-mono"
                      disabled={controlsDisabled}
                      value={bcMethod}
                      onChange={(e) => setBcMethod(e.target.value)}
                      placeholder={t('je.method_ph')}
                    />
                  </Field>
                </div>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel>{t('je.parent_loader')}</FieldLabel>
                    <SegmentedControl
                      disabled={controlsDisabled}
                      value={bcParentKind}
                      onValueChange={(v) =>
                        setBcParentKind(
                          v === 'jdk_only' ? 'jdk_only' : v === 'jar' ? 'jar' : 'tccl'
                        )
                      }
                    >
                      <SegmentedControlItem value="tccl">
                        {t('je.parent_tccl')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="jdk_only">
                        {t('je.parent_jdk_only')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="jar">
                        {t('je.parent_jar_short')}
                      </SegmentedControlItem>
                    </SegmentedControl>
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="je-bc-timeout">{t('je.timeout_ms')}</FieldLabel>
                    <Input
                      id="je-bc-timeout"
                      size="sm"
                      className="font-mono"
                      disabled={controlsDisabled}
                      value={bcTimeoutMS}
                      onChange={(e) => setBcTimeoutMS(e.target.value)}
                    />
                  </Field>
                </div>

                {bcParentKind === 'jar' && (
                  <Field>
                    <FieldLabel htmlFor="je-bc-parent-jar">
                      {t('je.parent_jar_id_label')}
                    </FieldLabel>
                    <Input
                      id="je-bc-parent-jar"
                      size="sm"
                      className="font-mono"
                      list="je-bc-parent-jar-options"
                      disabled={controlsDisabled}
                      value={bcParentJarId}
                      onChange={(e) => setBcParentJarId(e.target.value)}
                      placeholder={t('je.jar_parent_id_ph')}
                      aria-label={t('je.parent_jar_id_label')}
                      data-testid="java-exec-bytecode-parent-jar"
                    />
                    <datalist id="je-bc-parent-jar-options">
                      {jarHandles.map((h) => (
                        <option key={h.jar_id} value={h.jar_id} />
                      ))}
                    </datalist>
                    <FieldDescription>{t('je.bytecode_parent_jar_note')}</FieldDescription>
                  </Field>
                )}

                <Field>
                  <FieldLabel htmlFor="je-bc-args">{t('je.method_args')}</FieldLabel>
                  <Textarea
                    id="je-bc-args"
                    rows={2}
                    className="font-mono text-xs"
                    disabled={controlsDisabled}
                    value={bcArgs}
                    onChange={(e) => setBcArgs(e.target.value)}
                  />
                </Field>
              </FieldGroup>

              <div className="flex justify-end">
                <Button
                  type="submit"
                  size="sm"
                  disabled={
                    controlsDisabled ||
                    (!bcPayload.trim() && !bcPrefill?.artifactId) ||
                    (bcParentKind === 'jar' && !bcParentJarId.trim())
                  }
                  data-testid="java-exec-bytecode-run-btn"
                >
                  <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                  {runningPluginId === 'java.bytecode' ? t('je.running') : t('je.run_bytecode')}
                </Button>
              </div>

              {bcResult && (
                <div
                  className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3 text-xs"
                  data-testid="java-exec-bytecode-result"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-semibold text-foreground">{t('je.result_title')}</span>
                    {bcResult.class_name && (
                      <code className="font-mono text-2xs text-muted-foreground">
                        {bcResult.class_name}#{bcResult.method}
                      </code>
                    )}
                    {bcResult.parent_kind && (
                      <Badge variant="outline" className="font-mono text-3xs">
                        {bcResult.parent_kind}
                      </Badge>
                    )}
                    {bcResult.chunked_upload && (
                      <Badge variant="secondary" className="text-3xs">
                        {t('je.chunked_label')}
                      </Badge>
                    )}
                    {bcResult.truncated && (
                      <Badge variant="destructive" className="text-3xs">
                        {t('je.truncated_badge')}
                      </Badge>
                    )}
                  </div>
                  {bcResult.result !== undefined && bcResult.result !== '' && (
                    <pre className="whitespace-pre-wrap break-all rounded-md bg-background p-2 font-mono text-xs text-foreground">
                      {bcResult.result}
                    </pre>
                  )}
                  {(bcResult.exception_class || bcResult.stack_trace) && (
                    <div className="flex flex-col gap-1">
                      <span className="font-semibold text-destructive">
                        {t('je.exception_title')}: {bcResult.exception_class}{' '}
                        {bcResult.exception_message}
                      </span>
                      {bcResult.stack_trace && (
                        <ScrollArea
                          variant="compact"
                          className="max-h-64 rounded-md bg-destructive/5"
                          viewportClassName="p-2"
                        >
                          <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-destructive">
                            {bcResult.stack_trace}
                          </pre>
                        </ScrollArea>
                      )}
                    </div>
                  )}
                </div>
              )}
            </form>
          )}

          {/* SNIPPET PANEL */}
          {panel === 'snippet' && (
            <section
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
              data-testid="java-exec-snippet-panel"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h3 className="text-sm font-semibold text-foreground">
                    {t('je.snippet_heading', { label: t('je.panel_snippet') })}
                  </h3>
                  <p className="text-xs text-muted-foreground">{t('je.snippet_desc')}</p>
                </div>
                <SegmentedControl
                  disabled={controlsDisabled}
                  value={snMode}
                  onValueChange={(v) => setSnMode(v === 'class' ? 'class' : 'body')}
                >
                  <SegmentedControlItem value="body" data-testid="java-exec-snippet-mode-body">
                    {t('je.snippet_mode_body')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="class" data-testid="java-exec-snippet-mode-class">
                    {t('je.snippet_mode_class')}
                  </SegmentedControlItem>
                </SegmentedControl>
              </div>

              <FieldGroup>
                {snMode === 'body' && (
                  <Field>
                    <FieldLabel htmlFor="je-sn-imports">{t('je.snippet_imports')}</FieldLabel>
                    <Textarea
                      id="je-sn-imports"
                      rows={2}
                      className="font-mono text-xs"
                      disabled={controlsDisabled}
                      value={snImports}
                      onChange={(e) => setSnImports(e.target.value)}
                      placeholder="java.util.Properties"
                    />
                  </Field>
                )}

                <Field>
                  <FieldLabel htmlFor="je-sn-editor">
                    {snMode === 'body' ? t('je.snippet_body') : t('je.snippet_source')}
                  </FieldLabel>
                  <Textarea
                    id="je-sn-editor"
                    rows={8}
                    className="font-mono text-xs"
                    disabled={controlsDisabled}
                    value={snMode === 'body' ? snBody : snSource}
                    onChange={(e) =>
                      snMode === 'body' ? setSnBody(e.target.value) : setSnSource(e.target.value)
                    }
                    data-testid="java-exec-snippet-editor"
                  />
                </Field>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                  <Field>
                    <FieldLabel htmlFor="je-sn-release">{t('je.target_release')}</FieldLabel>
                    <NativeSelect
                      id="je-sn-release"
                      size="sm"
                      className="w-full font-mono"
                      data-testid="java-exec-snippet-target-release"
                      disabled={controlsDisabled}
                      value={snTargetRelease}
                      onChange={(e) => setSnTargetRelease(e.target.value)}
                    >
                      <NativeSelectOption value="auto">
                        {t('je.target_auto', { release: String(recommendedRel) })}
                      </NativeSelectOption>
                      {[5, 6, 7, 8, 11, 17, 21].map((rel) => (
                        <NativeSelectOption key={rel} value={String(rel)}>
                          {t('je.java_release_option', { release: String(rel) })}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                  </Field>
                  <Field>
                    <FieldLabel>{t('je.parent_loader')}</FieldLabel>
                    <SegmentedControl
                      disabled={controlsDisabled}
                      value={snParentKind}
                      onValueChange={(v) =>
                        setSnParentKind(
                          v === 'jdk_only' ? 'jdk_only' : v === 'jar' ? 'jar' : 'tccl'
                        )
                      }
                    >
                      <SegmentedControlItem value="tccl">
                        {t('je.parent_tccl')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="jdk_only">
                        {t('je.parent_jdk_only')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="jar">
                        {t('je.parent_jar_short')}
                      </SegmentedControlItem>
                    </SegmentedControl>
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="je-sn-timeout">{t('je.timeout_ms')}</FieldLabel>
                    <Input
                      id="je-sn-timeout"
                      size="sm"
                      className="font-mono"
                      disabled={controlsDisabled}
                      value={snTimeoutMS}
                      onChange={(e) => setSnTimeoutMS(e.target.value)}
                    />
                  </Field>
                </div>

                {snParentKind === 'jar' && (
                  <Field>
                    <FieldLabel htmlFor="je-sn-parent-jar">
                      {t('je.parent_jar_id_label')}
                    </FieldLabel>
                    <Input
                      id="je-sn-parent-jar"
                      size="sm"
                      className="font-mono"
                      list="je-sn-parent-jar-options"
                      disabled={controlsDisabled}
                      value={snParentJarId}
                      onChange={(e) => setSnParentJarId(e.target.value)}
                      placeholder={t('je.jar_parent_id_ph')}
                      aria-label={t('je.parent_jar_id_label')}
                      data-testid="java-exec-snippet-parent-jar"
                    />
                    <datalist id="je-sn-parent-jar-options">
                      {jarHandles.map((h) => (
                        <option key={h.jar_id} value={h.jar_id} />
                      ))}
                    </datalist>
                  </Field>
                )}

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="je-sn-args">{t('je.snippet_args')}</FieldLabel>
                    <Textarea
                      id="je-sn-args"
                      rows={2}
                      className="font-mono text-xs"
                      disabled={controlsDisabled}
                      value={snArgs}
                      onChange={(e) => setSnArgs(e.target.value)}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="je-sn-params">{t('je.snippet_params')}</FieldLabel>
                    <Textarea
                      id="je-sn-params"
                      rows={2}
                      className="font-mono text-xs"
                      disabled={controlsDisabled}
                      value={snParams}
                      onChange={(e) => setSnParams(e.target.value)}
                      placeholder={t('je.params_ph')}
                    />
                  </Field>
                </div>
              </FieldGroup>

              <div className="flex flex-wrap items-center justify-between gap-2">
                <label className="flex items-center gap-2 text-xs text-muted-foreground">
                  <Switch
                    checked={snAllowDefaultToString}
                    onCheckedChange={setSnAllowDefaultToString}
                    disabled={controlsDisabled}
                  />
                  <span>{t('je.allow_default_tostring')}</span>
                </label>
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={
                      controlsDisabled ||
                      (snMode === 'body' ? !snBody.trim() : !snSource.trim()) ||
                      (snParentKind === 'jar' && !snParentJarId.trim())
                    }
                    onClick={handleCompileSnippet}
                    data-testid="java-exec-snippet-compile-btn"
                  >
                    {t('je.compile_only')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    disabled={
                      controlsDisabled ||
                      (snMode === 'body' ? !snBody.trim() : !snSource.trim()) ||
                      (snParentKind === 'jar' && !snParentJarId.trim())
                    }
                    onClick={handleRunSnippet}
                    data-testid="java-exec-snippet-run-btn"
                  >
                    <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                    {runningPluginId === 'java.snippet' ? t('je.running') : t('je.compile_and_run')}
                  </Button>
                </div>
              </div>

              {/* Compile Metadata & Handoff */}
              {activeCompile && (
                <div
                  className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3 text-xs"
                  data-testid="java-exec-snippet-compile-info"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <Badge variant="outline" className="font-mono text-3xs">
                        {t('je.ecj_target_badge', {
                          release: String(activeCompile.target_release),
                        })}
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
                          onClick={() => handleDownloadArtifact(snippetArtifact)}
                          data-testid="java-exec-snippet-download-btn"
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
                            onClick={handleSendToBytecode}
                            data-testid="java-exec-send-to-bytecode-btn"
                          >
                            {t('je.send_to_bytecode')}
                          </Button>
                        )}
                        {shouldStageSnippetInJar(snippetArtifact) && (
                          <Button
                            type="button"
                            size="xs"
                            variant="secondary"
                            disabled={controlsDisabled}
                            onClick={handleStageInJar}
                            data-testid="java-exec-stage-jar-btn"
                          >
                            {t('je.stage_in_jar')}
                          </Button>
                        )}
                      </div>
                    )}
                  </div>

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
                                ? 'bg-destructive/10 text-destructive'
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

              {/* Snippet Execution Result */}
              {snRunResult && (
                <div
                  className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3 text-xs"
                  data-testid="java-exec-snippet-result"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-semibold text-foreground">{t('je.result_title')}</span>
                    {snRunResult.class_name && (
                      <code className="font-mono text-2xs text-muted-foreground">
                        {snRunResult.class_name}
                      </code>
                    )}
                    {snRunResult.timed_out && (
                      <Badge variant="destructive" className="text-3xs">
                        {t('je.timed_out_badge')}
                      </Badge>
                    )}
                    {snRunResult.truncated && (
                      <Badge variant="destructive" className="text-3xs">
                        {t('je.truncated_badge')}
                      </Badge>
                    )}
                  </div>
                  {snRunResult.result !== undefined && snRunResult.result !== '' && (
                    <pre className="whitespace-pre-wrap break-all rounded-md bg-background p-2 font-mono text-xs text-foreground">
                      {snRunResult.result}
                    </pre>
                  )}
                  {snRunResult.buffered_output && (
                    <div className="flex flex-col gap-1">
                      <span className="text-2xs font-medium text-muted-foreground">
                        {t('je.buffered_output')}
                      </span>
                      <pre className="whitespace-pre-wrap break-all rounded-md bg-background p-2 font-mono text-xs text-foreground">
                        {snRunResult.buffered_output}
                      </pre>
                    </div>
                  )}
                  {(snRunResult.exception_class || snRunResult.stack_trace) && (
                    <div className="flex flex-col gap-1">
                      <span className="font-semibold text-destructive">
                        {t('je.exception_title')}: {snRunResult.exception_class}{' '}
                        {snRunResult.exception_message}
                      </span>
                      {snRunResult.stack_trace && (
                        <ScrollArea
                          variant="compact"
                          className="max-h-64 rounded-md bg-destructive/5"
                          viewportClassName="p-2"
                        >
                          <pre className="whitespace-pre-wrap break-all font-mono text-2xs text-destructive">
                            {snRunResult.stack_trace}
                          </pre>
                        </ScrollArea>
                      )}
                    </div>
                  )}
                </div>
              )}
            </section>
          )}

          {/* JNA PANEL */}
          {panel === 'jna' && (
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
          )}

          {/* JAR PANEL */}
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
              onBusyChange={setJarBusy}
              initialAction={pendingSubAction === 'jar_list' ? 'jar_list' : undefined}
              onInitialActionHandled={clearPendingSubAction}
            />
          )}

          {/* NATIVE PANEL */}
          {panel === 'native' && (
            <JavaExecNativePanel
              siteId={site.id}
              offlineCachedMode={offlineCachedMode}
              probeData={probeData}
              onEnvelope={handlePanelEnvelope}
              onError={setErrorBanner}
              onRequestConfirm={setConfirmState}
              onBusyChange={setNativeBusy}
              initialAction={pendingSubAction === 'native_probe' ? 'native_probe' : undefined}
              onInitialActionHandled={clearPendingSubAction}
            />
          )}

          {/* HISTORY PANEL (APPEND-ONLY, ZERO DELETE/CLEAR CONTROLS) */}
          {panel === 'history' && (
            <section
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
              data-testid="java-exec-history-panel"
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex flex-col gap-1">
                  <h3 className="text-sm font-semibold text-foreground">{t('je.panel_history')}</h3>
                  <p className="text-xs text-muted-foreground">{t('je.history_readonly_note')}</p>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  <SegmentedControl
                    value={historyFilter}
                    onValueChange={(v) => setHistoryFilter(v)}
                  >
                    <SegmentedControlItem value="all">
                      {t('je.history_filter_all')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="bytecode">
                      {t('je.panel_bytecode')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="snippet">
                      {t('je.panel_snippet')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="jna">{t('je.panel_jna')}</SegmentedControlItem>
                    <SegmentedControlItem value="jar">{t('je.panel_jar')}</SegmentedControlItem>
                    <SegmentedControlItem value="native">
                      {t('je.panel_native')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="probe">{t('je.panel_probe')}</SegmentedControlItem>
                  </SegmentedControl>
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={historyLoading}
                    onClick={() => void loadHistory(historyFilter)}
                  >
                    {t('je.history_refresh')}
                  </Button>
                </div>
              </div>

              {historyEntries.length === 0 ? (
                <p className="py-6 text-center text-xs text-muted-foreground">
                  {t('je.history_empty')}
                </p>
              ) : (
                <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
                  <ul className="flex flex-col gap-2" data-testid="java-exec-history-list">
                    {historyEntries.map((entry) => {
                      const src = classifyJavaExecSource(entry.source);
                      const isSel = selectedHistory?.id === entry.id;
                      return (
                        <li key={entry.id}>
                          <button
                            type="button"
                            onClick={() => setSelectedHistoryId(entry.id)}
                            className={cn(
                              'flex w-full flex-col gap-1 rounded-lg border p-3 text-start text-xs transition-colors',
                              isSel
                                ? 'border-primary bg-primary/5'
                                : 'border-border bg-background hover:bg-muted/40'
                            )}
                          >
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <div className="flex flex-wrap items-center gap-1">
                                <Badge
                                  variant={entry.status === 'ok' ? 'secondary' : 'destructive'}
                                >
                                  {entry.status}
                                </Badge>
                                <Badge variant="outline" className="font-mono text-3xs">
                                  {entry.panel}:{entry.action}
                                </Badge>
                                <Badge variant={src.variant} className="text-3xs">
                                  {src.label}
                                </Badge>
                              </div>
                              <span className="font-mono text-3xs text-muted-foreground">
                                {entry.duration_ms}ms
                              </span>
                            </div>
                            <span className="truncate font-mono text-2xs text-foreground">
                              {entry.target_summary || entry.plugin_id || entry.id}
                            </span>
                            <span className="font-mono text-3xs text-muted-foreground">
                              {entry.created_at}
                            </span>
                          </button>
                        </li>
                      );
                    })}
                  </ul>

                  {selectedHistory && (
                    <div
                      className="flex flex-col gap-2 rounded-lg border border-border bg-muted/30 p-3 text-xs"
                      data-testid="java-exec-history-detail"
                    >
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-semibold text-foreground">{selectedHistory.id}</span>
                        {selectedHistory.run_id && (
                          <code className="font-mono text-3xs text-muted-foreground">
                            {selectedHistory.run_id}
                          </code>
                        )}
                      </div>
                      {selectedHistory.request && (
                        <ScrollArea
                          variant="compact"
                          className="max-h-48 rounded-md bg-background"
                          viewportClassName="p-2"
                        >
                          <pre className="whitespace-pre-wrap break-all font-mono text-3xs text-foreground">
                            {JSON.stringify(selectedHistory.request, null, 2)}
                          </pre>
                        </ScrollArea>
                      )}
                      {selectedHistory.response && (
                        <ScrollArea
                          variant="compact"
                          className="max-h-64 rounded-md bg-background"
                          viewportClassName="p-2"
                        >
                          <pre className="whitespace-pre-wrap break-all font-mono text-3xs text-foreground">
                            {JSON.stringify(selectedHistory.response, null, 2)}
                          </pre>
                        </ScrollArea>
                      )}
                    </div>
                  )}
                </div>
              )}
            </section>
          )}

          {/* Unified Envelope Status Strip */}
          {activeEnvelope && (
            <section
              data-testid="java-exec-status-strip"
              className="flex flex-wrap items-center gap-3 rounded-xl border border-border bg-card px-4 py-2 font-mono text-2xs text-muted-foreground"
            >
              <span>
                {t('je.status_plugin')}:{' '}
                <strong className="text-foreground">
                  {activeEnvelope.plugin_id}@{activeEnvelope.plugin_ver}
                </strong>
              </span>
              {activeEnvelope.layer_id && (
                <span>
                  {t('je.status_layer')}: {activeEnvelope.layer_id}
                </span>
              )}
              {activeEnvelope.run_id && (
                <span>
                  {t('je.status_run')}: {activeEnvelope.run_id}
                </span>
              )}
              {activeEnvelope.host_id && (
                <span>
                  {t('je.status_host')}: {activeEnvelope.host_id}
                </span>
              )}
              <span>
                {t('je.status_cache')}:{' '}
                {activeEnvelope.cache_hit ? t('je.status_hit') : t('je.status_miss')}
              </span>
              <span>
                {t('je.status_duration')}: {activeEnvelope.duration_ms}ms
              </span>
              {activeEnvelope.truncated && (
                <Badge variant="destructive" className="text-3xs">
                  {t('je.truncated_badge')}
                </Badge>
              )}
            </section>
          )}

          {/* Shared Run Log Panel */}
          {activeEnvelope?.logs && activeEnvelope.logs.length > 0 && (
            <PluginRunLogPanel
              logs={activeEnvelope.logs}
              status={activeEnvelope.status === 'ok' ? 'success' : 'error'}
              runId={activeEnvelope.run_id}
            />
          )}
        </ScrollArea>
      </div>
      <JavaExecConfirmDialog
        state={confirmState}
        busy={isBusy}
        onClose={() => setConfirmState(null)}
      />
    </div>
  );
};

export { formatJavaMajorVersion };
