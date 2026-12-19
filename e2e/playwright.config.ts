import { defineConfig } from '@playwright/test';

import { createSharedPlaywrightConfig } from './tests/helpers/playwrightShared';

process.env.NOONE_LAB_LOCK_HELD = '1';

export default defineConfig({
  ...createSharedPlaywrightConfig(),
  globalSetup: './tests/helpers/labLock.ts',
  fullyParallel: false,
  workers: 1,
});
