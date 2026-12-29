import React, { useCallback, useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { HttpDownloadDetail } from '@/components/plugins/HttpDownloadDetail';
import { HttpDownloadProbeResult } from '@/components/plugins/HttpDownloadProbeResult';
import { PluginSchemaForm } from '@/components/plugins/PluginSchemaForm';
import { HttpDownloadTaskList } from '@/components/plugins/HttpDownloadTaskList';
import {
  canRestartHTTPDownload,
  canResumeHTTPDownload,
  httpDownloadErrorLabelKey,
  isHTTPDownloadActive,
  isHTTPDownloadTerminal,
  type HttpDownloadStatusFilter,
} from '@/components/plugins/httpDownloadUi';
import { extractParentDirectory } from '@/components/plugins/pluginCatalog';
import type { PluginFormSubmitPayload } from '@/components/plugins/pluginForm';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { pushToast } from '@/components/ui/toast';
import { ApiError } from '@/lib/errors';
import { useI18n } from '@/lib/i18n';
import type {
  HttpDownloadListResponse,
  HttpDownloadProbeResult as ProbeResult,
  HttpDownloadSummary,
  HttpDownloadTask,
  PluginArgDefinition,
} from '@/types';

interface Props {
  siteId: string;
  schema: PluginArgDefinition[];
  disabled: boolean;
  offlineCachedMode?: boolean;
  onOpenPathInFiles?: (dirPath: string) => void;
  onPluginInvoked?: () => void;
}

const EMPTY_SUMMARY: HttpDownloadSummary = {
  total: 0,
  active: 0,
  queued: 0,
  running: 0,
  completed: 0,
  failed: 0,
  canceled: 0,
  canceling: 0,
  interrupted: 0,
};

export const HttpDownloadPanel: React.FC<Props> = ({
  siteId,
  schema,
  disabled,
  offlineCachedMode = false,
  onOpenPathInFiles,
  onPluginInvoked,
}) => {
  const { t } = useI18n();
  const [tasks, setTasks] = useState<HttpDownloadTask[]>([]);
  const [summary, setSummary] = useState<HttpDownloadSummary>(EMPTY_SUMMARY);
  const [statusFilter, setStatusFilter] = useState<HttpDownloadStatusFilter>('');
  const [loading, setLoading] = useState(false);
  const [listError, setListError] = useState('');
  const [selectedTaskId, setSelectedTaskId] = useState<string | null>(null);
  const [selectedTask, setSelectedTask] = useState<HttpDownloadTask | null>(null);
  const [formBusy, setFormBusy] = useState<'' | 'start' | 'probe'>('');
  const [actionError, setActionError] = useState('');
  const [probeError, setProbeError] = useState('');
  const [probeResult, setProbeResult] = useState<ProbeResult | null>(null);
  const [taskBusyKey, setTaskBusyKey] = useState('');
  const mountedRef = useRef(true);
  const listSeqRef = useRef(0);
  const detailSeqRef = useRef(0);
  const probeSeqRef = useRef(0);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const describeError = useCallback(
    (err: unknown): string => {
      if (err instanceof ApiError) {
        const key = httpDownloadErrorLabelKey(err.code);
        if (key) return `${t(key)}: ${err.message || err.code}`;
      }
      return formatErrorHint(err);
    },
    [t]
  );

  const loadTasks = useCallback(
    async (silent = false) => {
      if (offlineCachedMode) return;
      const seq = ++listSeqRef.current;
      if (!silent) setLoading(true);
      try {
        const res: HttpDownloadListResponse = await api.listSiteHttpDownloads(siteId, {
          status: statusFilter || undefined,
          limit: 200,
          offset: 0,
        });
        if (!mountedRef.current || seq !== listSeqRef.current) return;
        setTasks(res.tasks);
        setSummary(res.summary);
        setListError('');
        setSelectedTask((prev) => {
          if (!prev) return prev;
          const fresh = res.tasks.find((item) => item.id === prev.id);
          if (!fresh) return prev;
          if (fresh.status !== prev.status || fresh.updated_at !== prev.updated_at) {
            return fresh;
          }
          return prev;
        });
      } catch (err) {
        if (!mountedRef.current || seq !== listSeqRef.current) return;
        if (!silent) setListError(describeError(err));
      } finally {
        if (mountedRef.current && seq === listSeqRef.current) setLoading(false);
      }
    },
    [describeError, offlineCachedMode, siteId, statusFilter]
  );

  const loadDetail = useCallback(
    async (taskId: string, silent = false) => {
      const seq = ++detailSeqRef.current;
      try {
        const res = await api.getSiteHttpDownload(siteId, taskId);
        if (!mountedRef.current || seq !== detailSeqRef.current) return;
        setSelectedTask(res.task);
        setSelectedTaskId(taskId);
        if (!silent) setActionError('');
      } catch (err) {
        if (!mountedRef.current || seq !== detailSeqRef.current) return;
        if (!silent) {
          setActionError(describeError(err));
        }
      }
    },
    [describeError, siteId]
  );

  useEffect(() => {
    listSeqRef.current += 1;
    detailSeqRef.current += 1;
    probeSeqRef.current += 1;
    setTasks([]);
    setSummary(EMPTY_SUMMARY);
    setStatusFilter('');
    setListError('');
    setSelectedTaskId(null);
    setSelectedTask(null);
    setFormBusy('');
    setTaskBusyKey('');
    setActionError('');
    setProbeError('');
    setProbeResult(null);
  }, [siteId]);

  useEffect(() => {
    if (!offlineCachedMode) void loadTasks(false);
  }, [loadTasks, offlineCachedMode]);

  const hasActiveTasks =
    summary.active > 0 ||
    summary.queued > 0 ||
    summary.running > 0 ||
    summary.canceling > 0 ||
    tasks.some((task) => isHTTPDownloadActive(task.status));
  const selectedActive = selectedTask ? isHTTPDownloadActive(selectedTask.status) : false;

  useEffect(() => {
    if (!hasActiveTasks || offlineCachedMode) return;
    const timer = window.setInterval(() => {
      void loadTasks(true);
      if (selectedTaskId && selectedActive) void loadDetail(selectedTaskId, true);
    }, 1000);
    return () => window.clearInterval(timer);
  }, [hasActiveTasks, loadDetail, loadTasks, offlineCachedMode, selectedActive, selectedTaskId]);

  function selectTask(task: HttpDownloadTask) {
    setSelectedTaskId(task.id);
    setSelectedTask(task);
    setActionError('');
    void loadDetail(task.id, false);
  }

  async function handleStart(payload: PluginFormSubmitPayload) {
    if (offlineCachedMode) return;
    setFormBusy('start');
    setActionError('');
    try {
      const res = await api.startSiteHttpDownload(siteId, payload.args);
      pushToast(t('httpdl.toast_started', { id: res.task.id }), 'success');
      setSelectedTaskId(res.task.id);
      setSelectedTask(res.task);
      if (statusFilter) {
        setStatusFilter('');
      } else {
        await loadTasks(true);
      }
      onPluginInvoked?.();
    } catch (err) {
      const message = describeError(err);
      setActionError(message);
      pushToast(message, 'error', 4500);
    } finally {
      if (mountedRef.current) setFormBusy('');
    }
  }

  async function handleProbe(payload: PluginFormSubmitPayload) {
    if (offlineCachedMode) return;
    const seq = ++probeSeqRef.current;
    setFormBusy('probe');
    setActionError('');
    setProbeError('');
    try {
      const result = await api.probeSiteHttpDownload(siteId, payload.args);
      if (!mountedRef.current || seq !== probeSeqRef.current) return;
      setProbeResult(result);
      pushToast(t('httpdl.toast_probe_ok'), 'success');
      onPluginInvoked?.();
    } catch (err) {
      if (!mountedRef.current || seq !== probeSeqRef.current) return;
      const message = describeError(err);
      setProbeError(message);
      pushToast(message, 'error', 4500);
    } finally {
      if (mountedRef.current && seq === probeSeqRef.current) setFormBusy('');
    }
  }

  async function handleCancel(task: HttpDownloadTask) {
    setTaskBusyKey(`cancel:${task.id}`);
    setActionError('');
    try {
      const res = await api.cancelSiteHttpDownload(siteId, task.id);
      if (selectedTaskId === task.id) setSelectedTask(res.task);
      pushToast(t('httpdl.toast_canceled', { id: task.id }), 'success');
      await loadTasks(true);
    } catch (err) {
      const message = describeError(err);
      setActionError(message);
      pushToast(message, 'error', 4500);
    } finally {
      if (mountedRef.current) setTaskBusyKey('');
    }
  }

  async function handleRetry(task: HttpDownloadTask, restart: boolean) {
    if (restart ? !canRestartHTTPDownload(task) : !canResumeHTTPDownload(task)) return;
    setTaskBusyKey(`${restart ? 'restart' : 'resume'}:${task.id}`);
    setActionError('');
    try {
      const res = await api.retrySiteHttpDownload(
        siteId,
        task.id,
        restart ? { restart: true } : { restart: false }
      );
      if (selectedTaskId === task.id) setSelectedTask(res.task);
      pushToast(
        t(restart ? 'httpdl.toast_retried_restart' : 'httpdl.toast_retried_resume', {
          id: task.id,
        }),
        'success'
      );
      await loadTasks(true);
    } catch (err) {
      const message = describeError(err);
      setActionError(message);
      pushToast(message, 'error', 4500);
    } finally {
      if (mountedRef.current) setTaskBusyKey('');
    }
  }

  async function handleDelete(task: HttpDownloadTask) {
    setTaskBusyKey(`delete:${task.id}`);
    setActionError('');
    try {
      await api.deleteSiteHttpDownload(siteId, task.id);
      if (selectedTaskId === task.id) {
        setSelectedTaskId(null);
        setSelectedTask(null);
      }
      pushToast(t('httpdl.toast_deleted', { id: task.id }), 'success');
      await loadTasks(true);
    } catch (err) {
      const message = describeError(err);
      setActionError(message);
      pushToast(message, 'error', 4500);
    } finally {
      if (mountedRef.current) setTaskBusyKey('');
    }
  }

  async function handleClear() {
    setTaskBusyKey('clear');
    setActionError('');
    try {
      const res = await api.clearSiteHttpDownloads(siteId);
      if (selectedTask && isHTTPDownloadTerminal(selectedTask.status)) {
        setSelectedTaskId(null);
        setSelectedTask(null);
      }
      pushToast(t('httpdl.toast_cleared', { count: res.cleared }), 'success');
      await loadTasks(true);
    } catch (err) {
      const message = describeError(err);
      setActionError(message);
      pushToast(message, 'error', 4500);
    } finally {
      if (mountedRef.current) setTaskBusyKey('');
    }
  }

  function handleOpenParent(task: HttpDownloadTask) {
    const destPath = task.request.dest_path;
    if (!destPath || !onOpenPathInFiles) return;
    onOpenPathInFiles(extractParentDirectory(destPath));
  }

  const formDisabled = disabled || offlineCachedMode;

  return (
    <div className="flex flex-col gap-4" data-testid="httpdl-panel">
      <div className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4">
        {offlineCachedMode && (
          <Alert
            className="border-status-warn-border bg-status-warn-subtle"
            data-testid="httpdl-offline-hint"
          >
            <AlertDescription className="text-xs text-status-warn-fg">
              {t('httpdl.offline_hint')}
            </AlertDescription>
          </Alert>
        )}

        {schema.length > 0 ? (
          <PluginSchemaForm
            key={siteId}
            pluginId="net.http_download"
            schema={schema}
            lockedAction="start"
            hideActionField
            disabled={formDisabled || formBusy === 'probe'}
            executing={formBusy === 'start'}
            submitLabel={t('httpdl.start_btn')}
            onExecute={(payload) => void handleStart(payload)}
            secondaryAction={{
              label: formBusy === 'probe' ? t('httpdl.probing') : t('httpdl.probe_btn'),
              actionValue: 'probe',
              testId: 'httpdl-probe-btn',
              disabled: formDisabled || formBusy === 'start',
              onClick: (payload) => void handleProbe(payload),
            }}
          />
        ) : (
          <Alert data-testid="httpdl-schema-unavailable">
            <AlertDescription className="text-xs">
              {t('httpdl.schema_unavailable')}
            </AlertDescription>
          </Alert>
        )}
      </div>

      {actionError && (
        <Alert variant="destructive" data-testid="httpdl-action-error">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription className="break-all text-xs">{actionError}</AlertDescription>
        </Alert>
      )}

      {probeError && (
        <Alert variant="destructive" data-testid="httpdl-probe-error">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription className="break-all text-xs">{probeError}</AlertDescription>
        </Alert>
      )}

      {probeResult && (
        <HttpDownloadProbeResult result={probeResult} onClose={() => setProbeResult(null)} />
      )}

      {listError && (
        <Alert variant="destructive" data-testid="httpdl-list-error">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription className="break-all text-xs">{listError}</AlertDescription>
        </Alert>
      )}

      <HttpDownloadTaskList
        tasks={tasks}
        summary={summary}
        statusFilter={statusFilter}
        selectedTaskId={selectedTaskId}
        loading={loading}
        busyKey={taskBusyKey}
        disabled={formDisabled}
        onStatusFilterChange={setStatusFilter}
        onRefresh={() => void loadTasks(false)}
        onClear={() => void handleClear()}
        onSelect={selectTask}
        onCancel={(task) => void handleCancel(task)}
        onRetryResume={(task) => void handleRetry(task, false)}
        onRetryRestart={(task) => void handleRetry(task, true)}
        onDelete={(task) => void handleDelete(task)}
        onOpenParent={onOpenPathInFiles ? handleOpenParent : undefined}
      />

      {selectedTask ? (
        <HttpDownloadDetail task={selectedTask} onOpenParent={onOpenPathInFiles} />
      ) : (
        tasks.length > 0 && (
          <div
            className="rounded-xl border border-border/60 bg-muted/15 px-3 py-2 text-xs text-muted-foreground"
            data-testid="httpdl-detail-hint"
          >
            {t('httpdl.detail_select_hint')}
          </div>
        )
      )}
    </div>
  );
};
