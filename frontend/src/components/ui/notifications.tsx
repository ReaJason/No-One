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
import { TooltipLabel } from '@/components/ui/tooltip';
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
  announcement: string;
  announceSeq: number;
}

type Listener = () => void;

const MAX_STACK_VISIBLE = 3;
const MAX_INBOX_HISTORY = 50;
const CARD_GAP = 8;
const STACK_PEEK = 12;

let seq = 0;
const listeners = new Set<Listener>();
const dismissTimers = new Map<string, number>();

let storeState: NotificationStoreState = {
  items: [],
  dismissingIds: new Set(),
  newestId: null,
  announcement: '',
  announceSeq: 0,
};

function emit() {
  for (const listener of listeners) {
    listener();
  }
}

function trySendSystemNotification(title: string, body: string): void {
  if (typeof window === 'undefined' || typeof document === 'undefined') return;
  if (!document.hidden && document.hasFocus()) return;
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

  const shouldAnnounce =
    record.requiresDecision || record.tone === 'error' || record.tone === 'warning';

  storeState = {
    items: nextItems,
    dismissingIds: nextDismissing,
    newestId: id,
    announcement: shouldAnnounce ? `${record.title}. ${record.body}` : storeState.announcement,
    announceSeq: shouldAnnounce ? storeState.announceSeq + 1 : storeState.announceSeq,
  };
  emit();

  if (input.systemNotify !== false) {
    trySendSystemNotification(record.title, record.body);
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

export function resetNotificationsForTests(): void {
  for (const timer of dismissTimers.values()) {
    window.clearTimeout(timer);
  }
  dismissTimers.clear();
  storeState = {
    items: [],
    dismissingIds: new Set(),
    newestId: null,
    announcement: '',
    announceSeq: 0,
  };
  emit();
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
    announcement: storeState.announcement,
    announceSeq: storeState.announceSeq,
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
        className="size-8 shrink-0 rounded-[var(--radius-lg)] object-cover ring-1 ring-border/60"
      />
    );
  }

  if (item.avatarText) {
    return (
      <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-[var(--radius-lg)] bg-primary/12 font-mono text-xs font-semibold text-primary">
        {item.avatarText.slice(0, 2).toUpperCase()}
      </span>
    );
  }

  if (item.tone === 'error') {
    return (
      <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-[var(--radius-lg)] bg-destructive/12 text-destructive">
        <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4" />
      </span>
    );
  }
  if (item.tone === 'warning') {
    return (
      <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-[var(--radius-lg)] bg-status-warn/14 text-status-warn">
        <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-4" />
      </span>
    );
  }
  if (item.tone === 'success') {
    return (
      <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-[var(--radius-lg)] bg-status-ok/14 text-status-ok">
        <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} className="size-4" />
      </span>
    );
  }
  return (
    <span className="inline-flex size-8 shrink-0 items-center justify-center rounded-[var(--radius-lg)] bg-primary/12 text-primary">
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
  dismissing: boolean;
  isNewest: boolean;
  frontHeight: number;
  offsetY: number;
  measuredHeight: number;
  onMeasure: (id: string, height: number) => void;
  onExpandByTap: () => void;
}

const NotificationStackCard: React.FC<StackCardProps> = ({
  item,
  index,
  expanded,
  dismissing,
  isNewest,
  frontHeight,
  offsetY,
  measuredHeight,
  onMeasure,
  onExpandByTap,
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

  return (
    <div
      data-testid={`notification-card-${item.id}`}
      data-notification-card=""
      tabIndex={0}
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
          e.stopPropagation();
          dismissNotificationFromScreen(item.id);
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
        'noone-notif-card pointer-events-auto relative outline-none focus-visible:ring-2 focus-visible:ring-ring',
        isNewest && 'noone-notif-arrive'
      )}
    >
      {/* macOS-style top-left close button on pointer hover / focus-within */}
      <button
        type="button"
        aria-label={t('notif.close_aria')}
        data-testid={`notification-close-${item.id}`}
        onClick={(e) => {
          e.stopPropagation();
          dismissNotificationFromScreen(item.id);
        }}
        className={cn(
          'absolute -top-2 -left-2 z-20 inline-flex size-6 cursor-pointer items-center justify-center rounded-[var(--toast-inner-control-radius)] border border-border bg-popover text-muted-foreground shadow-sm transition-opacity duration-150 hover:bg-muted hover:text-foreground focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
          hovered || expanded ? 'opacity-100' : 'pointer-events-none opacity-0'
        )}
      >
        <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2.2} className="size-3" />
      </button>

      <div className="h-full overflow-hidden rounded-[var(--notif-radius)]">
        <div
          ref={innerRef}
          className={cn(
            'flex flex-col gap-2.5 p-3 transition-opacity duration-150',
            hideBehindContent && !expanded && 'opacity-0'
          )}
        >
          <div className="flex items-start gap-2.5">
            <NotificationAvatar item={item} />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <div className="flex items-baseline justify-between gap-2">
                <span className="truncate text-[14px] leading-5 font-semibold text-popover-foreground">
                  {item.title}
                </span>
                <span className="shrink-0 font-mono text-[11px] tabular-nums text-muted-foreground">
                  {formatNotifTimestamp(item.createdAt, locale, t('notif.just_now'))}
                </span>
              </div>
              <p className="line-clamp-3 text-[13px] leading-5 text-muted-foreground break-words">
                {item.body}
              </p>
            </div>
          </div>

          {sortedActions.length > 0 && (
            <div className="flex items-center justify-end gap-1.5">
              {sortedActions.map((act, idx) => (
                <button
                  key={`${act.label}-${idx}`}
                  type="button"
                  data-testid={act.testId}
                  onClick={(e) => {
                    e.stopPropagation();
                    void triggerNotificationAction(item.id, act);
                  }}
                  className={cn(
                    'inline-flex h-8 cursor-pointer items-center justify-center rounded-[var(--radius-lg)] px-3 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring',
                    act.primary
                      ? 'bg-primary text-primary-foreground hover:bg-primary/90'
                      : 'border border-border bg-background/70 text-foreground hover:bg-muted'
                  )}
                >
                  {act.label}
                </button>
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
  const { visibleItems, dismissingIds, newestId, announcement, announceSeq } = useNotifications();
  const hostRef = useRef<HTMLDivElement | null>(null);
  const [expanded, setExpanded] = useState(false);
  const [heights, setHeights] = useState<Record<string, number>>({});

  const shown = visibleItems.slice(0, MAX_STACK_VISIBLE);

  useEffect(() => {
    if (shown.length <= 1) {
      setExpanded(false);
    }
  }, [shown.length]);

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
        data-notif-announce-seq={announceSeq}
      >
        {announcement}
      </div>

      <div
        ref={hostRef}
        popover="manual"
        data-testid="notification-stack"
        className="noone-top-layer-host noone-notif-host"
        onPointerEnter={() => {
          if (shown.length > 1) setExpanded(true);
        }}
        onPointerLeave={() => setExpanded(false)}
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
                  dismissing={dismissingIds.has(item.id)}
                  isNewest={item.id === newestId && idx === 0}
                  frontHeight={frontHeight}
                  offsetY={offsets[idx]}
                  measuredHeight={heights[item.id] || 0}
                  onMeasure={handleMeasure}
                  onExpandByTap={() => setExpanded((prev) => !prev)}
                />
              ))}
            </div>

            {expanded && shown.length > 1 && (
              <div className="flex justify-end pt-0.5">
                <button
                  type="button"
                  data-testid="notification-clear-all-btn"
                  onClick={() => {
                    clearScreenNotifications();
                    setExpanded(false);
                  }}
                  className="inline-flex h-7 cursor-pointer items-center rounded-[var(--radius-xl)] border border-border bg-popover/95 px-2.5 text-xs font-medium text-muted-foreground shadow-sm transition-colors hover:bg-muted hover:text-foreground"
                >
                  {t('notif.clear_all')}
                </button>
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
  const [permState, setPermState] = useState<NotificationPermission | 'unsupported'>(() => {
    if (typeof Notification === 'undefined') return 'unsupported';
    return Notification.permission;
  });
  const containerRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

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
    <div className="relative" ref={containerRef}>
      <TooltipLabel content={t('notif.bell_aria')} side="bottom">
        <button
          type="button"
          aria-label={t('notif.bell_aria')}
          aria-expanded={open}
          data-testid="notification-bell-btn"
          onClick={() => {
            const next = !open;
            setOpen(next);
            if (next) {
              markAllNotificationsRead();
            }
          }}
          className="window-no-drag relative inline-flex size-7 cursor-pointer items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <HugeiconsIcon icon={BellIcon} strokeWidth={2} className="size-4" />
          {waitingCount > 0 && (
            <span
              data-testid="notification-bell-count"
              className="absolute -top-0.5 -right-0.5 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-primary px-1 font-mono text-[10px] font-semibold tabular-nums text-primary-foreground"
            >
              {waitingCount > 99 ? '99+' : waitingCount}
            </span>
          )}
        </button>
      </TooltipLabel>

      {open && (
        <div
          data-testid="notification-inbox"
          className="window-no-drag absolute right-0 z-40 mt-1.5 flex w-[360px] max-w-[calc(100vw-24px)] flex-col overflow-hidden rounded-[var(--radius-3xl)] border border-border bg-popover text-popover-foreground shadow-xl"
        >
          <div className="flex items-center justify-between border-b border-border/80 px-3.5 py-2.5">
            <div className="flex items-center gap-2">
              <span className="text-xs font-semibold text-foreground">{t('notif.title')}</span>
              {waitingCount > 0 && (
                <span className="rounded-full bg-primary/12 px-1.5 py-0.5 font-mono text-[10px] font-semibold tabular-nums text-primary">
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

          <div className="max-h-80 overflow-y-auto">
            {items.length === 0 ? (
              <div className="flex flex-col items-center justify-center gap-1.5 py-10 text-xs text-muted-foreground">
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
                        'flex flex-col gap-2 px-3.5 py-3 transition-colors hover:bg-muted/35',
                        needsAction && 'bg-primary/[0.03]'
                      )}
                    >
                      <div className="flex items-start gap-2.5">
                        <NotificationAvatar item={item} />
                        <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                          <div className="flex items-baseline justify-between gap-2">
                            <span className="truncate text-[13px] font-semibold text-foreground">
                              {item.title}
                            </span>
                            <span className="shrink-0 font-mono text-[10px] tabular-nums text-muted-foreground">
                              {formatNotifTimestamp(item.createdAt, locale, t('notif.just_now'))}
                            </span>
                          </div>
                          <p className="line-clamp-3 text-xs leading-relaxed text-muted-foreground break-words">
                            {item.body}
                          </p>
                          {needsAction && (
                            <span className="mt-0.5 inline-flex w-fit items-center rounded-sm bg-status-warn/15 px-1.5 py-0.5 text-[10px] font-medium text-status-warn">
                              {t('notif.needs_action')}
                            </span>
                          )}
                        </div>
                        {!needsAction && (
                          <button
                            type="button"
                            aria-label={t('notif.close_aria')}
                            onClick={() => removeNotification(item.id)}
                            className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground"
                          >
                            <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                          </button>
                        )}
                      </div>

                      {sortedActions.length > 0 && (
                        <div className="flex items-center justify-end gap-1.5">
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
          </div>

          {permState !== 'unsupported' && (
            <div className="flex items-center justify-between border-t border-border/80 bg-muted/20 px-3.5 py-2 text-[11px] text-muted-foreground">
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
        </div>
      )}
    </div>
  );
};
