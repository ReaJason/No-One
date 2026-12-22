import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { flushSync } from 'react-dom';

import { clamp } from '@/lib/scrollManager';
import { computeVirtualRowLayout, type VirtualRowLayout } from '@/lib/virtualTable';

export interface UseVirtualTableRowsParams<T> {
  items: ReadonlyArray<T>;
  getItemId: (item: T, index: number) => string;
  estimatedRowHeight: number;
  overscan: number;
  headerHeight: number;
  defaultViewportHeight: number;
  resetKey?: unknown;
}

export interface ScrollToRowOptions {
  align?: 'start' | 'center';
  flush?: boolean;
}

export interface UseVirtualTableRowsResult {
  viewportCallbackRef: (el: HTMLElement | null) => void;
  viewportRef: React.RefObject<HTMLElement | null>;
  tbodyRef: React.RefObject<HTMLTableSectionElement | null>;
  virtualLayout: VirtualRowLayout;
  viewportHeight: number;
  resetScrollTop: () => void;
  scrollToRowIndex: (rowIndex: number, options?: ScrollToRowOptions) => void;
}

export function useVirtualTableRows<T>({
  items,
  getItemId,
  estimatedRowHeight,
  overscan,
  headerHeight,
  defaultViewportHeight,
  resetKey,
}: UseVirtualTableRowsParams<T>): UseVirtualTableRowsResult {
  const [viewportEl, setViewportEl] = useState<HTMLElement | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(defaultViewportHeight);
  const [measuredHeights, setMeasuredHeights] = useState<ReadonlyMap<string, number>>(
    () => new Map()
  );

  const viewportRef = useRef<HTMLElement | null>(null);
  const tbodyRef = useRef<HTMLTableSectionElement | null>(null);
  const measuredHeightsRef = useRef<Map<string, number>>(new Map());
  const committedScrollTopRef = useRef(0);
  const lastViewportWidthRef = useRef(0);
  const getItemIdRef = useRef(getItemId);
  getItemIdRef.current = getItemId;

  const viewportCallbackRef = useCallback((el: HTMLElement | null) => {
    viewportRef.current = el;
    setViewportEl(el);
  }, []);

  const resetScrollTop = useCallback(() => {
    if (viewportRef.current) {
      viewportRef.current.scrollTop = 0;
    }
    committedScrollTopRef.current = 0;
    setScrollTop(0);
  }, []);

  useEffect(() => {
    if (resetKey === undefined) return;
    measuredHeightsRef.current.clear();
    setMeasuredHeights(new Map());
    resetScrollTop();
  }, [resetKey, resetScrollTop]);

  useEffect(() => {
    const el = viewportEl;
    if (!el) return;

    const initialH = el.clientHeight;
    const initialW = el.clientWidth;
    if (initialH > 0) {
      setViewportHeight((prev) => (Math.abs(prev - initialH) > 1 ? initialH : prev));
    }
    if (initialW > 0) {
      lastViewportWidthRef.current = initialW;
    }

    const flushThreshold = estimatedRowHeight * overscan * 0.6;
    let rafId = 0;
    const onScroll = () => {
      const nextTop = el.scrollTop;
      // Commit large jumps synchronously so fast thumb drags or programmatic jumps mount rows before paint.
      if (Math.abs(nextTop - committedScrollTopRef.current) > flushThreshold) {
        if (rafId) {
          cancelAnimationFrame(rafId);
          rafId = 0;
        }
        committedScrollTopRef.current = nextTop;
        flushSync(() => {
          setScrollTop(nextTop);
        });
        return;
      }
      if (rafId) return;
      rafId = requestAnimationFrame(() => {
        rafId = 0;
        const latestTop = el.scrollTop;
        committedScrollTopRef.current = latestTop;
        setScrollTop(latestTop);
      });
    };

    el.addEventListener('scroll', onScroll, { passive: true });

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(() => {
        const nextH = el.clientHeight;
        const nextW = el.clientWidth;
        // Preserve last valid dimensions while KeepAliveTabPanel hides this tab.
        if (nextH > 0) {
          setViewportHeight((prev) => (Math.abs(prev - nextH) > 1 ? nextH : prev));
        }
        if (nextW > 0) {
          if (
            lastViewportWidthRef.current > 0 &&
            Math.abs(nextW - lastViewportWidthRef.current) > 4
          ) {
            measuredHeightsRef.current.clear();
            setMeasuredHeights(new Map());
          }
          lastViewportWidthRef.current = nextW;
        }
      });
      ro.observe(el);
    }

    return () => {
      el.removeEventListener('scroll', onScroll);
      if (rafId) cancelAnimationFrame(rafId);
      ro?.disconnect();
    };
  }, [estimatedRowHeight, overscan, viewportEl]);

  const virtualLayout = useMemo(
    () =>
      computeVirtualRowLayout({
        count: items.length,
        getRowHeight: (index) =>
          measuredHeights.get(getItemIdRef.current(items[index], index)) ?? estimatedRowHeight,
        scrollTop,
        viewportHeight,
        overscan,
        headerHeight,
      }),
    [estimatedRowHeight, headerHeight, items, measuredHeights, overscan, scrollTop, viewportHeight]
  );

  useLayoutEffect(() => {
    const tbody = tbodyRef.current;
    if (!tbody || items.length === 0) return;
    const rows = tbody.querySelectorAll<HTMLTableRowElement>('tr[data-vrow-id]');
    let totalDelta = 0;
    for (const rowEl of rows) {
      const id = rowEl.dataset.vrowId;
      if (!id) continue;
      const h = rowEl.offsetHeight;
      // Ignore zero-height measurements while KeepAliveTabPanel skips layout.
      if (h <= 0) continue;
      const prev = measuredHeightsRef.current.get(id);
      if (prev === undefined || Math.abs(prev - h) > 1) {
        measuredHeightsRef.current.set(id, h);
        totalDelta += Math.abs((prev ?? estimatedRowHeight) - h);
      }
    }
    if (totalDelta > 2) {
      setMeasuredHeights(new Map(measuredHeightsRef.current));
    }
  }, [
    estimatedRowHeight,
    items,
    measuredHeights,
    virtualLayout.endIndex,
    virtualLayout.startIndex,
  ]);

  const layoutRef = useRef(virtualLayout);
  layoutRef.current = virtualLayout;

  const scrollToRowIndex = useCallback(
    (rowIndex: number, options?: ScrollToRowOptions) => {
      const el = viewportRef.current;
      const layout = layoutRef.current;
      if (!el || rowIndex < 0 || rowIndex >= layout.offsets.length - 1) return;
      const rowTop = layout.offsets[rowIndex] ?? 0;
      const rowHeight = Math.max(1, (layout.offsets[rowIndex + 1] ?? rowTop) - rowTop);
      const clientH = el.clientHeight > 0 ? el.clientHeight : viewportHeight;
      const maxScroll = Math.max(0, headerHeight + layout.totalBodyHeight - clientH);
      const desiredOffset =
        options?.align === 'center' ? Math.max(0, (clientH - rowHeight) / 2) : headerHeight;
      const targetTop = clamp(headerHeight + rowTop - desiredOffset, 0, maxScroll);
      el.scrollTop = targetTop;
      committedScrollTopRef.current = targetTop;
      if (options?.flush) {
        flushSync(() => {
          setScrollTop(targetTop);
        });
      } else {
        setScrollTop(targetTop);
      }
    },
    [headerHeight, viewportHeight]
  );

  return {
    viewportCallbackRef,
    viewportRef,
    tbodyRef,
    virtualLayout,
    viewportHeight,
    resetScrollTop,
    scrollToRowIndex,
  };
}
