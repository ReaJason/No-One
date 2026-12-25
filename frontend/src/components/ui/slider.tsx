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
      <SliderPrimitive.Control className="flex w-full items-center py-2">
        <SliderPrimitive.Track className="relative h-1 w-full grow overflow-hidden rounded-full bg-border">
          <SliderPrimitive.Indicator className="h-full rounded-full bg-primary" />
          <SliderPrimitive.Thumb className="block size-4 rounded-full border-2 border-primary bg-background shadow-sm transition-transform outline-none focus-visible:ring-2 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-50" />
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
        className={cn('noone-range w-full', className)}
        {...props}
      />
    </div>
  );
}

export { Slider, RangeSlider };
