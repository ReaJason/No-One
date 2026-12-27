import assert from 'node:assert/strict';
import test from 'node:test';

import {
  JAVA_EXEC_MCP_TOOL_SOURCES,
  JAVA_EXEC_PANELS,
  buildJarCallTemplate,
  buildJavaExecParentSpec,
  buildJavaJARParentSpec,
  bytesToBase64,
  canSendSnippetToBytecode,
  classifyJavaExecSource,
  decodeBase64Header,
  decodeHexHeader,
  deriveJavaTargetEnvFromDiagnostics,
  detectDroppedCodeFileKind,
  extractUiParentStateFromSpec,
  formatJavaMajorVersion,
  inspectClassBytesHeader,
  isJavaExecPanelId,
  mapHistoryEntryToRefill,
  parseJarIdList,
  parseJavaExecParams,
  parseJavaExecQueryParams,
  parseJavaMajorRelease,
  resolveJavaExecInitialAction,
  shouldStageSnippetInJar,
} from './javaExecHelpers.ts';

test('parses 3-view panel and legacy panel aliases and falls back to code', () => {
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=code&action=probe'), {
    panel: 'code',
    action: 'probe',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=snippet&action=compile'), {
    panel: 'code',
    action: 'compile',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=bytecode'), {
    panel: 'code',
    action: 'mode_bytecode',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=jar&action=%20jar_list%20'), {
    panel: 'jar',
    action: 'jar_list',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=jna&action=%20%20'), {
    panel: 'native',
    action: 'tab_jna',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=history&mode=cached'), {
    panel: 'code',
    action: 'open_history',
  });
  assert.deepEqual(parseJavaExecQueryParams('?tab=java_exec&panel=invalid'), {
    panel: 'code',
  });
  assert.deepEqual(parseJavaExecQueryParams(''), { panel: 'code' });
});

test('resolves one-shot initial actions to 3-view target panels and ignores legacy probe/unknown actions', () => {
  assert.deepEqual(resolveJavaExecInitialAction('code', 'probe'), {
    targetPanel: 'code',
    kind: null,
  });
  assert.deepEqual(resolveJavaExecInitialAction('code', 'jar_list'), {
    targetPanel: 'jar',
    kind: 'jar_list',
  });
  assert.deepEqual(resolveJavaExecInitialAction('code', 'jna_status'), {
    targetPanel: 'native',
    kind: 'jna_status',
  });
  assert.deepEqual(resolveJavaExecInitialAction('code', 'native_probe'), {
    targetPanel: 'native',
    kind: null,
  });
  assert.deepEqual(resolveJavaExecInitialAction('jar', 'mode_bytecode'), {
    targetPanel: 'code',
    kind: 'mode_bytecode',
  });
  assert.deepEqual(resolveJavaExecInitialAction('code', 'tab_jna'), {
    targetPanel: 'native',
    kind: 'tab_jna',
  });
  assert.deepEqual(resolveJavaExecInitialAction('jar', 'open_history'), {
    targetPanel: 'jar',
    kind: 'open_history',
  });
  assert.deepEqual(resolveJavaExecInitialAction('code', 'unknown_action'), {
    targetPanel: 'code',
    kind: null,
  });
  assert.deepEqual(resolveJavaExecInitialAction('code', undefined), {
    targetPanel: 'code',
    kind: null,
  });
});

test('recognizes all 3 Java Exec primary panels', () => {
  for (const panel of JAVA_EXEC_PANELS) {
    assert.equal(isJavaExecPanelId(panel), true);
  }
  assert.equal(isJavaExecPanelId('unknown'), false);
  assert.equal(isJavaExecPanelId(''), false);
  assert.equal(isJavaExecPanelId(null), false);
  assert.deepEqual(JAVA_EXEC_PANELS, ['code', 'jar', 'native']);
});

test('inspects JVM classfile headers and detects dropped .class vs .java files', () => {
  const classBytes = new Uint8Array([0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34, 0x00, 0x10]);
  const info = inspectClassBytesHeader(classBytes);
  assert.equal(info.valid, true);
  assert.equal(info.majorVersion, 52);
  assert.equal(info.javaRelease, 'Java 8');

  assert.equal(detectDroppedCodeFileKind('Payload.class', new Uint8Array([0, 1])), 'bytecode');
  assert.equal(detectDroppedCodeFileKind('mystery.bin', classBytes), 'bytecode');
  assert.equal(
    detectDroppedCodeFileKind('Task.java', new TextEncoder().encode('return "ok";')),
    'source'
  );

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

test('builds multi-JAR and loader_id ParentSpec cleanly', () => {
  assert.deepEqual(parseJarIdList('jar_2, jar_3\njar_1', ['jar_1', 'jar_2']), [
    'jar_1',
    'jar_2',
    'jar_3',
  ]);

  assert.deepEqual(buildJavaExecParentSpec({ mode: 'tccl' }), {
    spec: { kind: 'tccl' },
  });
  assert.deepEqual(buildJavaExecParentSpec({ mode: 'system' }), {
    spec: { kind: 'system' },
  });
  assert.deepEqual(buildJavaExecParentSpec({ mode: 'jdk_only' }), {
    spec: { kind: 'jdk_only' },
  });
  assert.deepEqual(
    buildJavaExecParentSpec({
      mode: 'jars',
      jarIds: ['jar_alpha', 'jar_beta'],
      manualJarIds: 'jar_beta, jar_gamma',
    }),
    {
      spec: { kind: 'jars', jar_ids: ['jar_alpha', 'jar_beta', 'jar_gamma'] },
    }
  );
  assert.deepEqual(buildJavaExecParentSpec({ mode: 'jars', jarIds: [] }), {
    spec: null,
    error: 'missing_jar_ids',
  });
  assert.deepEqual(
    buildJavaExecParentSpec({
      mode: 'loader',
      loaderId: '  org.apache.catalina.loader.WebappClassLoader@1a2b:3c4d  ',
    }),
    {
      spec: {
        kind: 'loader',
        loader_id: 'org.apache.catalina.loader.WebappClassLoader@1a2b:3c4d',
      },
    }
  );
  assert.deepEqual(buildJavaExecParentSpec({ mode: 'loader', loaderId: '   ' }), {
    spec: null,
    error: 'missing_loader_id',
  });

  assert.deepEqual(buildJavaJARParentSpec({ mode: 'jars', jarIds: ['jar_1', 'jar_2'] }), {
    spec: { kind: 'jars', jar_ids: ['jar_1', 'jar_2'] },
  });
  assert.deepEqual(buildJavaJARParentSpec({ mode: 'loader', loaderId: 'bootstrap@0:0' }), {
    spec: { kind: 'loader', loader_id: 'bootstrap@0:0' },
  });
});

test('extracts UI parent state from ParentSpec variants', () => {
  assert.deepEqual(extractUiParentStateFromSpec({ kind: 'jars', jar_ids: ['jar_1', 'jar_2'] }), {
    mode: 'jars',
    jarIds: ['jar_1', 'jar_2'],
    loaderId: '',
  });
  assert.deepEqual(extractUiParentStateFromSpec({ kind: 'jar', jar_id: 'jar_a,jar_b' }), {
    mode: 'jars',
    jarIds: ['jar_a', 'jar_b'],
    loaderId: '',
  });
  assert.deepEqual(extractUiParentStateFromSpec({ kind: 'loader', loader_id: 'bootstrap@0:0' }), {
    mode: 'loader',
    jarIds: [],
    loaderId: 'bootstrap@0:0',
  });
  assert.deepEqual(extractUiParentStateFromSpec({ kind: 'target_system' }), {
    mode: 'system',
    jarIds: [],
    loaderId: '',
  });
  assert.deepEqual(extractUiParentStateFromSpec(null), {
    mode: 'tccl',
    jarIds: [],
    loaderId: '',
  });
});

test('parses params as JSON object or key=value lines and generates JAR call templates', () => {
  assert.deepEqual(parseJavaExecParams('{"cmd":"id","count":3,"flag":true}'), {
    params: { cmd: 'id', count: '3', flag: 'true' },
  });
  assert.deepEqual(parseJavaExecParams('foo=bar\nkey=val=2\n'), {
    params: { foo: 'bar', key: 'val=2' },
  });
  assert.equal(parseJavaExecParams('{invalid').error, 'invalid_json');
  assert.equal(parseJavaExecParams('["not","object"]').error, undefined);

  const tpl = buildJarCallTemplate('demo.pkg.Helper', 'execute');
  assert.match(tpl, /^import demo\.pkg\.Helper;/);
  assert.match(tpl, /new Helper\(\)/);
  assert.match(tpl, /instance\.execute\(\)/);

  const defaultPkgTpl = buildJarCallTemplate('RootHelper');
  assert.doesNotMatch(defaultPkgTpl, /^import /);
  assert.match(defaultPkgTpl, /Class\.forName\("RootHelper"\)/);
});

test('maps history entries accurately for editor refill', () => {
  const snippetRefill = mapHistoryEntryToRefill({
    panel: 'snippet',
    action: 'run',
    request: {
      template: 'body',
      imports: ['java.util.Properties', 'import java.io.File;'],
      body: 'return System.getProperty("user.name");',
      method: 'call',
      args: ['arg1', 'arg2'],
      params: { env: 'prod', level: '2' },
      target_release: 11,
      timeout_ms: 15000,
      parent: { kind: 'jars', jar_ids: ['jar_1', 'jar_2'] },
    },
  });
  assert.deepEqual(snippetRefill, {
    kind: 'code_source',
    targetPanel: 'code',
    source:
      'import java.util.Properties;\nimport java.io.File;\n\nreturn System.getProperty("user.name");',
    method: 'call',
    argsText: 'arg1\narg2',
    paramsText: 'env=prod\nlevel=2',
    targetRelease: '11',
    timeoutMs: '15000',
    parent: { mode: 'jars', jarIds: ['jar_1', 'jar_2'], loaderId: '' },
  });

  const loaderSourceRefill = mapHistoryEntryToRefill({
    panel: 'snippet',
    action: 'compile',
    request: {
      source: 'public class Demo { public String execute() { return "hi"; } }',
      parent: { kind: 'loader', loader_id: 'AppClassLoader@11:22' },
    },
  });
  assert.equal(loaderSourceRefill?.kind, 'code_source');
  if (loaderSourceRefill?.kind === 'code_source') {
    assert.equal(loaderSourceRefill.targetRelease, 'auto');
    assert.deepEqual(loaderSourceRefill.parent, {
      mode: 'loader',
      jarIds: [],
      loaderId: 'AppClassLoader@11:22',
    });
  }

  const bytecodeRefill = mapHistoryEntryToRefill({
    panel: 'bytecode',
    action: 'exec',
    request: {
      class_name: 'demo.Task',
      method: 'run',
      args: 'hello',
      source_artifact_id: 'jeart_99',
      timeout_ms: 25000,
      parent: { kind: 'loader', loader_id: 'bootstrap@0:0' },
    },
  });
  assert.deepEqual(bytecodeRefill, {
    kind: 'code_bytecode',
    targetPanel: 'code',
    className: 'demo.Task',
    method: 'run',
    argsText: 'hello',
    timeoutMs: '25000',
    parent: { mode: 'loader', jarIds: [], loaderId: 'bootstrap@0:0' },
    artifactId: 'jeart_99',
    classBytesB64: undefined,
    classBytesHex: undefined,
  });

  const peRefill = mapHistoryEntryToRefill({
    panel: 'native',
    action: 'pe',
    request: {
      payload_path: 'C:\\Temp\\mod.dll',
      export_name: 'RunTask',
      arg_text: '--verbose',
    },
  });
  assert.deepEqual(peRefill, {
    kind: 'native_pe',
    targetPanel: 'native',
    payloadPath: 'C:\\Temp\\mod.dll',
    exportName: 'RunTask',
    argText: '--verbose',
  });

  assert.equal(mapHistoryEntryToRefill({ panel: 'probe', action: 'probe', request: {} }), null);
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

test('parses Java major release and derives target env from System Diagnostics with site.capabilities fallback', () => {
  assert.equal(parseJavaMajorRelease('1.8.0_412'), 8);
  assert.equal(parseJavaMajorRelease('17.0.10'), 17);
  assert.equal(parseJavaMajorRelease('21'), 21);
  assert.equal(parseJavaMajorRelease('1.5.0_22'), 8);
  assert.equal(parseJavaMajorRelease('29.0.1'), 25);
  assert.equal(parseJavaMajorRelease(undefined, 11), 11);
  assert.equal(parseJavaMajorRelease(undefined), 8);

  const baseCaps = {
    memory_resident: true,
    local_cache_store: 'memory',
    websocket_upgrade: false,
    http2_trailers: false,
    chunked_streaming: true,
  };
  const fromSnap = deriveJavaTargetEnvFromDiagnostics(
    {
      capabilities: {
        status: 'ok',
        capabilities: baseCaps,
        runtime: {
          language: 'java',
          version: '1.8.0_202',
          os: 'Linux',
          arch: 'x86_64',
          work_dir: '/fallback/work',
        },
      },
      runtime_info: { version: '1.8.0_202' },
    },
    {
      runtime: { language_version: '17.0.11', major: 17, bitness: 64 },
      host: { os_name: 'Mac OS X', os_family: 'darwin', arch: 'aarch64' },
      filesystem: { temp_dir: '/var/tmp', working_dir: '/srv/app' },
    }
  );
  assert.deepEqual(fromSnap, {
    javaVersion: '17.0.11',
    recommendedTargetRelease: 17,
    osName: 'Mac OS X',
    osFamily: 'darwin',
    osArch: 'aarch64',
    normalizedArch: 'aarch64',
    bits: '64',
    tempDir: '/var/tmp',
    workDir: '/srv/app',
  });

  const fromCaps = deriveJavaTargetEnvFromDiagnostics(
    {
      capabilities: {
        status: 'ok',
        capabilities: baseCaps,
        runtime: {
          language: 'java',
          version: '11.0.23',
          os: 'Windows Server 2022',
          arch: 'x86',
          work_dir: 'C:\\app',
        },
      },
      runtime_info: {},
    },
    null
  );
  assert.deepEqual(fromCaps, {
    javaVersion: '11.0.23',
    recommendedTargetRelease: 11,
    osName: 'Windows Server 2022',
    osFamily: 'windows',
    osArch: 'x86',
    normalizedArch: 'x86',
    bits: '32',
    tempDir: '',
    workDir: 'C:\\app',
  });

  const emptyEnv = deriveJavaTargetEnvFromDiagnostics(null, null);
  assert.deepEqual(emptyEnv, {
    javaVersion: '',
    recommendedTargetRelease: 8,
    osName: '',
    osFamily: '',
    osArch: '',
    normalizedArch: '',
    bits: '',
    tempDir: '',
    workDir: '',
  });
});
