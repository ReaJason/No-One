import React, { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  BellIcon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  InformationCircleIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { ScrollArea } from '@/components/ui/scroll-area';
import { findTopOpenDialogPortal } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import {
  getDesktopNotificationPermissionState,
  sendDesktopSystemNotification,
  subscribeDesktopNotificationState,
  type DesktopNotificationPermissionState,
} from '@/lib/desktopNotifications';
import { useI18n } from '@/lib/i18n';
import { formatRelativeTime } from '@/lib/time';

export type NotificationTone = 'info' | 'success' | 'warning' | 'error';

export interface NotificationAction {
  label: string;
  onClick: () => void | Promise<void>;
  primary?: boolean;
  testId?: string;
}

export interface NotificationInput {
  id?: string;
  title: string;
  body: string;
  tone?: NotificationTone;
  actions?: NotificationAction[];
  requiresDecision?: boolean;
  systemNotify?: boolean;
  avatarText?: string;
  imageUrl?: string;
}

export interface AppNotification {
  id: string;
  title: string;
  body: string;
  tone: NotificationTone;
  createdAt: number;
  actions: NotificationAction[];
  requiresDecision: boolean;
  read: boolean;
  visibleOnScreen: boolean;
  handled: boolean;
  avatarText?: string;
  imageUrl?: string;
}

interface NotificationStoreState {
  items: AppNotification[];
  dismissingIds: Set<string>;
  newestId: string | null;
  politeAnnouncement: string;
  politeAnnounceSeq: number;
  assertiveAnnouncement: string;
  assertiveAnnounceSeq: number;
}

type Listener = () => void;

const MAX_STACK_VISIBLE = 3;
const MAX_INBOX_HISTORY = 50;
const CARD_GAP = 8;
const STACK_PEEK = 12;
export const NOTIFICATION_AUTO_DISMISS_MS = 4500;

export function shouldAutoDismissNotification(
  record: Pick<AppNotification, 'requiresDecision' | 'tone'>
): boolean {
  return !record.requiresDecision && record.tone !== 'error';
}

let seq = 0;
const listeners = new Set<Listener>();
const dismissTimers = new Map<string, number>();

let storeState: NotificationStoreState = {
  items: [],
  dismissingIds: new Set(),
  newestId: null,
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

function extractActiveSiteId(): string | undefined {
  if (typeof window === 'undefined') return undefined;
  const match = window.location.pathname.match(/^\/sites\/([^/?#]+)/);
  if (!match?.[1]) return undefined;
  try {
    return decodeURIComponent(match[1]);
  } catch {
    return match[1];
  }
}

function sendBrowserSystemNotification(title: string, body: string): void {
  if (typeof Notification === 'undefined') return;
  if (Notification.permission !== 'granted') return;
  try {
    // Constructing Notification dispatches the OS notification via its constructor side effect.
    // oxlint-disable-next-line no-new
    new Notification(title, { body });
  } catch {
    // Ignore platform notification restriction errors
  }
}

function trySendSystemNotification(id: string, title: string, body: string): void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return;
  if (!document.hidden && document.hasFocus()) return;
  void sendDesktopSystemNotification({
    id,
    title,
    body,
    siteId: extractActiveSiteId(),
  }).then((outcome) => {
    if (outcome === 'fallback') {
      sendBrowserSystemNotification(title, body);
    }
  });
}

export function pushNotification(input: NotificationInput): string {
  const id = input.id || `notif-${++seq}`;
  const existingIdx = storeState.items.findIndex((item) => item.id === id);
  const record: AppNotification = {
    id,
    title: input.title,
    body: input.body,
    tone: input.tone ?? 'info',
    createdAt: Date.now(),
    actions: (input.actions || []).slice(0, 2),
    requiresDecision: Boolean(input.requiresDecision),
    read: false,
    visibleOnScreen: true,
    handled: false,
    avatarText: input.avatarText,
    imageUrl: input.imageUrl,
  };

  const nextItems =
    existingIdx >= 0
      ? [record, ...storeState.items.filter((item) => item.id !== id)]
      : [record, ...storeState.items].slice(0, MAX_INBOX_HISTORY);

  const nextDismissing = new Set(storeState.dismissingIds);
  nextDismissing.delete(id);

  const isAssertive = record.requiresDecision || record.tone === 'error';
  const announcementText = `${record.title}. ${record.body}`;

  storeState = {
    items: nextItems,
    dismissingIds: nextDismissing,
    newestId: id,
    politeAnnouncement: isAssertive ? storeState.politeAnnouncement : announcementText,
    politeAnnounceSeq: isAssertive
      ? storeState.politeAnnounceSeq
      : storeState.politeAnnounceSeq + 1,
    assertiveAnnouncement: isAssertive ? announcementText : storeState.assertiveAnnouncement,
    assertiveAnnounceSeq: isAssertive
      ? storeState.assertiveAnnounceSeq + 1
      : storeState.assertiveAnnounceSeq,
  };
  emit();

  if (input.systemNotify !== false) {
    trySendSystemNotification(record.id, record.title, record.body);
  }

  return id;
}

export function dismissNotificationFromScreen(id: string): void {
  const target = storeState.items.find((item) => item.id === id && item.visibleOnScreen);
  if (!target) return;
  if (storeState.dismissingIds.has(id)) return;

  const nextDismissing = new Set(storeState.dismissingIds);
  nextDismissing.add(id);
  storeState = { ...storeState, dismissingIds: nextDismissing };
  emit();

  const existingTimer = dismissTimers.get(id);
  if (existingTimer !== undefined) {
    window.clearTimeout(existingTimer);
  }
  const timerId = window.setTimeout(() => {
    dismissTimers.delete(id);
    const cleanedDismissing = new Set(storeState.dismissingIds);
    cleanedDismissing.delete(id);
    storeState = {
      ...storeState,
      dismissingIds: cleanedDismissing,
      items: storeState.items.map((item) =>
        item.id === id
          ? {
              ...item,
              visibleOnScreen: false,
              read: item.requiresDecision ? item.read : true,
            }
          : item
      ),
    };
    emit();
  }, 260);
  dismissTimers.set(id, timerId);
}

export function clearScreenNotifications(): void {
  storeState = {
    ...storeState,
    dismissingIds: new Set(),
    items: storeState.items.map((item) => ({
      ...item,
      visibleOnScreen: false,
      read: item.requiresDecision ? item.read : true,
    })),
  };
  emit();
}

export function markAllNotificationsRead(): void {
  storeState = {
    ...storeState,
    items: storeState.items.map((item) =>
      item.requiresDecision && !item.handled ? item : { ...item, read: true }
    ),
  };
  emit();
}

export function clearHandledNotifications(): void {
  storeState = {
    ...storeState,
    items: storeState.items.filter(
      (item) => item.visibleOnScreen || (item.requiresDecision && !item.handled)
    ),
  };
  emit();
}

export function removeNotification(id: string): void {
  storeState = {
    ...storeState,
    items: storeState.items.filter((item) => item.id !== id),
  };
  emit();
}

export async function triggerNotificationAction(
  id: string,
  action: NotificationAction
): Promise<void> {
  storeState = {
    ...storeState,
    items: storeState.items.map((item) =>
      item.id === id ? { ...item, handled: true, read: true } : item
    ),
  };
  emit();
  dismissNotificationFromScreen(id);
  await action.onClick();
}

export function useNotifications() {
  const [, setTick] = useState(0);
  useEffect(() => {
    const onChange = () => setTick((v) => v + 1);
    listeners.add(onChange);
    return () => {
      listeners.delete(onChange);
    };
  }, []);

  const items = storeState.items;
  const visibleItems = useMemo(() => items.filter((item) => item.visibleOnScreen), [items]);
  const waitingCount = useMemo(
    () => items.filter((item) => !item.read || (item.requiresDecision && !item.handled)).length,
    [items]
  );

  return {
    items,
    visibleItems,
    dismissingIds: storeState.dismissingIds,
    newestId: storeState.newestId,
    politeAnnouncement: storeState.politeAnnouncement,
    politeAnnounceSeq: storeState.politeAnnounceSeq,
    assertiveAnnouncement: storeState.assertiveAnnouncement,
    assertiveAnnounceSeq: storeState.assertiveAnnounceSeq,
    waitingCount,
  };
}

export function useDocumentTitleWithNotifications(baseTitle: string): void {
  const { waitingCount } = useNotifications();
  useEffect(() => {
    if (typeof document === 'undefined') return;
    document.title = waitingCount > 0 ? `(${waitingCount}) ${baseTitle}` : baseTitle;
  }, [baseTitle, waitingCount]);
}

const NotificationAvatar: React.FC<{ item: AppNotification }> = ({ item }) => {
  const [imgFailed, setImgFailed] = useState(false);

  if (item.imageUrl && !imgFailed) {
    return (
      <img
        src={item.imageUrl}
        alt=""
        onError={() => setImgFailed(true)}
        className="size-8 shrink-0 rounded-md object-cover ring-1 ring-border/60"
      />
    );
  }

  if (item.avatarText) {
    return (
      <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-md bg-primary/12 font-mono text-xs font-semibold text-primary">
        {item.avatarText.slice(0, 2).toUpperCase()}
      </span>
    );
  }

  if (item.tone === 'error') {
    return (
      <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-md bg-destructive/12 text-destructive">
        <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4" />
      </span>
    );
  }
  if (item.tone === 'warning') {
    return (
      <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-md bg-status-warn/14 text-status-warn">
        <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-4" />
      </span>
    );
  }
  if (item.tone === 'success') {
    return (
      <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-md bg-status-ok/14 text-status-ok">
        <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} className="size-4" />
      </span>
    );
  }
  return (
    <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-md bg-primary/12 text-primary">
      <HugeiconsIcon icon={InformationCircleIcon} strokeWidth={2} className="size-4" />
    </span>
  );
};

function formatNotifTimestamp(
  createdAt: number,
  locale: 'en' | 'zh',
  justNowLabel: string
): string {
  if (Date.now() - createdAt < 45_000) return justNowLabel;
  return formatRelativeTime(new Date(createdAt).toISOString(), locale);
}

interface StackCardProps {
  item: AppNotification;
  index: number;
  expanded: boolean;
  canExpand: boolean;
  dismissing: boolean;
  isNewest: boolean;
  frontHeight: number;
  offsetY: number;
  measuredHeight: number;
  onMeasure: (id: string, height: number) => void;
  onExpandByTap: () => void;
  onExpand: () => void;
  onCollapse: () => void;
}

const NotificationStackCard: React.FC<StackCardProps> = ({
  item,
  index,
  expanded,
  canExpand,
  dismissing,
  isNewest,
  frontHeight,
  offsetY,
  measuredHeight,
  onMeasure,
  onExpandByTap,
  onExpand,
  onCollapse,
}) => {
  const { t, locale } = useI18n();
  const innerRef = useRef<HTMLDivElement | null>(null);
  const [hovered, setHovered] = useState(false);
  const [swipeX, setSwipeX] = useState(0);
  const swipeStartRef = useRef<{ x: number; pointerId: number } | null>(null);
  const [hideBehindContent, setHideBehindContent] = useState(index > 0 && !expanded);

  useLayoutEffect(() => {
    const el = innerRef.current;
    if (!el) return;
    const report = () => {
      const h = Math.ceil(el.scrollHeight);
      if (h > 0) onMeasure(item.id, h);
    };
    report();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(report);
    ro.observe(el);
    return () => ro.disconnect();
  }, [item.id, item.title, item.body, item.actions.length, onMeasure]);

  // Delay hiding content on covered cards so arriving card reads as stacking over it.
  useEffect(() => {
    if (expanded || index === 0) {
      setHideBehindContent(false);
      return;
    }
    const timer = window.setTimeout(() => setHideBehindContent(true), 220);
    return () => window.clearTimeout(timer);
  }, [expanded, index]);

  const scale = expanded ? 1 : 1 - index * 0.05;
  const translateY = expanded ? offsetY : index * STACK_PEEK;
  const targetHeight = expanded
    ? measuredHeight || undefined
    : index === 0
      ? measuredHeight || undefined
      : frontHeight || measuredHeight || undefined;

  const translateX = dismissing ? 48 : swipeX;
  const cardShadow = expanded
    ? 'var(--notif-shadow-list)'
    : index === 0
      ? 'var(--notif-shadow-front)'
      : 'var(--notif-shadow-list)';

  const sortedActions = [...item.actions].sort(
    (a, b) => Number(Boolean(a.primary)) - Number(Boolean(b.primary))
  );

  const isBehindCollapsed = index > 0 && !expanded;

  return (
    <div
      role="group"
      aria-label={item.title}
      data-testid={`notification-card-${item.id}`}
      data-notification-card=""
      inert={isBehindCollapsed}
      tabIndex={isBehindCollapsed ? -1 : 0}
      onPointerEnter={() => setHovered(true)}
      onPointerLeave={() => setHovered(false)}
      onClick={(e) => {
        if (!expanded && index > 0) {
          e.stopPropagation();
          onExpandByTap();
        }
      }}
      onKeyDown={(e) => {
        if (e.key === 'Escape') {
          e.preventDefault();
          e.stopPropagation();
          if (expanded) {
            onCollapse();
          } else {
            dismissNotificationFromScreen(item.id);
          }
        } else if (
          (e.key === 'Enter' || e.key === ' ') &&
          e.target === e.currentTarget &&
          !expanded &&
          canExpand &&
          index === 0
        ) {
          e.preventDefault();
          e.stopPropagation();
          onExpand();
        }
      }}
      onPointerDown={(e) => {
        if (e.pointerType !== 'touch') return;
        swipeStartRef.current = { x: e.clientX, pointerId: e.pointerId };
      }}
      onPointerMove={(e) => {
        const start = swipeStartRef.current;
        if (!start || start.pointerId !== e.pointerId) return;
        const dx = Math.max(0, e.clientX - start.x);
        setSwipeX(dx);
      }}
      onPointerUp={(e) => {
        const start = swipeStartRef.current;
        if (!start || start.pointerId !== e.pointerId) return;
        swipeStartRef.current = null;
        if (e.clientX - start.x > 64) {
          dismissNotificationFromScreen(item.id);
        } else {
          setSwipeX(0);
        }
      }}
      onPointerCancel={() => {
        swipeStartRef.current = null;
        setSwipeX(0);
      }}
      style={{
        position: 'absolute',
        top: 0,
        left: 0,
        right: 0,
        zIndex: MAX_STACK_VISIBLE - index,
        height: targetHeight ? `${targetHeight}px` : undefined,
        transform: `translate3d(${translateX}px, ${translateY}px, 0) scale(${scale})`,
        opacity: dismissing ? 0 : 1,
        boxShadow: cardShadow,
        transition: dismissing
          ? 'transform 260ms ease-in, opacity 260ms ease-in'
          : 'transform 380ms cubic-bezier(0.32, 0.72, 0, 1), height 380ms cubic-bezier(0.32, 0.72, 0, 1), box-shadow 380ms cubic-bezier(0.32, 0.72, 0, 1), opacity 260ms ease',
      }}
      className={cn(
        'group/notif-card noone-notif-card pointer-events-auto relative outline-none focus-visible:ring-2 focus-visible:ring-ring',
        isNewest && 'noone-notif-arrive'
      )}
    >
      {/* macOS-style top-left close button on pointer hover / focus-within */}
      <Button
        type="button"
        variant="outline"
        size="icon-xs"
        aria-label={t('notif.close_aria')}
        data-testid={`notification-close-${item.id}`}
        onClick={(e) => {
          e.stopPropagation();
          dismissNotificationFromScreen(item.id);
        }}
        className={cn(
          'absolute -top-2 -left-2 z-20 bg-popover text-muted-foreground shadow-sm transition-opacity duration-150 hover:bg-muted hover:text-foreground group-focus-within/notif-card:pointer-events-auto group-focus-within/notif-card:opacity-100 focus-visible:pointer-events-auto focus-visible:opacity-100',
          hovered || expanded ? 'opacity-100' : 'pointer-events-none opacity-0'
        )}
      >
        <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
      </Button>

      <div className="h-full overflow-hidden rounded-3xl">
        <div
          ref={innerRef}
          className={cn(
            'flex flex-col gap-3 p-4 transition-opacity duration-150',
            hideBehindContent && !expanded && 'opacity-0'
          )}
        >
          <div className="flex items-start gap-3">
            <NotificationAvatar item={item} />
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <div className="flex items-baseline justify-between gap-2">
                <span className="truncate text-sm leading-5 font-semibold text-popover-foreground">
                  {item.title}
                </span>
                <span className="shrink-0 font-mono text-2xs tabular-nums text-muted-foreground">
                  {formatNotifTimestamp(item.createdAt, locale, t('notif.just_now'))}
                </span>
              </div>
              <p className="line-clamp-3 text-xs leading-5 text-muted-foreground break-words">
                {item.body}
              </p>
            </div>
          </div>

          {sortedActions.length > 0 && (
            <div className="flex items-center justify-end gap-2">
              {sortedActions.map((act, idx) => (
                <Button
                  key={`${act.label}-${idx}`}
                  type="button"
                  size="sm"
                  variant={act.primary ? 'default' : 'outline'}
                  data-testid={act.testId}
                  onClick={(e) => {
                    e.stopPropagation();
                    void triggerNotificationAction(item.id, act);
                  }}
                >
                  {act.label}
                </Button>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};

export const NotificationHost: React.FC = () => {
  const { t } = useI18n();
  const {
    visibleItems,
    dismissingIds,
    newestId,
    politeAnnouncement,
    politeAnnounceSeq,
    assertiveAnnouncement,
    assertiveAnnounceSeq,
  } = useNotifications();
  const hostRef = useRef<HTMLDivElement | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [stackHovered, setStackHovered] = useState(false);
  const [stackFocused, setStackFocused] = useState(false);
  const [hasOpenModal, setHasOpenModal] = useState(false);
  const [heights, setHeights] = useState<Record<string, number>>({});
  const autoDismissRemainingRef = useRef<Map<string, { createdAt: number; remainingMs: number }>>(
    new Map()
  );

  // Yield non-decision notification stack while a modal dialog backdrop is open.
  useEffect(() => {
    if (typeof document === 'undefined') return;
    const syncModal = () => {
      setHasOpenModal(Boolean(findTopOpenDialogPortal()));
    };
    syncModal();
    const obs = new MutationObserver(syncModal);
    obs.observe(document.body, { childList: true, subtree: true });
    return () => obs.disconnect();
  }, []);

  const effectiveVisibleItems = useMemo(
    () => (hasOpenModal ? visibleItems.filter((item) => item.requiresDecision) : visibleItems),
    [hasOpenModal, visibleItems]
  );

  const shown = effectiveVisibleItems.slice(0, MAX_STACK_VISIBLE);

  useEffect(() => {
    if (shown.length <= 1) {
      setExpanded(false);
    }
  }, [shown.length]);

  // Auto-retract non-decision, non-error notifications into the inbox after 4.5s;
  // pause countdown on hover, focus, stack expansion, or open modal dialogs.
  const autoDismissPaused = expanded || stackHovered || stackFocused || hasOpenModal;
  useEffect(() => {
    const visibleIds = new Set(visibleItems.map((item) => item.id));
    for (const id of autoDismissRemainingRef.current.keys()) {
      if (!visibleIds.has(id)) {
        autoDismissRemainingRef.current.delete(id);
      }
    }

    const candidates = shown.filter(
      (item) => shouldAutoDismissNotification(item) && !dismissingIds.has(item.id)
    );
    for (const item of candidates) {
      const existing = autoDismissRemainingRef.current.get(item.id);
      if (!existing || existing.createdAt !== item.createdAt) {
        autoDismissRemainingRef.current.set(item.id, {
          createdAt: item.createdAt,
          remainingMs: NOTIFICATION_AUTO_DISMISS_MS,
        });
      }
    }

    if (autoDismissPaused || candidates.length === 0) {
      return;
    }

    const remainingMap = autoDismissRemainingRef.current;
    const startedAt = Date.now();
    const timers: Array<{ id: string; timerId: number }> = [];
    for (const item of candidates) {
      const entry = remainingMap.get(item.id);
      const delay = Math.max(0, entry?.remainingMs ?? NOTIFICATION_AUTO_DISMISS_MS);
      const timerId = window.setTimeout(() => {
        remainingMap.delete(item.id);
        dismissNotificationFromScreen(item.id);
      }, delay);
      timers.push({ id: item.id, timerId });
    }

    return () => {
      const elapsed = Math.max(0, Date.now() - startedAt);
      for (const { id, timerId } of timers) {
        window.clearTimeout(timerId);
        const entry = remainingMap.get(id);
        if (entry) {
          entry.remainingMs = Math.max(300, entry.remainingMs - elapsed);
        }
      }
    };
  }, [autoDismissPaused, dismissingIds, shown, visibleItems]);

  useEffect(() => {
    const el = hostRef.current;
    if (!el || typeof el.showPopover !== 'function') return;
    if (shown.length > 0) {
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
  }, [shown.length]);

  const handleMeasure = React.useCallback((id: string, height: number) => {
    setHeights((prev) => (prev[id] === height ? prev : { ...prev, [id]: height }));
  }, []);

  const handleCollapseStack = React.useCallback(() => {
    setExpanded(false);
    const host = hostRef.current;
    if (!host) return;
    const activeEl = document.activeElement;
    if (activeEl && host.contains(activeEl)) {
      const frontCard = host.querySelector<HTMLElement>('[data-notification-card]');
      if (frontCard && !frontCard.contains(activeEl)) {
        frontCard.focus();
      }
    }
  }, []);

  if (typeof document === 'undefined') return null;

  const frontHeight = shown[0] ? heights[shown[0].id] || 96 : 0;
  let runningOffset = 0;
  const offsets: number[] = [];
  for (let i = 0; i < shown.length; i++) {
    offsets.push(runningOffset);
    runningOffset += (heights[shown[i].id] || 96) + CARD_GAP;
  }

  const stackHeight = expanded
    ? Math.max(frontHeight, runningOffset - CARD_GAP)
    : frontHeight + Math.max(0, shown.length - 1) * STACK_PEEK;

  return createPortal(
    <>
      <div
        role="status"
        aria-live="polite"
        aria-atomic="true"
        className="sr-only"
        data-notif-announce-seq={politeAnnounceSeq}
      >
        {politeAnnouncement}
      </div>
      <div
        role="alert"
        aria-live="assertive"
        aria-atomic="true"
        className="sr-only"
        data-notif-alert-announce-seq={assertiveAnnounceSeq}
      >
        {assertiveAnnouncement}
      </div>

      <div
        ref={hostRef}
        popover="manual"
        data-testid="notification-stack"
        className="noone-top-layer-host noone-notif-host"
        onPointerEnter={() => {
          setStackHovered(true);
          if (shown.length > 1) setExpanded(true);
        }}
        onPointerLeave={() => {
          setStackHovered(false);
          setExpanded(false);
        }}
        onFocus={(e) => {
          setStackFocused(true);
          if (shown.length > 1 && !e.currentTarget.contains(e.relatedTarget as Node | null)) {
            setExpanded(true);
          }
        }}
        onBlur={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node | null)) {
            setStackFocused(false);
            setExpanded(false);
          }
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && expanded) {
            e.preventDefault();
            e.stopPropagation();
            handleCollapseStack();
          }
        }}
        onPointerDown={(e) => e.stopPropagation()}
        onMouseDown={(e) => e.stopPropagation()}
      >
        {shown.length > 0 && (
          <div className="pointer-events-auto flex flex-col gap-2">
            <div
              className="relative w-full"
              style={{
                height: `${stackHeight}px`,
                transition: 'height 380ms cubic-bezier(0.32, 0.72, 0, 1)',
              }}
            >
              {shown.map((item, idx) => (
                <NotificationStackCard
                  key={item.id}
                  item={item}
                  index={idx}
                  expanded={expanded}
                  canExpand={shown.length > 1}
                  dismissing={dismissingIds.has(item.id)}
                  isNewest={item.id === newestId && idx === 0}
                  frontHeight={frontHeight}
                  offsetY={offsets[idx]}
                  measuredHeight={heights[item.id] || 0}
                  onMeasure={handleMeasure}
                  onExpandByTap={() => setExpanded((prev) => !prev)}
                  onExpand={() => setExpanded(true)}
                  onCollapse={handleCollapseStack}
                />
              ))}
            </div>

            {expanded && shown.length > 1 && (
              <div className="flex justify-end pt-1">
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="notification-clear-all-btn"
                  onClick={() => {
                    clearScreenNotifications();
                    setExpanded(false);
                  }}
                  className="bg-popover/95 text-muted-foreground shadow-sm"
                >
                  {t('notif.clear_all')}
                </Button>
              </div>
            )}
          </div>
        )}
      </div>
    </>,
    document.body
  );
};

export const NotificationBell: React.FC = () => {
  const { t, locale } = useI18n();
  const { items, waitingCount } = useNotifications();
  const [open, setOpen] = useState(false);
  const [desktopPermState, setDesktopPermState] =
    useState<DesktopNotificationPermissionState | null>(() =>
      getDesktopNotificationPermissionState()
    );
  const [permState, setPermState] = useState<NotificationPermission | 'unsupported'>(() => {
    if (typeof Notification === 'undefined') return 'unsupported';
    return Notification.permission;
  });

  useEffect(() => {
    setDesktopPermState(getDesktopNotificationPermissionState());
    return subscribeDesktopNotificationState(() => {
      setDesktopPermState(getDesktopNotificationPermissionState());
    });
  }, []);

  async function handleRequestDesktopPermission() {
    if (typeof Notification === 'undefined') return;
    try {
      const res = await Notification.requestPermission();
      setPermState(res);
    } catch {
      // ignore
    }
  }

  return (
    <Popover
      open={open}
      onOpenChange={(next) => {
        setOpen(next);
        if (next) {
          markAllNotificationsRead();
        }
      }}
    >
      <TooltipLabel content={t('notif.bell_aria')} side="bottom">
        <PopoverTrigger
          render={
            <Button
              type="button"
              variant="ghost"
              size="icon-sm"
              aria-label={t('notif.bell_aria')}
              data-testid="notification-bell-btn"
              className="window-no-drag relative text-muted-foreground hover:text-foreground"
            />
          }
        >
          <HugeiconsIcon icon={BellIcon} strokeWidth={2} className="size-4" />
          {waitingCount > 0 && (
            <span
              data-testid="notification-bell-count"
              className="absolute -top-1 -right-1 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 font-mono text-3xs font-semibold tabular-nums text-primary-foreground"
            >
              {waitingCount > 99 ? '99+' : waitingCount}
            </span>
          )}
        </PopoverTrigger>
      </TooltipLabel>

      <PopoverContent
        align="end"
        side="bottom"
        sideOffset={4}
        data-testid="notification-inbox"
        className="window-no-drag flex w-[360px] max-w-[calc(100vw-32px)] flex-col overflow-hidden p-0 shadow-xl"
      >
        <div className="flex items-center justify-between border-b border-border/80 px-4 py-3">
          <div className="flex items-center gap-2">
            <span className="text-xs font-semibold text-foreground">{t('notif.title')}</span>
            {waitingCount > 0 && (
              <span className="rounded-full bg-primary/12 px-2 py-1 font-mono text-3xs leading-none font-semibold tabular-nums text-primary">
                {waitingCount}
              </span>
            )}
          </div>
          <div className="flex items-center gap-1">
            {items.some((item) => !item.requiresDecision || item.handled) && (
              <Button type="button" size="xs" variant="ghost" onClick={clearHandledNotifications}>
                {t('notif.clear_handled')}
              </Button>
            )}
          </div>
        </div>

        <ScrollArea className="max-h-80" variant="menu">
          {items.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 py-8 text-xs text-muted-foreground">
              <HugeiconsIcon icon={BellIcon} strokeWidth={1.6} className="size-5 opacity-40" />
              <span>{t('notif.empty')}</span>
            </div>
          ) : (
            <ul className="divide-y divide-border/60">
              {items.map((item) => {
                const needsAction = item.requiresDecision && !item.handled;
                const sortedActions = [...item.actions].sort(
                  (a, b) => Number(Boolean(a.primary)) - Number(Boolean(b.primary))
                );
                return (
                  <li
                    key={item.id}
                    data-testid={`notification-inbox-item-${item.id}`}
                    className={cn(
                      'flex flex-col gap-3 p-4 transition-colors hover:bg-muted/35',
                      needsAction && 'bg-primary/[0.03]'
                    )}
                  >
                    <div className="flex items-start gap-3">
                      <NotificationAvatar item={item} />
                      <div className="flex min-w-0 flex-1 flex-col gap-1">
                        <div className="flex items-baseline justify-between gap-2">
                          <span className="truncate text-xs font-semibold text-foreground">
                            {item.title}
                          </span>
                          <span className="shrink-0 font-mono text-3xs tabular-nums text-muted-foreground">
                            {formatNotifTimestamp(item.createdAt, locale, t('notif.just_now'))}
                          </span>
                        </div>
                        <p className="line-clamp-3 text-xs leading-relaxed text-muted-foreground break-words">
                          {item.body}
                        </p>
                        {needsAction && (
                          <span className="mt-1 inline-flex w-fit items-center rounded-sm bg-status-warn-subtle px-2 py-1 text-3xs leading-none font-medium text-status-warn-fg">
                            {t('notif.needs_action')}
                          </span>
                        )}
                      </div>
                      {!needsAction && (
                        <Button
                          type="button"
                          variant="ghost"
                          size="icon-xs"
                          aria-label={t('notif.close_aria')}
                          onClick={() => removeNotification(item.id)}
                          className="text-muted-foreground"
                        >
                          <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                        </Button>
                      )}
                    </div>

                    {sortedActions.length > 0 && (
                      <div className="flex items-center justify-end gap-2">
                        {sortedActions.map((act, idx) => (
                          <Button
                            key={`${act.label}-${idx}`}
                            type="button"
                            size="xs"
                            variant={act.primary ? 'default' : 'outline'}
                            onClick={() => {
                              setOpen(false);
                              void triggerNotificationAction(item.id, act);
                            }}
                          >
                            {act.label}
                          </Button>
                        ))}
                      </div>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
        </ScrollArea>

        {desktopPermState !== null
          ? desktopPermState !== 'unsupported' && (
              <div
                data-testid="notification-desktop-status"
                className="flex items-center justify-between border-t border-border/80 bg-muted/20 px-4 py-2 text-2xs text-muted-foreground"
              >
                <span>
                  {desktopPermState === 'denied'
                    ? t('notif.desktop_blocked_os')
                    : t('notif.desktop_enabled')}
                </span>
              </div>
            )
          : permState !== 'unsupported' && (
              <div className="flex items-center justify-between border-t border-border/80 bg-muted/20 px-4 py-2 text-2xs text-muted-foreground">
                {permState === 'granted' ? (
                  <span>{t('notif.desktop_enabled')}</span>
                ) : permState === 'denied' ? (
                  <span>{t('notif.desktop_blocked')}</span>
                ) : (
                  <>
                    <span>{t('notif.enable_desktop')}</span>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      onClick={() => void handleRequestDesktopPermission()}
                    >
                      {t('notif.enable_btn')}
                    </Button>
                  </>
                )}
              </div>
            )}
      </PopoverContent>
    </Popover>
  );
};
