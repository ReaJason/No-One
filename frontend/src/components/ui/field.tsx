import {
  createContext,
  useCallback,
  useContext,
  useId,
  useLayoutEffect,
  useMemo,
  useState,
} from 'react';
import { cva, type VariantProps } from 'class-variance-authority';
import { cn } from 'cn';

import { Label } from '@/components/ui/label';
import { Separator } from '@/components/ui/separator';
import {
  mergeAriaDescribedBy,
  removeRegisteredControl,
  resolveAssociatedControlId,
  resolveFieldControlProps,
  resolveFieldLabelHtmlFor,
  upsertRegisteredControl,
  type FieldControlMode,
  type RegisteredFieldControl,
  type UseFieldControlOptions,
  type UseFieldControlResult,
} from './fieldState.ts';

interface FieldContextValue {
  controlId: string;
  labelId: string | undefined;
  defaultLabelId: string;
  defaultDescriptionId: string;
  defaultErrorId: string;
  associatedControlId: string | undefined;
  hasMultipleControls: boolean;
  describedBy: string | undefined;
  registerLabel: (id: string) => () => void;
  registerControl: (token: string, id: string, labelable: boolean) => () => void;
  registerDescription: (id: string) => () => void;
  registerError: (id: string) => () => void;
}

const FieldContext = createContext<FieldContextValue | null>(null);
const FieldControlRegisteredContext = createContext<boolean>(false);

function FieldControlScope({ children }: { children: React.ReactNode }) {
  return <FieldControlRegisteredContext value={true}>{children}</FieldControlRegisteredContext>;
}

function useFieldDescribedBy(explicit?: string): string | undefined {
  const field = useContext(FieldContext);
  return mergeAriaDescribedBy(explicit, field?.describedBy);
}

function useFieldControl(options: UseFieldControlOptions = {}): UseFieldControlResult {
  const field = useContext(FieldContext);
  const alreadyRegistered = useContext(FieldControlRegisteredContext);
  const token = useId();
  const mode = options.mode ?? 'htmlFor';
  const labelable = mode !== 'aria-labelledby';
  const registerControl = field?.registerControl;
  const registeredId = options.id ?? field?.controlId;

  useLayoutEffect(() => {
    if (!registerControl || alreadyRegistered || !registeredId) return;
    return registerControl(token, registeredId, labelable);
  }, [registerControl, alreadyRegistered, token, registeredId, labelable]);

  if (alreadyRegistered) {
    return {
      id: options.id,
      describedBy: mergeAriaDescribedBy(options.describedBy),
      labelledBy: options.ariaLabelledBy,
    };
  }

  return resolveFieldControlProps(field, options);
}

function FieldSet({ className, ...props }: React.ComponentProps<'fieldset'>) {
  return (
    <fieldset
      data-slot="field-set"
      className={cn(
        'flex flex-col gap-4 has-[>[data-slot=checkbox-group]]:gap-3 has-[>[data-slot=radio-group]]:gap-3',
        className
      )}
      {...props}
    />
  );
}

function FieldLegend({
  className,
  variant = 'legend',
  ...props
}: React.ComponentProps<'legend'> & { variant?: 'legend' | 'label' }) {
  return (
    <legend
      data-slot="field-legend"
      data-variant={variant}
      className={cn(
        'mb-2 font-medium data-[variant=label]:text-xs data-[variant=legend]:text-sm',
        className
      )}
      {...props}
    />
  );
}

function FieldGroup({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="field-group"
      className={cn(
        'group/field-group @container/field-group flex w-full flex-col gap-3 data-[slot=checkbox-group]:gap-3 *:data-[slot=field-group]:gap-3',
        className
      )}
      {...props}
    />
  );
}

const fieldVariants = cva('group/field flex w-full data-[invalid=true]:text-destructive', {
  variants: {
    orientation: {
      vertical: 'flex-col gap-1 *:w-full [&>.sr-only]:w-auto',
      horizontal:
        'flex-row items-center gap-2 has-[>[data-slot=field-content]]:items-start *:data-[slot=field-label]:flex-auto',
      responsive:
        'flex-col gap-1 *:w-full @md/field-group:flex-row @md/field-group:items-center @md/field-group:gap-2 @md/field-group:*:w-auto @md/field-group:has-[>[data-slot=field-content]]:items-start @md/field-group:*:data-[slot=field-label]:flex-auto [&>.sr-only]:w-auto',
    },
  },
  defaultVariants: {
    orientation: 'vertical',
  },
});

function Field({
  className,
  orientation = 'vertical',
  children,
  ...props
}: React.ComponentProps<'div'> & VariantProps<typeof fieldVariants>) {
  const baseId = useId();
  const [labelIds, setLabelIds] = useState<string[]>([]);
  const [controls, setControls] = useState<RegisteredFieldControl[]>([]);
  const [descriptionIds, setDescriptionIds] = useState<string[]>([]);
  const [errorIds, setErrorIds] = useState<string[]>([]);

  const registerLabel = useCallback((id: string) => {
    setLabelIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
    return () => {
      setLabelIds((prev) => prev.filter((item) => item !== id));
    };
  }, []);

  const registerControl = useCallback((token: string, id: string, labelable: boolean) => {
    setControls((prev) => upsertRegisteredControl(prev, { token, id, labelable }));
    return () => {
      setControls((prev) => removeRegisteredControl(prev, token));
    };
  }, []);

  const registerDescription = useCallback((id: string) => {
    setDescriptionIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
    return () => {
      setDescriptionIds((prev) => prev.filter((item) => item !== id));
    };
  }, []);

  const registerError = useCallback((id: string) => {
    setErrorIds((prev) => (prev.includes(id) ? prev : [...prev, id]));
    return () => {
      setErrorIds((prev) => prev.filter((item) => item !== id));
    };
  }, []);

  const labelId = useMemo(() => mergeAriaDescribedBy(...labelIds), [labelIds]);

  const associatedControlId = useMemo(() => resolveAssociatedControlId(controls), [controls]);

  const hasMultipleControls = controls.length > 1;

  const describedBy = useMemo(
    () => mergeAriaDescribedBy(...descriptionIds, ...errorIds),
    [descriptionIds, errorIds]
  );

  const contextValue = useMemo<FieldContextValue>(
    () => ({
      controlId: `${baseId}-control`,
      labelId,
      defaultLabelId: `${baseId}-label`,
      defaultDescriptionId: `${baseId}-desc`,
      defaultErrorId: `${baseId}-err`,
      associatedControlId,
      hasMultipleControls,
      describedBy,
      registerLabel,
      registerControl,
      registerDescription,
      registerError,
    }),
    [
      baseId,
      labelId,
      associatedControlId,
      hasMultipleControls,
      describedBy,
      registerLabel,
      registerControl,
      registerDescription,
      registerError,
    ]
  );

  return (
    <FieldContext value={contextValue}>
      <div
        role="group"
        data-slot="field"
        data-orientation={orientation}
        className={cn(fieldVariants({ orientation }), className)}
        {...props}
      >
        {children}
      </div>
    </FieldContext>
  );
}

function FieldContent({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="field-content"
      className={cn('group/field-content flex flex-1 flex-col gap-1 leading-snug', className)}
      {...props}
    />
  );
}

function FieldLabel({ className, id, htmlFor, ...props }: React.ComponentProps<typeof Label>) {
  const field = useContext(FieldContext);
  const autoSuffix = useId();
  const registerLabel = field?.registerLabel;
  const resolvedId = id ?? (field ? `${field.defaultLabelId}${autoSuffix}` : undefined);

  useLayoutEffect(() => {
    if (!registerLabel || !resolvedId) return;
    return registerLabel(resolvedId);
  }, [registerLabel, resolvedId]);

  const resolvedHtmlFor = resolveFieldLabelHtmlFor(htmlFor, field?.associatedControlId);

  return (
    <Label
      id={resolvedId}
      htmlFor={resolvedHtmlFor}
      data-slot="field-label"
      className={cn(
        'group/field-label peer/field-label flex w-fit gap-2 leading-snug group-data-[disabled=true]/field:opacity-50 has-data-checked:border-primary/30 has-data-checked:bg-primary/5 has-[>[data-slot=field]]:rounded-md has-[>[data-slot=field]]:border has-[>[data-slot=field]]:border-control-border has-[>[data-slot=field]]:not-has-[:disabled,[data-disabled]]:hover:bg-muted/50 has-[>[data-slot=field]]:has-[:focus-visible]:border-ring has-[>[data-slot=field]]:has-[:focus-visible]:ring-2 has-[>[data-slot=field]]:has-[:focus-visible]:ring-ring has-[>[data-slot=field]]:has-[:focus-visible]:outline-2 has-[>[data-slot=field]]:has-[:focus-visible]:outline-offset-2 has-[>[data-slot=field]]:has-[:focus-visible]:outline-solid has-[>[data-slot=field]]:has-[:focus-visible]:outline-transparent *:data-[slot=field]:p-2 dark:has-data-checked:border-primary/20 dark:has-data-checked:bg-primary/10',
        'has-[>[data-slot=field]]:w-full has-[>[data-slot=field]]:flex-col',
        className
      )}
      {...props}
    />
  );
}

function FieldTitle({ className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-slot="field-label"
      className={cn(
        'flex w-fit items-center gap-2 text-xs leading-4 font-medium group-data-[disabled=true]/field:opacity-50',
        className
      )}
      {...props}
    />
  );
}

function FieldDescription({ className, id, ...props }: React.ComponentProps<'p'>) {
  const field = useContext(FieldContext);
  const autoSuffix = useId();
  const registerDescription = field?.registerDescription;
  const resolvedId = id ?? (field ? `${field.defaultDescriptionId}${autoSuffix}` : undefined);

  useLayoutEffect(() => {
    if (!registerDescription || !resolvedId) return;
    return registerDescription(resolvedId);
  }, [registerDescription, resolvedId]);

  return (
    <p
      id={resolvedId}
      data-slot="field-description"
      className={cn(
        'text-xs/relaxed font-prose text-muted-foreground [[data-variant=legend]+&]:-mt-1',
        '[&>a]:underline [&>a]:underline-offset-4 [&>a:hover]:text-primary',
        className
      )}
      {...props}
    />
  );
}

function FieldSeparator({
  children,
  className,
  ...props
}: React.ComponentProps<'div'> & {
  children?: React.ReactNode;
}) {
  return (
    <div
      data-slot="field-separator"
      data-content={!!children}
      className={cn(
        'relative -my-2 h-5 text-xs group-data-[variant=outline]/field-group:-mb-2',
        className
      )}
      {...props}
    >
      <Separator className="absolute inset-0 top-1/2" />
      {children && (
        <span
          className="relative mx-auto block w-fit bg-background px-2 text-muted-foreground"
          data-slot="field-separator-content"
        >
          {children}
        </span>
      )}
    </div>
  );
}

function FieldError({
  className,
  children,
  errors,
  id,
  ...props
}: React.ComponentProps<'div'> & {
  errors?: Array<{ message?: string } | undefined>;
}) {
  const field = useContext(FieldContext);
  const autoSuffix = useId();
  const registerError = field?.registerError;
  const resolvedId = id ?? (field ? `${field.defaultErrorId}${autoSuffix}` : undefined);

  const content = useMemo(() => {
    if (children) {
      return children;
    }

    if (!errors?.length) {
      return null;
    }

    const uniqueErrors = [...new Map(errors.map((error) => [error?.message, error])).values()];

    if (uniqueErrors?.length == 1) {
      return uniqueErrors[0]?.message;
    }

    return (
      <ul className="ml-4 flex list-disc flex-col gap-1">
        {uniqueErrors.map((error, index) => error?.message && <li key={index}>{error.message}</li>)}
      </ul>
    );
  }, [children, errors]);

  const hasContent = Boolean(content);

  useLayoutEffect(() => {
    if (!registerError || !resolvedId || !hasContent) return;
    return registerError(resolvedId);
  }, [registerError, resolvedId, hasContent]);

  if (!content) {
    return null;
  }

  return (
    <div
      id={resolvedId}
      role="alert"
      data-slot="field-error"
      className={cn('text-xs font-normal text-destructive', className)}
      {...props}
    >
      {content}
    </div>
  );
}

export {
  Field,
  FieldControlScope,
  FieldLabel,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLegend,
  FieldSeparator,
  FieldSet,
  FieldContent,
  FieldTitle,
  mergeAriaDescribedBy,
  resolveAssociatedControlId,
  resolveFieldControlProps,
  useFieldControl,
  useFieldDescribedBy,
};
export type {
  FieldControlMode,
  RegisteredFieldControl,
  UseFieldControlOptions,
  UseFieldControlResult,
};
