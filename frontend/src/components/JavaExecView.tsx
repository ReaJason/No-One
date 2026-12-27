import React, { useCallback, useEffect, useMemo, useReducer, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  CheckmarkCircle02Icon,
  CodeIcon,
  Layers01Icon,
  Settings01Icon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorMessage } from '@/api';
import type { SysInfoSnapshotData } from '@/components/diagnostics/formatters';
import {
  JavaExecCodePanel,
  type ActiveRunOutputView,
} from '@/components/java-exec/JavaExecCodePanel';
import {
  JavaExecConfirmDialog,
  type JavaExecConfirmState,
} from '@/components/java-exec/JavaExecConfirmDialog';
import { JavaExecFfmPanel } from '@/components/java-exec/JavaExecFfmPanel';
import { JavaExecInstrumentBar } from '@/components/java-exec/JavaExecInstrumentBar';
import { JavaExecJarPanel } from '@/components/java-exec/JavaExecJarPanel';
import { JavaExecJnaPanel } from '@/components/java-exec/JavaExecJnaPanel';
import { JavaExecNativePanel } from '@/components/java-exec/JavaExecNativePanel';
import { JavaExecSaveScriptDialog } from '@/components/java-exec/JavaExecSaveScriptDialog';
import { JavaExecSecretsPanel } from '@/components/java-exec/JavaExecSecretsPanel';
import {
  INITIAL_JAVA_EXEC_UI_STATE,
  javaExecUiReducer,
} from '@/components/java-exec/javaExecUiReducer';
import { useJavaExecDraftState } from '@/components/java-exec/useJavaExecDraftState';
import { useJavaExecHistory } from '@/components/java-exec/useJavaExecHistory';
import { useJavaExecRunner } from '@/components/java-exec/useJavaExecRunner';
import {
  JavaWorkbenchShell,
  type JavaWorkbenchNavTab,
} from '@/components/workbench/JavaWorkbenchShell';
import { Button } from '@/components/ui/button';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import {
  deriveJavaTargetEnvFromDiagnostics,
  formatJavaMajorVersion,
  resolveJavaExecInitialAction,
  type JavaExecInitialActionKind,
} from '@/lib/java/javaExecHelpers';
import {
  createEmptyScriptPluginParamDraft,
  getRecipeById,
  notifyScriptedPluginsChanged,
  serializeScriptPluginParamDrafts,
  type ScriptPluginParamDraft,
} from '@/lib/java/javaRecipes';
import type {
  JavaExecBridgeTarget,
  JavaExecEnvelope,
  JavaExecPanelId,
  JavaExecParentSpec,
  JavaJARHandle,
  Site,
} from '@/types';

type JavaExecWorkbenchTab = JavaExecPanelId | 'secrets';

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

  const [ui, dispatchUi] = useReducer(javaExecUiReducer, INITIAL_JAVA_EXEC_UI_STATE);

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
  const [jarHandles, setJarHandles] = useState<JavaJARHandle[]>([]);
  const [confirmState, setConfirmState] = useState<JavaExecConfirmState | null>(null);
  const [pendingSubAction, setPendingSubAction] = useState<Exclude<
    JavaExecInitialActionKind,
    'mode_bytecode' | 'tab_jna' | 'open_history'
  > | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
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

  const history = useJavaExecHistory({
    siteId: site.id,
    offlineCachedMode,
    historyOpen: ui.historyOpen,
    locale,
    t,
    onError: setErrorBanner,
  });

  const draft = useJavaExecDraftState({
    siteId: site.id,
    bridgeTarget,
    historyEntries: history.historyEntries,
    selectPanel,
    setNativeSubTab,
    setErrorBanner,
    setInfoNotice,
    dispatchUi,
    t,
  });

  const anyPanelBusy =
    ui.panelBusy.jar || ui.panelBusy.jna || ui.panelBusy.ffm || ui.panelBusy.native;

  const runnerControlsDisabledRef = useRef(false);
  const runner = useJavaExecRunner({
    siteId: site.id,
    controlsDisabled: offlineCachedMode || anyPanelBusy || runnerControlsDisabledRef.current,
    codeSource: draft.codeSource,
    codeSourceFileName: draft.codeSourceFileName,
    autoStub: ui.autoStub,
    targetRelease: draft.targetRelease,
    timeoutMS: draft.timeoutMS,
    methodName: draft.methodName,
    argsText: draft.argsText,
    parsedParams: draft.parsedParams,
    parentMode: draft.parentMode,
    effectiveSelectedJarIds: draft.effectiveSelectedJarIds,
    parentLoaderId: draft.parentLoaderId,
    objectHandle: draft.objectHandle,
    resolvedParent: draft.resolvedParent,
    bcEncoding: draft.bcEncoding,
    bcPayload: draft.bcPayload,
    bcClassName: draft.bcClassName,
    bcPrefill: draft.bcPrefill,
    historyFilter: history.historyFilter,
    loadHistory: history.loadHistory,
    refreshJarHandlesSilent,
    onCacheSummaryChange,
    setErrorBanner,
    setInfoNotice,
    locale,
    t,
  });

  const isBusy = Boolean(runner.runningPluginId) || anyPanelBusy || runner.mountingJar;
  runnerControlsDisabledRef.current = Boolean(runner.runningPluginId) || runner.mountingJar;
  const controlsDisabled = offlineCachedMode || isBusy;

  const { setActiveEnvelope, handleRunSource, handleRunBytecode } = runner;
  const { historyFilter, scheduleHistoryRefresh } = history;
  const { setCodeMode } = draft;

  const handlePanelEnvelope = useCallback(
    (env: JavaExecEnvelope) => {
      setActiveEnvelope(env);
      onCacheSummaryChange?.();
      scheduleHistoryRefresh(historyFilter);
    },
    [historyFilter, onCacheSummaryChange, scheduleHistoryRefresh, setActiveEnvelope]
  );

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
      dispatchUi({ type: 'SET_HISTORY_OPEN', open: true });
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
  }, [initialAction, offlineCachedMode, onPanelChange, panel, setCodeMode]);

  const clearPendingSubAction = useCallback(() => {
    setPendingSubAction(null);
  }, []);

  const handlePrimaryExecute = useCallback(() => {
    if (draft.codeMode === 'source') {
      void handleRunSource();
    } else {
      void handleRunBytecode();
    }
  }, [draft.codeMode, handleRunBytecode, handleRunSource]);

  const handleEditorKeyDown = (e: React.KeyboardEvent) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
      e.preventDefault();
      handlePrimaryExecute();
    }
  };

  const handleOpenSaveScriptDialog = () => {
    const activeRecipe = draft.selectedRecipeId ? getRecipeById(draft.selectedRecipeId) : undefined;
    const initialDrafts: ScriptPluginParamDraft[] = Object.entries(draft.parsedParams.params).map(
      ([k, v]) => ({
        ...createEmptyScriptPluginParamDraft(),
        key: k,
        label: k,
        defaultValue: v,
      })
    );
    dispatchUi({
      type: 'OPEN_SAVE_SCRIPT',
      name: activeRecipe ? t(activeRecipe.nameKey) : '',
      desc: activeRecipe ? t(activeRecipe.descKey) : '',
      method: draft.methodName.trim(),
      params: initialDrafts,
    });
  };

  const handleSaveScriptPlugin = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!ui.saveScriptDialog.open) return;
    const trimmedName = ui.saveScriptDialog.name.trim();
    if (!trimmedName) {
      dispatchUi({ type: 'SET_SCRIPT_ERROR', error: t('je.script_plugin_name_required') });
      return;
    }
    const targetRel =
      draft.targetRelease === 'auto' ? 0 : Number.parseInt(draft.targetRelease, 10) || 0;
    const savedParentSpec: JavaExecParentSpec =
      draft.resolvedParent.spec?.kind === 'object'
        ? draft.parentLoaderId.trim()
          ? { kind: 'loader', loader_id: draft.parentLoaderId.trim() }
          : { kind: 'tccl' }
        : (draft.resolvedParent.spec ?? { kind: 'tccl' });
    try {
      await api.createJavaScriptedPlugin({
        name: trimmedName,
        description: ui.saveScriptDialog.desc.trim(),
        source: draft.codeSource,
        method: ui.saveScriptDialog.method.trim() || undefined,
        parent_spec: savedParentSpec,
        target_release: targetRel > 0 ? targetRel : 0,
        args_schema: serializeScriptPluginParamDrafts(ui.saveScriptDialog.params),
      });
      notifyScriptedPluginsChanged();
      dispatchUi({ type: 'CLOSE_SAVE_SCRIPT' });
      setInfoNotice({
        message: t('je.script_plugin_saved_toast', { name: trimmedName }),
        openPluginsTab: Boolean(onOpenPluginsTab),
      });
      pushToast(t('je.script_plugin_saved_toast', { name: trimmedName }), 'success', 2600);
    } catch (err) {
      dispatchUi({
        type: 'SET_SCRIPT_ERROR',
        error: formatErrorMessage(classifyError(err, locale), locale),
      });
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

  const targetEnv = useMemo(
    () => deriveJavaTargetEnvFromDiagnostics(site, latestSnapData),
    [latestSnapData, site]
  );

  const navTabs = useMemo<JavaWorkbenchNavTab<JavaExecWorkbenchTab>[]>(
    () => [
      { id: 'code', label: t('je.tab_code'), icon: CodeIcon, testId: 'java-exec-tab-code' },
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

  const activeCompile = runner.snippetRunResult?.compile ?? runner.compileResult;

  const activeRunOutput = useMemo<ActiveRunOutputView | null>(() => {
    if (draft.codeMode === 'source' && runner.snippetRunResult) {
      const r = runner.snippetRunResult;
      return {
        className: r.class_name,
        method: r.method,
        parentKind: r.parent_kind,
        result: r.result,
        stdout: r.stdout ?? r.buffered_output ?? '',
        stderr: r.stderr ?? '',
        stdoutTruncated: Boolean(r.stdout_truncated),
        stderrTruncated: Boolean(r.stderr_truncated),
        exceptionClass: r.exception_class,
        exceptionMessage: r.exception_message,
        stackTrace: r.stack_trace,
        timedOut: r.timed_out,
        truncated: r.truncated,
        chunkedUpload: false,
      };
    }
    if (draft.codeMode === 'bytecode' && runner.bytecodeRunResult) {
      const r = runner.bytecodeRunResult;
      return {
        className: r.class_name,
        method: r.method,
        parentKind: r.parent_kind,
        result: r.result,
        stdout: r.stdout || '',
        stderr: r.stderr || '',
        stdoutTruncated: Boolean(r.stdout_truncated),
        stderrTruncated: Boolean(r.stderr_truncated),
        exceptionClass: r.exception_class,
        exceptionMessage: r.exception_message,
        stackTrace: r.stack_trace,
        timedOut: false,
        truncated: Boolean(r.truncated || r.stdout_truncated || r.stderr_truncated),
        chunkedUpload: r.chunked_upload,
      };
    }
    return null;
  }, [draft.codeMode, runner.bytecodeRunResult, runner.snippetRunResult]);

  const canRunCurrent =
    draft.codeMode === 'source'
      ? !controlsDisabled &&
        Boolean(draft.codeSource.trim()) &&
        !draft.resolvedParent.error &&
        !draft.parsedParams.error
      : !controlsDisabled &&
        Boolean(draft.bcPayload.trim() || draft.bcPrefill?.artifactId) &&
        !draft.resolvedParent.error;

  const setJarBusy = useCallback(
    (busy: boolean) => dispatchUi({ type: 'SET_PANEL_BUSY', panel: 'jar', busy }),
    []
  );
  const setJnaBusy = useCallback(
    (busy: boolean) => dispatchUi({ type: 'SET_PANEL_BUSY', panel: 'jna', busy }),
    []
  );
  const setFfmBusy = useCallback(
    (busy: boolean) => dispatchUi({ type: 'SET_PANEL_BUSY', panel: 'ffm', busy }),
    []
  );
  const setNativeBusy = useCallback(
    (busy: boolean) => dispatchUi({ type: 'SET_PANEL_BUSY', panel: 'native', busy }),
    []
  );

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
          runner.runningPluginId
            ? { pluginId: runner.runningPluginId, startedAtMs: runner.runningStartedAt }
            : null
        }
        historyOpen={ui.historyOpen}
        onHistoryOpenChange={(open) => dispatchUi({ type: 'SET_HISTORY_OPEN', open })}
        historyToggleTestId="java-exec-history-toggle-btn"
        historyPanelTestId="java-exec-history-panel"
        historyListTestId="java-exec-history-list"
        historyDetailTestId="java-exec-history-detail"
        historyItems={history.historyItems}
        historyLoading={history.historyLoading}
        historyFilter={history.historyFilter}
        historyFilters={history.historyFilters}
        onHistoryFilterChange={history.setHistoryFilter}
        onRefreshHistory={() => void history.loadHistory(history.historyFilter)}
        selectedHistoryId={history.selectedHistoryId}
        onSelectHistoryId={history.setSelectedHistoryId}
        onRefillHistoryItem={draft.handleRefillHistory}
        activeRunLogs={
          runner.activeEnvelope?.logs
            ? {
                logs: runner.activeEnvelope.logs,
                status: runner.activeEnvelope.status === 'ok' ? 'success' : 'error',
                runId: runner.activeEnvelope.run_id,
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

        {panel === 'code' && (
          <JavaExecCodePanel
            controlsDisabled={controlsDisabled}
            offlineCachedMode={offlineCachedMode}
            codeMode={draft.codeMode}
            onCodeModeChange={draft.setCodeMode}
            codeDragActive={ui.codeDragActive}
            onCodeDragActiveChange={(active) =>
              dispatchUi({ type: 'SET_CODE_DRAG_ACTIVE', active })
            }
            codeSource={draft.codeSource}
            onCodeSourceChange={draft.setCodeSource}
            codeSourceFileName={draft.codeSourceFileName}
            hasLiveObjectHandle={draft.hasLiveObjectHandle}
            objectHandle={draft.objectHandle}
            onClearObjectHandle={draft.handleClearObjectHandle}
            selectedRecipeId={draft.selectedRecipeId}
            onApplyRecipe={draft.handleApplyRecipe}
            onOpenSaveScriptDialog={handleOpenSaveScriptDialog}
            estimatedBytecodeLen={draft.estimatedBytecodeLen}
            bcPrefill={draft.bcPrefill}
            onClearBcPrefill={() => draft.setBcPrefill(null)}
            bcEncoding={draft.bcEncoding}
            onBcEncodingChange={draft.setBcEncoding}
            bcPayload={draft.bcPayload}
            onBcPayloadChange={(val) => {
              draft.setBcPayload(val);
              draft.setBcHeader(null);
            }}
            bcFileLabel={draft.bcFileLabel}
            derivedHeader={draft.derivedHeader}
            bcClassName={draft.bcClassName}
            onBcClassNameChange={draft.setBcClassName}
            envOpen={ui.envOpen}
            onEnvOpenChange={(open) => dispatchUi({ type: 'SET_ENV_OPEN', open })}
            parentSummaryLabel={draft.parentSummaryLabel}
            targetRelease={draft.targetRelease}
            onTargetReleaseChange={draft.setTargetRelease}
            recommendedRel={targetEnv.recommendedTargetRelease}
            timeoutMS={draft.timeoutMS}
            onTimeoutMSChange={draft.setTimeoutMS}
            methodName={draft.methodName}
            onMethodNameChange={draft.setMethodName}
            parentMode={draft.parentMode}
            effectiveParentMode={draft.effectiveParentMode}
            onParentModeChange={draft.setParentMode}
            jarHandles={jarHandles}
            selectedJarIds={draft.selectedJarIds}
            onToggleJarSelection={draft.toggleJarSelection}
            manualJarIds={draft.manualJarIds}
            onManualJarIdsChange={draft.setManualJarIds}
            parentLoaderId={draft.parentLoaderId}
            onParentLoaderIdChange={draft.setParentLoaderId}
            onRefreshJarHandles={refreshJarHandlesSilent}
            autoStub={ui.autoStub}
            onAutoStubChange={(value) => dispatchUi({ type: 'SET_AUTO_STUB', value })}
            argsText={draft.argsText}
            onArgsTextChange={draft.setArgsText}
            paramsText={draft.paramsText}
            onParamsTextChange={draft.setParamsText}
            paramsError={draft.parsedParams.error}
            resolvedParentError={draft.resolvedParent.error}
            mountingJar={runner.mountingJar}
            runningPluginId={runner.runningPluginId}
            canRunCurrent={canRunCurrent}
            runShortcutLabel={runShortcutLabel}
            activeRunOutput={activeRunOutput}
            activeCompile={activeCompile}
            snippetArtifact={runner.snippetArtifact}
            copiedKey={copiedKey}
            onEditorKeyDown={handleEditorKeyDown}
            onCodeFileLoaded={(file) => draft.loadCodeFile(file, controlsDisabled)}
            onCompileSource={runner.handleCompileSource}
            onMountMemoryJar={runner.handleMountMemoryJar}
            onPrimaryExecute={handlePrimaryExecute}
            onCopyText={handleCopyText}
            onDownloadArtifact={runner.handleDownloadArtifact}
            onInspectInBytecode={() => draft.inspectSnippetInBytecode(runner.snippetArtifact)}
          />
        )}

        {panel === 'jar' && (
          <JavaExecJarPanel
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            stagedArtifact={runner.stagedJarArtifact}
            handles={jarHandles}
            onHandlesChange={setJarHandles}
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onRequestConfirm={setConfirmState}
            onDownloadArtifact={runner.handleDownloadArtifact}
            onConstructInCode={draft.handleConstructJarCallInCode}
            onBusyChange={setJarBusy}
            initialAction={pendingSubAction === 'jar_list' ? 'jar_list' : undefined}
            onInitialActionHandled={clearPendingSubAction}
            invokePrefill={draft.jarInvokePrefill}
          />
        )}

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
                  runner.activeEnvelope?.panel === 'probe' && runner.activeEnvelope.data
                    ? (runner.activeEnvelope.data as Record<string, unknown>)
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
                prefill={draft.nativePrefill}
              />
            )}
          </div>
        )}

        {panel === 'secrets' && (
          <JavaExecSecretsPanel
            key={site.id}
            siteId={site.id}
            offlineCachedMode={offlineCachedMode}
            onEnvelope={handlePanelEnvelope}
            onError={setErrorBanner}
            onAfterRun={() => void history.loadHistory(history.historyFilter)}
          />
        )}
      </JavaWorkbenchShell>

      <JavaExecConfirmDialog
        state={confirmState}
        busy={isBusy}
        onClose={() => setConfirmState(null)}
      />

      <JavaExecSaveScriptDialog
        dialog={ui.saveScriptDialog}
        dispatch={dispatchUi}
        onSubmit={handleSaveScriptPlugin}
      />
    </>
  );
};

export { formatJavaMajorVersion };
