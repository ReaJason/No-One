import assert from 'node:assert/strict';
import test from 'node:test';

import type {
  JavaInspectorClassloaderNode,
  JavaInspectorHeapHistogramRow,
  JavaInspectorObjectRootItem,
  JavaInspectorThreadItem,
} from '@/types';

import {
  JAVA_INSPECTOR_OBJECT_PRESETS,
  base64ToUint8Array,
  buildObjectRootGroups,
  collectAllClassloaderIds,
  countThreadStates,
  filterClassloaderTree,
  filterHeapHistogramRows,
  filterThreads,
  findObjectRootOptionValue,
  flattenClassloaderTree,
  formatBytecodeHexPreview,
  formatObjectPathSegments,
  getObjectRootOptionByValue,
  isBootstrapClassloaderId,
  normalizeJavaInspectorView,
  normalizeJvmClassNameForInspect,
  parseJavaInspectorQueryParams,
  sanitizeClassFilename,
  summarizeRuntimeCapabilities,
} from './javaInspectorHelpers.ts';

test('parseJavaInspectorQueryParams defaults to classes, maps legacy classloaders, and preserves action', () => {
  assert.deepEqual(parseJavaInspectorQueryParams('?tab=java_inspector&panel=classes&action=info'), {
    panel: 'classes',
    action: 'info',
  });
  assert.deepEqual(
    parseJavaInspectorQueryParams('?tab=java_inspector&panel=classloaders&action=tree'),
    {
      panel: 'classes',
      action: 'tree',
    }
  );
  assert.deepEqual(parseJavaInspectorQueryParams('?tab=java_inspector&panel=invalid'), {
    panel: 'classes',
  });
  assert.deepEqual(parseJavaInspectorQueryParams('?tab=java_inspector'), {
    panel: 'classes',
  });
  assert.equal(normalizeJavaInspectorView('threads'), 'threads');
  assert.equal(normalizeJavaInspectorView('classloaders'), 'classes');
});

test('flattenClassloaderTree and filterClassloaderTree preserve ancestors and jar metadata', () => {
  const roots: JavaInspectorClassloaderNode[] = [
    {
      loader_id: 'bootstrap@0:0',
      class_name: 'bootstrap',
      is_bootstrap: true,
      children: [
        {
          loader_id: 'app@1:0',
          class_name: 'sun.misc.Launcher$AppClassLoader',
          children: [
            {
              loader_id: 'web@2:1',
              class_name: 'org.apache.catalina.loader.WebappClassLoader',
              context_refs: [{ context_path: '/admin', type: 'tomcat' }],
            },
            {
              loader_id: 'jar_42@3:0',
              class_name: 'java.net.URLClassLoader',
              jar_id: 'jar_42',
              jar_label: 'payload-tools.jar',
            },
          ],
        },
      ],
    },
  ];
  assert.deepEqual(collectAllClassloaderIds(roots), [
    'bootstrap@0:0',
    'app@1:0',
    'web@2:1',
    'jar_42@3:0',
  ]);
  assert.equal(isBootstrapClassloaderId('bootstrap@0:0'), true);
  assert.equal(isBootstrapClassloaderId('app@1:0'), false);

  const all = flattenClassloaderTree(roots);
  assert.deepEqual(
    all.map((r) => [r.node.loader_id, r.depth, r.hasChildren, r.expanded]),
    [
      ['bootstrap@0:0', 0, true, true],
      ['app@1:0', 1, true, true],
      ['web@2:1', 2, false, false],
      ['jar_42@3:0', 2, false, false],
    ]
  );

  const collapsed = flattenClassloaderTree(roots, new Set(['bootstrap@0:0']));
  assert.deepEqual(
    collapsed.map((r) => [r.node.loader_id, r.depth, r.hasChildren, r.expanded]),
    [
      ['bootstrap@0:0', 0, true, true],
      ['app@1:0', 1, true, false],
    ]
  );

  const byJar = filterClassloaderTree(roots, 'payload-tools');
  assert.deepEqual(collectAllClassloaderIds(byJar), ['bootstrap@0:0', 'app@1:0', 'jar_42@3:0']);

  const byContext = filterClassloaderTree(roots, '/admin');
  assert.deepEqual(collectAllClassloaderIds(byContext), ['bootstrap@0:0', 'app@1:0', 'web@2:1']);
});

test('buildObjectRootGroups categorizes web contexts, mounted JARs, classloaders, active threads, and all threads', () => {
  const roots: JavaInspectorObjectRootItem[] = [
    { kind: 'servlet_context', context_path: '/app', label: 'Demo App', loader_id: 'web@2:1' },
    { kind: 'spring_context', context_path: '/app', label: 'Root WebApplicationContext' },
    { kind: 'classloader', loader_id: 'bootstrap@0:0', label: 'bootstrap' },
    {
      kind: 'classloader',
      loader_id: 'web@2:1',
      label: 'org.apache.catalina.loader.WebappClassLoader',
    },
    { kind: 'classloader', loader_id: 'jar_7@9:0', label: 'java.net.URLClassLoader' },
    { kind: 'thread', thread_id: 1, thread_name: 'main', state: 'RUNNABLE', group: 'main' },
    { kind: 'thread', thread_id: 2, thread_name: 'http-nio-exec-1', state: 'WAITING' },
  ];
  const clTree: JavaInspectorClassloaderNode[] = [
    {
      loader_id: 'bootstrap@0:0',
      class_name: 'bootstrap',
      children: [
        {
          loader_id: 'jar_7@9:0',
          class_name: 'java.net.URLClassLoader',
          jar_id: 'jar_7',
          jar_label: 'fastjson-helper.jar',
          sources: ['jar_host'],
        },
        {
          loader_id: 'jar_8@10:0',
          class_name: 'java.net.URLClassLoader',
          jar_id: 'jar_8',
          jar_label: 'mem-plugin.jar',
          sources: ['jar_host'],
        },
      ],
    },
  ];

  const groups = buildObjectRootGroups(roots, clTree);
  assert.deepEqual(
    groups.map((g) => g.key),
    ['web_contexts', 'mounted_jars', 'classloaders', 'active_threads', 'all_threads']
  );
  assert.equal(groups[0].options.length, 2);
  assert.equal(groups[1].options.length, 2);
  assert.equal(groups[1].options[0].jarId, 'jar_7');
  assert.equal(groups[1].options[1].jarId, 'jar_8');
  assert.equal(groups[2].options.length, 1);
  assert.equal(groups[2].options[0].loaderId, 'web@2:1');
  assert.deepEqual(
    groups[3].options.map((o) => o.threadId),
    [1]
  );
  assert.deepEqual(
    groups[4].options.map((o) => o.threadId),
    [1, 2]
  );

  const jarVal = findObjectRootOptionValue(groups, {
    rootKind: 'classloader',
    loaderId: 'jar_7@9:0',
  });
  assert.equal(jarVal, 'jar:jar_7@9:0');
  assert.equal(getObjectRootOptionByValue(groups, jarVal)?.loaderId, 'jar_7@9:0');

  const activeThreadVal = findObjectRootOptionValue(groups, {
    rootKind: 'thread',
    threadId: 1,
  });
  assert.equal(activeThreadVal, 'active_thread:1');
});

test('buildObjectRootGroups assigns unique option values for sibling Spring contexts sharing context_path', () => {
  const roots: JavaInspectorObjectRootItem[] = [
    {
      kind: 'spring_context',
      id: 'org.springframework.web.context.WebApplicationContext:/cloudrasp-vulns',
      context_path: '/cloudrasp-vulns',
      label: 'Root WebApplicationContext',
      loader_id: 'webapp@1:0',
    },
    {
      kind: 'spring_context',
      id: 'org.springframework.web.context.WebApplicationContext:/cloudrasp-vulns/springmvc',
      context_path: '/cloudrasp-vulns',
      label: 'WebApplicationContext for namespace springmvc-servlet',
      loader_id: 'webapp@1:0',
    },
  ];
  const groups = buildObjectRootGroups(roots);
  assert.equal(groups.length, 1);
  assert.equal(groups[0].options.length, 2);
  const [opt0, opt1] = groups[0].options;
  assert.notEqual(opt0.value, opt1.value);
  assert.equal(
    findObjectRootOptionValue(groups, {
      rootKind: 'spring_context',
      contextPath: '/cloudrasp-vulns',
      contextId: opt1.contextId,
    }),
    opt1.value
  );
  assert.equal(getObjectRootOptionByValue(groups, opt1.value)?.contextId, opt1.contextId);
});

test('JAVA_INSPECTOR_OBJECT_PRESETS exposes all 5 practical investigation presets', () => {
  assert.equal(JAVA_INSPECTOR_OBJECT_PRESETS.length, 5);
  assert.deepEqual(
    JAVA_INSPECTOR_OBJECT_PRESETS.map((p) => [p.id, p.classFilter, p.includeSubtypes]),
    [
      ['spring_beans', '*ApplicationContext*', true],
      ['jdbc_datasources', '*DataSource*', true],
      ['property_sources', '*PropertySource*', true],
      ['shiro_security_manager', '*SecurityManager*', true],
      ['servlet_components', '*ServletContext*', true],
    ]
  );
});

test('countThreadStates and filterThreads tally and filter accurately', () => {
  const threads: JavaInspectorThreadItem[] = [
    { id: 1, name: 'main', state: 'RUNNABLE', group: 'main' },
    { id: 2, name: 'http-nio-8080-exec-1', state: 'WAITING', group: 'main' },
    { id: 3, name: 'http-nio-8080-exec-2', state: 'TIMED_WAITING', group: 'main' },
    { id: 4, name: 'lock-worker', state: 'BLOCKED', group: 'workers' },
    { id: 5, name: 'init-worker', state: 'NEW', group: 'workers' },
  ];

  assert.deepEqual(countThreadStates(threads), {
    ALL: 5,
    RUNNABLE: 1,
    WAITING: 1,
    TIMED_WAITING: 1,
    BLOCKED: 1,
    OTHER: 1,
  });

  assert.equal(filterThreads(threads, 'ALL').length, 5);
  assert.deepEqual(
    filterThreads(threads, 'BLOCKED').map((t) => t.id),
    [4]
  );
  assert.deepEqual(
    filterThreads(threads, 'ALL', 'http-nio').map((t) => t.id),
    [2, 3]
  );
  assert.deepEqual(
    filterThreads(threads, 'WAITING', 'exec-1').map((t) => t.id),
    [2]
  );
  assert.deepEqual(
    filterThreads(threads, 'ALL', 'workers').map((t) => t.id),
    [4, 5]
  );
});

test('filterHeapHistogramRows and normalizeJvmClassNameForInspect handle class names and arrays', () => {
  const rows: JavaInspectorHeapHistogramRow[] = [
    { class_name: '[B', display_name: 'byte[]', instances: 1000, bytes: 65536 },
    {
      class_name: '[Ljava.lang.String;',
      display_name: 'java.lang.String[]',
      instances: 500,
      bytes: 16000,
      module: 'java.base',
    },
    {
      class_name: 'org.springframework.web.context.support.StandardServletEnvironment',
      instances: 2,
      bytes: 2048,
    },
  ];

  assert.equal(filterHeapHistogramRows(rows, '').length, 3);
  assert.deepEqual(
    filterHeapHistogramRows(rows, 'spring').map((r) => r.class_name),
    ['org.springframework.web.context.support.StandardServletEnvironment']
  );
  assert.deepEqual(
    filterHeapHistogramRows(rows, 'java.base').map((r) => r.class_name),
    ['[Ljava.lang.String;']
  );

  assert.equal(normalizeJvmClassNameForInspect('[B'), '');
  assert.equal(normalizeJvmClassNameForInspect('byte[]'), '');
  assert.equal(normalizeJvmClassNameForInspect('[Ljava.lang.String;'), 'java.lang.String');
  assert.equal(normalizeJvmClassNameForInspect('java.lang.String[]'), 'java.lang.String');
  assert.equal(normalizeJvmClassNameForInspect('com.example.App'), 'com.example.App');
});

test('summarizeRuntimeCapabilities handles positive capabilities and inverted module restriction flag', () => {
  const summary = summarizeRuntimeCapabilities({
    thread_mxbean: true,
    deadlock_detection: true,
    lock_details: true,
    thread_cpu_time: false,
    diagnostic_command: true,
    heap_dump: true,
    classloader_classes_readable: true,
    thread_locals_readable: true,
    module_access_restricted: false,
  });
  assert.equal(summary.total, 9);
  assert.equal(summary.ready, 8);
  const modItem = summary.items.find((i) => i.key === 'module_access_restricted');
  assert.equal(modItem?.ok, true);
  assert.equal(modItem?.inverted, true);

  const restrictedSummary = summarizeRuntimeCapabilities({
    thread_mxbean: true,
    module_access_restricted: true,
  });
  assert.equal(restrictedSummary.ready, 1);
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

test('base64ToUint8Array, formatBytecodeHexPreview, and sanitizeClassFilename handle JVM classes', () => {
  const bytes = base64ToUint8Array('yv66vg==');
  assert.deepEqual(Array.from(bytes), [0xca, 0xfe, 0xba, 0xbe]);
  assert.match(formatBytecodeHexPreview(bytes), /^00000000  ca fe ba be/);
  assert.equal(sanitizeClassFilename('com.example.Foo$Bar'), 'Foo$Bar.class');
  assert.equal(sanitizeClassFilename(''), 'Class.class');
});
