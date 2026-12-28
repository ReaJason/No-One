import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Cancel01Icon,
  InformationCircleIcon,
  Tick02Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { useI18n } from '@/lib/i18n';

export type ToastTone = 'info' | 'success' | 'error';
export type ToastKind = 'status' | 'action' | 'progress';

export interface ToastAction {
  label: string;
  onClick: () => void | ResolveToastOptions | Promise<void | ResolveToastOptions>;
  testId?: string;
}

export interface ToastRecord {
  id: string;
  kind: ToastKind;
  tone: ToastTone;
  message: string;
  durationMs: number;
  action?: ToastAction;
  showCountdown?: boolean;
  restoredMessage?: string;
  sheenNonce: number;
  version: number;
  createdAt: number;
}

export interface UndoToastOptions {
  message: string;
  undoLabel: string;
  restoredMessage: string;
  onUndo: () => void | ResolveToastOptions | Promise<void | ResolveToastOptions>;
  durationMs?: number;
  testId?: string;
}

export interface ResolveToastOptions {
  message: string;
  tone?: ToastTone;
  action?: ToastAction;
  durationMs?: number;
  sheen?: boolean;
}

interface ToastStoreState {
  current: ToastRecord | null;
  leaving: ToastRecord | null;
  previousContent: {
    key: number;
    message: string;
    kind: ToastKind;
    tone: ToastTone;
    actionLabel?: string;
  } | null;
  politeAnnouncement: string;
  politeAnnounceSeq: number;
  assertiveAnnouncement: string;
  assertiveAnnounceSeq: number;
}

type Listener = () => void;

let seq = 0;
const listeners = new Set<Listener>();
let leaveTimer: number | null = null;
let morphClearTimer: number | null = null;

let storeState: ToastStoreState = {
  current: null,
  leaving: null,
  previousContent: null,
  politeAnnouncement: '',
  politeAnnounceSeq: 0,
  assertiveAnnouncement: '',
  assertiveAnnounceSeq: 0,
};

function emit() {
  for (const listener of listeners) {
    listener();
  }
}

export function computeStatusDurationMs(message: string): number {
  const len = message.trim().length;
  return Math.min(5000, Math.max(3000, 2600 + len * 35));
}

function resolveDefaultDuration(
  kind: ToastKind,
  tone: ToastTone,
  message: string,
  durationMs?: number
): number {
  if (durationMs !== undefined) return durationMs;
  if (kind === 'progress') return Number.POSITIVE_INFINITY;
  if (kind === 'action') return 5500;
  if (tone === 'error') return 4500;
  return computeStatusDurationMs(message);
}

function setCurrentToast(record: ToastRecord, announce = true) {
  if (leaveTimer !== null) {
    window.clearTimeout(leaveTimer);
    leaveTimer = null;
  }
  if (morphClearTimer !== null) {
    window.clearTimeout(morphClearTimer);
    morphClearTimer = null;
  }
  const isError = record.tone === 'error';
  storeState = {
    current: record,
    leaving: null,
    previousContent: null,
    politeAnnouncement: announce && !isError ? record.message : storeState.politeAnnouncement,
    politeAnnounceSeq:
      announce && !isError ? storeState.politeAnnounceSeq + 1 : storeState.politeAnnounceSeq,
    assertiveAnnouncement: announce && isError ? record.message : storeState.assertiveAnnouncement,
    assertiveAnnounceSeq:
      announce && isError ? storeState.assertiveAnnounceSeq + 1 : storeState.assertiveAnnounceSeq,
  };
  emit();
}

export function pushToast(
  message: string,
  tone: ToastTone = 'info',
  durationMs?: number,
  action?: ToastAction
): string {
  const id = `toast-${++seq}`;
  const kind: ToastKind = action ? 'action' : 'status';
  const resolvedDuration = resolveDefaultDuration(kind, tone, message, durationMs);
  const record: ToastRecord = {
    id,
    kind,
    tone,
    message,
    durationMs: resolvedDuration,
    action,
    sheenNonce: kind === 'status' ? seq : 0,
    version: 1,
    createdAt: Date.now(),
  };
  setCurrentToast(record, true);
  return id;
}

export function pushUndoToast(options: UndoToastOptions): string {
  const id = `toast-${++seq}`;
  const durationMs = Math.max(5000, options.durationMs ?? 6000);
  const record: ToastRecord = {
    id,
    kind: 'action',
    tone: 'info',
    message: options.message,
    durationMs,
    showCountdown: true,
    restoredMessage: options.restoredMessage,
    action: {
      label: options.undoLabel,
      testId: options.testId,
      onClick: options.onUndo,
    },
    sheenNonce: 0,
    version: 1,
    createdAt: Date.now(),
  };
  setCurrentToast(record, true);
  return id;
}

export function pushProgressToast(message: string): string {
  const id = `toast-${++seq}`;
  const record: ToastRecord = {
    id,
    kind: 'progress',
    tone: 'info',
    message,
    durationMs: Number.POSITIVE_INFINITY,
    sheenNonce: 0,
    version: 1,
    createdAt: Date.now(),
  };
  setCurrentToast(record, true);
  return id;
}

export function resolveToast(id: string, options: ResolveToastOptions): void {
  const curr = storeState.current;
  const tone = options.tone ?? 'success';
  const kind: ToastKind = options.action ? 'action' : 'status';
  const durationMs =
    options.durationMs !== undefined ? options.durationMs : options.action ? 5000 : 3000;
  const shouldSheen = options.sheen ?? tone !== 'error';

  if (!curr || curr.id !== id) {
    const next: ToastRecord = {
      id: id || `toast-${++seq}`,
      kind,
      tone,
      message: options.message,
      durationMs,
      action: options.action,
      sheenNonce: shouldSheen ? ++seq : 0,
      version: 1,
      createdAt: Date.now(),
    };
    setCurrentToast(next, true);
    return;
  }

  if (morphClearTimer !== null) {
    window.clearTimeout(morphClearTimer);
    morphClearTimer = null;
  }

  const prevSnapshot = {
    key: curr.version,
    message: curr.message,
    kind: curr.kind,
    tone: curr.tone,
    actionLabel: curr.action?.label,
  };
  const nextRecord: ToastRecord = {
    ...curr,
    kind,
    tone,
    message: options.message,
    durationMs,
    action: options.action,
    showCountdown: false,
    restoredMessage: undefined,
    sheenNonce: shouldSheen ? ++seq : 0,
    version: curr.version + 1,
    createdAt: Date.now(),
  };
  const isError = tone === 'error';
  storeState = {
    ...storeState,
    current: nextRecord,
    previousContent: prevSnapshot,
    politeAnnouncement: isError ? storeState.politeAnnouncement : options.message,
    politeAnnounceSeq: isError ? storeState.politeAnnounceSeq : storeState.politeAnnounceSeq + 1,
    assertiveAnnouncement: isError ? options.message : storeState.assertiveAnnouncement,
    assertiveAnnounceSeq: isError
      ? storeState.assertiveAnnounceSeq + 1
      : storeState.assertiveAnnounceSeq,
  };
  emit();

  if (typeof window !== 'undefined') {
    morphClearTimer = window.setTimeout(() => {
      morphClearTimer = null;
      if (storeState.previousContent?.key === prevSnapshot.key) {
        storeState = { ...storeState, previousContent: null };
        emit();
      }
    }, 420);
  }
}

export function dismissToast(id?: string | number): void {
  const curr = storeState.current;
  if (!curr) return;
  if (id !== undefined && String(id) !== curr.id) return;
  if (leaveTimer !== null) {
    window.clearTimeout(leaveTimer);
    leaveTimer = null;
  }
  storeState = {
    ...storeState,
    current: null,
    leaving: curr,
    previousContent: null,
  };
  emit();

  if (typeof window !== 'undefined') {
    leaveTimer = window.setTimeout(() => {
      leaveTimer = null;
      if (storeState.leaving?.id === curr.id) {
        storeState = { ...storeState, leaving: null };
        emit();
      }
    }, 240);
  }
}

function useToastStore(): ToastStoreState {
  const [, setTick] = useState(0);
  useEffect(() => {
    const onChange = () => setTick((v) => v + 1);
    listeners.add(onChange);
    return () => {
      listeners.delete(onChange);
    };
  }, []);
  return storeState;
}

export function findTopOpenDialogPortal(): HTMLElement | null {
  if (typeof document === 'undefined') return null;
  const dialogs = document.querySelectorAll<HTMLElement>(
    '[data-slot="dialog-portal"], [data-slot="alert-dialog-portal"]'
  );
  for (let i = dialogs.length - 1; i >= 0; i--) {
    const portal = dialogs[i];
    if (portal.querySelector('[data-slot="dialog-content"], [data-slot="alert-dialog-content"]')) {
      return portal;
    }
  }
  return null;
}

const ProgressRingIcon: React.FC = () => (
  <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/12 text-primary">
    <svg viewBox="0 0 20 20" className="size-4 animate-spin" aria-hidden="true">
      <circle
        cx="10"
        cy="10"
        r="7"
        fill="none"
        stroke="currentColor"
        strokeOpacity="0.22"
        strokeWidth="2.2"
      />
      <circle
        cx="10"
        cy="10"
        r="7"
        fill="none"
        stroke="currentColor"
        strokeWidth="2.2"
        strokeLinecap="round"
        strokeDasharray="24 44"
      />
    </svg>
  </span>
);

const CountdownRingIcon: React.FC<{ remainingMs: number; totalMs: number }> = ({
  remainingMs,
  totalMs,
}) => {
  const radius = 8.5;
  const circumference = 2 * Math.PI * radius;
  const ratio = totalMs > 0 ? Math.max(0, Math.min(1, remainingMs / totalMs)) : 0;
  const dashOffset = circumference * (1 - ratio);
  const seconds = Math.max(1, Math.ceil(remainingMs / 1000));

  return (
    <span className="relative inline-flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/10 text-primary">
      <svg viewBox="0 0 22 22" className="size-5 -rotate-90" aria-hidden="true">
        <circle
          cx="11"
          cy="11"
          r={radius}
          fill="none"
          stroke="currentColor"
          strokeOpacity="0.2"
          strokeWidth="1.8"
        />
        <circle
          cx="11"
          cy="11"
          r={radius}
          fill="none"
          stroke="currentColor"
          strokeWidth="1.8"
          strokeLinecap="round"
          strokeDasharray={circumference}
          strokeDashoffset={dashOffset}
        />
      </svg>
      <span className="absolute font-mono text-3xs font-semibold tabular-nums leading-none">
        {seconds}
      </span>
    </span>
  );
};

const ToastGlyph: React.FC<{
  kind: ToastKind;
  tone: ToastTone;
  showCountdown?: boolean;
  remainingMs: number;
  totalMs: number;
}> = ({ kind, tone, showCountdown, remainingMs, totalMs }) => {
  if (kind === 'progress') {
    return <ProgressRingIcon />;
  }
  if (showCountdown && Number.isFinite(totalMs)) {
    return <CountdownRingIcon remainingMs={remainingMs} totalMs={totalMs} />;
  }
  if (tone === 'error') {
    return (
      <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-md bg-destructive/12 text-destructive">
        <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2.2} className="size-4" />
      </span>
    );
  }
  if (tone === 'info') {
    return (
      <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/12 text-primary">
        <HugeiconsIcon icon={InformationCircleIcon} strokeWidth={2.2} className="size-4" />
      </span>
    );
  }
  return (
    <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-md bg-primary/12 text-primary">
      <HugeiconsIcon icon={Tick02Icon} strokeWidth={2.5} className="size-4" />
    </span>
  );
};

export const Toaster: React.FC = () => {
  const { t } = useI18n();
  const state = useToastStore();
  const active = state.current || state.leaving;
  const isLeaving = !state.current && Boolean(state.leaving);

  const hostRef = useRef<HTMLDivElement | null>(null);
  const pillRef = useRef<HTMLDivElement | null>(null);
  const measureRef = useRef<HTMLDivElement | null>(null);

  const [paused, setPaused] = useState(false);
  const [remainingMs, setRemainingMs] = useState(0);
  const [actionBusy, setActionBusy] = useState(false);
  const [pillWidth, setPillWidth] = useState<number | undefined>(undefined);
  const [dragOffset, setDragOffset] = useState({ x: 0, y: 0 });
  const dragStartRef = useRef<{ x: number; y: number; pointerId: number } | null>(null);
  const [modalPortal, setModalPortal] = useState<HTMLElement | null>(null);

  const currentId = state.current?.id;
  const currentKind = state.current?.kind;
  const currentVersion = state.current?.version;
  const currentDurationMs = state.current?.durationMs;

  // Detect open modal dialog when an action toast needs to stay interactive above inert backdrop.
  useEffect(() => {
    if (!currentId || currentKind !== 'action') {
      setModalPortal(null);
      return;
    }
    const syncPortal = () => {
      setModalPortal(findTopOpenDialogPortal());
    };
    syncPortal();
    const obs = new MutationObserver(syncPortal);
    obs.observe(document.body, { childList: true, subtree: true });
    return () => obs.disconnect();
  }, [currentId, currentKind, currentVersion]);

  // Keep host in browser top layer via popover="manual" when mounted outside modal dialogs.
  useEffect(() => {
    const el = hostRef.current;
    if (!el || modalPortal) return;
    const canPopover = typeof el.showPopover === 'function';
    if (!canPopover) return;
    if (active) {
      try {
        if (!el.matches(':popover-open')) {
          el.showPopover?.();
        }
      } catch {
        // Fallback position: fixed still renders cleanly
      }
    } else {
      try {
        if (el.matches(':popover-open')) {
          el.hidePopover?.();
        }
      } catch {
        // ignore
      }
    }
  }, [active, modalPortal]);

  // Reset countdown timer whenever active toast or its version changes.
  useEffect(() => {
    setActionBusy(false);
    setDragOffset({ x: 0, y: 0 });
    if (!currentId || currentDurationMs === undefined) {
      setRemainingMs(0);
      return;
    }
    setRemainingMs(currentDurationMs);
  }, [currentId, currentVersion, currentDurationMs]);

  // Countdown tick with pause on hover or focus inside toast.
  useEffect(() => {
    if (
      !currentId ||
      currentDurationMs === undefined ||
      !Number.isFinite(currentDurationMs) ||
      currentDurationMs <= 0
    ) {
      return;
    }
    if (paused || actionBusy) return;

    let last = performance.now();
    let rafId = 0;
    const tick = (now: number) => {
      const delta = now - last;
      last = now;
      setRemainingMs((prev) => {
        const next = Math.max(0, prev - delta);
        if (next <= 0) {
          dismissToast(currentId);
          return 0;
        }
        return next;
      });
      rafId = window.requestAnimationFrame(tick);
    };
    rafId = window.requestAnimationFrame(tick);
    return () => window.cancelAnimationFrame(rafId);
  }, [currentId, currentVersion, currentDurationMs, paused, actionBusy]);

  const activeId = active?.id;
  const activeVersion = active?.version;
  const activeMessage = active?.message;
  const activeActionLabel = active?.action?.label;
  const activeKind = active?.kind;

  // Measure content width for smooth 380ms width morphing on in-place transitions.
  useLayoutEffect(() => {
    if (!activeId || !measureRef.current) {
      setPillWidth(undefined);
      return;
    }
    const maxW = typeof window !== 'undefined' ? Math.max(240, window.innerWidth - 32) : 560;
    const measured = Math.min(maxW, Math.ceil(measureRef.current.scrollWidth));
    if (measured > 0) {
      setPillWidth(measured);
    }
  }, [activeId, activeVersion, activeMessage, activeActionLabel, activeKind]);

  async function handleActionClick(record: ToastRecord) {
    if (!record.action || actionBusy) return;
    setActionBusy(true);
    try {
      const outcome = await record.action.onClick();
      if (outcome && typeof outcome === 'object' && 'message' in outcome) {
        resolveToast(record.id, outcome);
      } else if (record.restoredMessage) {
        resolveToast(record.id, {
          message: record.restoredMessage,
          tone: 'success',
          durationMs: 1500,
          sheen: true,
        });
      } else {
        dismissToast(record.id);
      }
    } catch (err) {
      resolveToast(record.id, {
        message: err instanceof Error && err.message ? err.message : t('toast.action_failed'),
        tone: 'error',
        durationMs: 4500,
      });
    } finally {
      setActionBusy(false);
    }
  }

  function handlePointerDown(e: React.PointerEvent<HTMLDivElement>) {
    if (e.pointerType !== 'touch') return;
    dragStartRef.current = { x: e.clientX, y: e.clientY, pointerId: e.pointerId };
  }

  function handlePointerMove(e: React.PointerEvent<HTMLDivElement>) {
    const start = dragStartRef.current;
    if (!start || start.pointerId !== e.pointerId) return;
    const dx = e.clientX - start.x;
    const dy = Math.max(-12, e.clientY - start.y);
    setDragOffset({ x: dx, y: dy });
  }

  function handlePointerUp(e: React.PointerEvent<HTMLDivElement>) {
    const start = dragStartRef.current;
    if (!start || start.pointerId !== e.pointerId) return;
    dragStartRef.current = null;
    const dx = e.clientX - start.x;
    const dy = e.clientY - start.y;
    if (Math.abs(dx) > 56 || dy > 32) {
      dismissToast(state.current?.id);
    } else {
      setDragOffset({ x: 0, y: 0 });
    }
  }

  if (typeof document === 'undefined') return null;

  const hasControls = Boolean(active && (active.action || !Number.isFinite(active.durationMs)));
  const showClose = Boolean(active && active.kind === 'action');
  const isMorphing = Boolean(state.previousContent && state.current);

  const toastElement = active ? (
    <div
      ref={pillRef}
      key={active.id}
      role={isLeaving ? undefined : active.tone === 'error' ? 'alert' : 'status'}
      aria-live={isLeaving ? undefined : active.tone === 'error' ? 'assertive' : 'polite'}
      aria-atomic={isLeaving ? undefined : 'true'}
      aria-hidden={isLeaving || undefined}
      data-sonner-toast=""
      data-toast-kind={active.kind}
      data-toast-tone={active.tone}
      tabIndex={-1}
      style={{
        width: pillWidth ? `${pillWidth}px` : undefined,
        transform:
          dragOffset.x !== 0 || dragOffset.y !== 0
            ? `translate3d(${dragOffset.x}px, ${dragOffset.y}px, 0)`
            : undefined,
      }}
      onPointerEnter={() => setPaused(true)}
      onPointerLeave={() => setPaused(false)}
      onFocusCapture={() => setPaused(true)}
      onBlurCapture={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
          setPaused(false);
        }
      }}
      onKeyDown={(e) => {
        if (e.key === 'Escape') {
          e.stopPropagation();
          dismissToast(active.id);
        }
      }}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onPointerCancel={() => {
        dragStartRef.current = null;
        setDragOffset({ x: 0, y: 0 });
      }}
      className={cn(
        'noone-toast-pill pointer-events-auto relative flex h-10 max-w-[min(calc(100vw-32px),560px)] items-center font-sans select-none outline-none',
        isLeaving ? 'noone-toast-leave' : 'noone-toast-enter'
      )}
    >
      {active.sheenNonce > 0 && !isLeaving && (
        <span
          key={`sheen-${active.sheenNonce}`}
          aria-hidden="true"
          className="noone-toast-sheen-band"
        />
      )}

      <div
        ref={measureRef}
        className={cn(
          'relative flex h-10 w-max max-w-[min(calc(100vw-32px),560px)] items-center gap-2 pl-2',
          hasControls || showClose ? 'pr-2' : 'pr-4'
        )}
      >
        <div className="relative size-6 shrink-0">
          {isMorphing && state.previousContent && (
            <div
              key={`prev-icon-${state.previousContent.key}`}
              className="noone-toast-icon-out pointer-events-none absolute inset-0 flex items-center justify-center"
            >
              <ToastGlyph
                kind={state.previousContent.kind}
                tone={state.previousContent.tone}
                remainingMs={0}
                totalMs={1}
              />
            </div>
          )}
          <div
            key={`curr-icon-${active.version}`}
            className={cn(
              'flex size-6 items-center justify-center',
              isMorphing && 'noone-toast-icon-in'
            )}
          >
            <ToastGlyph
              kind={active.kind}
              tone={active.tone}
              showCountdown={active.showCountdown}
              remainingMs={remainingMs}
              totalMs={active.durationMs}
            />
          </div>
        </div>

        <div className="relative flex min-w-0 items-center">
          {isMorphing && state.previousContent && (
            <div
              key={`prev-line-${state.previousContent.key}`}
              className="noone-toast-line-out pointer-events-none absolute inset-0 flex items-center gap-1 whitespace-nowrap"
              aria-hidden="true"
            >
              <span className="truncate text-sm leading-5 font-medium text-popover-foreground">
                {state.previousContent.message}
              </span>
            </div>
          )}

          <div
            key={`curr-line-${active.version}`}
            className={cn('flex min-w-0 items-center gap-1', isMorphing && 'noone-toast-line-in')}
          >
            <span
              className="truncate text-sm leading-5 font-medium text-popover-foreground"
              title={active.message}
            >
              {active.message}
            </span>

            {(active.action || showClose) && (
              <div className="ml-1 flex shrink-0 items-center gap-1">
                {active.action && (
                  <button
                    type="button"
                    disabled={actionBusy}
                    data-testid={active.action.testId}
                    onClick={(e) => {
                      e.stopPropagation();
                      void handleActionClick(active);
                    }}
                    className="inline-flex h-7 shrink-0 cursor-pointer items-center justify-center rounded-md px-3 text-xs font-medium text-primary transition-colors hover:bg-primary/10 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring disabled:opacity-50"
                  >
                    {active.action.label}
                  </button>
                )}

                {showClose && (
                  <button
                    type="button"
                    aria-label={t('toast.close_aria')}
                    onClick={(e) => {
                      e.stopPropagation();
                      dismissToast(active.id);
                    }}
                    className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-4" />
                  </button>
                )}
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  ) : null;

  const liveRegion = (
    <div
      role="status"
      aria-live="polite"
      aria-atomic="true"
      className="sr-only"
      data-announce-seq={state.politeAnnounceSeq}
      data-alert-announce-seq={state.assertiveAnnounceSeq}
    />
  );

  if (modalPortal) {
    return (
      <>
        {createPortal(liveRegion, document.body)}
        {createPortal(
          <div
            data-testid="toast-container"
            className="noone-toast-host-modal"
            onPointerDown={(e) => e.stopPropagation()}
            onMouseDown={(e) => e.stopPropagation()}
          >
            {toastElement}
          </div>,
          modalPortal
        )}
      </>
    );
  }

  return createPortal(
    <>
      {liveRegion}
      <div
        ref={hostRef}
        popover="manual"
        data-testid="toast-container"
        className="noone-top-layer-host noone-toast-host"
        onPointerDown={(e) => e.stopPropagation()}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {toastElement}
      </div>
    </>,
    document.body
  );
};
