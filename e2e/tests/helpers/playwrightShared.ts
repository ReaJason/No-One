import { devices, type PlaywrightTestConfig } from '@playwright/test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

export function resolveChromiumExecutable(): string | undefined {
  if (process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH) {
    return process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH;
  }
  const cacheDir =
    process.platform === 'darwin'
      ? path.join(os.homedir(), 'Library', 'Caches', 'ms-playwright')
      : path.join(os.homedir(), '.cache', 'ms-playwright');
  if (fs.existsSync(cacheDir)) {
    const entries = fs
      .readdirSync(cacheDir)
      .filter((d) => d.startsWith('chromium_headless_shell-'))
      .sort((a, b) => (a < b ? 1 : a > b ? -1 : 0));
    const archDir =
      process.platform === 'darwin'
        ? process.arch === 'arm64'
          ? 'chrome-headless-shell-mac-arm64'
          : 'chrome-headless-shell-mac-x64'
        : 'chrome-linux';
    for (const dir of entries) {
      const candidate = path.join(cacheDir, dir, archDir, 'chrome-headless-shell');
      if (fs.existsSync(candidate)) return candidate;
    }
  }
  if (process.platform === 'darwin') {
    const macChrome = '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';
    if (fs.existsSync(macChrome)) return macChrome;
  }
  return undefined;
}

export function createSharedPlaywrightConfig(): PlaywrightTestConfig {
  const chromiumExecutablePath = resolveChromiumExecutable();

  return {
    testDir: './tests',
    timeout: 120_000,
    expect: {
      timeout: 15_000,
    },
    reporter: [['list']],
    use: {
      headless: true,
      locale: 'en-US',
      viewport: { width: 1440, height: 900 },
    },
    projects: [
      {
        name: 'chromium',
        use: {
          ...devices['Desktop Chrome'],
          viewport: { width: 1440, height: 900 },
          launchOptions: chromiumExecutablePath
            ? { executablePath: chromiumExecutablePath }
            : undefined,
        },
      },
      {
        name: 'webkit',
        use: {
          ...devices['Desktop Safari'],
          viewport: { width: 1440, height: 900 },
        },
      },
    ],
  };
}
