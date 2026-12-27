import { expect, test } from '@playwright/test';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { assertVisibleBadgesUnclipped } from './helpers/badgeAssertions';
import {
  installClipboardSpy,
  readCopiedText,
  resetCopiedText,
  setClipboardWriteFailure,
} from './helpers/clipboard';
import { startSpawnedNodeTarget, type SpawnedNodeTarget } from './helpers/nodeMiddleware';
import {
  allocateFreePort,
  createSessionClient,
  flushBrowserTasks,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';
import {
  attachConsoleErrorCollector,
  openGenerator,
  selectWizardRuntime,
} from './helpers/siteWizard';

async function expectNoOuterPageScrollbar(page: import('@playwright/test').Page) {
  const metrics = await page.evaluate(() => {
    const docEl = document.documentElement;
    const inset = document.querySelector<HTMLElement>('[data-testid="site-workspace-window"]');
    return {
      docScrollHeight: docEl.scrollHeight,
      docClientHeight: docEl.clientHeight,
      insetScrollHeight: inset?.scrollHeight ?? 0,
      insetClientHeight: inset?.clientHeight ?? 0,
      insetOverflowY: inset ? getComputedStyle(inset).overflowY : '',
    };
  });
  expect(metrics.docScrollHeight).toBeLessThanOrEqual(metrics.docClientHeight + 1);
  expect(metrics.insetOverflowY).toBe('hidden');
  expect(metrics.insetScrollHeight).toBeLessThanOrEqual(metrics.insetClientHeight + 1);
}

async function expectFileSystemIconAlignment(page: import('@playwright/test').Page) {
  const section = page.locator('section').filter({
    has: page.getByRole('heading', { name: 'File Systems', exact: true }),
  });
  const pathButton = section.getByRole('button').first();
  await expect(pathButton).toBeVisible();
  const centerDelta = await pathButton.evaluate((button) => {
    const icon = button.querySelector('svg');
    const label = button.querySelector('span');
    if (!icon || !label) throw new Error('filesystem path content not found');
    const iconRect = icon.getBoundingClientRect();
    const labelRect = label.getBoundingClientRect();
    return iconRect.top + iconRect.height / 2 - (labelRect.top + labelRect.height / 2);
  });
  expect(Math.abs(centerDelta)).toBeLessThanOrEqual(1);
}

async function expectTerminalPromptAlignment(page: import('@playwright/test').Page) {
  const metrics = await page.getByTestId('terminal-cmd-input').evaluate((input) => {
    const group = input.closest<HTMLElement>('[data-slot="input-group"]');
    const runButton = input
      .closest('form')
      ?.querySelector<HTMLElement>('[data-testid="terminal-run-btn"]');
    if (!group || !runButton) throw new Error('terminal prompt layout not found');
    const groupRect = group.getBoundingClientRect();
    const runRect = runButton.getBoundingClientRect();
    return {
      topDelta: runRect.top - groupRect.top,
      heightDelta: runRect.height - groupRect.height,
    };
  });
  expect(Math.abs(metrics.topDelta)).toBeLessThanOrEqual(1);
  expect(Math.abs(metrics.heightDelta)).toBeLessThanOrEqual(1);
}

async function expectTerminalPromptMultilineLayout(page: import('@playwright/test').Page) {
  const metrics = await page.getByTestId('terminal-cmd-input').evaluate((input) => {
    const group = input.closest<HTMLElement>('[data-slot="input-group"]');
    const wrapper = input.parentElement;
    if (!group || !wrapper) throw new Error('terminal prompt container not found');
    const groupRect = group.getBoundingClientRect();
    const inputRect = input.getBoundingClientRect();
    const wrapperRect = wrapper.getBoundingClientRect();
    return {
      groupHeight: groupRect.height,
      inputHeight: inputRect.height,
      groupBottom: groupRect.bottom,
      inputBottom: inputRect.bottom,
      wrapperBottom: wrapperRect.bottom,
    };
  });
  expect(metrics.inputHeight).toBeGreaterThan(32);
  expect(metrics.groupHeight).toBeGreaterThanOrEqual(metrics.inputHeight - 1);
  expect(metrics.inputBottom).toBeLessThanOrEqual(metrics.groupBottom + 1);
  expect(metrics.wrapperBottom).toBeLessThanOrEqual(metrics.groupBottom + 1);
}

async function expectTerminalHistoryEntryPrompt(
  page: import('@playwright/test').Page,
  expectedPrompt: string
) {
  const entry = page.getByTestId('terminal-entry').first();
  const prompt = entry.getByTestId('terminal-entry-prompt');
  await expect(prompt).toHaveText(expectedPrompt);
  await expect(entry.getByTestId('command-identity-badge')).toHaveCount(0);
  await expect(page.getByTestId('command-identity-badge')).toHaveCount(0);
  const metrics = await prompt.evaluate((node) => {
    const root = node.closest<HTMLElement>('[data-testid="terminal-entry"]');
    const input = document.querySelector<HTMLElement>('[data-testid="terminal-cmd-input"]');
    const inputGroup = input?.closest<HTMLElement>('[data-slot="input-group"]');
    const command = root?.querySelector<HTMLElement>('[data-testid="terminal-entry-command"]');
    if (!inputGroup || !command) throw new Error('terminal history prompt layout not found');
    return {
      leftDelta: node.getBoundingClientRect().left - inputGroup.getBoundingClientRect().left,
      promptColor: getComputedStyle(node).color,
      commandColor: getComputedStyle(command).color,
    };
  });
  expect(Math.abs(metrics.leftDelta)).toBeLessThanOrEqual(1);
  expect(metrics.promptColor).toBe(metrics.commandColor);
}

async function expectInternalScrollContainer(
  page: import('@playwright/test').Page,
  testId: string
) {
  const info = await page.getByTestId(testId).evaluate((el) => {
    const rect = el.getBoundingClientRect();
    const style = getComputedStyle(el);
    return {
      overflowY: style.overflowY,
      bottom: rect.bottom,
      height: rect.height,
      viewportHeight: window.innerHeight,
    };
  });
  expect(info.overflowY).toBe('auto');
  expect(info.height).toBeGreaterThan(0);
  expect(info.bottom).toBeLessThanOrEqual(info.viewportHeight + 1);
}

test.describe('Site Workbench E2E: Shared Node.js Target Suite', () => {
  test.describe.configure({ mode: 'serial' });

  const longProcArg = `--e2e-procnet-flag=${'a'.repeat(300)}-tail-marker`;
  let server: HeadlessServerHandle;
  let nodeTarget: SpawnedNodeTarget;
  let siteId = '';

  test.beforeAll(async () => {
    server = await startHeadlessServer('noone-workbench-');
    const client = await createSessionClient(server.baseURL);

    const previewRes = await client.json<{ draft_id: string; script: { content: string } }>(
      'POST',
      '/api/scripts/preview',
      { runtime: 'nodejs' }
    );
    expect(previewRes.ok).toBeTruthy();

    nodeTarget = await startSpawnedNodeTarget(previewRes.data.script.content, {
      prefix: 'noone-workbench-node-',
      args: [longProcArg],
      fallbackHandlerSource: `if (req.url && req.url.startsWith('/repeater-echo')) {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      const raw = Buffer.concat(chunks).toString('utf8');
      let parsed = null;
      try { parsed = JSON.parse(raw); } catch (_) {}
      res.setHeader('Content-Type', 'application/json');
      res.setHeader('X-Repeater-Echo', 'ok');
      res.setHeader('Set-Cookie', ['s1=a', 's2=b']);
      res.end(JSON.stringify({
        method: req.method,
        url: req.url,
        auth: req.headers['authorization'] || '',
        custom: req.headers['x-custom'] || '',
        body: parsed || raw,
      }));
    });
    return;
  }
  if (req.url && req.url.startsWith('/repeater-xml')) {
    res.writeHead(200, { 'Content-Type': 'application/xml' });
    res.end('<response><status>xml-ok</status><method>' + req.method + '</method></response>');
    return;
  }
  res.writeHead(200, { 'Content-Type': 'text/plain' });
  res.end('ok');`,
    });

    const createRes = await client.json<{ site: { id: string } }>('POST', '/api/sites', {
      name: 'Workbench Node',
      runtime: 'nodejs',
      endpoint: nodeTarget.url,
      draft_id: previewRes.data.draft_id,
    });
    expect(createRes.status).toBe(201);
    siteId = createRes.data.site.id;
  });

  test.afterAll(async () => {
    await nodeTarget?.stop();
    if (server) await server.stop();
  });

  test('diagnostics, terminal execution, WKWebView click recovery, encoding, Ctrl+L & session preservation', async ({
    page,
    context,
    browserName,
  }) => {
    if (browserName === 'chromium') {
      await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    }
    await installClipboardSpy(page);

    await page.goto(`${server.baseURL}/sites/${siteId}`);
    await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
    await expectFileSystemIconAlignment(page);
    await expect(page.getByTestId('site-header-stream-badge')).toHaveCount(0);
    await page.getByTestId('site-connection-trigger').click();
    await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('HTTP');
    await expect(page.getByTestId('site-upgrade-transport-btn')).toBeVisible();
    await page.keyboard.press('Escape');

    await page.getByTestId('site-nav-terminal').click();
    await expect(page.getByTestId('terminal-view')).toBeVisible();
    await expect(page.getByTestId('terminal-cmd-input')).toBeFocused();
    await expectTerminalPromptAlignment(page);
    await page.getByTestId('terminal-cmd-input').fill('123123\nadfadf');
    await expectTerminalPromptMultilineLayout(page);
    await page.getByTestId('terminal-cmd-input').fill('');
    await expect(
      page.getByTestId('terminal-top-controls').getByRole('button', { name: /id & uname/i })
    ).toBeVisible();
    await expect(
      page.getByTestId('terminal-command-card').getByTestId('terminal-cwd')
    ).toBeVisible();
    const terminalCwd = await page.getByTestId('terminal-cwd').textContent();
    if (terminalCwd === null) throw new Error('terminal-cwd textContent is null');
    await expect(page.getByTestId('terminal-prompt-context')).toHaveText(
      `${os.userInfo().username}@${terminalCwd}`
    );
    const terminalCwdTrigger = page.getByTestId('terminal-cwd-trigger');
    await terminalCwdTrigger.click();
    await expect(page.getByTestId('terminal-cwd-edit')).toBeVisible();
    await expect(page.getByTestId('terminal-cwd-open')).toBeVisible();
    await page.getByTestId('terminal-cwd-copy').click();
    await expect.poll(() => readCopiedText(page)).toBe(terminalCwd);
    await terminalCwdTrigger.click();
    await page.getByTestId('terminal-cwd-edit').click();
    await expect(page.getByTestId('terminal-cwd-input')).toBeVisible();
    const editedCwd = path.join(terminalCwd, 'noone-e2e-cwd');
    await page.getByTestId('terminal-cwd-input').fill(editedCwd);
    await page.getByTestId('terminal-cwd-save').click();
    await expect(page.getByTestId('terminal-cwd')).toHaveText(editedCwd);
    await expect(page.getByTestId('terminal-prompt-context')).toHaveText(
      `${os.userInfo().username}@${editedCwd}`
    );
    await terminalCwdTrigger.click();
    await expect(page.getByTestId('terminal-cwd-reset')).toBeVisible();
    await page.getByTestId('terminal-cwd-reset').click();
    await expect(page.getByTestId('terminal-cwd')).toHaveText(terminalCwd);
    await expect(page.getByTestId('terminal-cmd-input')).toBeFocused();

    await page
      .getByTestId('terminal-top-controls')
      .getByRole('button', { name: /id & uname/i })
      .click();
    await expect(page.getByTestId('terminal-cmd-input')).toHaveValue('id && uname -a');
    await page.getByTestId('terminal-run-btn').click();
    await expect(page.getByTestId('terminal-transcript')).toContainText('uid=', {
      timeout: 15_000,
    });
    await expect(page.getByTestId('terminal-entry')).toHaveCount(1);
    await expectTerminalHistoryEntryPrompt(page, `${os.userInfo().username}@${terminalCwd}`);

    // Inverted WKWebView sequence (mouseup before mousedown without click) triggers preset fill on first tap
    await page.evaluate(() => {
      const btn = Array.from(
        document.querySelectorAll('[data-testid="terminal-top-controls"] button')
      ).find((b) => /df -h/i.test(b.textContent || ''));
      if (!btn) throw new Error('df -h preset button not found');
      btn.dispatchEvent(
        new PointerEvent('pointerup', { bubbles: true, cancelable: true, button: 0 })
      );
      btn.dispatchEvent(
        new MouseEvent('mouseup', { bubbles: true, cancelable: true, button: 0, detail: 0 })
      );
      btn.dispatchEvent(
        new PointerEvent('pointerdown', { bubbles: true, cancelable: true, button: 0 })
      );
      btn.dispatchEvent(
        new MouseEvent('mousedown', { bubbles: true, cancelable: true, button: 0, detail: 1 })
      );
    });
    await expect(page.getByTestId('terminal-cmd-input')).toHaveValue('df -h');
    await page.getByTestId('terminal-run-btn').click();
    await expect(page.getByTestId('terminal-entry')).toHaveCount(2);

    // Overflowing terminal output must scroll inside terminal-transcript without scrolling the document
    for (let i = 1; i <= 3; i++) {
      await page
        .getByTestId('terminal-cmd-input')
        .fill(`node -e "for(let i=0;i<40;i++)console.log('burst-${i}-'+i)"`);
      await page.getByTestId('terminal-run-btn').click();
      await expect(page.getByTestId('terminal-entry')).toHaveCount(2 + i, { timeout: 15_000 });
    }
    const scrollMetrics = await page.evaluate(() => {
      const doc = document.documentElement;
      const transcript = document.querySelector('[data-testid="terminal-transcript"]');
      const prompt = document.querySelector('[data-testid="terminal-cmd-input"]');
      if (!transcript || !prompt) throw new Error('terminal elements not found');
      const promptRect = prompt.getBoundingClientRect();
      return {
        docScrollHeight: doc.scrollHeight,
        viewportHeight: window.innerHeight,
        transcriptScrollHeight: transcript.scrollHeight,
        transcriptClientHeight: transcript.clientHeight,
        promptBottom: promptRect.bottom,
      };
    });
    expect(scrollMetrics.docScrollHeight).toBeLessThanOrEqual(scrollMetrics.viewportHeight);
    expect(scrollMetrics.transcriptScrollHeight).toBeGreaterThan(
      scrollMetrics.transcriptClientHeight
    );
    expect(scrollMetrics.promptBottom).toBeLessThanOrEqual(scrollMetrics.viewportHeight);

    // 3. Switch to Plugins and back to Terminal -> transcript entries are preserved (P0-3)
    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-view')).toBeVisible();
    for (const builtinId of [
      'diag.sys_info',
      'fs.manager',
      'cmd.exec',
      'net.port_scan',
      'sys.proc_net',
      'net.http_repeater',
      'db.manager',
    ]) {
      await expect(page.getByTestId('plugins-view')).not.toContainText(builtinId);
    }
    await expect(page.getByTestId('plugins-load-custom-btn')).toBeVisible();

    await page.getByTestId('site-nav-terminal').click();
    await expect(page.getByTestId('terminal-view')).toBeVisible();
    await expect(page.getByTestId('terminal-entry')).toHaveCount(5);

    // 3a. Non-UTF-8 (GBK/CP936) raw byte output auto-detection & explicit encoding override
    const gbkHexCmd =
      "node -e \"process.stdout.write(Buffer.from('c7fdb6afc6f7204320d6d0b5c4beedc3bbd3d0b1eac7a9a1a3','hex'))\"";
    await page.getByTestId('terminal-options-trigger').click();
    await expect(page.getByTestId('terminal-encoding-select')).toHaveValue('auto');
    await page.keyboard.press('Escape');
    await page.getByTestId('terminal-cmd-input').fill(gbkHexCmd);
    await page.getByTestId('terminal-run-btn').click();
    await expect(page.getByTestId('terminal-entry')).toHaveCount(6, { timeout: 15_000 });
    const autoEntry = page.getByTestId('terminal-entry').nth(5);
    await expect(autoEntry).toContainText('驱动器 C 中的卷没有标签。');
    await expect(autoEntry.getByTestId('terminal-entry-encoding')).toHaveText('GBK');

    await page.getByTestId('terminal-options-trigger').click();
    await page.getByTestId('terminal-encoding-select').selectOption('gbk');
    await page.keyboard.press('Escape');
    await page.getByTestId('terminal-cmd-input').fill(gbkHexCmd);
    await page.getByTestId('terminal-run-btn').click();
    await expect(page.getByTestId('terminal-entry')).toHaveCount(7, { timeout: 15_000 });
    const gbkEntry = page.getByTestId('terminal-entry').nth(6);
    await expect(gbkEntry).toContainText('驱动器 C 中的卷没有标签。');
    await expect(gbkEntry.getByTestId('terminal-entry-encoding')).toHaveText('GBK');

    await page.getByTestId('site-nav-plugins').click();
    await expect(page.getByTestId('plugins-view')).toBeVisible();
    await page.getByTestId('site-nav-terminal').click();
    await page.getByTestId('terminal-options-trigger').click();
    await expect(page.getByTestId('terminal-encoding-select')).toHaveValue('gbk');
    await page.getByTestId('terminal-encoding-select').selectOption('auto');
    await page.keyboard.press('Escape');

    // 3aa. Bash-style Ctrl+L clears current viewport while preserving scrollback history
    await page.getByTestId('terminal-cmd-input').focus();
    await page.keyboard.press('Control+l');
    await expect(page.getByTestId('terminal-current-screen')).toBeVisible();
    await expect(page.getByTestId('terminal-clear-divider')).toBeVisible();
    await expect(page.getByTestId('terminal-entry')).toHaveCount(7);
    await expect
      .poll(async () =>
        page.evaluate(() => {
          const transcript = document.querySelector('[data-testid="terminal-transcript"]');
          const firstEntry = document.querySelector('[data-testid="terminal-entry"]');
          if (!transcript || !firstEntry) return null;
          const tRect = transcript.getBoundingClientRect();
          const eRect = firstEntry.getBoundingClientRect();
          return {
            scrollTop: transcript.scrollTop,
            firstAboveViewport: eRect.bottom <= tRect.top + 2,
          };
        })
      )
      .toEqual(expect.objectContaining({ firstAboveViewport: true }));

    // Scrolling back up reveals earlier history intact
    await page.evaluate(() => {
      const transcript = document.querySelector('[data-testid="terminal-transcript"]');
      if (transcript) transcript.scrollTop = 0;
    });
    await expect(page.getByTestId('terminal-entry').first()).toContainText('uid=');

    // Running a new command after Ctrl+L appends inside current screen
    await page.getByTestId('terminal-cmd-input').fill('echo after-ctrl-l');
    await page.getByTestId('terminal-run-btn').click();
    await expect(page.getByTestId('terminal-entry')).toHaveCount(8, { timeout: 15_000 });
    await expect(page.getByTestId('terminal-current-screen')).toContainText('after-ctrl-l');

    // Reloading the site workbench restores persisted command history automatically
    await page.reload();
    await expect(page.getByTestId('terminal-view')).toBeVisible({ timeout: 20_000 });
    await expect(page.getByTestId('terminal-entry')).toHaveCount(8, { timeout: 15_000 });
    await expectTerminalHistoryEntryPrompt(page, `${os.userInfo().username}@${terminalCwd}`);
    await expect(page.getByTestId('terminal-transcript')).toContainText(
      '驱动器 C 中的卷没有标签。'
    );
    await expect(page.getByTestId('terminal-transcript')).toContainText('after-ctrl-l');
    await page.getByTestId('terminal-cmd-input').focus();
    await page.keyboard.press('ArrowUp');
    await expect(page.getByTestId('terminal-cmd-input')).toHaveValue('echo after-ctrl-l');
    await expect(page.getByTestId('terminal-clear-btn')).toHaveCount(0);
  });

  test('risk port scan form geometry, CIDR preview, single host & CIDR scanning', async ({
    page,
  }) => {
    const nodePort = nodeTarget.port;
    const closedPort = await allocateFreePort();
    await page.goto(`${server.baseURL}/sites/${siteId}`);
    await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
    await page.getByTestId('site-nav-portscan').click();
    await expect(page.getByTestId('portscan-form')).toBeVisible();
    await expect(page.getByTestId('portscan-mode-control')).toHaveCount(0);
    await expect(page.getByTestId('portscan-catalog-btn')).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('portscan-ip-input').fill('127.0.0.1');
    const measurePortScanFormGeometry = async () => {
      const ids = [
        'portscan-form',
        'portscan-ip-input',
        'portscan-ports-input',
        'portscan-options-btn',
        'portscan-start-btn',
        'portscan-quick-targets',
        'portscan-common-row',
      ] as const;
      const entries = await Promise.all(
        ids.map(async (id) => {
          const rect = await page.getByTestId(id).evaluate((el) => {
            const r = el.getBoundingClientRect();
            return { top: r.top, left: r.left, width: r.width, height: r.height };
          });
          return [id, rect] as const;
        })
      );
      return Object.fromEntries(entries) as Record<
        (typeof ids)[number],
        { top: number; left: number; width: number; height: number }
      >;
    };
    const singleGeometry = await measurePortScanFormGeometry();
    for (const controlId of [
      'portscan-ports-input',
      'portscan-options-btn',
      'portscan-start-btn',
    ] as const) {
      expect(
        Math.abs(singleGeometry[controlId].top - singleGeometry['portscan-ip-input'].top)
      ).toBeLessThanOrEqual(1);
      expect(
        Math.abs(singleGeometry[controlId].height - singleGeometry['portscan-ip-input'].height)
      ).toBeLessThanOrEqual(1);
    }
    expect(
      Math.abs(
        singleGeometry['portscan-common-row'].top - singleGeometry['portscan-quick-targets'].top
      )
    ).toBeLessThanOrEqual(1);
    const firstQuickTargetRect = await page
      .getByTestId('portscan-quick-targets')
      .locator('button')
      .first()
      .evaluate((el) => {
        const r = el.getBoundingClientRect();
        return { top: r.top, height: r.height };
      });
    expect(
      Math.abs(firstQuickTargetRect.top - singleGeometry['portscan-common-row'].top)
    ).toBeLessThanOrEqual(1);
    expect(
      Math.abs(firstQuickTargetRect.height - singleGeometry['portscan-common-row'].height)
    ).toBeLessThanOrEqual(1);

    await page.getByTestId('portscan-ip-input').fill('192.168.1.0/29');
    await expect(page.getByTestId('portscan-cidr-preview')).toBeVisible();
    await expect(page.getByTestId('portscan-cidr-preview')).toContainText('192.168.1.0/29');
    const cidrGeometry = await measurePortScanFormGeometry();
    expect(
      Math.abs(cidrGeometry['portscan-form'].height - singleGeometry['portscan-form'].height)
    ).toBeLessThanOrEqual(1);
    expect(
      Math.abs(cidrGeometry['portscan-ip-input'].top - singleGeometry['portscan-ip-input'].top)
    ).toBeLessThanOrEqual(1);
    expect(
      Math.abs(cidrGeometry['portscan-ip-input'].width - singleGeometry['portscan-ip-input'].width)
    ).toBeLessThanOrEqual(1);
    expect(
      Math.abs(cidrGeometry['portscan-start-btn'].left - singleGeometry['portscan-start-btn'].left)
    ).toBeLessThanOrEqual(1);
    expect(
      Math.abs(cidrGeometry['portscan-start-btn'].top - singleGeometry['portscan-start-btn'].top)
    ).toBeLessThanOrEqual(1);

    await page.getByTestId('portscan-ip-input').fill('127.0.0.1');
    await expect(page.getByTestId('portscan-cidr-preview')).toHaveCount(0);
    await page.getByTestId('portscan-include-common').click();
    await page.getByTestId('portscan-ports-input').fill(`${nodePort}, ${closedPort}`);
    await page.getByTestId('portscan-start-btn').click();
    await expect(page.getByTestId('portscan-results')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('portscan-open-count')).toHaveText('1');
    for (const level of ['critical', 'high', 'medium', 'info']) {
      const centerDelta = await page.getByTestId(`portscan-filter-${level}`).evaluate((button) => {
        const content = button.querySelector(':scope > span:first-child');
        const mark = content?.firstElementChild;
        const text = content?.lastElementChild;
        if (!mark || !text) return Number.POSITIVE_INFINITY;
        const markRect = mark.getBoundingClientRect();
        const textRect = text.getBoundingClientRect();
        return Math.abs(markRect.top + markRect.height / 2 - (textRect.top + textRect.height / 2));
      });
      expect(centerDelta).toBeLessThanOrEqual(1);
    }
    for (const filter of ['all', 'critical', 'high', 'medium', 'info']) {
      const metrics = await page.getByTestId(`portscan-filter-${filter}`).evaluate((button) => {
        const label = button.querySelector(':scope > span:first-child');
        const count = button.querySelector(':scope > span:last-child');
        if (!label || !count) return null;
        const buttonRect = button.getBoundingClientRect();
        const labelRect = label.getBoundingClientRect();
        const countRect = count.getBoundingClientRect();
        return {
          pairGap: countRect.left - labelRect.right,
          fontSizeDelta: Math.abs(
            Number.parseFloat(getComputedStyle(label).fontSize) -
              Number.parseFloat(getComputedStyle(count).fontSize)
          ),
          horizontalCenterDelta: Math.abs(
            (labelRect.left + countRect.right) / 2 - (buttonRect.left + buttonRect.right) / 2
          ),
          verticalCenterDelta: Math.abs(
            labelRect.top + labelRect.height / 2 - (countRect.top + countRect.height / 2)
          ),
        };
      });
      expect(metrics).not.toBeNull();
      expect(Math.abs(metrics!.pairGap - 8)).toBeLessThanOrEqual(1);
      expect(metrics!.fontSizeDelta).toBe(0);
      expect(metrics!.horizontalCenterDelta).toBeLessThanOrEqual(1);
      expect(metrics!.verticalCenterDelta).toBeLessThanOrEqual(1);
    }
    await expect(page.getByTestId(`portscan-finding-${nodePort}`)).toBeVisible();
    await expect(page.getByTestId(`portscan-finding-${closedPort}`)).toHaveCount(0);
    const secondPortScanPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/portscan`) && r.request().method() === 'POST'
    );
    await page.getByTestId('portscan-start-btn').click();
    expect((await secondPortScanPromise).ok()).toBeTruthy();
    await expect(page.getByTestId('portscan-history-select').locator('option')).toHaveCount(2);
    await expect(page.getByTestId('portscan-history-clear-btn')).toHaveCount(0);
    await expect(page.getByTestId('portscan-history-delete-btn')).toHaveCount(0);
    await expectNoOuterPageScrollbar(page);
    await expectInternalScrollContainer(page, 'portscan-results-scroll');

    await page.getByTestId('portscan-ip-input').fill('127.0.0.1/32');
    await expect(page.getByTestId('portscan-cidr-preview')).toBeVisible();
    await page.getByTestId('portscan-start-btn').click();
    await expect(page.getByTestId('portscan-cidr-panel')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('portscan-cidr-report')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('portscan-cidr-host-127.0.0.1')).toBeVisible({ timeout: 15_000 });
  });

  test('process & port correlation, bidirectional PID link, clipboard copy & cross-window locale sync', async ({
    page,
    context,
    browserName,
  }) => {
    if (browserName === 'chromium') {
      await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    }
    await installClipboardSpy(page);

    const nodePort = nodeTarget.port;
    const srvPath = nodeTarget.serverPath;
    const targetPid = nodeTarget.pid;
    await page.goto(`${server.baseURL}/sites/${siteId}`);
    await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });

    const procNetPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/procnet`) && r.request().method() === 'POST'
    );
    await page.getByTestId('site-nav-procnet').click();
    const procNetRes = await procNetPromise;
    expect(procNetRes.ok()).toBeTruthy();
    await expect(page.getByTestId('procnet-view')).toBeVisible();
    await expect(page.getByTestId('procnet-proc-panel')).toBeVisible();
    await expect(page.getByTestId('procnet-port-panel')).toBeVisible();
    const filterRowHeights = await Promise.all(
      ['procnet-proc-search', 'procnet-port-search'].map((testId) =>
        page
          .getByTestId(testId)
          .locator('xpath=../..')
          .evaluate((row) => row.getBoundingClientRect().height)
      )
    );
    expect(Math.abs(filterRowHeights[0] - filterRowHeights[1])).toBeLessThanOrEqual(1);
    for (const testId of ['procnet-only-anomalous-btn', 'procnet-only-with-ports-btn']) {
      const button = page.getByTestId(testId);
      const initialWidth = await button.evaluate(
        (element) => element.getBoundingClientRect().width
      );
      await button.click();
      await expect(button).toHaveAttribute('aria-pressed', 'true');
      const selectedWidth = await button.evaluate(
        (element) => element.getBoundingClientRect().width
      );
      expect(Math.abs(selectedWidth - initialWidth)).toBeLessThanOrEqual(1);
      await button.click();
      await expect(button).toHaveAttribute('aria-pressed', 'false');
    }

    const targetProcRow = page.getByTestId(`procnet-proc-row-${targetPid}`);
    const targetPortRow = page.getByTestId(`procnet-port-row-${nodePort}-${targetPid}`).first();
    await page.getByTestId('procnet-proc-search').fill(String(targetPid));
    await expect(targetProcRow).toBeVisible({ timeout: 15_000 });
    await expect(targetPortRow).toBeVisible({ timeout: 15_000 });
    await expectNoOuterPageScrollbar(page);
    await expectInternalScrollContainer(page, 'procnet-proc-scroll');
    await expectInternalScrollContainer(page, 'procnet-port-scroll');

    await page.getByTestId(`procnet-copy-cmd-${targetPid}`).click();
    await expect(targetProcRow).toHaveAttribute('data-selected', 'false');
    const inlineCopied = await readCopiedText(page);
    expect(inlineCopied).toContain(srvPath);
    expect(inlineCopied).toContain(longProcArg);

    await page.getByTestId(`procnet-proc-link-${targetPid}`).click();
    await expect(targetProcRow).toHaveAttribute('data-selected', 'true');
    await expect(targetPortRow).toHaveAttribute('data-selected', 'true');
    await expect(page.getByTestId('procnet-selected-proc-card')).toBeVisible();
    await expect(page.getByTestId('procnet-selected-command')).toContainText(longProcArg);
    await expectNoOuterPageScrollbar(page);
    await expectInternalScrollContainer(page, 'procnet-proc-scroll');
    await expectInternalScrollContainer(page, 'procnet-port-scroll');

    await resetCopiedText(page);
    await page.getByTestId('procnet-selected-copy-cmd-btn').click();
    const detailCopied = await readCopiedText(page);
    expect(detailCopied).toContain(srvPath);
    expect(detailCopied).toContain(longProcArg);

    await page.getByTestId('procnet-selected-close-btn').click();
    await expect(targetProcRow).toHaveAttribute('data-selected', 'false');
    await expect(page.getByTestId('procnet-selected-proc-card')).toHaveCount(0);
    await targetPortRow.getByTestId(`procnet-port-link-${targetPid}`).click();
    await expect(targetProcRow).toHaveAttribute('data-selected', 'true');
    await expect(targetPortRow).toHaveAttribute('data-selected', 'true');
    await expect(page.getByTestId('procnet-selected-proc-card')).toBeVisible();
    await expect(page.getByTestId('procnet-selected-command')).toContainText(longProcArg);
    await expectNoOuterPageScrollbar(page);
    await expectInternalScrollContainer(page, 'procnet-proc-scroll');
    await expectInternalScrollContainer(page, 'procnet-port-scroll');

    const refreshProcPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/procnet`) && r.request().method() === 'POST'
    );
    await page.getByTestId('procnet-refresh-proc-btn').click();
    const refreshProcRes = await refreshProcPromise;
    expect(refreshProcRes.ok()).toBeTruthy();
    await expect(targetPortRow).toBeVisible();
    await expect(page.getByTestId('procnet-history-select').locator('option')).toHaveCount(2);
    await expect(page.getByTestId('procnet-history-clear-btn')).toHaveCount(0);

    // Reload on Diagnostics and return to ProcNet -> replays cached snapshot without a live POST.
    await page.goto(`${server.baseURL}/sites/${siteId}?tab=diagnostics`);
    await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
    let returnProcPostCount = 0;
    const onReturnProcRequest = (req: { url: () => string; method: () => string }) => {
      if (req.method() === 'POST' && req.url().endsWith(`/api/sites/${siteId}/procnet`)) {
        returnProcPostCount += 1;
      }
    };
    page.on('request', onReturnProcRequest);
    const returnHistoryPromise = page.waitForResponse(
      (r) =>
        new URL(r.url()).pathname === `/api/sites/${siteId}/procnet/history` &&
        r.request().method() === 'GET'
    );
    await page.getByTestId('site-nav-procnet').click();
    await returnHistoryPromise;
    await expect(page.getByTestId('procnet-refresh-all-btn')).toBeVisible();
    await page.getByTestId('procnet-proc-search').fill(String(targetPid));
    await expect(page.getByTestId(`procnet-proc-row-${targetPid}`)).toBeVisible();
    await flushBrowserTasks(page);
    page.off('request', onReturnProcRequest);
    expect(returnProcPostCount).toBe(0);

    // Syncing locale from another window updates UI labels without re-collecting procnet or re-probing.
    let unexpectedProcNetRequests = 0;
    let unexpectedProbeRequests = 0;
    const onSiteRequest = (req: { url: () => string; method: () => string }) => {
      if (req.method() !== 'POST') return;
      if (req.url().endsWith(`/api/sites/${siteId}/procnet`)) {
        unexpectedProcNetRequests += 1;
      } else if (
        req.url().endsWith(`/api/sites/${siteId}/check`) ||
        req.url().endsWith(`/api/sites/${siteId}/connect`)
      ) {
        unexpectedProbeRequests += 1;
      }
    };
    page.on('request', onSiteRequest);
    const settingsPage = await page.context().newPage();
    try {
      await settingsPage.goto(`${server.baseURL}/?tab=settings`);
      await expect(settingsPage.getByTestId('locale-option-zh')).toBeVisible({ timeout: 15_000 });
      await settingsPage.getByTestId('locale-option-zh').click();
      await expect(page.locator('html')).toHaveAttribute('lang', 'zh-CN');
      await expect(page.getByTestId('procnet-refresh-all-btn')).toContainText('全部刷新');
      await settingsPage.getByTestId('locale-option-en').click();
      await expect(page.locator('html')).toHaveAttribute('lang', 'en');
      await expect(page.getByTestId('procnet-refresh-all-btn')).toContainText('Refresh All');
      await flushBrowserTasks(page);
      expect(unexpectedProcNetRequests).toBe(0);
      expect(unexpectedProbeRequests).toBe(0);
    } finally {
      page.off('request', onSiteRequest);
      await settingsPage.close();
    }

    await expect(page.getByTestId(`procnet-proc-tag-${targetPid}-builtin-nodejs`)).toHaveCount(0);
    await expect(page.getByTestId(`procnet-proc-software-${targetPid}`)).toContainText('Node.js');
    await targetProcRow.click();
    await expect(page.getByTestId('procnet-selected-fingerprint')).toContainText('Node.js');
    await page.getByTestId('procnet-selected-close-btn').click();
  });

  test('HTTP repeater import, split handle resize, JSON tree, history persistence & hub navigation', async ({
    page,
    context,
    browserName,
  }) => {
    if (browserName === 'chromium') {
      await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    }
    await installClipboardSpy(page);

    const nodePort = nodeTarget.port;
    await page.goto(`${server.baseURL}/sites/${siteId}`);
    await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });

    await page.getByTestId('site-nav-http-repeater').click();
    await expect(page.getByTestId('http-repeater-view')).toBeVisible();

    await page.getByTestId('http-repeater-import-btn').click();
    await expect(page.getByTestId('http-repeater-import-dialog')).toBeVisible();
    const importDialogBox = await page.getByTestId('http-repeater-import-dialog').boundingBox();
    expect(importDialogBox?.width ?? 0).toBeGreaterThanOrEqual(600);
    await page
      .getByTestId('http-repeater-import-textarea')
      .fill(
        `curl -X PATCH 'http://127.0.0.1:${nodePort}/repeater-echo?env=lab&skip=0' -H 'Authorization: Bearer e2e-tok-99' -H 'X-Custom: repeater-e2e' -H 'Content-Type: application/json' -d '{"hello":"repeater","l1":{"l2":{"l3":{"deepKey":"deep-needle-42"}}}}'`
      );
    await page.getByTestId('http-repeater-import-confirm-btn').click();
    await expect(page.getByTestId('http-repeater-method-select')).toHaveValue('PATCH');

    // Disable second query param (skip=0) and verify URL reflects only env=lab and table headers stay properly sized
    await page.getByTestId('http-repeater-tab-params').click();
    const paramsHeaderWidths = await page
      .getByTestId('http-repeater-params-panel')
      .locator('thead th')
      .evaluateAll((ths) => ths.map((th) => th.getBoundingClientRect().width));
    expect(paramsHeaderWidths.length).toBe(4);
    expect(paramsHeaderWidths[1]).toBeGreaterThan(100);
    expect(paramsHeaderWidths[2]).toBeGreaterThan(120);
    await page.getByTestId('http-repeater-param-toggle-1').click();
    await expect(page.getByTestId('http-repeater-url-input')).toHaveValue(
      `http://127.0.0.1:${nodePort}/repeater-echo?env=lab`
    );

    const repeaterJsonPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/sites/${siteId}/http-repeater`) && r.request().method() === 'POST'
    );
    await page.getByTestId('http-repeater-send-btn').click();
    const repeaterJsonRes = await repeaterJsonPromise;
    expect(repeaterJsonRes.ok()).toBeTruthy();

    await expect(page.getByTestId('http-repeater-status-badge')).toContainText('200');
    await expect(page.getByTestId('http-repeater-json-tree')).toContainText('repeater');
    await expect(page.getByTestId('http-repeater-json-tree')).toContainText('Bearer e2e-tok-99');
    await expectNoOuterPageScrollbar(page);
    await expectInternalScrollContainer(page, 'http-repeater-history-scroll');

    const splitHandle = page.getByTestId('http-repeater-split-handle');
    await expect(splitHandle).toBeVisible();
    const beforeReqBox = await page.getByTestId('http-repeater-request-panel').boundingBox();
    await splitHandle.focus();
    await page.keyboard.press('ArrowDown');
    await expect
      .poll(
        async () =>
          (await page.getByTestId('http-repeater-request-panel').boundingBox())?.height ?? 0
      )
      .toBeGreaterThan(beforeReqBox?.height ?? 0);
    await splitHandle.dblclick();
    await expectNoOuterPageScrollbar(page);

    // Deep JSON tree (>3 levels): collapsed by default, auto-expands on deep search, expands/collapses all on explicit buttons
    await expect(page.getByTestId('http-repeater-json-tree')).not.toContainText('deep-needle-42');
    await page.getByTestId('http-repeater-resp-search').fill('deep-needle-42');
    await expect(page.getByTestId('http-repeater-json-tree')).toContainText('deep-needle-42');
    await page.getByTestId('http-repeater-resp-search').fill('');
    await expect(page.getByTestId('http-repeater-json-tree')).not.toContainText('deep-needle-42');
    await page.getByTestId('http-repeater-json-expand-all').click();
    await expect(page.getByTestId('http-repeater-json-tree')).toContainText('deep-needle-42');
    await page.getByTestId('http-repeater-json-collapse-all').click();
    await expect(page.getByTestId('http-repeater-json-tree')).not.toContainText('deep-needle-42');
    await page.getByTestId('http-repeater-json-expand-all').click();

    await setClipboardWriteFailure(page, true);
    await page.getByTestId('http-repeater-resp-body-copy-btn').click();
    await expect(page.getByTestId('toast-container')).toContainText(
      /Failed to copy|复制到剪贴板失败/
    );
    await setClipboardWriteFailure(page, false);

    await page.getByTestId('http-repeater-resp-tab-headers').click();
    await expect(page.getByTestId('http-repeater-resp-headers')).toContainText('X-Repeater-Echo');
    await expect(page.getByTestId('http-repeater-resp-headers')).toContainText('s1=a');
    await expect(page.getByTestId('http-repeater-resp-headers')).toContainText('s2=b');

    await page.getByTestId('http-repeater-resp-tab-raw').click();
    await expect(page.getByTestId('http-repeater-resp-raw')).toContainText('HTTP/1.1 200');
    await page.getByTestId('http-repeater-raw-request-btn').click();
    await expect(page.getByTestId('http-repeater-resp-raw')).toContainText(
      'PATCH /repeater-echo?env=lab HTTP/1.1'
    );

    // Rejecting unsupported methods in cURL and Burp imports shows error alert and preserves existing PATCH draft
    await page.getByTestId('http-repeater-import-btn').click();
    await expect(page.getByTestId('http-repeater-import-dialog')).toBeVisible();
    await page
      .getByTestId('http-repeater-import-textarea')
      .fill(`curl -X PROPFIND http://127.0.0.1:${nodePort}/repeater-echo`);
    await page.getByTestId('http-repeater-import-confirm-btn').click();
    await expect(page.getByTestId('http-repeater-import-error')).toContainText('PROPFIND');
    await expect(page.getByTestId('http-repeater-import-dialog')).toBeVisible();

    await page.getByTestId('import-mode-burp').click();
    await page
      .getByTestId('http-repeater-import-textarea')
      .fill(`TRACE /repeater-xml HTTP/1.1\nHost: 127.0.0.1:${nodePort}\n\n`);
    await page.getByTestId('http-repeater-import-confirm-btn').click();
    await expect(page.getByTestId('http-repeater-import-error')).toContainText('TRACE');
    await expect(page.getByTestId('http-repeater-import-dialog')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('http-repeater-import-dialog')).toBeHidden();
    await expect(page.getByTestId('http-repeater-method-select')).toHaveValue('PATCH');
    await expect(page.getByTestId('http-repeater-url-input')).toHaveValue(
      `http://127.0.0.1:${nodePort}/repeater-echo?env=lab`
    );

    // Import Burp Raw HTTP request targeting XML endpoint
    await page.getByTestId('http-repeater-import-btn').click();
    await page.getByTestId('import-mode-burp').click();
    await page
      .getByTestId('http-repeater-import-textarea')
      .fill(`GET /repeater-xml HTTP/1.1\nHost: 127.0.0.1:${nodePort}\nAccept: application/xml\n\n`);
    await page.getByTestId('http-repeater-import-confirm-btn').click();

    const repeaterXmlPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/sites/${siteId}/http-repeater`) && r.request().method() === 'POST'
    );
    await page.getByTestId('http-repeater-send-btn').click();
    expect((await repeaterXmlPromise).ok()).toBeTruthy();
    await page.getByTestId('http-repeater-resp-tab-body').click();
    await expect(page.getByTestId('http-repeater-resp-body')).toContainText('xml-ok');

    // History records both requests, supports keyword search, and restores on click
    await expect(page.getByTestId('http-repeater-history-item')).toHaveCount(2);
    await page.getByTestId('http-repeater-history-search').fill('repeater-xml');
    await expect(page.getByTestId('http-repeater-history-item')).toHaveCount(1);
    await page.getByTestId('http-repeater-history-search').fill('');
    await expect(page.getByTestId('http-repeater-history-item')).toHaveCount(2);
    await page.getByTestId('http-repeater-history-item').nth(1).locator('button').first().click();
    await expect(page.getByTestId('http-repeater-method-select')).toHaveValue('PATCH');
    await expect(page.getByTestId('http-repeater-url-input')).toHaveValue(
      `http://127.0.0.1:${nodePort}/repeater-echo?env=lab`
    );

    // Fail SQLite history append once -> new entry is explicitly marked session-only while persisted entries survive reload
    const historyApiUrl = `**/api/sites/${siteId}/http-repeater/history`;
    await page.route(historyApiUrl, async (route) => {
      if (route.request().method() === 'POST') {
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error_code: 'internal_error',
            error_message: 'history write failed',
          }),
        });
        return;
      }
      await route.continue();
    });
    const failedSaveSendPromise = page.waitForResponse(
      (r) =>
        r.url().endsWith(`/api/sites/${siteId}/http-repeater`) && r.request().method() === 'POST'
    );
    await page.getByTestId('http-repeater-send-btn').click();
    expect((await failedSaveSendPromise).ok()).toBeTruthy();
    await expect(page.getByTestId('http-repeater-history-item')).toHaveCount(3);
    await expect(page.getByTestId('http-repeater-history-memory-badge')).toHaveCount(1);
    await expect(page.getByTestId('http-repeater-history-persistence-summary')).toBeVisible();
    await page.unroute(historyApiUrl);

    // Reloading confirms only the 2 SQLite-persisted entries remain
    await page.reload();
    await page.getByTestId('site-nav-http-repeater').click();
    await expect(page.getByTestId('http-repeater-view')).toBeVisible();
    await expect(page.getByTestId('http-repeater-history-item')).toHaveCount(2);
    await expect(page.getByTestId('http-repeater-history-memory-badge')).toHaveCount(0);
    expect(
      await page.evaluate(() =>
        Object.keys(localStorage).filter(
          (key) => key.includes('http_repeater') && key.includes('history')
        )
      )
    ).toEqual([]);

    await expect(page.getByTestId('http-repeater-history-clear-btn')).toHaveCount(0);
    await expect(page.getByTestId('http-repeater-history-item')).toHaveCount(2);
    await expect(
      page.getByTestId('http-repeater-history-item').first().locator('button')
    ).toHaveCount(1);

    await page.getByTestId('focus-main-window-btn').click();
    await page.waitForURL(`${server.baseURL}/`);
    await expect(page.getByTestId('home-view')).toBeVisible();
  });
});

test.describe('Site Workbench E2E: Transport, Scroll Lock & Preferences', () => {
  test('native ws:// workbench auto-upgrades to WebSocket and hides stream upgrade/downgrade buttons', async ({
    page,
  }) => {
    const wsServer = await startHeadlessServer('noone-workbench-ws-srv-');
    let wsTarget: SpawnedNodeTarget | null = null;
    try {
      await page.goto(wsServer.baseURL);

      await openGenerator(page);
      await page.getByTestId('generator-profile-select').selectOption('nnep-ws-channel-v1');
      await selectWizardRuntime(page, 'nodejs');

      const previewPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      await page.getByTestId('builtin-generate-btn').click();
      const previewRes = await previewPromise;
      expect(previewRes.ok()).toBeTruthy();
      const previewBody = (await previewRes.json()) as { script: { content: string } };

      wsTarget = await startSpawnedNodeTarget(previewBody.script.content, {
        prefix: 'noone-workbench-ws-',
        installWebSocket: true,
      });

      await page.getByTestId('generator-pair-site-btn').click();
      await expect(page.getByTestId('create-site-modal')).toBeVisible();
      await page.getByTestId('create-site-name').fill('Workbench Native WS');
      await page.getByTestId('create-site-endpoint').fill(wsTarget.wsUrl);
      await page.getByTestId('create-site-test-btn').click();
      await expect(page.getByTestId('create-site-test-result')).toContainText(
        'Handshake succeeded',
        {
          timeout: 15_000,
        }
      );

      const createPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
      );
      await page.getByTestId('create-site-submit').click();
      const createRes = await createPromise;
      expect(createRes.status()).toBe(201);
      const wsSiteId = ((await createRes.json()) as { site: { id: string } }).site.id;

      await page.goto(`${wsServer.baseURL}/sites/${wsSiteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('site-header-stream-badge')).toHaveText('WebSocket');
      await page.getByTestId('site-connection-trigger').click();
      await expect(page.getByTestId(`site-cap-transport-${wsSiteId}`)).toHaveText('WebSocket');
      await expect(page.getByTestId('site-upgrade-transport-btn')).toHaveCount(0);
      await expect(page.getByTestId('site-downgrade-transport-btn')).toHaveCount(0);
      await page.keyboard.press('Escape');

      await page.getByTestId('site-nav-terminal').click();
      await expect(page.getByTestId('terminal-view')).toBeVisible();
      await page
        .getByTestId('terminal-view')
        .getByRole('button', { name: /id & uname/i })
        .click();
      await page.getByTestId('terminal-run-btn').click();
      await expect(page.getByTestId('terminal-transcript')).toContainText('uid=', {
        timeout: 15_000,
      });
    } finally {
      await wsTarget?.stop();
      await wsServer.stop();
    }
  });

  test('remembered stream upgrade automatically resumes after server restart and clears on downgrade', async ({
    page,
  }) => {
    const persistWsDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-workbench-stream-pref-'));
    let persistServer: HeadlessServerHandle | null = null;
    let streamTarget: SpawnedNodeTarget | null = null;
    try {
      persistServer = await startHeadlessServer('noone-stream-pref-', {
        workspaceDir: persistWsDir,
        keepWorkspaceOnStop: true,
      });

      await page.goto(persistServer.baseURL);
      await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

      await openGenerator(page);
      await selectWizardRuntime(page, 'nodejs');

      const previewPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      await page.getByTestId('builtin-generate-btn').click();
      const previewRes = await previewPromise;
      expect(previewRes.ok()).toBeTruthy();
      const previewBody = (await previewRes.json()) as { script: { content: string } };

      streamTarget = await startSpawnedNodeTarget(previewBody.script.content, {
        prefix: 'noone-workbench-stream-node-',
      });

      await page.getByTestId('generator-pair-site-btn').click();
      await expect(page.getByTestId('create-site-modal')).toBeVisible();
      await page.getByTestId('create-site-name').fill('Persisted Stream Node');
      await page.getByTestId('create-site-endpoint').fill(streamTarget.url);
      await page.getByTestId('create-site-test-btn').click();
      await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 15_000 });

      const createPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
      );
      await page.getByTestId('create-site-submit').click();
      const createRes = await createPromise;
      expect(createRes.status()).toBe(201);
      const siteId = ((await createRes.json()) as { site: { id: string } }).site.id;

      await page.goto(`${persistServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('site-header-stream-badge')).toHaveCount(0);
      await page.getByTestId('site-connection-trigger').click();
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('HTTP');
      await page.getByTestId('site-upgrade-transport-btn').click();
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('WebSocket', {
        timeout: 15_000,
      });
      await expect(page.getByTestId('site-downgrade-transport-btn')).toBeVisible();
      await expect(page.getByTestId('site-header-stream-badge')).toHaveText('WebSocket');

      await persistServer.stop();
      persistServer = await startHeadlessServer('noone-stream-pref-', {
        workspaceDir: persistWsDir,
        keepWorkspaceOnStop: true,
      });

      await page.goto(`${persistServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('site-header-stream-badge')).toHaveText('WebSocket');
      await page.getByTestId('site-connection-trigger').click();
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('WebSocket');
      await expect(page.getByTestId('site-downgrade-transport-btn')).toBeVisible();

      await page.getByTestId('site-downgrade-transport-btn').click();
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('HTTP', {
        timeout: 15_000,
      });
      await expect(page.getByTestId('site-upgrade-transport-btn')).toBeVisible();
      await expect(page.getByTestId('site-header-stream-badge')).toHaveCount(0);

      await persistServer.stop();
      persistServer = await startHeadlessServer('noone-stream-pref-', {
        workspaceDir: persistWsDir,
        keepWorkspaceOnStop: true,
      });

      await page.goto(`${persistServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });
      await expect(page.getByTestId('site-header-stream-badge')).toHaveCount(0);
      await page.getByTestId('site-connection-trigger').click();
      await expect(page.getByTestId(`site-cap-transport-${siteId}`)).toHaveText('HTTP');
      await expect(page.getByTestId('site-upgrade-transport-btn')).toBeVisible();
    } finally {
      if (persistServer) await persistServer.stop();
      await streamTarget?.stop();
      fs.rmSync(persistWsDir, { recursive: true, force: true });
    }
  });

  test('locked viewport internal scrollbars: portscan, procnet, and http repeater never spawn outer page scrollbar under overflow', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);

    const scrollServer = await startHeadlessServer('noone-scroll-lock-');
    const extraListeners: import('node:net').Server[] = [];
    let scrollTarget: SpawnedNodeTarget | null = null;

    try {
      const net = await import('node:net');
      const openPorts: number[] = [];
      for (let i = 0; i < 18; i++) {
        const srv = net.createServer((sock) => sock.destroy());
        await new Promise<void>((resolve, reject) => {
          srv.once('error', reject);
          srv.listen(0, '127.0.0.1', () => resolve());
        });
        const addr = srv.address();
        if (addr && typeof addr !== 'string') {
          openPorts.push(addr.port);
        }
        extraListeners.push(srv);
      }

      await page.setViewportSize({ width: 1280, height: 720 });
      await page.goto(scrollServer.baseURL);
      await expect(page.getByTestId('empty-sites-hint')).toBeVisible({ timeout: 15_000 });
      await openGenerator(page);
      await selectWizardRuntime(page, 'nodejs');
      const previewPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      await page.getByTestId('builtin-generate-btn').click();
      const previewRes = await previewPromise;
      expect(previewRes.ok()).toBeTruthy();
      const previewBody = (await previewRes.json()) as { script: { content: string } };
      scrollTarget = await startSpawnedNodeTarget(previewBody.script.content, {
        prefix: 'noone-scroll-node-',
        fallbackHandlerSource: `if (req.url && req.url.startsWith('/large-json')) {
    const items = Array.from({ length: 120 }, (_, idx) => ({ id: idx + 1, key: \`entry-\${idx + 1}\`, payload: 'x'.repeat(48) }));
    for (let i = 0; i < 24; i++) res.setHeader(\`X-Scroll-Header-\${i + 1}\`, \`value-\${i + 1}-\${'h'.repeat(24)}\`);
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ ok: true, count: items.length, items }));
    return;
  }
  res.writeHead(200);
  res.end('ok');`,
      });
      const nodePort = scrollTarget.port;

      await page.getByTestId('generator-pair-site-btn').click();
      await expect(page.getByTestId('create-site-modal')).toBeVisible();
      await page.getByTestId('create-site-name').fill('Scroll-Lock-Site');
      await page.getByTestId('create-site-endpoint').fill(scrollTarget.url);
      await page.getByTestId('create-site-test-btn').click();
      await expect(page.getByTestId('create-site-test-result')).toBeVisible({ timeout: 15_000 });
      const createPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
      );
      await page.getByTestId('create-site-submit').click();
      const createRes = await createPromise;
      expect(createRes.status()).toBe(201);
      const siteId = ((await createRes.json()) as { site: { id: string } }).site.id;

      await page.goto(`${scrollServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diagnostics-view')).toBeVisible({ timeout: 20_000 });

      const assertScrollableInside = async (locator: import('@playwright/test').Locator) => {
        const state = await locator.evaluate((el) => {
          const before = el.scrollTop;
          el.scrollTop = 120;
          const after = el.scrollTop;
          el.scrollTop = before;
          return {
            scrollHeight: el.scrollHeight,
            clientHeight: el.clientHeight,
            after,
            windowScrollY: window.scrollY,
          };
        });
        expect(state.scrollHeight).toBeGreaterThan(state.clientHeight);
        expect(state.after).toBeGreaterThan(0);
        expect(state.windowScrollY).toBe(0);
      };

      await page.getByTestId('site-nav-portscan').click();
      await expect(page.getByTestId('portscan-view')).toBeVisible();
      await page.getByTestId('portscan-ip-input').fill('127.0.0.1');
      await page.getByTestId('portscan-include-common').click();
      await page.getByTestId('portscan-ports-input').fill(openPorts.join(', '));
      await page.getByTestId('portscan-start-btn').click();
      await expect(page.getByTestId('portscan-open-count')).toHaveText(String(openPorts.length), {
        timeout: 15_000,
      });

      for (const vp of [
        { width: 1280, height: 720 },
        { width: 1024, height: 680 },
      ]) {
        await page.setViewportSize(vp);
        await expectNoOuterPageScrollbar(page);
        await expectInternalScrollContainer(page, 'portscan-results-scroll');
        await assertScrollableInside(page.getByTestId('portscan-results-scroll'));
        await assertVisibleBadgesUnclipped(page, `portscan-${vp.width}`);
      }

      await page.setViewportSize({ width: 1280, height: 720 });
      const procNetPromise = page.waitForResponse(
        (r) => r.url().endsWith(`/api/sites/${siteId}/procnet`) && r.request().method() === 'POST'
      );
      await page.getByTestId('site-nav-procnet').click();
      expect((await procNetPromise).ok()).toBeTruthy();
      const targetPid = scrollTarget.pid;
      expect(targetPid).toBeTruthy();
      const procSearch = page.getByTestId('procnet-proc-search');
      await procSearch.fill(String(targetPid));
      await expect(page.getByTestId(`procnet-proc-row-${targetPid}`)).toBeVisible({
        timeout: 15_000,
      });
      await page.getByTestId(`procnet-proc-link-${targetPid}`).click();
      await procSearch.fill('');
      await expect(page.getByTestId('procnet-selected-proc-card')).toBeVisible();

      for (const vp of [
        { width: 1280, height: 720 },
        { width: 1024, height: 680 },
      ]) {
        await page.setViewportSize(vp);
        await expectNoOuterPageScrollbar(page);
        if (vp.width >= 1280) {
          await expectInternalScrollContainer(page, 'procnet-proc-scroll');
          await expectInternalScrollContainer(page, 'procnet-port-scroll');
          await assertScrollableInside(page.getByTestId('procnet-proc-scroll'));
          await assertVisibleBadgesUnclipped(page, `procnet-split-${vp.width}`);
        } else {
          // Below 960px container width, ProcNetView switches to compact single-pane mode
          await page.getByTestId('procnet-layout-proc-btn').click();
          await expectNoOuterPageScrollbar(page);
          await expectInternalScrollContainer(page, 'procnet-proc-scroll');
          await assertScrollableInside(page.getByTestId('procnet-proc-scroll'));
          await assertVisibleBadgesUnclipped(page, `procnet-compact-proc-${vp.width}`);
          await page.getByTestId('procnet-layout-port-btn').click();
          await expectNoOuterPageScrollbar(page);
          await expectInternalScrollContainer(page, 'procnet-port-scroll');
          await assertVisibleBadgesUnclipped(page, `procnet-compact-port-${vp.width}`);
        }
      }

      // 3. HTTP Repeater: overflow in params, JSON tree, response headers, and raw response all stay internal
      await page.setViewportSize({ width: 1280, height: 720 });
      await page.getByTestId('site-nav-http-repeater').click();
      await expect(page.getByTestId('http-repeater-view')).toBeVisible();

      const queryStr = Array.from({ length: 14 }, (_, i) => `p${i + 1}=val${i + 1}`).join('&');
      await page
        .getByTestId('http-repeater-url-input')
        .fill(`http://127.0.0.1:${nodePort}/large-json?${queryStr}`);

      const sendPromise = page.waitForResponse(
        (r) =>
          r.url().endsWith(`/api/sites/${siteId}/http-repeater`) && r.request().method() === 'POST'
      );
      await page.getByTestId('http-repeater-send-btn').click();
      expect((await sendPromise).ok()).toBeTruthy();
      await expect(page.getByTestId('http-repeater-status-badge')).toContainText('200');
      await assertVisibleBadgesUnclipped(page, 'http-repeater-response');
      await page.getByTestId('http-repeater-json-expand-all').click();

      for (const vp of [
        { width: 1280, height: 720 },
        { width: 1024, height: 680 },
      ]) {
        await page.setViewportSize(vp);
        const clippedControls = await page.getByTestId('http-repeater-request-panel').evaluate(
          (panel, testIds) => {
            const panelRect = panel.getBoundingClientRect();
            return testIds.filter((testId) => {
              const element = panel.querySelector(`[data-testid="${testId}"]`);
              if (!element) return true;
              const rect = element.getBoundingClientRect();
              return (
                rect.left < panelRect.left - 1 ||
                rect.right > panelRect.right + 1 ||
                rect.width === 0
              );
            });
          },
          [
            'http-repeater-method-select',
            'http-repeater-url-input',
            'http-repeater-send-btn',
            'http-repeater-follow-redirects',
            'http-repeater-insecure-tls',
            'http-repeater-tab-params',
            'http-repeater-tab-headers',
            'http-repeater-tab-body',
            'http-repeater-tab-auth',
            'http-repeater-tab-req-raw',
            'http-repeater-add-param-btn',
          ]
        );
        expect(clippedControls).toEqual([]);
        await expectNoOuterPageScrollbar(page);
        await expectInternalScrollContainer(page, 'http-repeater-history-scroll');
        await expect(page.getByTestId('http-repeater-add-param-btn')).toBeVisible();
        await assertScrollableInside(
          page.getByTestId('http-repeater-params-panel').locator('.overflow-auto').first()
        );
        await assertScrollableInside(
          page.getByTestId('http-repeater-json-tree').locator('.overflow-auto').first()
        );

        await page.getByTestId('http-repeater-resp-tab-headers').click();
        await expectNoOuterPageScrollbar(page);
        await assertScrollableInside(
          page.getByTestId('http-repeater-resp-headers').locator('.overflow-auto').first()
        );

        await page.getByTestId('http-repeater-resp-tab-raw').click();
        await expectNoOuterPageScrollbar(page);
        await assertScrollableInside(page.getByTestId('http-repeater-resp-raw').locator('pre'));

        await page.getByTestId('http-repeater-resp-tab-body').click();
      }

      const diagnosticMessage = 'upstream plugin failed while decoding the response frame';
      await page.getByTestId('http-repeater-url-input').fill('https://t.cn');
      const failureApiUrl = `**/api/sites/${siteId}/http-repeater`;
      await page.route(failureApiUrl, async (route) => {
        if (route.request().method() !== 'POST') {
          await route.continue();
          return;
        }
        await route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({
            error_code: 'http_repeater_failed',
            error_message: diagnosticMessage,
          }),
        });
      });
      await page.setViewportSize({ width: 2000, height: 994 });
      await page.emulateMedia({ colorScheme: 'dark' });
      await page.getByTestId('http-repeater-send-btn').click();
      const errorHeading = page.getByText('Request Failed', { exact: true });
      await expect(errorHeading).toBeVisible();
      await expect(page.getByText('No response yet', { exact: true })).toHaveCount(0);
      const errorCard = page.getByTestId('connection-error-card');
      await expect(errorCard).toBeVisible();
      const errorLayout = await errorCard.evaluate((el) => {
        const rect = el.getBoundingClientRect();
        const hit = document.elementFromPoint(rect.left + rect.width / 2, rect.bottom - 2);
        return {
          clientHeight: el.clientHeight,
          scrollHeight: el.scrollHeight,
          bottom: rect.bottom,
          viewportHeight: window.innerHeight,
          occluded: hit !== el && !el.contains(hit),
        };
      });
      expect(errorLayout.scrollHeight).toBeLessThanOrEqual(errorLayout.clientHeight + 1);
      expect(errorLayout.bottom).toBeLessThanOrEqual(errorLayout.viewportHeight);
      expect(errorLayout.occluded).toBe(false);
      await expect(page.getByText(diagnosticMessage, { exact: false })).toBeVisible();
      for (const vp of [
        { width: 1280, height: 720 },
        { width: 1024, height: 680 },
      ]) {
        await page.setViewportSize(vp);
        await expectNoOuterPageScrollbar(page);
        const errorViewport = page
          .getByTestId('http-repeater-response-panel')
          .locator('[data-slot="scroll-area-viewport"]');
        const dimensions = await errorViewport.evaluate((el) => ({
          bottom: el.getBoundingClientRect().bottom,
          clientHeight: el.clientHeight,
          scrollHeight: el.scrollHeight,
          viewportHeight: window.innerHeight,
        }));
        expect(dimensions.bottom).toBeLessThanOrEqual(dimensions.viewportHeight + 1);
        if (dimensions.scrollHeight > dimensions.clientHeight) {
          await errorViewport.evaluate((el) => {
            el.scrollTop = el.scrollHeight;
          });
          await expect.poll(() => errorViewport.evaluate((el) => el.scrollTop)).toBeGreaterThan(0);
        }
      }
      await page.unroute(failureApiUrl);
      expect(consoleErrors).toHaveLength(1);
      expect(consoleErrors[0]).toContain('500');
      consoleErrors.length = 0;

      expect(consoleErrors).toEqual([]);
    } finally {
      for (const srv of extraListeners) {
        await new Promise<void>((resolve) => srv.close(() => resolve()));
      }
      await scrollTarget?.stop();
      await scrollServer.stop();
    }
  });

  test('persists site workbench tool preferences across exit and re-entry', async ({ page }) => {
    const consoleErrors = attachConsoleErrorCollector(page);

    const prefsServer = await startHeadlessServer('noone-prefs-persist-');
    let prefsTarget: SpawnedNodeTarget | null = null;

    try {
      await page.setViewportSize({ width: 1280, height: 800 });
      await page.goto(prefsServer.baseURL);
      await expect(page.getByTestId('empty-sites-hint')).toBeVisible({ timeout: 15_000 });
      await openGenerator(page);
      await selectWizardRuntime(page, 'nodejs');

      const previewPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
      );
      await page.getByTestId('builtin-generate-btn').click();
      const previewRes = await previewPromise;
      expect(previewRes.ok()).toBeTruthy();
      const previewBody = (await previewRes.json()) as { script: { content: string } };

      prefsTarget = await startSpawnedNodeTarget(previewBody.script.content, {
        prefix: 'noone-prefs-node-',
      });

      await page.getByTestId('generator-pair-site-btn').click();
      await expect(page.getByTestId('create-site-modal')).toBeVisible();
      await page.getByTestId('create-site-name').fill('Prefs-Persist-Site');
      await page.getByTestId('create-site-endpoint').fill(prefsTarget.url);
      await page.getByTestId('create-site-test-btn').click();
      await expect(page.getByTestId('create-site-test-result')).toBeVisible({
        timeout: 15_000,
      });

      const createSiteResPromise = page.waitForResponse(
        (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
      );
      await page.getByTestId('create-site-submit').click();
      const createSiteRes = await createSiteResPromise;
      expect(createSiteRes.ok()).toBeTruthy();
      const created = (await createSiteRes.json()) as { site: { id: string } };
      const siteId = created.site.id;

      const waitForPrefsPut = () =>
        page.waitForResponse(
          (r) =>
            r.url().endsWith(`/api/sites/${siteId}/preferences`) &&
            r.request().method() === 'PUT' &&
            r.ok()
        );

      await page.goto(`${prefsServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diag-tab-env')).toBeVisible({ timeout: 20_000 });

      // 1. Diagnostics detail tab
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('diag-tab-env').click();
        await saved;
      }

      // 2. Terminal: interpreter, encoding, timeout, wrap lines
      await page.getByTestId('site-nav-terminal').click();
      await expect(page.getByTestId('terminal-view')).toBeVisible({ timeout: 15_000 });
      await page.getByTestId('terminal-options-trigger').click();
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('terminal-interpreter-select').selectOption('bash');
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('terminal-encoding-select').selectOption('gbk');
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('terminal-timeout-25000').click();
        await saved;
      }
      await page.keyboard.press('Escape');
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('terminal-wrap-toggle').click();
        await saved;
      }
      await expect(page.getByTestId('terminal-wrap-toggle')).toHaveAttribute(
        'aria-pressed',
        'true'
      );

      // 3. File Manager: tree toggle, sort, order, page size
      await page.getByTestId('site-nav-files').click();
      await expect(page.getByTestId('fs-workbench')).toBeVisible({ timeout: 15_000 });
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('fs-tree-toggle').click();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('fs-sort-select').selectOption('size');
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('fs-order-desc').click();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('fs-pagesize-select').selectOption('100');
        await saved;
      }

      // 4. Port Scan: target IP, includeCommon, ports expr, timeout, concurrency (without scanning)
      await page.getByTestId('site-nav-portscan').click();
      await expect(page.getByTestId('portscan-view')).toBeVisible({ timeout: 15_000 });
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('portscan-include-common').click();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('portscan-ip-input').fill('10.10.0.8');
        await page.getByTestId('portscan-ip-input').blur();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('portscan-ports-input').fill('22, 80, 443');
        await page.getByTestId('portscan-ports-input').blur();
        await saved;
      }
      await page.getByTestId('portscan-options-btn').click();
      await expect(page.getByTestId('portscan-options-dialog')).toBeVisible();
      {
        const saved = waitForPrefsPut();
        await page.locator('#portscan-timeout').fill('1500');
        await page.locator('#portscan-conc').fill('24');
        await page.getByTestId('portscan-options-done-btn').click();
        await saved;
      }

      // 5. ProcNet: layout, only-with-ports filter, port state filter
      await page.getByTestId('site-nav-procnet').click();
      await expect(page.getByTestId('procnet-view')).toBeVisible({ timeout: 15_000 });
      await expect(page.getByTestId('procnet-layout-proc-btn')).toBeVisible({ timeout: 15_000 });
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('procnet-only-with-ports-btn').click();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('procnet-layout-proc-btn').click();
        await saved;
      }

      // 6. HTTP Repeater: timeout, follow redirects, insecure TLS, history panel toggle, req tab
      await page.getByTestId('site-nav-http-repeater').click();
      await expect(page.getByTestId('http-repeater-view')).toBeVisible({ timeout: 15_000 });
      {
        const saved = waitForPrefsPut();
        await page.locator('#repeater-timeout-ms').fill('15000');
        await page.locator('#repeater-timeout-ms').blur();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('http-repeater-follow-redirects').click();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('http-repeater-insecure-tls').click();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('http-repeater-history-toggle-btn').click();
        await saved;
      }
      {
        const saved = waitForPrefsPut();
        await page.getByTestId('http-repeater-tab-headers').click();
        await saved;
      }

      // Exit site workbench completely back to Control Hub, then re-enter site
      await page.goto(prefsServer.baseURL);
      await expect(page.getByText('Prefs-Persist-Site')).toBeVisible({ timeout: 15_000 });
      await page.goto(`${prefsServer.baseURL}/sites/${siteId}`);
      await expect(page.getByTestId('diag-tab-env')).toBeVisible({ timeout: 20_000 });

      // Verify Diagnostics tab persisted
      await expect(page.getByTestId('diag-tab-env')).toHaveAttribute('aria-selected', 'true');

      // Verify Terminal preferences persisted
      await page.getByTestId('site-nav-terminal').click();
      await expect(page.getByTestId('terminal-view')).toBeVisible({ timeout: 15_000 });
      await expect(page.getByTestId('terminal-wrap-toggle')).toHaveAttribute(
        'aria-pressed',
        'true'
      );
      await page.getByTestId('terminal-options-trigger').click();
      await expect(page.getByTestId('terminal-interpreter-select')).toHaveValue('bash');
      await expect(page.getByTestId('terminal-encoding-select')).toHaveValue('gbk');
      await expect(page.getByTestId('terminal-timeout-25000')).toHaveAttribute(
        'aria-checked',
        'true'
      );
      await page.keyboard.press('Escape');

      // Verify File Manager preferences persisted
      await page.getByTestId('site-nav-files').click();
      await expect(page.getByTestId('fs-workbench')).toBeVisible({ timeout: 15_000 });
      await expect(page.getByTestId('fs-file-tree')).toHaveCount(0);
      await expect(page.getByTestId('fs-sort-select')).toHaveValue('size');
      await expect(page.getByTestId('fs-order-desc')).toHaveAttribute('aria-checked', 'true');
      await expect(page.getByTestId('fs-pagesize-select')).toHaveValue('100');

      // Verify Port Scan preferences persisted
      await page.getByTestId('site-nav-portscan').click();
      await expect(page.getByTestId('portscan-view')).toBeVisible({ timeout: 15_000 });
      await expect(page.getByTestId('portscan-ip-input')).toHaveValue('10.10.0.8');
      await expect(page.getByTestId('portscan-ports-input')).toHaveValue('22, 80, 443');
      await expect(page.getByTestId('portscan-include-common')).toHaveAttribute(
        'aria-checked',
        'false'
      );
      await page.getByTestId('portscan-options-btn').click();
      await expect(page.locator('#portscan-timeout')).toHaveValue('1500');
      await expect(page.locator('#portscan-conc')).toHaveValue('24');
      await page.keyboard.press('Escape');

      // Verify ProcNet preferences persisted
      await page.getByTestId('site-nav-procnet').click();
      await expect(page.getByTestId('procnet-view')).toBeVisible({ timeout: 15_000 });
      await expect(page.getByTestId('procnet-layout-proc-btn')).toHaveAttribute(
        'aria-checked',
        'true'
      );
      await expect(page.getByTestId('procnet-port-panel')).toHaveCount(0);
      await expect(page.getByTestId('procnet-only-with-ports-btn')).toHaveAttribute(
        'aria-pressed',
        'true'
      );

      // Verify HTTP Repeater preferences persisted
      await page.getByTestId('site-nav-http-repeater').click();
      await expect(page.getByTestId('http-repeater-view')).toBeVisible({ timeout: 15_000 });
      await expect(page.locator('#repeater-timeout-ms')).toHaveValue('15000');
      await expect(page.getByTestId('http-repeater-follow-redirects')).toHaveAttribute(
        'aria-checked',
        'true'
      );
      await expect(page.getByTestId('http-repeater-insecure-tls')).toHaveAttribute(
        'aria-checked',
        'false'
      );
      await expect(page.getByTestId('http-repeater-history-panel')).toHaveCount(0);
      await expect(page.getByTestId('http-repeater-headers-panel')).toBeVisible();

      // Verify resetting Terminal options persists back to defaults across re-entry
      await page.getByTestId('site-nav-terminal').click();
      await expect(page.getByTestId('terminal-view')).toBeVisible({ timeout: 15_000 });
      await page.getByTestId('terminal-options-trigger').click();
      {
        const saved = waitForPrefsPut();
        await page
          .locator('[data-slot="popover-content"] button')
          .filter({ hasText: /^(Reset|重置)$/ })
          .click();
        await saved;
      }
      await page.keyboard.press('Escape');

      await page.goto(`${prefsServer.baseURL}/sites/${siteId}?tab=terminal`);
      await expect(page.getByTestId('terminal-view')).toBeVisible({ timeout: 20_000 });
      await page.getByTestId('terminal-options-trigger').click();
      await expect(page.getByTestId('terminal-interpreter-select')).toHaveValue('auto');
      await expect(page.getByTestId('terminal-encoding-select')).toHaveValue('auto');
      await expect(page.getByTestId('terminal-timeout-10000')).toHaveAttribute(
        'aria-checked',
        'true'
      );
      await page.keyboard.press('Escape');

      expect(consoleErrors).toEqual([]);
    } finally {
      await prefsTarget?.stop();
      await prefsServer.stop();
    }
  });
});
