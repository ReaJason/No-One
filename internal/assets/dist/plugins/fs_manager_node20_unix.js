'use strict';

const fs = require('fs');
const path = require('path');
const os = require('os');
const crypto = require('crypto');

const MAX_WRITE_BYTES = 512 * 1024;
const MAX_READ_BYTES = 512 * 1024;
const DEFAULT_READ_BYTES = 64 * 1024;
const MAX_READ_LINES = 1000;
const DEFAULT_READ_LINES = 200;
const MAX_CHUNK_BYTES = 1024 * 1024;
const DEFAULT_CHUNK_BYTES = 256 * 1024;
const MAX_PAGE_SIZE = 500;
const DEFAULT_PAGE_SIZE = 100;
const RE_UPLOAD_ID = /^[A-Za-z0-9._-]{1,64}$/;
const NOFOLLOW = fs.constants.O_NOFOLLOW || 0;
const MAX_ATTR_TIME_SECONDS = 253402300799;

function argStr(args, key, fallback) {
  const val = args && args[key];
  if (val === undefined || val === null) return fallback;
  return Buffer.isBuffer(val) ? (val.length === 0 ? fallback : val.toString('utf8')) : String(val);
}

function argInt(args, key, fallback) {
  const val = args && args[key];
  if (typeof val === 'number') return Number.isSafeInteger(val) ? val : fallback;
  if (typeof val === 'bigint') return Number(val);
  const str = argStr(args, key, '');
  if (str === '') return fallback;
  const parsed = parseInt(str, 10);
  return Number.isFinite(parsed) ? parsed : fallback;
}

function errOut(code, msg) {
  return { ok: '0', error_code: code, error_message: String(msg || code) };
}

function mapFsErr(err) {
  const code = err && err.code ? err.code : '';
  if (code === 'ENOENT') return errOut('path_not_found', err.message);
  if (code === 'EACCES' || code === 'EPERM' || code === 'EROFS') return errOut('permission_denied', err.message);
  if (code === 'EEXIST') return errOut('already_exists', err.message);
  if (code === 'EISDIR') return errOut('not_a_file', err.message);
  if (code === 'ENOTDIR') return errOut('not_a_directory', err.message);
  if (code === 'ENOTEMPTY') return errOut('dir_not_empty', err.message);
  return errOut('io_error', err && err.message ? err.message : String(err));
}

function defaultFileMode() {
  try { return 0o666 & ~process.umask(); } catch (_) { return 0o644; }
}

function safeUnlink(targetPath) {
  try { fs.unlinkSync(targetPath); } catch (_) {}
}

function isRootPath(targetPath) {
  return path.resolve(targetPath) === '/';
}

function isSymlinkPath(targetPath) {
  try { return fs.lstatSync(targetPath).isSymbolicLink(); } catch (_) { return false; }
}

function computeNodeId() {
  return crypto.createHash('md5').update((os.hostname() || '') + '|' + os.tmpdir(), 'utf8').digest('hex').slice(0, 16);
}

function hasParentTraversal(rawPath) {
  return String(rawPath || '').split(/[\\/]+/).includes('..');
}

function isDanglingSymlink(rawPath) {
  const abs = path.resolve(rawPath || process.cwd());
  try {
    if (fs.lstatSync(abs).isSymbolicLink()) {
      try { fs.realpathSync(abs); return false; } catch (_) { return true; }
    }
  } catch (_) {}
  return false;
}

function resolveRealOrParent(rawPath) {
  const abs = path.resolve(rawPath || process.cwd());
  try {
    return fs.realpathSync(abs);
  } catch (_) {
    const parts = [];
    let cur = abs;
    for (;;) {
      const parent = path.dirname(cur);
      if (parent === cur) return abs;
      parts.unshift(path.basename(cur));
      cur = parent;
      try { return path.join(fs.realpathSync(cur), ...parts); } catch (__) {}
    }
  }
}

function isWithinAllowedRoots(resolvedPath, allowedRootsRaw) {
  if (!allowedRootsRaw) return true;
  const roots = allowedRootsRaw.split('\n').map((s) => s.trim()).filter(Boolean);
  if (!roots.length) return true;
  const target = path.resolve(resolvedPath);
  for (const root of roots) {
    const normRoot = resolveRealOrParent(root);
    if (target === normRoot || target.startsWith(normRoot === '/' ? '/' : normRoot + '/')) return true;
  }
  return false;
}

function detectBinary(buf) {
  const len = Math.min(buf.length, 8192);
  if (len === 0) return false;
  let ctrl = 0;
  for (let i = 0; i < len; i++) {
    const b = buf[i];
    if (b === 0) return true;
    if (b < 7 || (b > 13 && b < 32 && b !== 27)) ctrl++;
  }
  return (ctrl / len) > 0.1;
}

function hashFile(filePath, algo) {
  const hash = crypto.createHash(algo);
  const fd = fs.openSync(filePath, 'r');
  try {
    const buf = Buffer.allocUnsafe(65536);
    let n;
    while ((n = fs.readSync(fd, buf, 0, buf.length, null)) > 0) hash.update(buf.subarray(0, n));
  } finally {
    fs.closeSync(fd);
  }
  return hash.digest('hex');
}

function checkAccess(targetPath, mode) {
  try { fs.accessSync(targetPath, mode); return true; } catch (_) { return false; }
}

function parseStrictAttrInt(args, key, max) {
  const raw = args ? args[key] : undefined;
  if (raw === undefined || raw === null) return { present: false };
  let text;
  if (typeof raw === 'number') {
    if (!Number.isSafeInteger(raw)) return { present: true, error: key + ' must be an integer' };
    text = String(raw);
  } else if (typeof raw === 'bigint') {
    text = raw.toString(10);
  } else if (Buffer.isBuffer(raw)) {
    text = raw.toString('utf8');
  } else if (typeof raw === 'string') {
    text = raw;
  } else {
    return { present: true, error: key + ' must be a decimal integer string' };
  }
  if (!/^[0-9]+$/.test(text)) {
    return { present: true, error: key + ' must be a non-negative decimal integer' };
  }
  const parsed = Number(text);
  if (!Number.isSafeInteger(parsed) || parsed < 0 || parsed > max) {
    return { present: true, error: key + ' out of range' };
  }
  return { present: true, value: parsed };
}

function entryModeAndAtime(st) {
  const hasMode = st && typeof st.mode === 'number' && Number.isFinite(st.mode);
  const hasAtime = st && typeof st.atimeMs === 'number' && Number.isFinite(st.atimeMs);
  return {
    mode: hasMode ? (st.mode & 0o7777) : -1,
    atime: hasAtime ? Math.floor(st.atimeMs / 1000) : 0,
  };
}

function writeBufferAll(fd, buf) {
  let written = 0;
  while (written < buf.length) {
    const n = fs.writeSync(fd, buf, written, buf.length - written);
    if (n <= 0) throw new Error('short write to upload temp file');
    written += n;
  }
}

function resolveReadableFile(rawPath, allowedRoots) {
  if (!rawPath) return { err: errOut('invalid_argument', 'path is required') };
  if (isDanglingSymlink(rawPath)) return { err: errOut('permission_denied', 'refusing unresolved symlink') };
  const resolved = resolveRealOrParent(rawPath);
  if (!isWithinAllowedRoots(resolved, allowedRoots)) return { err: errOut('permission_denied', 'path outside allowed_roots') };
  let st;
  try { st = fs.statSync(resolved); } catch (e) { return { err: mapFsErr(e) }; }
  if (st.isDirectory()) return { err: errOut('not_a_file', 'path is a directory') };
  return { resolved, st };
}

function handleList(args, allowedRoots) {
  const rawPath = argStr(args, 'path', '') || process.cwd();
  const page = Math.max(1, argInt(args, 'page', 1));
  const pageSize = Math.max(1, Math.min(MAX_PAGE_SIZE, argInt(args, 'page_size', DEFAULT_PAGE_SIZE)));
  const sortBy = argStr(args, 'sort', 'name');
  const dirMult = argStr(args, 'order', 'asc') === 'desc' ? -1 : 1;

  const resolved = resolveRealOrParent(rawPath);
  if (!isWithinAllowedRoots(resolved, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
  let st;
  try { st = fs.statSync(resolved); } catch (e) { return mapFsErr(e); }
  if (!st.isDirectory()) return errOut('not_a_directory', 'path is not a directory');

  let dirents;
  try { dirents = fs.readdirSync(resolved, { withFileTypes: true }); } catch (e) { return mapFsErr(e); }
  if (dirents.length > 50000) return errOut('payload_too_large', 'directory exceeds 50000 entry listing cap');

  const needSortStat = sortBy === 'size' || sortBy === 'mtime';
  const items = [];
  for (const dirent of dirents) {
    const name = dirent.name;
    const full = path.join(resolved, name);
    let isLink = dirent.isSymbolicLink();
    let isDir = dirent.isDirectory();
    let isFile = dirent.isFile();
    let entryStat = null;
    let symlinkTarget = '';

    if (!isLink && !isDir && !isFile) {
      try { entryStat = fs.lstatSync(full); } catch (_) { continue; }
      isLink = entryStat.isSymbolicLink();
      isDir = entryStat.isDirectory();
      isFile = entryStat.isFile();
    }
    if (isLink) {
      try { symlinkTarget = fs.readlinkSync(full); } catch (_) {}
      try {
        entryStat = fs.statSync(full);
        isDir = entryStat.isDirectory();
        isFile = entryStat.isFile();
      } catch (_) {
        if (!entryStat) { try { entryStat = fs.lstatSync(full); } catch (__) { continue; } }
      }
    } else if (!entryStat && needSortStat && !(sortBy === 'size' && isDir)) {
      try { entryStat = fs.statSync(full); } catch (_) { continue; }
    }

    const type = isDir ? 'dir' : (isFile ? 'file' : (isLink ? 'symlink' : 'other'));
    const attrs = entryModeAndAtime(entryStat);
    items.push({
      name,
      path: full,
      type,
      size: (entryStat && !isDir) ? entryStat.size : 0,
      mtime: entryStat ? Math.floor(entryStat.mtimeMs / 1000) : 0,
      mode: attrs.mode,
      atime: attrs.atime,
      symlink_target: symlinkTarget,
      stated: entryStat !== null,
    });
  }

  items.sort((a, b) => {
    const dirDiff = (a.type === 'dir' ? 0 : 1) - (b.type === 'dir' ? 0 : 1);
    if (dirDiff !== 0) return dirDiff;
    const cmp = sortBy === 'size' ? (a.size - b.size) : (sortBy === 'mtime' ? (a.mtime - b.mtime) : a.name.localeCompare(b.name));
    return cmp !== 0 ? cmp * dirMult : a.name.localeCompare(b.name);
  });

  const total = items.length;
  const start = (page - 1) * pageSize;
  const slice = (start < total ? items.slice(start, start + pageSize) : []).map((item) => {
    if (!item.stated) {
      try {
        const fst = fs.statSync(item.path);
        item.size = item.type === 'dir' ? 0 : fst.size;
        item.mtime = Math.floor(fst.mtimeMs / 1000);
        const attrs = entryModeAndAtime(fst);
        item.mode = attrs.mode;
        item.atime = attrs.atime;
      } catch (_) {}
    }
    return {
      name: item.name, path: item.path, type: item.type,
      size: item.size, mtime: item.mtime,
      mode: item.mode, atime: item.atime,
      executable: checkAccess(item.path, fs.constants.X_OK),
      readable: checkAccess(item.path, fs.constants.R_OK),
      writable: checkAccess(item.path, fs.constants.W_OK),
      symlink_target: item.symlink_target,
    };
  });

  return {
    ok: '1',
    resolved_path: resolved,
    parent_path: isRootPath(resolved) ? '' : path.dirname(resolved),
    total: String(total),
    page: String(page),
    page_size: String(pageSize),
    has_more: (start + slice.length) < total ? '1' : '0',
    entries: JSON.stringify(slice),
  };
}

function handleRead(args, allowedRoots) {
  const target = resolveReadableFile(argStr(args, 'path', ''), allowedRoots);
  if (target.err) return target.err;
  const { resolved, st } = target;
  const fileSize = st.size;

  if (argStr(args, 'mode', 'bytes') === 'lines') {
    const startLine = Math.max(1, argInt(args, 'start_line', 1));
    const maxLines = Math.max(1, Math.min(MAX_READ_LINES, argInt(args, 'limit', DEFAULT_READ_LINES)));
    let fd;
    try { fd = fs.openSync(resolved, 'r'); } catch (e) { return mapFsErr(e); }
    try {
      const probe = Buffer.allocUnsafe(Math.min(8192, fileSize));
      const pn = probe.length > 0 ? fs.readSync(fd, probe, 0, probe.length, 0) : 0;
      const sample = probe.subarray(0, pn);
      if (detectBinary(sample)) {
        return {
          ok: '1', resolved_path: resolved, file_size: String(fileSize),
          offset: '0', next_offset: String(pn), eof: pn >= fileSize ? '1' : '0',
          is_binary: '1', encoding: 'binary', content: sample,
        };
      }
      const ioBuf = Buffer.allocUnsafe(65536);
      const outChunks = [];
      let filePos = 0, curLine = 1, outBytes = 0, linesRead = 0;
      let lineParts = [], lineBytes = 0, hitByteCap = false, consumedBytes = 0;

      while (filePos < fileSize && linesRead < maxLines && !hitByteCap) {
        const n = fs.readSync(fd, ioBuf, 0, ioBuf.length, filePos);
        if (n <= 0) break;
        let segStart = 0;
        for (let i = 0; i < n; i++) {
          if (ioBuf[i] !== 0x0a) continue;
          const sliceLen = (i + 1) - segStart;
          if (curLine >= startLine) {
            if (lineBytes + sliceLen > MAX_READ_BYTES || outBytes + lineBytes + sliceLen > MAX_READ_BYTES) {
              if (linesRead === 0) return errOut('payload_too_large', 'single line exceeds 512 KiB; use bytes mode');
              hitByteCap = true;
              break;
            }
            const piece = Buffer.from(ioBuf.subarray(segStart, i + 1));
            lineParts.push(piece);
            lineBytes += piece.length;
            for (const part of lineParts) outChunks.push(part);
            outBytes += lineBytes;
            linesRead++;
            consumedBytes = filePos + i + 1;
            lineParts = [];
            lineBytes = 0;
            curLine++;
            segStart = i + 1;
            if (linesRead >= maxLines) break;
          } else {
            curLine++;
            segStart = i + 1;
          }
        }
        if (!hitByteCap && linesRead < maxLines && segStart < n && curLine >= startLine) {
          const remLen = n - segStart;
          if (lineBytes + remLen > MAX_READ_BYTES) {
            if (linesRead === 0) return errOut('payload_too_large', 'single line exceeds 512 KiB; use bytes mode');
            hitByteCap = true;
          } else {
            lineParts.push(Buffer.from(ioBuf.subarray(segStart, n)));
            lineBytes += remLen;
          }
        }
        filePos += n;
      }

      if (!hitByteCap && linesRead < maxLines && filePos >= fileSize) {
        if (lineBytes > 0 && curLine >= startLine) {
          if (outBytes + lineBytes <= MAX_READ_BYTES) {
            for (const part of lineParts) outChunks.push(part);
            outBytes += lineBytes;
            linesRead++;
            consumedBytes = fileSize;
          } else if (linesRead === 0) {
            return errOut('payload_too_large', 'single line exceeds 512 KiB; use bytes mode');
          } else {
            hitByteCap = true;
          }
        } else {
          consumedBytes = fileSize;
        }
      }

      return {
        ok: '1', resolved_path: resolved, file_size: String(fileSize),
        offset: String(startLine), next_offset: String(startLine + linesRead),
        eof: (!hitByteCap && consumedBytes >= fileSize) ? '1' : '0',
        is_binary: '0', encoding: 'utf-8', content: Buffer.concat(outChunks),
      };
    } finally {
      fs.closeSync(fd);
    }
  }

  const offset = argInt(args, 'offset', 0);
  const limit = Math.max(1, Math.min(MAX_READ_BYTES, argInt(args, 'limit', DEFAULT_READ_BYTES)));
  if (offset < 0 || offset > fileSize) return errOut('invalid_range', 'offset out of range');
  const toRead = Math.min(limit, fileSize - offset);
  let fd;
  try { fd = fs.openSync(resolved, 'r'); } catch (e) { return mapFsErr(e); }
  try {
    const buf = Buffer.allocUnsafe(toRead);
    const n = toRead > 0 ? fs.readSync(fd, buf, 0, toRead, offset) : 0;
    const content = buf.subarray(0, n);
    let isBin = detectBinary(content);
    if (!isBin && offset > 0 && fileSize > 0) {
      const head = Buffer.allocUnsafe(Math.min(8192, fileSize));
      const hn = fs.readSync(fd, head, 0, head.length, 0);
      isBin = detectBinary(head.subarray(0, hn));
    }
    const nextOffset = offset + n;
    return {
      ok: '1', resolved_path: resolved, file_size: String(fileSize),
      offset: String(offset), next_offset: String(nextOffset),
      eof: nextOffset >= fileSize ? '1' : '0',
      is_binary: isBin ? '1' : '0', encoding: isBin ? 'binary' : 'utf-8', content,
    };
  } finally {
    fs.closeSync(fd);
  }
}

function handleWrite(args, allowedRoots) {
  const rawPath = argStr(args, 'path', '');
  if (!rawPath) return errOut('invalid_argument', 'path is required');
  if (isDanglingSymlink(rawPath)) return errOut('permission_denied', 'refusing to write through unresolved symlink');
  const content = (args && Buffer.isBuffer(args.content)) ? args.content : Buffer.alloc(0);
  if (content.length > MAX_WRITE_BYTES) return errOut('payload_too_large', 'content exceeds 512 KiB');
  const createParents = argStr(args, 'create_parents', '0') === '1';
  const overwrite = argStr(args, 'overwrite', '1') !== '0';

  const resolved = resolveRealOrParent(rawPath);
  if (!isWithinAllowedRoots(resolved, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');

  let exists = false;
  try {
    if (fs.statSync(resolved).isDirectory()) return errOut('not_a_file', 'target is a directory');
    exists = true;
  } catch (e) {
    if (e.code !== 'ENOENT') return mapFsErr(e);
  }
  if (exists && !overwrite) return errOut('already_exists', 'file already exists');

  const parentDir = path.dirname(resolved);
  if (!fs.existsSync(parentDir)) {
    if (!createParents) return errOut('path_not_found', 'parent directory does not exist');
    try { fs.mkdirSync(parentDir, { recursive: true }); } catch (e) { return mapFsErr(e); }
  }

  try {
    fs.writeFileSync(resolved, content);
    const st = fs.statSync(resolved);
    return {
      ok: '1', resolved_path: fs.realpathSync(resolved),
      bytes_written: String(content.length), mtime: String(Math.floor(st.mtimeMs / 1000)),
    };
  } catch (e) {
    return mapFsErr(e);
  }
}

function handleUpload(args, allowedRoots) {
  const rawPath = argStr(args, 'path', '');
  const uploadId = argStr(args, 'upload_id', '');
  const abortUpload = argStr(args, 'abort', '0') === '1';
  const probeUpload = argStr(args, 'probe', '0') === '1';
  const stagingMode = argStr(args, 'staging_mode', 'system_tmp') || 'system_tmp';
  const rawStagingDir = argStr(args, 'staging_dir', '');
  if (!RE_UPLOAD_ID.test(uploadId)) return errOut('invalid_argument', 'invalid upload_id');

  const nodeId = computeNodeId();
  const expectedNodeId = argStr(args, 'expected_node_id', '');
  if (expectedNodeId && expectedNodeId.toLowerCase() !== nodeId) {
    return errOut('node_mismatch', 'upload routed to different backend node: expected ' + expectedNodeId + ', got ' + nodeId);
  }
  if (
    stagingMode !== 'system_tmp' &&
    stagingMode !== 'target_dir' &&
    stagingMode !== 'custom_dir' &&
    stagingMode !== 'in_place'
  ) {
    return errOut('invalid_argument', 'unsupported staging_mode: ' + stagingMode);
  }

  let resolved = '';
  let parentDir = '';
  let resolvedStagingDir = '';
  let tmpPath = '';

  if (stagingMode === 'system_tmp') {
    tmpPath = path.join(os.tmpdir(), '.upl-' + uploadId + '.part');
  } else if (stagingMode === 'target_dir') {
    if (!rawPath) return errOut('invalid_argument', 'path is required');
    if (isDanglingSymlink(rawPath)) return errOut('permission_denied', 'refusing to upload through unresolved symlink');
    resolved = resolveRealOrParent(rawPath);
    if (!isWithinAllowedRoots(resolved, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
    parentDir = path.dirname(resolved);
    tmpPath = path.join(parentDir, '.upl-' + uploadId + '.part');
  } else if (stagingMode === 'custom_dir') {
    if (!rawStagingDir) return errOut('invalid_argument', 'staging_dir is required');
    if (hasParentTraversal(rawStagingDir)) return errOut('invalid_argument', 'staging_dir must not contain traversal segments');
    if (isDanglingSymlink(rawStagingDir)) return errOut('permission_denied', 'refusing unresolved symlink');
    resolvedStagingDir = resolveRealOrParent(rawStagingDir);
    if (!isWithinAllowedRoots(resolvedStagingDir, allowedRoots)) return errOut('permission_denied', 'staging_dir outside allowed_roots');
    tmpPath = path.join(resolvedStagingDir, '.upl-' + uploadId + '.part');
  } else if (stagingMode === 'in_place') {
    if (!rawPath) return errOut('invalid_argument', 'path is required');
    if (isDanglingSymlink(rawPath)) return errOut('permission_denied', 'refusing to upload through unresolved symlink');
    resolved = resolveRealOrParent(rawPath);
    if (!isWithinAllowedRoots(resolved, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
    parentDir = path.dirname(resolved);
    tmpPath = resolved;
  }

  if (abortUpload) {
    if (stagingMode === 'in_place') {
      if (argStr(args, 'abort_unlink', '0') === '1' && !isSymlinkPath(path.resolve(rawPath)) && !isSymlinkPath(resolved)) {
        try {
          const st = fs.lstatSync(resolved);
          if (!st.isSymbolicLink() && st.isFile()) safeUnlink(resolved);
        } catch (_) {}
      }
      return { ok: '1', aborted: '1', node_id: nodeId };
    }
    if (stagingMode === 'target_dir' && !fs.existsSync(parentDir)) return { ok: '1', aborted: '1', node_id: nodeId };
    if (stagingMode === 'custom_dir' && !fs.existsSync(resolvedStagingDir)) return { ok: '1', aborted: '1', node_id: nodeId };
    if (!isSymlinkPath(tmpPath)) safeUnlink(tmpPath);
    return { ok: '1', aborted: '1', node_id: nodeId };
  }

  if (probeUpload) {
    if (stagingMode === 'in_place') {
      if (isSymlinkPath(path.resolve(rawPath)) || isSymlinkPath(resolved)) return errOut('permission_denied', 'refusing symlink upload target');
      try {
        const st = fs.lstatSync(resolved);
        if (st.isSymbolicLink()) return errOut('permission_denied', 'refusing symlink upload target');
        if (!st.isFile()) return errOut('io_error', 'upload target path is not a regular file');
        return { ok: '1', exists: '1', received_bytes: String(st.size), node_id: nodeId };
      } catch (e) {
        if (e && e.code === 'ENOENT') return { ok: '1', exists: '0', received_bytes: '0', node_id: nodeId };
        return mapFsErr(e);
      }
    }
    if (stagingMode === 'target_dir' && !fs.existsSync(parentDir)) return { ok: '1', exists: '0', received_bytes: '0', node_id: nodeId };
    if (stagingMode === 'custom_dir') {
      if (!fs.existsSync(resolvedStagingDir)) return { ok: '1', exists: '0', received_bytes: '0', node_id: nodeId };
      try {
        if (!fs.statSync(resolvedStagingDir).isDirectory()) return errOut('not_a_directory', 'staging_dir is not a directory');
      } catch (e) {
        if (e && e.code === 'ENOENT') return { ok: '1', exists: '0', received_bytes: '0', node_id: nodeId };
        return mapFsErr(e);
      }
    }
    if (isSymlinkPath(tmpPath)) return errOut('permission_denied', 'refusing symlink temp file');
    try {
      const st = fs.lstatSync(tmpPath);
      if (st.isSymbolicLink()) return errOut('permission_denied', 'refusing symlink temp file');
      if (!st.isFile()) return errOut('io_error', 'upload temp path is not a regular file');
      return { ok: '1', exists: '1', received_bytes: String(st.size), node_id: nodeId };
    } catch (e) {
      if (e && e.code === 'ENOENT') return { ok: '1', exists: '0', received_bytes: '0', node_id: nodeId };
      return mapFsErr(e);
    }
  }

  const offset = argInt(args, 'offset', -1);
  const isLast = argStr(args, 'is_last', '0') === '1';
  const expectedSha = argStr(args, 'expected_sha256', '').toLowerCase();
  const expectedMd5 = argStr(args, 'expected_md5', '').toLowerCase();
  const checksumAlgoReq = argStr(args, 'checksum_algo', '').toLowerCase();
  const createParents = argStr(args, 'create_parents', '0') === '1';
  const overwrite = argStr(args, 'overwrite', '1') !== '0';
  const chunk = (args && Buffer.isBuffer(args.chunk)) ? args.chunk : Buffer.alloc(0);

  if (!rawPath) return errOut('invalid_argument', 'path is required');
  if (!resolved) {
    if (isDanglingSymlink(rawPath)) return errOut('permission_denied', 'refusing to upload through unresolved symlink');
    resolved = resolveRealOrParent(rawPath);
    if (!isWithinAllowedRoots(resolved, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
    parentDir = path.dirname(resolved);
  }
  if (offset < 0) return errOut('invalid_range', 'offset must be >= 0');
  if (chunk.length > MAX_CHUNK_BYTES) return errOut('payload_too_large', 'chunk exceeds 1 MiB');

  const chunkLenRaw = argStr(args, 'chunk_len', '');
  if (chunkLenRaw !== '') {
    if (!/^-?[0-9]+$/.test(chunkLenRaw)) return errOut('chunk_corrupted', 'invalid chunk_len: ' + chunkLenRaw);
    const expectedChunkLen = Number(chunkLenRaw);
    if (!Number.isFinite(expectedChunkLen) || expectedChunkLen < 0 || expectedChunkLen !== chunk.length) {
      return errOut('chunk_corrupted', `chunk length mismatch: expected ${expectedChunkLen}, got ${chunk.length}`);
    }
  }
  const chunkMd5Req = argStr(args, 'chunk_md5', '').toLowerCase();
  if (chunkMd5Req !== '') {
    const actualChunkMd5 = crypto.createHash('md5').update(chunk).digest('hex');
    if (actualChunkMd5 !== chunkMd5Req) {
      return errOut('chunk_corrupted', `chunk md5 mismatch: expected ${chunkMd5Req}, got ${actualChunkMd5}`);
    }
  }

  if (stagingMode === 'in_place') {
    if (isSymlinkPath(path.resolve(rawPath)) || isSymlinkPath(resolved)) return errOut('permission_denied', 'refusing symlink upload target');
  } else if (isSymlinkPath(tmpPath)) {
    return errOut('permission_denied', 'refusing symlink temp file');
  }

  if (offset === 0) {
    try {
      const targetStat = fs.lstatSync(resolved);
      if (stagingMode === 'in_place' && targetStat.isSymbolicLink()) return errOut('permission_denied', 'refusing symlink upload target');
      if (targetStat.isDirectory()) return errOut('not_a_file', 'target is a directory');
      if (!overwrite) return errOut('already_exists', 'file already exists');
    } catch (e) {
      if (e && e.code !== 'ENOENT') return mapFsErr(e);
    }
    if (!fs.existsSync(parentDir)) {
      if (!createParents) return errOut('path_not_found', 'parent directory does not exist');
      if (stagingMode === 'target_dir' || stagingMode === 'in_place') {
        try { fs.mkdirSync(parentDir, { recursive: true }); } catch (e) { return mapFsErr(e); }
      }
    }
    if (stagingMode === 'custom_dir') {
      try {
        if (!fs.statSync(resolvedStagingDir).isDirectory()) return errOut('not_a_directory', 'staging_dir is not a directory');
      } catch (e) {
        if (e && e.code === 'ENOENT') {
          if (!createParents) return errOut('path_not_found', 'staging directory does not exist');
          try { fs.mkdirSync(resolvedStagingDir, { recursive: true }); } catch (mkErr) { return mapFsErr(mkErr); }
        } else {
          return mapFsErr(e);
        }
      }
    }
  }

  let localTmp = '';
  const writeTarget = stagingMode === 'in_place' ? resolved : tmpPath;
  const openMode = stagingMode === 'in_place' ? defaultFileMode() : 0o600;
  try {
    if (offset === 0) {
      const fd = fs.openSync(writeTarget, fs.constants.O_WRONLY | fs.constants.O_CREAT | fs.constants.O_TRUNC | NOFOLLOW, openMode);
      try { if (chunk.length > 0) writeBufferAll(fd, chunk); } finally { fs.closeSync(fd); }
    } else {
      let st;
      try { st = fs.lstatSync(writeTarget); } catch (_) { return errOut('invalid_range', 'upload session not found for non-zero offset'); }
      if (st.isSymbolicLink()) return errOut('permission_denied', stagingMode === 'in_place' ? 'refusing symlink upload target' : 'refusing symlink temp file');
      if (stagingMode === 'in_place' && !st.isFile()) return errOut('not_a_file', 'target is not a regular file');
      if (st.size !== offset) return errOut('invalid_range', `expected offset ${st.size}, got ${offset}`);
      const fd = fs.openSync(writeTarget, fs.constants.O_WRONLY | fs.constants.O_APPEND | NOFOLLOW, openMode);
      try { if (chunk.length > 0) writeBufferAll(fd, chunk); } finally { fs.closeSync(fd); }
    }

    const receivedBytes = offset + chunk.length;
    if (!isLast) return { ok: '1', resolved_path: resolved, received_bytes: String(receivedBytes), finished: '0', node_id: nodeId };

    let algo = checksumAlgoReq || ((expectedMd5 && !expectedSha) ? 'md5' : 'sha256');
    if (algo !== 'none' && algo !== 'md5' && algo !== 'sha256') {
      safeUnlink(writeTarget);
      return errOut('invalid_argument', 'unsupported checksum_algo: ' + algo);
    }
    if (algo === 'none' && (expectedSha || expectedMd5)) algo = (expectedMd5 && !expectedSha) ? 'md5' : 'sha256';

    let digest = '';
    if (algo === 'sha256' || algo === 'md5') {
      digest = hashFile(writeTarget, algo);
      const expected = algo === 'sha256' ? expectedSha : expectedMd5;
      if (expected && digest !== expected) {
        safeUnlink(writeTarget);
        return errOut('checksum_mismatch', `expected ${expected}, got ${digest}`);
      }
    }

    if (stagingMode !== 'in_place') {
      let targetMode = null;
      try {
        const targetStat = fs.lstatSync(resolved);
        if (targetStat.isDirectory()) { safeUnlink(tmpPath); return errOut('not_a_file', 'target is a directory'); }
        if (!overwrite) { safeUnlink(tmpPath); return errOut('already_exists', 'file already exists'); }
        if (!targetStat.isSymbolicLink()) targetMode = targetStat.mode & 0o777;
      } catch (e) {
        if (e && e.code !== 'ENOENT') { safeUnlink(tmpPath); return mapFsErr(e); }
      }

      if (!fs.existsSync(parentDir)) {
        if (!createParents) { safeUnlink(tmpPath); return errOut('path_not_found', 'parent directory does not exist'); }
        fs.mkdirSync(parentDir, { recursive: true });
      }

      try {
        fs.renameSync(tmpPath, resolved);
      } catch (e) {
        if (e && e.code !== 'EXDEV') throw e;
        localTmp = path.join(parentDir, '.fs-tmp-' + uploadId);
        fs.copyFileSync(tmpPath, localTmp);
        fs.renameSync(localTmp, resolved);
        localTmp = '';
        safeUnlink(tmpPath);
      }
      try { fs.chmodSync(resolved, targetMode !== null ? targetMode : defaultFileMode()); } catch (_) {}
    }

    const out = {
      ok: '1', resolved_path: fs.realpathSync(resolved),
      received_bytes: String(receivedBytes), finished: '1', checksum_algo: algo,
      node_id: nodeId,
    };
    if (digest) { out[algo] = digest; out.checksum = digest; }
    const mtimeRaw = argStr(args, 'mtime', '').trim();
    if (mtimeRaw !== '' && /^[0-9]+$/.test(mtimeRaw)) {
      const mtimeSec = Number(mtimeRaw);
      if (Number.isSafeInteger(mtimeSec) && mtimeSec > 0 && mtimeSec <= MAX_ATTR_TIME_SECONDS) {
        try {
          fs.utimesSync(resolved, mtimeSec, mtimeSec);
          out.mtime = String(Math.floor(fs.statSync(resolved).mtimeMs / 1000));
        } catch (_) {}
      }
    }
    return out;
  } catch (e) {
    if (localTmp) safeUnlink(localTmp);
    if (isLast && stagingMode !== 'in_place') safeUnlink(tmpPath);
    return mapFsErr(e);
  }
}

function handleDownload(args, allowedRoots) {
  const target = resolveReadableFile(argStr(args, 'path', ''), allowedRoots);
  if (target.err) return target.err;
  const { resolved, st } = target;
  const fileSize = st.size;
  const offset = argInt(args, 'offset', 0);
  const chunkSize = Math.max(1, Math.min(MAX_CHUNK_BYTES, argInt(args, 'chunk_size', DEFAULT_CHUNK_BYTES)));
  if (offset < 0 || offset > fileSize) return errOut('invalid_range', 'offset out of range');

  const toRead = Math.min(chunkSize, fileSize - offset);
  let fd;
  try { fd = fs.openSync(resolved, 'r'); } catch (e) { return mapFsErr(e); }
  let chunk;
  try {
    const buf = Buffer.allocUnsafe(toRead);
    const n = toRead > 0 ? fs.readSync(fd, buf, 0, toRead, offset) : 0;
    chunk = buf.subarray(0, n);
  } catch (e) {
    return mapFsErr(e);
  } finally {
    fs.closeSync(fd);
  }
  const nextOffset = offset + chunk.length;
  const eof = nextOffset >= fileSize;
  const resp = {
    ok: '1', resolved_path: resolved, file_size: String(fileSize),
    mtime: String(Math.floor(st.mtimeMs / 1000)),
    offset: String(offset), next_offset: String(nextOffset),
    eof: eof ? '1' : '0', chunk_len: String(chunk.length), chunk,
  };
  if (argStr(args, 'with_chunk_md5', '0') === '1') {
    resp.chunk_md5 = crypto.createHash('md5').update(chunk).digest('hex');
  }
  if (eof) {
    try {
      if (argStr(args, 'with_sha256', '0') === '1') resp.sha256 = hashFile(resolved, 'sha256');
      if (argStr(args, 'with_md5', '0') === '1') resp.md5 = hashFile(resolved, 'md5');
    } catch (e) {
      return mapFsErr(e);
    }
  }
  return resp;
}

function handleHash(args, allowedRoots) {
  const rawPath = argStr(args, 'path', '');
  if (!rawPath) return errOut('invalid_argument', 'path is required');
  if (isDanglingSymlink(rawPath)) return errOut('permission_denied', 'refusing unresolved symlink');
  const algo = argStr(args, 'algo', 'sha256').toLowerCase();
  if (algo !== 'sha256' && algo !== 'md5') return errOut('invalid_argument', 'unsupported checksum algo: ' + algo);
  const target = resolveReadableFile(rawPath, allowedRoots);
  if (target.err) return target.err;
  try {
    const digest = hashFile(target.resolved, algo);
    const out = {
      ok: '1', resolved_path: target.resolved, file_size: String(target.st.size),
      mtime: String(Math.floor(target.st.mtimeMs / 1000)), checksum_algo: algo, checksum: digest,
    };
    out[algo] = digest;
    return out;
  } catch (e) {
    return mapFsErr(e);
  }
}

function countTree(targetPath) {
  let lst;
  try { lst = fs.lstatSync(targetPath); } catch (_) { return 0; }
  if (!lst.isDirectory()) return 1;
  let total = 1;
  for (const name of fs.readdirSync(targetPath)) total += countTree(path.join(targetPath, name));
  return total;
}

function handleDelete(args, allowedRoots) {
  const rawPath = argStr(args, 'path', '');
  if (!rawPath) return errOut('invalid_argument', 'path is required');
  const recursive = argStr(args, 'recursive', '0') === '1';

  const abs = path.resolve(rawPath);
  if (isRootPath(abs)) return errOut('permission_denied', 'refusing to delete root directory');
  const parentReal = resolveRealOrParent(path.dirname(abs));
  const target = path.join(parentReal, path.basename(abs));
  if (isRootPath(target)) return errOut('permission_denied', 'refusing to delete root directory');
  if (!isWithinAllowedRoots(parentReal, allowedRoots) || !isWithinAllowedRoots(target, allowedRoots)) {
    return errOut('permission_denied', 'path outside allowed_roots');
  }

  let st;
  try { st = fs.lstatSync(target); } catch (e) { return mapFsErr(e); }
  try {
    if (st.isSymbolicLink() || !st.isDirectory()) {
      fs.unlinkSync(target);
      return { ok: '1', resolved_path: target, deleted_count: '1' };
    }
    if (fs.readdirSync(target).length > 0 && !recursive) return errOut('dir_not_empty', 'directory is not empty');
    const count = recursive ? countTree(target) : 1;
    if (recursive) fs.rmSync(target, { recursive: true, force: false });
    else fs.rmdirSync(target);
    return { ok: '1', resolved_path: target, deleted_count: String(count) };
  } catch (e) {
    return mapFsErr(e);
  }
}

function handleMkdir(args, allowedRoots) {
  const rawPath = argStr(args, 'path', '');
  if (!rawPath) return errOut('invalid_argument', 'path is required');
  if (isDanglingSymlink(rawPath)) return errOut('permission_denied', 'refusing unresolved symlink');
  const createParents = argStr(args, 'create_parents', '1') !== '0';

  const resolved = resolveRealOrParent(rawPath);
  if (!isWithinAllowedRoots(resolved, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
  try {
    fs.lstatSync(resolved);
    return errOut('already_exists', 'path already exists');
  } catch (e) {
    if (e && e.code !== 'ENOENT') return mapFsErr(e);
  }
  if (!createParents && !fs.existsSync(path.dirname(resolved))) return errOut('path_not_found', 'parent directory does not exist');
  try {
    fs.mkdirSync(resolved, { recursive: createParents });
    return { ok: '1', resolved_path: fs.realpathSync(resolved) };
  } catch (e) {
    return mapFsErr(e);
  }
}

function handleRename(args, allowedRoots) {
  const rawSrc = argStr(args, 'path', '');
  const rawDst = argStr(args, 'new_path', '');
  if (!rawSrc || !rawDst) return errOut('invalid_argument', 'path and new_path are required');
  const overwrite = argStr(args, 'overwrite', '0') === '1';

  const srcAbs = path.resolve(rawSrc);
  const dstAbs = path.resolve(rawDst);
  if (isRootPath(srcAbs) || isRootPath(dstAbs)) return errOut('permission_denied', 'refusing to rename root directory');
  const srcParentReal = resolveRealOrParent(path.dirname(srcAbs));
  const srcTarget = path.join(srcParentReal, path.basename(srcAbs));
  const dstParentReal = resolveRealOrParent(path.dirname(dstAbs));
  const dstTarget = path.join(dstParentReal, path.basename(dstAbs));

  if (isRootPath(srcTarget) || isRootPath(dstTarget)) return errOut('permission_denied', 'refusing to rename root directory');
  if (![srcParentReal, srcTarget, dstParentReal, dstTarget].every((p) => isWithinAllowedRoots(p, allowedRoots))) {
    return errOut('permission_denied', 'path outside allowed_roots');
  }

  let srcStat;
  try { srcStat = fs.lstatSync(srcTarget); } catch (e) { return mapFsErr(e); }
  if (srcTarget === dstTarget) return { ok: '1', resolved_path: dstTarget };
  try {
    if (!fs.statSync(dstParentReal).isDirectory()) return errOut('not_a_directory', 'destination parent is not a directory');
  } catch (e) {
    return mapFsErr(e);
  }
  const srcPrefix = srcTarget.endsWith('/') ? srcTarget : srcTarget + '/';
  if (srcStat.isDirectory() && !srcStat.isSymbolicLink() && dstTarget.startsWith(srcPrefix)) {
    return errOut('invalid_argument', 'cannot move directory into itself');
  }
  let dstExists = false;
  try { fs.lstatSync(dstTarget); dstExists = true; } catch (e) { if (e && e.code !== 'ENOENT') return mapFsErr(e); }
  if (dstExists && !overwrite) return errOut('already_exists', 'destination already exists');
  try {
    fs.renameSync(srcTarget, dstTarget);
    return { ok: '1', resolved_path: dstTarget };
  } catch (e) {
    return mapFsErr(e);
  }
}

function copyTree(src, dst, overwrite, allowedRoots, stats) {
  if (stats.files + stats.dirs >= 50000) return errOut('payload_too_large', 'copy exceeds 50000 entry cap');
  let lst;
  try { lst = fs.lstatSync(src); } catch (e) { return mapFsErr(e); }
  if (lst.isSymbolicLink()) {
    let real;
    try { real = fs.realpathSync(src); lst = fs.statSync(real); } catch (_) { return errOut('permission_denied', 'refusing unresolved symlink'); }
    if (!isWithinAllowedRoots(real, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
    if (lst.isDirectory()) return errOut('permission_denied', 'refusing symlink directory during recursive copy');
    src = real;
  }
  if (lst.isDirectory()) {
    let dstLst = null;
    try { dstLst = fs.lstatSync(dst); } catch (e) { if (e && e.code !== 'ENOENT') return mapFsErr(e); }
    if (dstLst) {
      if (dstLst.isSymbolicLink()) {
        if (!overwrite) return errOut('already_exists', 'destination already exists');
        try { fs.unlinkSync(dst); fs.mkdirSync(dst); } catch (e) { return mapFsErr(e); }
      } else if (!dstLst.isDirectory()) return errOut('not_a_directory', 'destination is a file');
    } else {
      try { fs.mkdirSync(dst); } catch (e) { return mapFsErr(e); }
    }
    stats.dirs += 1;
    let names;
    try { names = fs.readdirSync(src); } catch (e) { return mapFsErr(e); }
    for (const name of names) {
      const err = copyTree(path.join(src, name), path.join(dst, name), overwrite, allowedRoots, stats);
      if (err) return err;
    }
    return null;
  }
  if (!lst.isFile()) return errOut('not_a_file', 'unsupported source entry type');
  if (!checkAccess(src, fs.constants.R_OK)) return errOut('permission_denied', 'source file not readable');
  let dstLst = null;
  try { dstLst = fs.lstatSync(dst); } catch (e) { if (e && e.code !== 'ENOENT') return mapFsErr(e); }
  if (dstLst) {
    if (!overwrite) return errOut('already_exists', 'destination already exists');
    if (dstLst.isSymbolicLink()) { try { fs.unlinkSync(dst); } catch (e) { return mapFsErr(e); } }
    else if (dstLst.isDirectory()) return errOut('not_a_file', 'destination is a directory');
  }
  try {
    fs.copyFileSync(src, dst);
    stats.files += 1;
    stats.bytes += fs.statSync(dst).size;
  } catch (e) { return mapFsErr(e); }
  return null;
}

function handleCopy(args, allowedRoots) {
  const rawSrc = argStr(args, 'path', '');
  const rawDst = argStr(args, 'new_path', argStr(args, 'dest_path', ''));
  if (!rawSrc || !rawDst) return errOut('invalid_argument', 'path and new_path are required');
  const overwrite = argStr(args, 'overwrite', '0') === '1';
  const recursive = argStr(args, 'recursive', '1') !== '0';
  const createParents = argStr(args, 'create_parents', '0') === '1';
  const srcAbs = path.resolve(rawSrc), dstAbs = path.resolve(rawDst);
  if (isRootPath(srcAbs) || isRootPath(dstAbs)) return errOut('permission_denied', 'refusing to copy root directory');
  const srcParentReal = resolveRealOrParent(path.dirname(srcAbs));
  const srcTarget = path.join(srcParentReal, path.basename(srcAbs));
  let dstParentReal = resolveRealOrParent(path.dirname(dstAbs));
  let dstTarget = path.join(dstParentReal, path.basename(dstAbs));
  if (isRootPath(srcTarget) || isRootPath(dstTarget)) return errOut('permission_denied', 'refusing to copy root directory');
  if (![srcParentReal, srcTarget, dstParentReal, dstTarget].every((p) => isWithinAllowedRoots(p, allowedRoots))) {
    return errOut('permission_denied', 'path outside allowed_roots');
  }
  let srcStat;
  try { srcStat = fs.lstatSync(srcTarget); } catch (e) { return mapFsErr(e); }
  let srcReal = srcTarget, effStat = srcStat;
  if (srcStat.isSymbolicLink()) {
    try { srcReal = fs.realpathSync(srcTarget); effStat = fs.statSync(srcReal); } catch (_) { return errOut('permission_denied', 'refusing unresolved symlink'); }
    if (!isWithinAllowedRoots(srcReal, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
  }
  if (srcTarget === dstTarget || srcReal === dstTarget) return errOut('invalid_argument', 'source and destination are the same');
  if (effStat.isDirectory()) {
    if (!recursive) return errOut('not_a_file', 'source is a directory; set recursive=1');
    const p1 = srcTarget.endsWith('/') ? srcTarget : srcTarget + '/';
    const p2 = srcReal.endsWith('/') ? srcReal : srcReal + '/';
    if (dstTarget.startsWith(p1) || dstTarget.startsWith(p2)) return errOut('invalid_argument', 'cannot copy directory into itself');
  }
  if (!fs.existsSync(dstParentReal)) {
    if (!createParents) return errOut('path_not_found', 'destination parent directory does not exist');
    try {
      fs.mkdirSync(dstParentReal, { recursive: true });
      dstParentReal = resolveRealOrParent(dstParentReal);
      if (!isWithinAllowedRoots(dstParentReal, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
      dstTarget = path.join(dstParentReal, path.basename(dstAbs));
    } catch (e) { return mapFsErr(e); }
  } else {
    try { if (!fs.statSync(dstParentReal).isDirectory()) return errOut('not_a_directory', 'destination parent is not a directory'); }
    catch (e) { return mapFsErr(e); }
  }
  try { fs.lstatSync(dstTarget); if (!overwrite) return errOut('already_exists', 'destination already exists'); }
  catch (e) { if (e && e.code !== 'ENOENT') return mapFsErr(e); }
  const stats = { files: 0, dirs: 0, bytes: 0 };
  const err = copyTree(srcReal, dstTarget, overwrite, allowedRoots, stats);
  if (err) return err;
  return { ok: '1', resolved_path: resolveRealOrParent(dstTarget), copied_files: String(stats.files), copied_dirs: String(stats.dirs), bytes_copied: String(stats.bytes) };
}

function handleSetattr(args, allowedRoots) {
  const rawPath = argStr(args, 'path', '');
  if (!rawPath) return errOut('invalid_argument', 'path is required');

  const modeArg = parseStrictAttrInt(args, 'mode', 0o7777);
  if (modeArg.error) return errOut('invalid_argument', modeArg.error);
  const mtimeArg = parseStrictAttrInt(args, 'mtime', MAX_ATTR_TIME_SECONDS);
  if (mtimeArg.error) return errOut('invalid_argument', mtimeArg.error);
  const atimeArg = parseStrictAttrInt(args, 'atime', MAX_ATTR_TIME_SECONDS);
  if (atimeArg.error) return errOut('invalid_argument', atimeArg.error);
  if (!modeArg.present && !mtimeArg.present && !atimeArg.present) {
    return errOut('invalid_argument', 'at least one of mode, mtime, atime is required');
  }

  if (isDanglingSymlink(rawPath)) return errOut('permission_denied', 'refusing unresolved symlink');
  const resolved = resolveRealOrParent(rawPath);
  if (!isWithinAllowedRoots(resolved, allowedRoots)) return errOut('permission_denied', 'path outside allowed_roots');
  if (isRootPath(resolved)) return errOut('invalid_argument', 'cannot modify attributes of filesystem root');
  let st;
  try { st = fs.statSync(resolved); } catch (e) { return mapFsErr(e); }
  try {
    if (modeArg.present) fs.chmodSync(resolved, modeArg.value);
    if (mtimeArg.present || atimeArg.present) {
      const atimeSeconds = atimeArg.present ? atimeArg.value : st.atimeMs / 1000;
      const mtimeSeconds = mtimeArg.present ? mtimeArg.value : st.mtimeMs / 1000;
      fs.utimesSync(resolved, atimeSeconds, mtimeSeconds);
    }
    const outStat = fs.statSync(resolved);
    return {
      ok: '1', resolved_path: resolved,
      mode: String(outStat.mode & 0o7777),
      mtime: String(Math.floor(outStat.mtimeMs / 1000)),
      atime: String(Math.floor(outStat.atimeMs / 1000)),
    };
  } catch (e) {
    return mapFsErr(e);
  }
}

async function stream(target, args, sink) {
  const roots = argStr(args, 'allowed_roots', '');
  if (target === 'fs.upload') {
    const targetPath = argStr(args, 'path', '');
    if (!targetPath || isDanglingSymlink(targetPath)) throw new Error('invalid upload path');
    const resolved = resolveRealOrParent(targetPath);
    if (!isWithinAllowedRoots(resolved, roots)) throw new Error('path outside allowed_roots');
    const parent = path.dirname(resolved);
    if (!fs.existsSync(parent)) {
      if (argStr(args, 'create_parents', '0') !== '1') throw new Error('parent directory does not exist');
      fs.mkdirSync(parent, { recursive: true });
    }
    const overwrite = argStr(args, 'overwrite', '1') !== '0';
    let mode = defaultFileMode();
    try {
      const stat = fs.lstatSync(resolved);
      if (!stat.isFile() || !overwrite) throw new Error('invalid upload target');
      mode = stat.mode & 0o777;
    } catch (e) {
      if (e.code !== 'ENOENT') throw e;
    }
    const temporary = path.join(parent, '.fs-stream-' + crypto.randomBytes(16).toString('hex') + '.part');
    const fd = fs.openSync(temporary, fs.constants.O_WRONLY | fs.constants.O_CREAT | fs.constants.O_EXCL | NOFOLLOW, 0o600);
    const hash = crypto.createHash('sha256');
    let offset = 0, committed = false;
    try {
      for (;;) {
        const chunk = await sink.read(256 * 1024);
        if (!chunk.length) break;
        writeBufferAll(fd, chunk);
        hash.update(chunk);
        offset += chunk.length;
      }
      fs.closeSync(fd);
      const actual = hash.digest('hex');
      const expected = argStr(args, 'sha256', argStr(args, 'expected_sha256', '')).toLowerCase();
      if (expected && expected !== actual) throw new Error('checksum_mismatch');
      if (!overwrite && fs.existsSync(resolved)) throw new Error('file already exists');
      fs.renameSync(temporary, resolved);
      committed = true;
      fs.chmodSync(resolved, mode);
      await sink.end();
      return { eof: true, offset, received_bytes: String(offset), finished: '1', sha256: actual };
    } finally {
      if (!committed) {
        try { fs.closeSync(fd); } catch (_) {}
        safeUnlink(temporary);
      }
    }
  }

  if (target === 'log.tail') {
    let offset = Math.max(0, argInt(args, 'offset', 0));
    const deadline = Date.now() + Math.max(0, Math.min(25000, argInt(args, 'idle_ms', 1000)));
    const streamArgs = Object.assign({}, args, { action: 'read', mode: 'bytes', limit: 64 * 1024 });
    for (;;) {
      streamArgs.offset = offset;
      const result = handleRead(streamArgs, roots);
      if (result.ok !== '1') throw new Error(result.error_message || result.error_code || 'log stream failed');
      const chunk = result.content || Buffer.alloc(0);
      if (chunk.length) await sink.write(Buffer.from(chunk));
      offset = Number(result.next_offset);
      if (Date.now() >= deadline || offset > Number(result.file_size)) break;
      await new Promise((resolve) => setTimeout(resolve, 100));
    }
    await sink.end();
    return { eof: true, offset };
  }

  const streamArgs = Object.assign({}, args, {
    action: target === 'fs.download' ? 'download' : 'read',
    offset: Math.max(0, argInt(args, 'offset', 0)),
    chunk_size: 256 * 1024, limit: 256 * 1024,
  });
  for (;;) {
    const result = target === 'fs.download' ? handleDownload(streamArgs, roots) : handleRead(streamArgs, roots);
    if (result.ok !== '1') throw new Error(result.error_message || result.error_code || 'file stream failed');
    const chunk = result.chunk || result.content || Buffer.alloc(0);
    if (chunk.length > 0) await sink.write(Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk));
    if (result.eof === '1' || chunk.length === 0) break;
    streamArgs.offset = result.next_offset;
  }
  await sink.end();
  return { eof: true, offset: Number(streamArgs.offset) };
}

module.exports = {
  exec(args) {
    const action = argStr(args, 'action', '');
    const allowedRoots = argStr(args, 'allowed_roots', '');
    if (action === 'list') return handleList(args, allowedRoots);
    if (action === 'read') return handleRead(args, allowedRoots);
    if (action === 'write') return handleWrite(args, allowedRoots);
    if (action === 'upload') return handleUpload(args, allowedRoots);
    if (action === 'download') return handleDownload(args, allowedRoots);
    if (action === 'hash') return handleHash(args, allowedRoots);
    if (action === 'delete') return handleDelete(args, allowedRoots);
    if (action === 'mkdir') return handleMkdir(args, allowedRoots);
    if (action === 'rename') return handleRename(args, allowedRoots);
    if (action === 'copy') return handleCopy(args, allowedRoots);
    if (action === 'setattr') return handleSetattr(args, allowedRoots);
    return errOut('invalid_argument', 'unknown action: ' + action);
  },
  stream,
  close() {},
};
