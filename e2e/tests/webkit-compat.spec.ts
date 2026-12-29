import { expect, test, type Page } from '@playwright/test';
import fs from 'node:fs';
import path from 'node:path';

import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import { attachConsoleErrorCollector, openGenerator } from './helpers/siteWizard';

let server: HeadlessServerHandle | null = null;
let workspaceDir = '';
let baseURL = '';

interface SyntheticPointerStep {
  selector: string;
  kind: 'pointer' | 'mouse';
  type: 'pointerdown' | 'pointerup' | 'pointermove' | 'mousedown' | 'mouseup' | 'click';
  buttons: number;
  detail?: number;
  point?: { x: number; y: number } | 'top-left-offset';
}

async function dispatchSyntheticPointerSequence(
  page: Page,
  steps: SyntheticPointerStep[],
  listenSelector?: string
): Promise<{ clicks: number; lastDefaultPrevented: boolean }> {
  return page.evaluate(
    async ({ sequence, listenerTarget }) => {
      const targetEl = listenerTarget ? document.querySelector<HTMLElement>(listenerTarget) : null;
      let clicks = 0;
      const onClick = () => {
        clicks += 1;
      };
      targetEl?.addEventListener('click', onClick);

      let lastDefaultPrevented = false;
      for (const step of sequence) {
        const el = document.querySelector<HTMLElement>(step.selector);
        if (!el) throw new Error(`element not found: ${step.selector}`);
        const rect = el.getBoundingClientRect();
        let clientX = rect.left + rect.width / 2;
        let clientY = rect.top + rect.height / 2;
        if (step.point === 'top-left-offset') {
          clientX = rect.left + 20;
          clientY = rect.top + 10;
        } else if (step.point) {
          clientX = step.point.x;
          clientY = step.point.y;
        }
        const init: MouseEventInit = {
          bubbles: true,
          cancelable: true,
          button: 0,
          buttons: step.buttons,
          ...(step.detail !== undefined ? { detail: step.detail } : {}),
          clientX,
          clientY,
        };
        const event =
          step.kind === 'pointer'
            ? new PointerEvent(step.type, init)
            : new MouseEvent(step.type, init);
        el.dispatchEvent(event);
        lastDefaultPrevented = event.defaultPrevented;
      }

      await new Promise<void>((resolve) =>
        requestAnimationFrame(() => requestAnimationFrame(() => resolve()))
      );
      targetEl?.removeEventListener('click', onClick);
      return { clicks, lastDefaultPrevented };
    },
    { sequence: steps, listenerTarget: listenSelector }
  );
}

function invertedTapSteps(selector: string): SyntheticPointerStep[] {
  return [
    { selector, kind: 'pointer', type: 'pointerup', buttons: 0, detail: 0 },
    { selector, kind: 'mouse', type: 'mouseup', buttons: 0, detail: 0 },
    { selector, kind: 'pointer', type: 'pointerdown', buttons: 1, detail: 1 },
    { selector, kind: 'mouse', type: 'mousedown', buttons: 1, detail: 1 },
  ];
}

function droppedClickSteps(selector: string): SyntheticPointerStep[] {
  return [
    { selector, kind: 'pointer', type: 'pointerdown', buttons: 1, detail: 1 },
    { selector, kind: 'mouse', type: 'mousedown', buttons: 1, detail: 1 },
    { selector, kind: 'pointer', type: 'pointerup', buttons: 0, detail: 1 },
    { selector, kind: 'mouse', type: 'mouseup', buttons: 0, detail: 1 },
  ];
}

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
  const consoleErrors = attachConsoleErrorCollector(page);

  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();
  await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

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

  await page.getByTestId('quick-switcher-trigger').click();
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  const quickInput = page.getByTestId('quick-switcher-input');
  await expect(quickInput).toBeVisible();
  await expect(page.locator('#quick-switcher-option-action\\:new-site')).toHaveAttribute(
    'data-quick-active',
    'true'
  );
  const expectedArrowDownIds = [
    '#quick-switcher-option-action\\:generate-artifact',
    '#quick-switcher-option-group\\:default',
    '#quick-switcher-option-nav\\:home',
    '#quick-switcher-option-nav\\:generator',
    '#quick-switcher-option-nav\\:traffic-profiles',
    '#quick-switcher-option-nav\\:relay-pipelines',
    '#quick-switcher-option-nav\\:tunnel-proxies',
  ];
  for (const optionId of expectedArrowDownIds) {
    await quickInput.press('ArrowDown');
    await expect(page.locator(optionId)).toHaveAttribute('data-quick-active', 'true');
  }
  await quickInput.press('ArrowUp');
  await expect(page.locator('#quick-switcher-option-nav\\:relay-pipelines')).toHaveAttribute(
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

  await expect(page.getByTestId('footer-mcp-status')).toHaveCount(0);
  await page.getByTestId('nav-mcp').click();
  await expect(page.getByTestId('mcp-view')).toBeVisible();

  await page.getByTestId('group-select-default').click();
  await expect(page.getByTestId('sites-view')).toBeVisible();

  const appLogPath = path.join(workspaceDir, 'logs', 'app.log');
  expect(fs.existsSync(appLogPath)).toBe(true);
  expect(fs.readFileSync(appLogPath, 'utf8')).toContain('NoOne Desktop API listening');

  expect(consoleErrors).toEqual([]);
});

test('WKWebView global click recovery: header button inverted tap, dropped click, tab activation, and drag-off cancel', async ({
  page,
}) => {
  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();

  const quickSwitcherSel = '[data-testid="quick-switcher-trigger"]';
  const inverted = await dispatchSyntheticPointerSequence(
    page,
    invertedTapSteps(quickSwitcherSel),
    quickSwitcherSel
  );
  expect(inverted.clicks).toBe(1);
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);

  const dropped = await dispatchSyntheticPointerSequence(
    page,
    droppedClickSteps(quickSwitcherSel),
    quickSwitcherSel
  );
  expect(dropped.clicks).toBe(1);
  await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);

  await page.getByTestId('nav-traffic-profiles').click();
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await expect(page.getByTestId('traffic-profile-mode-json')).toBeVisible();
  const radioSel = '[data-testid="traffic-profile-mode-json"]';
  const radioTap = await dispatchSyntheticPointerSequence(
    page,
    invertedTapSteps(radioSel),
    radioSel
  );
  expect(radioTap.clicks).toBe(1);
  await expect(page.getByTestId('traffic-profile-mode-json')).toHaveAttribute(
    'aria-checked',
    'true'
  );

  const dragOff = await dispatchSyntheticPointerSequence(
    page,
    [
      { selector: quickSwitcherSel, kind: 'pointer', type: 'pointerdown', buttons: 1, detail: 1 },
      { selector: quickSwitcherSel, kind: 'mouse', type: 'mousedown', buttons: 1, detail: 1 },
      {
        selector: '[data-testid="nav-mcp"]',
        kind: 'pointer',
        type: 'pointerup',
        buttons: 0,
        detail: 1,
      },
      {
        selector: '[data-testid="nav-mcp"]',
        kind: 'mouse',
        type: 'mouseup',
        buttons: 0,
        detail: 1,
      },
    ],
    quickSwitcherSel
  );
  expect(dragOff.clicks).toBe(0);
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await expect(page.getByTestId('quick-switcher-modal')).toHaveCount(0);
});

test('WKWebView sidebar click recovery: inverted up->down tap, dropped click, missing pointerdown, and drag-off cancel', async ({
  page,
}) => {
  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();

  const mcpSel = '[data-testid="nav-mcp"]';
  const inverted = await dispatchSyntheticPointerSequence(page, invertedTapSteps(mcpSel), mcpSel);
  expect(inverted).toEqual({ clicks: 1, lastDefaultPrevented: true });
  await expect(page.getByTestId('mcp-view')).toBeVisible();
  await expect(page.getByTestId('nav-mcp')).toHaveAttribute('data-sidebar-nav-active', 'true');

  const localSel = '[data-testid="nav-local"]';
  const dropped = await dispatchSyntheticPointerSequence(
    page,
    droppedClickSteps(localSel),
    localSel
  );
  expect(dropped.clicks).toBe(1);
  await expect(page.getByTestId('nav-local')).toHaveAttribute('data-sidebar-nav-active', 'true');

  const tpSel = '[data-testid="nav-traffic-profiles"]';
  await dispatchSyntheticPointerSequence(page, [
    { selector: tpSel, kind: 'mouse', type: 'mousedown', buttons: 1, detail: 1 },
    { selector: tpSel, kind: 'pointer', type: 'pointerup', buttons: 0, detail: 1 },
    { selector: tpSel, kind: 'mouse', type: 'mouseup', buttons: 0, detail: 1 },
    { selector: tpSel, kind: 'mouse', type: 'click', buttons: 0, detail: 1 },
  ]);
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();

  const homeSel = '[data-testid="nav-home"]';
  await dispatchSyntheticPointerSequence(page, [
    {
      selector: mcpSel,
      kind: 'pointer',
      type: 'pointerdown',
      buttons: 1,
      detail: 1,
      point: 'top-left-offset',
    },
    {
      selector: homeSel,
      kind: 'pointer',
      type: 'pointermove',
      buttons: 1,
      point: 'top-left-offset',
    },
    {
      selector: homeSel,
      kind: 'pointer',
      type: 'pointerup',
      buttons: 0,
      detail: 1,
      point: 'top-left-offset',
    },
  ]);
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
  await expect(page.getByTestId('nav-traffic-profiles')).toHaveAttribute(
    'data-sidebar-nav-active',
    'true'
  );

  // External drag (pointerdown in main content, pointerup on nav-mcp) must not record an orphanUp.
  await dispatchSyntheticPointerSequence(page, [
    {
      selector: '[data-slot="sidebar-inset"]',
      kind: 'pointer',
      type: 'pointerdown',
      buttons: 1,
      detail: 1,
      point: { x: 500, y: 200 },
    },
    {
      selector: mcpSel,
      kind: 'pointer',
      type: 'pointerup',
      buttons: 0,
      detail: 0,
      point: 'top-left-offset',
    },
    {
      selector: mcpSel,
      kind: 'pointer',
      type: 'pointerdown',
      buttons: 1,
      detail: 1,
      point: 'top-left-offset',
    },
    {
      selector: homeSel,
      kind: 'pointer',
      type: 'pointermove',
      buttons: 1,
      point: 'top-left-offset',
    },
    {
      selector: homeSel,
      kind: 'pointer',
      type: 'pointerup',
      buttons: 0,
      detail: 1,
      point: 'top-left-offset',
    },
  ]);
  await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
});

test('Desktop surface drag guard: blocks unintended chrome/selection drag while preserving selectable data and site row drag', async ({
  page,
}) => {
  await page.goto(baseURL);
  await expect(page.getByTestId('home-view')).toBeVisible();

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
