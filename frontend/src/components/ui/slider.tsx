import * as React from 'react';
import { Slider as SliderPrimitive } from '@base-ui/react/slider';
import { cn } from 'cn';

import { useFieldControl } from '@/components/ui/field';

function Slider({
  className,
  id,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  ...props
}: SliderPrimitive.Root.Props) {
  const {
    id: resolvedId,
    describedBy,
    labelledBy,
  } = useFieldControl({
    id,
    describedBy: ariaDescribedBy,
    ariaLabel,
    ariaLabelledBy,
    mode: 'aria-labelledby',
  });
  return (
    <SliderPrimitive.Root
      id={resolvedId}
      data-slot="slider"
      aria-label={ariaLabel}
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      className={cn('relative flex w-full touch-none items-center select-none', className)}
      {...props}
    >
      <SliderPrimitive.Control className="flex min-h-6 w-full items-center py-2">
        <SliderPrimitive.Track className="relative h-1 w-full grow rounded-full bg-border">
          <SliderPrimitive.Indicator className="h-full rounded-full bg-primary" />
          <SliderPrimitive.Thumb className="flex size-6 min-h-6 min-w-6 cursor-pointer items-center justify-center rounded-full bg-transparent focus-ring disabled:pointer-events-none disabled:opacity-50">
            <span
              aria-hidden="true"
              className="block size-4 rounded-full border-2 border-primary bg-background shadow-sm transition-transform"
            />
          </SliderPrimitive.Thumb>
        </SliderPrimitive.Track>
      </SliderPrimitive.Control>
    </SliderPrimitive.Root>
  );
}

interface RangeSliderProps extends Omit<React.ComponentProps<'input'>, 'type'> {
  wrapperClassName?: string;
}

// Wraps native <input type="range"> so keyboard stepping and Playwright range fill stay native.
function RangeSlider({
  className,
  wrapperClassName,
  min = 0,
  max = 100,
  value,
  style,
  id,
  'aria-describedby': ariaDescribedBy,
  ...props
}: RangeSliderProps) {
  const { id: resolvedId, describedBy } = useFieldControl({
    id,
    describedBy: ariaDescribedBy,
    mode: 'htmlFor',
  });
  const numMin = Number(min);
  const numMax = Number(max);
  const numVal = Number(value ?? numMin);
  const pct =
    numMax > numMin ? Math.min(100, Math.max(0, ((numVal - numMin) / (numMax - numMin)) * 100)) : 0;

  return (
    <div
      data-slot="range-slider"
      className={cn('relative flex h-6 w-full items-center', wrapperClassName)}
    >
      <input
        id={resolvedId}
        type="range"
        min={min}
        max={max}
        value={value}
        aria-describedby={describedBy}
        style={{ '--range-fill': `${pct}%`, ...style } as React.CSSProperties}
        className={cn('noone-range h-6 min-h-6 w-full', className)}
        {...props}
      />
    </div>
  );
}

export { Slider, RangeSlider };
