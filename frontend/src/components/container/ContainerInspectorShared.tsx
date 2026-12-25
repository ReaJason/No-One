import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { flushSync } from 'react-dom';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon } from '@hugeicons/core-free-icons';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { computeVirtualRowLayout, type VirtualRowLayout } from '@/lib/virtualTable';

const DEFAULT_ESTIMATED_ROW_HEIGHT = 76;
const DEFAULT_VIRTUAL_OVERSCAN = 10;
const DEFAULT_TABLE_HEADER_HEIGHT = 36;
const FLUSH_SCROLL_JUMP_THRESHOLD = 480;

export function ContainerDetailRow({
  label,
  value,
  onCopy,
  copyLabel,
}: {
  label: string;
  value: string;
  onCopy?: () => void;
  copyLabel?: string;
}) {
  return (
    <div className="flex flex-col gap-1 border-b border-border/60 pb-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-xs text-muted-foreground">{label}</span>
        {onCopy && (
          <Button size="icon-sm" variant="ghost" aria-label={copyLabel} onClick={onCopy}>
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3" />
          </Button>
        )}
      </div>
      <span className="break-all font-mono text-xs text-foreground select-text">{value}</span>
    </div>
  );
}

export function ContainerDetailList({ label, items }: { label: string; items: readonly string[] }) {
  return (
    <div className="flex flex-col gap-1 border-b border-border/60 pb-2">
      <span className="text-xs text-muted-foreground">{label}</span>
      <div className="flex flex-wrap gap-1">
        {items.map((item) => (
          <Badge
            key={item}
            variant="outline"
            className="h-auto min-h-5 max-w-full py-1 font-mono text-xs break-all whitespace-normal select-text"
          >
            {item}
          </Badge>
        ))}
      </div>
    </div>
  );
}

export function useVirtualContainerTable<T>({
  items,
  getItemId,
  rowDataAttr = 'data-virtual-row-id',
  estimatedRowHeight = DEFAULT_ESTIMATED_ROW_HEIGHT,
  overscan = DEFAULT_VIRTUAL_OVERSCAN,
  headerHeight = DEFAULT_TABLE_HEADER_HEIGHT,
}: {
  items: readonly T[];
  getItemId: (item: T) => string;
  rowDataAttr?: string;
  estimatedRowHeight?: number;
  overscan?: number;
  headerHeight?: number;
}): {
  setViewportEl: (el: HTMLDivElement | null) => void;
  tbodyRef: React.RefObject<HTMLTableSectionElement | null>;
  virtualLayout: VirtualRowLayout;
  renderedItems: readonly T[];
} {
  const [viewportEl, setViewportEl] = useState<HTMLDivElement | null>(null);
  const tbodyRef = useRef<HTMLTableSectionElement | null>(null);
  const [scrollTop, setScrollTop] = useState(0);
  const [viewportHeight, setViewportHeight] = useState(640);
  const committedScrollTopRef = useRef(0);
  const lastViewportWidthRef = useRef(0);
  const measuredHeightsRef = useRef<Map<string, number>>(new Map());
  const [measuredHeights, setMeasuredHeights] = useState<ReadonlyMap<string, number>>(
    () => new Map()
  );

  useEffect(() => {
    if (!viewportEl) return;
    const initialH = viewportEl.clientHeight;
    const initialW = viewportEl.clientWidth;
    if (initialH > 0) {
      setViewportHeight((prev) => (Math.abs(prev - initialH) > 1 ? initialH : prev));
    }
    if (initialW > 0) {
      lastViewportWidthRef.current = initialW;
    }

    let rafId = 0;
    const onScroll = () => {
      const nextTop = viewportEl.scrollTop;
      if (Math.abs(nextTop - committedScrollTopRef.current) > FLUSH_SCROLL_JUMP_THRESHOLD) {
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
        const latestTop = viewportEl.scrollTop;
        committedScrollTopRef.current = latestTop;
        setScrollTop(latestTop);
      });
    };

    viewportEl.addEventListener('scroll', onScroll, { passive: true });

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(() => {
        const nextH = viewportEl.clientHeight;
        const nextW = viewportEl.clientWidth;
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
      ro.observe(viewportEl);
    }

    return () => {
      viewportEl.removeEventListener('scroll', onScroll);
      if (rafId) cancelAnimationFrame(rafId);
      ro?.disconnect();
    };
  }, [viewportEl]);

  const virtualLayout = useMemo(
    () =>
      computeVirtualRowLayout({
        count: items.length,
        getRowHeight: (index) => measuredHeights.get(getItemId(items[index])) ?? estimatedRowHeight,
        scrollTop,
        viewportHeight,
        overscan,
        headerHeight,
      }),
    [
      estimatedRowHeight,
      getItemId,
      headerHeight,
      items,
      measuredHeights,
      overscan,
      scrollTop,
      viewportHeight,
    ]
  );

  useLayoutEffect(() => {
    const tbody = tbodyRef.current;
    if (!tbody || items.length === 0) return;
    const rows = tbody.querySelectorAll<HTMLTableRowElement>(`tr[${rowDataAttr}]`);
    let totalDelta = 0;
    for (const rowEl of rows) {
      const id = rowEl.getAttribute(rowDataAttr);
      if (!id) continue;
      const h = rowEl.offsetHeight;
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
    rowDataAttr,
    virtualLayout.endIndex,
    virtualLayout.startIndex,
  ]);

  const renderedItems = useMemo(
    () => items.slice(virtualLayout.startIndex, virtualLayout.endIndex),
    [items, virtualLayout.endIndex, virtualLayout.startIndex]
  );

  return {
    setViewportEl,
    tbodyRef,
    virtualLayout,
    renderedItems,
  };
}
