import * as React from 'react';
import { Radio as RadioPrimitive } from '@base-ui/react/radio';
import { RadioGroup as RadioGroupPrimitive } from '@base-ui/react/radio-group';
import { cn } from 'cn';

import { mergeAriaDescribedBy, useFieldControl } from '@/components/ui/field';

function RadioGroup<Value = string>({
  className,
  id,
  'aria-label': ariaLabel,
  'aria-labelledby': ariaLabelledBy,
  'aria-describedby': ariaDescribedBy,
  ...props
}: RadioGroupPrimitive.Props<Value>) {
  const {
    id: resolvedId,
    describedBy,
    labelledBy,
  } = useFieldControl({
    id,
    describedBy: ariaDescribedBy,
    ariaLabel,
    ariaLabelledBy,
    mode: 'aria-labelledby',
  });
  return (
    <RadioGroupPrimitive
      id={resolvedId}
      data-slot="radio-group"
      aria-label={ariaLabel}
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      className={cn('grid gap-3', className)}
      {...props}
    />
  );
}

function RadioGroupItem<Value = string>({ className, ...props }: RadioPrimitive.Root.Props<Value>) {
  return (
    <RadioPrimitive.Root
      data-slot="radio-group-item"
      className={cn(
        'peer relative flex size-4 shrink-0 cursor-pointer items-center justify-center rounded-full border border-input bg-transparent transition-colors outline-none after:absolute after:-inset-3 focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-destructive aria-invalid:ring-1 aria-invalid:ring-destructive/20 dark:bg-input/30 data-checked:border-primary data-checked:bg-primary data-checked:text-primary-foreground dark:data-checked:bg-primary',
        className
      )}
      {...props}
    >
      <RadioPrimitive.Indicator
        data-slot="radio-group-indicator"
        className="flex items-center justify-center"
      >
        <span className="size-2 rounded-full bg-current" />
      </RadioPrimitive.Indicator>
    </RadioPrimitive.Root>
  );
}

interface RadioOptionProps<Value = string> extends Omit<
  RadioPrimitive.Root.Props<Value>,
  'children'
> {
  label: React.ReactNode;
  description?: React.ReactNode;
  badge?: React.ReactNode;
  variant?: 'default' | 'card' | 'compact-card';
  testId?: string;
}

function RadioOption<Value = string>({
  value,
  label,
  description,
  badge,
  variant = 'default',
  disabled,
  className,
  testId,
  'aria-describedby': ariaDescribedBy,
  ...props
}: RadioOptionProps<Value>) {
  const descId = React.useId();
  const resolvedDescribedBy = mergeAriaDescribedBy(
    ariaDescribedBy,
    description ? descId : undefined
  );

  if (variant === 'compact-card') {
    return (
      <RadioPrimitive.Root
        data-slot="radio-card"
        data-testid={testId}
        value={value}
        disabled={disabled}
        aria-describedby={resolvedDescribedBy}
        className={cn(
          'group/radio-card flex cursor-pointer flex-col gap-0 rounded-md border border-border bg-card p-2 text-left transition-colors outline-none data-unchecked:hover:border-foreground/25 data-unchecked:hover:bg-muted/30 focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 data-checked:border-primary data-checked:bg-primary/10 data-checked:ring-1 data-checked:ring-primary/30',
          className
        )}
        {...props}
      >
        <div className="flex items-center justify-between gap-1">
          <span className="truncate font-heading text-2xs leading-4 font-semibold text-foreground group-data-checked/radio-card:text-primary">
            {label}
          </span>
          {badge}
        </div>
        {description && (
          <p id={descId} className="truncate text-3xs leading-4 text-muted-foreground">
            {description}
          </p>
        )}
      </RadioPrimitive.Root>
    );
  }

  if (variant === 'card') {
    return (
      <RadioPrimitive.Root
        data-slot="radio-card"
        data-testid={testId}
        value={value}
        disabled={disabled}
        aria-describedby={resolvedDescribedBy}
        className={cn(
          'group/radio-card flex cursor-pointer flex-col gap-1 rounded-md border border-border bg-card p-4 text-left transition-colors outline-none data-unchecked:hover:border-foreground/25 data-unchecked:hover:bg-muted/30 focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring/50 disabled:cursor-not-allowed disabled:opacity-50 data-checked:border-primary data-checked:bg-primary/5 data-checked:ring-1 data-checked:ring-primary/30',
          className
        )}
        {...props}
      >
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2">
            <span
              aria-hidden="true"
              className="flex size-4 shrink-0 items-center justify-center rounded-full border border-input transition-colors group-data-checked/radio-card:border-primary group-data-checked/radio-card:bg-primary group-data-checked/radio-card:text-primary-foreground"
            >
              <span className="hidden size-2 rounded-full bg-current group-data-checked/radio-card:block" />
            </span>
            <span className="truncate font-heading text-xs font-semibold text-foreground">
              {label}
            </span>
          </div>
          {badge}
        </div>
        {description && (
          <p id={descId} className="pl-6 text-2xs leading-relaxed text-muted-foreground">
            {description}
          </p>
        )}
      </RadioPrimitive.Root>
    );
  }

  return (
    <label
      data-slot="radio-option"
      data-disabled={disabled ? '' : undefined}
      className={cn(
        'group/radio-option flex cursor-pointer items-start gap-2 rounded-md border border-border/80 bg-background px-3 py-2 text-left transition-colors has-data-unchecked:hover:border-foreground/25 has-data-unchecked:hover:bg-muted/20 has-data-checked:border-primary/60 has-data-checked:bg-primary/5 data-disabled:cursor-not-allowed data-disabled:opacity-50',
        className
      )}
    >
      <RadioGroupItem
        value={value}
        disabled={disabled}
        data-testid={testId}
        aria-describedby={resolvedDescribedBy}
        {...props}
      />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs leading-4 font-medium text-foreground">{label}</span>
          {badge}
        </div>
        {description && (
          <span id={descId} className="text-2xs leading-relaxed text-muted-foreground">
            {description}
          </span>
        )}
      </div>
    </label>
  );
}

export { RadioGroup, RadioGroupItem, RadioOption };
