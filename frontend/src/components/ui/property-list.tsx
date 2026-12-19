import type { ComponentProps, ReactNode } from 'react';
import { cn } from 'cn';

export function PropertyList({ className, ...props }: ComponentProps<'dl'>) {
  return <dl className={cn('grid grid-cols-1 gap-x-6 gap-y-3', className)} {...props} />;
}

interface PropertyItemProps extends Omit<ComponentProps<'div'>, 'children'> {
  label: ReactNode;
  children: ReactNode;
  wide?: boolean;
  stacked?: boolean;
  labelClassName?: string;
  valueClassName?: string;
}

export function PropertyItem({
  label,
  children,
  wide = false,
  stacked = false,
  className,
  labelClassName,
  valueClassName,
  ...props
}: PropertyItemProps) {
  return (
    <div
      className={cn(
        'grid min-w-0 grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)] items-baseline gap-x-3',
        wide && 'col-span-full',
        stacked && 'grid-cols-1 gap-y-1',
        className
      )}
      {...props}
    >
      <dt className={cn('min-w-0 text-xs text-muted-foreground', labelClassName)}>{label}</dt>
      <dd className={cn('min-w-0 text-xs text-foreground', valueClassName)}>{children}</dd>
    </div>
  );
}
