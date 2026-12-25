import * as React from 'react';
import { Toggle as TogglePrimitive } from '@base-ui/react/toggle';
import { ToggleGroup as ToggleGroupPrimitive } from '@base-ui/react/toggle-group';
import { type VariantProps } from 'class-variance-authority';
import { cn } from 'cn';

import { useFieldDescribedBy } from '@/components/ui/field';
import { toggleVariants } from '@/components/ui/toggle';

const ToggleGroupContext = React.createContext<VariantProps<typeof toggleVariants>>({
  size: 'default',
  variant: 'default',
});

function ToggleGroup<Value extends string = string>({
  className,
  variant = 'default',
  size = 'default',
  children,
  'aria-describedby': ariaDescribedBy,
  ...props
}: ToggleGroupPrimitive.Props<Value> & VariantProps<typeof toggleVariants>) {
  const describedBy = useFieldDescribedBy(ariaDescribedBy);
  const ctxValue = React.useMemo(() => ({ variant, size }), [variant, size]);

  return (
    <ToggleGroupContext.Provider value={ctxValue}>
      <ToggleGroupPrimitive
        data-slot="toggle-group"
        data-variant={variant}
        data-size={size}
        aria-describedby={describedBy}
        className={cn(
          'inline-flex w-fit items-center gap-1 rounded-md bg-muted/60 p-1 ring-1 ring-border/60',
          className
        )}
        {...props}
      >
        {children}
      </ToggleGroupPrimitive>
    </ToggleGroupContext.Provider>
  );
}

function ToggleGroupItem<Value extends string = string>({
  className,
  variant,
  size,
  ...props
}: TogglePrimitive.Props<Value> & VariantProps<typeof toggleVariants>) {
  const context = React.useContext(ToggleGroupContext);
  const resolvedVariant = variant ?? context.variant;
  const resolvedSize = size ?? context.size;

  return (
    <TogglePrimitive
      data-slot="toggle-group-item"
      data-variant={resolvedVariant}
      data-size={resolvedSize}
      className={cn(
        toggleVariants({ variant: resolvedVariant, size: resolvedSize }),
        'rounded-sm',
        className
      )}
      {...props}
    />
  );
}

export { ToggleGroup, ToggleGroupItem };
