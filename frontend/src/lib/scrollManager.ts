export type SystemScrollbarMode = 'always' | 'when-scrolling';
export type ScrollAxis = 'y' | 'x';

export interface ThumbMetricsInput {
  scrollPos: number;
  scrollSize: number;
  clientSize: number;
  trackSize: number;
  minThumbPx: number;
  maxThumbRatio: number;
  endInsetPx: number;
}

export interface ThumbMetrics {
  canScroll: boolean;
  usableTrack: number;
  targetLength: number;
  maxScroll: number;
  ratio: number;
}

export interface MatchSnippet {
  before: string;
  match: string;
  after: string;
  cutStart: boolean;
  cutEnd: boolean;
}

export function clamp(value: number, min: number, max: number): number {
  if (value < min) return min;
  if (value > max) return max;
  return value;
}

export function getEffectiveCssZoom(): number {
  if (typeof document === 'undefined') return 1;
  const raw = document.documentElement.style.getPropertyValue('--noone-css-zoom');
  const parsed = Number(raw);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : 1;
}

export function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

export function isCoarsePointer(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return (
    window.matchMedia('(pointer: coarse)').matches || window.matchMedia('(hover: none)').matches
  );
}

export function isForcedColors(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false;
  return window.matchMedia('(forced-colors: active)').matches;
}

export function computeThumbMetrics(input: ThumbMetricsInput): ThumbMetrics {
  const { scrollPos, scrollSize, clientSize, trackSize, minThumbPx, maxThumbRatio, endInsetPx } =
    input;
  const canScroll = scrollSize > clientSize + 1 && clientSize > 0 && trackSize > endInsetPx * 2;
  const usableTrack = Math.max(0, trackSize - endInsetPx * 2);
  if (!canScroll) {
    return {
      canScroll: false,
      usableTrack,
      targetLength: 0,
      maxScroll: 0,
      ratio: 0,
    };
  }
  const rawLength = (clientSize / scrollSize) * usableTrack;
  const cappedLength = Math.min(usableTrack * maxThumbRatio, rawLength);
  const targetLength =
    usableTrack <= minThumbPx
      ? usableTrack
      : Math.max(minThumbPx, Math.min(usableTrack, cappedLength));
  const maxScroll = Math.max(1, scrollSize - clientSize);
  const ratio = clamp(scrollPos / maxScroll, 0, 1);
  return {
    canScroll: true,
    usableTrack,
    targetLength,
    maxScroll,
    ratio,
  };
}

export function computeThumbOffset(
  ratio: number,
  usableTrack: number,
  thumbLength: number,
  endInsetPx: number
): number {
  const travel = Math.max(0, usableTrack - thumbLength);
  return endInsetPx + clamp(ratio, 0, 1) * travel;
}

export function stepThumbLength(
  current: number,
  target: number,
  dtSec: number,
  reducedMotion: boolean
): { value: number; settled: boolean } {
  if (reducedMotion || current <= 0 || Math.abs(target - current) < 0.25) {
    return { value: target, settled: true };
  }
  const safeDt = clamp(dtSec, 0, 0.05);
  const next = current + (target - current) * (1 - Math.exp(-14 * safeDt));
  if (Math.abs(target - next) < 0.25) {
    return { value: target, settled: true };
  }
  return { value: next, settled: false };
}

export function computeDockTickWidth(pointerY: number | null, tickY: number): number {
  if (pointerY === null) return 8;
  const k = Math.max(0, 1 - Math.abs(pointerY - tickY) / 100);
  return 6 + 20 * Math.pow(k, 1.6);
}

export function computeHoverCardTop(
  markY: number,
  cardHeight: number,
  viewportHeight: number,
  margin = 12
): number {
  const maxTop = Math.max(margin, viewportHeight - cardHeight - margin);
  return clamp(markY - cardHeight / 2, margin, maxTop);
}

export function easeOutCubic(t: number): number {
  const clamped = clamp(t, 0, 1);
  return 1 - Math.pow(1 - clamped, 3);
}

export function easeInOutCubic(t: number): number {
  const clamped = clamp(t, 0, 1);
  return clamped < 0.5 ? 4 * clamped * clamped * clamped : 1 - Math.pow(-2 * clamped + 2, 3) / 2;
}

function isWordChar(ch: string): boolean {
  return /[A-Za-z0-9_$]/.test(ch);
}

export function sampleSearchMatchIndices(
  totalCount: number,
  maxMatches: number,
  currentIndex: number
): number[] {
  if (totalCount <= 0 || maxMatches <= 0) return [];
  if (totalCount <= maxMatches) {
    return Array.from({ length: totalCount }, (_, i) => i);
  }
  const indices: number[] = [];
  for (let k = 0; k < maxMatches; k += 1) {
    indices.push(Math.floor((k * totalCount) / maxMatches));
  }
  if (currentIndex >= 0 && currentIndex < totalCount && !indices.includes(currentIndex)) {
    const slot = Math.min(maxMatches - 1, Math.floor((currentIndex * maxMatches) / totalCount));
    indices[slot] = currentIndex;
  }
  return indices;
}

export function extractMatchSnippet(
  rawText: string,
  matchStart: number,
  matchLength: number,
  beforeChars = 30,
  afterChars = 44
): MatchSnippet {
  if (!rawText || matchLength <= 0) {
    return { before: '', match: '', after: '', cutStart: false, cutEnd: false };
  }
  const safeStart = clamp(matchStart, 0, rawText.length);
  const safeEnd = clamp(safeStart + matchLength, safeStart, rawText.length);

  let sliceStart = Math.max(0, safeStart - beforeChars);
  let cutStart = sliceStart > 0;
  if (cutStart) {
    let boundary = sliceStart;
    while (boundary < safeStart && isWordChar(rawText[boundary] ?? '')) {
      boundary += 1;
    }
    while (boundary < safeStart && /\s/.test(rawText[boundary] ?? '')) {
      boundary += 1;
    }
    if (boundary < safeStart) {
      sliceStart = boundary;
    }
    cutStart = sliceStart > 0;
  }

  let sliceEnd = Math.min(rawText.length, safeEnd + afterChars);
  let cutEnd = sliceEnd < rawText.length;
  if (cutEnd) {
    let boundary = sliceEnd;
    while (boundary > safeEnd && isWordChar(rawText[boundary - 1] ?? '')) {
      boundary -= 1;
    }
    while (boundary > safeEnd && /\s/.test(rawText[boundary - 1] ?? '')) {
      boundary -= 1;
    }
    if (boundary > safeEnd) {
      sliceEnd = boundary;
    }
    cutEnd = sliceEnd < rawText.length;
  }

  const normalize = (s: string) => s.replace(/\s+/g, ' ');
  return {
    before: normalize(rawText.slice(sliceStart, safeStart)).trimStart(),
    match: normalize(rawText.slice(safeStart, safeEnd)),
    after: normalize(rawText.slice(safeEnd, sliceEnd)).trimEnd(),
    cutStart,
    cutEnd,
  };
}

export function extractSentencePreview(rawText: string, minChars = 40, maxChars = 160): string {
  const cleaned = rawText.replace(/\s+/g, ' ').trim();
  if (!cleaned) return '';
  if (cleaned.length <= minChars) return cleaned;

  const sentenceEnd = /[.!?。！？;；](?:\s|$)/g;
  let match: RegExpExecArray | null = sentenceEnd.exec(cleaned);
  let candidate = '';
  while (match !== null) {
    const endIdx = match.index + 1;
    if (endIdx >= minChars && endIdx <= maxChars) {
      candidate = cleaned.slice(0, endIdx).trim();
      break;
    }
    if (endIdx > maxChars) {
      break;
    }
    candidate = cleaned.slice(0, endIdx).trim();
    match = sentenceEnd.exec(cleaned);
  }
  if (candidate.length >= minChars) return candidate;
  if (cleaned.length <= maxChars) return cleaned;

  let cut = maxChars;
  while (cut > minChars && isWordChar(cleaned[cut - 1] ?? '')) {
    cut -= 1;
  }
  return `${cleaned.slice(0, cut).trimEnd()}…`;
}

export function measureSystemScrollbarMode(): SystemScrollbarMode {
  if (typeof document === 'undefined' || !document.body) {
    return 'when-scrolling';
  }
  const probe = document.createElement('div');
  probe.setAttribute('aria-hidden', 'true');
  probe.style.position = 'fixed';
  probe.style.top = '-9999px';
  probe.style.left = '-9999px';
  probe.style.width = '100px';
  probe.style.height = '100px';
  probe.style.overflow = 'scroll';
  probe.style.visibility = 'hidden';
  probe.style.pointerEvents = 'none';
  document.body.appendChild(probe);
  const classicWidth = probe.offsetWidth - probe.clientWidth;
  probe.remove();
  return classicWidth > 0 ? 'always' : 'when-scrolling';
}

type ModeListener = (mode: SystemScrollbarMode) => void;

let cachedMode: SystemScrollbarMode | null = null;
const modeListeners = new Set<ModeListener>();
let modeWatcherAttached = false;

function refreshSystemScrollbarMode(): void {
  const next = measureSystemScrollbarMode();
  if (next === cachedMode) return;
  cachedMode = next;
  for (const listener of modeListeners) {
    listener(next);
  }
}

function ensureModeWatcher(): void {
  if (modeWatcherAttached || typeof window === 'undefined') return;
  modeWatcherAttached = true;
  window.addEventListener('resize', refreshSystemScrollbarMode, { passive: true });
  window.addEventListener('focus', refreshSystemScrollbarMode, { passive: true });
}

export function getSystemScrollbarMode(): SystemScrollbarMode {
  if (cachedMode === null) {
    cachedMode = measureSystemScrollbarMode();
  }
  ensureModeWatcher();
  return cachedMode;
}

export function subscribeSystemScrollbarMode(listener: ModeListener): () => void {
  getSystemScrollbarMode();
  modeListeners.add(listener);
  return () => {
    modeListeners.delete(listener);
  };
}

export type FrameTask = (nowMs: number, dtSec: number) => boolean;

class ScrollLoopScheduler {
  private readonly active = new Set<FrameTask>();
  private rafId: number | null = null;
  private lastNow = 0;

  request(task: FrameTask): void {
    this.active.add(task);
    if (this.rafId !== null || typeof requestAnimationFrame !== 'function') return;
    this.lastNow = performance.now();
    this.rafId = requestAnimationFrame(this.tick);
  }

  cancel(task: FrameTask): void {
    this.active.delete(task);
    if (this.active.size === 0 && this.rafId !== null) {
      cancelAnimationFrame(this.rafId);
      this.rafId = null;
    }
  }

  private readonly tick = (nowMs: number): void => {
    this.rafId = null;
    const dtSec = this.lastNow > 0 ? clamp((nowMs - this.lastNow) / 1000, 0, 0.05) : 1 / 60;
    this.lastNow = nowMs;

    const tasks = Array.from(this.active);
    for (const task of tasks) {
      if (!this.active.has(task)) continue;
      const keepGoing = task(nowMs, dtSec);
      if (!keepGoing) {
        this.active.delete(task);
      }
    }

    if (this.active.size > 0) {
      this.rafId = requestAnimationFrame(this.tick);
    }
  };
}

export const scrollScheduler = new ScrollLoopScheduler();

export interface ScrollAnimationHandle {
  cancel: () => void;
}

export function animateScrollTo(
  getPos: () => number,
  setPos: (next: number) => void,
  targetPos: number,
  durationMs: number,
  reducedMotion: boolean,
  onComplete?: () => void
): ScrollAnimationHandle {
  const startPos = getPos();
  if (reducedMotion || durationMs <= 0 || Math.abs(targetPos - startPos) < 0.5) {
    setPos(targetPos);
    onComplete?.();
    return { cancel: () => {} };
  }

  const startTime = performance.now();
  let cancelled = false;

  const task: FrameTask = (nowMs) => {
    if (cancelled) return false;
    const progress = clamp((nowMs - startTime) / durationMs, 0, 1);
    const eased = easeInOutCubic(progress);
    setPos(startPos + (targetPos - startPos) * eased);
    if (progress >= 1) {
      onComplete?.();
      return false;
    }
    return true;
  };

  scrollScheduler.request(task);
  return {
    cancel: () => {
      cancelled = true;
      scrollScheduler.cancel(task);
    },
  };
}
