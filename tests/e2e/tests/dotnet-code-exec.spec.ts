import { expect, test, type Page } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';

import {
  buildDotNetLibrary,
  CONNECTOR_NET8_DLL,
  MIDDLEWARE_CS,
  resolveDotNetBin,
  resolveRoslynPackPath,
  startDotNet8Target,
  type DotNet8TargetHandle,
} from './helpers/dotnetTarget';
import {
  createSessionClient,
  startHeadlessServer,
  stopChildProcess,
  type HeadlessServerHandle,
} from './helpers/server';
import { buildStoredZip } from './helpers/zipBuilder';

const DOTNET_TIMEOUT = 30_000;
const DIALOG_TIMEOUT = 30_000;

async function confirmAndProceed(page: Page, timeout = DIALOG_TIMEOUT): Promise<void> {
  const dialog = page.getByTestId('dotnet-exec-confirm-dialog');
  await expect(dialog).toBeVisible({ timeout });
  await page.getByTestId('dotnet-exec-confirm-proceed').click();
  await expect(dialog).toBeHidden({ timeout });
}

function resolvePlatformLibc(): string {
  if (process.platform === 'darwin') return 'libSystem.B.dylib';
  if (process.platform === 'win32') return 'ucrtbase.dll';
  if (fs.existsSync('/lib/ld-musl-x86_64.so.1') || fs.existsSync('/lib/ld-musl-aarch64.so.1')) {
    return process.arch === 'arm64' ? 'libc.musl-aarch64.so.1' : 'libc.musl-x86_64.so.1';
  }
  return 'libc.so.6';
}

test.describe('.NET Code Execution Workbench E2E', () => {
  let server: HeadlessServerHandle;
  let dotnetTarget: DotNet8TargetHandle | null = null;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-dotnet-exec-e2e-');
  });

  test.afterEach(async () => {
    await dotnetTarget?.stop();
    dotnetTarget = null;
    if (server) {
      await server.stop();
    }
  });

  test('exercises shortcut, status refresh, assembly, snippet, interop, bundle, native, history, and offline cached replay', async ({
    page,
  }) => {
    test.setTimeout(240_000);

    const dotnetBin = resolveDotNetBin();
    test.skip(
      !dotnetBin || !fs.existsSync(CONNECTOR_NET8_DLL) || !fs.existsSync(MIDDLEWARE_CS),
      'requires dotnet 8 SDK, NoOneConnector_net8.dll, and NoOneMiddleware.cs'
    );

    const pskHex = '57'.repeat(32);
    dotnetTarget = await startDotNet8Target(dotnetBin, pskHex);

    const demoAsmDllPath = buildDotNetLibrary(
      dotnetBin,
      dotnetTarget.tmpDir,
      'DemoE2EAsm',
      `using System;
namespace DemoE2E {
    public class Greeter {
        public static string Echo(string who) {
            Console.WriteLine("asm-stdout:" + who);
            return "asm-ok:" + who;
        }
        public static int Main(string[] args) {
            Console.WriteLine("main-stdout:" + (args != null && args.Length > 0 ? args[0] : "none"));
            return 0;
        }
    }
}
`
    );

    const bundleDepDllPath = buildDotNetLibrary(
      dotnetBin,
      dotnetTarget.tmpDir,
      'BundleDep',
      `using System;
namespace BundleDemo {
    public class Greeter {
        public static string Hello(string name) {
            Console.WriteLine("bundle-stdout:" + name);
            return "bundle-ok:" + name;
        }
    }
}
`
    );
    const bundleZipPath = path.join(dotnetTarget.tmpDir, 'demo-bundle.zip');
    fs.writeFileSync(
      bundleZipPath,
      buildStoredZip([{ name: 'BundleDep.dll', data: fs.readFileSync(bundleDepDllPath) }])
    );

    const client = await createSessionClient(server.baseURL);

    const createDotNetRes = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name: 'E2E DotNet Exec',
      runtime: 'dotnet',
      endpoint: dotnetTarget.endpoint,
      psk_hex: pskHex,
      traffic_profile_id: 'nnep-http-raw-v1',
    });
    expect(createDotNetRes.status).toBe(201);
    const dotnetSite = createDotNetRes.data.site;

    const connectRes = await client.json('POST', `/api/sites/${dotnetSite.id}/connect`, {});
    expect(connectRes.status).toBe(200);

    const createNodeRes = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name: 'E2E Non-DotNet',
      runtime: 'nodejs',
    });
    expect(createNodeRes.status).toBe(201);
    const nodeSite = createNodeRes.data.site;

    // 1. Non-.NET site hides site-nav-dotnet-exec
    await page.goto(`${server.baseURL}/sites/${nodeSite.id}`);
    await expect(page.getByTestId('site-nav-diagnostics')).toBeVisible();
    await expect(page.getByTestId('site-nav-dotnet-exec')).toHaveCount(0);

    // 2. .NET site: test Mod+K QuickSwitcher and clicking site-nav-dotnet-exec
    const pageErrors: string[] = [];
    page.on('pageerror', (err) => pageErrors.push(err.message));

    await page.goto(`${server.baseURL}/sites/${dotnetSite.id}`);
    const navBtn = page.getByTestId('site-nav-dotnet-exec');
    await expect(navBtn).toHaveCount(1);
    await expect(navBtn).toBeVisible();
    await expect(page.getByTestId('site-nav-diagnostics')).toHaveAttribute('aria-current', 'page');

    const isMac = await page.evaluate(() => /mac/i.test(navigator.platform || navigator.userAgent));
    await page.keyboard.press(isMac ? 'Meta+k' : 'Control+k');
    await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
    await page.getByTestId('quick-switcher-input').fill('dotnet_exec');
    await page.getByTestId('quick-current-tool-dotnet_exec').click();
    await expect(page.getByTestId('dotnet-exec-view')).toBeVisible();
    await expect(navBtn).toHaveAttribute('aria-current', 'page');

    // Switch back to diagnostics and click site-nav-dotnet-exec directly
    await page.getByTestId('site-nav-diagnostics').click();
    await expect(page.getByTestId('site-nav-diagnostics')).toHaveAttribute('aria-current', 'page');
    await navBtn.click();
    await expect(navBtn).toHaveAttribute('aria-current', 'page');
    await expect(page.getByTestId('dotnet-exec-view')).toBeVisible();

    for (const tabId of [
      'dotnet-exec-tab-assembly',
      'dotnet-exec-tab-snippet',
      'dotnet-exec-tab-interop',
      'dotnet-exec-tab-bundle',
      'dotnet-exec-tab-native',
    ]) {
      await expect(page.getByTestId(tabId)).toBeVisible();
    }

    // 3. Runtime summary bar & Refresh (POST /api/sites/{id}/collect)
    const statusBar = page.getByTestId('dotnet-exec-status-bar');
    await expect(statusBar).toBeVisible();
    await expect(statusBar).toContainText('host_ctx');
    await expect(statusBar).toContainText('blob_stage');
    await expect(statusBar).toContainText('plugin_pin');

    const collectPromise = page.waitForResponse(
      (res) =>
        res.url().endsWith(`/api/sites/${dotnetSite.id}/collect`) &&
        res.request().method() === 'POST'
    );
    await page.getByTestId('dotnet-exec-refresh-btn').click();
    const collectResp = await collectPromise;
    expect(collectResp.status()).toBe(200);
    await expect(statusBar).toContainText('dotnet_aspnetcore', { timeout: DOTNET_TIMEOUT });

    // 4. Assembly panel: upload real DLL, inspect, invoke Echo, run_main, and unload
    await page.getByTestId('dotnet-asm-file-input').setInputFiles(demoAsmDllPath);
    await expect(page.getByTestId('dotnet-asm-preflight')).toBeVisible();
    await page.getByTestId('dotnet-asm-inspect-btn').click();
    await expect(page.getByTestId('dotnet-asm-result')).toContainText('DemoE2E.Greeter', {
      timeout: DOTNET_TIMEOUT,
    });
    const asmId = await page.getByTestId('dotnet-asm-id-input').inputValue();
    expect(asmId).toMatch(/^asm_/);

    await page.getByTestId('dotnet-asm-type-input').fill('DemoE2E.Greeter');
    await page.getByTestId('dotnet-asm-method-input').fill('Echo');
    await page.getByTestId('dotnet-asm-args-input').fill('e2e-alice');
    await page.getByTestId('dotnet-asm-invoke-btn').click();
    await expect(page.getByTestId('dotnet-asm-return-value')).toContainText('asm-ok:e2e-alice', {
      timeout: DOTNET_TIMEOUT,
    });
    await expect(page.getByTestId('dotnet-asm-stdout')).toContainText('asm-stdout:e2e-alice');

    await page.getByTestId('dotnet-asm-args-input').fill('cli-arg');
    await page.getByTestId('dotnet-asm-run-main-btn').click();
    await expect(page.getByTestId('dotnet-asm-stdout')).toContainText('main-stdout:cli-arg', {
      timeout: DOTNET_TIMEOUT,
    });

    await page.getByTestId('dotnet-asm-list-handles-btn').click();
    const asmHandleRow = page.getByTestId(`dotnet-asm-handle-${asmId}`);
    await expect(asmHandleRow).toBeVisible({ timeout: DOTNET_TIMEOUT });
    await asmHandleRow.getByRole('button', { name: /^Unload$|^卸载$/i }).click();
    await expect(page.locator('[data-testid^="dotnet-asm-handle-"]')).toHaveCount(0, {
      timeout: DOTNET_TIMEOUT,
    });

    // 5. Snippet panel: assert compiler_unavailable when Roslyn is absent, and run compiler/install + run when pack exists
    await page.getByTestId('dotnet-exec-tab-snippet').click();
    await expect(page.getByTestId('dotnet-exec-snippet-panel')).toBeVisible();
    await page.getByTestId('dotnet-roslyn-status-btn').click();
    await expect(page.getByTestId('dotnet-roslyn-status-badge')).toContainText(
      /Not Installed|未安装/i,
      { timeout: DOTNET_TIMEOUT }
    );

    await page.getByTestId('dotnet-snippet-run-btn').click();
    const errorBanner = page.getByTestId('dotnet-exec-error-banner');
    await expect(errorBanner).toBeVisible({ timeout: DOTNET_TIMEOUT });
    await errorBanner.getByTestId('connection-error-details').getByRole('button').first().click();
    await expect(errorBanner).toContainText('compiler_unavailable');
    await errorBanner.getByRole('button', { name: /Dismiss|关闭/i }).click();
    await expect(errorBanner).toHaveCount(0);

    const roslynPackPath = resolveRoslynPackPath();
    if (roslynPackPath) {
      await page.locator('#dotnet-roslyn-pack-path').fill(roslynPackPath);
      await page.getByTestId('dotnet-roslyn-install-btn').click();
      await confirmAndProceed(page);
      await expect(page.getByTestId('dotnet-roslyn-status-badge')).toContainText(
        /Installed|已安装/i,
        { timeout: DOTNET_TIMEOUT }
      );

      await page
        .getByTestId('dotnet-snippet-source-input')
        .fill('Println("roslyn-e2e-stdout");\nreturn "roslyn-e2e-ret-77";');
      await page.getByTestId('dotnet-snippet-run-btn').click();
      await expect(page.getByTestId('dotnet-snippet-return-value')).toContainText(
        'roslyn-e2e-ret-77',
        { timeout: DOTNET_TIMEOUT }
      );
      await expect(page.getByTestId('dotnet-snippet-stdout')).toContainText('roslyn-e2e-stdout');
    }

    // 6. Interop panel: load libc / libSystem.B.dylib and invoke strlen("hello") == 5
    await page.getByTestId('dotnet-exec-tab-interop').click();
    await expect(page.getByTestId('dotnet-exec-interop-panel')).toBeVisible();
    const libcName = resolvePlatformLibc();
    await page.getByTestId('dotnet-interop-library-input').fill(libcName);
    await page.getByTestId('dotnet-interop-symbol-input').fill('strlen');
    await page.getByTestId('dotnet-interop-ret-select').selectOption('int32');
    await page.getByTestId('dotnet-interop-call-btn').click();
    await confirmAndProceed(page);
    await expect(page.getByTestId('dotnet-interop-output')).toContainText(/"result":\s*5/, {
      timeout: DOTNET_TIMEOUT,
    });

    await page.getByTestId('dotnet-interop-load-lib-btn').click();
    await confirmAndProceed(page);
    await expect
      .poll(() => page.getByTestId('dotnet-interop-lib-id-input').inputValue(), {
        timeout: DOTNET_TIMEOUT,
      })
      .not.toBe('');
    await page.getByTestId('dotnet-interop-get-export-btn').click();
    await expect(page.getByTestId('dotnet-interop-output')).toContainText('"fn_ptr"', {
      timeout: DOTNET_TIMEOUT,
    });
    await page.getByTestId('dotnet-interop-unload-lib-btn').click();
    await confirmAndProceed(page);

    // 7. Bundle panel: memory ZIP load, browse assemblies/types, invoke, unload
    await page.getByTestId('dotnet-exec-tab-bundle').click();
    const bundlePanel = page.getByTestId('dotnet-exec-bundle-panel');
    await expect(bundlePanel).toBeVisible();
    await page.getByTestId('dotnet-bundle-file-input').setInputFiles(bundleZipPath);
    await page.getByTestId('dotnet-bundle-load-btn').click();
    await confirmAndProceed(page);
    await expect(page.locator('[data-testid^="dotnet-bundle-handle-"]')).toHaveCount(1, {
      timeout: DOTNET_TIMEOUT,
    });
    await expect(page.getByTestId('dotnet-exec-tab-bundle')).toContainText('1');

    await page.getByTestId('dotnet-bundle-list-assemblies-btn').click();
    await expect(bundlePanel).toContainText('BundleDep', { timeout: DOTNET_TIMEOUT });
    await page.getByTestId('dotnet-bundle-list-types-btn').click();
    await expect(bundlePanel).toContainText('BundleDemo.Greeter', { timeout: DOTNET_TIMEOUT });

    await page.locator('#dotnet-bundle-asm').fill('BundleDep');
    await page.locator('#dotnet-bundle-type').fill('BundleDemo.Greeter');
    await page.locator('#dotnet-bundle-method').fill('Hello');
    await page.locator('#dotnet-bundle-args').fill('bob');
    await page.getByTestId('dotnet-bundle-invoke-btn').click();
    await expect(page.getByTestId('dotnet-bundle-result-json')).toContainText('bundle-ok:bob', {
      timeout: DOTNET_TIMEOUT,
    });

    await page
      .locator('[data-testid^="dotnet-bundle-handle-"]')
      .first()
      .getByRole('button', { name: /^Unload$|^卸载$/i })
      .click();
    await confirmAndProceed(page);
    await expect(page.locator('[data-testid^="dotnet-bundle-handle-"]')).toHaveCount(0, {
      timeout: DOTNET_TIMEOUT,
    });

    // 8. Native panel: probe and verify in_process checkbox-gated confirm dialog
    await page.getByTestId('dotnet-exec-tab-native').click();
    const nativePanel = page.getByTestId('dotnet-exec-native-panel');
    await expect(nativePanel).toBeVisible();
    const probePromise = page.waitForResponse(
      (res) =>
        res.url().endsWith(`/api/sites/${dotnetSite.id}/dotnet-native/probe`) &&
        res.request().method() === 'POST'
    );
    await page.getByTestId('dotnet-native-probe-btn').click();
    const probeResp = await probePromise;
    expect(probeResp.status()).toBe(200);
    await expect(page.getByTestId('dotnet-exec-error-banner')).toHaveCount(0);

    const shellcode = process.arch === 'arm64' ? '40058052c0035fd6' : 'b82a000000c3';
    await page.getByTestId('dotnet-native-mode-inproc').click();
    await page.getByTestId('dotnet-native-payload-input').fill(shellcode);
    await page.getByTestId('dotnet-native-run-shellcode-btn').click();
    const inprocDialog = page.getByTestId('dotnet-exec-confirm-dialog');
    await expect(inprocDialog).toBeVisible();
    const inprocProceed = page.getByTestId('dotnet-exec-confirm-proceed');
    await expect(inprocProceed).toBeDisabled();
    const inprocCheckbox = page.getByTestId('dotnet-exec-confirm-checkbox');
    await expect(inprocCheckbox).toBeVisible();
    await inprocCheckbox.click();
    await expect(inprocProceed).toBeEnabled();
    await inprocDialog.getByRole('button', { name: /cancel|取消/i }).click();
    await expect(inprocDialog).toBeHidden();

    // 9. Append-only history drawer with zero delete/clear controls
    await page.getByTestId('dotnet-exec-history-toggle').click();
    const historyDrawer = page.getByTestId('dotnet-exec-history-drawer');
    await expect(historyDrawer).toBeVisible();
    const historyCount = await page.getByTestId('dotnet-exec-history-list').locator('li').count();
    expect(historyCount).toBeGreaterThanOrEqual(6);
    await expect(
      historyDrawer.getByRole('button', { name: /delete|clear|删除|清空/i })
    ).toHaveCount(0);

    // 10. Offline cached replay (?tab=dotnet_exec&mode=cached): zero outbound POSTs and non-zero cache badge
    await stopChildProcess(dotnetTarget.proc);

    const offlinePosts: string[] = [];
    const onOfflineRequest = (req: { method: () => string; url: () => string }) => {
      const url = req.url();
      if (
        req.method() === 'POST' &&
        (url.includes(`/api/sites/${dotnetSite.id}/dotnet-exec/`) ||
          url.includes(`/api/sites/${dotnetSite.id}/dotnet-native/`) ||
          url.includes(`/api/sites/${dotnetSite.id}/collect`))
      ) {
        offlinePosts.push(`${req.method()} ${url}`);
      }
    };
    page.on('request', onOfflineRequest);
    try {
      await page.goto(`${server.baseURL}/sites/${dotnetSite.id}?tab=dotnet_exec&mode=cached`);
      await expect(page.getByTestId('dotnet-exec-offline-banner')).toBeVisible();

      const cacheBadge = page.getByTestId('site-nav-dotnet-exec-cache-count');
      await expect(cacheBadge).toHaveCount(1);
      await expect(cacheBadge).toBeVisible();
      const cacheCountText = (await cacheBadge.textContent())?.trim() || '0';
      expect(Number.parseInt(cacheCountText, 10)).toBeGreaterThan(0);

      await expect(page.getByTestId('dotnet-exec-refresh-btn')).toBeDisabled();
      await expect(page.getByTestId('dotnet-asm-inspect-btn')).toBeDisabled();
      await expect(page.getByTestId('dotnet-asm-invoke-btn')).toBeDisabled();

      await page.getByTestId('dotnet-exec-tab-snippet').click();
      await expect(page.getByTestId('dotnet-snippet-compile-btn')).toBeDisabled();
      await expect(page.getByTestId('dotnet-snippet-run-btn')).toBeDisabled();
      await expect(page.getByTestId('dotnet-roslyn-install-btn')).toBeDisabled();

      await page.getByTestId('dotnet-exec-tab-interop').click();
      await expect(page.getByTestId('dotnet-interop-call-btn')).toBeDisabled();
      await expect(page.getByTestId('dotnet-interop-load-lib-btn')).toBeDisabled();

      await page.getByTestId('dotnet-exec-tab-bundle').click();
      await expect(page.getByTestId('dotnet-bundle-load-btn')).toBeDisabled();

      await page.getByTestId('dotnet-exec-tab-native').click();
      await expect(page.getByTestId('dotnet-native-probe-btn')).toBeDisabled();
      await expect(page.getByTestId('dotnet-native-run-shellcode-btn')).toBeDisabled();

      await page.getByTestId('dotnet-exec-history-toggle').click();
      await expect(
        page.getByTestId('dotnet-exec-history-list').locator('li').first()
      ).toBeVisible();

      expect(offlinePosts).toEqual([]);
      expect(pageErrors).toEqual([]);
    } finally {
      page.off('request', onOfflineRequest);
    }
  });
});
