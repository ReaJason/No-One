'use strict';

/**
 * NoOne Archive Pack Plugin (archive.pack v1.0.0) for Node.js 16+.
 * Compresses target files and directories into a standard PKZIP archive using
 * built-in fs, path, crypto, and zlib modules with zero external dependencies.
 */

const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const zlib = require('zlib');

const DEFAULT_MAX_FILES = 200000;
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
    });
    dirsCount++;
    return 1;
  }

  function addFileEntry(filePath, rawName) {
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
        cdh.writeUInt16LE(0x0800, 8);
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

module.exports = {
  exec(args) {
    try {
      return handleCompress(args);
    } catch (e) {
      return errOut('io_error', 'unexpected error: ' + (e && e.message ? e.message : String(e)));
    }
  },
  close() {},
};
