import assert from 'node:assert/strict';
import test from 'node:test';

import {
  mergeAriaDescribedBy,
  removeRegisteredControl,
  resolveAssociatedControlId,
  resolveFieldControlProps,
  resolveFieldLabelHtmlFor,
  upsertRegisteredControl,
  type FieldControlContextSnapshot,
  type RegisteredFieldControl,
} from './fieldState.ts';

test('auto-associates a single native labelable control via htmlFor and id (H44)', () => {
  let controls: RegisteredFieldControl[] = [];
  controls = upsertRegisteredControl(controls, {
    token: 'ctrl-1',
    id: 'field-1-control',
    labelable: true,
  });

  const associatedControlId = resolveAssociatedControlId(controls);
  assert.equal(associatedControlId, 'field-1-control');
  assert.equal(resolveFieldLabelHtmlFor(undefined, associatedControlId), 'field-1-control');

  const snapshot: FieldControlContextSnapshot = {
    controlId: 'field-1-control',
    labelId: 'field-1-label',
    describedBy: 'field-1-desc',
    hasMultipleControls: controls.length > 1,
  };

  assert.deepEqual(resolveFieldControlProps(snapshot, { mode: 'htmlFor' }), {
    id: 'field-1-control',
    describedBy: 'field-1-desc',
    labelledBy: undefined,
  });
});

test('auto-associates composite ARIA widgets via aria-labelledby without binding htmlFor (ARIA16)', () => {
  let controls: RegisteredFieldControl[] = [];
  controls = upsertRegisteredControl(controls, {
    token: 'radio-1',
    id: 'field-2-control',
    labelable: false,
  });

  const associatedControlId = resolveAssociatedControlId(controls);
  assert.equal(associatedControlId, undefined);
  assert.equal(resolveFieldLabelHtmlFor(undefined, associatedControlId), undefined);

  const snapshot: FieldControlContextSnapshot = {
    controlId: 'field-2-control',
    labelId: 'field-2-label',
    describedBy: 'field-2-desc field-2-err',
    hasMultipleControls: controls.length > 1,
  };

  assert.deepEqual(resolveFieldControlProps(snapshot, { mode: 'aria-labelledby' }), {
    id: undefined,
    describedBy: 'field-2-desc field-2-err',
    labelledBy: 'field-2-label',
  });
});

test('associates Checkbox and Switch controls via both htmlFor/id and aria-labelledby', () => {
  let controls: RegisteredFieldControl[] = [];
  controls = upsertRegisteredControl(controls, {
    token: 'switch-1',
    id: 'field-3-control',
    labelable: true,
  });

  const associatedControlId = resolveAssociatedControlId(controls);
  assert.equal(associatedControlId, 'field-3-control');

  const snapshot: FieldControlContextSnapshot = {
    controlId: 'field-3-control',
    labelId: 'field-3-label',
    describedBy: undefined,
    hasMultipleControls: false,
  };

  assert.deepEqual(resolveFieldControlProps(snapshot, { mode: 'both' }), {
    id: 'field-3-control',
    describedBy: undefined,
    labelledBy: 'field-3-label',
  });
});

test('preserves explicit htmlFor, id, aria-label, aria-labelledby, and aria-describedby overrides', () => {
  const controls = upsertRegisteredControl([], {
    token: 'ctrl-1',
    id: 'custom-input-id',
    labelable: true,
  });

  // Explicit htmlFor on FieldLabel overrides context associatedControlId
  assert.equal(
    resolveFieldLabelHtmlFor('explicit-target', resolveAssociatedControlId(controls)),
    'explicit-target'
  );
  // Explicit id on control propagates into FieldLabel when htmlFor is omitted
  assert.equal(
    resolveFieldLabelHtmlFor(undefined, resolveAssociatedControlId(controls)),
    'custom-input-id'
  );

  const snapshot: FieldControlContextSnapshot = {
    controlId: 'field-4-control',
    labelId: 'field-4-label',
    describedBy: 'field-4-desc',
    hasMultipleControls: false,
  };

  assert.deepEqual(
    resolveFieldControlProps(snapshot, {
      id: 'custom-input-id',
      describedBy: 'custom-desc',
      mode: 'htmlFor',
    }),
    {
      id: 'custom-input-id',
      describedBy: 'custom-desc field-4-desc',
      labelledBy: undefined,
    }
  );

  // Explicit aria-label suppresses auto aria-labelledby
  assert.deepEqual(
    resolveFieldControlProps(snapshot, {
      ariaLabel: 'Custom ARIA label',
      mode: 'aria-labelledby',
    }),
    {
      id: undefined,
      describedBy: 'field-4-desc',
      labelledBy: undefined,
    }
  );

  // Explicit aria-labelledby overrides auto labelId
  assert.deepEqual(
    resolveFieldControlProps(snapshot, {
      ariaLabelledBy: 'external-heading',
      mode: 'both',
    }),
    {
      id: 'field-4-control',
      describedBy: 'field-4-desc',
      labelledBy: 'external-heading',
    }
  );
});

test('multi-control guard skips auto htmlFor and auto IDs when two or more controls mount', () => {
  let controls: RegisteredFieldControl[] = [];
  controls = upsertRegisteredControl(controls, {
    token: 'ctrl-a',
    id: 'field-5-control',
    labelable: true,
  });
  controls = upsertRegisteredControl(controls, {
    token: 'ctrl-b',
    id: 'field-5-control',
    labelable: true,
  });

  assert.equal(controls.length, 2);
  assert.equal(resolveAssociatedControlId(controls), undefined);
  assert.equal(
    resolveFieldLabelHtmlFor(undefined, resolveAssociatedControlId(controls)),
    undefined
  );

  const multiSnapshot: FieldControlContextSnapshot = {
    controlId: 'field-5-control',
    labelId: 'field-5-label',
    describedBy: 'field-5-desc',
    hasMultipleControls: controls.length > 1,
  };

  // Auto id and auto aria-labelledby are suppressed to avoid duplicate IDs or wrong association
  assert.deepEqual(resolveFieldControlProps(multiSnapshot, { mode: 'htmlFor' }), {
    id: undefined,
    describedBy: 'field-5-desc',
    labelledBy: undefined,
  });
  assert.deepEqual(resolveFieldControlProps(multiSnapshot, { mode: 'aria-labelledby' }), {
    id: undefined,
    describedBy: 'field-5-desc',
    labelledBy: undefined,
  });

  // Explicit id and explicit aria-labelledby still pass through in multi-control fields
  assert.deepEqual(
    resolveFieldControlProps(multiSnapshot, {
      id: 'explicit-a',
      ariaLabelledBy: 'explicit-lbl',
      mode: 'both',
    }),
    {
      id: 'explicit-a',
      describedBy: 'field-5-desc',
      labelledBy: 'explicit-lbl',
    }
  );

  // Unmounting the second control cleanly restores single-control association
  controls = removeRegisteredControl(controls, 'ctrl-b');
  assert.equal(resolveAssociatedControlId(controls), 'field-5-control');
});

test('outside Field context passes through explicit props without injecting generated IDs', () => {
  assert.deepEqual(resolveFieldControlProps(null, { mode: 'htmlFor' }), {
    id: undefined,
    describedBy: undefined,
    labelledBy: undefined,
  });

  assert.deepEqual(
    resolveFieldControlProps(null, {
      id: 'standalone-id',
      describedBy: 'hint-1  hint-2 hint-1',
      ariaLabelledBy: 'heading-1',
      mode: 'both',
    }),
    {
      id: 'standalone-id',
      describedBy: 'hint-1 hint-2',
      labelledBy: 'heading-1',
    }
  );

  assert.equal(mergeAriaDescribedBy(undefined, false, null, '  a  b  ', 'b c'), 'a b c');
});

test('nested Field contexts maintain isolated IDs and control registries', () => {
  const outerControls = upsertRegisteredControl([], {
    token: 'outer-ctrl',
    id: 'outer-control',
    labelable: true,
  });
  const innerControls = upsertRegisteredControl([], {
    token: 'inner-ctrl',
    id: 'inner-control',
    labelable: true,
  });

  const outerSnapshot: FieldControlContextSnapshot = {
    controlId: 'outer-control',
    labelId: 'outer-label',
    describedBy: 'outer-desc',
    hasMultipleControls: outerControls.length > 1,
  };
  const innerSnapshot: FieldControlContextSnapshot = {
    controlId: 'inner-control',
    labelId: 'inner-label',
    describedBy: 'inner-desc',
    hasMultipleControls: innerControls.length > 1,
  };

  assert.equal(resolveAssociatedControlId(outerControls), 'outer-control');
  assert.equal(resolveAssociatedControlId(innerControls), 'inner-control');
  assert.equal(resolveFieldControlProps(outerSnapshot, { mode: 'htmlFor' }).id, 'outer-control');
  assert.equal(resolveFieldControlProps(innerSnapshot, { mode: 'htmlFor' }).id, 'inner-control');
  assert.equal(
    resolveFieldControlProps(innerSnapshot, { mode: 'aria-labelledby' }).labelledBy,
    'inner-label'
  );
});
