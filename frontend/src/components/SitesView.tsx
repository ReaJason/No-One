import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Download01Icon,
  PlusSignIcon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { DeferredImportSiteModal as ImportSiteModal } from '@/components/DeferredImportSiteModal';
import { EmptyState, type EmptyAction } from '@/components/empty/EmptyState';
import { SitesWireframe } from '@/components/empty/EmptyWireframes';
import { copyText } from '@/lib/clipboard';
import { DeferredSiteConfigModal as SiteConfigModal } from '@/components/DeferredSiteConfigModal';
import { SiteInspectorSheet } from '@/components/sites/SiteInspectorSheet';
import { SitesBulkActionBar } from '@/components/sites/SitesBulkActionBar';
import {
  SitesSummaryBar,
  type SitesStatusCounts,
  type SitesStatusFilter,
} from '@/components/sites/SitesSummaryBar';
import { SitesTable } from '@/components/sites/SitesTable';
import { SitesToolbar, type ActivityFilter } from '@/components/sites/SitesToolbar';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { pushNotification } from '@/components/ui/notifications';
import {
  dismissToast,
  pushProgressToast,
  pushToast,
  pushUndoToast,
  resolveToast,
} from '@/components/ui/toast';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { clearSiteDirCache } from '@/lib/fsCache';
import { useI18n } from '@/lib/i18n';
import { saveFileWithPicker } from '@/lib/saveFile';
import {
  buildGroupPathMap,
  flattenGroupOptions,
  getDescendantGroupIds,
  getGroupBreadcrumb,
  getGroupDisplayName,
  MAX_GROUP_DEPTH,
} from '@/lib/site/siteGroups';
import { hasTrafficProfileDrift } from '@/lib/traffic/trafficProfile';
import { resolveSiteOsDisplay } from '@/lib/site/siteOs';
import { extractSiteInUseConflict, type SiteInUseConflict } from '@/lib/site/siteProxy';
import { resolveSiteRuntimeDisplay } from '@/lib/site/siteRuntime';
import { copySiteShareLinks, finalizeSiteShareImport } from '@/lib/site/siteShare';
import {
  computeSitesPagination,
  DEFAULT_SITE_PAGE_SIZE,
  loadStoredSitePageSize,
  normalizeSitePageSize,
  saveStoredSitePageSize,
  SITE_PAGE_SIZE_OPTIONS,
  SITE_PAGE_SIZE_STORAGE_KEY,
  type SitePageSize,
} from '@/lib/site/sitesPagination';
import { postSyncMessage } from '@/lib/windowSync';
import {
  DEFAULT_GROUP_ID,
  type RuntimeType,
  type Site,
  type SiteGroup,
  type SiteTab,
} from '@/types';

export { renderProxyBadge, renderStatusBadge, renderTLSBadge } from '@/components/sites/siteBadges';

interface Props {
  sites: Site[];
  groups: SiteGroup[];
  selectedGroupId: string | null;
  initialStatusFilter?: SitesStatusFilter;
  filterSyncNonce?: number;
  initialSearchQuery?: string;
  searchQuerySyncNonce?: number;
  openSiteIds: Set<string>;
  onSelectGroup: (groupId: string | null) => void;
  onSearchAllSites?: (query: string) => void;
  onCreateGroup: (parentId?: string | null) => void;
  onEnterSite: (site: Site, tab?: SiteTab, mode?: 'cached') => Promise<void> | void;
  onRefresh: (broadcastSiteId?: string) => Promise<void>;
  onOpenTrafficProfilesLibrary?: () => void;
  onOpenGenerator?: (profileId?: string) => void;
  onOpenProxyPresetsSettings?: () => void;
  onOpenOpsecSettings?: () => void;
  onOpenTunnelProxies?: () => void;
}

function siteActivityTimestamp(site: Site): string | undefined {
  const timestamps = [site.last_connected_at, site.latest_snapshot_at].filter(
    (value): value is string => Boolean(value)
  );
  return timestamps.sort().at(-1);
}

function siteNeedsAttention(site: Site): boolean {
  if (site.archived_at) return false;
  return (
    site.status === 'credential_unbound' ||
    site.status === 'offline' ||
    hasTrafficProfileDrift(site)
  );
}

export const SitesView: React.FC<Props> = ({
  sites,
  groups,
  selectedGroupId,
  initialStatusFilter,
  filterSyncNonce = 0,
  initialSearchQuery,
  searchQuerySyncNonce = 0,
  openSiteIds,
  onSelectGroup,
  onSearchAllSites,
  onCreateGroup,
  onEnterSite,
  onRefresh,
  onOpenTrafficProfilesLibrary,
  onOpenGenerator,
  onOpenProxyPresetsSettings,
  onOpenOpsecSettings,
  onOpenTunnelProxies,
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');

  const [configModalOpen, setConfigModalOpen] = useState(false);
  const [importModalOpen, setImportModalOpen] = useState(false);
  const [editingSite, setEditingSite] = useState<Site | null>(null);
  const [createDefaultRuntime, setCreateDefaultRuntime] = useState<RuntimeType | undefined>(
    undefined
  );
  const [inspectedSiteId, setInspectedSiteId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<Site | null>(null);
  const [deleteBlockedInfo, setDeleteBlockedInfo] = useState<{
    site: Site;
    conflict: SiteInUseConflict;
  } | null>(null);

  const [searchQuery, setSearchQuery] = useState(initialSearchQuery ?? '');
  const [runtimeFilter, setRuntimeFilter] = useState<'' | RuntimeType>('');
  const [statusFilter, setStatusFilter] = useState<SitesStatusFilter>(initialStatusFilter ?? 'all');
  const [activityFilter, setActivityFilter] = useState<ActivityFilter>('');
  const [pageSize, setPageSize] = useState<SitePageSize>(() =>
    loadStoredSitePageSize(
      typeof window !== 'undefined' ? window.localStorage : null,
      SITE_PAGE_SIZE_STORAGE_KEY,
      DEFAULT_SITE_PAGE_SIZE
    )
  );

  useEffect(() => {
    if (initialStatusFilter) {
      setStatusFilter(initialStatusFilter);
    }
  }, [initialStatusFilter, filterSyncNonce]);

  useEffect(() => {
    if (searchQuerySyncNonce > 0 && initialSearchQuery !== undefined) {
      setSearchQuery(initialSearchQuery);
      setStatusFilter('all');
      setRuntimeFilter('');
      setActivityFilter('');
    }
  }, [initialSearchQuery, searchQuerySyncNonce]);

  const [pingingIds, setPingingIds] = useState<Set<string>>(() => new Set());
  const [checkingAll, setCheckingAll] = useState(false);
  const [siteRttMs, setSiteRttMs] = useState<Record<string, number>>({});
  const [busySiteId, setBusySiteId] = useState<string | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [selectedSiteState, setSelectedSiteState] = useState<{
    groupId: string | null;
    ids: Set<string>;
  }>(() => ({ groupId: selectedGroupId, ids: new Set() }));
  const selectedSiteIds = useMemo(
    () =>
      selectedSiteState.groupId === selectedGroupId ? selectedSiteState.ids : new Set<string>(),
    [selectedSiteState, selectedGroupId]
  );
  const updateSelectedSiteIds = useCallback(
    (updater: Set<string> | ((prev: Set<string>) => Set<string>)) => {
      setSelectedSiteState((prev) => {
        const current = prev.groupId === selectedGroupId ? prev.ids : new Set<string>();
        const next = typeof updater === 'function' ? updater(current) : updater;
        if (prev.groupId === selectedGroupId && next === prev.ids) {
          return prev;
        }
        return { groupId: selectedGroupId, ids: next };
      });
    },
    [selectedGroupId]
  );
  const [bulkBusy, setBulkBusy] = useState(false);
  const [bulkGroupId, setBulkGroupId] = useState('');
  const [bulkDeleteOpen, setBulkDeleteOpen] = useState(false);
  const [bulkFailures, setBulkFailures] = useState<Array<{ name: string; reason: string }>>([]);

  const showPingingSpinner = useDelayedLoading(pingingIds.size > 0);
  const showCheckingAllSpinner = useDelayedLoading(checkingAll);
  const showDeletingSpinner = useDelayedLoading(deleting);

  const selectedGroup = useMemo(
    () => (selectedGroupId ? groups.find((g) => g.id === selectedGroupId) || null : null),
    [groups, selectedGroupId]
  );

  const breadcrumbGroups = useMemo(
    () => (selectedGroupId ? getGroupBreadcrumb(groups, selectedGroupId) : []),
    [groups, selectedGroupId]
  );

  const groupPathById = useMemo(
    () => buildGroupPathMap(groups, defaultGroupLabel),
    [groups, defaultGroupLabel]
  );

  const scopedGroupIds = useMemo(
    () => (selectedGroupId ? getDescendantGroupIds(groups, selectedGroupId) : null),
    [groups, selectedGroupId]
  );

  const scopedSites = useMemo(() => {
    if (!scopedGroupIds) return sites;
    return sites.filter((s) => scopedGroupIds.has(s.group_id || DEFAULT_GROUP_ID));
  }, [sites, scopedGroupIds]);

  useEffect(() => {
    const scopedIds = new Set(scopedSites.map((site) => site.id));
    updateSelectedSiteIds((prev) => {
      const next = new Set([...prev].filter((id) => scopedIds.has(id)));
      return next.size === prev.size ? prev : next;
    });
    const allIds = new Set(sites.map((site) => site.id));
    setInspectedSiteId((prev) => (prev && !allIds.has(prev) ? null : prev));
  }, [sites, scopedSites, updateSelectedSiteIds]);

  const sitesBeforeStatusFilter = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const now = Date.now();
    return scopedSites.filter((st) => {
      if (runtimeFilter && st.runtime !== runtimeFilter) return false;

      const activityTimestamp = siteActivityTimestamp(st);
      if (activityFilter === 'none' && activityTimestamp) return false;
      if (activityFilter && activityFilter !== 'none') {
        if (!activityTimestamp) return false;
        const age = now - new Date(activityTimestamp).getTime();
        let maxAge = 30 * 24 * 60 * 60 * 1000;
        if (activityFilter === '24h') maxAge = 24 * 60 * 60 * 1000;
        else if (activityFilter === '7d') maxAge = 7 * 24 * 60 * 60 * 1000;
        if (age < 0 || age > maxAge) return false;
      }
      if (q) {
        const gPath = groupPathById.get(st.group_id) || st.group_name || '';
        const osDisplay = resolveSiteOsDisplay(st);
        const containerTag = osDisplay.isContainer
          ? `${osDisplay.containerLabel || ''} ${osDisplay.containerKind === 'kubernetes' ? 'k8s' : ''} container`
          : '';
        const rtVersion = resolveSiteRuntimeDisplay(st, st.runtime).label;
        const hay =
          `${st.name} ${st.id} ${st.endpoint || ''} ${st.runtime} ${rtVersion} ${osDisplay.label} ${containerTag} ${gPath}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [scopedSites, searchQuery, runtimeFilter, activityFilter, groupPathById]);

  const statusCounts = useMemo<SitesStatusCounts>(() => {
    const counts: SitesStatusCounts = {
      all: 0,
      active: 0,
      connected: 0,
      offline: 0,
      pending_deploy: 0,
      archived: 0,
      attention: 0,
      drift: 0,
      rebind: 0,
    };
    for (const s of sitesBeforeStatusFilter) {
      if (s.status !== 'archived') {
        counts.active++;
        counts.all++;
      }
      if (s.status === 'connected') counts.connected++;
      else if (s.status === 'offline') counts.offline++;
      else if (s.status === 'archived') counts.archived++;
      else counts.pending_deploy++;

      if (!s.archived_at) {
        const drift = hasTrafficProfileDrift(s);
        const rebind = s.status === 'credential_unbound';
        if (drift) counts.drift++;
        if (rebind) counts.rebind++;
        if (siteNeedsAttention(s)) counts.attention++;
      }
    }
    return counts;
  }, [sitesBeforeStatusFilter]);

  const filteredSites = useMemo(() => {
    return sitesBeforeStatusFilter.filter((st) => {
      if ((statusFilter === 'all' || statusFilter === 'active') && st.status === 'archived') {
        return false;
      }
      if (statusFilter === 'connected' && st.status !== 'connected') return false;
      if (statusFilter === 'offline' && st.status !== 'offline') return false;
      if (
        statusFilter === 'pending_deploy' &&
        st.status !== 'pending_deploy' &&
        st.status !== 'credential_unbound'
      ) {
        return false;
      }
      if (statusFilter === 'archived' && st.status !== 'archived') return false;
      if (statusFilter === 'attention' && !siteNeedsAttention(st)) return false;
      return true;
    });
  }, [sitesBeforeStatusFilter, statusFilter]);

  const filterScopeKey = `${selectedGroupId ?? ''}\0${searchQuery}\0${runtimeFilter}\0${statusFilter}\0${activityFilter}\0${pageSize}`;
  const [pageState, setPageState] = useState<{ scopeKey: string; page: number }>(() => ({
    scopeKey: filterScopeKey,
    page: 1,
  }));
  const requestedPage = pageState.scopeKey === filterScopeKey ? pageState.page : 1;
  const {
    currentPage,
    totalPages,
    totalItems: totalFilteredSites,
    pagedItems: pagedSites,
  } = useMemo(
    () => computeSitesPagination(filteredSites, requestedPage, pageSize),
    [filteredSites, requestedPage, pageSize]
  );
  const setPage = useCallback(
    (next: number | ((prev: number) => number)) => {
      setPageState((prev) => {
        const base =
          prev.scopeKey === filterScopeKey ? Math.min(Math.max(1, prev.page), totalPages) : 1;
        const resolved = typeof next === 'function' ? next(base) : next;
        const clamped = Math.min(Math.max(1, resolved), totalPages);
        if (prev.scopeKey === filterScopeKey && prev.page === clamped) {
          return prev;
        }
        return { scopeKey: filterScopeKey, page: clamped };
      });
    },
    [filterScopeKey, totalPages]
  );

  const inspectedSite = useMemo(
    () => (inspectedSiteId ? sites.find((s) => s.id === inspectedSiteId) || null : null),
    [sites, inspectedSiteId]
  );

  const selectedSites = useMemo(
    () => sites.filter((site) => selectedSiteIds.has(site.id)),
    [sites, selectedSiteIds]
  );

  const visibleSiteIdSet = useMemo(
    () => new Set(filteredSites.map((site) => site.id)),
    [filteredSites]
  );

  const hiddenSelectedCount = useMemo(
    () => selectedSites.filter((site) => !visibleSiteIdSet.has(site.id)).length,
    [selectedSites, visibleSiteIdSet]
  );

  function clearHiddenSelectedSites() {
    updateSelectedSiteIds((prev) => {
      const next = new Set([...prev].filter((id) => visibleSiteIdSet.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }

  async function safeRefreshAfterBulk(): Promise<boolean> {
    try {
      await onRefresh();
      return true;
    } catch (refreshErr) {
      pushToast(t('sites.toast_refresh_failed', { reason: formatErrorHint(refreshErr) }), 'error');
      return false;
    }
  }

  function removeSucceededFromSelection(succeededIds: Iterable<string>) {
    const done = new Set(succeededIds);
    if (done.size === 0) return;
    updateSelectedSiteIds((prev) => {
      const next = new Set([...prev].filter((id) => !done.has(id)));
      return next.size === prev.size ? prev : next;
    });
  }

  async function runBulkUndo(targets: Site[], revertOne: (site: Site) => Promise<unknown>) {
    const undoResults = await Promise.allSettled(targets.map((site) => revertOne(site)));
    const undoFailed: Array<{ name: string; reason: string }> = [];
    let undoSucceeded = 0;
    undoResults.forEach((result, idx) => {
      if (result.status === 'fulfilled') undoSucceeded++;
      else undoFailed.push({ name: targets[idx].name, reason: formatErrorHint(result.reason) });
    });
    postSyncMessage({ type: 'sites-changed' });
    await safeRefreshAfterBulk();
    if (undoFailed.length > 0) {
      setBulkFailures(undoFailed);
      if (undoSucceeded === 0) {
        return {
          message: t('sites.bulk_undo_failed', { count: undoFailed.length }),
          tone: 'error' as const,
          durationMs: 4500,
        };
      }
      return {
        message: t('sites.bulk_undo_partial', { ok: undoSucceeded, failed: undoFailed.length }),
        tone: 'info' as const,
        durationMs: 4500,
      };
    }
    return undefined;
  }

  function openCreateModal(initialRuntime?: RuntimeType) {
    setEditingSite(null);
    setCreateDefaultRuntime(initialRuntime);
    setConfigModalOpen(true);
  }

  function openEditModal(site: Site) {
    setEditingSite(site);
    setCreateDefaultRuntime(undefined);
    setConfigModalOpen(true);
  }

  async function handlePingSite(site: Site) {
    if (!site.endpoint || site.archived_at || !site.credential_bound) return;
    setPingingIds((prev) => new Set(prev).add(site.id));
    try {
      const res = await api.checkConnection(site.id);
      const rtt = res.rtt_ms ?? 0;
      setSiteRttMs((prev) => ({ ...prev, [site.id]: rtt }));
      pushToast(
        t('sites.toast_reachable', {
          name: site.name,
          rtt,
          runtime: res.runtime_reported,
        }),
        'success'
      );
      await onRefresh(site.id);
    } catch {
      setSiteRttMs((prev) => {
        const next = { ...prev };
        delete next[site.id];
        return next;
      });
      await onRefresh(site.id);
    } finally {
      setPingingIds((prev) => {
        const next = new Set(prev);
        next.delete(site.id);
        return next;
      });
    }
  }

  async function handleCheckAll() {
    const targets = scopedSites.filter(
      (s) => !s.archived_at && Boolean(s.endpoint) && s.credential_bound
    );
    if (targets.length === 0) {
      pushToast(t('sites.toast_no_checkable'), 'info');
      return;
    }
    setCheckingAll(true);
    setPingingIds(new Set(targets.map((target) => target.id)));
    const progressToastId = pushProgressToast(
      t('sites.toast_checking_progress', { count: targets.length })
    );

    try {
      let reachable = 0;
      const rttUpdates: Record<string, number> = {};
      const failedIds: string[] = [];

      await Promise.allSettled(
        targets.map(async (site) => {
          try {
            const res = await api.checkConnection(site.id);
            reachable++;
            rttUpdates[site.id] = res.rtt_ms ?? 0;
          } catch {
            failedIds.push(site.id);
          } finally {
            setPingingIds((prev) => {
              const next = new Set(prev);
              next.delete(site.id);
              return next;
            });
          }
        })
      );

      setSiteRttMs((prev) => {
        const next = { ...prev, ...rttUpdates };
        for (const id of failedIds) delete next[id];
        return next;
      });
      await onRefresh('');
      const summaryText = t('sites.toast_check_complete', { ok: reachable, total: targets.length });
      const hasFailures = reachable < targets.length;
      if (typeof document !== 'undefined' && document.hidden) {
        dismissToast(progressToastId);
        pushNotification({
          title: t('sites.notif_check_complete_title'),
          body: summaryText,
          tone: hasFailures ? 'warning' : 'success',
          requiresDecision: hasFailures,
          actions: hasFailures
            ? [
                {
                  label: t('sites.toast_view_attention'),
                  primary: true,
                  onClick: () => setStatusFilter('attention'),
                },
              ]
            : undefined,
        });
      } else {
        resolveToast(progressToastId, {
          message: summaryText,
          tone: hasFailures ? 'info' : 'success',
          action: hasFailures
            ? {
                label: t('sites.toast_view_attention'),
                onClick: () => setStatusFilter('attention'),
              }
            : undefined,
        });
      }
    } catch (err) {
      dismissToast(progressToastId);
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setCheckingAll(false);
      setPingingIds(new Set());
    }
  }

  async function handleBulkArchive() {
    const targets = sites.filter((site) => selectedSiteIds.has(site.id) && !site.archived_at);
    if (targets.length === 0) {
      pushToast(t('sites.bulk_no_active'), 'info');
      return;
    }
    setBulkBusy(true);
    setBulkFailures([]);
    const succeeded: Site[] = [];
    const failedItems: Array<{ name: string; reason: string }> = [];
    try {
      const results = await Promise.allSettled(targets.map((site) => api.archiveSite(site.id)));
      results.forEach((result, idx) => {
        if (result.status === 'fulfilled') succeeded.push(targets[idx]);
        else failedItems.push({ name: targets[idx].name, reason: formatErrorHint(result.reason) });
      });
      if (succeeded.length > 0) {
        postSyncMessage({ type: 'sites-changed' });
        removeSucceededFromSelection(succeeded.map((s) => s.id));
      }
      if (failedItems.length > 0) {
        setBulkFailures(failedItems);
      }
      const refreshed = await safeRefreshAfterBulk();
      if (succeeded.length > 0 && refreshed) {
        pushUndoToast({
          message: t('sites.bulk_archived', { count: succeeded.length }),
          undoLabel: t('toast.undo'),
          restoredMessage: t('sites.bulk_unarchived', { count: succeeded.length }),
          onUndo: () => runBulkUndo(succeeded, (site) => api.unarchiveSite(site.id)),
        });
      }
    } finally {
      setBulkBusy(false);
    }
  }

  async function handleBulkUnarchive() {
    const targets = sites.filter(
      (site) => selectedSiteIds.has(site.id) && Boolean(site.archived_at)
    );
    if (targets.length === 0) return;
    setBulkBusy(true);
    setBulkFailures([]);
    const succeeded: Site[] = [];
    const failedItems: Array<{ name: string; reason: string }> = [];
    try {
      const results = await Promise.allSettled(targets.map((site) => api.unarchiveSite(site.id)));
      results.forEach((result, idx) => {
        if (result.status === 'fulfilled') succeeded.push(targets[idx]);
        else failedItems.push({ name: targets[idx].name, reason: formatErrorHint(result.reason) });
      });
      if (succeeded.length > 0) {
        postSyncMessage({ type: 'sites-changed' });
        removeSucceededFromSelection(succeeded.map((s) => s.id));
      }
      if (failedItems.length > 0) {
        setBulkFailures(failedItems);
      }
      const refreshed = await safeRefreshAfterBulk();
      if (succeeded.length > 0 && refreshed) {
        pushUndoToast({
          message: t('sites.bulk_unarchived', { count: succeeded.length }),
          undoLabel: t('toast.undo'),
          restoredMessage: t('sites.bulk_archived', { count: succeeded.length }),
          onUndo: () => runBulkUndo(succeeded, (site) => api.archiveSite(site.id)),
        });
      }
    } finally {
      setBulkBusy(false);
    }
  }

  async function handleBulkRetest() {
    const targets = sites.filter(
      (site) =>
        selectedSiteIds.has(site.id) &&
        !site.archived_at &&
        Boolean(site.endpoint) &&
        site.credential_bound
    );
    if (targets.length === 0) {
      pushToast(t('sites.toast_no_checkable'), 'info');
      return;
    }
    setBulkBusy(true);
    setPingingIds(new Set(targets.map((site) => site.id)));
    const progressToastId = pushProgressToast(
      t('sites.toast_checking_progress', { count: targets.length })
    );
    try {
      let reachable = 0;
      await Promise.allSettled(
        targets.map(async (site) => {
          try {
            const result = await api.checkConnection(site.id);
            reachable++;
            setSiteRttMs((prev) => ({ ...prev, [site.id]: result.rtt_ms ?? 0 }));
          } catch {
            setSiteRttMs((prev) => {
              const next = { ...prev };
              delete next[site.id];
              return next;
            });
          } finally {
            setPingingIds((prev) => {
              const next = new Set(prev);
              next.delete(site.id);
              return next;
            });
          }
        })
      );
      await onRefresh();
      postSyncMessage({ type: 'sites-changed' });
      const summaryText = t('sites.toast_check_complete', { ok: reachable, total: targets.length });
      const hasFailures = reachable < targets.length;
      if (typeof document !== 'undefined' && document.hidden) {
        dismissToast(progressToastId);
        pushNotification({
          title: t('sites.notif_check_complete_title'),
          body: summaryText,
          tone: hasFailures ? 'warning' : 'success',
          requiresDecision: hasFailures,
          actions: hasFailures
            ? [
                {
                  label: t('sites.toast_view_attention'),
                  primary: true,
                  onClick: () => setStatusFilter('attention'),
                },
              ]
            : undefined,
        });
      } else {
        resolveToast(progressToastId, {
          message: summaryText,
          tone: hasFailures ? 'info' : 'success',
          action: hasFailures
            ? {
                label: t('sites.toast_view_attention'),
                onClick: () => setStatusFilter('attention'),
              }
            : undefined,
        });
      }
    } catch (err) {
      dismissToast(progressToastId);
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBulkBusy(false);
      setPingingIds(new Set());
    }
  }

  async function handleBulkMoveGroup(groupId: string) {
    if (!groupId) return;
    const targets = sites.filter(
      (site) => selectedSiteIds.has(site.id) && site.group_id !== groupId
    );
    if (targets.length === 0) return;
    setBulkBusy(true);
    setBulkFailures([]);
    setBulkGroupId(groupId);
    const previousById = new Map(
      targets.map((site) => [site.id, site.group_id || DEFAULT_GROUP_ID])
    );
    const succeeded: Site[] = [];
    const failedItems: Array<{ name: string; reason: string }> = [];
    try {
      const results = await Promise.allSettled(
        targets.map((site) => api.updateSite(site.id, { group_id: groupId }))
      );
      results.forEach((result, idx) => {
        if (result.status === 'fulfilled') succeeded.push(targets[idx]);
        else failedItems.push({ name: targets[idx].name, reason: formatErrorHint(result.reason) });
      });
      if (succeeded.length > 0) {
        postSyncMessage({ type: 'sites-changed' });
        removeSucceededFromSelection(succeeded.map((s) => s.id));
      }
      if (failedItems.length > 0) {
        setBulkFailures(failedItems);
      }
      const refreshed = await safeRefreshAfterBulk();
      if (succeeded.length > 0 && refreshed) {
        pushUndoToast({
          message: t('sites.bulk_group_updated', { count: succeeded.length }),
          undoLabel: t('toast.undo'),
          restoredMessage: t('sites.bulk_group_restored', { count: succeeded.length }),
          onUndo: () =>
            runBulkUndo(succeeded, (site) =>
              api.updateSite(site.id, { group_id: previousById.get(site.id) || DEFAULT_GROUP_ID })
            ),
        });
      }
    } finally {
      setBulkGroupId('');
      setBulkBusy(false);
    }
  }

  async function handleBulkExport() {
    const targets = sites.filter((site) => selectedSiteIds.has(site.id));
    if (targets.length === 0) return;
    const payload = {
      exported_at: new Date().toISOString(),
      sites: targets.map((site) => ({
        id: site.id,
        name: site.name,
        group_id: site.group_id,
        runtime: site.runtime,
        endpoint: site.endpoint,
        proxy_url: site.proxy_url,
        tls_verify: site.tls_verify,
        tls_mode: site.tls_mode,
        custom_header_names: site.custom_header_names || [],
        custom_query_param_names: site.custom_query_param_names || [],
        traffic_profile_id: site.traffic_profile_id,
        traffic_profile_hash: site.traffic_profile_hash,
        deployed_traffic_hash: site.deployed_traffic_hash,
        status: site.status,
        created_at: site.created_at,
        archived_at: site.archived_at,
      })),
    };
    const filename = `noone-sites-${new Date().toISOString().slice(0, 10)}.json`;
    try {
      const res = await saveFileWithPicker({
        filename,
        content: JSON.stringify(payload, null, 2),
        encoding: 'utf8',
        contentType: 'application/json;charset=utf-8',
      });
      if (res.status === 'saved') {
        pushToast(t('sites.bulk_exported', { count: targets.length }), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }

  async function handleBulkDelete() {
    const targets = sites.filter((site) => selectedSiteIds.has(site.id));
    setBulkBusy(true);
    setBulkFailures([]);
    const succeededIds: string[] = [];
    const failedItems: Array<{ name: string; reason: string }> = [];
    try {
      const results = await Promise.allSettled(
        targets.map(async (site) => {
          await api.deleteSite(site.id);
          clearSiteDirCache(site.id);
          postSyncMessage({ type: 'site-deleted', siteId: site.id });
        })
      );
      results.forEach((result, idx) => {
        if (result.status === 'fulfilled') succeededIds.push(targets[idx].id);
        else failedItems.push({ name: targets[idx].name, reason: formatErrorHint(result.reason) });
      });
      if (succeededIds.length > 0) {
        postSyncMessage({ type: 'sites-changed' });
        removeSucceededFromSelection(succeededIds);
      }
      if (failedItems.length > 0) {
        setBulkFailures(failedItems);
      }
      setBulkDeleteOpen(false);
      const refreshed = await safeRefreshAfterBulk();
      if (succeededIds.length > 0 && refreshed) {
        pushToast(t('sites.bulk_deleted', { count: succeededIds.length }), 'info');
      }
    } finally {
      setBulkDeleteOpen(false);
      setBulkBusy(false);
    }
  }

  async function handleArchiveToggle(site: Site) {
    setBusySiteId(site.id);
    try {
      if (site.archived_at) {
        await api.unarchiveSite(site.id);
        await onRefresh(site.id);
        postSyncMessage({ type: 'sites-changed', siteId: site.id });
        pushUndoToast({
          message: t('sites.toast_unarchived', { name: site.name }),
          undoLabel: t('toast.undo'),
          restoredMessage: t('sites.toast_archived', { name: site.name }),
          onUndo: async () => {
            await api.archiveSite(site.id);
            await onRefresh(site.id);
            postSyncMessage({ type: 'sites-changed', siteId: site.id });
          },
        });
      } else {
        await api.archiveSite(site.id);
        await onRefresh(site.id);
        postSyncMessage({ type: 'sites-changed', siteId: site.id });
        pushUndoToast({
          message: t('sites.toast_archived', { name: site.name }),
          undoLabel: t('toast.undo'),
          restoredMessage: t('sites.toast_unarchived', { name: site.name }),
          onUndo: async () => {
            await api.unarchiveSite(site.id);
            await onRefresh(site.id);
            postSyncMessage({ type: 'sites-changed', siteId: site.id });
          },
        });
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setBusySiteId(null);
    }
  }

  async function handleDeleteConfirm() {
    if (!deleteTarget) return;
    const target = deleteTarget;
    setDeleting(true);
    try {
      await api.deleteSite(target.id);
      clearSiteDirCache(target.id);
      setDeleteTarget(null);
      postSyncMessage({ type: 'site-deleted', siteId: target.id });
      await onRefresh();
      pushToast(t('sites.toast_deleted', { name: target.name }), 'info');
    } catch (err) {
      const inUse = extractSiteInUseConflict(err);
      if (inUse) {
        setDeleteTarget(null);
        setDeleteBlockedInfo({ site: target, conflict: inUse });
      } else {
        pushToast(formatErrorHint(err), 'error');
      }
    } finally {
      setDeleting(false);
    }
  }

  async function handleCopyEndpoint(endpoint: string) {
    if (await copyText(endpoint)) {
      pushToast(t('sites.copied_endpoint'), 'success');
    }
  }

  const checkableCount = scopedSites.filter(
    (s) => !s.archived_at && Boolean(s.endpoint) && s.credential_bound
  ).length;
  const pagedSiteIds = useMemo(() => pagedSites.map((site) => site.id), [pagedSites]);
  const selectedVisibleCount = useMemo(
    () => pagedSiteIds.filter((id) => selectedSiteIds.has(id)).length,
    [pagedSiteIds, selectedSiteIds]
  );
  const allVisibleSelected = pagedSites.length > 0 && selectedVisibleCount === pagedSites.length;
  const someVisibleSelected = selectedVisibleCount > 0 && !allVisibleSelected;
  const allArchivedSelected =
    selectedSites.length > 0 && selectedSites.every((site) => Boolean(site.archived_at));
  const groupOptions = useMemo(
    () => flattenGroupOptions(groups, { defaultLabel: defaultGroupLabel }),
    [groups, defaultGroupLabel]
  );

  const canCreateSubgroupHere =
    Boolean(selectedGroup) &&
    !selectedGroup?.is_default &&
    breadcrumbGroups.length < MAX_GROUP_DEPTH;
  const showGroupBadgeInRows =
    selectedGroupId === null || (scopedGroupIds !== null && scopedGroupIds.size > 1);

  function toggleSiteSelection(siteId: string, checked: boolean) {
    updateSelectedSiteIds((prev) => {
      const next = new Set(prev);
      if (checked) next.add(siteId);
      else next.delete(siteId);
      return next;
    });
  }

  function toggleVisibleSelection(checked: boolean) {
    updateSelectedSiteIds((prev) => {
      const next = new Set(prev);
      for (const site of pagedSites) {
        if (checked) next.add(site.id);
        else next.delete(site.id);
      }
      return next;
    });
  }

  const inspectedGroupPath = inspectedSite
    ? groupPathById.get(inspectedSite.group_id || DEFAULT_GROUP_ID) || defaultGroupLabel
    : defaultGroupLabel;

  const emptySitesActions: readonly [EmptyAction] | readonly [EmptyAction, EmptyAction] =
    selectedGroupId && !selectedGroup
      ? [
          {
            label: t('sites.new_site'),
            onClick: () => openCreateModal(),
            variant: 'primary',
            icon: PlusSignIcon,
          },
          {
            label: t('nav.home'),
            onClick: () => onSelectGroup(null),
            variant: 'ghost',
          },
        ]
      : [
          {
            label: t('sites.new_site'),
            onClick: () => openCreateModal(),
            variant: 'primary',
            icon: PlusSignIcon,
          },
          {
            label: t('import_site.open_btn'),
            onClick: () => setImportModalOpen(true),
            variant: 'secondary',
            icon: Download01Icon,
            testId: 'open-import-site-btn',
          },
        ];

  const trimmedSearchQuery = searchQuery.trim();
  const hasSecondaryFilters = Boolean(runtimeFilter || statusFilter !== 'all' || activityFilter);
  const clearFiltersAction: EmptyAction =
    trimmedSearchQuery && !hasSecondaryFilters
      ? {
          label: t('empty.clear_search'),
          onClick: () => setSearchQuery(''),
          variant: 'secondary',
        }
      : {
          label: t('empty.clear_filters'),
          onClick: () => {
            setSearchQuery('');
            setRuntimeFilter('');
            setStatusFilter('all');
            setActivityFilter('');
          },
          variant: 'secondary',
        };
  const filteredEmptyActions: readonly [EmptyAction] | readonly [EmptyAction, EmptyAction] =
    selectedGroup
      ? [
          clearFiltersAction,
          {
            label: t('empty.search_all_sites'),
            onClick: () => {
              if (onSearchAllSites) {
                onSearchAllSites(searchQuery);
              } else {
                onSelectGroup(null);
              }
            },
            variant: 'ghost',
          },
        ]
      : [clearFiltersAction];

  return (
    <div
      className="flex min-h-0 min-w-0 flex-1 flex-col gap-4 overflow-hidden"
      data-testid="sites-view"
    >
      <SitesToolbar
        hasScopedSites={scopedSites.length > 0}
        breadcrumbGroups={breadcrumbGroups}
        selectedGroup={selectedGroup}
        canCreateSubgroupHere={canCreateSubgroupHere}
        checkableCount={checkableCount}
        checkingAll={checkingAll}
        showCheckingAllSpinner={showCheckingAllSpinner}
        searchQuery={searchQuery}
        runtimeFilter={runtimeFilter}
        activityFilter={activityFilter}
        hasActiveFilters={Boolean(
          trimmedSearchQuery || runtimeFilter || activityFilter || statusFilter !== 'all'
        )}
        onChangeSearchQuery={setSearchQuery}
        onChangeRuntimeFilter={setRuntimeFilter}
        onChangeActivityFilter={setActivityFilter}
        onResetFilters={() => {
          setSearchQuery('');
          setRuntimeFilter('');
          setStatusFilter('all');
          setActivityFilter('');
        }}
        onSelectGroup={onSelectGroup}
        onCreateGroup={(parentId) => onCreateGroup(parentId)}
        onCheckAll={handleCheckAll}
        onRefresh={() => void onRefresh()}
        onCreateSite={() => openCreateModal()}
        onImportSite={() => setImportModalOpen(true)}
      />

      {scopedSites.length > 0 && (
        <SitesSummaryBar
          counts={statusCounts}
          statusFilter={statusFilter}
          onChangeStatusFilter={setStatusFilter}
        />
      )}

      <SitesBulkActionBar
        selectedCount={selectedSiteIds.size}
        hiddenSelectedCount={hiddenSelectedCount}
        hasArchivedSelected={selectedSites.some((site) => Boolean(site.archived_at))}
        allArchivedSelected={allArchivedSelected}
        bulkBusy={bulkBusy}
        bulkGroupId={bulkGroupId}
        groupOptions={groupOptions}
        onArchive={() => void handleBulkArchive()}
        onUnarchive={() => void handleBulkUnarchive()}
        onRetest={() => void handleBulkRetest()}
        onShare={() => void copySiteShareLinks(selectedSites, t)}
        onExport={() => void handleBulkExport()}
        onMoveGroup={(groupId) => void handleBulkMoveGroup(groupId)}
        onRequestDelete={() => setBulkDeleteOpen(true)}
        onClearHiddenSelection={clearHiddenSelectedSites}
        onClearSelection={() => updateSelectedSiteIds(new Set())}
      />

      {bulkFailures.length > 0 && (
        <Alert variant="destructive" className="shrink-0" data-testid="sites-bulk-error-banner">
          <AlertTitle>{t('sites.bulk_failed_title', { count: bulkFailures.length })}</AlertTitle>
          <AlertDescription className="flex flex-col gap-1">
            {bulkFailures.map((item, idx) => (
              <span key={`${item.name}-${idx}`}>
                {item.name}: {item.reason}
              </span>
            ))}
          </AlertDescription>
          <AlertAction>
            <Button size="xs" variant="ghost" onClick={() => setBulkFailures([])}>
              {t('common.close')}
            </Button>
          </AlertAction>
        </Alert>
      )}

      {scopedSites.length === 0 && !selectedGroup && (
        <ScrollArea className="min-h-0 flex-1">
          <EmptyState
            size="page"
            data-testid="empty-sites-hint"
            picture={<SitesWireframe accent locked={false} />}
            title={t('sites.empty')}
            description={t('empty.sites_desc')}
            actions={emptySitesActions}
          />
        </ScrollArea>
      )}

      {scopedSites.length === 0 && selectedGroup && (
        <ScrollArea className="min-h-0 flex-1">
          <EmptyState
            size="page"
            data-testid="empty-group-hint"
            picture={<SitesWireframe accent locked={false} />}
            title={t('sites.empty_in_group', {
              name: getGroupDisplayName(selectedGroup, defaultGroupLabel),
            })}
            description={t('empty.group_desc')}
            actions={[
              {
                label: t('sites.new_site'),
                onClick: () => openCreateModal(),
                variant: 'primary',
                icon: PlusSignIcon,
              },
              {
                label: t('import_site.open_btn'),
                onClick: () => setImportModalOpen(true),
                variant: 'secondary',
                icon: Download01Icon,
                testId: 'open-import-site-btn',
              },
            ]}
          />
        </ScrollArea>
      )}

      {scopedSites.length > 0 && filteredSites.length === 0 && (
        <ScrollArea className="min-h-0 flex-1">
          <EmptyState
            size="page"
            data-testid="empty-filtered-sites-hint"
            announce
            icon={{ name: 'search', tone: 'accent' }}
            title={
              trimmedSearchQuery
                ? t('empty.sites_no_match_query', { query: trimmedSearchQuery })
                : t('empty.sites_no_match_filters')
            }
            description={t('empty.sites_no_match_desc')}
            actions={filteredEmptyActions}
          />
        </ScrollArea>
      )}

      {filteredSites.length > 0 && (
        <>
          <SitesTable
            sites={pagedSites}
            allSites={sites}
            scrollResetKey={`${filterScopeKey}\0${currentPage}`}
            openSiteIds={openSiteIds}
            selectedSiteIds={selectedSiteIds}
            inspectedSiteId={inspectedSiteId}
            allVisibleSelected={allVisibleSelected}
            someVisibleSelected={someVisibleSelected}
            pingingIds={pingingIds}
            showPingingSpinner={showPingingSpinner}
            siteRttMs={siteRttMs}
            busySiteId={busySiteId}
            deleting={deleting}
            showGroupBadgeInRows={showGroupBadgeInRows}
            groupPathById={groupPathById}
            onToggleVisibleSelection={toggleVisibleSelection}
            onToggleSiteSelection={toggleSiteSelection}
            onInspectSite={(site) => setInspectedSiteId(site.id)}
            onEnterSite={(site) => void onEnterSite(site)}
            onEnterSiteCached={(site) => void onEnterSite(site, undefined, 'cached')}
            onSelectGroup={(gid) => onSelectGroup(gid)}
            onCopyEndpoint={(ep) => void handleCopyEndpoint(ep)}
            onPingSite={(site) => void handlePingSite(site)}
            onShareSite={(site) => void copySiteShareLinks([site], t)}
            onEditSite={openEditModal}
            onArchiveToggle={(site) => void handleArchiveToggle(site)}
            onRequestDelete={setDeleteTarget}
          />

          <div
            className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border/70 pt-3"
            data-testid="sites-pagination"
          >
            <span
              className="font-mono text-2xs tabular-nums text-muted-foreground"
              data-testid="sites-page-info"
            >
              {t('common.page_of_total', {
                page: currentPage,
                totalPages,
                total: totalFilteredSites,
              })}
            </span>
            <div className="flex items-center gap-2">
              <NativeSelect
                size="sm"
                className="w-28"
                aria-label={t('common.records_per_page')}
                data-testid="sites-pagesize-select"
                value={pageSize}
                onChange={(e) => {
                  const nextSize = normalizeSitePageSize(e.target.value, DEFAULT_SITE_PAGE_SIZE);
                  setPageSize(nextSize);
                  saveStoredSitePageSize(
                    typeof window !== 'undefined' ? window.localStorage : null,
                    SITE_PAGE_SIZE_STORAGE_KEY,
                    nextSize
                  );
                }}
              >
                {SITE_PAGE_SIZE_OPTIONS.map((size) => (
                  <NativeSelectOption key={size} value={size}>
                    {t('common.per_page_count', { count: size })}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              <div className="flex items-center gap-1">
                <Button
                  size="xs"
                  variant="ghost"
                  data-testid="sites-prev-page"
                  disabled={currentPage <= 1}
                  onClick={() => setPage((p) => Math.max(1, p - 1))}
                >
                  <HugeiconsIcon icon={ArrowLeft01Icon} strokeWidth={2} data-icon="inline-start" />
                  {t('common.previous')}
                </Button>
                <Button
                  size="xs"
                  variant="ghost"
                  data-testid="sites-next-page"
                  disabled={currentPage >= totalPages}
                  onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
                >
                  {t('common.next')}
                  <HugeiconsIcon icon={ArrowRight01Icon} strokeWidth={2} data-icon="inline-end" />
                </Button>
              </div>
            </div>
          </div>
        </>
      )}

      <SiteInspectorSheet
        site={inspectedSite}
        allSites={sites}
        groupPath={inspectedGroupPath}
        isOpenWindow={Boolean(inspectedSite && openSiteIds.has(inspectedSite.id))}
        rttMs={inspectedSite ? siteRttMs[inspectedSite.id] : undefined}
        isPinging={Boolean(inspectedSite && pingingIds.has(inspectedSite.id))}
        isBusy={Boolean(inspectedSite && (busySiteId === inspectedSite.id || deleting))}
        onClose={() => setInspectedSiteId(null)}
        onEnterSite={(site, tab, mode) => void onEnterSite(site, tab, mode)}
        onPingSite={(site) => void handlePingSite(site)}
        onShareSite={(site) => void copySiteShareLinks([site], t)}
        onEditSite={openEditModal}
        onArchiveToggle={(site) => void handleArchiveToggle(site)}
        onCopyEndpoint={(ep) => void handleCopyEndpoint(ep)}
      />

      <SiteConfigModal
        open={configModalOpen}
        onOpenChange={(nextOpen) => {
          setConfigModalOpen(nextOpen);
          if (!nextOpen) {
            setCreateDefaultRuntime(undefined);
          }
        }}
        site={editingSite}
        groups={groups}
        allSites={sites}
        defaultGroupId={selectedGroupId || DEFAULT_GROUP_ID}
        defaultRuntime={createDefaultRuntime}
        onOpenTrafficProfilesLibrary={onOpenTrafficProfilesLibrary}
        onOpenGenerator={onOpenGenerator}
        onOpenProxyPresetsSettings={onOpenProxyPresetsSettings}
        onOpenOpsecSettings={onOpenOpsecSettings}
        onSwitchToImport={!editingSite ? () => setImportModalOpen(true) : undefined}
        onCreated={async (created, { enterAfter }) => {
          await onRefresh(created.id);
          if (enterAfter) {
            await onEnterSite(created);
          } else {
            pushToast(t('sites.toast_added', { name: created.name }), 'success', 5500, {
              label: t('sites.enter_site'),
              testId: 'enter-created-site-btn',
              onClick: () => void onEnterSite(created),
            });
          }
        }}
        onUpdated={async (updated) => {
          await onRefresh(updated.id);
        }}
      />

      <ImportSiteModal
        open={importModalOpen}
        onOpenChange={setImportModalOpen}
        groups={groups}
        defaultGroupId={selectedGroupId || DEFAULT_GROUP_ID}
        onManageProxyPresets={onOpenProxyPresetsSettings}
        onImported={(res, { enterSite }) =>
          finalizeSiteShareImport(res, {
            enterSite,
            t,
            onRefresh,
            onEnterSite,
          })
        }
      />

      <AlertDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deleting) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent data-testid="delete-site-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('sites.delete_modal_title', { name: deleteTarget?.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('sites.delete_modal_desc', {
                name: deleteTarget?.name || '',
                id: deleteTarget?.id || '',
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="delete-site-cancel-btn" disabled={deleting}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="delete-site-confirm-btn"
              disabled={deleting}
              onClick={handleDeleteConfirm}
            >
              {showDeletingSpinner && <Spinner data-icon="inline-start" />}
              {showDeletingSpinner ? t('common.deleting') : t('sites.delete_confirm_btn')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={Boolean(deleteBlockedInfo)}
        onOpenChange={(open) => {
          if (!open) setDeleteBlockedInfo(null);
        }}
      >
        <AlertDialogContent data-testid="delete-site-in-use-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('site_proxy.in_use_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('site_proxy.in_use_desc', { name: deleteBlockedInfo?.site.name || '' })}
            </AlertDialogDescription>
          </AlertDialogHeader>

          {deleteBlockedInfo && (
            <div className="flex flex-col gap-3 text-xs">
              {deleteBlockedInfo.conflict.referencingSites.length > 0 && (
                <div className="flex flex-col gap-1" data-testid="delete-site-in-use-sites">
                  <span className="font-medium text-foreground">
                    {t('site_proxy.in_use_sites_label')}
                  </span>
                  <ul className="flex flex-col gap-1 rounded-lg border border-border/70 bg-muted/25 p-2">
                    {deleteBlockedInfo.conflict.referencingSites.map((ref) => {
                      const targetSite = sites.find((s) => s.id === ref.id);
                      return (
                        <li key={ref.id} className="flex items-center justify-between gap-2">
                          <span className="truncate font-mono text-foreground">{ref.name}</span>
                          {targetSite && (
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              data-testid={`in-use-edit-site-${ref.id}`}
                              onClick={() => {
                                setDeleteBlockedInfo(null);
                                openEditModal(targetSite);
                              }}
                            >
                              {t('site_proxy.in_use_edit_site')}
                            </Button>
                          )}
                        </li>
                      );
                    })}
                  </ul>
                </div>
              )}

              {deleteBlockedInfo.conflict.referencingProxies.length > 0 && (
                <div className="flex flex-col gap-1" data-testid="delete-site-in-use-proxies">
                  <span className="font-medium text-foreground">
                    {t('site_proxy.in_use_proxies_label')}
                  </span>
                  <ul className="flex flex-col gap-1 rounded-lg border border-border/70 bg-muted/25 p-2">
                    {deleteBlockedInfo.conflict.referencingProxies.map((ref) => (
                      <li key={ref.id} className="truncate font-mono text-foreground">
                        {ref.name}
                      </li>
                    ))}
                  </ul>
                </div>
              )}
            </div>
          )}

          <AlertDialogFooter>
            {onOpenTunnelProxies &&
              (deleteBlockedInfo?.conflict.referencingProxies.length ?? 0) > 0 && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="in-use-open-proxies-btn"
                  onClick={() => {
                    setDeleteBlockedInfo(null);
                    onOpenTunnelProxies();
                  }}
                >
                  {t('site_proxy.in_use_open_proxies')}
                </Button>
              )}
            <AlertDialogAction
              data-testid="delete-site-in-use-close-btn"
              onClick={() => setDeleteBlockedInfo(null)}
            >
              {t('common.close')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={bulkDeleteOpen}
        onOpenChange={(open) => !bulkBusy && setBulkDeleteOpen(open)}
      >
        <AlertDialogContent data-testid="bulk-delete-sites-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('sites.bulk_delete_title', { count: selectedSites.length })}
            </AlertDialogTitle>
            <AlertDialogDescription>{t('sites.bulk_delete_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          {hiddenSelectedCount > 0 && (
            <div
              className="rounded-lg border border-status-warn/40 bg-status-warn/10 px-3 py-2 text-xs text-status-warn"
              data-testid="bulk-delete-hidden-warning"
            >
              {t('sites.bulk_delete_hidden_warn', { count: hiddenSelectedCount })}
            </div>
          )}
          {selectedSites.length > 0 && (
            <ScrollArea
              className="max-h-36 rounded-lg border border-border/70 bg-muted/30"
              viewportClassName="py-2 pr-4 pl-3 text-xs text-foreground"
              padContent={false}
            >
              <ul className="flex flex-col gap-1" data-testid="bulk-delete-target-list">
                {selectedSites.slice(0, 6).map((site) => (
                  <li key={site.id} className="flex items-center justify-between gap-2 truncate">
                    <span className="truncate font-medium">{site.name}</span>
                    <span className="shrink-0 font-mono text-2xs text-muted-foreground">
                      {site.id}
                    </span>
                  </li>
                ))}
                {selectedSites.length > 6 && (
                  <li className="text-2xs text-muted-foreground">
                    {t('sites.bulk_delete_more', { count: selectedSites.length - 6 })}
                  </li>
                )}
              </ul>
            </ScrollArea>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel disabled={bulkBusy}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={bulkBusy}
              data-testid="bulk-delete-confirm-btn"
              onClick={() => void handleBulkDelete()}
            >
              {bulkBusy && <Spinner data-icon="inline-start" />}
              {t('sites.bulk_delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
