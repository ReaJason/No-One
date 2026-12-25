import * as React from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from 'cn';

import { applyZhHeadingBreaks } from '@/components/ui/zh-heading-text';

const alertVariants = cva(
  "group/alert relative grid w-full gap-1 rounded-xl border p-4 text-left text-xs has-data-[slot=alert-action]:grid-cols-[1fr_auto] has-data-[slot=alert-action]:gap-x-3 has-[>svg]:grid-cols-[auto_1fr] has-[>svg]:gap-x-2 has-[>svg]:has-data-[slot=alert-action]:grid-cols-[auto_1fr_auto] *:[svg]:row-span-2 *:[svg]:translate-y-0 *:[svg]:text-current *:[svg:not([class*='size-'])]:size-4",
  {
    variants: {
      variant: {
        default: 'bg-card text-card-foreground',
        destructive:
          'border-status-danger-border bg-status-danger-subtle text-status-danger-fg *:data-[slot=alert-description]:text-status-danger-fg/90 *:[svg]:text-current',
        warning:
          'border-status-warn-border bg-status-warn-subtle text-status-warn-fg *:data-[slot=alert-description]:text-status-warn-fg/90 *:[svg]:text-current',
        success:
          'border-status-ok-border bg-status-ok-subtle text-status-ok-fg *:data-[slot=alert-description]:text-status-ok-fg/90 *:[svg]:text-current',
        info: 'border-status-info-border bg-status-info-subtle text-status-info-fg *:data-[slot=alert-description]:text-status-info-fg/90 *:[svg]:text-current',
      },
    },
    defaultVariants: {
      variant: 'default',
    },
  }
);

function Alert({
  className,
  variant,
  role,
  ...props
}: React.ComponentProps<'div'> & VariantProps<typeof alertVariants>) {
  const resolvedRole = role ?? (variant === 'destructive' ? 'alert' : 'note');
  return (
    <div
      data-slot="alert"
      role={resolvedRole}
      className={cn(alertVariants({ variant }), className)}
      {...props}
    />
  );
}

function AlertTitle({ className, children, ...props }: React.ComponentProps<'div'>) {
  const { content, segmented } = applyZhHeadingBreaks(children);
  return (
    <div
      data-slot="alert-title"
      data-zh-breaks={segmented ? 'true' : undefined}
      className={cn(
        'font-medium group-has-[>svg]/alert:col-start-2 [&_a]:underline [&_a]:underline-offset-3 [&_a]:hover:text-foreground',
        className
      )}
      {...props}
    >
      {content}
    </div>
  );
}

function AlertDescription({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="alert-description"
      className={cn(
        'col-start-1 text-xs/relaxed text-pretty text-muted-foreground group-has-[>svg]/alert:col-start-2 [&_a]:underline [&_a]:underline-offset-3 [&_a]:hover:text-foreground [&_p:not(:last-child)]:mb-2',
        className
      )}
      {...props}
    />
  );
}

function AlertAction({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="alert-action"
      className={cn(
        'col-start-2 row-span-2 self-center justify-self-end group-has-[>svg]/alert:col-start-3',
        className
      )}
      {...props}
    />
  );
}

export { Alert, AlertTitle, AlertDescription, AlertAction };
