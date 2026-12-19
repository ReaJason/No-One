import type { ComponentProps } from 'react';
import { cn } from 'cn';

export function HairlineList({ className, ...props }: ComponentProps<'div'>) {
  return <div className={cn('flex flex-col divide-y divide-border/70', className)} {...props} />;
}

interface HairlineListItemProps extends ComponentProps<'div'> {
  selected?: boolean;
}

export function HairlineListItem({ selected = false, className, ...props }: HairlineListItemProps) {
  return (
    <div
      data-state={selected ? 'selected' : undefined}
      className={cn('min-w-0', selected && 'bg-muted/60', className)}
      {...props}
    />
  );
}
