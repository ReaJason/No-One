import React, { useCallback, useEffect, useRef, useState } from 'react';
import { api, formatErrorHint } from '@/api';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';
import { bytesToBase64, type SnippetHandoffArtifact } from '@/lib/javaExecHelpers';
import type {
  JavaExecEnvelope,
  JavaJARHandle,
  JavaJARParentKind,
  JavaJARParentSpec,
} from '@/types';
import type { JavaExecConfirmState } from './JavaExecConfirmDialog';

interface Props {
  siteId: string;
  offlineCachedMode: boolean;
  stagedArtifact: SnippetHandoffArtifact | null;
  handles: JavaJARHandle[];
  onHandlesChange: (handles: JavaJARHandle[]) => void;
  onEnvelope: (env: JavaExecEnvelope) => void;
  onError: (msg: string | null) => void;
  onRequestConfirm: (state: JavaExecConfirmState) => void;
  onDownloadArtifact?: (artifact: SnippetHandoffArtifact) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'jar_list';
  onInitialActionHandled?: () => void;
}

export const JavaExecJarPanel: React.FC<Props> = ({
  siteId,
  offlineCachedMode,
  stagedArtifact,
  handles,
  onHandlesChange,
  onEnvelope,
  onError,
  onRequestConfirm,
  onDownloadArtifact,
  onAfterRun,
  onBusyChange,
  initialAction,
  onInitialActionHandled,
}) => {
  const { t, locale } = useI18n();
  const [mode, setMode] = useState<'disk' | 'memory'>('memory');
  const [diskPath, setDiskPath] = useState('');
  const [label, setLabel] = useState('');
  const [jarB64, setJarB64] = useState('');
  const [parentKind, setParentKind] = useState<JavaJARParentKind>('jdk_only');
  const [parentJarId, setParentJarId] = useState('');
  const [busy, setBusy] = useState(false);

  const [selectedJarId, setSelectedJarId] = useState('');
  const [query, setQuery] = useState('');
  const [includeRes, setIncludeRes] = useState(true);
  const [classes, setClasses] = useState<string[]>([]);
  const [resources, setResources] = useState<string[]>([]);
  const [described, setDescribed] = useState<Record<string, unknown> | null>(null);

  const [invokeClass, setInvokeClass] = useState('');
  const [invokeMethod, setInvokeMethod] = useState('run');
  const [invokeArgs, setInvokeArgs] = useState('');
  const [invokeTimeout, setInvokeTimeout] = useState('10000');
  const [invokeResult, setInvokeResult] = useState<Record<string, unknown> | null>(null);

  const mountedRef = useRef(true);
  const siteGenRef = useRef(0);
  const reqSeqRef = useRef(0);
  const activeOpsRef = useRef(0);
  const onBusyChangeRef = useRef(onBusyChange);
  onBusyChangeRef.current = onBusyChange;

  useEffect(() => {
    mountedRef.current = true;
    const nextGen = siteGenRef.current + 1;
    siteGenRef.current = nextGen;
    return () => {
      mountedRef.current = false;
      siteGenRef.current += 1;
      reqSeqRef.current += 1;
      activeOpsRef.current = 0;
      onBusyChangeRef.current?.(false);
    };
  }, [siteId]);

  const beginOp = useCallback(() => {
    const gen = siteGenRef.current;
    const seq = ++reqSeqRef.current;
    activeOpsRef.current += 1;
    if (activeOpsRef.current === 1) {
      if (mountedRef.current) setBusy(true);
      onBusyChangeRef.current?.(true);
    }
    return {
      isCurrent: () =>
        mountedRef.current && siteGenRef.current === gen && reqSeqRef.current === seq,
      isAlive: () => mountedRef.current && siteGenRef.current === gen,
      end: () => {
        activeOpsRef.current = Math.max(0, activeOpsRef.current - 1);
        if (activeOpsRef.current === 0 && mountedRef.current) {
          setBusy(false);
          onBusyChangeRef.current?.(false);
        }
      },
    };
  }, []);

  const controlsDisabled = offlineCachedMode || busy;
  const parentInvalid = parentKind === 'jar' && !parentJarId.trim();
  const loadPayloadMissing = mode === 'disk' ? !diskPath.trim() : !jarB64.trim();

  const refreshHandles = useCallback(async () => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecJARInspect(siteId, { action: 'list_jars' });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      const raw = (env.data?.jars as JavaJARHandle[] | undefined) || [];
      onHandlesChange(raw);
      setSelectedJarId((prev) =>
        raw.length > 0 && !raw.some((h) => h.jar_id === prev) ? raw[0].jar_id : prev
      );
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  }, [beginOp, locale, offlineCachedMode, onEnvelope, onError, onHandlesChange, siteId]);

  useEffect(() => {
    if (initialAction !== 'jar_list') return;
    onInitialActionHandled?.();
    if (!offlineCachedMode) {
      void refreshHandles();
    }
  }, [initialAction, offlineCachedMode, onInitialActionHandled, refreshHandles]);

  const handleFilePick = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file || controlsDisabled) return;
    const buf = new Uint8Array(await file.arrayBuffer());
    if (!mountedRef.current) return;
    setJarB64(bytesToBase64(buf));
    if (!label) setLabel(file.name);
  };

  const runLoad = async (opts: { artifactId?: string }) => {
    if (offlineCachedMode) return;
    const op = beginOp();
    onError(null);
    try {
      const parent: JavaJARParentSpec =
        parentKind === 'jar' && parentJarId.trim()
          ? { kind: 'jar', jar_id: parentJarId.trim() }
          : { kind: parentKind };
      const env = await api.javaExecJARLoad(siteId, {
        action: opts.artifactId ? 'load_memory' : mode === 'disk' ? 'load_disk' : 'load_memory',
        path: mode === 'disk' && !opts.artifactId ? diskPath.trim() : undefined,
        jar_bytes_b64: mode === 'memory' && !opts.artifactId ? jarB64.trim() : undefined,
        artifact_id: opts.artifactId,
        label: label.trim() || undefined,
        parent,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      if (env.status === 'ok') {
        const jid = typeof env.data?.jar_id === 'string' ? env.data.jar_id : '';
        if (jid) setSelectedJarId(jid);
        await refreshHandles();
        if (!op.isAlive()) return;
        onAfterRun?.();
      } else {
        onError(`${env.error_code}: ${env.error_message}`);
      }
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleLoadClick = () => {
    if (controlsDisabled) return;
    if (mode === 'memory') {
      onRequestConfirm({
        title: t('je.confirm_jar_load_mem_title'),
        description: t('je.confirm_jar_load_mem_desc'),
        destructive: true,
        onConfirm: () => runLoad({}),
      });
      return;
    }
    void runLoad({});
  };

  const handleLoadStaged = () => {
    if (controlsDisabled || !stagedArtifact?.artifactId) return;
    onRequestConfirm({
      title: t('je.confirm_jar_load_mem_title'),
      description: t('je.confirm_jar_load_mem_desc'),
      destructive: true,
      onConfirm: () => runLoad({ artifactId: stagedArtifact.artifactId }),
    });
  };

  const handleListClasses = async (jid?: string) => {
    const target = jid || selectedJarId;
    if (controlsDisabled || !target) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecJARInspect(siteId, {
        action: 'list_classes',
        jar_id: target,
        query: query.trim() || undefined,
        limit: 500,
        include_resources: includeRes,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setClasses(((env.data?.classes as string[]) || []).slice());
      setResources(((env.data?.resources as string[]) || []).slice());
      const mc = typeof env.data?.main_class === 'string' ? env.data.main_class : '';
      if (mc && !invokeClass) setInvokeClass(mc);
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleDescribe = async (className?: string, resourceName?: string) => {
    if (controlsDisabled || !selectedJarId) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecJARInspect(siteId, {
        action: 'describe',
        jar_id: selectedJarId,
        class_name: className,
        resource_name: resourceName,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setDescribed(env.data || null);
      if (className) setInvokeClass(className);
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleInvoke = async (action: 'invoke' | 'run_main') => {
    if (controlsDisabled || !selectedJarId) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecJARInvoke(siteId, {
        action,
        jar_id: selectedJarId,
        class_name: invokeClass.trim() || undefined,
        method: action === 'invoke' ? invokeMethod.trim() || 'run' : undefined,
        args: invokeArgs,
        timeout_ms: Number(invokeTimeout) || 10000,
      });
      if (!op.isCurrent()) return;
      onEnvelope(env);
      setInvokeResult(env.data || null);
      onAfterRun?.();
    } catch (err) {
      if (op.isCurrent()) {
        onError(formatErrorHint(err, locale));
      }
    } finally {
      op.end();
    }
  };

  const handleUnload = (jarId: string, force: boolean) => {
    if (controlsDisabled) return;
    onRequestConfirm({
      title: t('je.confirm_jar_unload_title'),
      description: t('je.confirm_jar_unload_desc', { jarId }),
      destructive: true,
      onConfirm: async () => {
        if (offlineCachedMode) return;
        const op = beginOp();
        onError(null);
        try {
          const env = await api.javaExecJARUnload(siteId, { jar_id: jarId, force });
          if (!op.isCurrent()) return;
          onEnvelope(env);
          if (env.status === 'ok') {
            await refreshHandles();
            if (!op.isAlive()) return;
            onAfterRun?.();
          } else {
            onError(`${env.error_code}: ${env.error_message}`);
          }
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

  return (
    <div className="flex flex-col gap-4" data-testid="java-exec-jar-panel">
      {stagedArtifact && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-primary/30 bg-primary/5 p-3 text-xs">
          <div className="flex flex-col gap-1">
            <span className="font-semibold text-foreground">{t('je.jar_staged_title')}</span>
            <span className="font-mono text-2xs text-muted-foreground">
              {t('je.jar_staged_meta', {
                className: stagedArtifact.primaryClass,
                count: String(stagedArtifact.classes.length),
                release: String(stagedArtifact.targetRelease),
              })}
            </span>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {onDownloadArtifact && (
              <Button
                size="sm"
                variant="outline"
                data-testid="jar-download-staged-btn"
                aria-label={t('je.download_artifact')}
                disabled={controlsDisabled || !stagedArtifact.artifactId}
                onClick={() => onDownloadArtifact(stagedArtifact)}
              >
                {t('je.download_artifact')}
              </Button>
            )}
            <Button
              size="sm"
              data-testid="jar-load-staged-btn"
              disabled={controlsDisabled || !stagedArtifact.artifactId || parentInvalid}
              onClick={handleLoadStaged}
            >
              {t('je.jar_load_staged_btn')}
            </Button>
          </div>
        </div>
      )}

      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold text-foreground">{t('je.jar_load_title')}</h3>
          <SegmentedControl
            value={mode}
            disabled={controlsDisabled}
            onValueChange={(v) => setMode(v)}
          >
            <SegmentedControlItem value="memory" data-testid="jar-mode-memory">
              {t('je.jar_mode_memory')}
            </SegmentedControlItem>
            <SegmentedControlItem value="disk" data-testid="jar-mode-disk">
              {t('je.jar_mode_disk')}
            </SegmentedControlItem>
          </SegmentedControl>
        </div>

        {mode === 'disk' ? (
          <Field>
            <FieldLabel>{t('je.jar_path_label')}</FieldLabel>
            <Input
              data-testid="jar-disk-path"
              value={diskPath}
              onChange={(e) => setDiskPath(e.target.value)}
              placeholder="/opt/app/lib/helper.jar"
              disabled={controlsDisabled}
            />
          </Field>
        ) : (
          <div className="flex flex-col gap-2">
            <Field>
              <FieldLabel>{t('je.jar_file_label')}</FieldLabel>
              <Input
                type="file"
                accept=".jar,.zip"
                disabled={controlsDisabled}
                onChange={(e) => void handleFilePick(e)}
              />
            </Field>
            <Field>
              <FieldLabel>{t('je.jar_b64_label')}</FieldLabel>
              <Textarea
                data-testid="jar-memory-b64"
                rows={3}
                className="font-mono text-xs"
                value={jarB64}
                onChange={(e) => setJarB64(e.target.value)}
                disabled={controlsDisabled}
              />
            </Field>
          </div>
        )}

        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel>{t('je.jar_label_opt')}</FieldLabel>
            <Input
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder="helper.jar"
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel>{t('je.parent_loader')}</FieldLabel>
            <SegmentedControl
              value={parentKind}
              disabled={controlsDisabled}
              onValueChange={(v) => setParentKind(v)}
            >
              <SegmentedControlItem value="jdk_only">
                {t('je.parent_jdk_only_short')}
              </SegmentedControlItem>
              <SegmentedControlItem value="target_tccl">
                {t('je.parent_tccl_short')}
              </SegmentedControlItem>
              <SegmentedControlItem value="target_system">
                {t('je.parent_system_short')}
              </SegmentedControlItem>
              <SegmentedControlItem value="jar">{t('je.parent_jar_short')}</SegmentedControlItem>
            </SegmentedControl>
          </Field>
          {parentKind === 'jar' && (
            <Field>
              <FieldLabel htmlFor="jar-parent-id">{t('je.parent_jar_id_label')}</FieldLabel>
              <Input
                id="jar-parent-id"
                value={parentJarId}
                onChange={(e) => setParentJarId(e.target.value)}
                placeholder={t('je.jar_parent_id_ph')}
                aria-label={t('je.parent_jar_id_label')}
                disabled={controlsDisabled}
              />
            </Field>
          )}
        </div>

        <div className="flex items-center gap-2">
          <Button
            data-testid="jar-load-btn"
            disabled={controlsDisabled || loadPayloadMissing || parentInvalid}
            onClick={handleLoadClick}
          >
            {t('je.jar_load_btn')}
          </Button>
          <Button
            variant="outline"
            data-testid="jar-refresh-handles-btn"
            disabled={controlsDisabled}
            onClick={() => void refreshHandles()}
          >
            {t('je.jar_refresh_handles')}
          </Button>
        </div>
      </section>

      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex items-center justify-between gap-2">
          <h3 className="text-sm font-semibold text-foreground">{t('je.jar_active_handles')}</h3>
          <Badge variant="outline">{handles.length}</Badge>
        </div>
        {handles.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t('je.jar_no_handles')}</p>
        ) : (
          <div className="flex flex-col gap-2">
            {handles.map((h) => (
              <div
                key={h.jar_id}
                data-testid={`jar-handle-${h.jar_id}`}
                className={`flex flex-wrap items-center justify-between gap-2 rounded-lg border p-2 text-xs ${
                  selectedJarId === h.jar_id ? 'border-primary bg-primary/5' : 'border-border'
                }`}
              >
                <button
                  type="button"
                  disabled={controlsDisabled}
                  className="flex flex-1 flex-wrap items-center gap-2 text-left disabled:pointer-events-none disabled:opacity-50"
                  onClick={() => {
                    setSelectedJarId(h.jar_id);
                    if (h.main_class) setInvokeClass(h.main_class);
                  }}
                >
                  <code className="font-mono font-semibold text-foreground">{h.jar_id}</code>
                  <Badge variant="secondary">{h.mode}</Badge>
                  <span>{h.label}</span>
                  <span className="text-muted-foreground">
                    {t('je.jar_class_count_short', { count: String(h.class_count ?? 0) })}
                  </span>
                  {h.multi_release === '1' && (
                    <Badge variant="outline">{t('je.jar_mr_badge')}</Badge>
                  )}
                </button>
                <div className="flex items-center gap-1">
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={controlsDisabled}
                    onClick={() => void handleListClasses(h.jar_id)}
                  >
                    {t('je.jar_list_btn')}
                  </Button>
                  <Button
                    size="sm"
                    variant="destructive"
                    data-testid={`jar-unload-${h.jar_id}`}
                    disabled={controlsDisabled}
                    onClick={() => handleUnload(h.jar_id, false)}
                  >
                    {t('je.jar_unload_btn')}
                  </Button>
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={controlsDisabled}
                    onClick={() => handleUnload(h.jar_id, true)}
                  >
                    {t('je.jar_force_unload_btn')}
                  </Button>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="text-sm font-semibold text-foreground">{t('je.jar_browse_title')}</h3>
          <div className="flex items-center gap-2 text-xs">
            <Switch
              checked={includeRes}
              onCheckedChange={setIncludeRes}
              disabled={controlsDisabled}
            />
            <span>{t('je.jar_include_res')}</span>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Input
            className="max-w-xs"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t('je.jar_filter_ph')}
            disabled={controlsDisabled}
            data-testid="jar-filter-input"
          />
          <Button
            variant="outline"
            data-testid="jar-list-classes-btn"
            disabled={controlsDisabled || !selectedJarId}
            onClick={() => void handleListClasses()}
          >
            {t('je.jar_list_btn')}
          </Button>
        </div>
        {(classes.length > 0 || resources.length > 0) && (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
            <ScrollArea
              variant="compact"
              className="max-h-48 rounded-md border border-border"
              viewportClassName="p-2"
            >
              <div className="flex flex-col gap-1">
                {classes.map((cn) => (
                  <button
                    key={cn}
                    type="button"
                    disabled={controlsDisabled}
                    data-testid="jar-class-item"
                    className="truncate rounded-sm px-2 py-1 text-left font-mono text-2xs hover:bg-muted disabled:pointer-events-none disabled:opacity-50"
                    onClick={() => void handleDescribe(cn)}
                  >
                    {cn}
                  </button>
                ))}
                {resources.map((rn) => (
                  <button
                    key={rn}
                    type="button"
                    disabled={controlsDisabled}
                    data-testid="jar-resource-item"
                    className="truncate rounded-sm px-2 py-1 text-left font-mono text-2xs text-muted-foreground hover:bg-muted disabled:pointer-events-none disabled:opacity-50"
                    onClick={() => void handleDescribe(undefined, rn)}
                  >
                    {rn}
                  </button>
                ))}
              </div>
            </ScrollArea>
            {described && (
              <ScrollArea
                variant="compact"
                className="max-h-48 rounded-md border border-border bg-muted/30"
                viewportClassName="p-2"
              >
                <pre className="whitespace-pre-wrap break-all font-mono text-3xs">
                  {JSON.stringify(described, null, 2)}
                </pre>
              </ScrollArea>
            )}
          </div>
        )}
      </section>

      <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
        <h3 className="text-sm font-semibold text-foreground">{t('je.jar_invoke_title')}</h3>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
          <Field>
            <FieldLabel>{t('je.jar_class_label')}</FieldLabel>
            <Input
              data-testid="jar-invoke-class"
              value={invokeClass}
              onChange={(e) => setInvokeClass(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel>{t('je.jar_method_label')}</FieldLabel>
            <Input
              data-testid="jar-invoke-method"
              value={invokeMethod}
              onChange={(e) => setInvokeMethod(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
          <Field>
            <FieldLabel>{t('je.native_timeout_ms')}</FieldLabel>
            <Input
              value={invokeTimeout}
              onChange={(e) => setInvokeTimeout(e.target.value)}
              disabled={controlsDisabled}
            />
          </Field>
        </div>
        <Field>
          <FieldLabel>{t('je.jar_args_label')}</FieldLabel>
          <Textarea
            rows={2}
            className="font-mono text-xs"
            value={invokeArgs}
            onChange={(e) => setInvokeArgs(e.target.value)}
            disabled={controlsDisabled}
          />
        </Field>
        <div className="flex items-center gap-2">
          <Button
            data-testid="jar-invoke-btn"
            disabled={controlsDisabled || !selectedJarId}
            onClick={() => void handleInvoke('invoke')}
          >
            {t('je.jar_invoke_btn')}
          </Button>
          <Button
            variant="outline"
            data-testid="jar-run-main-btn"
            disabled={controlsDisabled || !selectedJarId}
            onClick={() => void handleInvoke('run_main')}
          >
            {t('je.jar_run_main_btn')}
          </Button>
        </div>
        {invokeResult && (
          <ScrollArea
            variant="compact"
            className="max-h-48 rounded-md border border-border bg-muted/30"
            viewportClassName="p-2"
          >
            <pre
              data-testid="jar-invoke-result"
              className="whitespace-pre-wrap break-all font-mono text-2xs"
            >
              {JSON.stringify(invokeResult, null, 2)}
            </pre>
          </ScrollArea>
        )}
      </section>
    </div>
  );
};
