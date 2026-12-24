'use strict';

/**
 * NoOne Archive Pack Plugin (archive.pack v1.1.0) for Node.js 16+.
 * Compresses, inspects, and safely extracts PKZIP archives using built-in
 * fs, path, crypto, and zlib modules with zero external dependencies.
 */

const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const zlib = require('zlib');

const DEFAULT_MAX_FILES = 200000;
const DEFAULT_MAX_TOTAL_BYTES = 512 * 1024 * 1024;
const MAX_SYMLINK_TARGET_BYTES = 4096;
const COPY_BUFFER_SIZE = 65536;
const IS_WIN = process.platform === 'win32';

const CRC32_TABLE = (() => {
  const table = new Uint32Array(256);
  for (let i = 0; i < 256; i++) {
    let c = i;
    for (let k = 0; k < 8; k++) {
      c = (c & 1) ? (0xedb88320 ^ (c >>> 1)) : (c >>> 1);
    }
    table[i] = c >>> 0;
  }
  return table;
})();

function crc32Update(crc, buf, len) {
  let c = (crc ^ 0xffffffff) >>> 0;
  const end = len === undefined ? buf.length : len;
  for (let i = 0; i < end; i++) {
    c = CRC32_TABLE[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  }
  return (c ^ 0xffffffff) >>> 0;
}

// Traditional PKZIP (ZipCrypto) stream cipher. The password and encrypted
// payload bytes use UTF-8, matching common unzip implementations.
function createZipCrypto(passwordBuf) {
  let key0 = 0x12345678;
  let key1 = 0x23456789;
  let key2 = 0x34567890;

  function updateKeys(byte) {
    key0 = (CRC32_TABLE[(key0 ^ byte) & 0xff] ^ (key0 >>> 8)) >>> 0;
    key1 = (Math.imul((key1 + (key0 & 0xff)) >>> 0, 134775813) + 1) >>> 0;
    key2 = (CRC32_TABLE[(key2 ^ ((key1 >>> 24) & 0xff)) & 0xff] ^ (key2 >>> 8)) >>> 0;
  }

  function decryptByte() {
    const temp = (key2 | 2) & 0xffff;
    return ((Math.imul(temp, temp ^ 1) >>> 8) & 0xff);
  }

  for (let i = 0; i < passwordBuf.length; i++) updateKeys(passwordBuf[i] & 0xff);

  function encryptBuffer(plain) {
    const out = Buffer.allocUnsafe(plain.length);
    for (let i = 0; i < plain.length; i++) {
      const byte = plain[i] & 0xff;
      out[i] = byte ^ decryptByte();
      updateKeys(byte);
    }
    return out;
  }

  function decryptBuffer(cipher) {
    const out = Buffer.allocUnsafe(cipher.length);
    for (let i = 0; i < cipher.length; i++) {
      const byte = cipher[i] & 0xff;
      const plain = byte ^ decryptByte();
      updateKeys(plain);
      out[i] = plain;
    }
    return out;
  }

  return { encryptBuffer, decryptBuffer };
}

function argStr(args, key, def) {
  if (!args || !Object.prototype.hasOwnProperty.call(args, key)) return def;
  const v = args[key];
  if (v === null || v === undefined) return def;
  if (Buffer.isBuffer(v)) return v.toString('utf8');
  if (v instanceof Uint8Array) return Buffer.from(v).toString('utf8');
  if (typeof v === 'boolean') return v ? '1' : '0';
  return String(v);
}

function errOut(code, message) {
  return {
    ok: '0',
    error_code: String(code),
    error_message: String(message),
  };
}

function parseBoolFlag(raw) {
  const s = String(raw || '').trim().toLowerCase();
  if (s === '' || s === '1' || s === 'true') return 1;
  if (s === '0' || s === 'false') return 0;
  return -1;
}

function parseLines(raw) {
  if (!raw) return [];
  return String(raw)
    .split(/\r\n|\r|\n/)
    .map((line) => line.trim())
    .filter((line) => line.length > 0);
}

function parsePaths(args) {
  let raw = argStr(args, 'paths', '');
  if (!raw.trim()) raw = argStr(args, 'path', '');
  const lines = parseLines(raw);
  if (lines.length === 1 && lines[0].indexOf(',') >= 0) {
    let literalExists = false;
    try {
      fs.lstatSync(path.resolve(lines[0]));
      literalExists = true;
    } catch (_) {}
    if (!literalExists) {
      const parts = lines[0].split(',').map((p) => p.trim()).filter(Boolean);
      if (parts.length > 0) return parts;
    }
  }
  return lines;
}

function canonicalizeAllowMissing(targetPath) {
  const abs = path.resolve(targetPath);
  try {
    return fs.realpathSync(abs);
  } catch (_) {}
  const missing = [];
  let cur = abs;
  for (let i = 0; i < 128; i++) {
    const parent = path.dirname(cur);
    if (parent === cur) break;
    missing.push(path.basename(cur));
    cur = parent;
    try {
      const realParent = fs.realpathSync(cur);
      return path.join(realParent, ...missing.reverse());
    } catch (_) {}
  }
  return abs;
}

function effectiveOutputPath(targetPath) {
  const abs = path.resolve(targetPath);
  const parentCanon = canonicalizeAllowMissing(path.dirname(abs));
  return path.join(parentCanon, path.basename(abs));
}

function normalizeForCompare(p) {
  let norm = String(p).replace(/\\/g, '/');
  if (norm.length > 1 && !(IS_WIN && /^[A-Za-z]:\/$/.test(norm))) {
    norm = norm.replace(/\/+$/, '');
  }
  return IS_WIN ? norm.toLowerCase() : norm;
}

function withinOrEqual(candidate, root) {
  if (candidate === root) return true;
  const prefix = root.endsWith('/') ? root : root + '/';
  return candidate.startsWith(prefix);
}

function withinAny(candidate, roots) {
  for (let i = 0; i < roots.length; i++) {
    if (withinOrEqual(candidate, roots[i])) return true;
  }
  return false;
}

function sanitizeEntryPath(raw) {
  let s = String(raw).replace(/\\/g, '/');
  while (s.startsWith('/')) s = s.slice(1);
  const trailingSlash = s.endsWith('/');
  const trimmed = s.replace(/\/+$/, '');
  if (!trimmed) return '';
  const segs = trimmed.split('/');
  for (let i = 0; i < segs.length; i++) {
    const seg = segs[i];
    if (!seg || seg === '.' || seg === '..' || seg.indexOf('\0') >= 0) {
      return '';
    }
  }
  return trailingSlash ? segs.join('/') + '/' : segs.join('/');
}

function uniqueLabel(base, used) {
  let clean = String(base || '').replace(/[\\/]/g, '_').trim();
  if (!clean || clean === '.' || clean === '..') clean = 'root';
  if (!used.has(clean)) {
    used.add(clean);
    return clean;
  }
  let idx = 2;
  while (used.has(`${clean}_${idx}`)) idx++;
  const label = `${clean}_${idx}`;
  used.add(label);
  return label;
}

function dosDateTime(mtimeMs) {
  const d = new Date(mtimeMs > 0 ? mtimeMs : Date.now());
  let year = d.getFullYear();
  if (year < 1980) {
    return { dosTime: 0, dosDate: (1 << 5) | 1 };
  }
  if (year > 2107) year = 2107;
  const dosTime = ((d.getHours() & 0x1f) << 11) | ((d.getMinutes() & 0x3f) << 5) | ((d.getSeconds() >> 1) & 0x1f);
  const dosDate = (((year - 1980) & 0x7f) << 9) | (((d.getMonth() + 1) & 0x0f) << 5) | (d.getDate() & 0x1f);
  return { dosTime, dosDate };
}

function writeAllSync(fd, buf, pos) {
  let offset = 0;
  while (offset < buf.length) {
    const n = fs.writeSync(fd, buf, offset, buf.length - offset, pos === undefined ? null : pos + offset);
    if (n <= 0) throw new Error('short write to archive');
    offset += n;
  }
}

function hashFileSha256(filePath) {
  const hash = crypto.createHash('sha256');
  const fd = fs.openSync(filePath, 'r');
  try {
    const buf = Buffer.allocUnsafe(COPY_BUFFER_SIZE);
    for (;;) {
      const n = fs.readSync(fd, buf, 0, buf.length, null);
      if (n <= 0) break;
      hash.update(buf.subarray(0, n));
    }
  } finally {
    fs.closeSync(fd);
  }
  return hash.digest('hex');
}

function handleCompress(args) {
  const startMs = Date.now();

  const action = (argStr(args, 'action', '').trim().toLowerCase()) || 'compress';
  if (action !== 'compress') {
    return errOut('invalid_action', 'unsupported action: ' + action);
  }

  const format = (argStr(args, 'format', '').trim().toLowerCase()) || 'zip';
  if (format !== 'zip') {
    return errOut('unsupported_format', 'unsupported archive format: ' + format);
  }

  let level = 6;
  const levelRaw = argStr(args, 'level', '').trim();
  if (levelRaw !== '') {
    if (!/^-?\d+$/.test(levelRaw)) {
      return errOut('invalid_argument', 'level must be an integer from 0 to 9');
    }
    level = parseInt(levelRaw, 10);
    if (level < 0 || level > 9) {
      return errOut('invalid_argument', 'level must be from 0 to 9');
    }
  }

  const overwriteFlag = parseBoolFlag(argStr(args, 'overwrite', ''));
  if (overwriteFlag < 0) {
    return errOut('invalid_argument', 'overwrite must be 1, 0, true or false');
  }
  const overwrite = overwriteFlag !== 0;

  const includeRootFlag = parseBoolFlag(argStr(args, 'include_root', ''));
  if (includeRootFlag < 0) {
    return errOut('invalid_argument', 'include_root must be 1, 0, true or false');
  }
  const includeRoot = includeRootFlag !== 0;

  const password = argStr(args, 'password', '');
  const passwordBuf = password.length > 0 ? Buffer.from(password, 'utf8') : null;
  if (passwordBuf && passwordBuf.length > 1024) {
    return errOut('invalid_argument', 'password must not exceed 1024 UTF-8 bytes');
  }

  let maxFiles = DEFAULT_MAX_FILES;
  const maxFilesRaw = argStr(args, 'max_files', '').trim();
  if (maxFilesRaw !== '') {
    if (!/^\d+$/.test(maxFilesRaw)) {
      return errOut('invalid_argument', 'max_files must be a non-negative integer');
    }
    maxFiles = parseInt(maxFilesRaw, 10);
  }

  const pathArgs = parsePaths(args);
  if (pathArgs.length === 0) {
    return errOut('invalid_argument', 'paths is required (newline-separated)');
  }

  const outputRaw = argStr(args, 'output', '').trim();
  if (!outputRaw) {
    return errOut('invalid_argument', 'output is required');
  }
  const outputAbs = path.resolve(outputRaw);
  const outputName = path.basename(outputAbs);
  if (!outputName || outputName === '.' || outputName === '..') {
    return errOut('invalid_argument', 'output path is not a file path');
  }
  let outputExists = false;
  try {
    const outLst = fs.lstatSync(outputAbs);
    outputExists = true;
    if (outLst.isDirectory()) {
      return errOut('invalid_argument', 'output path is a directory');
    }
    if (!outLst.isFile() && !outLst.isSymbolicLink()) {
      return errOut('invalid_argument', 'output path is not a regular file');
    }
  } catch (e) {
    if (e && e.code !== 'ENOENT') {
      return errOut('io_error', 'cannot inspect output path: ' + e.message);
    }
  }

  const allowedRaw = parseLines(argStr(args, 'allowed_roots', ''));
  const allowedNorm = allowedRaw.map((r) => normalizeForCompare(canonicalizeAllowMissing(r)));
  const restricted = allowedNorm.length > 0;

  const inputOrig = [];
  const inputCanon = [];
  for (let i = 0; i < pathArgs.length; i++) {
    const rawPath = pathArgs[i];
    const absIn = path.resolve(rawPath);
    const canonIn = canonicalizeAllowMissing(absIn);
    if (restricted && !withinAny(normalizeForCompare(canonIn), allowedNorm)) {
      return errOut('permission_denied', 'input path outside allowed_roots: ' + rawPath);
    }
    inputOrig.push(absIn);
    inputCanon.push(canonIn);
  }

  const outputCanonFull = canonicalizeAllowMissing(outputAbs);
  const outputEff = effectiveOutputPath(outputAbs);
  const outputFullNorm = normalizeForCompare(outputCanonFull);
  const outputEffNorm = normalizeForCompare(outputEff);
  if (restricted && (!withinAny(outputFullNorm, allowedNorm) || !withinAny(outputEffNorm, allowedNorm))) {
    return errOut('permission_denied', 'output path outside allowed_roots: ' + outputRaw);
  }

  for (let i = 0; i < inputCanon.length; i++) {
    const inNorm = normalizeForCompare(inputCanon[i]);
    if (inNorm === outputFullNorm || inNorm === outputEffNorm) {
      return errOut('invalid_argument', 'output path must not equal an input path');
    }
  }

  if (!overwrite && outputExists) {
    return errOut('output_exists', 'output already exists: ' + outputAbs);
  }

  const activeRoots = [];
  const usedLabels = new Set();
  let skipped = 0;

  for (let i = 0; i < inputOrig.length; i++) {
    const orig = inputOrig[i];
    const canon = inputCanon[i];
    let lst;
    try {
      lst = fs.lstatSync(orig);
    } catch (e) {
      if (e && e.code === 'ENOENT') {
        return errOut('path_not_found', 'input path does not exist: ' + orig);
      }
      if (e && (e.code === 'EACCES' || e.code === 'EPERM')) {
        return errOut('permission_denied', 'input path is not readable: ' + orig);
      }
      return errOut('io_error', 'cannot stat input path: ' + e.message);
    }
    if (lst.isSymbolicLink()) {
      skipped++;
      continue;
    }
    let st;
    try {
      st = fs.statSync(canon);
    } catch (e) {
      if (e && e.code === 'ENOENT') {
        return errOut('path_not_found', 'input path does not exist: ' + orig);
      }
      return errOut('permission_denied', 'input path is not readable: ' + orig);
    }
    const isDir = st.isDirectory();
    const isFile = st.isFile();
    if (!isDir && !isFile) {
      return errOut('invalid_argument', 'input path is not a regular file or directory: ' + orig);
    }
    try {
      if (isDir) {
        fs.readdirSync(canon);
      } else {
        const probeFd = fs.openSync(canon, 'r');
        fs.closeSync(probeFd);
      }
    } catch (e) {
      return errOut('permission_denied', 'input path is not readable: ' + orig);
    }
    const label = uniqueLabel(path.basename(canon), usedLabels);
    activeRoots.push({ path: canon, isDir, label });
  }

  const outParent = path.dirname(outputEff);
  try {
    let parentExists = false;
    try {
      const pst = fs.statSync(outParent);
      if (!pst.isDirectory()) {
        return errOut('io_error', 'output parent is not a directory: ' + outParent);
      }
      parentExists = true;
    } catch (e) {
      if (!e || e.code !== 'ENOENT') {
        return errOut('io_error', 'cannot inspect output parent: ' + e.message);
      }
    }
    if (!parentExists) {
      fs.mkdirSync(outParent, { recursive: true });
    }
  } catch (e) {
    return errOut('io_error', 'cannot create output parent directory: ' + e.message);
  }

  let tmpPath = '';
  let fd = -1;
  const stamp = String(startMs);
  for (let attempt = 0; attempt < 1000; attempt++) {
    const suffix = attempt === 0 ? '' : '_' + attempt;
    const candidate = path.join(outParent, outputName + '.part' + stamp + suffix);
    try {
      fd = fs.openSync(candidate, 'wx', 0o600);
      tmpPath = candidate;
      break;
    } catch (e) {
      if (!e || e.code !== 'EEXIST') {
        return errOut('io_error', 'cannot create temporary archive: ' + (e ? e.message : 'unknown error'));
      }
    }
  }
  if (fd < 0 || !tmpPath) {
    return errOut('io_error', 'cannot reserve a temporary archive name');
  }

  const tmpNorm = normalizeForCompare(canonicalizeAllowMissing(tmpPath));
  const entries = [];
  const seenNames = new Set();
  let filesCount = 0;
  let dirsCount = 0;
  let offset = 0;
  let failCode = '';
  let failMsg = '';
  let installed = false;
  const copyBuf = Buffer.allocUnsafe(COPY_BUFFER_SIZE);

  function addDirEntry(dirPath, rawName) {
    const entryName = sanitizeEntryPath(rawName.replace(/\/+$/, '') + '/');
    if (!entryName || seenNames.has(entryName)) {
      skipped++;
      return 0;
    }
    let mtimeMs = Date.now();
    try {
      mtimeMs = fs.statSync(dirPath).mtimeMs;
    } catch (_) {}
    const { dosTime, dosDate } = dosDateTime(mtimeMs);
    const nameBuf = Buffer.from(entryName, 'utf8');
    const header = Buffer.allocUnsafe(30);
    header.writeUInt32LE(0x04034b50, 0);
    header.writeUInt16LE(20, 4);
    header.writeUInt16LE(0x0800, 6);
    header.writeUInt16LE(0, 8);
    header.writeUInt16LE(dosTime, 10);
    header.writeUInt16LE(dosDate, 12);
    header.writeUInt32LE(0, 14);
    header.writeUInt32LE(0, 18);
    header.writeUInt32LE(0, 22);
    header.writeUInt16LE(nameBuf.length, 26);
    header.writeUInt16LE(0, 28);
    const localOffset = offset;
    writeAllSync(fd, header, offset);
    offset += 30;
    writeAllSync(fd, nameBuf, offset);
    offset += nameBuf.length;

    seenNames.add(entryName);
    entries.push({
      nameBuf,
      method: 0,
      dosTime,
      dosDate,
      crc: 0,
      compSize: 0,
      uncompSize: 0,
      extAttr: 0x10,
      offset: localOffset,
      flags: 0x0800,
      encrypted: false,
    });
    dirsCount++;
    return 1;
  }

  function addEncryptedFileEntry(filePath, rawName) {
    const entryName = sanitizeEntryPath(rawName.replace(/\/+$/, ''));
    if (!entryName || seenNames.has(entryName)) {
      skipped++;
      return true;
    }
    if (filesCount + 1 > maxFiles) {
      failCode = 'payload_too_large';
      failMsg = `file count exceeds max_files limit (${maxFiles})`;
      return false;
    }
    let inFd;
    let st;
    try {
      inFd = fs.openSync(filePath, 'r');
      st = fs.fstatSync(inFd);
    } catch (_) {
      if (inFd !== undefined) {
        try { fs.closeSync(inFd); } catch (__) {}
      }
      skipped++;
      return true;
    }
    try {
      const rawBuf = Buffer.allocUnsafe(st.size);
      let readPos = 0;
      while (readPos < st.size) {
        const n = fs.readSync(inFd, rawBuf, readPos, st.size - readPos, null);
        if (n <= 0) break;
        readPos += n;
      }
      const actualRaw = readPos === rawBuf.length ? rawBuf : rawBuf.subarray(0, readPos);
      const crc = crc32Update(0, actualRaw, actualRaw.length);
      let method = 0;
      let compData = actualRaw;
      if (actualRaw.length > 0 && level > 0) {
        compData = zlib.deflateRawSync(actualRaw, { level });
        method = 8;
      }
      const { dosTime, dosDate } = dosDateTime(st.mtimeMs);
      const nameBuf = Buffer.from(entryName, 'utf8');
      const encryptionHeader = crypto.randomBytes(12);
      encryptionHeader[11] = (crc >>> 24) & 0xff;
      const zipCrypto = createZipCrypto(passwordBuf);
      const encryptedHeader = zipCrypto.encryptBuffer(encryptionHeader);
      const encryptedData = zipCrypto.encryptBuffer(compData);
      const compSize = encryptedHeader.length + encryptedData.length;
      const localOffset = offset;
      const flags = 0x0801; // encrypted + UTF-8 names
      const header = Buffer.allocUnsafe(30);
      header.writeUInt32LE(0x04034b50, 0);
      header.writeUInt16LE(20, 4);
      header.writeUInt16LE(flags, 6);
      header.writeUInt16LE(method, 8);
      header.writeUInt16LE(dosTime, 10);
      header.writeUInt16LE(dosDate, 12);
      header.writeUInt32LE(crc, 14);
      header.writeUInt32LE(compSize, 18);
      header.writeUInt32LE(actualRaw.length, 22);
      header.writeUInt16LE(nameBuf.length, 26);
      header.writeUInt16LE(0, 28);
      writeAllSync(fd, header, offset);
      offset += 30;
      writeAllSync(fd, nameBuf, offset);
      offset += nameBuf.length;
      writeAllSync(fd, encryptedHeader, offset);
      offset += encryptedHeader.length;
      if (encryptedData.length > 0) {
        writeAllSync(fd, encryptedData, offset);
        offset += encryptedData.length;
      }
      seenNames.add(entryName);
      entries.push({
        nameBuf,
        method,
        dosTime,
        dosDate,
        crc,
        compSize,
        uncompSize: actualRaw.length,
        extAttr: 0,
        offset: localOffset,
        flags,
        encrypted: true,
      });
      filesCount++;
      return true;
    } finally {
      fs.closeSync(inFd);
    }
  }

  function addFileEntry(filePath, rawName) {
    if (passwordBuf) return addEncryptedFileEntry(filePath, rawName);
    const entryName = sanitizeEntryPath(rawName.replace(/\/+$/, ''));
    if (!entryName || seenNames.has(entryName)) {
      skipped++;
      return true;
    }
    if (filesCount + 1 > maxFiles) {
      failCode = 'payload_too_large';
      failMsg = `file count exceeds max_files limit (${maxFiles})`;
      return false;
    }
    let inFd;
    let st;
    try {
      inFd = fs.openSync(filePath, 'r');
      st = fs.fstatSync(inFd);
    } catch (_) {
      if (inFd !== undefined) {
        try { fs.closeSync(inFd); } catch (__) {}
      }
      skipped++;
      return true;
    }

    const { dosTime, dosDate } = dosDateTime(st.mtimeMs);
    const nameBuf = Buffer.from(entryName, 'utf8');
    const localOffset = offset;

    let method = 0;
    let crc = 0;
    let uncompSize = 0;
    let compSize = 0;

    try {
      if (st.size > 0 && level > 0) {
        const rawBuf = Buffer.allocUnsafe(st.size);
        let readPos = 0;
        while (readPos < st.size) {
          const n = fs.readSync(inFd, rawBuf, readPos, st.size - readPos, null);
          if (n <= 0) break;
          readPos += n;
        }
        const actualRaw = readPos === rawBuf.length ? rawBuf : rawBuf.subarray(0, readPos);
        uncompSize = actualRaw.length;
        crc = crc32Update(0, actualRaw, actualRaw.length);
        const compressed = zlib.deflateRawSync(actualRaw, { level });
        method = 8;
        compSize = compressed.length;

        const header = Buffer.allocUnsafe(30);
        header.writeUInt32LE(0x04034b50, 0);
        header.writeUInt16LE(20, 4);
        header.writeUInt16LE(0x0800, 6);
        header.writeUInt16LE(method, 8);
        header.writeUInt16LE(dosTime, 10);
        header.writeUInt16LE(dosDate, 12);
        header.writeUInt32LE(crc, 14);
        header.writeUInt32LE(compSize, 18);
        header.writeUInt32LE(uncompSize, 22);
        header.writeUInt16LE(nameBuf.length, 26);
        header.writeUInt16LE(0, 28);
        writeAllSync(fd, header, offset);
        offset += 30;
        writeAllSync(fd, nameBuf, offset);
        offset += nameBuf.length;
        if (compressed.length > 0) {
          writeAllSync(fd, compressed, offset);
          offset += compressed.length;
        }
      } else {
        const header = Buffer.allocUnsafe(30);
        header.writeUInt32LE(0x04034b50, 0);
        header.writeUInt16LE(20, 4);
        header.writeUInt16LE(0x0800, 6);
        header.writeUInt16LE(0, 8);
        header.writeUInt16LE(dosTime, 10);
        header.writeUInt16LE(dosDate, 12);
        header.writeUInt32LE(0, 14);
        header.writeUInt32LE(0, 18);
        header.writeUInt32LE(0, 22);
        header.writeUInt16LE(nameBuf.length, 26);
        header.writeUInt16LE(0, 28);
        writeAllSync(fd, header, offset);
        offset += 30;
        writeAllSync(fd, nameBuf, offset);
        offset += nameBuf.length;

        for (;;) {
          const n = fs.readSync(inFd, copyBuf, 0, copyBuf.length, null);
          if (n <= 0) break;
          crc = crc32Update(crc, copyBuf, n);
          writeAllSync(fd, copyBuf.subarray(0, n), offset);
          offset += n;
          uncompSize += n;
        }
        compSize = uncompSize;
        if (uncompSize > 0) {
          const patch = Buffer.allocUnsafe(12);
          patch.writeUInt32LE(crc, 0);
          patch.writeUInt32LE(compSize, 4);
          patch.writeUInt32LE(uncompSize, 8);
          writeAllSync(fd, patch, localOffset + 14);
        }
      }
    } finally {
      fs.closeSync(inFd);
    }

    seenNames.add(entryName);
    entries.push({
      nameBuf,
      method,
      dosTime,
      dosDate,
      crc,
      compSize,
      uncompSize,
      extAttr: 0,
      offset: localOffset,
      flags: 0x0800,
      encrypted: false,
    });
    filesCount++;
    return true;
  }

  function walkDir(dirPath, prefix, checkOutput) {
    let names;
    try {
      names = fs.readdirSync(dirPath);
    } catch (_) {
      skipped++;
      return true;
    }
    names.sort();
    for (let i = 0; i < names.length; i++) {
      const name = names[i];
      const child = path.join(dirPath, name);
      let lst;
      try {
        lst = fs.lstatSync(child);
      } catch (_) {
        skipped++;
        continue;
      }
      if (lst.isSymbolicLink()) {
        skipped++;
        continue;
      }
      if (checkOutput) {
        const childNorm = normalizeForCompare(canonicalizeAllowMissing(child));
        if (childNorm === outputEffNorm || childNorm === tmpNorm) {
          skipped++;
          continue;
        }
      }
      const rel = prefix ? `${prefix}/${name}` : name;
      if (lst.isDirectory()) {
        const added = addDirEntry(child, rel);
        if (added < 0) return false;
        if (added === 0) continue;
        if (!walkDir(child, rel, checkOutput)) return false;
      } else if (lst.isFile()) {
        if (!addFileEntry(child, rel)) return false;
      } else {
        skipped++;
      }
    }
    return true;
  }

  try {
    let ok = true;
    const activeCount = activeRoots.length;
    for (let i = 0; i < activeCount; i++) {
      const root = activeRoots[i];
      const createTop = includeRoot || activeCount > 1;
      const rootNorm = normalizeForCompare(root.path);
      const checkOutput = withinOrEqual(outputEffNorm, rootNorm) || withinOrEqual(tmpNorm, rootNorm);
      if (root.isDir) {
        let prefix = '';
        if (createTop) {
          const added = addDirEntry(root.path, root.label);
          if (added < 0) {
            ok = false;
            break;
          }
          if (added === 0) continue;
          prefix = root.label;
        }
        if (!walkDir(root.path, prefix, checkOutput)) {
          ok = false;
          break;
        }
      } else {
        if (!addFileEntry(root.path, root.label)) {
          ok = false;
          break;
        }
      }
    }

    if (ok) {
      const cdOffset = offset;
      let cdSize = 0;
      for (let i = 0; i < entries.length; i++) {
        const ent = entries[i];
        const cdh = Buffer.allocUnsafe(46);
        cdh.writeUInt32LE(0x02014b50, 0);
        cdh.writeUInt16LE(20, 4);
        cdh.writeUInt16LE(20, 6);
        cdh.writeUInt16LE(ent.flags || 0x0800, 8);
        cdh.writeUInt16LE(ent.method, 10);
        cdh.writeUInt16LE(ent.dosTime, 12);
        cdh.writeUInt16LE(ent.dosDate, 14);
        cdh.writeUInt32LE(ent.crc, 16);
        cdh.writeUInt32LE(ent.compSize, 20);
        cdh.writeUInt32LE(ent.uncompSize, 24);
        cdh.writeUInt16LE(ent.nameBuf.length, 28);
        cdh.writeUInt16LE(0, 30);
        cdh.writeUInt16LE(0, 32);
        cdh.writeUInt16LE(0, 34);
        cdh.writeUInt16LE(0, 36);
        cdh.writeUInt32LE(ent.extAttr, 38);
        cdh.writeUInt32LE(ent.offset, 42);
        writeAllSync(fd, cdh, offset);
        offset += 46;
        writeAllSync(fd, ent.nameBuf, offset);
        offset += ent.nameBuf.length;
        cdSize += 46 + ent.nameBuf.length;
      }

      const eocd = Buffer.allocUnsafe(22);
      eocd.writeUInt32LE(0x06054b50, 0);
      eocd.writeUInt16LE(0, 4);
      eocd.writeUInt16LE(0, 6);
      eocd.writeUInt16LE(entries.length, 8);
      eocd.writeUInt16LE(entries.length, 10);
      eocd.writeUInt32LE(cdSize, 12);
      eocd.writeUInt32LE(cdOffset, 16);
      eocd.writeUInt16LE(0, 20);
      writeAllSync(fd, eocd, offset);
      offset += 22;
    }

    fs.closeSync(fd);
    fd = -1;

    if (!ok) {
      return errOut(failCode || 'io_error', failMsg || 'archive creation failed');
    }

    const digest = hashFileSha256(tmpPath);
    const size = fs.statSync(tmpPath).size;

    if (!overwrite) {
      let existsNow = false;
      try {
        fs.lstatSync(outputEff);
        existsNow = true;
      } catch (_) {}
      if (existsNow) {
        return errOut('output_exists', 'output already exists: ' + outputEff);
      }
    }

    try {
      fs.renameSync(tmpPath, outputEff);
    } catch (e) {
      if (overwrite) {
        try { fs.unlinkSync(outputEff); } catch (_) {}
        fs.renameSync(tmpPath, outputEff);
      } else {
        throw e;
      }
    }
    installed = true;
    try { fs.chmodSync(outputEff, 0o644); } catch (_) {}

    const durationMs = Math.max(0, Date.now() - startMs);
    return {
      ok: '1',
      archive: outputEff,
      format: 'zip',
      files: String(filesCount),
      directories: String(dirsCount),
      skipped: String(skipped),
      size: String(size),
      sha256: digest,
      duration_ms: String(durationMs),
      encrypted: passwordBuf ? '1' : '0',
    };
  } catch (e) {
    return errOut('io_error', 'archive creation failed: ' + (e && e.message ? e.message : String(e)));
  } finally {
    if (fd >= 0) {
      try { fs.closeSync(fd); } catch (_) {}
    }
    if (!installed && tmpPath) {
      try { fs.unlinkSync(tmpPath); } catch (_) {}
    }
  }
}

function parseBoolFlagWithDefault(raw, defaultVal) {
  const s = String(raw || '').trim().toLowerCase();
  if (s === '') return defaultVal ? 1 : 0;
  if (s === '1' || s === 'true') return 1;
  if (s === '0' || s === 'false') return 0;
  return -1;
}

function dosToUnixSec(dosTime, dosDate) {
  const year = ((dosDate >>> 9) & 0x7f) + 1980;
  const month = (dosDate >>> 5) & 0x0f;
  const day = dosDate & 0x1f;
  const hour = (dosTime >>> 11) & 0x1f;
  const minute = (dosTime >>> 5) & 0x3f;
  const second = (dosTime & 0x1f) * 2;
  if (month < 1 || month > 12 || day < 1 || day > 31) return 0;
  const ms = Date.UTC(year, month - 1, day, hour, minute, second);
  return Number.isFinite(ms) && ms > 0 ? Math.floor(ms / 1000) : 0;
}

function isValidUtf8(buf) {
  let i = 0;
  const len = buf.length;
  while (i < len) {
    const b0 = buf[i];
    if (b0 <= 0x7f) {
      i += 1;
      continue;
    }
    if (b0 >= 0xc2 && b0 <= 0xdf) {
      if (i + 1 >= len || (buf[i + 1] & 0xc0) !== 0x80) return false;
      i += 2;
      continue;
    }
    if (b0 >= 0xe0 && b0 <= 0xef) {
      if (i + 2 >= len) return false;
      const b1 = buf[i + 1];
      const b2 = buf[i + 2];
      if ((b1 & 0xc0) !== 0x80 || (b2 & 0xc0) !== 0x80) return false;
      if (b0 === 0xe0 && b1 < 0xa0) return false;
      if (b0 === 0xed && b1 >= 0xa0) return false;
      i += 3;
      continue;
    }
    if (b0 >= 0xf0 && b0 <= 0xf4) {
      if (i + 3 >= len) return false;
      const b1 = buf[i + 1];
      const b2 = buf[i + 2];
      const b3 = buf[i + 3];
      if ((b1 & 0xc0) !== 0x80 || (b2 & 0xc0) !== 0x80 || (b3 & 0xc0) !== 0x80) return false;
      if (b0 === 0xf0 && b1 < 0x90) return false;
      if (b0 === 0xf4 && b1 > 0x8f) return false;
      i += 4;
      continue;
    }
    return false;
  }
  return true;
}

function hasControlChars(str) {
  for (let i = 0; i < str.length; i++) {
    const c = str.charCodeAt(i);
    if (c < 0x20 || c === 0x7f || (c >= 0x80 && c <= 0x9f)) return true;
  }
  return false;
}

function hasInvalidWinChars(seg) {
  return /[<>:"|?*]/.test(seg);
}

function readExactSync(fd, buf, offset, length, position) {
  let total = 0;
  while (total < length) {
    const n = fs.readSync(fd, buf, offset + total, length - total, position + total);
    if (n <= 0) break;
    total += n;
  }
  return total;
}

function readEntryPayload(fd, entry, maxBytes, passwordBuf) {
  if (entry.compSize === 0 && entry.uncompSize === 0) {
    if (entry.crc32 !== 0) return { err: errOut('corrupt_archive', 'CRC-32 mismatch for ' + entry.name) };
    return { data: Buffer.alloc(0) };
  }
  if (entry.uncompSize > maxBytes) {
    return { err: errOut('payload_too_large', 'entry exceeds max_total_bytes limit: ' + entry.name) };
  }
  let compBuf = Buffer.allocUnsafe(entry.compSize);
  if (entry.compSize > 0) {
    const n = readExactSync(fd, compBuf, 0, entry.compSize, entry.dataOffset);
    if (n !== entry.compSize) {
      return { err: errOut('corrupt_archive', 'truncated entry payload: ' + entry.name) };
    }
  }
  if (entry.encrypted) {
    if (!passwordBuf || passwordBuf.length === 0) {
      return { err: errOut('password_required', 'archive entry is encrypted; provide password: ' + entry.name) };
    }
    if (compBuf.length < 12) {
      return { err: errOut('corrupt_archive', 'truncated ZipCrypto header: ' + entry.name) };
    }
    const cryptoState = createZipCrypto(passwordBuf);
    const encryptionHeader = cryptoState.decryptBuffer(compBuf.subarray(0, 12));
    const checkByte = (entry.flags & 0x08) !== 0
      ? ((entry.dosTime >>> 8) & 0xff)
      : ((entry.crc32 >>> 24) & 0xff);
    if (encryptionHeader[11] !== checkByte) {
      return { err: errOut('invalid_password', 'incorrect archive password for ' + entry.name) };
    }
    compBuf = cryptoState.decryptBuffer(compBuf.subarray(12));
  }
  let raw;
  if (entry.method === 0) {
    if (compBuf.length !== entry.uncompSize) {
      return { err: errOut('corrupt_archive', 'stored entry size mismatch: ' + entry.name) };
    }
    raw = compBuf;
  } else if (entry.method === 8) {
    try {
      raw = zlib.inflateRawSync(compBuf, { maxOutputLength: maxBytes });
    } catch (e) {
      if (e && e.code === 'ERR_BUFFER_TOO_LARGE') {
        return { err: errOut('payload_too_large', 'decompressed data exceeds max_total_bytes limit') };
      }
      if (entry.encrypted) {
        return { err: errOut('invalid_password', 'incorrect archive password for ' + entry.name) };
      }
      return { err: errOut('corrupt_archive', 'failed to inflate entry ' + entry.name + ': ' + (e ? e.message : 'invalid deflate stream')) };
    }
    if (raw.length !== entry.uncompSize) {
      if (entry.encrypted) {
        return { err: errOut('invalid_password', 'incorrect archive password for ' + entry.name) };
      }
      return { err: errOut('corrupt_archive', 'inflated size mismatch for ' + entry.name) };
    }
  } else {
    return { err: errOut('unsupported_format', 'unsupported compression method: ' + entry.method) };
  }
  const actualCrc = crc32Update(0, raw, raw.length);
  if (actualCrc !== entry.crc32) {
    if (entry.encrypted) {
      return { err: errOut('invalid_password', 'incorrect archive password for ' + entry.name) };
    }
    return { err: errOut('corrupt_archive', 'CRC-32 mismatch for ' + entry.name) };
  }
  return { data: raw };
}

function parseZipArchive(archivePath, passwordBuf, forList) {
  let st;
  try {
    st = fs.statSync(archivePath);
  } catch (e) {
    if (e && e.code === 'ENOENT') return { err: errOut('path_not_found', 'archive not found: ' + archivePath) };
    if (e && (e.code === 'EACCES' || e.code === 'EPERM')) return { err: errOut('permission_denied', 'archive not readable: ' + archivePath) };
    return { err: errOut('io_error', 'cannot stat archive: ' + e.message) };
  }
  if (!st.isFile()) {
    return { err: errOut('invalid_argument', 'archive path is not a regular file: ' + archivePath) };
  }
  const fileSize = st.size;
  if (fileSize < 22) {
    return { err: errOut('corrupt_archive', 'archive is too small to be a valid ZIP file') };
  }

  let fd;
  try {
    fd = fs.openSync(archivePath, 'r');
  } catch (e) {
    if (e && (e.code === 'EACCES' || e.code === 'EPERM')) return { err: errOut('permission_denied', 'archive not readable: ' + archivePath) };
    return { err: errOut('io_error', 'cannot open archive: ' + e.message) };
  }

  try {
    const tailLen = Math.min(fileSize, 65557);
    const tailStart = fileSize - tailLen;
    const tailBuf = Buffer.allocUnsafe(tailLen);
    if (readExactSync(fd, tailBuf, 0, tailLen, tailStart) !== tailLen) {
      return { err: errOut('corrupt_archive', 'failed reading archive end of central directory') };
    }
    let eocdOffsetInTail = -1;
    for (let i = tailLen - 22; i >= 0; i--) {
      if (tailBuf.readUInt32LE(i) === 0x06054b50) {
        const commentLen = tailBuf.readUInt16LE(i + 20);
        if (i + 22 + commentLen === tailLen) {
          eocdOffsetInTail = i;
          break;
        }
      }
    }
    if (eocdOffsetInTail < 0) {
      return { err: errOut('corrupt_archive', 'ZIP end of central directory signature not found') };
    }
    const eocdPos = tailStart + eocdOffsetInTail;
    const diskNum = tailBuf.readUInt16LE(eocdOffsetInTail + 4);
    const cdDisk = tailBuf.readUInt16LE(eocdOffsetInTail + 6);
    const diskEntries = tailBuf.readUInt16LE(eocdOffsetInTail + 8);
    const totalEntries = tailBuf.readUInt16LE(eocdOffsetInTail + 10);
    const cdSize = tailBuf.readUInt32LE(eocdOffsetInTail + 12);
    const cdOffset = tailBuf.readUInt32LE(eocdOffsetInTail + 16);

    if (diskNum !== 0 || cdDisk !== 0 || diskEntries !== totalEntries) {
      return { err: errOut('unsupported_format', 'multi-disk ZIP archives are not supported') };
    }
    if (totalEntries === 0xffff || cdSize === 0xffffffff || cdOffset === 0xffffffff) {
      return { err: errOut('unsupported_format', 'ZIP64 archives are not supported') };
    }
    if (cdOffset + cdSize > eocdPos) {
      return { err: errOut('corrupt_archive', 'central directory extends beyond archive bounds') };
    }

    const cdBuf = Buffer.allocUnsafe(cdSize);
    if (cdSize > 0 && readExactSync(fd, cdBuf, 0, cdSize, cdOffset) !== cdSize) {
      return { err: errOut('corrupt_archive', 'failed reading central directory') };
    }

    const entries = [];
    let pos = 0;
    const lfhBuf = Buffer.allocUnsafe(30);
    for (let idx = 0; idx < totalEntries; idx++) {
      if (pos + 46 > cdSize) {
        return { err: errOut('corrupt_archive', 'truncated central directory header at entry ' + idx) };
      }
      if (cdBuf.readUInt32LE(pos) !== 0x02014b50) {
        return { err: errOut('corrupt_archive', 'invalid central directory signature at entry ' + idx) };
      }
      const flags = cdBuf.readUInt16LE(pos + 8);
      const encrypted = (flags & 0x01) !== 0;
      const method = cdBuf.readUInt16LE(pos + 10);
      const dosTime = cdBuf.readUInt16LE(pos + 12);
      const dosDate = cdBuf.readUInt16LE(pos + 14);
      const crc32 = cdBuf.readUInt32LE(pos + 16);
      const compSize = cdBuf.readUInt32LE(pos + 20);
      const uncompSize = cdBuf.readUInt32LE(pos + 24);
      const nameLen = cdBuf.readUInt16LE(pos + 28);
      const extraLen = cdBuf.readUInt16LE(pos + 30);
      const commentLen = cdBuf.readUInt16LE(pos + 32);
      const extAttr = cdBuf.readUInt32LE(pos + 38);
      const localOffset = cdBuf.readUInt32LE(pos + 42);

      if (pos + 46 + nameLen + extraLen + commentLen > cdSize) {
        return { err: errOut('corrupt_archive', 'central directory entry extends past directory end') };
      }
      if (method !== 0 && method !== 8) {
        return { err: errOut('unsupported_format', 'unsupported compression method: ' + method) };
      }
      if (localOffset + 30 > fileSize) {
        return { err: errOut('corrupt_archive', 'local file header out of archive bounds') };
      }
      if (readExactSync(fd, lfhBuf, 0, 30, localOffset) !== 30 || lfhBuf.readUInt32LE(0) !== 0x04034b50) {
        return { err: errOut('corrupt_archive', 'invalid local file header signature') };
      }
      const lhNameLen = lfhBuf.readUInt16LE(26);
      const lhExtraLen = lfhBuf.readUInt16LE(28);
      const dataOffset = localOffset + 30 + lhNameLen + lhExtraLen;
      if (dataOffset + compSize > fileSize) {
        return { err: errOut('corrupt_archive', 'entry payload extends past archive end') };
      }

      const nameBytes = Buffer.from(cdBuf.subarray(pos + 46, pos + 46 + nameLen));
      const validUtf8 = isValidUtf8(nameBytes);
      const name = nameBytes.toString('utf8');
      const unixMode = (extAttr >>> 16) & 0xffff;
      const isSymlink = (unixMode & 0xf000) === 0xa000;
      const isDir = !isSymlink && (
        name.endsWith('/') ||
        name.endsWith('\\') ||
        (unixMode & 0xf000) === 0x4000 ||
        (unixMode === 0 && (extAttr & 0x10) !== 0 && uncompSize === 0)
      );
      const type = isSymlink ? 'symlink' : (isDir ? 'dir' : 'file');
      const mode = unixMode !== 0 ? (unixMode & 0x0fff) : -1;

      const entry = {
        name,
        nameBytes,
        validUtf8,
        type,
        size: uncompSize,
        compressedSize: compSize,
        uncompSize,
        compSize,
        mtime: dosToUnixSec(dosTime, dosDate),
        crc32,
        crc32Hex: (crc32 >>> 0).toString(16).padStart(8, '0'),
        method,
        methodName: method === 8 ? 'deflate' : 'store',
        encrypted,
        flags,
        dosTime,
        mode,
        dataOffset,
        symlinkTarget: '',
        relPath: '',
        segments: [],
        unsafeReason: '',
      };

      if (isSymlink) {
        if (uncompSize > MAX_SYMLINK_TARGET_BYTES) {
          entry.unsafeReason = 'symlink_escape: symlink target exceeds maximum length';
        } else if (forList && entry.encrypted && (!passwordBuf || passwordBuf.length === 0)) {
          entry.unsafeReason = 'encrypted_symlink: password required to inspect symlink target';
        } else {
          const payload = readEntryPayload(fd, entry, MAX_SYMLINK_TARGET_BYTES, passwordBuf);
          if (payload.err) return { err: payload.err };
          if (!isValidUtf8(payload.data)) {
            entry.unsafeReason = 'control_char: invalid UTF-8 in symlink target';
          } else {
            entry.symlinkTarget = payload.data.toString('utf8');
          }
        }
      }

      entries.push(entry);
      pos += 46 + nameLen + extraLen + commentLen;
    }

    return { entries, fileSize };
  } finally {
    fs.closeSync(fd);
  }
}

function validateZipEntries(entries) {
  const lowerExact = new Map();
  const lowerType = new Map();
  const symlinkRelByLower = new Map();
  const symlinkTargetByExact = new Map();

  for (let i = 0; i < entries.length; i++) {
    const ent = entries[i];
    if (ent.unsafeReason) continue;

    if (!ent.validUtf8) {
      ent.unsafeReason = 'control_char: invalid UTF-8 in entry name';
      continue;
    }
    if (hasControlChars(ent.name)) {
      ent.unsafeReason = 'control_char: entry name contains control character';
      continue;
    }
    if (ent.name.startsWith('/') || ent.name.startsWith('\\') || /^[A-Za-z]:/.test(ent.name)) {
      ent.unsafeReason = 'absolute_path: entry path must be relative';
      continue;
    }
    const unified = ent.name.replace(/\\/g, '/');
    const trimmed = unified.endsWith('/') ? unified.slice(0, -1) : unified;
    if (!trimmed) {
      ent.unsafeReason = 'path_traversal: empty entry path';
      continue;
    }
    const segs = trimmed.split('/');
    let segErr = '';
    for (let s = 0; s < segs.length; s++) {
      const seg = segs[s];
      if (!seg || seg === '.' || seg === '..') {
        segErr = 'path_traversal: entry contains traversal or empty segment';
        break;
      }
      if (IS_WIN && hasInvalidWinChars(seg)) {
        segErr = 'control_char: entry contains invalid Windows filename character';
        break;
      }
    }
    if (segErr) {
      ent.unsafeReason = segErr;
      continue;
    }
    ent.relPath = segs.join('/');
    ent.segments = segs;

    // Register implicit parent directories and check case/type collisions
    let prefix = '';
    let parentErr = '';
    for (let s = 0; s < segs.length - 1; s++) {
      prefix = prefix ? prefix + '/' + segs[s] : segs[s];
      const lp = prefix.toLowerCase();
      if (lowerExact.has(lp)) {
        const prevType = lowerType.get(lp);
        const prevExact = lowerExact.get(lp);
        if (prevType !== 'dir') {
          parentErr = 'case_conflict: parent directory collides with ' + prevType + ' ' + prevExact;
          break;
        }
        if (prevExact !== prefix) {
          parentErr = 'case_conflict: case-insensitive directory collision between ' + prevExact + ' and ' + prefix;
          break;
        }
      } else {
        lowerExact.set(lp, prefix);
        lowerType.set(lp, 'dir');
      }
    }
    if (parentErr) {
      ent.unsafeReason = parentErr;
      continue;
    }

    const lowRel = ent.relPath.toLowerCase();
    if (lowerExact.has(lowRel)) {
      const prevExact = lowerExact.get(lowRel);
      const prevType = lowerType.get(lowRel);
      if (ent.type === 'dir' && prevType === 'dir') {
        if (prevExact !== ent.relPath) {
          ent.unsafeReason = 'case_conflict: case-insensitive directory collision between ' + prevExact + ' and ' + ent.relPath;
          continue;
        }
      } else if (prevType !== ent.type) {
        ent.unsafeReason = 'case_conflict: path type collision between ' + prevExact + ' (' + prevType + ') and ' + ent.relPath + ' (' + ent.type + ')';
        continue;
      } else if (prevExact !== ent.relPath) {
        ent.unsafeReason = 'case_conflict: case-insensitive filename collision between ' + prevExact + ' and ' + ent.relPath;
        continue;
      } else {
        ent.unsafeReason = 'case_conflict: duplicate archive entry ' + ent.relPath;
        continue;
      }
    } else {
      lowerExact.set(lowRel, ent.relPath);
      lowerType.set(lowRel, ent.type);
    }

    if (ent.type === 'symlink') {
      const target = ent.symlinkTarget;
      if (!target) {
        ent.unsafeReason = 'symlink_escape: empty symlink target';
        continue;
      }
      if (hasControlChars(target)) {
        ent.unsafeReason = 'control_char: symlink target contains control character';
        continue;
      }
      if (target.startsWith('/') || target.startsWith('\\') || /^[A-Za-z]:/.test(target)) {
        ent.unsafeReason = 'symlink_escape: absolute symlink target is forbidden';
        continue;
      }
      const stack = segs.slice(0, -1);
      const tSegs = target.replace(/\\/g, '/').split('/');
      let escaped = false;
      for (let t = 0; t < tSegs.length; t++) {
        const part = tSegs[t];
        if (!part || part === '.') continue;
        if (part === '..') {
          if (stack.length === 0) {
            escaped = true;
            break;
          }
          stack.pop();
        } else {
          stack.push(part);
        }
      }
      if (escaped) {
        ent.unsafeReason = 'symlink_escape: symlink target escapes archive root';
        continue;
      }
      symlinkRelByLower.set(lowRel, ent.relPath);
      symlinkTargetByExact.set(ent.relPath, target);
    }
  }

  // Second pass: block entries traversing archive symlink ancestors and verify symlink chains
  for (let i = 0; i < entries.length; i++) {
    const ent = entries[i];
    if (ent.unsafeReason || !ent.relPath) continue;
    let prefix = '';
    for (let s = 0; s < ent.segments.length - 1; s++) {
      prefix = prefix ? prefix + '/' + ent.segments[s] : ent.segments[s];
      if (symlinkRelByLower.has(prefix.toLowerCase())) {
        ent.unsafeReason = 'symlink_escape: entry traverses archive symlink ancestor ' + prefix;
        break;
      }
    }
    if (ent.unsafeReason) continue;

    if (ent.type === 'symlink') {
      let curPath = ent.relPath;
      const visited = new Set([curPath.toLowerCase()]);
      let hops = 0;
      while (hops < 32) {
        const tgt = symlinkTargetByExact.get(curPath);
        if (!tgt) break;
        const baseSegs = curPath.split('/').slice(0, -1);
        const tSegs = tgt.replace(/\\/g, '/').split('/');
        let escaped = false;
        for (let t = 0; t < tSegs.length; t++) {
          const part = tSegs[t];
          if (!part || part === '.') continue;
          if (part === '..') {
            if (baseSegs.length === 0) {
              escaped = true;
              break;
            }
            baseSegs.pop();
          } else {
            baseSegs.push(part);
          }
        }
        if (escaped) {
          ent.unsafeReason = 'symlink_escape: symlink chain escapes archive root';
          break;
        }
        const resolvedRel = baseSegs.join('/');
        const resolvedLow = resolvedRel.toLowerCase();
        if (symlinkRelByLower.has(resolvedLow)) {
          if (visited.has(resolvedLow)) {
            ent.unsafeReason = 'symlink_escape: symlink target loop detected';
            break;
          }
          visited.add(resolvedLow);
          curPath = symlinkRelByLower.get(resolvedLow);
          hops += 1;
        } else {
          break;
        }
      }
      if (!ent.unsafeReason && hops >= 32) {
        ent.unsafeReason = 'symlink_escape: symlink chain exceeds maximum depth';
      }
    }
  }

  let files = 0;
  let directories = 0;
  let symlinks = 0;
  let totalUncomp = 0;
  let violationCount = 0;
  let firstViolation = '';
  for (let i = 0; i < entries.length; i++) {
    const ent = entries[i];
    if (ent.type === 'dir') directories++;
    else if (ent.type === 'symlink') symlinks++;
    else files++;
    totalUncomp += ent.uncompSize;
    if (ent.unsafeReason) {
      violationCount++;
      if (!firstViolation) firstViolation = `${ent.name}: ${ent.unsafeReason}`;
    }
  }
  return { files, directories, symlinks, totalUncomp, violationCount, firstViolation };
}

function resolveAllowedRoots(args) {
  const allowedRaw = parseLines(argStr(args, 'allowed_roots', ''));
  return allowedRaw.map((r) => normalizeForCompare(canonicalizeAllowMissing(r)));
}

function handleList(args) {
  const format = (argStr(args, 'format', '').trim().toLowerCase()) || 'zip';
  if (format !== 'zip') return errOut('unsupported_format', 'unsupported archive format: ' + format);

  const archiveRaw = (argStr(args, 'archive', '') || argStr(args, 'path', '')).trim();
  if (!archiveRaw) return errOut('invalid_argument', 'archive path is required');

  const pageRaw = argStr(args, 'page', '').trim();
  let page = 1;
  if (pageRaw !== '') {
    if (!/^\d+$/.test(pageRaw) || parseInt(pageRaw, 10) < 1) {
      return errOut('invalid_argument', 'page must be a positive integer');
    }
    page = parseInt(pageRaw, 10);
  }
  const pageSizeRaw = argStr(args, 'page_size', '').trim();
  let pageSize = 200;
  if (pageSizeRaw !== '') {
    if (!/^\d+$/.test(pageSizeRaw) || parseInt(pageSizeRaw, 10) < 1) {
      return errOut('invalid_argument', 'page_size must be a positive integer');
    }
    pageSize = Math.min(1000, parseInt(pageSizeRaw, 10));
  }
  const filter = argStr(args, 'filter', '').trim().toLowerCase();
  const password = argStr(args, 'password', '');
  const passwordBuf = password.length > 0 ? Buffer.from(password, 'utf8') : null;
  if (passwordBuf && passwordBuf.length > 1024) return errOut('invalid_argument', 'password must not exceed 1024 UTF-8 bytes');

  const allowedNorm = resolveAllowedRoots(args);
  const restricted = allowedNorm.length > 0;
  const archiveAbs = path.resolve(archiveRaw);
  const archiveCanon = canonicalizeAllowMissing(archiveAbs);
  if (restricted && !withinAny(normalizeForCompare(archiveCanon), allowedNorm)) {
    return errOut('permission_denied', 'archive path outside allowed_roots: ' + archiveRaw);
  }

  const parsed = parseZipArchive(archiveCanon, passwordBuf, true);
  if (parsed.err) return parsed.err;
  const summary = validateZipEntries(parsed.entries);

  const filtered = filter
    ? parsed.entries.filter((e) => e.name.toLowerCase().includes(filter))
    : parsed.entries;
  const start = (page - 1) * pageSize;
  const slice = start < filtered.length ? filtered.slice(start, start + pageSize) : [];
  const hasMore = start + slice.length < filtered.length;

  const jsonEntries = slice.map((e) => ({
    name: e.name,
    type: e.type,
    size: e.size,
    compressed_size: e.compressedSize,
    mtime: e.mtime,
    crc32: e.crc32Hex,
    method: e.methodName,
    mode: e.mode,
    symlink_target: e.symlinkTarget,
    unsafe_reason: e.unsafeReason,
    encrypted: e.encrypted,
  }));

  return {
    ok: '1',
    archive: archiveCanon,
    format: 'zip',
    size: String(parsed.fileSize),
    total_entries: String(parsed.entries.length),
    filtered_entries: String(filtered.length),
    files: String(summary.files),
    directories: String(summary.directories),
    symlinks: String(summary.symlinks),
    total_uncompressed_bytes: String(summary.totalUncomp),
    safe: summary.violationCount === 0 ? '1' : '0',
    violation_count: String(summary.violationCount),
    first_violation: summary.firstViolation,
    page: String(page),
    page_size: String(pageSize),
    has_more: hasMore ? '1' : '0',
    entries_json: JSON.stringify(jsonEntries),
  };
}

function handleExtract(args) {
  const startMs = Date.now();
  const format = (argStr(args, 'format', '').trim().toLowerCase()) || 'zip';
  if (format !== 'zip') return errOut('unsupported_format', 'unsupported archive format: ' + format);

  const archiveRaw = (argStr(args, 'archive', '') || argStr(args, 'path', '')).trim();
  if (!archiveRaw) return errOut('invalid_argument', 'archive path is required');
  const outputRaw = (argStr(args, 'output', '') || argStr(args, 'dest', '')).trim();
  if (!outputRaw) return errOut('invalid_argument', 'output directory is required');

  const overwriteFlag = parseBoolFlagWithDefault(argStr(args, 'overwrite', ''), false);
  if (overwriteFlag < 0) return errOut('invalid_argument', 'overwrite must be 1, 0, true or false');
  const overwrite = overwriteFlag === 1;
  const password = argStr(args, 'password', '');
  const passwordBuf = password.length > 0 ? Buffer.from(password, 'utf8') : null;
  if (passwordBuf && passwordBuf.length > 1024) return errOut('invalid_argument', 'password must not exceed 1024 UTF-8 bytes');

  let maxFiles = DEFAULT_MAX_FILES;
  const maxFilesRaw = argStr(args, 'max_files', '').trim();
  if (maxFilesRaw !== '') {
    if (!/^\d+$/.test(maxFilesRaw)) return errOut('invalid_argument', 'max_files must be a non-negative integer');
    maxFiles = parseInt(maxFilesRaw, 10);
  }
  let maxTotalBytes = DEFAULT_MAX_TOTAL_BYTES;
  const maxBytesRaw = argStr(args, 'max_total_bytes', '').trim();
  if (maxBytesRaw !== '') {
    if (!/^\d+$/.test(maxBytesRaw)) return errOut('invalid_argument', 'max_total_bytes must be a non-negative integer');
    maxTotalBytes = parseInt(maxBytesRaw, 10);
  }

  const allowedNorm = resolveAllowedRoots(args);
  const restricted = allowedNorm.length > 0;
  const archiveAbs = path.resolve(archiveRaw);
  const archiveCanon = canonicalizeAllowMissing(archiveAbs);
  if (restricted && !withinAny(normalizeForCompare(archiveCanon), allowedNorm)) {
    return errOut('permission_denied', 'archive path outside allowed_roots: ' + archiveRaw);
  }

  const outputAbs = path.resolve(outputRaw);
  const outputCanonFull = canonicalizeAllowMissing(outputAbs);
  const outputEff = effectiveOutputPath(outputAbs);
  if (restricted && (!withinAny(normalizeForCompare(outputCanonFull), allowedNorm) || !withinAny(normalizeForCompare(outputEff), allowedNorm))) {
    return errOut('permission_denied', 'output path outside allowed_roots: ' + outputRaw);
  }

  try {
    const outLst = fs.lstatSync(outputAbs);
    if (outLst.isSymbolicLink()) {
      return errOut('unsafe_archive_entry', 'refusing to extract into symlink output path: ' + outputAbs);
    }
    if (!outLst.isDirectory()) {
      return errOut('not_a_directory', 'output path exists and is not a directory: ' + outputAbs);
    }
  } catch (e) {
    if (e && e.code !== 'ENOENT') return errOut('io_error', 'cannot inspect output path: ' + e.message);
  }

  const parsed = parseZipArchive(archiveCanon, passwordBuf, false);
  if (parsed.err) return parsed.err;
  const summary = validateZipEntries(parsed.entries);
  if (summary.violationCount > 0) {
    return errOut('unsafe_archive_entry', summary.firstViolation);
  }
  if (summary.files + summary.symlinks > maxFiles) {
    return errOut('payload_too_large', `archive exceeds max_files limit (${maxFiles})`);
  }
  if (summary.totalUncomp > maxTotalBytes) {
    return errOut('payload_too_large', `archive exceeds max_total_bytes limit (${maxTotalBytes})`);
  }

  // Pre-flight checks against existing destination tree (zero writes before this passes)
  const outputBase = outputCanonFull;
  const outputBaseNorm = normalizeForCompare(outputBase);
  const dirListingCache = new Map();
  const getDirLowerMap = (dirPath) => {
    if (dirListingCache.has(dirPath)) return dirListingCache.get(dirPath);
    const map = new Map();
    try {
      const names = fs.readdirSync(dirPath);
      for (let i = 0; i < names.length; i++) {
        map.set(names[i].toLowerCase(), names[i]);
      }
    } catch (_) {}
    dirListingCache.set(dirPath, map);
    return map;
  };

  for (let i = 0; i < parsed.entries.length; i++) {
    const ent = parsed.entries[i];
    const targetPath = path.join(outputBase, ...ent.segments);
    const targetNorm = normalizeForCompare(targetPath);
    if (!withinOrEqual(targetNorm, outputBaseNorm) || (restricted && !withinAny(targetNorm, allowedNorm))) {
      return errOut('permission_denied', 'extracted path outside allowed boundary: ' + ent.name);
    }

    // Check existing ancestors & disk case conflicts
    let cur = outputBase;
    for (let s = 0; s < ent.segments.length; s++) {
      const seg = ent.segments[s];
      const next = path.join(cur, seg);
      if (fs.existsSync(cur)) {
        const lowerMap = getDirLowerMap(cur);
        const existingName = lowerMap.get(seg.toLowerCase());
        if (existingName && existingName !== seg) {
          return errOut('unsafe_archive_entry', `case_conflict: destination already has ${existingName} conflicting with ${ent.name}`);
        }
      }
      let lst = null;
      try {
        lst = fs.lstatSync(next);
      } catch (e) {
        if (e && e.code !== 'ENOENT') return errOut('io_error', 'cannot inspect destination path: ' + e.message);
      }
      const isLast = s === ent.segments.length - 1;
      if (!isLast) {
        if (lst) {
          if (lst.isSymbolicLink()) {
            return errOut('unsafe_archive_entry', 'symlink_escape: existing symlink ancestor at ' + next);
          }
          if (!lst.isDirectory()) {
            return errOut('not_a_directory', 'existing non-directory ancestor at ' + next);
          }
        }
      } else if (lst) {
        if (ent.type === 'dir') {
          if (lst.isSymbolicLink()) {
            return errOut('unsafe_archive_entry', 'symlink_escape: existing symlink at directory target ' + next);
          }
          if (!lst.isDirectory()) {
            return errOut('not_a_directory', 'existing file blocks directory extraction: ' + next);
          }
        } else {
          if (!overwrite) {
            return errOut('already_exists', 'destination already exists: ' + next);
          }
          if (lst.isDirectory() && !lst.isSymbolicLink()) {
            return errOut('not_a_file', 'cannot overwrite existing directory with file: ' + next);
          }
        }
      }
      cur = next;
    }
  }

  // Phase 2: perform extraction
  try {
    fs.mkdirSync(outputBase, { recursive: true });
  } catch (e) {
    return errOut('io_error', 'cannot create output directory: ' + e.message);
  }
  const outputReal = canonicalizeAllowMissing(outputBase);
  if (restricted && !withinAny(normalizeForCompare(outputReal), allowedNorm)) {
    return errOut('permission_denied', 'resolved output directory outside allowed_roots');
  }

  let fd;
  try {
    fd = fs.openSync(archiveCanon, 'r');
  } catch (e) {
    return errOut('io_error', 'cannot open archive for extraction: ' + e.message);
  }

  let filesExtracted = 0;
  let dirsExtracted = 0;
  let symlinksExtracted = 0;
  let bytesExtracted = 0;

  try {
    // Pass 1: directories and regular files
    for (let i = 0; i < parsed.entries.length; i++) {
      const ent = parsed.entries[i];
      if (ent.type === 'symlink') continue;
      const targetPath = path.join(outputReal, ...ent.segments);
      if (ent.type === 'dir') {
        fs.mkdirSync(targetPath, { recursive: true });
        dirsExtracted++;
        continue;
      }
      const parentDir = path.dirname(targetPath);
      fs.mkdirSync(parentDir, { recursive: true });
      const remaining = maxTotalBytes - bytesExtracted;
      const payload = readEntryPayload(fd, ent, remaining, passwordBuf);
      if (payload.err) return payload.err;

      try {
        const dstLst = fs.lstatSync(targetPath);
        if (dstLst.isSymbolicLink()) {
          fs.unlinkSync(targetPath);
        }
      } catch (_) {}

      fs.writeFileSync(targetPath, payload.data);
      if (ent.mode >= 0 && !IS_WIN) {
        try { fs.chmodSync(targetPath, ent.mode & 0o777); } catch (_) {}
      }
      filesExtracted++;
      bytesExtracted += payload.data.length;
    }

    // Pass 2: validated relative symlinks
    for (let i = 0; i < parsed.entries.length; i++) {
      const ent = parsed.entries[i];
      if (ent.type !== 'symlink') continue;
      const targetPath = path.join(outputReal, ...ent.segments);
      fs.mkdirSync(path.dirname(targetPath), { recursive: true });
      try {
        fs.lstatSync(targetPath);
        fs.unlinkSync(targetPath);
      } catch (_) {}
      fs.symlinkSync(ent.symlinkTarget, targetPath);
      symlinksExtracted++;
    }
  } catch (e) {
    return errOut('io_error', 'extraction failed: ' + (e && e.message ? e.message : String(e)));
  } finally {
    fs.closeSync(fd);
  }

  const durationMs = Math.max(0, Date.now() - startMs);
  return {
    ok: '1',
    archive: archiveCanon,
    output: outputReal,
    format: 'zip',
    files: String(filesExtracted),
    directories: String(dirsExtracted),
    symlinks: String(symlinksExtracted),
    bytes_extracted: String(bytesExtracted),
    duration_ms: String(durationMs),
  };
}

module.exports = {
  exec(args) {
    try {
      const action = (argStr(args, 'action', '').trim().toLowerCase()) || 'compress';
      if (action === 'compress') return handleCompress(args);
      if (action === 'list') return handleList(args);
      if (action === 'extract') return handleExtract(args);
      return errOut('invalid_action', 'unsupported action: ' + action);
    } catch (e) {
      return errOut('io_error', 'unexpected error: ' + (e && e.message ? e.message : String(e)));
    }
  },
  close() {},
};
