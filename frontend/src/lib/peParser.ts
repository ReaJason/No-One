export type PEFormat = 'PE32' | 'PE32+';
export type PEArch = 'x86' | 'x86_64' | 'arm64' | 'arm' | 'unknown';

export interface PEHeaderInfo {
  format: PEFormat;
  arch: PEArch;
  bits: 32 | 64 | 0;
  machine: number;
  isDll: boolean;
  imageType: 'DLL' | 'EXE';
  subsystem: number;
  sectionCount: number;
  dllName?: string;
  exports: string[];
  sizeBytes: number;
}

interface PESection {
  virtualSize: number;
  virtualAddress: number;
  sizeOfRawData: number;
  pointerToRawData: number;
}

const IMAGE_FILE_MACHINE_I386 = 0x014c;
const IMAGE_FILE_MACHINE_AMD64 = 0x8664;
const IMAGE_FILE_MACHINE_ARM64 = 0xaa64;
const IMAGE_FILE_MACHINE_ARM = 0x01c0;
const IMAGE_FILE_MACHINE_ARMNT = 0x01c4;
const IMAGE_FILE_DLL = 0x2000;
const PE32_MAGIC = 0x010b;
const PE32_PLUS_MAGIC = 0x020b;
const MAX_EXPORTS = 2048;
const MAX_EXPORT_NAME_LEN = 512;

function rvaToFileOffset(rva: number, sections: readonly PESection[], fileLen: number): number {
  if (rva <= 0) return -1;
  for (const sec of sections) {
    const span = Math.max(sec.virtualSize, sec.sizeOfRawData);
    if (span === 0) continue;
    if (rva >= sec.virtualAddress && rva < sec.virtualAddress + span) {
      const delta = rva - sec.virtualAddress;
      if (delta >= sec.sizeOfRawData) return -1;
      const offset = sec.pointerToRawData + delta;
      return offset >= 0 && offset < fileLen ? offset : -1;
    }
  }
  if (sections.length === 0 && rva < fileLen) {
    return rva;
  }
  return -1;
}

function readCString(bytes: Uint8Array, offset: number): string {
  if (offset < 0 || offset >= bytes.length) return '';
  const limit = Math.min(bytes.length, offset + MAX_EXPORT_NAME_LEN);
  let end = offset;
  while (end < limit && bytes[end] !== 0) {
    end += 1;
  }
  if (end === offset) return '';
  let out = '';
  for (let i = offset; i < end; i += 1) {
    const code = bytes[i];
    if (code < 0x20 || code > 0x7e) return '';
    out += String.fromCharCode(code);
  }
  return out;
}

function classifyMachine(machine: number): { arch: PEArch; bits: 32 | 64 | 0 } {
  switch (machine) {
    case IMAGE_FILE_MACHINE_I386:
      return { arch: 'x86', bits: 32 };
    case IMAGE_FILE_MACHINE_AMD64:
      return { arch: 'x86_64', bits: 64 };
    case IMAGE_FILE_MACHINE_ARM64:
      return { arch: 'arm64', bits: 64 };
    case IMAGE_FILE_MACHINE_ARM:
    case IMAGE_FILE_MACHINE_ARMNT:
      return { arch: 'arm', bits: 32 };
    default:
      return { arch: 'unknown', bits: 0 };
  }
}

export function parsePEHeader(bytes: Uint8Array): PEHeaderInfo | null {
  if (bytes.length < 64) return null;
  if (bytes[0] !== 0x4d || bytes[1] !== 0x5a) return null; // "MZ"

  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const peOffset = view.getUint32(0x3c, true);
  if (peOffset < 0x40 || peOffset + 24 > bytes.length) return null;

  if (
    bytes[peOffset] !== 0x50 ||
    bytes[peOffset + 1] !== 0x45 ||
    bytes[peOffset + 2] !== 0x00 ||
    bytes[peOffset + 3] !== 0x00
  ) {
    return null;
  }

  const coffOffset = peOffset + 4;
  const machine = view.getUint16(coffOffset, true);
  const sectionCount = view.getUint16(coffOffset + 2, true);
  const sizeOfOptionalHeader = view.getUint16(coffOffset + 16, true);
  const characteristics = view.getUint16(coffOffset + 18, true);

  const optOffset = peOffset + 24;
  if (sizeOfOptionalHeader < 2 || optOffset + sizeOfOptionalHeader > bytes.length) {
    return null;
  }

  const optMagic = view.getUint16(optOffset, true);
  let format: PEFormat;
  let rvaCountRelOffset: number;
  let dataDirRelOffset: number;
  if (optMagic === PE32_MAGIC) {
    format = 'PE32';
    rvaCountRelOffset = 92;
    dataDirRelOffset = 96;
  } else if (optMagic === PE32_PLUS_MAGIC) {
    format = 'PE32+';
    rvaCountRelOffset = 108;
    dataDirRelOffset = 112;
  } else {
    return null;
  }

  const { arch, bits: machineBits } = classifyMachine(machine);
  const bits: 32 | 64 | 0 = machineBits !== 0 ? machineBits : format === 'PE32+' ? 64 : 32;
  const isDll = (characteristics & IMAGE_FILE_DLL) !== 0;
  const subsystem = sizeOfOptionalHeader >= 70 ? view.getUint16(optOffset + 68, true) : 0;

  const sections: PESection[] = [];
  const secTableOffset = optOffset + sizeOfOptionalHeader;
  for (let i = 0; i < sectionCount; i += 1) {
    const off = secTableOffset + i * 40;
    if (off + 40 > bytes.length) break;
    sections.push({
      virtualSize: view.getUint32(off + 8, true),
      virtualAddress: view.getUint32(off + 12, true),
      sizeOfRawData: view.getUint32(off + 16, true),
      pointerToRawData: view.getUint32(off + 20, true),
    });
  }

  let dllName: string | undefined;
  const exports: string[] = [];
  if (sizeOfOptionalHeader >= dataDirRelOffset + 8) {
    const numberOfRvaAndSizes = view.getUint32(optOffset + rvaCountRelOffset, true);
    if (numberOfRvaAndSizes >= 1) {
      const exportRva = view.getUint32(optOffset + dataDirRelOffset, true);
      const exportSize = view.getUint32(optOffset + dataDirRelOffset + 4, true);
      if (exportRva > 0 && exportSize > 0) {
        const exportOff = rvaToFileOffset(exportRva, sections, bytes.length);
        if (exportOff >= 0 && exportOff + 40 <= bytes.length) {
          const dllNameRva = view.getUint32(exportOff + 12, true);
          const dllNameOff = rvaToFileOffset(dllNameRva, sections, bytes.length);
          const parsedDllName = readCString(bytes, dllNameOff);
          if (parsedDllName) {
            dllName = parsedDllName;
          }

          const numberOfNames = Math.min(view.getUint32(exportOff + 24, true), MAX_EXPORTS);
          const addressOfNamesRva = view.getUint32(exportOff + 32, true);
          const namesTableOff = rvaToFileOffset(addressOfNamesRva, sections, bytes.length);
          if (namesTableOff >= 0 && numberOfNames > 0) {
            const seen = new Set<string>();
            for (let i = 0; i < numberOfNames; i += 1) {
              const entryOff = namesTableOff + i * 4;
              if (entryOff + 4 > bytes.length) break;
              const nameRva = view.getUint32(entryOff, true);
              const nameOff = rvaToFileOffset(nameRva, sections, bytes.length);
              const name = readCString(bytes, nameOff);
              if (name && !seen.has(name)) {
                seen.add(name);
                exports.push(name);
              }
            }
          }
        }
      }
    }
  }

  return {
    format,
    arch,
    bits,
    machine,
    isDll,
    imageType: isDll ? 'DLL' : 'EXE',
    subsystem,
    sectionCount,
    dllName,
    exports,
    sizeBytes: bytes.length,
  };
}

export interface PEMismatchCheck {
  mismatch: boolean;
  reason?: 'bits' | 'arch';
  targetBits?: string;
}

export function checkPEArchMismatch(
  pe: PEHeaderInfo | null | undefined,
  targetBits?: string | number | null,
  targetArch?: string | null
): PEMismatchCheck {
  if (!pe) return { mismatch: false };
  const normBits = targetBits !== undefined && targetBits !== null ? String(targetBits).trim() : '';
  if ((normBits === '32' || normBits === '64') && pe.bits !== 0 && String(pe.bits) !== normBits) {
    return { mismatch: true, reason: 'bits', targetBits: normBits };
  }
  const normArch = (targetArch ?? '').trim().toLowerCase();
  if (normArch && pe.arch !== 'unknown') {
    const targetIsArm64 = normArch.includes('arm64') || normArch.includes('aarch64');
    const targetIsX64 = normArch === 'amd64' || normArch === 'x86_64' || normArch === 'x64';
    const targetIsX86 =
      normArch === 'x86' || normArch === 'i386' || normArch === 'i486' || normArch === 'i686';
    if (
      (targetIsArm64 && pe.arch !== 'arm64') ||
      (targetIsX64 && pe.arch !== 'x86_64') ||
      (targetIsX86 && pe.arch !== 'x86')
    ) {
      return { mismatch: true, reason: 'arch', targetBits: normBits || undefined };
    }
  }
  return { mismatch: false, targetBits: normBits || undefined };
}
