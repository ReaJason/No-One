import {
  getPathBaseName,
  getRootPath,
  isSameRemotePath,
  isWindowsPath,
  normalizeRemotePath,
  remotePathKey,
} from './pathUtils.ts';

export interface QuickPathBookmark {
  id: string;
  label: string;
  path: string;
}

export interface QuickPathFilesystemSource {
  path_separator?: string;
  working_dir?: string;
  app_root?: string;
  temp_dir?: string;
  known_log_dirs?: string[];
  file_roots?: string[];
  mounts?: Array<{ path: string }>;
}

export function extractFileRoots(
  filesystem?: QuickPathFilesystemSource | null,
  fallbackWorkDir?: string | null
): string[] {
  const candidates: string[] = [];
  for (const r of filesystem?.file_roots || []) {
    if (r?.trim()) candidates.push(r.trim());
  }
  for (const m of filesystem?.mounts || []) {
    if (m?.path?.trim()) candidates.push(m.path.trim());
  }

  const pathHints = [
    filesystem?.working_dir,
    filesystem?.app_root,
    filesystem?.temp_dir,
    fallbackWorkDir,
  ].filter((p): p is string => Boolean(p?.trim()));

  const isWin =
    filesystem?.path_separator === '\\' ||
    candidates.some((p) => isWindowsPath(p)) ||
    pathHints.some((p) => isWindowsPath(p));

  const seen = new Set<string>();
  const out: string[] = [];
  const addRoot = (raw: string, allowSubpathDrive: boolean) => {
    const trimmed = raw.trim();
    if (!trimmed) return;
    if (isWindowsPath(trimmed)) {
      if (!isWin) return;
      const root = getRootPath(trimmed);
      const key = remotePathKey(root);
      if (!seen.has(key)) {
        seen.add(key);
        out.push(root);
      }
      return;
    }
    if (isWin || allowSubpathDrive) return;
    if (normalizeRemotePath(trimmed) === '/' && !seen.has('/')) {
      seen.add('/');
      out.push('/');
    }
  };

  for (const raw of candidates) {
    addRoot(raw, false);
  }
  if (isWin) {
    for (const hint of pathHints) {
      addRoot(hint, true);
    }
  } else if (out.length === 0 && (candidates.length > 0 || pathHints.length > 0)) {
    out.push('/');
  }

  return out.sort((a, b) => a.localeCompare(b, undefined, { sensitivity: 'base' }));
}

export interface QuickPathLabels {
  workingDirLabel: string;
  appRootLabel: string;
  tempDirLabel: string;
  logDirLabel: (name: string) => string;
}

export function resolveDefaultWorkingDir(
  filesystem?: QuickPathFilesystemSource | null,
  capabilitiesWorkDir?: string | null
): string {
  return filesystem?.working_dir?.trim() || capabilitiesWorkDir?.trim() || '';
}

export function buildQuickPathBookmarks(
  filesystem: QuickPathFilesystemSource | null | undefined,
  fallbackWorkDir: string | null | undefined,
  labels: QuickPathLabels
): QuickPathBookmark[] {
  const seen = new Set<string>();
  const out: QuickPathBookmark[] = [];
  const add = (id: string, label: string, rawPath?: string | null) => {
    const clean = rawPath?.trim();
    if (!clean) return;
    const key = remotePathKey(clean);
    if (seen.has(key)) return;
    seen.add(key);
    out.push({ id, label, path: clean });
  };

  add('working_dir', labels.workingDirLabel, resolveDefaultWorkingDir(filesystem, fallbackWorkDir));
  add('app_root', labels.appRootLabel, filesystem?.app_root);
  add('temp_dir', labels.tempDirLabel, filesystem?.temp_dir);
  for (const [idx, dir] of (filesystem?.known_log_dirs || []).entries()) {
    const clean = dir?.trim();
    if (!clean) continue;
    add(`log_${idx}`, labels.logDirLabel(getPathBaseName(clean)), clean);
  }
  return out;
}

export function isQuickPathActive(
  currentPath?: string | null,
  bookmarkPath?: string | null,
  resolvedPathAliases?: Record<string, string>
): boolean {
  const current = currentPath?.trim();
  const target = bookmarkPath?.trim();
  if (!current || !target) return false;
  if (isSameRemotePath(current, target)) return true;
  const aliased = resolvedPathAliases?.[remotePathKey(target)];
  return Boolean(aliased && isSameRemotePath(current, aliased));
}
