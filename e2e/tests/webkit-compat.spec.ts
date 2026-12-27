import { test, expect } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';

import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import { openGenerator } from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;
let workspaceDir = '';
let baseURL = '';

test.beforeAll(async () => {
  server = await startHeadlessServer('noone-e2e-webkit-');
  baseURL = server.baseURL;
  workspaceDir = server.workspaceDir;
});

test.afterAll(async () => {
  await server?.stop();
  server = null;
});

test('Core UI & WKWebView/WebKit compatibility: navigation, modals, script preview, theme switcher, and persistent app.log', async ({
  page,
}) => {
  const consoleErrors: string[] = [];
  page.on('pageerror', (e) => consoleErrors.push(e.message));
  page.on('console', (m) => {
    if (m.type() === 'error') consoleErrors.push(m.text());
  });

  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();
  await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

  // 1. Open Create Site modal, verify runtime order & concise labels (no truncation), and close cleanly
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await expect(page.getByTestId('wizard-runtime-card-java')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  const runtimeLabelLocator = page.locator(
    '[data-testid^="wizard-runtime-card-"] span.font-heading'
  );
  const runtimeCardLabels = await runtimeLabelLocator.allTextContents();
  expect(runtimeCardLabels.map((s) => s.trim())).toEqual([
    'Java',
    '.NET',
    'Node.js',
    'PHP',
    'Classic ASP',
  ]);
  const truncatedRuntimeCards = await runtimeLabelLocator.evaluateAll((els) =>
    els.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent?.trim() || '')
  );
  expect(truncatedRuntimeCards).toEqual([]);
  await page.getByTestId('create-site-name').fill('WebKit Probe');
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('site-config-unsaved-modal')).toBeVisible();
  await page.getByTestId('site-config-discard-btn').click();
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

  // Verify standalone Generator view renders runtime version subtitles and copy/download artifact controls cleanly
  await openGenerator(page);
  await expect(page.getByTestId('wizard-runtime-card-java')).toBeVisible();
  const generatorRuntimeCards = await page
    .locator('[data-testid^="wizard-runtime-card-"]')
    .evaluateAll((cards) =>
      cards.map((card) => {
        const title = card.querySelector('span.font-heading');
        const desc = card.querySelector('p');
        return {
          title: title?.textContent?.trim() || '',
          desc: desc?.textContent?.trim() || '',
          truncated: title ? title.scrollWidth > title.clientWidth : false,
        };
      })
    );
  expect(generatorRuntimeCards).toEqual([
    { title: 'Java', desc: 'JDK 1.5+', truncated: false },
    { title: '.NET', desc: '.NET 3.5+', truncated: false },
    { title: 'Node.js', desc: 'Node 16+', truncated: false },
    { title: 'PHP', desc: 'PHP 5.3+', truncated: false },
    { title: 'Classic ASP', desc: 'JScript 5+', truncated: false },
  ]);
  await page.getByTestId('builtin-generate-btn').click();
  await expect(page.getByTestId('create-site-copy-script')).toBeVisible();
  await expect(page.getByTestId('create-site-download-script')).toBeVisible();

  // 2. Quick Switcher: keyboard navigation (ArrowDown/ArrowUp/Enter), mouse click selection, and Escape close
  await page.getByTestId('quick-switcher-trigger').click();
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  const quickInput = page.getByTestId('quick-switcher-input');
  await expect(quickInput).toBeVisible();
  await expect(page.locator('#quick-switcher-option-action\\:new-site')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  await quickInput.press('ArrowDown');
  await expect(page.locator('#quick-switcher-option-action\\:generate-artifact')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  await quickInput.press('ArrowDown');
  await expect(page.locator('#quick-switcher-option-group\\:default')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  await quickInput.press('ArrowDown');
  await expect(page.locator('#quick-switcher-option-nav\\:home')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  await quickInput.press('ArrowDown');
  await expect(page.locator('#quick-switcher-option-nav\\:generator')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  await quickInput.press('ArrowDown');
  await expect(page.locator('#quick-switcher-option-nav\\:traffic-profiles')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  await quickInput.press('ArrowDown');
  await expect(page.locator('#quick-switcher-option-nav\\:tunnel-proxies')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  await quickInput.press('ArrowUp');
  await expect(page.locator('#quick-switcher-option-nav\\:traffic-profiles')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  await quickInput.press('Enter');
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  await page.getByTestId('quick-switcher-trigger').click();
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  await page.locator('#quick-switcher-option-nav\\:mcp').click();
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);
  await expect(page.getByTestId('mcp-view')).toBeVisible();

  await page.getByTestId('quick-switcher-trigger').click();
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);

  // 3. Navigate through sidebar views (Traffic Profiles -> MCP Access -> Audit Log -> back to Default group)
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await expect(page.locator('[data-testid^="traffic-profile-card-"]').first()).toBeVisible();

  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();

  await page.getByTestId('nav-local').click();
  await expect(page.getByTestId('local-data-view')).toBeVisible();

  await page.getByTestId('nav-settings').click();
  await expect(page.getByTestId('settings-view')).toBeVisible();
  await expect(page.getByTestId('theme-switcher')).toBeVisible();
  await expect(page.getByTestId('locale-switcher')).toBeVisible();

  // Verify Chinese runtime cards render concise labels without truncation
  await page.getByTestId('locale-option-zh').click();
  await page.getByTestId('nav-home').click();
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  const zhRuntimeCards = await runtimeLabelLocator.evaluateAll((els) =>
    els.map((el) => ({
      text: el.textContent?.trim() || '',
      truncated: el.scrollWidth > el.clientWidth,
    }))
  );
  expect(zhRuntimeCards).toEqual([
    { text: 'Java', truncated: false },
    { text: '.NET', truncated: false },
    { text: 'Node.js', truncated: false },
    { text: 'PHP', truncated: false },
    { text: '经典ASP', truncated: false },
  ]);
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('create-site-modal')).toHaveCount(0);
  await page.getByTestId('nav-settings').click();
  await page.getByTestId('locale-option-system').click();

  // Clicking sidebar MCP Access item navigates back to MCP Access cleanly and footer-mcp-status is removed
  await expect(page.getByTestId('footer-mcp-status')).toHaveCount(0);
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();

  await page.getByTestId('group-select-default').click();
  await expect(page.getByTestId('sites-view')).toBeVisible();

  // 4. Verify persistent applog file was created inside workspace/logs/app.log
  const appLogPath = path.join(workspaceDir, 'logs', 'app.log');
  expect(fs.existsSync(appLogPath)).toBe(true);
  const logText = fs.readFileSync(appLogPath, 'utf8');
  expect(logText).toContain('NoOne Desktop API listening');

  expect(consoleErrors).toEqual([]);
});

test('WKWebView global click recovery: header button inverted tap, dropped click, tab activation, and drag-off cancel', async ({
  page,
}) => {
  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();

  // 1. Inverted up(detail=0) -> down(detail=1) on a header button
  const invertedClicks = await page.evaluate(async () => {
    const btn = document.querySelector<HTMLElement>('[data-testid="quick-switcher-trigger"]')!;
    let count = 0;
    const onClick = () => {
      count++;
    };
    btn.addEventListener('click', onClick);
    const r = btn.getBoundingClientRect();
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    btn.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 0,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mouseup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 0,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mousedown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    await new Promise((res) => setTimeout(res, 50));
    btn.removeEventListener('click', onClick);
    return count;
  });
  expect(invertedClicks).toBe(1);
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);

  // 2. Dropped native click after a normal pointerdown -> pointerup on the same header button
  const droppedClicks = await page.evaluate(async () => {
    const btn = document.querySelector<HTMLElement>('[data-testid="quick-switcher-trigger"]')!;
    let count = 0;
    const onClick = () => {
      count++;
    };
    btn.addEventListener('click', onClick);
    const r = btn.getBoundingClientRect();
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    btn.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mousedown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mouseup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
    btn.removeEventListener('click', onClick);
    return count;
  });
  expect(droppedClicks).toBe(1);
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);

  // 3. Inverted tap on a role=radio segmented control switches the editor mode once
  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await expect(page.getByTestId('traffic-profile-mode-json')).toBeVisible();
  const radioClicks = await page.evaluate(async () => {
    const btn = document.querySelector<HTMLElement>('[data-testid="traffic-profile-mode-json"]')!;
    let count = 0;
    const onClick = () => {
      count++;
    };
    btn.addEventListener('click', onClick);
    const r = btn.getBoundingClientRect();
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    btn.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 0,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mouseup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 0,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mousedown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    await new Promise((res) => setTimeout(res, 50));
    btn.removeEventListener('click', onClick);
    return count;
  });
  expect(radioClicks).toBe(1);
  await expect(page.getByTestId('traffic-profile-mode-json')).toHaveAttribute(
    'aria-checked',
    'true'
  );

  // 4. Pressing a header button and releasing over a nav button activates neither
  const dragOffClicks = await page.evaluate(async () => {
    const btn = document.querySelector<HTMLElement>('[data-testid="quick-switcher-trigger"]')!;
    const other = document.querySelector<HTMLElement>('[data-testid="nav-mcp"]')!;
    let count = 0;
    const onClick = () => {
      count++;
    };
    btn.addEventListener('click', onClick);
    const a = btn.getBoundingClientRect();
    const b = other.getBoundingClientRect();
    btn.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: a.left + a.width / 2,
        clientY: a.top + a.height / 2,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mousedown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: a.left + a.width / 2,
        clientY: a.top + a.height / 2,
      })
    );
    other.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: b.left + b.width / 2,
        clientY: b.top + b.height / 2,
      })
    );
    other.dispatchEvent(
      new MouseEvent('mouseup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: b.left + b.width / 2,
        clientY: b.top + b.height / 2,
      })
    );
    await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
    btn.removeEventListener('click', onClick);
    return count;
  });
  expect(dragOffClicks).toBe(0);
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);
});

test('WKWebView sidebar click recovery: inverted up->down tap, dropped click, missing pointerdown, and drag-off cancel', async ({
  page,
}) => {
  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();

  // 1. Inverted up(detail=0) -> down(detail=1) on nav-mcp (WKWebView NSTextInputContext race)
  const invertedClicks = await page.evaluate(async () => {
    const btn = document.querySelector<HTMLElement>('[data-testid="nav-mcp"]')!;
    let count = 0;
    const onClick = () => {
      count++;
    };
    btn.addEventListener('click', onClick);
    const r = btn.getBoundingClientRect();
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    btn.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 0,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mouseup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 0,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    const md = new MouseEvent('mousedown', {
      bubbles: true,
      cancelable: true,
      button: 0,
      buttons: 1,
      detail: 1,
      clientX: x,
      clientY: y,
    });
    btn.dispatchEvent(md);
    await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
    btn.removeEventListener('click', onClick);
    return { count, mousedownPrevented: md.defaultPrevented };
  });
  expect(invertedClicks).toEqual({ count: 1, mousedownPrevented: true });
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-sidebar-nav-active', 'true');

  // 2. Dropped native click after normal pointerdown -> pointerup on same nav row (nav-local)
  const droppedClicks = await page.evaluate(async () => {
    const btn = document.querySelector<HTMLElement>('[data-testid="nav-local"]')!;
    let count = 0;
    const onClick = () => {
      count++;
    };
    btn.addEventListener('click', onClick);
    const r = btn.getBoundingClientRect();
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    btn.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mousedown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mouseup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
    btn.removeEventListener('click', onClick);
    return count;
  });
  expect(droppedClicks).toBe(1);
  await expect(page.getByTestId('nav-local')).toHaveAttribute('data-sidebar-nav-active', 'true');

  // 3. Click where WebKit skips pointerdown and fires mousedown -> pointerup -> mouseup -> click
  await page.evaluate(async () => {
    const btn = document.querySelector<HTMLElement>('[data-testid="nav-traffic-profiles"]')!;
    const r = btn.getBoundingClientRect();
    const x = r.left + r.width / 2;
    const y = r.top + r.height / 2;
    btn.dispatchEvent(
      new MouseEvent('mousedown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('mouseup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    btn.dispatchEvent(
      new MouseEvent('click', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: x,
        clientY: y,
      })
    );
    await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
  });
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  // 4. Drag-off cancel must NOT activate target nav item
  await page.evaluate(async () => {
    const mcp = document.querySelector<HTMLElement>('[data-testid="nav-mcp"]')!;
    const sites = document.querySelector<HTMLElement>('[data-testid="nav-home"]')!;
    const mr = mcp.getBoundingClientRect();
    const sr = sites.getBoundingClientRect();
    mcp.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: mr.left + 20,
        clientY: mr.top + 10,
      })
    );
    sites.dispatchEvent(
      new PointerEvent('pointermove', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        clientX: sr.left + 20,
        clientY: sr.top + 10,
      })
    );
    sites.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: sr.left + 20,
        clientY: sr.top + 10,
      })
    );
    await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
  });
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await expect(page.getByTestId('nav-traffic-profiles')).toHaveAttribute(
    'data-sidebar-nav-active',
    'true'
  );

  // 5. External drag (pointerdown in main content, pointerup on nav-mcp) must NOT record an orphanUp
  await page.evaluate(async () => {
    const main = document.querySelector<HTMLElement>('[data-slot="sidebar-inset"]')!;
    const mcp = document.querySelector<HTMLElement>('[data-testid="nav-mcp"]')!;
    const sites = document.querySelector<HTMLElement>('[data-testid="nav-home"]')!;
    const mr = mcp.getBoundingClientRect();
    const sr = sites.getBoundingClientRect();
    main.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: 500,
        clientY: 200,
      })
    );
    mcp.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 0,
        clientX: mr.left + 20,
        clientY: mr.top + 10,
      })
    );
    // Immediately press down on nav-mcp and drag off: must NOT falsely trigger inverted recovery
    mcp.dispatchEvent(
      new PointerEvent('pointerdown', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        detail: 1,
        clientX: mr.left + 20,
        clientY: mr.top + 10,
      })
    );
    sites.dispatchEvent(
      new PointerEvent('pointermove', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 1,
        clientX: sr.left + 20,
        clientY: sr.top + 10,
      })
    );
    sites.dispatchEvent(
      new PointerEvent('pointerup', {
        bubbles: true,
        cancelable: true,
        button: 0,
        buttons: 0,
        detail: 1,
        clientX: sr.left + 20,
        clientY: sr.top + 10,
      })
    );
    await new Promise((res) => requestAnimationFrame(() => requestAnimationFrame(res)));
  });
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
});

test('Desktop surface drag guard: blocks unintended chrome/selection drag while preserving selectable data and site row drag', async ({
  page,
}) => {
  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();

  // 1. Verify root chrome disables accidental selection and overscroll, while inputs & code remain selectable
  const surfaceStyles = await page.evaluate(() => {
    const bodyStyle = getComputedStyle(document.body);
    const bodySelect = bodyStyle.userSelect || bodyStyle.webkitUserSelect;
    const probeInput = document.createElement('input');
    const probePre = document.createElement('pre');
    document.body.append(probeInput, probePre);
    const inputStyle = getComputedStyle(probeInput);
    const preStyle = getComputedStyle(probePre);
    const inputSelect = inputStyle.userSelect || inputStyle.webkitUserSelect;
    const preSelect = preStyle.userSelect || preStyle.webkitUserSelect;
    probeInput.remove();
    probePre.remove();
    return {
      bodySelect,
      overscroll: bodyStyle.overscrollBehavior,
      inputSelect,
      preSelect,
    };
  });
  expect(surfaceStyles).toEqual({
    bodySelect: 'none',
    overscroll: 'none',
    inputSelect: 'text',
    preSelect: 'text',
  });

  // 2. Native dragstart on UI chrome, links, and selectable pre text must be prevented
  const guardResults = await page.evaluate(() => {
    const dispatchDragStart = (el: Node) => {
      const event = new Event('dragstart', { bubbles: true, cancelable: true });
      el.dispatchEvent(event);
      return event.defaultPrevented;
    };

    const mainInset = document.querySelector<HTMLElement>('[data-slot="sidebar-inset"]')!;
    const headerTitle = document.querySelector<HTMLElement>('[data-testid="hub-page-title"]')!;

    const probeLink = document.createElement('a');
    probeLink.href = 'https://example.com';
    probeLink.textContent = 'External';
    const probePre = document.createElement('pre');
    const preText = document.createTextNode('selectable output');
    probePre.appendChild(preText);

    const probeDraggableRow = document.createElement('div');
    probeDraggableRow.setAttribute('draggable', 'true');
    const rowCell = document.createElement('span');
    rowCell.textContent = 'Site row cell';
    const rowButton = document.createElement('button');
    rowButton.type = 'button';
    rowButton.textContent = 'Enter';
    probeDraggableRow.append(rowCell, rowButton);

    document.body.append(probeLink, probePre, probeDraggableRow);
    const results = {
      mainChromeBlocked: dispatchDragStart(mainInset),
      headerTitleBlocked: dispatchDragStart(headerTitle),
      linkBlocked: dispatchDragStart(probeLink),
      preTextBlocked: dispatchDragStart(preText),
      draggableCellAllowed: !dispatchDragStart(rowCell),
      draggableInnerButtonBlocked: dispatchDragStart(rowButton),
    };
    probeLink.remove();
    probePre.remove();
    probeDraggableRow.remove();
    return results;
  });

  expect(guardResults).toEqual({
    mainChromeBlocked: true,
    headerTitleBlocked: true,
    linkBlocked: true,
    preTextBlocked: true,
    draggableCellAllowed: true,
    draggableInnerButtonBlocked: true,
  });
});
