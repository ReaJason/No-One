import React from 'react';
import { HugeiconsIcon, type IconSvgElement } from '@hugeicons/react';
import { cn } from 'cn';

import { Button } from '@/components/ui/button';
import { EmptyIcon, type EmptyIconName, type EmptyTone } from '@/components/empty/EmptyIcon';

export type EmptySize = 'page' | 'card' | 'row' | 'menu';

export type EmptyActionVariant = 'primary' | 'secondary' | 'ghost' | 'link';

export interface EmptyAction {
  label: string;
  onClick: () => void;
  variant: EmptyActionVariant;
  icon?: IconSvgElement;
  busy?: boolean;
  disabled?: boolean;
  testId?: string;
}

export interface EmptyStateProps {
  size: EmptySize;
  title: React.ReactNode;
  description?: React.ReactNode;
  picture?: React.ReactNode;
  icon?: { name: EmptyIconName; tone: EmptyTone };
  actions?: readonly [EmptyAction] | readonly [EmptyAction, EmptyAction];
  announce?: boolean | 'polite' | 'assertive';
  children?: React.ReactNode;
  className?: string;
  'data-testid'?: string;
}

const BUTTON_VARIANT: Record<EmptyActionVariant, 'default' | 'outline' | 'ghost' | 'link'> = {
  primary: 'default',
  secondary: 'outline',
  ghost: 'ghost',
  link: 'link',
};

function ActionButton({ action, size }: { action: EmptyAction; size: 'sm' | 'xs' }) {
  return (
    <Button
      type="button"
      size={size}
      variant={BUTTON_VARIANT[action.variant]}
      disabled={action.disabled || action.busy}
      aria-busy={action.busy || undefined}
      data-testid={action.testId}
      className={action.variant === 'link' ? 'h-auto px-0' : undefined}
      onClick={action.onClick}
    >
      {action.icon && (
        <HugeiconsIcon
          icon={action.icon}
          strokeWidth={2}
          data-icon="inline-start"
          className={action.busy ? 'animate-spin' : undefined}
        />
      )}
      {action.label}
    </Button>
  );
}

export const EmptyState: React.FC<EmptyStateProps> = ({
  size,
  title,
  description,
  picture,
  icon,
  actions,
  announce = false,
  children,
  className,
  'data-testid': testId,
}) => {
  const liveProps =
    announce === 'assertive'
      ? ({ role: 'alert' } as const)
      : announce === true || announce === 'polite'
        ? ({ role: 'status', 'aria-live': 'polite' } as const)
        : {};

  if (size === 'menu') {
    return (
      <div
        data-slot="empty-state"
        data-size="menu"
        data-testid={testId}
        className={cn('px-2 py-2 text-left text-xs text-muted-foreground', className)}
        {...liveProps}
      >
        {title}
      </div>
    );
  }

  if (size === 'row') {
    return (
      <div
        data-slot="empty-state"
        data-size="row"
        data-testid={testId}
        className={cn(
          'noone-empty-enter flex min-h-9 items-start justify-between gap-3 px-3 py-2 text-xs text-muted-foreground',
          className
        )}
      >
        <div className="min-w-0 flex-1 break-words" {...liveProps}>
          <div>{title}</div>
          {description && (
            <div className="mt-1 text-xs/relaxed text-muted-foreground">{description}</div>
          )}
          {children}
        </div>
        {actions && (
          <span className="flex shrink-0 items-center gap-2">
            {actions.map((action) => (
              <ActionButton key={action.label} action={action} size="xs" />
            ))}
          </span>
        )}
      </div>
    );
  }

  if (size === 'card') {
    return (
      <div
        data-slot="empty-state"
        data-size="card"
        data-testid={testId}
        className={cn('noone-empty-enter flex items-start gap-3 p-4', className)}
      >
        {(picture || icon) && (
          <span
            aria-hidden="true"
            className="flex size-10 shrink-0 items-center justify-center rounded-md bg-muted"
          >
            {picture ?? (icon && <EmptyIcon name={icon.name} tone={icon.tone} size={22} />)}
          </span>
        )}
        <div className="min-w-0 flex-1 break-words" {...liveProps}>
          <div data-slot="empty-title" className="text-1xs font-semibold text-foreground">
            {title}
          </div>
          {description && (
            <div
              data-slot="empty-description"
              className="mt-1 text-xs/relaxed font-prose text-muted-foreground"
            >
              {description}
            </div>
          )}
          {children}
        </div>
        {actions && (
          <span className="flex shrink-0 items-center gap-2">
            {actions.map((action) => (
              <ActionButton key={action.label} action={action} size="xs" />
            ))}
          </span>
        )}
      </div>
    );
  }

  // The 2fr/3fr rows place the group's centre 40% of the way down the area.
  return (
    <div
      data-slot="empty-state"
      data-size="page"
      data-testid={testId}
      className={cn(
        'noone-empty-enter grid min-h-72 w-full flex-1 grid-rows-[2fr_auto_3fr] justify-items-center px-6 py-8',
        className
      )}
    >
      <div />
      <div className="flex w-full max-w-prose-narrow flex-col items-center text-center">
        {(picture || icon) && (
          <div aria-hidden="true" className="mb-4 flex justify-center">
            {picture ?? (icon && <EmptyIcon name={icon.name} tone={icon.tone} size={48} />)}
          </div>
        )}
        <div {...liveProps}>
          <div
            data-slot="empty-title"
            className="font-heading text-md font-semibold text-balance text-foreground"
          >
            {title}
          </div>
          {description && (
            <div
              data-slot="empty-description"
              className="mt-1 text-1xs leading-relaxed font-prose text-balance text-muted-foreground"
            >
              {description}
            </div>
          )}
        </div>
        {children}
        {actions && (
          <div className="mt-4 flex flex-wrap items-center justify-center gap-2">
            {actions.map((action) => (
              <ActionButton key={action.label} action={action} size="sm" />
            ))}
          </div>
        )}
      </div>
      <div />
    </div>
  );
};
