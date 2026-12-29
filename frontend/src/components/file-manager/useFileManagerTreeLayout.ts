import type React from 'react';
import { useEffect, useState } from 'react';

import type { SiteFilesPreferences } from '@/types';
import {
  DEFAULT_TREE_WIDTH,
  TREE_WIDTH_STORAGE_KEY,
  clampTreeWidth,
  loadInitialTreeWidth,
} from './controllerHelpers';

export function useFileManagerTreeLayout(
  prefs: SiteFilesPreferences | undefined,
  onUpdatePreferencesRef: React.RefObject<((patch: SiteFilesPreferences) => void) | undefined>
) {
  const [treeOpen, setTreeOpenState] = useState(() => prefs?.tree_open ?? true);
  const [treeWidth, setTreeWidth] = useState<number>(loadInitialTreeWidth);
  const [resizingTree, setResizingTree] = useState(false);
  const [viewerMaximized, setViewerMaximized] = useState(false);

  useEffect(() => {
    if (prefs?.tree_open !== undefined) setTreeOpenState(prefs.tree_open);
  }, [prefs?.tree_open]);

  function setTreeOpen(next: boolean | ((prev: boolean) => boolean)) {
    setTreeOpenState((prev) => {
      const resolved = typeof next === 'function' ? next(prev) : next;
      onUpdatePreferencesRef.current?.({ tree_open: resolved });
      return resolved;
    });
  }

  function collapseTreeForCompactPreview() {
    setTreeOpenState(false);
  }

  function persistWidth(width: number) {
    try {
      localStorage.setItem(TREE_WIDTH_STORAGE_KEY, String(width));
    } catch {
      // ignore storage errors
    }
  }

  function handleTreeResizePointerDown(e: React.PointerEvent<HTMLDivElement>) {
    if (e.button !== 0) return;
    e.preventDefault();
    const startX = e.clientX;
    const startWidth = treeWidth;
    setResizingTree(true);

    const onMove = (ev: PointerEvent) => {
      setTreeWidth(clampTreeWidth(startWidth + (ev.clientX - startX)));
    };
    const onUp = (ev: PointerEvent) => {
      setResizingTree(false);
      persistWidth(clampTreeWidth(startWidth + (ev.clientX - startX)));
      window.removeEventListener('pointermove', onMove);
      window.removeEventListener('pointerup', onUp);
      window.removeEventListener('pointercancel', onUp);
    };

    window.addEventListener('pointermove', onMove);
    window.addEventListener('pointerup', onUp);
    window.addEventListener('pointercancel', onUp);
  }

  function setPersistedTreeWidth(nextWidth: number) {
    const clamped = clampTreeWidth(nextWidth);
    setTreeWidth(clamped);
    persistWidth(clamped);
  }

  function resetTreeWidth() {
    setPersistedTreeWidth(DEFAULT_TREE_WIDTH);
  }

  return {
    treeOpen,
    setTreeOpen,
    collapseTreeForCompactPreview,
    treeWidth,
    resizingTree,
    handleTreeResizePointerDown,
    setPersistedTreeWidth,
    resetTreeWidth,
    viewerMaximized,
    setViewerMaximized,
  };
}
