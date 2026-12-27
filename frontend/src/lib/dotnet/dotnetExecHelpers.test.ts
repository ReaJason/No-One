import assert from 'node:assert/strict';
import test from 'node:test';

import { EN_MESSAGES, type I18nKey, type TranslateFn } from '../i18n/en.ts';
import { ZH_MESSAGES } from '../i18n/zh.ts';
import {
  DOTNET_EXEC_MCP_TOOL_SOURCES,
  DOTNET_EXEC_PANELS,
  asString,
  buildDotNetExecParentSpec,
  bytesToBase64,
  classifyDotNetExecSource,
  decodeBase64Bytes,
  decodeHexBytes,
  deriveDotNetTargetEnvFromStatusAndDiag,
  detectDroppedDotNetFileKind,
  inspectDotNetPEHeader,
  isDotNetExecPanelId,
  mapDotNetHistoryEntryToRefill,
  parseDotNetExecParams,
  parseDotNetExecQueryParams,
  parseDotNetIdList,
  parseNonEmptyLines,
  resolveDotNetExecInitialAction,
} from './dotnetExecHelpers.ts';

function makeTranslator(messages: Record<I18nKey, string>): TranslateFn {
  return (key, params) => {
    const template = messages[key];
    if (!params) return template;
    return template.replace(/\{(\w+)\}/g, (_, k: string) =>
      params[k] !== undefined ? String(params[k]) : `{${k}}`
    );
  };
}

const tEn = makeTranslator(EN_MESSAGES);
const tZh = makeTranslator(ZH_MESSAGES);

function buildMinimalDotNetPE(options: {
  is64?: boolean;
  isDll?: boolean;
  includeClr?: boolean;
  ilOnly?: boolean;
}): Uint8Array {
  const buf = new Uint8Array(512);
  const view = new DataView(buf.buffer);
  // MZ header
  buf[0] = 0x4d;
  buf[1] = 0x5a;
  const peOffset = 0x80;
  view.setUint32(0x3c, peOffset, true);

  // PE\0\0
  buf[peOffset] = 0x50;
  buf[peOffset + 1] = 0x45;
  buf[peOffset + 2] = 0x00;
  buf[peOffset + 3] = 0x00;

  const is64 = Boolean(options.is64);
  const coffOffset = peOffset + 4;
  view.setUint16(coffOffset, is64 ? 0x8664 : 0x014c, true); // machine
  view.setUint16(coffOffset + 2, 0, true); // sectionCount = 0 (direct RVA == file offset)
  const sizeOfOptionalHeader = is64 ? 240 : 224;
  view.setUint16(coffOffset + 16, sizeOfOptionalHeader, true);
  view.setUint16(coffOffset + 18, options.isDll ? 0x2000 : 0x0002, true);

  const optOffset = peOffset + 24;
  view.setUint16(optOffset, is64 ? 0x020b : 0x010b, true);
  const rvaCountOff = optOffset + (is64 ? 108 : 92);
  const dataDirOff = optOffset + (is64 ? 112 : 96);
  view.setUint32(rvaCountOff, 16, true);

  if (options.includeClr) {
    const cliOffset = 0x1a0;
    const cliDirOff = dataDirOff + 14 * 8;
    view.setUint32(cliDirOff, cliOffset, true);
    view.setUint32(cliDirOff + 4, 72, true);

    view.setUint32(cliOffset, 72, true);
    view.setUint16(cliOffset + 4, 2, true);
    view.setUint16(cliOffset + 6, 5, true);
    view.setUint32(cliOffset + 16, options.ilOnly === false ? 0 : 0x00000001, true);
  }
  return buf;
}

test('parses 5-panel dotnet_exec query params and legacy/history aliases', () => {
  assert.deepEqual(DOTNET_EXEC_PANELS, ['assembly', 'snippet', 'interop', 'bundle', 'native']);
  for (const panel of DOTNET_EXEC_PANELS) {
    assert.equal(isDotNetExecPanelId(panel), true);
  }
  assert.equal(isDotNetExecPanelId('invalid'), false);
  assert.equal(isDotNetExecPanelId(null), false);

  assert.deepEqual(
    parseDotNetExecQueryParams('?tab=dotnet_exec&panel=snippet&action=compiler_status'),
    {
      panel: 'snippet',
      action: 'compiler_status',
    }
  );
  assert.deepEqual(parseDotNetExecQueryParams('?tab=dotnet_exec&panel=code'), {
    panel: 'snippet',
  });
  assert.deepEqual(parseDotNetExecQueryParams('?tab=dotnet_exec&panel=history'), {
    panel: 'assembly',
    action: 'open_history',
  });
  assert.deepEqual(parseDotNetExecQueryParams('?tab=dotnet_exec&panel=unknown'), {
    panel: 'assembly',
  });
  assert.deepEqual(resolveDotNetExecInitialAction('bundle', 'open_history'), {
    targetPanel: 'bundle',
    kind: 'open_history',
  });
  assert.deepEqual(resolveDotNetExecInitialAction('assembly', 'interop_status'), {
    targetPanel: 'interop',
    kind: 'interop_status',
  });
});

test('inspects managed IL-only PE, mixed-mode PE, native PE, and invalid bytes', () => {
  const managed = buildMinimalDotNetPE({ is64: true, isDll: true, includeClr: true, ilOnly: true });
  const managedInfo = inspectDotNetPEHeader(managed);
  assert.equal(managedInfo.valid, true);
  assert.equal(managedInfo.isPE, true);
  assert.equal(managedInfo.hasClrHeader, true);
  assert.equal(managedInfo.isILOnly, true);
  assert.equal(managedInfo.isMixedMode, false);
  assert.equal(managedInfo.arch, 'x86_64');
  assert.equal(managedInfo.imageType, 'DLL');

  const mixed = buildMinimalDotNetPE({
    is64: false,
    isDll: false,
    includeClr: true,
    ilOnly: false,
  });
  const mixedInfo = inspectDotNetPEHeader(mixed);
  assert.equal(mixedInfo.valid, false);
  assert.equal(mixedInfo.isMixedMode, true);
  assert.equal(mixedInfo.errorReason, 'mixed_mode');

  const nativeOnly = buildMinimalDotNetPE({ is64: true, isDll: true, includeClr: false });
  const nativeInfo = inspectDotNetPEHeader(nativeOnly);
  assert.equal(nativeInfo.valid, false);
  assert.equal(nativeInfo.isNativeOnly, true);
  assert.equal(nativeInfo.errorReason, 'native_image');

  const nonPe = inspectDotNetPEHeader(new TextEncoder().encode('Console.WriteLine(1);'));
  assert.equal(nonPe.valid, false);
  assert.equal(nonPe.isPE, false);
  assert.equal(nonPe.errorReason, 'truncated');
});

test('encodes/decodes base64 and hex and detects dropped file kinds', () => {
  const raw = new Uint8Array([0x4d, 0x5a, 0x90, 0x00]);
  const b64 = bytesToBase64(raw);
  assert.deepEqual(decodeBase64Bytes(b64), raw);
  assert.deepEqual(decodeHexBytes('0x4d5a9000'), raw);
  assert.equal(decodeHexBytes('zzzz'), null);

  assert.equal(detectDroppedDotNetFileKind('Plugin.dll', new Uint8Array([0, 1])), 'assembly');
  assert.equal(detectDroppedDotNetFileKind('Pkg.nupkg', new Uint8Array([0, 1])), 'bundle');
  assert.equal(detectDroppedDotNetFileKind('mystery.bin', raw), 'assembly');
  assert.equal(
    detectDroppedDotNetFileKind('zip.bin', new Uint8Array([0x50, 0x4b, 0x03, 0x04])),
    'bundle'
  );
  assert.equal(
    detectDroppedDotNetFileKind('Program.cs', new TextEncoder().encode('return "ok";')),
    'source'
  );
});

test('builds parent specs and parses id lists and snippet params', () => {
  assert.deepEqual(parseDotNetIdList('bnd_1, bnd_2\nbnd_1', ['bnd_3']), [
    'bnd_3',
    'bnd_1',
    'bnd_2',
  ]);
  assert.deepEqual(buildDotNetExecParentSpec({ kind: 'target_default' }), {
    spec: { kind: 'target_default' },
  });
  assert.deepEqual(buildDotNetExecParentSpec({ kind: 'bcl_only' }), {
    spec: { kind: 'bcl_only' },
  });
  assert.deepEqual(buildDotNetExecParentSpec({ kind: 'bundle', manualBundleIds: '' }), {
    spec: null,
    error: 'missing_bundle_ids',
  });
  assert.deepEqual(buildDotNetExecParentSpec({ kind: 'bundle', manualBundleIds: 'bnd_1' }), {
    spec: { kind: 'bundle', bundle_id: 'bnd_1', bundle_ids: ['bnd_1'] },
  });

  assert.deepEqual(parseDotNetExecParams('a=1\nb=hello=world'), {
    params: { a: '1', b: 'hello=world' },
  });
  assert.deepEqual(parseDotNetExecParams('{"token":"abc","count":2}'), {
    params: { token: 'abc', count: '2' },
  });
  assert.equal(parseDotNetExecParams('{bad').error, 'invalid_json');
});

test('classifies MCP and UI history sources and maps refill payloads', () => {
  assert.equal(DOTNET_EXEC_MCP_TOOL_SOURCES.length, 14);
  assert.deepEqual(classifyDotNetExecSource('run_dotnet_snippet', tEn), {
    label: 'MCP: run_dotnet_snippet',
    variant: 'secondary',
  });
  assert.deepEqual(classifyDotNetExecSource('run_dotnet_snippet', tZh), {
    label: 'MCP：run_dotnet_snippet',
    variant: 'secondary',
  });
  assert.deepEqual(classifyDotNetExecSource('plugins', tEn), {
    label: 'Plugins',
    variant: 'outline',
  });
  assert.deepEqual(classifyDotNetExecSource('plugins', tZh), {
    label: '插件管理',
    variant: 'outline',
  });
  assert.deepEqual(classifyDotNetExecSource('dotnet_native', tZh), {
    label: '.NET 原生执行',
    variant: 'outline',
  });
  assert.deepEqual(classifyDotNetExecSource('dotnet_exec', tEn), {
    label: '.NET Exec',
    variant: 'default',
  });
  assert.deepEqual(classifyDotNetExecSource('dotnet_exec', tZh), {
    label: '.NET 代码执行',
    variant: 'default',
  });
  assert.deepEqual(parseNonEmptyLines('  a \n\n b \r\n  '), ['a', 'b']);
  assert.equal(asString(42), '42');
  assert.equal(asString(null, '-'), '-');

  assert.deepEqual(
    mapDotNetHistoryEntryToRefill({
      panel: 'snippet',
      action: 'run',
      request: {
        mode: 'body',
        body: 'return "ok";',
        imports: ['System.IO'],
        references: ['bnd_1'],
        include_app_references: true,
        params: { k: 'v' },
      },
    }),
    {
      kind: 'snippet_run',
      targetPanel: 'snippet',
      mode: 'body',
      source: 'return "ok";',
      importsText: 'System.IO',
      referencesText: 'bnd_1',
      includeAppReferences: true,
      method: '',
      argsText: '',
      paramsText: 'k=v',
      timeoutMs: '10000',
    }
  );

  assert.deepEqual(
    mapDotNetHistoryEntryToRefill({
      panel: 'native',
      action: 'shellcode',
      request: {
        declared_os: 'linux',
        declared_arch: 'x86_64',
        declared_bits: '64',
        execution_mode: 'in_process',
        arg_text: 'hi',
      },
    }),
    {
      kind: 'native_shellcode',
      targetPanel: 'native',
      declaredOs: 'linux',
      declaredArch: 'x86_64',
      declaredBits: '64',
      executionMode: 'in_process',
      payloadPath: '',
      argText: 'hi',
    }
  );
});

test('derives .NET target env from status and snapshot fallback', () => {
  const env = deriveDotNetTargetEnvFromStatusAndDiag(
    {
      capabilities: {
        status: 'ok',
        runtime: { language: 'dotnet', version: '8.0.10', os: 'Linux', arch: 'arm64' },
        capabilities: {
          memory_resident: true,
          local_cache_store: 'memory',
          websocket_upgrade: true,
          http2_trailers: true,
          chunked_streaming: true,
          host_track: 'aspnet_core',
        },
      },
    },
    null,
    null
  );
  assert.equal(env.osFamily, 'linux');
  assert.equal(env.normalizedArch, 'aarch64');
  assert.equal(env.bits, '64');
  assert.equal(env.hostTrack, 'aspnet_core');
});
