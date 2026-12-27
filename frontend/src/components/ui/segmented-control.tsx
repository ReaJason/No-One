import * as React from 'react';
import { Radio as RadioPrimitive } from '@base-ui/react/radio';
import { RadioGroup as RadioGroupPrimitive } from '@base-ui/react/radio-group';
import { Toggle as TogglePrimitive } from '@base-ui/react/toggle';
import { ToggleGroup as ToggleGroupPrimitive } from '@base-ui/react/toggle-group';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from 'cn';

import { useFieldControl } from '@/components/ui/field';

const segmentedControlVariants = cva(
  'inline-flex w-fit max-w-full flex-wrap items-center gap-1 rounded-md bg-muted/70 p-1 text-muted-foreground ring-1 ring-border/60 dark:bg-muted/50',
  {
    variants: {
      size: {
        xs: 'min-h-(--control-h-xs)',
        sm: 'min-h-(--control-h-sm)',
        default: 'min-h-(--control-h-md)',
      },
    },
    defaultVariants: {
      size: 'sm',
    },
  }
);

const segmentedItemVariants = cva(
  "relative inline-flex cursor-pointer items-center justify-center gap-1 rounded-sm font-medium whitespace-nowrap text-muted-foreground transition-colors select-none focus-ring focus-visible:border-ring after:absolute after:-inset-y-2 after:inset-x-0 hover:text-foreground disabled:cursor-not-allowed disabled:opacity-45 data-disabled:cursor-not-allowed data-disabled:opacity-45 [&_svg]:pointer-events-none [&_svg]:shrink-0 [&_svg:not([class*='size-'])]:size-4",
  {
    variants: {
      size: {
        xs: "min-h-[1.25rem] px-2 text-3xs [&_svg:not([class*='size-'])]:size-3",
        sm: 'min-h-(--control-h-xs) px-2 text-2xs',
        default: 'min-h-(--control-h-sm) px-3 py-1 text-xs',
      },
    },
    defaultVariants: {
      size: 'sm',
    },
  }
);

const SegmentedSizeContext = React.createContext<'xs' | 'sm' | 'default'>('sm');

function SegmentedControl<Value extends string = string>({
  className,
  size = 'sm',
  children,
  id,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  ...props
}: RadioGroupPrimitive.Props<Value> & VariantProps<typeof segmentedControlVariants>) {
  const resolvedSize = size ?? 'sm';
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
    <SegmentedSizeContext value={resolvedSize}>
      <RadioGroupPrimitive
        id={resolvedId}
        data-slot="segmented-control"
        data-size={resolvedSize}
        aria-label={ariaLabel}
        aria-labelledby={labelledBy}
        aria-describedby={describedBy}
        className={cn(segmentedControlVariants({ size: resolvedSize }), className)}
        {...props}
      >
        {children}
      </RadioGroupPrimitive>
    </SegmentedSizeContext>
  );
}

function SegmentedControlItem<Value extends string = string>({
  className,
  size,
  render,
  nativeButton = true,
  ...props
}: RadioPrimitive.Root.Props<Value> & VariantProps<typeof segmentedItemVariants>) {
  const ctxSize = React.useContext(SegmentedSizeContext);
  const resolvedSize = size ?? ctxSize;
  return (
    <RadioPrimitive.Root
      data-slot="segmented-control-item"
      data-size={resolvedSize}
      nativeButton={nativeButton}
      render={render ?? <button type="button" />}
      className={cn(
        segmentedItemVariants({ size: resolvedSize }),
        'data-checked:bg-background data-checked:text-foreground data-checked:shadow-xs data-checked:ring-1 data-checked:ring-border dark:data-checked:bg-input/40 dark:data-checked:text-foreground',
        className
      )}
      {...props}
    />
  );
}

function SegmentedToggleGroup<Value extends string = string>({
  className,
  size = 'sm',
  children,
  id,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  ...props
}: ToggleGroupPrimitive.Props<Value> & VariantProps<typeof segmentedControlVariants>) {
  const resolvedSize = size ?? 'sm';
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
    <SegmentedSizeContext value={resolvedSize}>
      <ToggleGroupPrimitive
        id={resolvedId}
        data-slot="segmented-control"
        data-size={resolvedSize}
        aria-label={ariaLabel}
        aria-labelledby={labelledBy}
        aria-describedby={describedBy}
        className={cn(segmentedControlVariants({ size: resolvedSize }), className)}
        {...props}
      >
        {children}
      </ToggleGroupPrimitive>
    </SegmentedSizeContext>
  );
}

function SegmentedToggleItem<Value extends string = string>({
  className,
  size,
  ...props
}: TogglePrimitive.Props<Value> & VariantProps<typeof segmentedItemVariants>) {
  const ctxSize = React.useContext(SegmentedSizeContext);
  const resolvedSize = size ?? ctxSize;
  return (
    <TogglePrimitive
      data-slot="segmented-control-item"
      data-size={resolvedSize}
      className={cn(
        segmentedItemVariants({ size: resolvedSize }),
        'data-pressed:bg-background data-pressed:text-foreground data-pressed:shadow-xs data-pressed:ring-1 data-pressed:ring-border dark:data-pressed:bg-input/40 dark:data-pressed:text-foreground',
        className
      )}
      {...props}
    />
  );
}

export { SegmentedControl, SegmentedControlItem, SegmentedToggleGroup, SegmentedToggleItem };
