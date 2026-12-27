export interface RegisteredFieldControl {
  token: string;
  id: string;
  labelable: boolean;
}

export type FieldControlMode = 'htmlFor' | 'aria-labelledby' | 'both';

export interface UseFieldControlOptions {
  id?: string;
  describedBy?: string;
  ariaLabel?: string;
  ariaLabelledBy?: string;
  mode?: FieldControlMode;
}

export interface UseFieldControlResult {
  id: string | undefined;
  describedBy: string | undefined;
  labelledBy: string | undefined;
}

export interface FieldControlContextSnapshot {
  controlId: string;
  labelId: string | undefined;
  describedBy: string | undefined;
  hasMultipleControls: boolean;
}

export function mergeAriaDescribedBy(
  ...values: Array<string | false | null | undefined>
): string | undefined {
  const seen = new Set<string>();
  const ordered: string[] = [];
  for (const value of values) {
    if (!value) continue;
    for (const token of value.split(/\s+/)) {
      if (!token || seen.has(token)) continue;
      seen.add(token);
      ordered.push(token);
    }
  }
  return ordered.length > 0 ? ordered.join(' ') : undefined;
}

export function upsertRegisteredControl(
  controls: readonly RegisteredFieldControl[],
  next: RegisteredFieldControl
): RegisteredFieldControl[] {
  const existing = controls.find((item) => item.token === next.token);
  if (existing && existing.id === next.id && existing.labelable === next.labelable) {
    return controls as RegisteredFieldControl[];
  }
  return [...controls.filter((item) => item.token !== next.token), next];
}

export function removeRegisteredControl(
  controls: readonly RegisteredFieldControl[],
  token: string
): RegisteredFieldControl[] {
  return controls.filter((item) => item.token !== token);
}

export function resolveAssociatedControlId(
  controls: readonly RegisteredFieldControl[]
): string | undefined {
  if (controls.length !== 1) return undefined;
  return controls[0].labelable ? controls[0].id : undefined;
}

export function resolveFieldLabelHtmlFor(
  explicitHtmlFor: string | undefined,
  associatedControlId: string | undefined
): string | undefined {
  return explicitHtmlFor ?? associatedControlId;
}

export function resolveFieldControlProps(
  field: FieldControlContextSnapshot | null,
  options: UseFieldControlOptions = {}
): UseFieldControlResult {
  const {
    id: explicitId,
    describedBy: explicitDescribedBy,
    ariaLabel,
    ariaLabelledBy,
    mode = 'htmlFor',
  } = options;

  const describedBy = mergeAriaDescribedBy(explicitDescribedBy, field?.describedBy);

  if (!field) {
    return {
      id: explicitId,
      describedBy,
      labelledBy: ariaLabelledBy,
    };
  }

  const usesHtmlFor = mode === 'htmlFor' || mode === 'both';
  const usesAriaLabelledBy = mode === 'aria-labelledby' || mode === 'both';

  const id = usesHtmlFor
    ? (explicitId ?? (field.hasMultipleControls ? undefined : field.controlId))
    : explicitId;

  let labelledBy = ariaLabelledBy;
  if (usesAriaLabelledBy && !labelledBy && !ariaLabel && !field.hasMultipleControls) {
    labelledBy = field.labelId;
  }

  return { id, describedBy, labelledBy };
}
