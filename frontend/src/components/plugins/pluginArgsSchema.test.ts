import assert from 'node:assert/strict';
import test from 'node:test';

import type { PluginArgDefinition } from '@/types';

import {
  collectPluginArgValues,
  getVisiblePluginArgFields,
  initialPluginArgValues,
  isPluginArgVisible,
  validatePluginArgValues,
} from './pluginArgsSchema.ts';

const schema: PluginArgDefinition[] = [
  {
    key: 'action',
    type: 'select',
    label: 'action',
    default: 'compress',
    options: [{ value: 'compress' }, { value: 'list' }],
  },
  {
    key: 'paths',
    type: 'textarea',
    label: 'paths',
    required: true,
    visible_when: [{ key: 'action', equals: ['compress'] }],
  },
  {
    key: 'level',
    type: 'number',
    label: 'level',
    default: '6',
    integer: true,
    minimum: 0,
    maximum: 9,
    visible_when: [{ key: 'action', equals: ['compress'] }],
  },
  {
    key: 'archive',
    type: 'string',
    label: 'archive',
    required: true,
    visible_when: [{ key: 'action', not_equals: ['compress'] }],
  },
];

test('schema defaults populate select, number and string argument values', () => {
  assert.deepEqual(initialPluginArgValues(schema), {
    action: 'compress',
    paths: '',
    level: '6',
    archive: '',
  });
});

test('conditional fields follow select changes and non-matching values disappear', () => {
  const initial = initialPluginArgValues(schema);
  assert.deepEqual(
    getVisiblePluginArgFields(schema, initial).map((f) => f.key),
    ['action', 'paths', 'level']
  );
  const listValues = { ...initial, action: 'list' };
  assert.deepEqual(
    getVisiblePluginArgFields(schema, listValues).map((f) => f.key),
    ['action', 'archive']
  );
  assert.equal(isPluginArgVisible(schema[1], listValues), false);
  assert.equal(isPluginArgVisible(schema[3], listValues), true);

  // Hidden stale values must not leak into the submitted plugin arguments.
  const args = collectPluginArgValues(schema, {
    ...listValues,
    archive: '/tmp/a.zip',
    paths: '/da',
  });
  assert.deepEqual(args, { action: 'list', archive: '/tmp/a.zip' });
});

test('schema validation covers required fields, number limits and select options', () => {
  const values = { action: 'compress', paths: '', level: '12' };
  const issues = validatePluginArgValues(schema, values).map((issue) => [issue.key, issue.code]);
  assert.deepEqual(issues, [
    ['paths', 'required'],
    ['level', 'maximum'],
  ]);
  assert.deepEqual(
    validatePluginArgValues(schema, { action: 'compress', paths: '/a', level: '2.5' }).map(
      (issue) => [issue.key, issue.code]
    ),
    [['level', 'integer']]
  );
  const bogus = validatePluginArgValues(schema, { action: 'bogus', paths: '/a' }).map((issue) => [
    issue.key,
    issue.code,
  ]);
  assert.ok(bogus.some(([key, code]) => key === 'action' && code === 'invalid_option'));
  assert.ok(!bogus.some(([key]) => key === 'paths'));
  assert.equal(
    validatePluginArgValues(schema, { action: 'list', archive: '/a.zip', level: '99' }).length,
    0
  );
});
