import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from 'cn';

import { applyZhHeadingBreaks } from '@/components/ui/zh-heading-text';

const cardVariants = cva('flex flex-col border border-border text-card-foreground', {
  variants: {
    size: {
      default: 'gap-3 rounded-3xl p-4',
      sm: 'gap-2 rounded-2xl p-3',
    },
    variant: {
      default: 'bg-card',
      subtle: 'bg-muted/25',
      interactive:
        'bg-card transition-colors hover:border-foreground/25 hover:bg-muted/20 focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/50',
    },
  },
  defaultVariants: {
    size: 'default',
    variant: 'default',
  },
});

function Card({
  className,
  size = 'default',
  variant = 'default',
  ...props
}: React.ComponentProps<'div'> & VariantProps<typeof cardVariants>) {
  return (
    <div
      data-slot="card"
      data-size={size}
      data-variant={variant}
      className={cn(cardVariants({ size, variant }), className)}
      {...props}
    />
  );
}

function CardHeader({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-header"
      className={cn(
        'grid auto-rows-min grid-rows-[auto_auto] items-start gap-1 has-data-[slot=card-action]:grid-cols-[1fr_auto]',
        className
      )}
      {...props}
    />
  );
}

function CardTitle({ className, children, ...props }: React.ComponentProps<'div'>) {
  const isFlex = typeof className === 'string' && /\bflex\b/.test(className);
  const { content, segmented } = applyZhHeadingBreaks(children, isFlex);
  return (
    <div
      data-slot="card-title"
      data-zh-breaks={segmented ? 'true' : undefined}
      className={cn('font-heading text-sm leading-snug font-semibold text-foreground', className)}
      {...props}
    >
      {content}
    </div>
  );
}

function CardDescription({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-description"
      className={cn('text-xs/relaxed text-muted-foreground', className)}
      {...props}
    />
  );
}

function CardAction({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-action"
      className={cn('col-start-2 row-span-2 row-start-1 self-start justify-self-end', className)}
      {...props}
    />
  );
}

function CardContent({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card-content" className={cn('min-w-0', className)} {...props} />;
}

function CardFooter({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="card-footer"
      className={cn('flex items-center justify-end gap-2', className)}
      {...props}
    />
  );
}

export {
  Card,
  CardHeader,
  CardFooter,
  CardTitle,
  CardAction,
  CardDescription,
  CardContent,
  cardVariants,
};
