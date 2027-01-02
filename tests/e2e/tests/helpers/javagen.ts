import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { REPO_ROOT } from './server';

export const STAGED_JAVAGEN_DIR = path.join(REPO_ROOT, 'build', 'javagen');
export const REAL_JAVAGEN_DIST_DIR = path.join(
  REPO_ROOT,
  'runtimes',
  'javagen-cli',
  'build',
  'javagen-dist'
);
export const JAVAGEN_DISTRIBUTION_TOOL = path.join(
  REPO_ROOT,
  'packaging',
  'scripts',
  'javagen_distribution.py'
);

export interface PreparedJavaGenDir {
  dir: string;
  cleanup: () => void;
}

export function prepareRealJavaGenDir(
  prefix = 'noone-e2e-javagen-dist-'
): PreparedJavaGenDir | null {
  const hasStagedDir =
    fs.existsSync(path.join(STAGED_JAVAGEN_DIR, 'javagen-cli.jar')) &&
    fs.existsSync(path.join(STAGED_JAVAGEN_DIR, 'manifest.json'));
  const hasRawDist = fs.existsSync(path.join(REAL_JAVAGEN_DIST_DIR, 'javagen-cli.jar'));
  if (!hasStagedDir && !hasRawDist) {
    return null;
  }

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const dir = path.join(tmpDir, 'runtime');
  if (hasStagedDir) {
    fs.cpSync(STAGED_JAVAGEN_DIR, dir, { recursive: true });
  } else {
    execFileSync('python3', ['-I', JAVAGEN_DISTRIBUTION_TOOL, 'prepare', REPO_ROOT, dir], {
      cwd: REPO_ROOT,
      stdio: 'pipe',
    });
  }
  return {
    dir,
    cleanup: () => fs.rmSync(tmpDir, { recursive: true, force: true }),
  };
}

export function requireRealJavaGenDir(prefix = 'noone-e2e-javagen-dist-'): PreparedJavaGenDir {
  const staged = prepareRealJavaGenDir(prefix);
  if (!staged) {
    throw new Error('Run ./packaging/scripts/build-javagen.sh before the JavaGen E2E suite.');
  }
  return staged;
}
