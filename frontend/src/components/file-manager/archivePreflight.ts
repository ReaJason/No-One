export type ArchivePreflightCode =
  | 'output_same_source'
  | 'output_inside_source'
  | 'overlapping_sources'
  | 'duplicate_sources';

export interface ArchivePreflightIssue {
  code: ArchivePreflightCode;
  paths: string[];
  blocking: boolean;
}

function isWindowsDrivePath(rawPath: string): boolean {
  return /^[A-Za-z]:[\\/]/.test(rawPath) || /^[A-Za-z]:$/.test(rawPath);
}

function isWindowsUncPath(rawPath: string): boolean {
  return /^(\\\\|\/\/)[^\\/]+[\\/][^\\/]+/.test(rawPath);
}

function isAbsoluteArchivePath(rawPath: string): boolean {
  return (
    isWindowsDrivePath(rawPath) ||
    isWindowsUncPath(rawPath) ||
    rawPath.startsWith('/') ||
    rawPath.startsWith('\\')
  );
}

function joinWithBaseDir(rawPath: string, baseDir?: string): string {
  const trimmed = rawPath.trim();
  const base = (baseDir ?? '').trim();
  if (!trimmed || !base || isAbsoluteArchivePath(trimmed)) return trimmed;
  const sep = isWindowsDrivePath(base) || isWindowsUncPath(base) ? '\\' : '/';
  const cleanedBase = base.replace(/[\\/]+$/, '');
  return `${cleanedBase}${sep}${trimmed}`;
}

function normalizeArchivePath(rawPath: string, baseDir?: string): string {
  const trimmed = joinWithBaseDir(rawPath, baseDir);
  if (!trimmed) return '';
  if (isWindowsDrivePath(trimmed)) {
    const unified = trimmed.replace(/\//g, '\\').replace(/\\+/g, '\\');
    const drive = unified.slice(0, 2).toUpperCase();
    const parts = unified
      .slice(2)
      .split('\\')
      .filter((part) => part && part !== '.');
    const stack: string[] = [];
    for (const part of parts) {
      if (part === '..') stack.pop();
      else stack.push(part);
    }
    return stack.length > 0 ? `${drive}\\${stack.join('\\')}` : `${drive}\\`;
  }
  if (isWindowsUncPath(trimmed)) {
    const unified = trimmed.replace(/\//g, '\\').replace(/^\\+/, '');
    const segments = unified.split('\\').filter(Boolean);
    const host = segments[0] ?? '';
    const share = segments[1] ?? '';
    const stack: string[] = [];
    for (const part of segments.slice(2)) {
      if (!part || part === '.') continue;
      if (part === '..') stack.pop();
      else stack.push(part);
    }
    return stack.length > 0
      ? `\\\\${host}\\${share}\\${stack.join('\\')}`
      : `\\\\${host}\\${share}`;
  }
  const unified = trimmed.replace(/\\/g, '/');
  const isAbs = unified.startsWith('/');
  const parts = unified.split('/');
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === '.') continue;
    if (part === '..') {
      if (stack.length > 0 && stack[stack.length - 1] !== '..') stack.pop();
      else if (!isAbs) stack.push('..');
    } else {
      stack.push(part);
    }
  }
  if (isAbs) {
    return stack.length > 0 ? `/${stack.join('/')}` : '/';
  }
  return stack.join('/');
}

function archivePathKey(rawPath: string, baseDir?: string): string {
  const normalized = normalizeArchivePath(rawPath, baseDir);
  if (isWindowsDrivePath(normalized) || isWindowsUncPath(normalized)) {
    return normalized.toLowerCase();
  }
  return normalized;
}

function isRemoteAncestor(parent: string, child: string, baseDir?: string): boolean {
  const parentKey = archivePathKey(parent, baseDir);
  const childKey = archivePathKey(child, baseDir);
  if (!parentKey || !childKey || parentKey === childKey) return false;
  if (parentKey === '/') return childKey.startsWith('/');
  if (/^[a-z]:\\$/.test(parentKey)) {
    return childKey.startsWith(parentKey);
  }
  const separator = parentKey.includes('\\') ? '\\' : '/';
  return childKey.startsWith(`${parentKey}${separator}`);
}

/**
 * Best-effort client-side checks run before the archive RPC. Target-side
 * archive.pack still canonicalizes paths and skips symlinks, outputs and temp
 * files, but these checks catch the common self-inclusion/overlap mistakes
 * without a round trip.
 */
export function analyzeArchivePlan(
  paths: string[],
  output: string,
  baseDir?: string
): ArchivePreflightIssue[] {
  const issues: ArchivePreflightIssue[] = [];
  const cleanPaths = paths.map((item) => item.trim()).filter(Boolean);
  const trimmedOutput = output.trim();
  const outputKey = trimmedOutput ? archivePathKey(trimmedOutput, baseDir) : '';
  const seen = new Map<string, string>();
  for (const path of cleanPaths) {
    const key = archivePathKey(path, baseDir);
    if (!key) continue;
    if (seen.has(key)) {
      issues.push({
        code: 'duplicate_sources',
        paths: [seen.get(key) ?? path, path],
        blocking: false,
      });
    } else {
      seen.set(key, path);
    }
  }
  const uniquePaths = [...seen.values()];
  if (outputKey) {
    for (const path of uniquePaths) {
      const sourceKey = archivePathKey(path, baseDir);
      if (sourceKey === outputKey) {
        issues.push({ code: 'output_same_source', paths: [path, trimmedOutput], blocking: true });
      } else if (isRemoteAncestor(path, trimmedOutput, baseDir)) {
        issues.push({
          code: 'output_inside_source',
          paths: [path, trimmedOutput],
          blocking: false,
        });
      }
    }
  }
  for (let i = 0; i < uniquePaths.length; i += 1) {
    for (let j = i + 1; j < uniquePaths.length; j += 1) {
      if (
        isRemoteAncestor(uniquePaths[i], uniquePaths[j], baseDir) ||
        isRemoteAncestor(uniquePaths[j], uniquePaths[i], baseDir)
      ) {
        issues.push({
          code: 'overlapping_sources',
          paths: [uniquePaths[i], uniquePaths[j]],
          blocking: false,
        });
      }
    }
  }
  return issues;
}

export function hasBlockingArchiveIssue(issues: ArchivePreflightIssue[]): boolean {
  return issues.some((issue) => issue.blocking);
}

export const ARCHIVE_PREFLIGHT_MESSAGE_KEYS: Record<ArchivePreflightCode, string> = {
  output_same_source: 'archive.preflight.output_same_source',
  output_inside_source: 'archive.preflight.output_inside_source',
  overlapping_sources: 'archive.preflight.overlapping_sources',
  duplicate_sources: 'archive.preflight.duplicate_sources',
};
