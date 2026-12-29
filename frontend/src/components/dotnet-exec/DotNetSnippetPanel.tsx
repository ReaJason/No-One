import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon, Download01Icon, PlayIcon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { parseDotNetExecParams, parseNonEmptyLines } from '@/lib/dotnet/dotnetExecHelpers';
import { useI18n } from '@/lib/i18n';
import type {
  DotNetBundleHandle,
  DotNetCompilerStatusData,
  DotNetExecEnvelope,
  DotNetExecStatusData,
  DotNetSnippetCompileData,
  DotNetSnippetRunData,
} from '@/types';
import { useExecPanelOp } from '@/hooks/useExecPanelOp';
import type { DotNetExecConfirmState } from './DotNetExecConfirmDialog';

export interface SnippetPrefill {
  nonce: number;
  mode?: 'body' | 'class';
  source?: string;
  importsText?: string;
  referencesText?: string;
  includeAppReferences?: boolean;
  method?: string;
  argsText?: string;
  paramsText?: string;
  timeoutMs?: string;
}

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  runtimeTier?: string;
  execStatus: DotNetExecStatusData | null;
  bundleHandles: DotNetBundleHandle[];
  onEnvelope: (env: DotNetExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: DotNetExecConfirmState) => void;
  onHandoffToAssembly: (artifactId: string, assemblyBytesB64?: string) => void;
  onHandoffToBundle: (artifactId: string, assemblyBytesB64?: string, label?: string) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'compiler_status';
  onInitialActionHandled?: () => void;
  prefill?: SnippetPrefill | null;
}

const DEFAULT_BODY_SNIPPET = `Println("os=" + System.Environment.OSVersion);
return System.Environment.Version.ToString();`;

const DEFAULT_CLASS_SNIPPET = `using System;

public class Runner
{
    public override string ToString()
    {
        return "dotnet=" + Environment.Version;
    }
}`;

export function isDotNetRoslynTier(
  runtimeTier?: string,
  execStatus?: DotNetExecStatusData | null
): boolean {
  const tier = (runtimeTier || '').trim().toLowerCase();
  if (tier) {
    if (
      tier.includes('net35') ||
      tier.includes('net45') ||
      tier.includes('net4') ||
      tier.includes('framework')
    ) {
      return false;
    }
    if (
      tier.includes('net8') ||
      tier.includes('net6') ||
      tier.includes('net7') ||
      tier.includes('net9') ||
      tier.includes('core')
    ) {
      return true;
    }
  }
  if (execStatus?.codedom_available === true) return false;
  if (execStatus?.codedom_available === false) return true;
  return false;
}

export const DotNetSnippetPanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  runtimeTier,
  execStatus,
  bundleHandles,
  onEnvelope,
  onError,
  onRequestConfirm,
  onHandoffToAssembly,
  onHandoffToBundle,
  onAfterRun,
  onBusyChange,
  initialAction,
  onInitialActionHandled,
  prefill,
}) => {
  const { t, locale } = useI18n();
  const { busy, beginOp } = useExecPanelOp(siteId, onBusyChange);
  const [mode, setMode] = useState<'body' | 'class'>('body');
  const [source, setSource] = useState(DEFAULT_BODY_SNIPPET);
  const [importsText, setImportsText] = useState('');
  const [referencesText, setReferencesText] = useState('');
  const [includeAppRefs, setIncludeAppRefs] = useState(false);
  const [allowDefaultToString, setAllowDefaultToString] = useState(false);
  const [captureConsole, setCaptureConsole] = useState(false);
  const captureConsoleEditedRef = useRef(false);
  const [className, setClassName] = useState('');
  const [method, setMethod] = useState('');
  const [argsText, setArgsText] = useState('');
  const [paramsText, setParamsText] = useState('');
  const [timeoutMs, setTimeoutMs] = useState('10000');

  const [packPath, setPackPath] = useState('');
  const [compilerState, setCompilerState] = useState<DotNetCompilerStatusData | null>(null);
  const [compileResult, setCompileResult] = useState<DotNetSnippetCompileData | null>(null);
  const [runResult, setRunResult] = useState<DotNetSnippetRunData | null>(null);

  useEffect(() => {
    if (!prefill) return;
    if (prefill.mode) {
      setMode(prefill.mode);
      if (!captureConsoleEditedRef.current) {
        setCaptureConsole(prefill.mode !== 'body');
      }
    }
    if (prefill.source !== undefined) setSource(prefill.source);
    if (prefill.importsText !== undefined) setImportsText(prefill.importsText);
    if (prefill.referencesText !== undefined) setReferencesText(prefill.referencesText);
    if (prefill.includeAppReferences !== undefined) {
      setIncludeAppRefs(prefill.includeAppReferences);
    }
    if (prefill.method !== undefined) setMethod(prefill.method);
    if (prefill.argsText !== undefined) setArgsText(prefill.argsText);
    if (prefill.paramsText !== undefined) setParamsText(prefill.paramsText);
    if (prefill.timeoutMs) setTimeoutMs(prefill.timeoutMs);
  }, [prefill]);

  const controlsDisabled = offlineCachedMode || busy;
  const parsedParams = useMemo(() => parseDotNetExecParams(paramsText), [paramsText]);

  const handleCompilerStatus = useCallback(async () => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.getDotNetCompilerStatus(siteId);
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setCompilerState(env.data ?? null);
      if (env.status !== 'ok' && env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      }
      onAfterRun?.();
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  }, [beginOp, locale, offlineCachedMode, onAfterRun, onEnvelope, onError, siteId]);

  useEffect(() => {
    if (initialAction !== 'compiler_status') return;
    onInitialActionHandled?.();
    if (!offlineCachedMode) {
      void handleCompilerStatus();
    }
  }, [handleCompilerStatus, initialAction, offlineCachedMode, onInitialActionHandled]);

  const handleCompilerManage = (action: 'install' | 'uninstall') => {
    if (controlsDisabled) return;
    onRequestConfirm({
      title:
        action === 'install'
          ? t('de.snippet_confirm_install_title')
          : t('de.snippet_confirm_uninstall_title'),
      description:
        action === 'install'
          ? t('de.snippet_confirm_install_desc')
          : t('de.snippet_confirm_uninstall_desc'),
      opsecOperation: 'dotnet.code_exec.compiler_install',
      destructive: action === 'uninstall',
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const env = await api.manageDotNetCompiler(siteId, {
            action,
            pack_path: action === 'install' ? packPath.trim() || undefined : undefined,
          });
          if (!op.isCurrent()) return;
          onEnvelope(env);
          setCompilerState(env.data ?? null);
          if (env.status !== 'ok' && env.error_message) {
            onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
          }
          onAfterRun?.();
        } catch (err) {
          if (op.isCurrent()) {
            onError(formatErrorHint(err, locale));
          }
        } finally {
          op.end();
        }
      },
    });
  };

  const handleCompile = async () => {
    if (controlsDisabled || !source.trim()) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.compileDotNetSnippet(siteId, {
        mode,
        body: mode === 'body' ? source : undefined,
        source: mode === 'class' ? source : undefined,
        imports: parseNonEmptyLines(importsText),
        references: parseNonEmptyLines(referencesText),
        include_app_references: includeAppRefs,
        class_name: mode === 'class' ? className.trim() || undefined : undefined,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setCompileResult(env.data ?? null);
      setRunResult(null);
      if (env.status !== 'ok' && env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      }
      onAfterRun?.();
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleRun = async () => {
    if (controlsDisabled || !source.trim()) return;
    if (parsedParams.error) {
      onError(parsedParams.error);
      return;
    }
    const op = beginOp();
    onError(null);
    try {
      const timeoutVal = Number.parseInt(timeoutMs, 10);
      const env = await api.runDotNetSnippet(siteId, {
        mode,
        body: mode === 'body' ? source : undefined,
        source: mode === 'class' ? source : undefined,
        imports: parseNonEmptyLines(importsText),
        references: parseNonEmptyLines(referencesText),
        include_app_references: includeAppRefs,
        class_name: mode === 'class' ? className.trim() || undefined : undefined,
        method: method.trim() || undefined,
        args: parseNonEmptyLines(argsText),
        params: parsedParams.params,
        allow_default_to_string: allowDefaultToString,
        capture_console: captureConsole,
        exec_timeout_ms: Number.isFinite(timeoutVal) && timeoutVal > 0 ? timeoutVal : undefined,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setRunResult(env.data ?? null);
      setCompileResult(env.data?.compile ?? null);
      if (env.status !== 'ok' && env.error_message) {
        onError(`${env.error_code ?? 'error'}: ${env.error_message}`);
      }
      onAfterRun?.();
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const activeCompile = runResult?.compile ?? compileResult;
  const roslynInstalled = compilerState?.installed ?? execStatus?.compiler?.installed ?? false;
  const showRoslynCard = isDotNetRoslynTier(runtimeTier, execStatus);
  const roslynRequiredMissing = showRoslynCard && !roslynInstalled;

  const handleDownloadArtifact = async () => {
    if (!activeCompile?.artifact_id) return;
    try {
      const name = `${activeCompile.assembly_name || 'snippet'}.dll`;
      const res = await api.downloadDotNetExecArtifact(siteId, activeCompile.artifact_id, name);
      if (res.status === 'saved') {
        pushToast(name, 'success', 2000);
      }
    } catch (err) {
      onError(formatErrorHint(err, locale));
    }
  };

  return (
    <div className="flex flex-col gap-3" data-testid="dotnet-exec-snippet-panel">
      {/* Roslyn Pack & Compiler Status Strip (net8+ only) */}
      {showRoslynCard && (
        <section
          className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
          data-testid="dotnet-snippet-roslyn-card"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-xs font-semibold text-foreground">
                {t('de.snippet_roslyn_title')}
              </h3>
              <Badge
                variant={roslynInstalled ? 'secondary' : 'outline'}
                data-testid="dotnet-roslyn-status-badge"
              >
                <span className="truncate">
                  {roslynInstalled ? t('de.status_installed') : t('de.status_not_installed')}
                </span>
              </Badge>
              {(compilerState?.compiler_version || execStatus?.compiler?.compiler_version) && (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">
                    {compilerState?.compiler_version || execStatus?.compiler?.compiler_version}
                  </span>
                </Badge>
              )}
              {compilerState?.loaded_bytes ? (
                <span className="font-mono text-2xs text-muted-foreground">
                  {formatBytes(compilerState.loaded_bytes)}
                </span>
              ) : null}
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="dotnet-roslyn-status-btn"
                disabled={controlsDisabled}
                onClick={() => void handleCompilerStatus()}
              >
                {t('de.snippet_roslyn_status_btn')}
              </Button>
              <Button
                type="button"
                size="sm"
                data-testid="dotnet-roslyn-install-btn"
                disabled={controlsDisabled}
                onClick={() => handleCompilerManage('install')}
              >
                {t('de.snippet_roslyn_install_btn')}
              </Button>
              {roslynInstalled && (
                <Button
                  type="button"
                  size="sm"
                  variant="destructive"
                  data-testid="dotnet-roslyn-uninstall-btn"
                  disabled={controlsDisabled}
                  onClick={() => handleCompilerManage('uninstall')}
                >
                  {t('de.snippet_roslyn_uninstall_btn')}
                </Button>
              )}
            </div>
          </div>
          <Field>
            <FieldLabel htmlFor="dotnet-roslyn-pack-path">
              {t('de.snippet_roslyn_pack_path')}
            </FieldLabel>
            <Input
              id="dotnet-roslyn-pack-path"
              size="sm"
              className="font-mono"
              value={packPath}
              onChange={(e) => setPackPath(e.target.value)}
              placeholder={t('de.snippet_roslyn_pack_ph')}
              disabled={controlsDisabled}
            />
          </Field>
        </section>
      )}

      {roslynRequiredMissing && (
        <Alert variant="warning" data-testid="dotnet-snippet-roslyn-missing-hint">
          <AlertDescription className="text-xs">
            {t('de.snippet_roslyn_required_hint')}
          </AlertDescription>
        </Alert>
      )}

      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex min-w-0 flex-col gap-1">
            <h3 className="text-sm font-semibold text-foreground">{t('de.snippet_title')}</h3>
            <p className="text-xs text-muted-foreground">{t('de.snippet_desc')}</p>
          </div>
          <SegmentedControl
            size="sm"
            value={mode}
            disabled={controlsDisabled}
            onValueChange={(v) => {
              const next = v === 'class' ? 'class' : 'body';
              setMode(next);
              if (!captureConsoleEditedRef.current) {
                setCaptureConsole(next !== 'body');
              }
              if (next === 'class' && source === DEFAULT_BODY_SNIPPET) {
                setSource(DEFAULT_CLASS_SNIPPET);
              } else if (next === 'body' && source === DEFAULT_CLASS_SNIPPET) {
                setSource(DEFAULT_BODY_SNIPPET);
              }
            }}
          >
            <SegmentedControlItem value="body" data-testid="dotnet-snippet-mode-body">
              {t('de.snippet_mode_body')}
            </SegmentedControlItem>
            <SegmentedControlItem value="class" data-testid="dotnet-snippet-mode-class">
              {t('de.snippet_mode_class')}
            </SegmentedControlItem>
          </SegmentedControl>
        </div>

        <Field>
          <FieldLabel htmlFor="dotnet-snippet-source">
            {mode === 'body' ? t('de.snippet_body_label') : t('de.snippet_class_label')}
          </FieldLabel>
          <Textarea
            id="dotnet-snippet-source"
            data-testid="dotnet-snippet-source-input"
            rows={8}
            className="font-mono text-xs"
            value={source}
            onChange={(e) => setSource(e.target.value)}
            disabled={controlsDisabled}
          />
        </Field>

        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <Field>
            <FieldLabel htmlFor="dotnet-snippet-imports">{t('de.snippet_imports')}</FieldLabel>
            <Textarea
              id="dotnet-snippet-imports"
              rows={2}
              className="font-mono text-xs"
              value={importsText}
              onChange={(e) => setImportsText(e.target.value)}
              placeholder={t('de.snippet_imports_ph')}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-snippet-references">
              {t('de.snippet_references')}
            </FieldLabel>
            <Textarea
              id="dotnet-snippet-references"
              data-testid="dotnet-snippet-references-input"
              rows={2}
              className="font-mono text-xs"
              value={referencesText}
              onChange={(e) => setReferencesText(e.target.value)}
              placeholder={t('de.snippet_references_ph')}
              disabled={controlsDisabled}
            />
            {bundleHandles.length > 0 && (
              <div className="flex flex-wrap items-center gap-1 pt-1">
                {bundleHandles.map((b) => (
                  <Button
                    key={b.bundle_id}
                    type="button"
                    size="xs"
                    variant="outline"
                    disabled={controlsDisabled}
                    onClick={() => {
                      const cur = parseNonEmptyLines(referencesText);
                      if (!cur.includes(b.bundle_id)) {
                        setReferencesText([...cur, b.bundle_id].join('\n'));
                      }
                    }}
                  >
                    <span className="font-mono">+ {b.bundle_id}</span>
                  </Button>
                ))}
              </div>
            )}
          </Field>
        </div>

        <div
          className={
            mode === 'class'
              ? 'grid grid-cols-1 gap-3 md:grid-cols-4'
              : 'grid grid-cols-1 gap-3 md:grid-cols-3'
          }
        >
          {mode === 'class' && (
            <Field>
              <FieldLabel htmlFor="dotnet-snippet-class-name">
                {t('de.snippet_class_name_opt')}
              </FieldLabel>
              <Input
                id="dotnet-snippet-class-name"
                data-testid="dotnet-snippet-class-name-input"
                className="font-mono"
                value={className}
                onChange={(e) => setClassName(e.target.value)}
                placeholder={t('de.snippet_class_name_ph')}
                disabled={controlsDisabled}
              />
            </Field>
          )}
          <Field>
            <FieldLabel htmlFor="dotnet-snippet-method">{t('de.snippet_method_opt')}</FieldLabel>
            <Input
              id="dotnet-snippet-method"
              className="font-mono"
              value={method}
              onChange={(e) => setMethod(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-snippet-args">{t('de.snippet_args_label')}</FieldLabel>
            <Input
              id="dotnet-snippet-args"
              className="font-mono"
              value={argsText}
              onChange={(e) => setArgsText(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="dotnet-snippet-timeout">{t('de.timeout_ms')}</FieldLabel>
            <Input
              id="dotnet-snippet-timeout"
              className="font-mono"
              value={timeoutMs}
              onChange={(e) => setTimeoutMs(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
        </div>

        <Field>
          <FieldLabel htmlFor="dotnet-snippet-params">{t('de.snippet_params_label')}</FieldLabel>
          <Textarea
            id="dotnet-snippet-params"
            rows={2}
            className="font-mono text-xs"
            value={paramsText}
            onChange={(e) => setParamsText(e.target.value)}
            disabled={controlsDisabled}
          />
        </Field>

        <div className="flex flex-wrap items-center gap-4">
          <Field orientation="horizontal" className="w-auto">
            <Switch
              id="dotnet-snippet-include-app-refs-switch"
              checked={includeAppRefs}
              onCheckedChange={setIncludeAppRefs}
              disabled={controlsDisabled}
              data-testid="dotnet-snippet-include-app-refs"
            />
            <FieldLabel
              htmlFor="dotnet-snippet-include-app-refs-switch"
              className="cursor-pointer font-normal"
            >
              {t('de.snippet_include_app_refs')}
            </FieldLabel>
          </Field>
          <Field orientation="horizontal" className="w-auto">
            <Switch
              id="dotnet-snippet-capture-console"
              checked={captureConsole}
              onCheckedChange={(checked) => {
                captureConsoleEditedRef.current = true;
                setCaptureConsole(checked);
              }}
              disabled={controlsDisabled}
            />
            <FieldLabel
              htmlFor="dotnet-snippet-capture-console"
              className="cursor-pointer font-normal"
            >
              {t('de.capture_console')}
            </FieldLabel>
          </Field>
          {mode === 'class' && (
            <Field orientation="horizontal" className="w-auto">
              <Switch
                id="dotnet-snippet-allow-default-tostring"
                checked={allowDefaultToString}
                onCheckedChange={setAllowDefaultToString}
                disabled={controlsDisabled}
              />
              <FieldLabel
                htmlFor="dotnet-snippet-allow-default-tostring"
                className="cursor-pointer font-normal"
              >
                {t('de.snippet_allow_default_tostring')}
              </FieldLabel>
            </Field>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button
            type="button"
            variant="outline"
            data-testid="dotnet-snippet-compile-btn"
            disabled={controlsDisabled || !source.trim()}
            onClick={() => void handleCompile()}
          >
            {t('de.snippet_compile_btn')}
          </Button>
          <Button
            type="button"
            data-testid="dotnet-snippet-run-btn"
            disabled={controlsDisabled || !source.trim()}
            onClick={() => void handleRun()}
          >
            <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
            {t('de.snippet_run_btn')}
          </Button>
        </div>
      </section>

      {activeCompile && (
        <section
          data-testid="dotnet-snippet-compile-result"
          className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <Badge variant="secondary" className="font-mono text-3xs">
                <span className="truncate">{activeCompile.compiler_engine}</span>
              </Badge>
              {activeCompile.size_bytes ? (
                <Badge variant="outline" className="font-mono text-3xs">
                  <span className="truncate">{formatBytes(activeCompile.size_bytes)}</span>
                </Badge>
              ) : null}
              <span className="font-mono text-2xs text-muted-foreground">
                {activeCompile.compile_ms}ms
              </span>
            </div>
            {(activeCompile.artifact_id || activeCompile.assembly_bytes_b64) && (
              <div className="flex flex-wrap items-center gap-2">
                {activeCompile.artifact_id && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid="dotnet-snippet-download-btn"
                    onClick={() => void handleDownloadArtifact()}
                  >
                    <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('de.snippet_download_artifact')}
                  </Button>
                )}
                <Button
                  type="button"
                  size="xs"
                  variant="secondary"
                  data-testid="dotnet-snippet-handoff-asm-btn"
                  onClick={() =>
                    onHandoffToAssembly(
                      activeCompile.artifact_id ?? '',
                      activeCompile.assembly_bytes_b64
                    )
                  }
                >
                  {t('de.snippet_handoff_assembly')}
                </Button>
                <Button
                  type="button"
                  size="xs"
                  variant="secondary"
                  data-testid="dotnet-snippet-handoff-bundle-btn"
                  onClick={() =>
                    onHandoffToBundle(
                      activeCompile.artifact_id ?? '',
                      activeCompile.assembly_bytes_b64,
                      activeCompile.assembly_name
                    )
                  }
                >
                  {t('de.snippet_handoff_bundle')}
                </Button>
              </div>
            )}
          </div>

          {activeCompile.diagnostics.length > 0 && (
            <div className="flex flex-col gap-1" data-testid="dotnet-snippet-diagnostics">
              <span className="text-2xs font-semibold text-foreground">
                {t('de.snippet_diagnostics_title', { count: activeCompile.diagnostics.length })}
              </span>
              <ScrollArea
                variant="compact"
                className="max-h-40 rounded-md border border-border bg-muted/30"
                viewportClassName="flex flex-col gap-1 p-2"
              >
                {activeCompile.diagnostics.map((d, idx) => (
                  <div key={idx} className="font-mono text-2xs text-foreground">
                    <span className="font-semibold">
                      [{d.severity}] {d.id ?? ''} L{d.user_line ?? d.line}:{d.column}:{' '}
                    </span>
                    <span>{d.message}</span>
                  </div>
                ))}
              </ScrollArea>
            </div>
          )}
        </section>
      )}

      {runResult && (
        <section
          data-testid="dotnet-snippet-run-result"
          className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold text-foreground">{t('de.output_title')}</span>
            {runResult.result !== undefined && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                onClick={async () => {
                  if (await copyText(runResult.result ?? '')) {
                    pushToast(t('common.copied'), 'success', 1500);
                  }
                }}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('de.copy_output')}
              </Button>
            )}
          </div>
          {runResult.result !== undefined && (
            <pre
              data-testid="dotnet-snippet-return-value"
              className="whitespace-pre-wrap break-all rounded-md border border-border bg-muted/30 p-3 font-mono text-xs text-foreground"
            >
              {runResult.result}
            </pre>
          )}
          {(runResult.buffered_output || runResult.stdout) && (
            <pre
              data-testid="dotnet-snippet-stdout"
              className="whitespace-pre-wrap break-all rounded-md border border-border bg-muted/30 p-2 font-mono text-2xs text-foreground"
            >
              {runResult.buffered_output || runResult.stdout}
            </pre>
          )}
          {runResult.stderr && (
            <div className="flex flex-col gap-1">
              <span className="text-2xs font-medium text-destructive">
                {t('de.console_stderr')}
              </span>
              <pre
                data-testid="dotnet-snippet-stderr"
                className="whitespace-pre-wrap break-all rounded-md border border-destructive/30 bg-destructive/5 p-2 font-mono text-2xs text-destructive"
              >
                {runResult.stderr}
              </pre>
            </div>
          )}
          {(runResult.exception_type || runResult.stack_trace) && (
            <div className="flex flex-col gap-1 rounded-md border border-destructive/40 bg-destructive/5 p-3">
              <span className="text-2xs font-semibold text-destructive">
                {t('de.exception_title')}: {runResult.exception_type} {runResult.exception_message}
              </span>
              {runResult.stack_trace && (
                <pre className="whitespace-pre-wrap break-all font-mono text-3xs text-destructive">
                  {runResult.stack_trace}
                </pre>
              )}
            </div>
          )}
        </section>
      )}
    </div>
  );
};
