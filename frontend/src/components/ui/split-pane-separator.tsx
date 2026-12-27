import * as React from 'react';
import { cn } from 'cn';

export interface SplitPaneSeparatorProps extends Omit<
  React.ComponentProps<'div'>,
  'role' | 'aria-orientation' | 'aria-valuemin' | 'aria-valuemax' | 'aria-valuenow'
> {
  orientation: 'vertical' | 'horizontal';
  value: number;
  min: number;
  max: number;
  step?: number;
  resizing?: boolean;
  onValueChange: (nextValue: number) => void;
  onReset?: () => void;
}

function clampSplitValue(value: number, min: number, max: number): number {
  return Math.round(Math.min(max, Math.max(min, value)));
}

function SplitPaneSeparator({
  orientation,
  value,
  min,
  max,
  step = 16,
  resizing = false,
  onValueChange,
  onReset,
  onKeyDown,
  onDoubleClick,
  tabIndex = 0,
  className,
  ...props
}: SplitPaneSeparatorProps) {
  const decreaseKey = orientation === 'vertical' ? 'ArrowLeft' : 'ArrowUp';
  const increaseKey = orientation === 'vertical' ? 'ArrowRight' : 'ArrowDown';

  const handleKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    onKeyDown?.(e);
    if (e.defaultPrevented) return;

    if (e.key === decreaseKey) {
      e.preventDefault();
      onValueChange(clampSplitValue(value - step, min, max));
    } else if (e.key === increaseKey) {
      e.preventDefault();
      onValueChange(clampSplitValue(value + step, min, max));
    } else if (e.key === 'Home' && onReset) {
      e.preventDefault();
      onReset();
    }
  };

  const handleDoubleClick = (e: React.MouseEvent<HTMLDivElement>) => {
    onDoubleClick?.(e);
    if (!e.defaultPrevented) {
      onReset?.();
    }
  };

  return (
    <div
      data-slot="split-pane-separator"
      data-orientation={orientation}
      data-resizing={resizing ? 'true' : undefined}
      role="separator"
      aria-orientation={orientation}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-valuenow={Math.round(value)}
      tabIndex={tabIndex}
      onKeyDown={handleKeyDown}
      onDoubleClick={handleDoubleClick}
      className={cn(
        'relative outline-none focus-visible:z-10 focus-visible:bg-primary focus-visible:ring-2 focus-visible:ring-ring',
        orientation === 'vertical' ? 'cursor-col-resize' : 'cursor-row-resize',
        className
      )}
      {...props}
    />
  );
}

export { SplitPaneSeparator, clampSplitValue };
