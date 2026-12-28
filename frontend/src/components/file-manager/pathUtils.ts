export function fmtSize(sz: number, isDir: boolean): string {
  if (isDir) return '-';
  if (sz < 1024) return `${sz} B`;
  if (sz < 1024 * 1024) return `${(sz / 1024).toFixed(1)} KiB`;
  if (sz < 1024 * 1024 * 1024) return `${(sz / (1024 * 1024)).toFixed(2)} MiB`;
  return `${(sz / (1024 * 1024 * 1024)).toFixed(2)} GiB`;
}

export function isWindowsPath(rawPath?: string): boolean {
  if (!rawPath) return false;
  return /^[A-Za-z]:[\\/]/.test(rawPath) || /^[A-Za-z]:$/.test(rawPath);
}

function collapseDotSegments(segments: string[]): string[] {
  const stack: string[] = [];
  for (const segment of segments) {
    if (!segment || segment === '.') continue;
    if (segment === '..') {
      stack.pop();
      continue;
    }
    stack.push(segment);
  }
  return stack;
}

export function normalizeRemotePath(rawPath: string): string {
  const trimmed = rawPath.trim();
  if (!trimmed) return '/';
  if (isWindowsPath(trimmed)) {
    const unified = trimmed.replace(/\//g, '\\').replace(/\\+/g, '\\');
    const driveMatch = unified.match(/^([A-Za-z]:)(.*)$/);
    if (!driveMatch) return unified;
    const drive = driveMatch[1].toUpperCase();
    const parts = collapseDotSegments((driveMatch[2] || '').split('\\'));
    return parts.length > 0 ? `${drive}\\${parts.join('\\')}` : `${drive}\\`;
  }
  const unified = trimmed.replace(/\\/g, '/').replace(/\/+/g, '/');
  if (unified === '/') return '/';
  const parts = collapseDotSegments(unified.split('/'));
  return parts.length > 0 ? `/${parts.join('/')}` : '/';
}

export function remotePathKey(rawPath: string): string {
  const norm = normalizeRemotePath(rawPath);
  return isWindowsPath(norm) ? norm.toLowerCase() : norm;
}

export function isSameRemotePath(a?: string | null, b?: string | null): boolean {
  const left = a?.trim();
  const right = b?.trim();
  if (!left || !right) return false;
  return remotePathKey(left) === remotePathKey(right);
}

export function getRootPath(rawPath: string): string {
  const norm = normalizeRemotePath(rawPath);
  if (isWindowsPath(norm)) {
    const match = norm.match(/^([A-Za-z]:)/);
    return match ? `${match[1].toUpperCase()}\\` : 'C:\\';
  }
  return '/';
}

export function getPathBaseName(rawPath: string): string {
  const norm = normalizeRemotePath(rawPath);
  const root = getRootPath(norm);
  if (norm === root) return root;
  const sep = isWindowsPath(norm) ? '\\' : '/';
  const parts = norm.split(sep).filter(Boolean);
  return parts[parts.length - 1] || norm;
}

export function getPathAncestors(rawPath: string): string[] {
  const norm = normalizeRemotePath(rawPath);
  const root = getRootPath(norm);
  if (norm === root) return [root];

  if (isWindowsPath(norm)) {
    const rest = norm.slice(root.length);
    const segments = rest.split('\\').filter(Boolean);
    let cur = root;
    return [
      root,
      ...segments.map((seg) => {
        cur = cur.endsWith('\\') ? `${cur}${seg}` : `${cur}\\${seg}`;
        return cur;
      }),
    ];
  }

  const segments = norm.split('/').filter(Boolean);
  let cur = '';
  return [
    '/',
    ...segments.map((seg) => {
      cur = `${cur}/${seg}`;
      return cur;
    }),
  ];
}

export function splitBreadcrumbs(resolvedPath?: string): Array<{ label: string; path: string }> {
  if (!resolvedPath) return [];
  const ancestors = getPathAncestors(resolvedPath);
  return ancestors.map((p, idx) => ({
    label: idx === 0 ? p : getPathBaseName(p),
    path: p,
  }));
}

export function getRemoteBaseName(rawPath: string): string {
  const clean = (rawPath || '').trim().replace(/\\/g, '/').replace(/\/+$/, '');
  if (!clean || /^[A-Za-z]:$/.test(clean)) return 'download.bin';
  const parts = clean.split('/').filter(Boolean);
  const base = parts[parts.length - 1] || '';
  if (!base || base === '.' || base === '..') return 'download.bin';
  return base;
}

export function getParentRemotePath(rawPath: string): string {
  const norm = normalizeRemotePath(rawPath);
  const root = getRootPath(norm);
  if (norm === root) return root;
  const sep = isWindowsPath(norm) ? '\\' : '/';
  const idx = norm.lastIndexOf(sep);
  if (idx <= 0) return root;
  const parent = norm.slice(0, idx);
  if (isWindowsPath(norm) && /^[A-Za-z]:$/.test(parent)) {
    return `${parent}\\`;
  }
  return parent || root;
}

export function appendDirSeparator(dirPath: string): string {
  const trimmed = dirPath.trim();
  if (!trimmed) return '';
  const win = isWindowsPath(trimmed);
  const sep = win ? '\\' : '/';
  const clean = trimmed.replace(/[\\/]+$/, '');
  if (!clean) return sep;
  if (win && /^[A-Za-z]:$/.test(clean)) return `${clean}\\`;
  return `${clean}${sep}`;
}

export function isAbsoluteRemotePath(rawPath: string): boolean {
  const trimmed = rawPath.trim();
  return trimmed.startsWith('/') || isWindowsPath(trimmed);
}

export function hasParentTraversalSegment(rawPath: string): boolean {
  const trimmed = rawPath.trim();
  if (!trimmed) return false;
  return trimmed.split(/[\\/]+/).some((seg) => seg === '..');
}

export function joinRemotePath(baseDir: string, inputPath: string): string {
  const trimmed = inputPath.trim();
  if (trimmed.startsWith('/') || isWindowsPath(trimmed)) {
    return trimmed;
  }
  const win = isWindowsPath(baseDir);
  const sep = win ? '\\' : '/';
  const cleanBase = (baseDir || '').replace(/[\\/]+$/, '');
  if (!cleanBase) return win ? `C:\\${trimmed}` : `/${trimmed}`;
  return `${cleanBase}${sep}${trimmed}`;
}

export function normalizeRemotePathPreview(baseDir: string, inputPath: string): string {
  const trimmed = inputPath.trim();
  if (!trimmed) return baseDir ? normalizeRemotePath(baseDir) : '';
  return normalizeRemotePath(joinRemotePath(baseDir, trimmed));
}

export function isPathOutsideDirectory(baseDir: string, targetPath: string): boolean {
  const cleanBase = baseDir.trim();
  const cleanTarget = targetPath.trim();
  if (!cleanBase || !cleanTarget) return false;
  const baseKey = remotePathKey(cleanBase);
  const targetKey = remotePathKey(cleanTarget);
  if (baseKey === targetKey) return false;
  const sep = isWindowsPath(cleanBase) ? '\\' : '/';
  const prefix = baseKey.endsWith(sep) ? baseKey : `${baseKey}${sep}`;
  return !targetKey.startsWith(prefix);
}

export function orderEntriesDirectoriesFirst<T extends { type: string }>(
  entries: readonly T[]
): T[] {
  const dirs: T[] = [];
  const rest: T[] = [];
  for (const entry of entries) {
    if (entry.type === 'dir') {
      dirs.push(entry);
    } else {
      rest.push(entry);
    }
  }
  return [...dirs, ...rest];
}
