import { Checkbox as CheckboxPrimitive } from '@base-ui/react/checkbox';
import { cn } from 'cn';
import { HugeiconsIcon } from '@hugeicons/react';
import { MinusSignIcon, Tick02Icon } from '@hugeicons/core-free-icons';

import { useFieldControl } from '@/components/ui/field';

function Checkbox({
  className,
  id,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  ...props
}: CheckboxPrimitive.Root.Props) {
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
    <CheckboxPrimitive.Root
      id={resolvedId}
      data-slot="checkbox"
      aria-label={ariaLabel}
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      className={cn(
        'group/checkbox peer relative flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-xs border border-control-border transition-colors focus-ring focus-visible:border-ring group-has-disabled/field:opacity-50 group-has-[:focus-visible]/field-label:focus-ring-none group-has-[:focus-visible]/field-label:not-data-checked:border-control-border after:absolute after:-inset-x-3 after:-inset-y-2 disabled:cursor-not-allowed disabled:opacity-50 data-disabled:cursor-not-allowed data-disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-1 aria-invalid:ring-destructive/20 aria-invalid:aria-checked:border-primary dark:bg-input/30 dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40 data-checked:border-primary data-checked:bg-primary data-checked:text-primary-foreground data-indeterminate:border-primary data-indeterminate:bg-primary data-indeterminate:text-primary-foreground group-has-[:focus-visible]/field-label:data-checked:border-primary dark:data-checked:bg-primary dark:data-indeterminate:bg-primary',
        className
      )}
      {...props}
    >
      <CheckboxPrimitive.Indicator
        data-slot="checkbox-indicator"
        className="grid place-content-center text-current transition-none [&>svg]:size-3"
      >
        <HugeiconsIcon
          icon={Tick02Icon}
          strokeWidth={2}
          className="group-data-indeterminate/checkbox:hidden"
        />
        <HugeiconsIcon
          icon={MinusSignIcon}
          strokeWidth={2}
          className="hidden group-data-indeterminate/checkbox:block"
        />
      </CheckboxPrimitive.Indicator>
    </CheckboxPrimitive.Root>
  );
}

export { Checkbox };
