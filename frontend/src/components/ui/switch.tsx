import { Switch as SwitchPrimitive } from '@base-ui/react/switch';
import { cn } from 'cn';

import { useFieldControl } from '@/components/ui/field';

function Switch({
  className,
  id,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  ...props
}: SwitchPrimitive.Root.Props) {
  const {
    id: resolvedId,
    describedBy,
    labelledBy,
  } = useFieldControl({
    id,
    describedBy: ariaDescribedBy,
    ariaLabel,
    ariaLabelledBy,
    mode: 'both',
  });
  return (
    <SwitchPrimitive.Root
      id={resolvedId}
      data-slot="switch"
      aria-label={ariaLabel}
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      className={cn(
        'peer relative inline-flex h-6 w-10 shrink-0 cursor-pointer items-center rounded-full p-1 transition-colors outline-none after:absolute after:-inset-x-1 after:-inset-y-2 focus-visible:ring-2 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 data-checked:bg-primary data-unchecked:bg-input dark:data-unchecked:bg-input/80',
        className
      )}
      {...props}
    >
      <SwitchPrimitive.Thumb
        data-slot="switch-thumb"
        className="pointer-events-none block size-4 rounded-full bg-background shadow-xs ring-0 transition-transform data-checked:translate-x-4 data-unchecked:translate-x-0 dark:data-unchecked:bg-foreground"
      />
    </SwitchPrimitive.Root>
  );
}

export { Switch };
