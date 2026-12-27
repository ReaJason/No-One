import { useCallback, useEffect, useRef, useState } from 'react';

import { api, formatErrorHint } from '@/api';
import {
  canUseSiteTab,
  getRenderedWorkspaceTabs,
  SHORTCUT_HOLD_DELAY_MS,
  type GateState,
} from '@/components/site-workspace/workspaceHelpers';
import type {
  PendingTabSwitch,
  WorkspaceUiAction,
} from '@/components/site-workspace/workspaceUiReducer';
import { pushToast } from '@/components/ui/toast';
import type { HubTab } from '@/lib/hubRoute';
import { useI18n } from '@/lib/i18n';
import { hasBlockingModal, isEditableKeyboardTarget } from '@/lib/keyboard';
import { resolveQuickSwitcherShortcutAction } from '@/lib/quickSwitcherHelpers';
import {
  focusControlHubWindow,
  openSiteInNewTab,
  openSiteManagementWindow,
} from '@/lib/windowSync';
import type { FileManagerSubView, Site, SiteGroup, SiteTab } from '@/types';

interface UseWorkspaceShortcutsAndQuickSwitcherOptions {
  siteId: string;
  isMac: boolean;
  desktopMode: boolean | undefined;
  quickOpen: boolean;
  settingsOpen: boolean;
  pendingTabSwitch: PendingTabSwitch | null;
  gateActive: boolean;
  gateStateRef: React.RefObject<GateState>;
  siteRef: React.RefObject<Site | null>;
  tabRef: React.RefObject<SiteTab>;
  settingsOpenRef: React.RefObject<boolean>;
  pendingTabSwitchRef: React.RefObject<PendingTabSwitch | null>;
  dispatchUi: React.Dispatch<WorkspaceUiAction>;
  handleFilesSubViewChange: (nextView: FileManagerSubView) => void;
  switchTab: (next: SiteTab, fromUser?: boolean, nextFilesView?: FileManagerSubView) => void;
}

export function useWorkspaceShortcutsAndQuickSwitcher({
  siteId,
  isMac,
  desktopMode,
  quickOpen,
  settingsOpen,
  pendingTabSwitch,
  gateActive,
  gateStateRef,
  siteRef,
  tabRef,
  settingsOpenRef,
  pendingTabSwitchRef,
  dispatchUi,
  handleFilesSubViewChange,
  switchTab,
}: UseWorkspaceShortcutsAndQuickSwitcherOptions) {
  const { t } = useI18n();
  const [groups, setGroups] = useState<SiteGroup[]>([]);
  const [allSites, setAllSites] = useState<Site[]>([]);
  const [openSiteIds, setOpenSiteIds] = useState<Set<string>>(() => new Set([siteId]));
  const quickDataFetchSeqRef = useRef(0);
  const shortcutHoldTimerRef = useRef<number | null>(null);
  const shortcutPeekVisibleRef = useRef(false);

  const refreshQuickSwitcherData = useCallback(async () => {
    const seq = ++quickDataFetchSeqRef.current;
    const [grpRes, sitesRes, winRes] = await Promise.all([
      api.listGroups().catch(() => ({ groups: [] as SiteGroup[] })),
      api.listSites(true).catch(() => ({ sites: [] as Site[] })),
      desktopMode ? api.listWindows().catch(() => null) : Promise.resolve(null),
    ]);
    if (seq !== quickDataFetchSeqRef.current) return;
    setGroups(grpRes.groups || []);
    setAllSites(sitesRes.sites || []);
    if (winRes?.desktop_mode) {
      const nextOpen = new Set(winRes.open_site_ids || []);
      nextOpen.add(siteId);
      setOpenSiteIds(nextOpen);
    } else {
      setOpenSiteIds(new Set([siteId]));
    }
  }, [desktopMode, siteId]);

  useEffect(() => {
    if (!quickOpen && !settingsOpen) return;
    void refreshQuickSwitcherData();
  }, [quickOpen, settingsOpen, refreshQuickSwitcherData]);

  const handleQuickSelectCurrentSiteTab = useCallback(
    (targetTab: SiteTab) => {
      if (!canUseSiteTab(siteRef.current, targetTab, gateStateRef.current === 'cached')) return;
      dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: false });
      if (targetTab === 'files' && tabRef.current === 'files') {
        handleFilesSubViewChange('browser');
      } else {
        switchTab(targetTab, true, targetTab === 'files' ? 'browser' : undefined);
      }
    },
    [dispatchUi, gateStateRef, handleFilesSubViewChange, siteRef, switchTab, tabRef]
  );

  const handleQuickEnterSite = useCallback(
    async (targetSite: Site, targetTab?: SiteTab) => {
      if (targetSite.id === siteId) {
        if (targetTab) {
          handleQuickSelectCurrentSiteTab(targetTab);
        }
        return;
      }
      try {
        const res = await openSiteManagementWindow(targetSite, {
          desktopMode,
          tab: targetTab,
        });
        if (res.blocked) {
          pushToast(
            t('sites.toast_popup_blocked', { name: targetSite.name }),
            'error',
            Number.POSITIVE_INFINITY,
            {
              label: t('sites.open_in_new_tab'),
              onClick: () => openSiteInNewTab(targetSite.id, targetTab),
            }
          );
        }
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      }
    },
    [desktopMode, handleQuickSelectCurrentSiteTab, siteId, t]
  );

  const handleQuickSelectGroup = useCallback(
    (groupId: string) => {
      void focusControlHubWindow(desktopMode, { tab: 'sites', groupId });
    },
    [desktopMode]
  );

  const handleQuickSwitchHubTab = useCallback(
    (hubTab: HubTab) => {
      void focusControlHubWindow(desktopMode, { tab: hubTab });
    },
    [desktopMode]
  );

  const handleQuickNewSite = useCallback(() => {
    void focusControlHubWindow(desktopMode, { tab: 'home', action: 'new-site' });
  }, [desktopMode]);

  const handleQuickGenerateArtifact = useCallback(() => {
    void focusControlHubWindow(desktopMode, { tab: 'generator' });
  }, [desktopMode]);

  useEffect(() => {
    const modKeyName = isMac ? 'Meta' : 'Control';

    const clearHoldTimer = () => {
      if (shortcutHoldTimerRef.current !== null) {
        window.clearTimeout(shortcutHoldTimerRef.current);
        shortcutHoldTimerRef.current = null;
      }
    };

    const hideShortcutPeek = () => {
      clearHoldTimer();
      if (shortcutPeekVisibleRef.current) {
        shortcutPeekVisibleRef.current = false;
        dispatchUi({ type: 'SET_SHORTCUT_PEEK_VISIBLE', visible: false });
      }
    };

    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing) {
        hideShortcutPeek();
        return;
      }

      if (e.key === modKeyName) {
        const otherModPressed = isMac ? e.ctrlKey : e.metaKey;
        const gateIsActive =
          gateStateRef.current === 'probing' || gateStateRef.current === 'failed';
        if (
          !e.repeat &&
          !otherModPressed &&
          !e.altKey &&
          !e.shiftKey &&
          !settingsOpenRef.current &&
          pendingTabSwitchRef.current === null &&
          !gateIsActive &&
          Boolean(siteRef.current) &&
          !hasBlockingModal() &&
          shortcutHoldTimerRef.current === null &&
          !shortcutPeekVisibleRef.current
        ) {
          shortcutHoldTimerRef.current = window.setTimeout(() => {
            shortcutHoldTimerRef.current = null;
            shortcutPeekVisibleRef.current = true;
            dispatchUi({ type: 'SET_SHORTCUT_PEEK_VISIBLE', visible: true });
          }, SHORTCUT_HOLD_DELAY_MS);
        }
        return;
      }

      if (!shortcutPeekVisibleRef.current) {
        clearHoldTimer();
      }
    };

    const onKeyUp = (e: KeyboardEvent) => {
      if (e.key === modKeyName || (isMac ? !e.metaKey : !e.ctrlKey)) {
        hideShortcutPeek();
      }
    };

    const onVisibilityChange = () => {
      if (document.hidden) {
        hideShortcutPeek();
      }
    };

    window.addEventListener('keydown', onKeyDown);
    window.addEventListener('keyup', onKeyUp);
    window.addEventListener('blur', hideShortcutPeek);
    document.addEventListener('visibilitychange', onVisibilityChange);
    return () => {
      hideShortcutPeek();
      window.removeEventListener('keydown', onKeyDown);
      window.removeEventListener('keyup', onKeyUp);
      window.removeEventListener('blur', hideShortcutPeek);
      document.removeEventListener('visibilitychange', onVisibilityChange);
    };
  }, [dispatchUi, gateStateRef, isMac, pendingTabSwitchRef, settingsOpenRef, siteRef]);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.isComposing || e.key === 'Process' || e.defaultPrevented || pendingTabSwitch !== null) {
        return;
      }
      const quickAction = resolveQuickSwitcherShortcutAction(e, {
        isMac,
        quickOpen,
        isEditableTarget: isEditableKeyboardTarget(e.target),
        hasBlockingModal: settingsOpen || hasBlockingModal(),
      });
      if (quickAction === 'close') {
        e.preventDefault();
        dispatchUi({ type: 'SET_QUICK_OPEN', open: false });
        return;
      }
      if (quickAction === 'open') {
        e.preventDefault();
        dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: false });
        dispatchUi({ type: 'SET_QUICK_OPEN', open: true });
        return;
      }
      const mod = isMac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
      if (!mod || e.altKey || e.shiftKey) return;

      if (e.key === ',' && siteRef.current) {
        e.preventDefault();
        dispatchUi({ type: 'SET_QUICK_OPEN', open: false });
        dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: false });
        dispatchUi({ type: 'SET_SETTINGS_OPEN', open: true });
        return;
      }

      if (quickOpen || settingsOpen || hasBlockingModal()) return;

      if (e.key.toLowerCase() === 'i' && siteRef.current) {
        if (isEditableKeyboardTarget(e.target)) return;
        e.preventDefault();
        dispatchUi({ type: 'TOGGLE_INSPECTOR_OPEN' });
        return;
      }

      if (gateActive) return;
      if (/^[1-9]$/.test(e.key)) {
        if (isEditableKeyboardTarget(e.target)) return;
        const targetTab = getRenderedWorkspaceTabs(siteRef.current?.runtime)[Number(e.key) - 1];
        if (
          targetTab &&
          canUseSiteTab(siteRef.current, targetTab, gateStateRef.current === 'cached')
        ) {
          e.preventDefault();
          dispatchUi({ type: 'SET_INSPECTOR_OPEN', open: false });
          if (targetTab === 'files' && tabRef.current === 'files') {
            handleFilesSubViewChange('browser');
          } else {
            switchTab(targetTab, true, targetTab === 'files' ? 'browser' : undefined);
          }
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    dispatchUi,
    gateActive,
    gateStateRef,
    handleFilesSubViewChange,
    isMac,
    pendingTabSwitch,
    quickOpen,
    settingsOpen,
    siteRef,
    switchTab,
    tabRef,
  ]);

  return {
    groups,
    allSites,
    openSiteIds,
    handleQuickSelectCurrentSiteTab,
    handleQuickEnterSite,
    handleQuickSelectGroup,
    handleQuickSwitchHubTab,
    handleQuickNewSite,
    handleQuickGenerateArtifact,
  };
}
