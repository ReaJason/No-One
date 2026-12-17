import { getPathBaseName, isSameRemotePath, remotePathKey } from './pathUtils.ts';

export interface QuickPathBookmark {
  id: string;
  label: string;
  path: string;
}

export interface QuickPathFilesystemSource {
  working_dir?: string;
  app_root?: string;
  temp_dir?: string;
  known_log_dirs?: string[];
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
