import * as React from 'react';
import { Input as InputPrimitive } from '@base-ui/react/input';
import { cn } from 'cn';

import { useFieldControl } from '@/components/ui/field';

interface InputProps extends Omit<React.ComponentProps<'input'>, 'size'> {
  size?: 'sm' | 'default' | number;
}

function Input({
  className,
  type,
  size = 'sm',
  id,
  'aria-describedby': ariaDescribedBy,
  ...props
}: InputProps) {
  const { id: resolvedId, describedBy } = useFieldControl({
    id,
    describedBy: ariaDescribedBy,
    mode: 'htmlFor',
  });
  const nativeSize = typeof size === 'number' ? size : undefined;
  return (
    <InputPrimitive
      id={resolvedId}
      type={type}
      size={nativeSize}
      data-slot="input"
      aria-describedby={describedBy}
      className={cn(
        'w-full min-w-0 rounded-md border border-input bg-transparent px-3 text-xs transition-colors outline-none file:inline-flex file:h-full file:items-center file:border-0 file:bg-transparent file:text-xs file:font-medium file:text-foreground placeholder:text-muted-foreground focus-visible:border-ring focus-visible:ring-1 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:cursor-not-allowed disabled:bg-input/50 disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-1 aria-invalid:ring-destructive/20 md:text-xs dark:bg-input/30 dark:disabled:bg-input/80 dark:aria-invalid:border-destructive/50 dark:aria-invalid:ring-destructive/40',
        type === 'file' ? 'py-0' : 'py-1',
        size === 'sm' ? 'h-7' : 'h-8',
        className
      )}
      {...props}
    />
  );
}

export { Input };
