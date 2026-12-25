import assert from 'node:assert/strict';
import test from 'node:test';

import {
  JAVA_EXEC_PANELS,
  JAVA_EXEC_MCP_TOOL_SOURCES,
  bytesToBase64,
  canSendSnippetToBytecode,
  classifyJavaExecSource,
  decodeBase64Header,
  decodeHexHeader,
  formatJavaMajorVersion,
  inspectClassBytesHeader,
  isJavaExecPanelId,
  parseJavaExecQueryParams,
  resolveJavaExecInitialAction,
  shouldStageSnippetInJar,
} from './javaExecHelpers.ts';

test('parses valid panel and action params and falls back to bytecode', () => {
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=snippet&action=compile'), {
    panel: 'snippet',
    action: 'compile',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=jar&action=%20jar_list%20'), {
    panel: 'jar',
    action: 'jar_list',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=jna&action=%20%20'), {
    panel: 'jna',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=invalid'), {
    panel: 'bytecode',
  });
  assert.deepEqual(parseJavaExecQueryParams(''), { panel: 'bytecode' });
});

test('resolves one-shot initial actions to target panels and ignores unknown actions', () => {
  assert.deepEqual(resolveJavaExecInitialAction('snippet', 'probe'), {
    targetPanel: 'snippet',
    kind: 'probe',
  });
  assert.deepEqual(resolveJavaExecInitialAction('bytecode', 'jar_list'), {
    targetPanel: 'jar',
    kind: 'jar_list',
  });
  assert.deepEqual(resolveJavaExecInitialAction('bytecode', 'jna_status'), {
    targetPanel: 'jna',
    kind: 'jna_status',
  });
  assert.deepEqual(resolveJavaExecInitialAction('history', 'native_probe'), {
    targetPanel: 'native',
    kind: 'native_probe',
  });
  assert.deepEqual(resolveJavaExecInitialAction('snippet', 'unknown_action'), {
    targetPanel: 'snippet',
    kind: null,
  });
  assert.deepEqual(resolveJavaExecInitialAction('bytecode', undefined), {
    targetPanel: 'bytecode',
    kind: null,
  });
});

test('recognizes all Java Exec panels', () => {
  for (const panel of JAVA_EXEC_PANELS) {
    assert.equal(isJavaExecPanelId(panel), true);
  }
  assert.equal(isJavaExecPanelId('unknown'), false);
  assert.equal(isJavaExecPanelId(''), false);
  assert.equal(isJavaExecPanelId(null), false);
  assert.deepEqual(JAVA_EXEC_PANELS, ['bytecode', 'snippet', 'jna', 'jar', 'native', 'history']);
});

test('inspects JVM classfile headers in binary, base64, and hex', () => {
  const bytes = new Uint8Array([0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34, 0x00, 0x10]);
  const info = inspectClassBytesHeader(bytes);
  assert.equal(info.valid, true);
  assert.equal(info.majorVersion, 52);
  assert.equal(info.javaRelease, 'Java 8');

  assert.equal(decodeBase64Header('yv66vgAAADQ=')?.majorVersion, 52);
  assert.equal(decodeHexHeader('0xcafebabe0000003d')?.majorVersion, 61);
  assert.equal(decodeHexHeader('0xcafebabe0000003d')?.javaRelease, 'Java 17');
  assert.equal(decodeHexHeader('deadbeef00000034')?.valid, false);
  assert.equal(formatJavaMajorVersion(49), 'Java 5');
  assert.equal(formatJavaMajorVersion(), '-');
  assert.equal(bytesToBase64(new Uint8Array([0xca, 0xfe, 0xba, 0xbe])), 'yv66vg==');
  assert.equal(decodeBase64Header(''), null);
  assert.equal(decodeHexHeader('zz'), null);
});

test('classifies history sources accurately', () => {
  assert.equal(classifyJavaExecSource('java_exec').label, 'Java Exec');
  assert.equal(classifyJavaExecSource('java_exec').variant, 'default');
  assert.equal(classifyJavaExecSource('plugins').label, 'Plugins');
  assert.equal(classifyJavaExecSource('plugins').variant, 'outline');
  assert.equal(classifyJavaExecSource('run_target_toolkit').label, 'MCP toolkit');
  assert.equal(classifyJavaExecSource('run_target_toolkit').variant, 'secondary');
  assert.equal(classifyJavaExecSource(undefined).label, 'Java Exec');
});

test('classifies all 10 MCP Java Exec tool sources', () => {
  const expected = [
    'inspect_java_code_exec',
    'run_java_bytecode',
    'run_java_snippet',
    'manage_java_jna_tool',
    'invoke_java_native',
    'load_java_jar',
    'invoke_java_jar',
    'unload_java_jar',
    'execute_native_shellcode',
    'execute_native_pe',
  ];
  assert.deepEqual([...JAVA_EXEC_MCP_TOOL_SOURCES], expected);
  for (const source of expected) {
    const meta = classifyJavaExecSource(source);
    assert.equal(meta.label, `MCP: ${source}`);
    assert.equal(meta.variant, 'secondary');
  }
});

test('routes single-class artifacts to Bytecode and multi-class artifacts to JAR', () => {
  const single = {
    artifactId: 'jeart_1',
    primaryClass: 'demo.Main',
    targetRelease: 8,
    singleClassBytesB64: 'yv66vg==',
    classes: [
      {
        class_name: 'demo.Main',
        simple_name: 'Main',
        major_version: 52,
        size_bytes: 120,
        sha256: 'abc',
        is_public: true,
        is_interface_or_abstract: false,
        has_no_arg_constructor: true,
        overrides_to_string: true,
      },
    ],
  };
  assert.equal(canSendSnippetToBytecode(single), true);
  assert.equal(shouldStageSnippetInJar(single), false);

  const multi = {
    artifactId: 'jeart_2',
    primaryClass: 'demo.Main',
    targetRelease: 8,
    classes: [
      ...single.classes,
      {
        ...single.classes[0],
        class_name: 'demo.Helper',
        simple_name: 'Helper',
      },
    ],
  };
  assert.equal(canSendSnippetToBytecode(multi), false);
  assert.equal(shouldStageSnippetInJar(multi), true);
});
