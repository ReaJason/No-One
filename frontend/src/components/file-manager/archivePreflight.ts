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

function isWindowsArchivePath(rawPath: string): boolean {
  return /^[A-Za-z]:[\\/]/.test(rawPath) || /^[A-Za-z]:$/.test(rawPath);
}

function normalizeArchivePath(rawPath: string): string {
  const trimmed = rawPath.trim();
  if (!trimmed) return '/';
  if (isWindowsArchivePath(trimmed)) {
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
  const parts = trimmed.replace(/\\/g, '/').split('/');
  const stack: string[] = [];
  for (const part of parts) {
    if (!part || part === '.') continue;
    if (part === '..') stack.pop();
    else stack.push(part);
  }
  return stack.length > 0 ? `/${stack.join('/')}` : '/';
}

function archivePathKey(rawPath: string): string {
  const normalized = normalizeArchivePath(rawPath);
  return isWindowsArchivePath(normalized) ? normalized.toLowerCase() : normalized;
}

function isRemoteAncestor(parent: string, child: string): boolean {
  if (!parent || !child || parent === child) return false;
  const normalized = normalizeArchivePath(parent);
  if (normalized === '/') return normalizeArchivePath(child).startsWith('/');
  if (/^[A-Za-z]:\\$/.test(normalized)) {
    return child.toLowerCase().startsWith(normalized.toLowerCase());
  }
  const parentKey = archivePathKey(parent);
  const childKey = archivePathKey(child);
  const separator = parentKey.includes('\\') ? '\\' : '/';
  return childKey.startsWith(`${parentKey}${separator}`);
}

/**
 * Best-effort client-side checks run before the archive RPC. Target-side
 * archive.pack still canonicalizes paths and skips symlinks, outputs and temp
 * files, but these checks catch the common self-inclusion/overlap mistakes
 * without a round trip.
 */
export function analyzeArchivePlan(paths: string[], output: string): ArchivePreflightIssue[] {
  const issues: ArchivePreflightIssue[] = [];
  const cleanPaths = paths.map((item) => item.trim()).filter(Boolean);
  const trimmedOutput = output.trim();
  const outputKey = trimmedOutput ? archivePathKey(trimmedOutput) : '';
  const seen = new Map<string, string>();
  for (const path of cleanPaths) {
    const key = archivePathKey(path);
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
      const sourceKey = archivePathKey(path);
      if (sourceKey === outputKey) {
        issues.push({ code: 'output_same_source', paths: [path, trimmedOutput], blocking: true });
      } else if (isRemoteAncestor(path, trimmedOutput)) {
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
        isRemoteAncestor(uniquePaths[i], uniquePaths[j]) ||
        isRemoteAncestor(uniquePaths[j], uniquePaths[i])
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
