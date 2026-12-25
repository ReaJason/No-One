'use client';

import * as React from 'react';
import { Tooltip as TooltipPrimitive } from '@base-ui/react/tooltip';
import { cn } from 'cn';

export const TOOLTIP_OPEN_DELAY_MS = 500;
export const TOOLTIP_SKIP_DELAY_MS = 400;
export const TOOLTIP_CLOSE_DELAY_MS = 0;

const TOUCH_LONG_PRESS_MS = 500;
const TOUCH_MOVE_CANCEL_PX = 8;

type TooltipSide = TooltipPrimitive.Positioner.Props['side'];
type TooltipAlign = TooltipPrimitive.Positioner.Props['align'];
type TooltipSideOffset = TooltipPrimitive.Positioner.Props['sideOffset'];
export type TooltipTouchBehavior = 'long-press' | 'tap' | 'none';

const TOOLTIP_POPUP_CLASS =
  'pointer-events-none z-(--z-popover) inline-flex w-fit max-w-xs origin-(--transform-origin) items-center gap-1 rounded-md bg-foreground px-2 py-1 text-xs leading-snug text-background shadow-sm has-data-[slot=kbd]:pr-1 **:data-[slot=kbd]:relative **:data-[slot=kbd]:isolate **:data-[slot=kbd]:z-(--z-popover) **:data-[slot=kbd]:rounded-sm transition-opacity duration-[140ms] ease-out data-starting-style:opacity-0 data-ending-style:opacity-0 data-ending-style:duration-[60ms] data-ending-style:ease-in data-instant:transition-none data-instant:duration-0';

const TOOLTIP_ARROW_CLASS =
  'z-(--z-popover) size-2 translate-y-[calc(-50%-2px)] rotate-45 rounded-none bg-foreground fill-foreground data-[side=bottom]:top-1 data-[side=inline-end]:top-1/2! data-[side=inline-end]:-left-1 data-[side=inline-end]:-translate-y-1/2 data-[side=inline-start]:top-1/2! data-[side=inline-start]:-right-1 data-[side=inline-start]:-translate-y-1/2 data-[side=left]:top-1/2! data-[side=left]:-right-1 data-[side=left]:-translate-y-1/2 data-[side=right]:top-1/2! data-[side=right]:-left-1 data-[side=right]:-translate-y-1/2 data-[side=top]:-bottom-2';

function mergeAriaDescribedBy(existing: unknown, added: string | undefined): string | undefined {
  const prev = typeof existing === 'string' ? existing.trim() : '';
  if (!added) return prev || undefined;
  if (!prev) return added;
  const tokens = prev.split(/\s+/);
  if (tokens.includes(added)) return prev;
  return `${prev} ${added}`;
}

function isTouchHoverNone(): boolean {
  return (
    typeof window !== 'undefined' &&
    typeof window.matchMedia === 'function' &&
    window.matchMedia('(hover: none)').matches
  );
}

function isPointerInsideElement(el: Element | null, clientX: number, clientY: number): boolean {
  if (!el) return false;
  const rect = el.getBoundingClientRect();
  if (rect.width === 0 && rect.height === 0) return false;
  return (
    clientX >= rect.left && clientX <= rect.right && clientY >= rect.top && clientY <= rect.bottom
  );
}

function useTouchTooltipHandlers({
  touchBehavior,
  isOpen,
  onOpen,
  onSetOpen,
}: {
  touchBehavior: TooltipTouchBehavior;
  isOpen: boolean;
  onOpen: () => void;
  onSetOpen: (next: boolean) => void;
}) {
  const timerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const suppressResetRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const originRef = React.useRef<{ x: number; y: number } | null>(null);
  const suppressNextClickRef = React.useRef(false);
  const lastPointerTypeRef = React.useRef<string>('');
  const wasOpenOnPointerDownRef = React.useRef(false);

  const clearTimers = React.useCallback(() => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
    if (suppressResetRef.current !== null) {
      clearTimeout(suppressResetRef.current);
      suppressResetRef.current = null;
    }
  }, []);

  React.useEffect(() => clearTimers, [clearTimers]);

  return React.useMemo(() => {
    if (touchBehavior === 'none') return {};

    return {
      onPointerDown(event: React.PointerEvent) {
        lastPointerTypeRef.current = event.pointerType;
        wasOpenOnPointerDownRef.current = isOpen;
        if (touchBehavior !== 'long-press' || event.pointerType !== 'touch') return;
        clearTimers();
        originRef.current = { x: event.clientX, y: event.clientY };
        timerRef.current = setTimeout(() => {
          timerRef.current = null;
          suppressNextClickRef.current = true;
          onOpen();
          suppressResetRef.current = setTimeout(() => {
            suppressNextClickRef.current = false;
            suppressResetRef.current = null;
          }, 400);
        }, TOUCH_LONG_PRESS_MS);
      },
      onPointerMove(event: React.PointerEvent) {
        if (timerRef.current === null || !originRef.current) return;
        const dist = Math.hypot(
          event.clientX - originRef.current.x,
          event.clientY - originRef.current.y
        );
        if (dist > TOUCH_MOVE_CANCEL_PX) {
          clearTimeout(timerRef.current);
          timerRef.current = null;
          originRef.current = null;
        }
      },
      onPointerUp() {
        if (timerRef.current !== null) {
          clearTimeout(timerRef.current);
          timerRef.current = null;
        }
        originRef.current = null;
      },
      onPointerCancel() {
        if (timerRef.current !== null) {
          clearTimeout(timerRef.current);
          timerRef.current = null;
        }
        originRef.current = null;
      },
      onClick(event: React.MouseEvent) {
        if (suppressNextClickRef.current) {
          suppressNextClickRef.current = false;
          event.preventDefault();
          event.stopPropagation();
          return;
        }
        if (
          touchBehavior === 'tap' &&
          (lastPointerTypeRef.current === 'touch' ||
            (lastPointerTypeRef.current !== 'mouse' && isTouchHoverNone()))
        ) {
          onSetOpen(!wasOpenOnPointerDownRef.current);
        }
      },
    };
  }, [clearTimers, isOpen, onOpen, onSetOpen, touchBehavior]);
}

interface TooltipItemContextValue {
  popupId: string;
  open: boolean;
  setOpen: (next: boolean) => void;
  markPressedTrigger: (el: Element | null) => void;
}

const TooltipItemContext = React.createContext<TooltipItemContextValue | null>(null);

function usePressedTriggerSuppression() {
  const suppressedElRef = React.useRef<Element | null>(null);

  React.useEffect(() => {
    const onPointerMove = (event: PointerEvent) => {
      const el = suppressedElRef.current;
      if (!el) return;
      if (!el.isConnected || !isPointerInsideElement(el, event.clientX, event.clientY)) {
        suppressedElRef.current = null;
      }
    };
    window.addEventListener('pointermove', onPointerMove, { passive: true });
    return () => window.removeEventListener('pointermove', onPointerMove);
  }, []);

  const markPressedTrigger = React.useCallback((el: Element | null) => {
    suppressedElRef.current = el;
  }, []);

  const isHoverSuppressed = React.useCallback(
    (trigger: Element | undefined, event: Event | undefined): boolean => {
      const suppressed = suppressedElRef.current;
      if (!suppressed || !trigger || suppressed !== trigger) return false;
      if (event && 'clientX' in event && 'clientY' in event) {
        const me = event as MouseEvent;
        if (!isPointerInsideElement(suppressed, me.clientX, me.clientY)) {
          suppressedElRef.current = null;
          return false;
        }
      }
      return true;
    },
    []
  );

  return { markPressedTrigger, isHoverSuppressed };
}

function TooltipProvider({
  delay = TOOLTIP_OPEN_DELAY_MS,
  closeDelay = TOOLTIP_CLOSE_DELAY_MS,
  timeout = TOOLTIP_SKIP_DELAY_MS,
  ...props
}: TooltipPrimitive.Provider.Props) {
  return (
    <TooltipPrimitive.Provider
      data-slot="tooltip-provider"
      delay={delay}
      closeDelay={closeDelay}
      timeout={timeout}
      {...props}
    />
  );
}

function Tooltip({
  open: openProp,
  defaultOpen = false,
  onOpenChange,
  disableHoverablePopup = true,
  shouldOpen,
  ...props
}: TooltipPrimitive.Root.Props & {
  shouldOpen?: () => boolean;
}) {
  const popupId = React.useId();
  const [uncontrolledOpen, setUncontrolledOpen] = React.useState(defaultOpen);
  const isControlled = openProp !== undefined;
  const open = isControlled ? openProp : uncontrolledOpen;
  const activeTriggerElRef = React.useRef<Element | null>(null);
  const { markPressedTrigger, isHoverSuppressed } = usePressedTriggerSuppression();

  const handleOpenChange = React.useCallback(
    (nextOpen: boolean, eventDetails: TooltipPrimitive.Root.ChangeEventDetails) => {
      if (
        nextOpen &&
        eventDetails.reason === 'trigger-hover' &&
        isHoverSuppressed(eventDetails.trigger, eventDetails.event)
      ) {
        // Ignore synthetic mouseenter re-fires (e.g. after View Transition unmount) before real pointer exit.
        eventDetails.cancel();
        return;
      }
      if (
        !nextOpen &&
        (eventDetails.reason === 'trigger-press' || eventDetails.reason === 'escape-key')
      ) {
        const dismissedTrigger = eventDetails.trigger ?? activeTriggerElRef.current;
        if (dismissedTrigger) {
          markPressedTrigger(dismissedTrigger);
        }
      }
      if (nextOpen && shouldOpen && !shouldOpen()) {
        eventDetails.cancel();
        return;
      }
      if (nextOpen && eventDetails.trigger) {
        activeTriggerElRef.current = eventDetails.trigger;
      }
      onOpenChange?.(nextOpen, eventDetails);
      if (!eventDetails.isCanceled && !isControlled) {
        setUncontrolledOpen(nextOpen);
      }
    },
    [isControlled, isHoverSuppressed, markPressedTrigger, onOpenChange, shouldOpen]
  );

  const setOpen = React.useCallback(
    (next: boolean) => {
      if (!isControlled) {
        setUncontrolledOpen(next);
      }
    },
    [isControlled]
  );

  const ctx = React.useMemo(
    () => ({ popupId, open, setOpen, markPressedTrigger }),
    [popupId, open, setOpen, markPressedTrigger]
  );

  return (
    <TooltipItemContext.Provider value={ctx}>
      <TooltipPrimitive.Root
        data-slot="tooltip"
        open={open}
        disableHoverablePopup={disableHoverablePopup}
        onOpenChange={handleOpenChange}
        {...props}
      />
    </TooltipItemContext.Provider>
  );
}

function TooltipTrigger({
  touchBehavior = 'long-press',
  'aria-describedby': ariaDescribedByProp,
  onPointerDown,
  ...props
}: TooltipPrimitive.Trigger.Props & {
  touchBehavior?: TooltipTouchBehavior;
}) {
  const itemCtx = React.useContext(TooltipItemContext);
  const handleOpen = React.useCallback(() => {
    itemCtx?.setOpen(true);
  }, [itemCtx]);
  const handleSetOpen = React.useCallback(
    (next: boolean) => {
      itemCtx?.setOpen(next);
    },
    [itemCtx]
  );

  const touchHandlers = useTouchTooltipHandlers({
    touchBehavior,
    isOpen: Boolean(itemCtx?.open),
    onOpen: handleOpen,
    onSetOpen: handleSetOpen,
  });

  const renderElement = React.isValidElement(props.render)
    ? (props.render as React.ReactElement<Record<string, unknown>>)
    : null;
  const existingDescribedBy = ariaDescribedByProp ?? renderElement?.props['aria-describedby'];
  const ariaDescribedBy = mergeAriaDescribedBy(
    existingDescribedBy,
    itemCtx?.open ? itemCtx.popupId : undefined
  );

  return (
    <TooltipPrimitive.Trigger
      data-slot="tooltip-trigger"
      aria-describedby={ariaDescribedBy}
      {...touchHandlers}
      {...props}
      onPointerDown={(event) => {
        if (event.pointerType !== 'touch') {
          itemCtx?.markPressedTrigger(event.currentTarget);
        }
        touchHandlers.onPointerDown?.(event);
        onPointerDown?.(event);
      }}
    />
  );
}

function TooltipContent({
  className,
  side = 'top',
  sideOffset = 4,
  align = 'center',
  alignOffset = 0,
  id,
  children,
  ...props
}: TooltipPrimitive.Popup.Props &
  Pick<TooltipPrimitive.Positioner.Props, 'align' | 'alignOffset' | 'side' | 'sideOffset'>) {
  const itemCtx = React.useContext(TooltipItemContext);

  return (
    <TooltipPrimitive.Portal>
      <TooltipPrimitive.Positioner
        align={align}
        alignOffset={alignOffset}
        side={side}
        sideOffset={sideOffset}
        collisionPadding={16}
        className="pointer-events-none isolate z-(--z-popover)"
      >
        <TooltipPrimitive.Popup
          id={id ?? itemCtx?.popupId}
          role={itemCtx ? (itemCtx.open ? 'tooltip' : undefined) : 'tooltip'}
          data-slot="tooltip-content"
          className={cn(TOOLTIP_POPUP_CLASS, className)}
          {...props}
        >
          {children}
          <TooltipPrimitive.Arrow className={TOOLTIP_ARROW_CLASS} />
        </TooltipPrimitive.Popup>
      </TooltipPrimitive.Positioner>
    </TooltipPrimitive.Portal>
  );
}

interface TooltipGroupPayload {
  content: React.ReactNode;
  side?: TooltipSide;
  align?: TooltipAlign;
  sideOffset?: TooltipSideOffset;
}

interface TooltipGroupContextValue {
  handle: TooltipPrimitive.Handle<TooltipGroupPayload>;
  groupId: string;
  popupId: string;
  open: boolean;
  activeTriggerId: string | null;
  openGuardsRef: React.MutableRefObject<Map<string, () => boolean>>;
  closeFromBridgeLeave: () => void;
  markPressedTrigger: (el: Element | null) => void;
}

const TooltipGroupContext = React.createContext<TooltipGroupContextValue | null>(null);

function TooltipGroup({
  side = 'top',
  sideOffset = 4,
  align = 'center',
  tight = false,
  className,
  children,
}: {
  side?: TooltipSide;
  sideOffset?: TooltipSideOffset;
  align?: TooltipAlign;
  tight?: boolean;
  className?: string;
  children: React.ReactNode;
}) {
  const handle = React.useMemo(() => TooltipPrimitive.createHandle<TooltipGroupPayload>(), []);
  const groupId = React.useId();
  const popupId = React.useId();
  const containerRef = React.useRef<HTMLDivElement | null>(null);
  const openRef = React.useRef(false);
  const lastOpenReasonRef = React.useRef<string | null>(null);
  const activeTriggerElRef = React.useRef<Element | null>(null);
  const openGuardsRef = React.useRef<Map<string, () => boolean>>(new Map());

  const [open, setOpen] = React.useState(false);
  const [activeTriggerId, setActiveTriggerId] = React.useState<string | null>(null);
  const { markPressedTrigger, isHoverSuppressed } = usePressedTriggerSuppression();

  const handleOpenChange = React.useCallback(
    (nextOpen: boolean, eventDetails: TooltipPrimitive.Root.ChangeEventDetails) => {
      if (nextOpen) {
        if (
          eventDetails.reason === 'trigger-hover' &&
          isHoverSuppressed(eventDetails.trigger, eventDetails.event)
        ) {
          eventDetails.cancel();
          return;
        }
        const triggerId = eventDetails.trigger?.id ?? null;
        const guard = triggerId ? openGuardsRef.current.get(triggerId) : undefined;
        if (guard && !guard()) {
          eventDetails.cancel();
          return;
        }
        openRef.current = true;
        lastOpenReasonRef.current = eventDetails.reason;
        activeTriggerElRef.current = eventDetails.trigger ?? null;
        setOpen(true);
        setActiveTriggerId(triggerId);
        return;
      }

      if (eventDetails.reason === 'trigger-press' || eventDetails.reason === 'escape-key') {
        const dismissedTrigger = eventDetails.trigger ?? activeTriggerElRef.current;
        if (dismissedTrigger) {
          markPressedTrigger(dismissedTrigger);
        }
      }

      if (eventDetails.reason === 'trigger-hover' && openRef.current) {
        const related = (eventDetails.event as MouseEvent | undefined)
          ?.relatedTarget as Node | null;
        const insideTightContainer =
          tight && related != null && Boolean(containerRef.current?.contains(related));
        const insideBridgeStrip =
          related instanceof Element &&
          Boolean(related.closest(`[data-tooltip-bridge="${groupId}"]`));
        if (insideTightContainer || insideBridgeStrip) {
          // Keep the shared label mounted while crossing gaps inside the same toolbar strip.
          eventDetails.cancel();
          return;
        }
      }

      openRef.current = false;
      lastOpenReasonRef.current = null;
      setOpen(false);
      setActiveTriggerId(null);
    },
    [groupId, isHoverSuppressed, markPressedTrigger, tight]
  );

  const closeFromBridgeLeave = React.useCallback(() => {
    if (openRef.current && lastOpenReasonRef.current === 'trigger-hover') {
      handle.close();
    }
  }, [handle]);

  const ctx = React.useMemo<TooltipGroupContextValue>(
    () => ({
      handle,
      groupId,
      popupId,
      open,
      activeTriggerId,
      openGuardsRef,
      closeFromBridgeLeave,
      markPressedTrigger,
    }),
    [handle, groupId, popupId, open, activeTriggerId, closeFromBridgeLeave, markPressedTrigger]
  );

  return (
    <TooltipGroupContext.Provider value={ctx}>
      {tight || className ? (
        <div
          ref={containerRef}
          data-slot="tooltip-group"
          data-tooltip-bridge={tight ? groupId : undefined}
          className={className}
          onPointerLeave={tight ? closeFromBridgeLeave : undefined}
        >
          {children}
        </div>
      ) : (
        children
      )}
      <TooltipPrimitive.Root
        data-slot="tooltip-group-root"
        handle={handle}
        disableHoverablePopup
        onOpenChange={handleOpenChange}
      >
        {({ payload }) => (
          <TooltipPrimitive.Portal>
            <TooltipPrimitive.Positioner
              align={payload?.align ?? align}
              side={payload?.side ?? side}
              sideOffset={payload?.sideOffset ?? sideOffset}
              collisionPadding={16}
              className="pointer-events-none isolate z-(--z-popover) transition-[transform] duration-[140ms] ease-out data-instant:transition-none motion-reduce:transition-none"
            >
              <TooltipPrimitive.Popup
                id={popupId}
                role={open ? 'tooltip' : undefined}
                data-slot="tooltip-content"
                className={TOOLTIP_POPUP_CLASS}
              >
                {payload?.content}
                <TooltipPrimitive.Arrow className={TOOLTIP_ARROW_CLASS} />
              </TooltipPrimitive.Popup>
            </TooltipPrimitive.Positioner>
          </TooltipPrimitive.Portal>
        )}
      </TooltipPrimitive.Root>
    </TooltipGroupContext.Provider>
  );
}

function TooltipGroupStrip({ className, children, ...props }: React.ComponentProps<'div'>) {
  const group = React.useContext(TooltipGroupContext);
  return (
    <div
      data-slot="tooltip-group-strip"
      data-tooltip-bridge={group?.groupId}
      className={className}
      onPointerLeave={(event) => {
        props.onPointerLeave?.(event);
        group?.closeFromBridgeLeave();
      }}
      {...props}
    >
      {children}
    </div>
  );
}

function TooltipLabel({
  content,
  side,
  align,
  sideOffset,
  disabled = false,
  touchBehavior = 'long-press',
  shouldOpen,
  children,
}: {
  content: React.ReactNode;
  side?: TooltipSide;
  align?: TooltipAlign;
  sideOffset?: TooltipSideOffset;
  disabled?: boolean;
  touchBehavior?: TooltipTouchBehavior;
  shouldOpen?: () => boolean;
  children: React.ReactElement;
}) {
  const group = React.useContext(TooltipGroupContext);
  const generatedId = React.useId();
  const childProps = children.props as Record<string, unknown>;
  const childId = typeof childProps.id === 'string' ? childProps.id : undefined;
  const triggerId = childId ?? generatedId;

  React.useEffect(() => {
    if (!group || !shouldOpen) return;
    const guards = group.openGuardsRef.current;
    guards.set(triggerId, shouldOpen);
    return () => {
      guards.delete(triggerId);
    };
  }, [group, shouldOpen, triggerId]);

  const payload = React.useMemo<TooltipGroupPayload>(
    () => ({ content, side, align, sideOffset }),
    [content, side, align, sideOffset]
  );

  const handleOpenGroup = React.useCallback(() => {
    if (shouldOpen && !shouldOpen()) return;
    group?.handle.open(triggerId);
  }, [group, shouldOpen, triggerId]);

  const handleSetOpenGroup = React.useCallback(
    (next: boolean) => {
      if (!group) return;
      if (!next) {
        group.handle.close();
        return;
      }
      if (shouldOpen && !shouldOpen()) return;
      group.handle.open(triggerId);
    },
    [group, shouldOpen, triggerId]
  );

  const groupTouchHandlers = useTouchTooltipHandlers({
    touchBehavior,
    isOpen: Boolean(group && group.open && group.activeTriggerId === triggerId),
    onOpen: handleOpenGroup,
    onSetOpen: handleSetOpenGroup,
  });

  if (disabled || content === null || content === undefined || content === '') {
    return children;
  }

  if (group) {
    const isActive = group.open && group.activeTriggerId === triggerId;
    const ariaDescribedBy = mergeAriaDescribedBy(
      childProps['aria-describedby'],
      isActive ? group.popupId : undefined
    );

    return (
      <TooltipPrimitive.Trigger
        id={triggerId}
        handle={group.handle}
        payload={payload}
        aria-describedby={ariaDescribedBy}
        render={children}
        {...groupTouchHandlers}
        onPointerDown={(event) => {
          if (event.pointerType !== 'touch') {
            group.markPressedTrigger(event.currentTarget);
          }
          groupTouchHandlers.onPointerDown?.(event);
        }}
      />
    );
  }

  return (
    <Tooltip shouldOpen={shouldOpen}>
      <TooltipTrigger touchBehavior={touchBehavior} render={children} />
      <TooltipContent side={side ?? 'top'} align={align ?? 'center'} sideOffset={sideOffset ?? 4}>
        {content}
      </TooltipContent>
    </Tooltip>
  );
}

function TruncatedTooltip<
  T extends 'span' | 'div' | 'dd' | 'li' | 'h1' | 'h2' | 'h3' | 'p' = 'span',
>({
  as,
  content,
  side = 'top',
  align = 'center',
  sideOffset = 4,
  focusable = true,
  className,
  children,
  ...rest
}: {
  as?: T;
  content?: React.ReactNode;
  side?: TooltipSide;
  align?: TooltipAlign;
  sideOffset?: TooltipSideOffset;
  focusable?: boolean;
  className?: string;
  children: React.ReactNode;
} & Omit<React.ComponentPropsWithoutRef<T>, 'as' | 'content' | 'children' | 'className'>) {
  const Tag = (as ?? 'span') as React.ElementType;
  const elRef = React.useRef<HTMLElement | null>(null);
  const [truncated, setTruncated] = React.useState(false);

  const checkTruncated = React.useCallback(() => {
    const el = elRef.current;
    if (!el) return false;
    return el.scrollWidth > el.clientWidth + 1;
  }, []);

  React.useEffect(() => {
    const update = () => setTruncated(checkTruncated());
    update();
    const el = elRef.current;
    let ro: ResizeObserver | null = null;
    if (el && typeof ResizeObserver !== 'undefined') {
      ro = new ResizeObserver(update);
      ro.observe(el);
    }
    window.addEventListener('resize', update, { passive: true });
    return () => {
      ro?.disconnect();
      window.removeEventListener('resize', update);
    };
  }, [checkTruncated, content, children]);

  const tooltipText = content ?? children;

  const element = (
    <Tag
      ref={elRef}
      tabIndex={focusable && truncated ? 0 : undefined}
      className={cn(
        'min-w-0 truncate',
        focusable &&
          truncated &&
          'rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50',
        className
      )}
      {...rest}
    >
      {children}
    </Tag>
  );

  if (tooltipText === null || tooltipText === undefined || tooltipText === '') {
    return element;
  }

  return (
    <TooltipLabel
      content={tooltipText}
      side={side}
      align={align}
      sideOffset={sideOffset}
      touchBehavior={focusable ? 'tap' : 'none'}
      shouldOpen={checkTruncated}
    >
      {element}
    </TooltipLabel>
  );
}

function DisabledTooltipWrapper({
  reason,
  side = 'top',
  align = 'center',
  sideOffset = 4,
  className,
  children,
}: {
  reason?: React.ReactNode;
  side?: TooltipSide;
  align?: TooltipAlign;
  sideOffset?: TooltipSideOffset;
  className?: string;
  children: React.ReactElement;
}) {
  if (!reason) {
    return children;
  }

  return (
    <TooltipLabel
      content={reason}
      side={side}
      align={align}
      sideOffset={sideOffset}
      touchBehavior="tap"
    >
      <span
        tabIndex={0}
        data-slot="disabled-tooltip-wrapper"
        className={cn(
          'inline-flex rounded-md outline-none focus-visible:ring-1 focus-visible:ring-ring/50 [&>:disabled]:pointer-events-none',
          className
        )}
      >
        {children}
      </span>
    </TooltipLabel>
  );
}

export {
  Tooltip,
  TooltipTrigger,
  TooltipContent,
  TooltipProvider,
  TooltipGroup,
  TooltipGroupStrip,
  TooltipLabel,
  TruncatedTooltip,
  DisabledTooltipWrapper,
};
