import React, { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { HugeiconsIcon } from '@hugeicons/react';
import { Alert02Icon, Cancel01Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Badge } from '@/components/ui/badge';
import { useI18n } from '@/lib/i18n';
import {
  OPSEC_OPERATION_LABEL_KEYS,
  OPSEC_OPERATION_WARNING_KEYS,
  OPSEC_WARNING_EVENT,
  type OpsecWarningDetail,
} from '@/lib/opsec';

const AUTO_DISMISS_MS = 4500;
const LEAVE_DURATION_MS = 180;

interface ActiveOpsecWarning {
  id: number;
  operation: string;
  count: number;
  version: number;
}

function findTopOpenDialogPortal(): HTMLElement | null {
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

/** Global explicit NO OPSEC alert capsule rendered top-center in the browser
 * top layer so it stays separated from bottom-right toasts and top-right notifications. */
export function OpsecAlertHost(): React.JSX.Element | null {
  const { t } = useI18n();
  const [active, setActive] = useState<ActiveOpsecWarning | null>(null);
  const [leaving, setLeaving] = useState<ActiveOpsecWarning | null>(null);
  const [paused, setPaused] = useState(false);
  const [modalPortal, setModalPortal] = useState<HTMLElement | null>(null);

  const hostRef = useRef<HTMLDivElement | null>(null);
  const seqRef = useRef(0);
  const leaveTimerRef = useRef<number | null>(null);
  const remainingRef = useRef(AUTO_DISMISS_MS);

  const dismiss = useCallback(() => {
    setPaused(false);
    setActive((curr) => {
      if (!curr) return null;
      setLeaving(curr);
      if (leaveTimerRef.current !== null) {
        window.clearTimeout(leaveTimerRef.current);
      }
      leaveTimerRef.current = window.setTimeout(() => {
        leaveTimerRef.current = null;
        setLeaving((prev) => (prev?.id === curr.id ? null : prev));
      }, LEAVE_DURATION_MS);
      return null;
    });
  }, []);

  useEffect(() => {
    return () => {
      if (leaveTimerRef.current !== null) {
        window.clearTimeout(leaveTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    const onWarning = (event: Event) => {
      const detail = (event as CustomEvent<OpsecWarningDetail>).detail;
      if (!detail?.operation) return;
      if (leaveTimerRef.current !== null) {
        window.clearTimeout(leaveTimerRef.current);
        leaveTimerRef.current = null;
      }
      setLeaving(null);
      setPaused(false);
      remainingRef.current = AUTO_DISMISS_MS;
      setActive((prev) => {
        if (prev && prev.operation === detail.operation) {
          return {
            ...prev,
            count: prev.count + 1,
            version: prev.version + 1,
          };
        }
        return {
          id: ++seqRef.current,
          operation: detail.operation,
          count: 1,
          version: 1,
        };
      });
    };
    window.addEventListener(OPSEC_WARNING_EVENT, onWarning);
    return () => window.removeEventListener(OPSEC_WARNING_EVENT, onWarning);
  }, []);

  const currentItem = active || leaving;
  const activeId = active?.id;
  const activeVersion = active?.version;

  useEffect(() => {
    if (!currentItem) {
      setPaused(false);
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
  }, [currentItem]);

  useEffect(() => {
    const el = hostRef.current;
    if (!el || modalPortal || typeof el.showPopover !== 'function') return;
    if (currentItem) {
      try {
        if (!el.matches(':popover-open')) {
          el.showPopover();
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
  }, [currentItem, modalPortal]);

  useEffect(() => {
    if (!activeId || paused) return;
    const startedAt = performance.now();
    const timeoutMs = Math.max(0, remainingRef.current);
    const timer = window.setTimeout(() => {
      remainingRef.current = 0;
      dismiss();
    }, timeoutMs);
    return () => {
      window.clearTimeout(timer);
      const elapsed = performance.now() - startedAt;
      remainingRef.current = Math.max(0, remainingRef.current - elapsed);
    };
  }, [activeId, activeVersion, paused, dismiss]);

  if (typeof document === 'undefined') return null;

  const isLeaving = !active && Boolean(leaving);
  let pillElement: React.JSX.Element | null = null;

  if (currentItem) {
    const labelKey = OPSEC_OPERATION_LABEL_KEYS[currentItem.operation];
    const warningKey = OPSEC_OPERATION_WARNING_KEYS[currentItem.operation];
    const label = labelKey ? t(labelKey) : currentItem.operation;
    const detail = warningKey ? t(warningKey) : t('opsec.op_warning_generic');

    pillElement = (
      <div
        key={currentItem.id}
        role="alert"
        aria-live="assertive"
        data-testid="opsec-no-opsec-alert"
        tabIndex={-1}
        onPointerEnter={() => setPaused(true)}
        onPointerLeave={() => setPaused(false)}
        onFocusCapture={() => setPaused(true)}
        onBlurCapture={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget)) {
            setPaused(false);
          }
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape') {
            e.stopPropagation();
            dismiss();
          }
        }}
        className={cn(
          'noone-opsec-pill window-no-drag pointer-events-auto flex min-h-10 w-fit max-w-[min(calc(100vw-32px),480px)] gap-2 px-2 outline-none',
          paused ? 'items-start py-2' : 'items-center py-1',
          isLeaving ? 'noone-opsec-leave' : 'noone-opsec-enter'
        )}
      >
        <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-[var(--toast-inner-control-radius)] bg-status-warn/14 text-status-warn">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2.2} className="size-3.5" />
        </span>
        <div
          className={cn(
            'flex min-w-0 flex-1',
            paused ? 'flex-col items-start gap-1' : 'items-center gap-2'
          )}
        >
          <div className="flex shrink-0 items-center gap-2">
            <Badge variant="destructive">{t('opsec.no_opsec_badge')}</Badge>
            <span className="text-xs font-semibold whitespace-nowrap text-popover-foreground">
              {label}
            </span>
            {currentItem.count > 1 && (
              <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
                {`×${currentItem.count}`}
              </span>
            )}
          </div>
          {!paused && (
            <span aria-hidden="true" className="shrink-0 text-muted-foreground/60">
              ·
            </span>
          )}
          <span
            className={cn(
              'min-w-0 text-xs text-muted-foreground',
              paused ? 'leading-relaxed break-words whitespace-normal' : 'truncate'
            )}
          >
            {detail}
          </span>
        </div>
        <button
          type="button"
          aria-label={t('opsec.warning_dismiss')}
          data-testid="opsec-alert-dismiss"
          onClick={dismiss}
          className="inline-flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-[var(--toast-inner-control-radius)] text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3.5" />
        </button>
      </div>
    );
  }

  if (modalPortal) {
    return createPortal(
      <div
        className="noone-opsec-host-modal"
        onPointerDown={(e) => e.stopPropagation()}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {pillElement}
      </div>,
      modalPortal
    );
  }

  return createPortal(
    <div
      ref={hostRef}
      popover="manual"
      className="noone-top-layer-host noone-opsec-host"
      onPointerDown={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
    >
      {pillElement}
    </div>,
    document.body
  );
}
