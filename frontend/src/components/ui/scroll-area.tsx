import React, {
  forwardRef,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { createPortal } from 'react-dom';
import { cn } from 'cn';

import {
  animateScrollTo,
  clamp,
  computeDockTickWidth,
  computeHoverCardTop,
  computeThumbMetrics,
  computeThumbOffset,
  extractMatchSnippet,
  getEffectiveCssZoom,
  getSystemScrollbarMode,
  isCoarsePointer,
  isForcedColors,
  prefersReducedMotion,
  sampleSearchMatchIndices,
  scrollScheduler,
  stepThumbLength,
  subscribeSystemScrollbarMode,
  type FrameTask,
  type ScrollAnimationHandle,
  type ScrollAxis,
  type SystemScrollbarMode,
} from '@/lib/scrollManager';

export interface ScrollSearchMatch {
  id: string;
  ratio: number;
  before: string;
  match: string;
  after: string;
  cutStart: boolean;
  cutEnd: boolean;
  tag?: string;
  current?: boolean;
  onSelect: () => void;
}

export interface ScrollLandmark {
  id: string;
  ratio: number;
  topPx: number;
  title: string;
  preview: string;
  tag?: string;
  onSelect: () => void;
}

export type ScrollOrientation = 'vertical' | 'horizontal' | 'both';
export type ScrollBarVariant = 'default' | 'menu' | 'compact';

const MIN_THUMB_PX = 32;
const MAX_THUMB_RATIO = 0.4;
const END_INSET_PX = 3;
const FADE_DELAY_MS = 800;
const PAGE_SCROLL_DURATION_MS = 260;
const MATCH_SCROLL_DURATION_MS = 420;
const LANDMARK_SCROLL_DURATION_MS = 320;

interface HoverCardState {
  kind: 'match' | 'landmark';
  id: string;
  markClientY: number;
  barRight: number;
  before?: string;
  match?: string;
  after?: string;
  cutStart?: boolean;
  cutEnd?: boolean;
  current?: boolean;
  title?: string;
  preview?: string;
  tag?: string;
}

interface BubbleState {
  label: string;
  shown: boolean;
  top: number;
  left: number;
}

interface ScrollerAdapter {
  getScrollPos: (axis: ScrollAxis) => number;
  setScrollPos: (axis: ScrollAxis, value: number) => void;
  getScrollSize: (axis: ScrollAxis) => number;
  getClientSize: (axis: ScrollAxis) => number;
  addScrollListener: (fn: () => void) => () => void;
  addCancelListeners: (fn: () => void) => () => void;
  getObserveTargets: () => Element[];
  resolveGroupLabel: (
    selector: string,
    thumbRatio: number,
    thumbCenterTrackFraction: number
  ) => string | null;
}

function createElementAdapter(el: HTMLElement): ScrollerAdapter {
  return {
    getScrollPos: (axis) => (axis === 'y' ? el.scrollTop : el.scrollLeft),
    setScrollPos: (axis, value) => {
      if (axis === 'y') el.scrollTop = value;
      else el.scrollLeft = value;
    },
    getScrollSize: (axis) => (axis === 'y' ? el.scrollHeight : el.scrollWidth),
    getClientSize: (axis) => (axis === 'y' ? el.clientHeight : el.clientWidth),
    addScrollListener: (fn) => {
      el.addEventListener('scroll', fn, { passive: true });
      return () => el.removeEventListener('scroll', fn);
    },
    addCancelListeners: (fn) => {
      el.addEventListener('wheel', fn, { passive: true });
      el.addEventListener('touchstart', fn, { passive: true });
      return () => {
        el.removeEventListener('wheel', fn);
        el.removeEventListener('touchstart', fn);
      };
    },
    getObserveTargets: () => {
      const targets: Element[] = [el];
      if (el.firstElementChild) targets.push(el.firstElementChild);
      return targets;
    },
    resolveGroupLabel: (selector, _thumbRatio, thumbCenterFraction) => {
      const groups = el.querySelectorAll<HTMLElement>(selector);
      if (groups.length === 0) return null;
      const rect = el.getBoundingClientRect();
      const targetY = rect.top + clamp(thumbCenterFraction, 0, 1) * rect.height;
      let activeLabel: string | null = null;
      for (const group of groups) {
        const label = group.getAttribute('data-scroll-group')?.trim();
        if (!label) continue;
        const gRect = group.getBoundingClientRect();
        if (gRect.top <= targetY) {
          activeLabel = label;
        } else if (activeLabel === null) {
          activeLabel = label;
          break;
        }
      }
      return activeLabel;
    },
  };
}

function createDocumentAdapter(): ScrollerAdapter {
  const getDocEl = () => document.scrollingElement ?? document.documentElement;
  return {
    getScrollPos: (axis) => {
      const el = getDocEl();
      return axis === 'y' ? el.scrollTop : el.scrollLeft;
    },
    setScrollPos: (axis, value) => {
      const el = getDocEl();
      if (axis === 'y') el.scrollTop = value;
      else el.scrollLeft = value;
    },
    getScrollSize: (axis) => {
      const el = getDocEl();
      return axis === 'y' ? el.scrollHeight : el.scrollWidth;
    },
    getClientSize: (axis) => (axis === 'y' ? window.innerHeight : window.innerWidth),
    addScrollListener: (fn) => {
      window.addEventListener('scroll', fn, { passive: true });
      window.addEventListener('resize', fn, { passive: true });
      return () => {
        window.removeEventListener('scroll', fn);
        window.removeEventListener('resize', fn);
      };
    },
    addCancelListeners: (fn) => {
      window.addEventListener('wheel', fn, { passive: true });
      window.addEventListener('touchstart', fn, { passive: true });
      return () => {
        window.removeEventListener('wheel', fn);
        window.removeEventListener('touchstart', fn);
      };
    },
    getObserveTargets: () => {
      const targets: Element[] = [document.documentElement];
      if (document.body) targets.push(document.body);
      return targets;
    },
    resolveGroupLabel: (selector, _thumbRatio, thumbCenterFraction) => {
      const groups = document.querySelectorAll<HTMLElement>(selector);
      if (groups.length === 0) return null;
      const targetY = clamp(thumbCenterFraction, 0, 1) * window.innerHeight;
      let activeLabel: string | null = null;
      for (const group of groups) {
        const label = group.getAttribute('data-scroll-group')?.trim();
        if (!label) continue;
        const gRect = group.getBoundingClientRect();
        if (gRect.top <= targetY) {
          activeLabel = label;
        } else if (activeLabel === null) {
          activeLabel = label;
          break;
        }
      }
      return activeLabel;
    },
  };
}

function useSystemMode(): SystemScrollbarMode {
  const [mode, setMode] = useState<SystemScrollbarMode>(() => getSystemScrollbarMode());
  useEffect(() => {
    setMode(getSystemScrollbarMode());
    return subscribeSystemScrollbarMode(setMode);
  }, []);
  return mode;
}

const ScrollHoverCard: React.FC<{ card: HoverCardState | null }> = ({ card }) => {
  const cardRef = useRef<HTMLDivElement | null>(null);
  const [cardHeight, setCardHeight] = useState(88);

  useLayoutEffect(() => {
    const el = cardRef.current;
    if (!el || !card) return;
    const measured = el.getBoundingClientRect().height;
    if (measured > 0 && Math.abs(measured - cardHeight) > 1) {
      setCardHeight(measured);
    }
  }, [card, cardHeight]);

  if (!card || typeof document === 'undefined' || isCoarsePointer() || isForcedColors()) {
    return null;
  }

  const top = computeHoverCardTop(card.markClientY, cardHeight, window.innerHeight, 12);
  const right = Math.max(16, window.innerWidth - card.barRight + 44);

  return createPortal(
    <div
      ref={cardRef}
      aria-hidden="true"
      className="noone-scroll-card"
      data-testid="scroll-hover-card"
      style={{ top: `${top}px`, right: `${right}px` }}
    >
      {card.kind === 'match' ? (
        <div className="noone-scroll-card-snippet">
          {card.cutStart ? '…' : null}
          {card.before}
          <span className="noone-scroll-card-mark" data-current={card.current ? 'true' : undefined}>
            {card.match}
          </span>
          {card.after}
          {card.cutEnd ? '…' : null}
        </div>
      ) : (
        <>
          <div className="noone-scroll-card-title">{card.title}</div>
          {card.preview ? <div className="noone-scroll-card-preview">{card.preview}</div> : null}
        </>
      )}
      {card.tag ? <div className="noone-scroll-card-tag">{card.tag}</div> : null}
    </div>,
    document.body
  );
};

interface SingleAxisBarProps {
  axis: ScrollAxis;
  adapter: ScrollerAdapter | null;
  variant: ScrollBarVariant;
  isPage?: boolean;
  pageTopOffset?: number;
  hasOtherAxis?: boolean;
  stickyHostRef?: React.RefObject<HTMLElement | null>;
  stickySurface?: 'background' | 'card';
  searchMatches?: ScrollSearchMatch[];
  landmarks?: ScrollLandmark[];
  groupSelector?: string;
  onScrollabilityChange?: (scrollable: boolean) => void;
}

const SingleAxisBar: React.FC<SingleAxisBarProps> = ({
  axis,
  adapter,
  variant,
  isPage = false,
  pageTopOffset = 48,
  hasOtherAxis = false,
  stickyHostRef,
  stickySurface = 'background',
  searchMatches,
  landmarks,
  groupSelector,
  onScrollabilityChange,
}) => {
  const mode = useSystemMode();
  const barRef = useRef<HTMLDivElement | null>(null);
  const thumbRef = useRef<HTMLDivElement | null>(null);
  const railRef = useRef<HTMLDivElement | null>(null);
  const landmarkRefs = useRef<Array<HTMLDivElement | null>>([]);

  const [hovered, setHovered] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [visible, setVisible] = useState(mode === 'always');
  const [scrollable, setScrollable] = useState(false);
  const [stuck, setStuck] = useState(false);
  const [activeLandmarkId, setActiveLandmarkId] = useState<string | null>(null);
  const [hoverCard, setHoverCard] = useState<HoverCardState | null>(null);
  const [bubble, setBubble] = useState<BubbleState>({
    label: '',
    shown: false,
    top: 0,
    left: 0,
  });

  const thumbLengthRef = useRef(0);
  const thumbOffsetRef = useRef(END_INSET_PX);
  const usableTrackRef = useRef(0);
  const maxScrollRef = useRef(0);
  const scrollableRef = useRef(false);
  const hoveredRef = useRef(false);
  const draggingRef = useRef(false);
  const modeRef = useRef(mode);
  const fadeTimerRef = useRef<number | null>(null);
  const bubbleTimerRef = useRef<number | null>(null);
  const animHandleRef = useRef<ScrollAnimationHandle | null>(null);
  const dragStateRef = useRef<{
    pointerId: number;
    startClient: number;
    startScroll: number;
    travelPx: number;
    maxScroll: number;
  } | null>(null);
  const pointerYRef = useRef<number | null>(null);
  const landmarksRef = useRef(landmarks);
  landmarksRef.current = landmarks;
  const onScrollabilityRef = useRef(onScrollabilityChange);
  onScrollabilityRef.current = onScrollabilityChange;

  hoveredRef.current = hovered;
  draggingRef.current = dragging;
  modeRef.current = mode;

  const clearFadeTimer = useCallback(() => {
    if (fadeTimerRef.current !== null) {
      window.clearTimeout(fadeTimerRef.current);
      fadeTimerRef.current = null;
    }
  }, []);

  const scheduleFadeOut = useCallback(() => {
    clearFadeTimer();
    if (modeRef.current === 'always' && !isCoarsePointer()) {
      setVisible(true);
      return;
    }
    if (hoveredRef.current || draggingRef.current) {
      setVisible(true);
      return;
    }
    fadeTimerRef.current = window.setTimeout(() => {
      fadeTimerRef.current = null;
      if (!hoveredRef.current && !draggingRef.current) {
        setVisible(false);
      }
    }, FADE_DELAY_MS);
  }, [clearFadeTimer]);

  const revealBar = useCallback(
    (autoFade: boolean) => {
      setVisible(true);
      if (autoFade) {
        scheduleFadeOut();
      } else {
        clearFadeTimer();
      }
    },
    [clearFadeTimer, scheduleFadeOut]
  );

  useEffect(() => {
    if (mode === 'always' && !isCoarsePointer()) {
      clearFadeTimer();
      setVisible(true);
    } else if (!hoveredRef.current && !draggingRef.current) {
      setVisible(false);
    }
  }, [mode, clearFadeTimer]);

  const updateDockWidths = useCallback((localPointerY: number | null) => {
    const items = landmarksRef.current;
    const barEl = barRef.current;
    if (!items || items.length === 0 || !barEl) return;
    const trackH = barEl.clientHeight;
    const usable = Math.max(0, trackH - END_INSET_PX * 2);
    for (let i = 0; i < items.length; i += 1) {
      const node = landmarkRefs.current[i];
      if (!node) continue;
      const tickY = END_INSET_PX + clamp(items[i].ratio, 0, 1) * usable;
      const width = computeDockTickWidth(localPointerY, tickY);
      node.style.width = `${width.toFixed(1)}px`;
    }
  }, []);

  const updateActiveLandmark = useCallback(() => {
    const items = landmarksRef.current;
    if (!adapter || !items || items.length === 0 || axis !== 'y') {
      setActiveLandmarkId((prev) => (prev === null ? prev : null));
      return;
    }
    const scrollPos = adapter.getScrollPos('y');
    const clientSize = adapter.getClientSize('y');
    const threshold = scrollPos + clientSize * 0.3;
    let active: string | null = items[0].id;
    for (const lm of items) {
      if (lm.topPx <= threshold) {
        active = lm.id;
      } else {
        break;
      }
    }
    setActiveLandmarkId((prev) => (prev === active ? prev : active));
  }, [adapter, axis]);

  const updateStickyState = useCallback(() => {
    const hostEl = stickyHostRef?.current;
    const railEl = railRef.current;
    if (!hostEl || !railEl) return;
    const hostRect = hostEl.getBoundingClientRect();
    const railRect = railEl.getBoundingClientRect();
    const isStuckNow = hostRect.bottom > railRect.bottom + 2 && hostRect.top < railRect.bottom;
    setStuck((prev) => (prev === isStuckNow ? prev : isStuckNow));
  }, [stickyHostRef]);

  const updateGroupBubble = useCallback(
    (offsetPx: number, lengthPx: number) => {
      if (!groupSelector || !adapter || axis !== 'y' || !barRef.current) return;
      const barRect = barRef.current.getBoundingClientRect();
      const zoom = getEffectiveCssZoom();
      const centerLocal = offsetPx + lengthPx / 2;
      const fraction =
        barRef.current.clientHeight > 0 ? centerLocal / barRef.current.clientHeight : 0;
      const label = adapter.resolveGroupLabel(groupSelector, 0, fraction);
      if (!label) return;
      const clientY = barRect.top + centerLocal * zoom;
      const clientLeft = barRect.left - 12;
      setBubble({
        label,
        shown: true,
        top: clientY,
        left: clientLeft,
      });
    },
    [adapter, axis, groupSelector]
  );

  const syncTaskRef = useRef<FrameTask | null>(null);

  const requestSync = useCallback(() => {
    if (syncTaskRef.current) {
      scrollScheduler.request(syncTaskRef.current);
    }
  }, []);

  useEffect(() => {
    if (!adapter) return;

    const frameTask: FrameTask = (_nowMs, dtSec) => {
      const barEl = barRef.current;
      const thumbEl = thumbRef.current;
      if (!barEl || !thumbEl) return false;

      const trackSize = axis === 'y' ? barEl.clientHeight : barEl.clientWidth;
      const scrollPos = adapter.getScrollPos(axis);
      const scrollSize = adapter.getScrollSize(axis);
      const clientSize = adapter.getClientSize(axis);

      const metrics = computeThumbMetrics({
        scrollPos,
        scrollSize,
        clientSize,
        trackSize,
        minThumbPx: MIN_THUMB_PX,
        maxThumbRatio: MAX_THUMB_RATIO,
        endInsetPx: END_INSET_PX,
      });

      if (metrics.canScroll !== scrollableRef.current) {
        scrollableRef.current = metrics.canScroll;
        setScrollable(metrics.canScroll);
        onScrollabilityRef.current?.(metrics.canScroll);
      }

      if (!metrics.canScroll) {
        thumbLengthRef.current = 0;
        return false;
      }

      const stepped = stepThumbLength(
        thumbLengthRef.current,
        metrics.targetLength,
        dtSec,
        prefersReducedMotion()
      );
      thumbLengthRef.current = stepped.value;
      usableTrackRef.current = metrics.usableTrack;
      maxScrollRef.current = metrics.maxScroll;

      const offset = computeThumbOffset(
        metrics.ratio,
        metrics.usableTrack,
        stepped.value,
        END_INSET_PX
      );
      thumbOffsetRef.current = offset;

      if (axis === 'y') {
        thumbEl.style.height = `${stepped.value.toFixed(2)}px`;
        thumbEl.style.transform = `translate3d(0, ${offset.toFixed(2)}px, 0)`;
      } else {
        thumbEl.style.width = `${stepped.value.toFixed(2)}px`;
        thumbEl.style.transform = `translate3d(${offset.toFixed(2)}px, 0, 0)`;
      }

      if (draggingRef.current && groupSelector && axis === 'y') {
        updateGroupBubble(offset, stepped.value);
      }

      if (stickyHostRef) {
        updateStickyState();
      }

      return !stepped.settled;
    };

    syncTaskRef.current = frameTask;

    const handleScroll = () => {
      revealBar(true);
      updateActiveLandmark();
      scrollScheduler.request(frameTask);
    };

    const handleCancel = () => {
      animHandleRef.current?.cancel();
      animHandleRef.current = null;
    };

    const offScroll = adapter.addScrollListener(handleScroll);
    const offCancel = adapter.addCancelListeners(handleCancel);

    let ro: ResizeObserver | null = null;
    if (typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(() => {
        updateActiveLandmark();
        scrollScheduler.request(frameTask);
      });
      for (const target of adapter.getObserveTargets()) {
        ro.observe(target);
      }
      if (barRef.current) ro.observe(barRef.current);
    }

    let offAncestorScroll: (() => void) | null = null;
    if (stickyHostRef) {
      const onGlobalScroll = () => {
        updateStickyState();
      };
      document.addEventListener('scroll', onGlobalScroll, { capture: true, passive: true });
      window.addEventListener('resize', onGlobalScroll, { passive: true });
      offAncestorScroll = () => {
        document.removeEventListener('scroll', onGlobalScroll, true);
        window.removeEventListener('resize', onGlobalScroll);
      };
    }

    updateActiveLandmark();
    scrollScheduler.request(frameTask);

    return () => {
      offScroll();
      offCancel();
      offAncestorScroll?.();
      ro?.disconnect();
      scrollScheduler.cancel(frameTask);
      syncTaskRef.current = null;
      animHandleRef.current?.cancel();
      clearFadeTimer();
      if (bubbleTimerRef.current !== null) {
        window.clearTimeout(bubbleTimerRef.current);
        bubbleTimerRef.current = null;
      }
    };
  }, [
    adapter,
    axis,
    clearFadeTimer,
    groupSelector,
    revealBar,
    stickyHostRef,
    updateActiveLandmark,
    updateGroupBubble,
    updateStickyState,
  ]);

  useEffect(() => {
    updateActiveLandmark();
    updateDockWidths(pointerYRef.current);
    requestSync();
  }, [landmarks, searchMatches, updateActiveLandmark, updateDockWidths, requestSync]);

  const handlePointerEnter = () => {
    if (isCoarsePointer()) return;
    setHovered(true);
    hoveredRef.current = true;
    revealBar(false);
    updateDockWidths(pointerYRef.current);
  };

  const handlePointerLeave = () => {
    setHovered(false);
    hoveredRef.current = false;
    pointerYRef.current = null;
    updateDockWidths(null);
    setHoverCard(null);
    scheduleFadeOut();
  };

  const handlePointerMoveBar = (e: React.PointerEvent<HTMLDivElement>) => {
    if (dragStateRef.current && adapter) {
      const drag = dragStateRef.current;
      const zoom = getEffectiveCssZoom();
      const clientCoord = axis === 'y' ? e.clientY : e.clientX;
      const deltaPx = (clientCoord - drag.startClient) / zoom;
      const ratioDelta = drag.travelPx > 0 ? deltaPx / drag.travelPx : 0;
      const nextScroll = clamp(drag.startScroll + ratioDelta * drag.maxScroll, 0, drag.maxScroll);
      adapter.setScrollPos(axis, nextScroll);
      requestSync();
      return;
    }

    if (axis === 'y' && landmarks && landmarks.length > 0 && barRef.current && !isCoarsePointer()) {
      const rect = barRef.current.getBoundingClientRect();
      const zoom = getEffectiveCssZoom();
      const localY = (e.clientY - rect.top) / zoom;
      pointerYRef.current = localY;
      updateDockWidths(localY);
    }
  };

  const handleThumbPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || !adapter || !barRef.current) return;
    e.preventDefault();
    e.stopPropagation();
    animHandleRef.current?.cancel();
    animHandleRef.current = null;

    const travelPx = Math.max(1, usableTrackRef.current - thumbLengthRef.current);
    dragStateRef.current = {
      pointerId: e.pointerId,
      startClient: axis === 'y' ? e.clientY : e.clientX,
      startScroll: adapter.getScrollPos(axis),
      travelPx,
      maxScroll: maxScrollRef.current,
    };
    setDragging(true);
    draggingRef.current = true;
    revealBar(false);
    if (groupSelector && axis === 'y') {
      if (bubbleTimerRef.current !== null) {
        window.clearTimeout(bubbleTimerRef.current);
        bubbleTimerRef.current = null;
      }
      updateGroupBubble(thumbOffsetRef.current, thumbLengthRef.current);
    }
    try {
      barRef.current.setPointerCapture(e.pointerId);
    } catch {
      // Synthetic pointer events in tests may not hold an active pointer capture target.
    }
  };

  const endDrag = useCallback(
    (pointerId?: number) => {
      if (!dragStateRef.current) return;
      const id = pointerId ?? dragStateRef.current.pointerId;
      dragStateRef.current = null;
      setDragging(false);
      draggingRef.current = false;
      if (barRef.current) {
        try {
          if (barRef.current.hasPointerCapture(id)) {
            barRef.current.releasePointerCapture(id);
          }
        } catch {
          // Ignore release failures when element unmounts mid-drag.
        }
      }
      if (groupSelector) {
        setBubble((prev) => ({ ...prev, shown: false }));
      }
      scheduleFadeOut();
    },
    [groupSelector, scheduleFadeOut]
  );

  const handleTrackPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0 || !adapter || !barRef.current) return;
    if ((e.target as HTMLElement).closest('[data-scroll-interactive="true"]')) return;
    e.preventDefault();

    const rect = barRef.current.getBoundingClientRect();
    const zoom = getEffectiveCssZoom();
    const clickLocal =
      axis === 'y' ? (e.clientY - rect.top) / zoom : (e.clientX - rect.left) / zoom;
    const thumbCenter = thumbOffsetRef.current + thumbLengthRef.current / 2;
    const direction = clickLocal < thumbCenter ? -1 : 1;
    const pageStep = adapter.getClientSize(axis) * 0.9;
    const currentPos = adapter.getScrollPos(axis);
    const targetPos = clamp(currentPos + direction * pageStep, 0, maxScrollRef.current);

    animHandleRef.current?.cancel();
    animHandleRef.current = animateScrollTo(
      () => adapter.getScrollPos(axis),
      (val) => {
        adapter.setScrollPos(axis, val);
        requestSync();
      },
      targetPos,
      PAGE_SCROLL_DURATION_MS,
      prefersReducedMotion()
    );
    revealBar(true);
  };

  const handleSelectMatch = (item: ScrollSearchMatch, e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    item.onSelect();
  };

  const handleSelectLandmark = (item: ScrollLandmark, e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    item.onSelect();
  };

  const openMatchCard = (item: ScrollSearchMatch, el: HTMLElement) => {
    if (isCoarsePointer() || !barRef.current) return;
    const markRect = el.getBoundingClientRect();
    const barRect = barRef.current.getBoundingClientRect();
    setHoverCard({
      kind: 'match',
      id: item.id,
      markClientY: markRect.top + markRect.height / 2,
      barRight: barRect.right,
      before: item.before,
      match: item.match,
      after: item.after,
      cutStart: item.cutStart,
      cutEnd: item.cutEnd,
      current: item.current,
      tag: item.tag,
    });
  };

  const openLandmarkCard = (item: ScrollLandmark, el: HTMLElement) => {
    if (isCoarsePointer() || !barRef.current) return;
    const markRect = el.getBoundingClientRect();
    const barRect = barRef.current.getBoundingClientRect();
    setHoverCard({
      kind: 'landmark',
      id: item.id,
      markClientY: markRect.top + markRect.height / 2,
      barRight: barRect.right,
      title: item.title,
      preview: item.preview,
      tag: item.tag,
    });
  };

  const effectiveMode: SystemScrollbarMode = isCoarsePointer() ? 'when-scrolling' : mode;
  const showLandmarks =
    axis === 'y' && Boolean(landmarks && landmarks.length > 0) && (hovered || dragging);
  const showMatches = axis === 'y' && Boolean(searchMatches && searchMatches.length > 0);

  const barNode = (
    <div
      ref={barRef}
      aria-hidden="true"
      data-slot="scroll-bar"
      data-axis={axis}
      data-variant={variant}
      data-mode={effectiveMode}
      data-visible={visible ? 'true' : 'false'}
      data-scrollable={scrollable ? 'true' : 'false'}
      data-hovered={hovered ? 'true' : 'false'}
      data-dragging={dragging ? 'true' : 'false'}
      data-has-x={axis === 'y' && hasOtherAxis ? 'true' : undefined}
      data-has-y={axis === 'x' && hasOtherAxis ? 'true' : undefined}
      data-stuck={stickyHostRef && stuck ? 'true' : undefined}
      style={
        isPage
          ? ({ '--noone-page-scroll-top': `${pageTopOffset}px` } as React.CSSProperties)
          : stickyHostRef
            ? ({
                '--scroll-sticky-ring':
                  stickySurface === 'card' ? 'var(--card)' : 'var(--background)',
              } as React.CSSProperties)
            : undefined
      }
      className={cn(
        'noone-scroll-bar',
        isPage
          ? 'noone-scroll-bar-page noone-scroll-bar-y'
          : axis === 'y'
            ? 'noone-scroll-bar-y'
            : 'noone-scroll-bar-x'
      )}
      onPointerEnter={handlePointerEnter}
      onPointerLeave={handlePointerLeave}
      onPointerMove={handlePointerMoveBar}
      onPointerDown={handleTrackPointerDown}
      onPointerUp={(e) => endDrag(e.pointerId)}
      onPointerCancel={(e) => endDrag(e.pointerId)}
    >
      <div className="noone-scroll-track" />

      {axis === 'y' && landmarks && landmarks.length > 0 && (
        <div className="noone-scroll-landmark-layer" data-shown={showLandmarks ? 'true' : 'false'}>
          {landmarks.map((lm, index) => (
            <div
              key={lm.id}
              ref={(node) => {
                landmarkRefs.current[index] = node;
              }}
              data-scroll-interactive="true"
              data-active={activeLandmarkId === lm.id ? 'true' : undefined}
              className="noone-scroll-landmark"
              style={
                {
                  top: `calc(${END_INSET_PX}px + ${clamp(lm.ratio, 0, 1)} * (100% - ${END_INSET_PX * 2}px))`,
                  width: '8px',
                  '--landmark-index': index,
                } as React.CSSProperties
              }
              onPointerEnter={(e) => openLandmarkCard(lm, e.currentTarget)}
              onPointerLeave={() => setHoverCard((prev) => (prev?.id === lm.id ? null : prev))}
              onClick={(e) => handleSelectLandmark(lm, e)}
            />
          ))}
        </div>
      )}

      {showMatches && searchMatches && (
        <div className="noone-scroll-match-layer">
          {searchMatches.map((m) => (
            <div
              key={m.id}
              data-scroll-interactive="true"
              data-current={m.current ? 'true' : undefined}
              className="noone-scroll-match"
              style={{
                top: `calc(${END_INSET_PX}px + ${clamp(m.ratio, 0, 1)} * (100% - ${END_INSET_PX * 2}px))`,
              }}
              onPointerEnter={(e) => openMatchCard(m, e.currentTarget)}
              onPointerLeave={() => setHoverCard((prev) => (prev?.id === m.id ? null : prev))}
              onClick={(e) => handleSelectMatch(m, e)}
            />
          ))}
        </div>
      )}

      <div
        ref={thumbRef}
        data-scroll-interactive="true"
        data-slot="scroll-thumb"
        className="noone-scroll-thumb"
        onPointerDown={handleThumbPointerDown}
      />

      <ScrollHoverCard card={hoverCard} />

      {groupSelector &&
        bubble.label &&
        typeof document !== 'undefined' &&
        !isForcedColors() &&
        createPortal(
          <div
            aria-hidden="true"
            className="noone-scroll-bubble"
            data-shown={bubble.shown ? 'true' : 'false'}
            data-testid="scroll-group-bubble"
            style={{ top: `${bubble.top}px`, left: `${bubble.left}px` }}
          >
            {bubble.label}
          </div>,
          document.body
        )}
    </div>
  );

  if (stickyHostRef) {
    return (
      <div
        ref={railRef}
        aria-hidden="true"
        className="noone-scroll-sticky-rail"
        style={{ display: scrollable ? undefined : 'none' }}
      >
        {barNode}
      </div>
    );
  }

  return barNode;
};

export interface ScrollBarOverlayProps {
  targetRef?: React.RefObject<HTMLElement | null>;
  targetElement?: HTMLElement | null;
  orientation?: ScrollOrientation;
  variant?: ScrollBarVariant;
  searchMatches?: ScrollSearchMatch[];
  landmarks?: ScrollLandmark[];
  groupSelector?: string;
}

export const ScrollBarOverlay: React.FC<ScrollBarOverlayProps> = ({
  targetRef,
  targetElement,
  orientation = 'vertical',
  variant = 'default',
  searchMatches,
  landmarks,
  groupSelector,
}) => {
  const [resolvedEl, setResolvedEl] = useState<HTMLElement | null>(targetElement ?? null);
  const [yScrollable, setYScrollable] = useState(false);
  const [xScrollable, setXScrollable] = useState(false);

  useLayoutEffect(() => {
    if (targetElement !== undefined) {
      setResolvedEl(targetElement);
      return;
    }
    setResolvedEl(targetRef?.current ?? null);
  }, [targetElement, targetRef]);

  const adapter = useMemo(
    () => (resolvedEl ? createElementAdapter(resolvedEl) : null),
    [resolvedEl]
  );
  const showY = orientation === 'vertical' || orientation === 'both';
  const showX = orientation === 'horizontal' || orientation === 'both';

  return (
    <>
      {showY && (
        <SingleAxisBar
          axis="y"
          adapter={adapter}
          variant={variant}
          hasOtherAxis={showX && xScrollable}
          searchMatches={searchMatches}
          landmarks={landmarks}
          groupSelector={groupSelector}
          onScrollabilityChange={setYScrollable}
        />
      )}
      {showX && (
        <SingleAxisBar
          axis="x"
          adapter={adapter}
          variant={variant}
          hasOtherAxis={showY && yScrollable}
          onScrollabilityChange={setXScrollable}
        />
      )}
    </>
  );
};

export interface StickyHorizontalScrollBarProps {
  targetRef?: React.RefObject<HTMLElement | null>;
  targetElement?: HTMLElement | null;
  hostRef: React.RefObject<HTMLElement | null>;
  surface?: 'background' | 'card';
}

export const StickyHorizontalScrollBar: React.FC<StickyHorizontalScrollBarProps> = ({
  targetRef,
  targetElement,
  hostRef,
  surface = 'background',
}) => {
  const [resolvedEl, setResolvedEl] = useState<HTMLElement | null>(targetElement ?? null);

  useLayoutEffect(() => {
    if (targetElement !== undefined) {
      setResolvedEl(targetElement);
      return;
    }
    setResolvedEl(targetRef?.current ?? null);
  }, [targetElement, targetRef]);

  const adapter = useMemo(
    () => (resolvedEl ? createElementAdapter(resolvedEl) : null),
    [resolvedEl]
  );

  return (
    <SingleAxisBar
      axis="x"
      adapter={adapter}
      variant="default"
      stickyHostRef={hostRef}
      stickySurface={surface}
    />
  );
};

export interface PageScrollBarProps {
  enabled?: boolean;
  topOffset?: number;
  landmarks?: ScrollLandmark[];
  searchMatches?: ScrollSearchMatch[];
  groupSelector?: string;
}

export const PageScrollBar: React.FC<PageScrollBarProps> = ({
  enabled = true,
  topOffset = 48,
  landmarks,
  searchMatches,
  groupSelector,
}) => {
  useEffect(() => {
    if (typeof document === 'undefined') return;
    document.documentElement.classList.toggle('noone-page-scroll-custom', enabled);
    return () => {
      document.documentElement.classList.remove('noone-page-scroll-custom');
    };
  }, [enabled]);

  const adapter = useMemo(
    () => (enabled && typeof document !== 'undefined' ? createDocumentAdapter() : null),
    [enabled]
  );

  if (!enabled) return null;

  return (
    <SingleAxisBar
      axis="y"
      adapter={adapter}
      variant="default"
      isPage
      pageTopOffset={topOffset}
      landmarks={landmarks}
      searchMatches={searchMatches}
      groupSelector={groupSelector}
    />
  );
};

export interface ScrollAreaProps extends Omit<React.HTMLAttributes<HTMLDivElement>, 'children'> {
  children: React.ReactNode;
  orientation?: ScrollOrientation;
  variant?: ScrollBarVariant;
  as?: 'div' | 'pre';
  viewportClassName?: string;
  viewportRef?: React.Ref<HTMLElement>;
  viewportProps?: React.HTMLAttributes<HTMLElement> & Record<string, unknown>;
  scrollPaddingTop?: string;
  padContent?: boolean;
  searchMatches?: ScrollSearchMatch[];
  landmarks?: ScrollLandmark[];
  groupSelector?: string;
}

type ScrollViewportStyle = React.CSSProperties & {
  '--table-scroll-padding-top'?: string;
};

function assignRef<T>(ref: React.Ref<T> | undefined, value: T | null): void {
  if (!ref) return;
  if (typeof ref === 'function') {
    ref(value);
  } else {
    (ref as React.MutableRefObject<T | null>).current = value;
  }
}

export const ScrollArea = forwardRef<HTMLDivElement, ScrollAreaProps>(function ScrollArea(
  {
    children,
    className,
    orientation = 'vertical',
    variant = 'default',
    as = 'div',
    viewportClassName,
    viewportRef,
    viewportProps,
    scrollPaddingTop,
    padContent = true,
    searchMatches,
    landmarks,
    groupSelector,
    ...hostProps
  },
  forwardedHostRef
) {
  const [viewportNode, setViewportNodeState] = useState<HTMLElement | null>(null);

  const setViewportNode = useCallback(
    (node: HTMLElement | null) => {
      setViewportNodeState(node);
      assignRef(viewportRef, node);
    },
    [viewportRef]
  );

  const overflowClass =
    orientation === 'both'
      ? 'overflow-auto'
      : orientation === 'horizontal'
        ? 'overflow-x-auto overflow-y-hidden'
        : 'overflow-x-hidden overflow-y-auto';

  const padClass =
    !padContent || variant === 'compact'
      ? ''
      : variant === 'menu'
        ? 'noone-scroll-menu-viewport'
        : orientation === 'horizontal'
          ? 'noone-scroll-pad-x'
          : orientation === 'both'
            ? 'noone-scroll-pad-y noone-scroll-pad-x'
            : 'noone-scroll-pad-y';

  const sharedViewportClass = cn(
    'noone-scroll-viewport min-h-0 min-w-0 flex-1',
    overflowClass,
    padClass,
    viewportClassName
  );

  const viewportStyle: ScrollViewportStyle | undefined =
    scrollPaddingTop !== undefined
      ? {
          '--table-scroll-padding-top': scrollPaddingTop,
          ...(viewportProps?.style as React.CSSProperties | undefined),
        }
      : (viewportProps?.style as ScrollViewportStyle | undefined);

  return (
    <div
      ref={forwardedHostRef}
      data-slot="scroll-area"
      className={cn('noone-scroll-host relative flex min-h-0 flex-col overflow-hidden', className)}
      {...hostProps}
    >
      {as === 'pre' ? (
        <pre
          ref={setViewportNode as React.Ref<HTMLPreElement>}
          data-slot="scroll-area-viewport"
          {...(viewportProps as React.HTMLAttributes<HTMLPreElement>)}
          style={viewportStyle}
          className={sharedViewportClass}
        >
          {children}
        </pre>
      ) : (
        <div
          ref={setViewportNode as React.Ref<HTMLDivElement>}
          data-slot="scroll-area-viewport"
          {...(viewportProps as React.HTMLAttributes<HTMLDivElement>)}
          style={viewportStyle}
          className={sharedViewportClass}
        >
          {children}
        </div>
      )}

      <ScrollBarOverlay
        targetElement={viewportNode}
        orientation={orientation}
        variant={variant}
        searchMatches={searchMatches}
        landmarks={landmarks}
        groupSelector={groupSelector}
      />
    </div>
  );
});

export function scrollElementIntoViewport(
  viewport: HTMLElement | null,
  target: HTMLElement | null,
  options: { targetFraction?: number; topOffsetPx?: number; durationMs?: number }
): void {
  if (!viewport || !target) return;
  const vRect = viewport.getBoundingClientRect();
  const tRect = target.getBoundingClientRect();
  const zoom = getEffectiveCssZoom();
  const relativeTop = (tRect.top - vRect.top) / zoom + viewport.scrollTop;
  const desiredOffset =
    options.topOffsetPx !== undefined
      ? options.topOffsetPx
      : viewport.clientHeight * (options.targetFraction ?? 0.35);
  const maxScroll = Math.max(0, viewport.scrollHeight - viewport.clientHeight);
  const nextScrollTop = clamp(relativeTop - desiredOffset, 0, maxScroll);
  animateScrollTo(
    () => viewport.scrollTop,
    (v) => {
      viewport.scrollTop = v;
    },
    nextScrollTop,
    options.durationMs ?? MATCH_SCROLL_DURATION_MS,
    prefersReducedMotion()
  );
}

export function scrollDocumentToElement(target: HTMLElement | null, topOffsetPx = 72): void {
  if (!target || typeof document === 'undefined') return;
  const docEl = document.scrollingElement ?? document.documentElement;
  const rect = target.getBoundingClientRect();
  const zoom = getEffectiveCssZoom();
  const absTop = rect.top / zoom + docEl.scrollTop;
  const maxScroll = Math.max(0, docEl.scrollHeight - window.innerHeight);
  const nextTop = clamp(absTop - topOffsetPx, 0, maxScroll);
  animateScrollTo(
    () => docEl.scrollTop,
    (v) => {
      docEl.scrollTop = v;
    },
    nextTop,
    LANDMARK_SCROLL_DURATION_MS,
    prefersReducedMotion()
  );
}

const DEFAULT_MAX_COLLECTED_SEARCH_MATCHES = 120;

export function collectDomSearchMatches(
  viewport: HTMLElement | null,
  selector: string,
  currentIndex: number,
  onSelectIndex: (index: number, el: HTMLElement) => void,
  resolveTag?: (el: HTMLElement) => string | undefined,
  maxMatches = DEFAULT_MAX_COLLECTED_SEARCH_MATCHES
): ScrollSearchMatch[] {
  if (!viewport) return [];
  const marks = viewport.querySelectorAll<HTMLElement>(selector);
  if (marks.length === 0) return [];
  const sampledIndices = sampleSearchMatchIndices(marks.length, maxMatches, currentIndex);
  if (sampledIndices.length === 0) return [];
  const vRect = viewport.getBoundingClientRect();
  const zoom = getEffectiveCssZoom();
  const totalHeight = Math.max(1, viewport.scrollHeight);

  return sampledIndices.map((markIndex) => {
    const markEl = marks[markIndex];
    const mRect = markEl.getBoundingClientRect();
    const absTop = (mRect.top - vRect.top) / zoom + viewport.scrollTop + mRect.height / (2 * zoom);
    const ratio = clamp(absTop / totalHeight, 0, 1);

    const contextBlock =
      markEl.closest('[data-scroll-match-context]') ??
      markEl.parentElement?.parentElement ??
      markEl.parentElement ??
      markEl;
    const blockText = contextBlock.textContent ?? '';
    const matchText = markEl.textContent ?? '';
    let matchStart = 0;
    if (contextBlock !== markEl && matchText) {
      const range = document.createRange();
      try {
        range.setStart(contextBlock, 0);
        range.setEndBefore(markEl);
        matchStart = range.toString().length;
      } catch {
        const fallbackIdx = blockText.toLowerCase().indexOf(matchText.toLowerCase());
        matchStart = fallbackIdx >= 0 ? fallbackIdx : 0;
      }
    }
    const snippet = extractMatchSnippet(blockText, matchStart, matchText.length, 30, 44);

    return {
      id: `match-${markIndex}`,
      ratio,
      before: snippet.before,
      match: snippet.match || matchText,
      after: snippet.after,
      cutStart: snippet.cutStart,
      cutEnd: snippet.cutEnd,
      tag: resolveTag?.(markEl),
      current: markIndex === currentIndex,
      onSelect: () => {
        scrollElementIntoViewport(viewport, markEl, {
          targetFraction: 0.35,
          durationMs: MATCH_SCROLL_DURATION_MS,
        });
        onSelectIndex(markIndex, markEl);
      },
    };
  });
}
