import { defineConfig } from '@playwright/test';
import os from 'node:os';

import { createSharedPlaywrightConfig } from './tests/helpers/playwrightShared';

function resolveHeadlessWorkers(): number {
  const envWorkers = process.env.PW_WORKERS;
  if (envWorkers) {
    const parsed = Number.parseInt(envWorkers, 10);
    if (Number.isFinite(parsed) && parsed > 0) {
      return parsed;
    }
  }
  return Math.max(2, Math.min(4, os.cpus().length));
}

export default defineConfig({
  ...createSharedPlaywrightConfig(),
  globalSetup: './tests/helpers/ensureDesktopBin.ts',
  testIgnore: ['**/mvp.spec.ts', '**/javagen.spec.ts'],
  fullyParallel: true,
  workers: resolveHeadlessWorkers(),
});
