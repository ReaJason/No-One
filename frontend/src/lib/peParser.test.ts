import assert from 'node:assert/strict';
import test from 'node:test';

import { checkPEArchMismatch, parsePEHeader } from './peParser.ts';

function writeAscii(buf: Uint8Array, offset: number, text: string): number {
  for (let i = 0; i < text.length; i += 1) {
    buf[offset + i] = text.charCodeAt(i);
  }
  buf[offset + text.length] = 0;
  return offset + text.length + 1;
}

function buildTestPE(opts: {
  pePlus: boolean;
  machine: number;
  isDll: boolean;
  subsystem?: number;
  dllName?: string;
  exports?: string[];
}): Uint8Array {
  const peOffset = 0x80;
  const optSize = opts.pePlus ? 240 : 224;
  const secTableOffset = peOffset + 24 + optSize;
  const hasExports = Boolean(opts.exports && opts.exports.length > 0);
  const sectionCount = hasExports ? 2 : 1;
  const textRawOff = 0x400;
  const edataRawOff = 0x600;
  const edataRva = 0x2000;
  const totalSize = hasExports ? 0xa00 : 0x600;

  const bytes = new Uint8Array(totalSize);
  const view = new DataView(bytes.buffer);

  // DOS header
  bytes[0] = 0x4d; // M
  bytes[1] = 0x5a; // Z
  view.setUint32(0x3c, peOffset, true);

  // PE signature
  bytes[peOffset] = 0x50;
  bytes[peOffset + 1] = 0x45;
  bytes[peOffset + 2] = 0x00;
  bytes[peOffset + 3] = 0x00;

  // COFF File Header
  const coffOff = peOffset + 4;
  view.setUint16(coffOff, opts.machine, true);
  view.setUint16(coffOff + 2, sectionCount, true);
  view.setUint16(coffOff + 16, optSize, true);
  view.setUint16(coffOff + 18, opts.isDll ? 0x2102 : 0x0102, true);

  // Optional Header
  const optOff = peOffset + 24;
  view.setUint16(optOff, opts.pePlus ? 0x020b : 0x010b, true);
  view.setUint16(optOff + 68, opts.subsystem ?? 3, true);
  const rvaCountOff = optOff + (opts.pePlus ? 108 : 92);
  const dataDirOff = optOff + (opts.pePlus ? 112 : 96);
  view.setUint32(rvaCountOff, 16, true);

  // Section 0: .text
  writeAscii(bytes, secTableOffset, '.text');
  view.setUint32(secTableOffset + 8, 0x100, true);
  view.setUint32(secTableOffset + 12, 0x1000, true);
  view.setUint32(secTableOffset + 16, 0x200, true);
  view.setUint32(secTableOffset + 20, textRawOff, true);

  if (hasExports) {
    const exports = opts.exports!;
    const edataSecOff = secTableOffset + 40;
    writeAscii(bytes, edataSecOff, '.edata');
    view.setUint32(edataSecOff + 8, 0x300, true);
    view.setUint32(edataSecOff + 12, edataRva, true);
    view.setUint32(edataSecOff + 16, 0x400, true);
    view.setUint32(edataSecOff + 20, edataRawOff, true);

    // Export directory in DataDirectory[0]
    view.setUint32(dataDirOff, edataRva, true);
    view.setUint32(dataDirOff + 4, 0x300, true);

    // IMAGE_EXPORT_DIRECTORY (40 bytes at edataRawOff)
    const namesTableRel = 0x40;
    const namesTableRaw = edataRawOff + namesTableRel;
    let cursorRaw = namesTableRaw + exports.length * 4;

    const dllNameRva = edataRva + (cursorRaw - edataRawOff);
    cursorRaw = writeAscii(bytes, cursorRaw, opts.dllName ?? 'sample.dll');

    view.setUint32(edataRawOff + 12, dllNameRva, true); // Name RVA
    view.setUint32(edataRawOff + 16, 1, true); // Base ordinal
    view.setUint32(edataRawOff + 20, exports.length, true); // NumberOfFunctions
    view.setUint32(edataRawOff + 24, exports.length, true); // NumberOfNames
    view.setUint32(edataRawOff + 32, edataRva + namesTableRel, true); // AddressOfNames RVA

    for (let i = 0; i < exports.length; i += 1) {
      const nameRva = edataRva + (cursorRaw - edataRawOff);
      view.setUint32(namesTableRaw + i * 4, nameRva, true);
      cursorRaw = writeAscii(bytes, cursorRaw, exports[i]);
    }
  }

  return bytes;
}

test('parses valid PE32 x86 EXE binary bytes', () => {
  const bytes = buildTestPE({
    pePlus: false,
    machine: 0x014c,
    isDll: false,
    subsystem: 3,
  });
  const parsed = parsePEHeader(bytes);
  assert.ok(parsed);
  assert.equal(parsed.format, 'PE32');
  assert.equal(parsed.arch, 'x86');
  assert.equal(parsed.bits, 32);
  assert.equal(parsed.machine, 0x014c);
  assert.equal(parsed.isDll, false);
  assert.equal(parsed.imageType, 'EXE');
  assert.equal(parsed.subsystem, 3);
  assert.equal(parsed.sectionCount, 1);
  assert.deepEqual(parsed.exports, []);
  assert.equal(parsed.sizeBytes, bytes.length);
});

test('parses valid PE32+ x64 DLL with Export Directory names', () => {
  const bytes = buildTestPE({
    pePlus: true,
    machine: 0x8664,
    isDll: true,
    subsystem: 2,
    dllName: 'payload64.dll',
    exports: ['DllMain', 'RunTask', 'GetVersion'],
  });
  const parsed = parsePEHeader(bytes);
  assert.ok(parsed);
  assert.equal(parsed.format, 'PE32+');
  assert.equal(parsed.arch, 'x86_64');
  assert.equal(parsed.bits, 64);
  assert.equal(parsed.machine, 0x8664);
  assert.equal(parsed.isDll, true);
  assert.equal(parsed.imageType, 'DLL');
  assert.equal(parsed.subsystem, 2);
  assert.equal(parsed.sectionCount, 2);
  assert.equal(parsed.dllName, 'payload64.dll');
  assert.deepEqual(parsed.exports, ['DllMain', 'RunTask', 'GetVersion']);
});

test('parses valid PE32+ ARM64 DLL header', () => {
  const bytes = buildTestPE({
    pePlus: true,
    machine: 0xaa64,
    isDll: true,
    dllName: 'arm64_mod.dll',
    exports: ['EntryPoint'],
  });
  const parsed = parsePEHeader(bytes);
  assert.ok(parsed);
  assert.equal(parsed.format, 'PE32+');
  assert.equal(parsed.arch, 'arm64');
  assert.equal(parsed.bits, 64);
  assert.equal(parsed.imageType, 'DLL');
  assert.deepEqual(parsed.exports, ['EntryPoint']);
});

test('safely returns null for non-PE or malformed buffers', () => {
  assert.equal(parsePEHeader(new Uint8Array(0)), null);
  assert.equal(parsePEHeader(new Uint8Array([0x7f, 0x45, 0x4c, 0x46, 0x02, 0x01])), null);
  assert.equal(
    parsePEHeader(new Uint8Array([0xca, 0xfe, 0xba, 0xbe, 0x00, 0x00, 0x00, 0x34])),
    null
  );

  // MZ header with out-of-range e_lfanew
  const badOffset = new Uint8Array(128);
  badOffset[0] = 0x4d;
  badOffset[1] = 0x5a;
  new DataView(badOffset.buffer).setUint32(0x3c, 0xffff, true);
  assert.equal(parsePEHeader(badOffset), null);

  // MZ header with corrupted PE signature
  const badSig = buildTestPE({ pePlus: true, machine: 0x8664, isDll: false });
  badSig[0x80] = 0x00;
  assert.equal(parsePEHeader(badSig), null);

  // Corrupted optional header magic
  const badOpt = buildTestPE({ pePlus: true, machine: 0x8664, isDll: false });
  new DataView(badOpt.buffer).setUint16(0x80 + 24, 0x9999, true);
  assert.equal(parsePEHeader(badOpt), null);
});

test('detects PE architecture and bitness mismatch against target JVM', () => {
  const x86Pe = parsePEHeader(buildTestPE({ pePlus: false, machine: 0x014c, isDll: false }));
  const x64Pe = parsePEHeader(buildTestPE({ pePlus: true, machine: 0x8664, isDll: true }));
  const arm64Pe = parsePEHeader(buildTestPE({ pePlus: true, machine: 0xaa64, isDll: true }));

  assert.deepEqual(checkPEArchMismatch(x86Pe, '64', 'amd64'), {
    mismatch: true,
    reason: 'bits',
    targetBits: '64',
  });
  assert.deepEqual(checkPEArchMismatch(x64Pe, '64', 'amd64'), {
    mismatch: false,
    targetBits: '64',
  });
  assert.deepEqual(checkPEArchMismatch(arm64Pe, '64', 'amd64'), {
    mismatch: true,
    reason: 'arch',
    targetBits: '64',
  });
  assert.deepEqual(checkPEArchMismatch(null, '64', 'amd64'), { mismatch: false });
});
