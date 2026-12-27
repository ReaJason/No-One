import { useCallback, useEffect, useRef, useState } from 'react';

import { api } from '@/api';
import { isPortScanCIDRStatusActive } from '@/lib/portscan/portScanCIDR';
import type { PortScanCIDRRequest, PortScanCIDRTask } from '@/types';

export const CIDR_POLL_INTERVAL_MS = 800;

function sortCIDRTasks(list: readonly PortScanCIDRTask[]): PortScanCIDRTask[] {
  return [...list].sort((a, b) => {
    const aTime = Date.parse(a.created_at);
    const bTime = Date.parse(b.created_at);
    if (Number.isFinite(aTime) && Number.isFinite(bTime) && aTime !== bTime) {
      return bTime - aTime;
    }
    return b.created_at.localeCompare(a.created_at);
  });
}

function upsertCIDRTask(
  list: readonly PortScanCIDRTask[],
  task: PortScanCIDRTask
): PortScanCIDRTask[] {
  const exists = list.some((item) => item.id === task.id);
  const next = exists ? list.map((item) => (item.id === task.id ? task : item)) : [task, ...list];
  return sortCIDRTasks(next);
}

function isAbortError(error: unknown): boolean {
  return error instanceof DOMException && error.name === 'AbortError';
}

export interface PortScanCIDRWorkspace {
  tasks: PortScanCIDRTask[];
  loading: boolean;
  errorRaw: unknown;
  startTask: (body: PortScanCIDRRequest, signal?: AbortSignal) => Promise<PortScanCIDRTask>;
  cancelTask: (taskId: string) => Promise<PortScanCIDRTask>;
  loadTaskDetail: (taskId: string) => Promise<void>;
  reloadTasks: () => Promise<void>;
  clearError: () => void;
}

export function usePortScanCIDRWorkspace(
  siteId: string,
  onTaskFinished: (task: PortScanCIDRTask) => void,
  enabled = true
): PortScanCIDRWorkspace {
  const [tasks, setTasks] = useState<PortScanCIDRTask[]>([]);
  const [loading, setLoading] = useState(enabled);
  const [errorRaw, setErrorRaw] = useState<unknown>(null);
  const [activeIdsState, setActiveIdsState] = useState<string[]>([]);

  const siteRef = useRef(siteId);
  siteRef.current = siteId;
  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;
  const onFinishedRef = useRef(onTaskFinished);
  onFinishedRef.current = onTaskFinished;

  const tasksRef = useRef<PortScanCIDRTask[]>([]);
  const genRef = useRef(0);
  const taskVersionsRef = useRef<Map<string, number>>(new Map());
  const activeIdsRef = useRef<Set<string>>(new Set());
  const loadAbortRef = useRef<AbortController | null>(null);
  const pollAbortRef = useRef<AbortController | null>(null);
  const pollInFlightRef = useRef(false);
  const detailInFlightRef = useRef<Set<string>>(new Set());

  const bumpVersion = useCallback((taskId: string) => {
    taskVersionsRef.current.set(taskId, (taskVersionsRef.current.get(taskId) ?? 0) + 1);
  }, []);

  const commitTasks = useCallback((next: PortScanCIDRTask[]) => {
    tasksRef.current = next;
    setTasks(next);
  }, []);

  const syncActiveState = useCallback((nextActive: Set<string>) => {
    activeIdsRef.current = nextActive;
    setActiveIdsState(Array.from(nextActive));
  }, []);

  const loadTasksInternal = useCallback(
    async (showLoading: boolean): Promise<void> => {
      const site = siteRef.current;
      const gen = genRef.current;
      loadAbortRef.current?.abort();
      const ctrl = new AbortController();
      loadAbortRef.current = ctrl;
      if (showLoading) setLoading(true);
      setErrorRaw(null);
      try {
        const res = await api.listSitePortScanCIDRTasks(site, 50, ctrl.signal);
        if (ctrl.signal.aborted || siteRef.current !== site || genRef.current !== gen) {
          return;
        }
        const serverTasks = res.tasks ?? [];
        for (const task of serverTasks) bumpVersion(task.id);
        const mergedMap = new Map<string, PortScanCIDRTask>();
        for (const task of tasksRef.current) mergedMap.set(task.id, task);
        for (const task of serverTasks) {
          const existing = mergedMap.get(task.id);
          if (
            existing &&
            existing.results !== undefined &&
            task.results === undefined &&
            existing.updated_at === task.updated_at &&
            existing.status === task.status
          ) {
            mergedMap.set(task.id, { ...task, results: existing.results });
          } else {
            mergedMap.set(task.id, task);
          }
        }
        const merged = sortCIDRTasks(Array.from(mergedMap.values()));
        commitTasks(merged);
        const nextActive = new Set<string>();
        for (const task of merged) {
          if (isPortScanCIDRStatusActive(task.status)) nextActive.add(task.id);
        }
        syncActiveState(nextActive);
      } catch (err) {
        if (ctrl.signal.aborted || isAbortError(err)) return;
        if (siteRef.current !== site || genRef.current !== gen) return;
        setErrorRaw(err);
      } finally {
        if (loadAbortRef.current === ctrl) loadAbortRef.current = null;
        if (siteRef.current === site && genRef.current === gen) {
          setLoading(false);
        }
      }
    },
    [bumpVersion, commitTasks, syncActiveState]
  );

  const reloadTasks = useCallback(async () => {
    if (!enabledRef.current) return;
    await loadTasksInternal(true);
  }, [loadTasksInternal]);

  const clearError = useCallback(() => {
    setErrorRaw(null);
  }, []);

  useEffect(() => {
    genRef.current += 1;
    loadAbortRef.current?.abort();
    loadAbortRef.current = null;
    pollAbortRef.current?.abort();
    pollAbortRef.current = null;
    detailInFlightRef.current.clear();
    taskVersionsRef.current = new Map();
    tasksRef.current = [];
    setTasks([]);
    setErrorRaw(null);
    activeIdsRef.current = new Set();
    setActiveIdsState([]);
    setLoading(enabled);
    if (!enabled) {
      return () => {
        genRef.current += 1;
        loadAbortRef.current?.abort();
        pollAbortRef.current?.abort();
      };
    }
    void loadTasksInternal(true);
    return () => {
      genRef.current += 1;
      loadAbortRef.current?.abort();
      loadAbortRef.current = null;
      pollAbortRef.current?.abort();
      pollAbortRef.current = null;
    };
  }, [enabled, loadTasksInternal, siteId]);

  const startTask = useCallback(
    async (body: PortScanCIDRRequest, signal?: AbortSignal): Promise<PortScanCIDRTask> => {
      const site = siteRef.current;
      const gen = genRef.current;
      const res = await api.startSitePortScanCIDR(site, body, signal);
      const task = res.task;
      if (siteRef.current !== site || genRef.current !== gen) return task;
      bumpVersion(task.id);
      commitTasks(upsertCIDRTask(tasksRef.current, task));
      const nextActive = new Set(activeIdsRef.current);
      if (isPortScanCIDRStatusActive(task.status)) {
        nextActive.add(task.id);
      } else {
        nextActive.delete(task.id);
      }
      syncActiveState(nextActive);
      return task;
    },
    [bumpVersion, commitTasks, syncActiveState]
  );

  const cancelTask = useCallback(
    async (taskId: string): Promise<PortScanCIDRTask> => {
      const site = siteRef.current;
      const gen = genRef.current;
      const res = await api.cancelSitePortScanCIDRTask(site, taskId);
      const task = res.task;
      if (siteRef.current !== site || genRef.current !== gen) return task;
      const wasActive = activeIdsRef.current.has(task.id);
      bumpVersion(task.id);
      commitTasks(upsertCIDRTask(tasksRef.current, task));
      const nextActive = new Set(activeIdsRef.current);
      const terminal = !isPortScanCIDRStatusActive(task.status);
      if (terminal) {
        nextActive.delete(task.id);
      } else {
        nextActive.add(task.id);
      }
      syncActiveState(nextActive);
      if (wasActive && terminal) {
        onFinishedRef.current(task);
      }
      return task;
    },
    [bumpVersion, commitTasks, syncActiveState]
  );

  const activeKey = activeIdsState.join('|');

  useEffect(() => {
    if (!enabled || !activeKey) return;
    const site = siteId;
    const gen = genRef.current;
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const schedule = () => {
      if (stopped) return;
      timer = setTimeout(() => {
        void runTick();
      }, CIDR_POLL_INTERVAL_MS);
    };

    const runTick = async () => {
      if (stopped) return;
      if (pollInFlightRef.current) {
        return;
      }
      const ids = Array.from(activeIdsRef.current);
      if (ids.length === 0) return;
      pollInFlightRef.current = true;
      const ctrl = new AbortController();
      pollAbortRef.current = ctrl;
      const capturedVersions = new Map<string, number>();
      for (const id of ids) {
        capturedVersions.set(id, taskVersionsRef.current.get(id) ?? 0);
      }
      try {
        const settled = await Promise.allSettled(
          ids.map(async (id) => {
            const res = await api.getSitePortScanCIDRTask(site, id, ctrl.signal);
            return res.task;
          })
        );
        if (stopped || siteRef.current !== site || genRef.current !== gen) return;
        const updates = new Map<string, PortScanCIDRTask>();
        for (const item of settled) {
          if (item.status !== 'fulfilled') continue;
          const task = item.value;
          if (!task || !task.id) continue;
          if (!activeIdsRef.current.has(task.id)) continue;
          if (
            (taskVersionsRef.current.get(task.id) ?? 0) !== (capturedVersions.get(task.id) ?? 0)
          ) {
            continue;
          }
          updates.set(task.id, task);
          bumpVersion(task.id);
        }
        if (updates.size === 0) return;
        const finished: PortScanCIDRTask[] = [];
        const nextActive = new Set(activeIdsRef.current);
        for (const task of updates.values()) {
          if (!isPortScanCIDRStatusActive(task.status)) {
            nextActive.delete(task.id);
            finished.push(task);
          }
        }
        const nextTasks = tasksRef.current.map((item) => updates.get(item.id) ?? item);
        commitTasks(nextTasks);
        syncActiveState(nextActive);
        for (const task of finished) {
          onFinishedRef.current(task);
        }
      } finally {
        if (pollAbortRef.current === ctrl) pollAbortRef.current = null;
        pollInFlightRef.current = false;
        if (!stopped) schedule();
      }
    };

    void runTick();
    return () => {
      stopped = true;
      if (timer !== null) clearTimeout(timer);
      pollAbortRef.current?.abort();
    };
  }, [activeKey, bumpVersion, commitTasks, enabled, siteId, syncActiveState]);

  const loadTaskDetail = useCallback(
    async (taskId: string): Promise<void> => {
      if (!enabledRef.current || !taskId) return;
      if (detailInFlightRef.current.has(taskId)) return;
      const existing = tasksRef.current.find((item) => item.id === taskId);
      if (existing && existing.results !== undefined) return;
      const site = siteRef.current;
      const gen = genRef.current;
      const capturedVersion = taskVersionsRef.current.get(taskId) ?? 0;
      detailInFlightRef.current.add(taskId);
      try {
        const res = await api.getSitePortScanCIDRTask(site, taskId);
        if (siteRef.current !== site || genRef.current !== gen) return;
        const task = res.task;
        if (!task || !task.id) return;
        if ((taskVersionsRef.current.get(task.id) ?? 0) !== capturedVersion) return;
        bumpVersion(task.id);
        commitTasks(upsertCIDRTask(tasksRef.current, task));
      } catch {
        // Ignore transient detail fetch failures; summary remains visible.
      } finally {
        detailInFlightRef.current.delete(taskId);
      }
    },
    [bumpVersion, commitTasks]
  );

  return {
    tasks,
    loading,
    errorRaw,
    startTask,
    cancelTask,
    loadTaskDetail,
    reloadTasks,
    clearError,
  };
}
