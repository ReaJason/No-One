import * as React from 'react';
import { createPortal } from 'react-dom';
import { cn } from 'cn';

interface FloatingContextMenuProps {
  open: boolean;
  x: number;
  y: number;
  onClose: () => void;
  className?: string;
  testId?: string;
  children: React.ReactNode;
}

const VIEWPORT_MARGIN_PX = 16;

// Coordinate-anchored context menu with viewport flip/clamping and arrow-key roving focus.
function FloatingContextMenu({
  open,
  x,
  y,
  onClose,
  className,
  testId,
  children,
}: FloatingContextMenuProps) {
  const menuRef = React.useRef<HTMLDivElement | null>(null);
  const [coords, setCoords] = React.useState<{ left: number; top: number }>({ left: x, top: y });

  React.useLayoutEffect(() => {
    if (!open) return;
    const el = menuRef.current;
    if (!el || typeof window === 'undefined') {
      setCoords({ left: x, top: y });
      return;
    }
    const rect = el.getBoundingClientRect();
    const maxLeft = Math.max(
      VIEWPORT_MARGIN_PX,
      window.innerWidth - rect.width - VIEWPORT_MARGIN_PX
    );
    const maxTop = Math.max(
      VIEWPORT_MARGIN_PX,
      window.innerHeight - rect.height - VIEWPORT_MARGIN_PX
    );
    const flippedLeft =
      x + rect.width > window.innerWidth - VIEWPORT_MARGIN_PX ? x - rect.width : x;
    const flippedTop =
      y + rect.height > window.innerHeight - VIEWPORT_MARGIN_PX ? y - rect.height : y;
    setCoords({
      left: Math.min(maxLeft, Math.max(VIEWPORT_MARGIN_PX, flippedLeft)),
      top: Math.min(maxTop, Math.max(VIEWPORT_MARGIN_PX, flippedTop)),
    });
  }, [open, x, y]);

  React.useEffect(() => {
    if (!open) return;
    const el = menuRef.current;
    const firstItem = el?.querySelector<HTMLElement>('[role="menuitem"]:not([disabled])');
    firstItem?.focus();

    const onPointerDown = (event: PointerEvent) => {
      if (menuRef.current && !menuRef.current.contains(event.target as Node)) {
        onClose();
      }
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        onClose();
        return;
      }
      if (!menuRef.current) return;
      const items = Array.from(
        menuRef.current.querySelectorAll<HTMLElement>('[role="menuitem"]:not([disabled])')
      );
      if (items.length === 0) return;
      const currentIdx = items.indexOf(document.activeElement as HTMLElement);
      if (event.key === 'ArrowDown') {
        event.preventDefault();
        items[(currentIdx + 1) % items.length]?.focus();
      } else if (event.key === 'ArrowUp') {
        event.preventDefault();
        items[(currentIdx - 1 + items.length) % items.length]?.focus();
      } else if (event.key === 'Home') {
        event.preventDefault();
        items[0]?.focus();
      } else if (event.key === 'End') {
        event.preventDefault();
        items[items.length - 1]?.focus();
      }
    };
    const onScrollOrResize = () => onClose();

    window.addEventListener('pointerdown', onPointerDown, true);
    window.addEventListener('keydown', onKeyDown, true);
    window.addEventListener('resize', onScrollOrResize);
    return () => {
      window.removeEventListener('pointerdown', onPointerDown, true);
      window.removeEventListener('keydown', onKeyDown, true);
      window.removeEventListener('resize', onScrollOrResize);
    };
  }, [open, onClose]);

  if (!open || typeof document === 'undefined') return null;

  return createPortal(
    <div
      ref={menuRef}
      role="menu"
      data-slot="floating-context-menu"
      data-testid={testId}
      style={{ left: coords.left, top: coords.top }}
      onClick={(e) => e.stopPropagation()}
      onContextMenu={(e) => e.preventDefault()}
      className={cn(
        'fixed z-(--z-popover) min-w-44 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg outline-none',
        className
      )}
    >
      {children}
    </div>,
    document.body
  );
}

function FloatingContextMenuItem({
  className,
  variant = 'default',
  ...props
}: React.ComponentProps<'button'> & {
  variant?: 'default' | 'destructive';
}) {
  return (
    <button
      type="button"
      role="menuitem"
      data-slot="floating-context-menu-item"
      data-variant={variant}
      className={cn(
        "flex w-full cursor-pointer items-center gap-2 rounded-md px-2 py-2 text-left text-xs transition-colors outline-none hover:bg-accent hover:text-accent-foreground focus-visible:bg-accent focus-visible:text-accent-foreground disabled:pointer-events-none disabled:opacity-50 data-[variant=destructive]:text-destructive data-[variant=destructive]:hover:bg-destructive/10 data-[variant=destructive]:focus-visible:bg-destructive/10 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
        className
      )}
      {...props}
    />
  );
}

function FloatingContextMenuSeparator({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      role="separator"
      data-slot="floating-context-menu-separator"
      className={cn('-mx-1 my-1 h-px bg-border', className)}
      {...props}
    />
  );
}

export { FloatingContextMenu, FloatingContextMenuItem, FloatingContextMenuSeparator };
