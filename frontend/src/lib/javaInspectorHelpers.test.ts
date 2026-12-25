import assert from 'node:assert/strict';
import test from 'node:test';

import type { JavaInspectorClassloaderNode } from '@/types';

import {
  base64ToUint8Array,
  collectAllClassloaderIds,
  flattenClassloaderTree,
  formatObjectPathSegments,
  parseJavaInspectorQueryParams,
  sanitizeClassFilename,
} from './javaInspectorHelpers.ts';

test('parseJavaInspectorQueryParams validates panel and preserves action', () => {
  assert.deepEqual(parseJavaInspectorQueryParams('?tab=java_inspector&panel=classes&action=info'), {
    panel: 'classes',
    action: 'info',
  });
  assert.deepEqual(parseJavaInspectorQueryParams('?tab=java_inspector&panel=invalid'), {
    panel: 'threads',
  });
});

test('flattenClassloaderTree respects expandedIds and depth', () => {
  const roots: JavaInspectorClassloaderNode[] = [
    {
      loader_id: 'boot@0:0',
      class_name: 'bootstrap',
      is_bootstrap: true,
      children: [
        {
          loader_id: 'app@1:0',
          class_name: 'sun.misc.Launcher$AppClassLoader',
          children: [
            {
              loader_id: 'web@2:1',
              class_name: 'WebappClassLoader',
            },
          ],
        },
      ],
    },
  ];
  assert.deepEqual(collectAllClassloaderIds(roots), ['boot@0:0', 'app@1:0', 'web@2:1']);

  const all = flattenClassloaderTree(roots);
  assert.deepEqual(
    all.map((r) => [r.node.loader_id, r.depth, r.hasChildren, r.expanded]),
    [
      ['boot@0:0', 0, true, true],
      ['app@1:0', 1, true, true],
      ['web@2:1', 2, false, false],
    ]
  );

  const collapsed = flattenClassloaderTree(roots, new Set(['boot@0:0']));
  assert.deepEqual(
    collapsed.map((r) => [r.node.loader_id, r.depth, r.hasChildren, r.expanded]),
    [
      ['boot@0:0', 0, true, true],
      ['app@1:0', 1, true, false],
    ]
  );
});

test('formatObjectPathSegments formats field, array, and map segments cleanly', () => {
  assert.equal(formatObjectPathSegments([]), '$root');
  assert.equal(
    formatObjectPathSegments([
      { type: 'field', name: 'config' },
      { type: 'map_entry', side: 'value', key_type: 'String', value: 'token' },
      { type: 'array_index', index: 2 },
    ]),
    '$root.config{value:token}[2]'
  );
  assert.equal(
    formatObjectPathSegments([
      { type: 'field', name: 'items' },
      { type: 'collection_index', index: 3 },
      { type: 'map_entry', index: 1, side: 'key', unstable: true },
    ]),
    '$root.items[3][entry#1.key]'
  );
});

test('base64ToUint8Array and sanitizeClassFilename handle JVM class names', () => {
  assert.deepEqual(Array.from(base64ToUint8Array('yv66vg==')), [0xca, 0xfe, 0xba, 0xbe]);
  assert.equal(sanitizeClassFilename('com.example.Foo$Bar'), 'Foo$Bar.class');
  assert.equal(sanitizeClassFilename(''), 'Class.class');
});
