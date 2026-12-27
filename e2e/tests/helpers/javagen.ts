import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { REPO_ROOT } from './server';

export const REAL_JAVAGEN_DIST_DIR = path.join(REPO_ROOT, 'javagen-cli', 'build', 'javagen-dist');
export const JAVAGEN_DISTRIBUTION_TOOL = path.join(REPO_ROOT, 'scripts', 'javagen_distribution.py');

export interface PreparedJavaGenDir {
  dir: string;
  cleanup: () => void;
}

export function prepareRealJavaGenDir(
  prefix = 'noone-e2e-javagen-dist-'
): PreparedJavaGenDir | null {
  if (!fs.existsSync(path.join(REAL_JAVAGEN_DIST_DIR, 'javagen-cli.jar'))) {
    return null;
  }
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const dir = path.join(tmpDir, 'runtime');
  execFileSync('python3', ['-I', JAVAGEN_DISTRIBUTION_TOOL, 'prepare', REPO_ROOT, dir], {
    cwd: REPO_ROOT,
    stdio: 'pipe',
  });
  return {
    dir,
    cleanup: () => fs.rmSync(tmpDir, { recursive: true, force: true }),
  };
}

export function requireRealJavaGenDir(prefix = 'noone-e2e-javagen-dist-'): PreparedJavaGenDir {
  const staged = prepareRealJavaGenDir(prefix);
  if (!staged) {
    throw new Error('Run ./scripts/build-javagen.sh before the JavaGen E2E suite.');
  }
  return staged;
}
