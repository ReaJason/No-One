import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { CodeIcon, PlayIcon, Upload01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Switch } from '@/components/ui/switch';
import { Textarea } from '@/components/ui/textarea';
import { useI18n } from '@/lib/i18n';
import {
  buildJavaJARParentSpec,
  bytesToBase64,
  type SnippetHandoffArtifact,
} from '@/lib/java/javaExecHelpers';
import type { JavaExecEnvelope, JavaJARHandle, JavaJARParentKind } from '@/types';
import type { JavaExecConfirmState } from './JavaExecConfirmDialog';

const JAR_INLINE_THRESHOLD = 256 * 1024;
const JAR_CHUNK_BYTES = 256 * 1024;

async function computeSha256Hex(bytes: Uint8Array): Promise<string | undefined> {
  try {
    if (typeof crypto === 'undefined' || !crypto.subtle) return undefined;
    const copy = new Uint8Array(bytes.byteLength);
    copy.set(bytes);
    const digest = await crypto.subtle.digest('SHA-256', copy.buffer);
    return Array.from(new Uint8Array(digest))
      .map((b) => b.toString(16).padStart(2, '0'))
      .join('');
  } catch {
    return undefined;
  }
}

export interface JarInvokePrefill {
  nonce: number;
  jarId: string;
  className: string;
  method: string;
}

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
  onConstructInCode?: (jarId: string, className: string) => void;
  onAfterRun?: () => void;
  onBusyChange?: (busy: boolean) => void;
  initialAction?: 'jar_list';
  onInitialActionHandled?: () => void;
  invokePrefill?: JarInvokePrefill | null;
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
  onConstructInCode,
  onAfterRun,
  onBusyChange,
  initialAction,
  onInitialActionHandled,
  invokePrefill,
}) => {
  const { t, locale } = useI18n();
  const [mode, setMode] = useState<'disk' | 'memory'>('memory');
  const [diskPath, setDiskPath] = useState('');
  const [label, setLabel] = useState('');
  const [jarB64, setJarB64] = useState('');
  const [parentKind, setParentKind] = useState<JavaJARParentKind>('jdk_only');
  const [parentJarIds, setParentJarIds] = useState('');
  const [parentLoaderId, setParentLoaderId] = useState('');
  const [busy, setBusy] = useState(false);
  const [dragActive, setDragActive] = useState(false);
  const [uploadProgress, setUploadProgress] = useState<{ uploaded: number; total: number } | null>(
    null
  );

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

  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const mountedRef = useRef(true);
  const siteGenRef = useRef(0);
  const reqSeqRef = useRef(0);
  const activeOpsRef = useRef(0);
  const onBusyChangeRef = useRef(onBusyChange);
  onBusyChangeRef.current = onBusyChange;

  useEffect(() => {
    mountedRef.current = true;
    siteGenRef.current += 1;
    return () => {
      mountedRef.current = false;
      siteGenRef.current += 1;
      reqSeqRef.current += 1;
      activeOpsRef.current = 0;
      onBusyChangeRef.current?.(false);
    };
  }, [siteId]);

  useEffect(() => {
    if (handles.length === 0) {
      setSelectedJarId((prev) => (prev ? '' : prev));
      return;
    }
    setSelectedJarId((prev) => (handles.some((h) => h.jar_id === prev) ? prev : handles[0].jar_id));
  }, [handles]);

  useEffect(() => {
    if (!invokePrefill) return;
    if (invokePrefill.jarId) setSelectedJarId(invokePrefill.jarId);
    if (invokePrefill.className) setInvokeClass(invokePrefill.className);
    if (invokePrefill.method) setInvokeMethod(invokePrefill.method);
  }, [invokePrefill]);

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
          setUploadProgress(null);
          onBusyChangeRef.current?.(false);
        }
      },
    };
  }, []);

  const controlsDisabled = offlineCachedMode || busy;
  const resolvedParent = buildJavaJARParentSpec({
    mode: parentKind,
    manualJarIds: parentJarIds,
    loaderId: parentLoaderId,
  });
  const parentInvalid = Boolean(resolvedParent.error);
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

  const autoSyncedSiteRef = useRef<string>('');

  useEffect(() => {
    if (initialAction !== 'jar_list') return;
    autoSyncedSiteRef.current = siteId;
    onInitialActionHandled?.();
    if (!offlineCachedMode) {
      void refreshHandles();
    }
  }, [initialAction, offlineCachedMode, onInitialActionHandled, refreshHandles, siteId]);

  useEffect(() => {
    if (offlineCachedMode || initialAction === 'jar_list') return;
    if (handles.length > 0 || autoSyncedSiteRef.current === siteId) return;
    autoSyncedSiteRef.current = siteId;
    void refreshHandles();
  }, [handles.length, initialAction, offlineCachedMode, refreshHandles, siteId]);

  const mountMemoryBytes = useCallback(
    async (bytes: Uint8Array, fileLabel: string) => {
      if (offlineCachedMode || !resolvedParent.spec) return;
      const op = beginOp();
      onError(null);
      try {
        let env: JavaExecEnvelope<Record<string, unknown>>;
        if (bytes.byteLength > JAR_INLINE_THRESHOLD) {
          const sha256 = await computeSha256Hex(bytes);
          if (!op.isAlive()) return;
          setUploadProgress({ uploaded: 0, total: bytes.byteLength });
          const beginEnv = await api.javaExecJARLoad(siteId, {
            action: 'assemble_begin',
            total_bytes: bytes.byteLength,
            sha256,
          });
          if (!op.isAlive()) return;
          const uploadId =
            typeof beginEnv.data?.upload_id === 'string' ? beginEnv.data.upload_id : '';
          if (beginEnv.status !== 'ok' || !uploadId) {
            onEnvelope(beginEnv);
            onError(`${beginEnv.error_code ?? 'upload_failed'}: ${beginEnv.error_message ?? ''}`);
            return;
          }
          try {
            for (let off = 0; off < bytes.byteLength; off += JAR_CHUNK_BYTES) {
              const end = Math.min(off + JAR_CHUNK_BYTES, bytes.byteLength);
              const chunkEnv = await api.javaExecJARLoad(siteId, {
                action: 'assemble_append',
                upload_id: uploadId,
                chunk_b64: bytesToBase64(bytes.subarray(off, end)),
              });
              if (!op.isAlive()) return;
              if (chunkEnv.status !== 'ok') {
                onEnvelope(chunkEnv);
                onError(
                  `${chunkEnv.error_code ?? 'upload_failed'}: ${chunkEnv.error_message ?? ''}`
                );
                await api.javaExecJARLoad(siteId, {
                  action: 'assemble_abort',
                  upload_id: uploadId,
                });
                return;
              }
              setUploadProgress({ uploaded: end, total: bytes.byteLength });
            }
            env = await api.javaExecJARLoad(siteId, {
              action: 'assemble_commit',
              upload_id: uploadId,
              label: fileLabel || undefined,
              parent: resolvedParent.spec,
            });
          } catch (chunkErr) {
            try {
              await api.javaExecJARLoad(siteId, {
                action: 'assemble_abort',
                upload_id: uploadId,
              });
            } catch {
              // ignore cleanup errors
            }
            throw chunkErr;
          }
        } else {
          env = await api.javaExecJARLoad(siteId, {
            action: 'load_memory',
            jar_bytes_b64: bytesToBase64(bytes),
            label: fileLabel || undefined,
            parent: resolvedParent.spec,
          });
        }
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
    },
    [
      beginOp,
      locale,
      offlineCachedMode,
      onAfterRun,
      onEnvelope,
      onError,
      refreshHandles,
      resolvedParent.spec,
      siteId,
    ]
  );

  const handleJarFile = useCallback(
    async (file: File, autoMount: boolean) => {
      if (controlsDisabled) return;
      const buf = new Uint8Array(await file.arrayBuffer());
      if (!mountedRef.current) return;
      const effectiveLabel = label.trim() || file.name;
      setLabel(effectiveLabel);
      setMode('memory');
      if (autoMount && !parentInvalid) {
        await mountMemoryBytes(buf, effectiveLabel);
      } else {
        setJarB64(bytesToBase64(buf));
      }
    },
    [controlsDisabled, label, mountMemoryBytes, parentInvalid]
  );

  const handleFilePick = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    await handleJarFile(file, true);
  };

  const handleDrop = (e: React.DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    setDragActive(false);
    if (controlsDisabled) return;
    const file = e.dataTransfer.files?.[0];
    if (file) {
      void handleJarFile(file, true);
    }
  };

  const runLoad = async (opts: { artifactId?: string }) => {
    if (offlineCachedMode || !resolvedParent.spec) return;
    const op = beginOp();
    onError(null);
    try {
      const env = await api.javaExecJARLoad(siteId, {
        action: opts.artifactId ? 'load_memory' : mode === 'disk' ? 'load_disk' : 'load_memory',
        path: mode === 'disk' && !opts.artifactId ? diskPath.trim() : undefined,
        jar_bytes_b64: mode === 'memory' && !opts.artifactId ? jarB64.trim() : undefined,
        artifact_id: opts.artifactId,
        label: label.trim() || undefined,
        parent: resolvedParent.spec,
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
    if (mode === 'disk') {
      onRequestConfirm({
        title: t('je.confirm_jar_load_disk_title'),
        description: t('je.confirm_jar_load_disk_desc', { path: diskPath.trim() }),
        destructive: true,
        onConfirm: () => runLoad({}),
      });
      return;
    }
    void runLoad({});
  };

  const handleLoadStaged = () => {
    if (controlsDisabled || !stagedArtifact?.artifactId) return;
    void runLoad({ artifactId: stagedArtifact.artifactId });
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
      setSelectedJarId(target);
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

  const executeUnload = async (jarId: string, force: boolean) => {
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
  };

  const handleUnload = (jarId: string, force: boolean) => {
    if (controlsDisabled) return;
    if (force) {
      onRequestConfirm({
        title: t('je.confirm_jar_force_unload_title'),
        description: t('je.confirm_jar_force_unload_desc', { jarId }),
        destructive: true,
        onConfirm: () => executeUnload(jarId, true),
      });
      return;
    }
    void executeUnload(jarId, false);
  };

  return (
    <div className="flex flex-col gap-3" data-testid="java-exec-jar-panel">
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
                type="button"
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
              type="button"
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
            size="sm"
            value={mode}
            disabled={controlsDisabled}
            onValueChange={(v) => setMode(v === 'disk' ? 'disk' : 'memory')}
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
          <div className="flex flex-col gap-3">
            <div
              onDragOver={(e) => {
                e.preventDefault();
                if (!controlsDisabled) setDragActive(true);
              }}
              onDragLeave={() => setDragActive(false)}
              onDrop={handleDrop}
              data-testid="jar-dropzone"
              className={cn(
                'flex flex-wrap items-center justify-between gap-3 rounded-lg border border-dashed p-3 text-xs transition-colors',
                dragActive ? 'border-primary bg-primary/5' : 'border-border bg-muted/20'
              )}
            >
              <div className="flex min-w-0 items-center gap-2">
                <HugeiconsIcon
                  icon={Upload01Icon}
                  strokeWidth={2}
                  className="size-4 shrink-0 text-muted-foreground"
                />
                <div className="flex min-w-0 flex-col gap-1">
                  <span className="font-medium text-foreground">{t('je.jar_drop_title')}</span>
                  <span className="text-2xs text-muted-foreground">{t('je.jar_drop_desc')}</span>
                </div>
              </div>
              <input
                ref={fileInputRef}
                type="file"
                accept=".jar,.zip"
                className="hidden"
                disabled={controlsDisabled}
                onChange={(e) => void handleFilePick(e)}
                data-testid="jar-file-input"
              />
              <Button
                type="button"
                size="sm"
                variant="outline"
                disabled={controlsDisabled || parentInvalid}
                onClick={() => fileInputRef.current?.click()}
              >
                {t('je.jar_file_label')}
              </Button>
            </div>

            {uploadProgress && (
              <div className="rounded-md border border-status-info-border bg-status-info-subtle px-3 py-2 font-mono text-2xs text-status-info-fg">
                {t('je.jar_upload_progress', {
                  uploaded: formatBytes(uploadProgress.uploaded),
                  total: formatBytes(uploadProgress.total),
                })}
              </div>
            )}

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
          <Field className="md:col-span-2">
            <FieldLabel>{t('je.parent_loader')}</FieldLabel>
            <SegmentedControl
              size="sm"
              value={parentKind}
              disabled={controlsDisabled}
              onValueChange={setParentKind}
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
              <SegmentedControlItem value="jars">{t('je.parent_jar_short')}</SegmentedControlItem>
              <SegmentedControlItem value="loader">
                {t('je.parent_loader_id_tab')}
              </SegmentedControlItem>
            </SegmentedControl>
          </Field>
        </div>

        {(parentKind === 'jar' || parentKind === 'jars') && (
          <Field>
            <FieldLabel htmlFor="jar-parent-id">{t('je.parent_jar_id_label')}</FieldLabel>
            <div className="flex flex-col gap-2">
              {handles.length > 0 && (
                <div className="flex flex-wrap items-center gap-1">
                  {handles.map((h) => {
                    const currentIds = parentJarIds
                      .split(/[\s,]+/)
                      .map((id) => id.trim())
                      .filter(Boolean);
                    const selected = currentIds.includes(h.jar_id);
                    return (
                      <Button
                        key={h.jar_id}
                        type="button"
                        size="xs"
                        variant={selected ? 'default' : 'outline'}
                        disabled={controlsDisabled}
                        onClick={() => {
                          const next = selected
                            ? currentIds.filter((id) => id !== h.jar_id)
                            : [...currentIds, h.jar_id];
                          setParentJarIds(next.join(', '));
                        }}
                      >
                        <span className="font-mono">{h.label || h.jar_id}</span>
                      </Button>
                    );
                  })}
                </div>
              )}
              <Input
                id="jar-parent-id"
                value={parentJarIds}
                onChange={(e) => setParentJarIds(e.target.value)}
                placeholder={t('je.parent_jars_manual_ph')}
                aria-label={t('je.parent_jar_id_label')}
                disabled={controlsDisabled}
              />
              <span className="text-2xs text-muted-foreground">
                {t('je.jar_parent_multi_hint')}
              </span>
            </div>
          </Field>
        )}

        <div className="flex flex-col gap-1 rounded-md border border-status-info-border bg-status-info-subtle px-3 py-2 text-2xs text-status-info-fg">
          <span className="font-semibold">{t('je.jar_spi_hint_title')}</span>
          <span>{t('je.jar_spi_hint_desc')}</span>
        </div>

        {parentKind === 'loader' && (
          <Field>
            <FieldLabel htmlFor="jar-parent-loader-id">{t('je.parent_loader_id_label')}</FieldLabel>
            <Input
              id="jar-parent-loader-id"
              value={parentLoaderId}
              onChange={(e) => setParentLoaderId(e.target.value)}
              placeholder={t('je.parent_loader_id_ph')}
              className="font-mono"
              disabled={controlsDisabled}
            />
          </Field>
        )}

        <div className="flex items-center gap-2">
          <Button
            type="button"
            data-testid="jar-load-btn"
            disabled={controlsDisabled || loadPayloadMissing || parentInvalid}
            onClick={handleLoadClick}
          >
            {t('je.jar_load_btn')}
          </Button>
          <Button
            type="button"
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
          <Badge variant="outline">
            <span className="truncate">{handles.length}</span>
          </Badge>
        </div>
        {handles.length === 0 ? (
          <p className="text-xs text-muted-foreground">{t('je.jar_no_handles')}</p>
        ) : (
          <div className="flex flex-col gap-2">
            {handles.map((h) => (
              <div
                key={h.jar_id}
                data-testid={`jar-handle-${h.jar_id}`}
                className={cn(
                  'flex flex-wrap items-center justify-between gap-2 rounded-lg border p-2 text-xs',
                  selectedJarId === h.jar_id ? 'border-primary bg-primary/5' : 'border-border'
                )}
              >
                <button
                  type="button"
                  disabled={controlsDisabled}
                  className="flex min-w-0 flex-1 flex-wrap items-center gap-2 text-left disabled:pointer-events-none disabled:opacity-50"
                  onClick={() => {
                    setSelectedJarId(h.jar_id);
                    if (h.main_class) setInvokeClass(h.main_class);
                  }}
                >
                  <code className="font-mono font-semibold text-foreground">{h.jar_id}</code>
                  <Badge variant="secondary">
                    <span className="truncate">{h.mode}</span>
                  </Badge>
                  <span className="truncate">{h.label}</span>
                  <span className="text-muted-foreground">
                    {t('je.jar_class_count_short', { count: String(h.class_count ?? 0) })}
                  </span>
                  {h.multi_release === '1' && (
                    <Badge variant="outline">
                      <span className="truncate">{t('je.jar_mr_badge')}</span>
                    </Badge>
                  )}
                </button>
                <div className="flex items-center gap-1">
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    disabled={controlsDisabled}
                    onClick={() => void handleListClasses(h.jar_id)}
                  >
                    {t('je.jar_list_btn')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid={`jar-unload-${h.jar_id}`}
                    disabled={controlsDisabled}
                    onClick={() => handleUnload(h.jar_id, false)}
                  >
                    {t('je.jar_unload_btn')}
                  </Button>
                  <Button
                    type="button"
                    size="sm"
                    variant="destructive-ghost"
                    data-testid={`jar-force-unload-${h.jar_id}`}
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
            aria-label={t('je.jar_filter_ph')}
            placeholder={t('je.jar_filter_ph')}
            disabled={controlsDisabled}
            data-testid="jar-filter-input"
          />
          <Button
            type="button"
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
              className="max-h-64 rounded-md border border-border"
              viewportClassName="p-2"
            >
              <div className="flex flex-col gap-1">
                {classes.map((clsName) => (
                  <div
                    key={clsName}
                    className="flex items-center justify-between gap-2 rounded-sm px-2 py-1 hover:bg-muted/60"
                  >
                    <button
                      type="button"
                      disabled={controlsDisabled}
                      data-testid="jar-class-item"
                      className="min-w-0 flex-1 truncate text-left font-mono text-2xs text-foreground disabled:pointer-events-none disabled:opacity-50"
                      onClick={() => void handleDescribe(clsName)}
                    >
                      {clsName}
                    </button>
                    <div className="flex shrink-0 items-center gap-1">
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        data-testid="jar-class-fill-invoke"
                        disabled={controlsDisabled}
                        onClick={() => {
                          setInvokeClass(clsName);
                          void handleDescribe(clsName);
                        }}
                      >
                        <HugeiconsIcon icon={PlayIcon} strokeWidth={2} data-icon="inline-start" />
                        {t('je.jar_fill_invoke_btn')}
                      </Button>
                      {onConstructInCode && selectedJarId && (
                        <Button
                          type="button"
                          size="xs"
                          variant="secondary"
                          data-testid="jar-class-construct-in-code"
                          disabled={offlineCachedMode}
                          onClick={() => onConstructInCode(selectedJarId, clsName)}
                        >
                          <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                          {t('je.jar_construct_code_btn')}
                        </Button>
                      )}
                    </div>
                  </div>
                ))}
                {resources.map((rn) => {
                  const isSpi = rn.startsWith('META-INF/services/');
                  return (
                    <button
                      key={rn}
                      type="button"
                      disabled={controlsDisabled}
                      data-testid="jar-resource-item"
                      className="flex items-center justify-between gap-2 rounded-sm px-2 py-1 text-left font-mono text-2xs text-muted-foreground hover:bg-muted disabled:pointer-events-none disabled:opacity-50"
                      onClick={() => void handleDescribe(undefined, rn)}
                    >
                      <span className="min-w-0 truncate">{rn}</span>
                      {isSpi && (
                        <Badge variant="info" className="shrink-0 text-3xs">
                          <span>{t('je.jar_spi_badge')}</span>
                        </Badge>
                      )}
                    </button>
                  );
                })}
              </div>
            </ScrollArea>
            {described && (
              <ScrollArea
                variant="compact"
                className="max-h-64 rounded-md border border-border bg-muted/30"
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
            type="button"
            data-testid="jar-invoke-btn"
            disabled={controlsDisabled || !selectedJarId}
            onClick={() => void handleInvoke('invoke')}
          >
            {t('je.jar_invoke_btn')}
          </Button>
          <Button
            type="button"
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
