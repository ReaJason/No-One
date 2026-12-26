import * as React from 'react';
import { Slider as SliderPrimitive } from '@base-ui/react/slider';
import { cn } from 'cn';

import { useFieldDescribedBy } from '@/components/ui/field';

function Slider({
  className,
  'aria-describedby': ariaDescribedBy,
  ...props
}: SliderPrimitive.Root.Props) {
  const describedBy = useFieldDescribedBy(ariaDescribedBy);
  return (
    <SliderPrimitive.Root
      data-slot="slider"
      aria-describedby={describedBy}
      className={cn('relative flex w-full touch-none items-center select-none', className)}
      {...props}
    >
      <SliderPrimitive.Control className="flex min-h-6 w-full items-center py-2.5">
        <SliderPrimitive.Track className="relative h-1 w-full grow rounded-full bg-border">
          <SliderPrimitive.Indicator className="h-full rounded-full bg-primary" />
          <SliderPrimitive.Thumb className="group/thumb flex size-6 min-h-6 min-w-6 cursor-pointer items-center justify-center rounded-full bg-transparent outline-none disabled:pointer-events-none disabled:opacity-50">
            <span
              aria-hidden="true"
              className="block size-4 rounded-full border-2 border-primary bg-background shadow-sm transition-transform group-focus-visible/thumb:ring-2 group-focus-visible/thumb:ring-ring/50"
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
  'aria-describedby': ariaDescribedBy,
  ...props
}: RangeSliderProps) {
  const describedBy = useFieldDescribedBy(ariaDescribedBy);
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
