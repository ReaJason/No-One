import { spawn } from 'node:child_process';
import path from 'node:path';

import { REPO_ROOT } from './server';

export default async function acquireLabLock(): Promise<() => Promise<void>> {
  const script = path.join(REPO_ROOT, 'tests', 'scripts', 'with_lab_lock.py');
  const child = spawn('python3', ['-I', script, '--hold'], { stdio: ['pipe', 'pipe', 'inherit'] });
  await new Promise<void>((resolve, reject) => {
    let output = '';
    const timeout = setTimeout(
      () => {
        cleanup();
        child.kill();
        reject(new Error('Timed out waiting for the shared lab test lock'));
      },
      30 * 60 * 1000
    );
    const cleanup = () => {
      clearTimeout(timeout);
      child.stdout?.off('data', onData);
      child.off('error', onError);
      child.off('exit', onExit);
    };
    const onData = (chunk: Buffer) => {
      output += chunk.toString('utf8');
      if (output.includes('locked\n')) {
        cleanup();
        resolve();
      }
    };
    const onError = (error: Error) => {
      cleanup();
      reject(error);
    };
    const onExit = (code: number | null) => {
      cleanup();
      reject(new Error(`Shared lab lock exited before acquisition: ${code}`));
    };
    child.stdout?.on('data', onData);
    child.once('error', onError);
    child.once('exit', onExit);
  });
  return async () => {
    if (child.exitCode !== null) return;
    const exited = new Promise<void>((resolve) => child.once('exit', () => resolve()));
    child.stdin?.end();
    await exited;
  };
}
