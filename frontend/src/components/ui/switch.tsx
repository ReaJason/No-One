import { Switch as SwitchPrimitive } from '@base-ui/react/switch';
import { cn } from 'cn';

import { useFieldDescribedBy } from '@/components/ui/field';

function Switch({
  className,
  'aria-describedby': ariaDescribedBy,
  ...props
}: SwitchPrimitive.Root.Props) {
  const describedBy = useFieldDescribedBy(ariaDescribedBy);
  return (
    <SwitchPrimitive.Root
      data-slot="switch"
      aria-describedby={describedBy}
      className={cn(
        'peer relative inline-flex h-6 w-10 shrink-0 cursor-pointer items-center rounded-full p-1 transition-colors focus-ring before:pointer-events-none before:absolute before:inset-0 before:rounded-full before:border before:border-transparent after:absolute after:-inset-x-1 after:-inset-y-2 disabled:cursor-not-allowed disabled:opacity-50 data-checked:bg-primary data-unchecked:bg-input data-unchecked:before:border-control-border dark:data-unchecked:bg-input/80',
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
