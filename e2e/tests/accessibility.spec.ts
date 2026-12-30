import { AxeBuilder } from '@axe-core/playwright';
import { expect, test, type Page } from '@playwright/test';

import {
  createSessionClient,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';

const GUARDED_AXE_RULES = [
  'button-name',
  'aria-allowed-attr',
  'aria-required-children',
  'aria-required-parent',
  'aria-roles',
  'aria-valid-attr',
  'aria-valid-attr-value',
  'nested-interactive',
];

async function expectNoAriaViolations(page: Page, contextLabel: string): Promise<void> {
  const results = await new AxeBuilder({ page }).withRules(GUARDED_AXE_RULES).analyze();
  const severe = results.violations.filter(
    (v) => v.impact === 'critical' || v.impact === 'serious' || GUARDED_AXE_RULES.includes(v.id)
  );
  expect(
    severe.map((v) => ({
      id: v.id,
      impact: v.impact,
      help: v.help,
      nodes: v.nodes.map((n) => n.html),
    })),
    `Expected zero ARIA / button-name / nested-interactive violations in ${contextLabel}`
  ).toEqual([]);
}

test.describe('Accessibility (WCAG 2.2 ARIA Primitives & Axe Regression)', () => {
  let server: HeadlessServerHandle;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-a11y-');
  });

  test.afterEach(async () => {
    if (server) {
      await server.stop();
    }
  });

  test('all hub views pass axe ARIA checks in light and dark themes', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    const hubViews: Array<{ navTestId: string; viewTestId: string; name: string }> = [
      { navTestId: 'nav-home', viewTestId: 'home-view', name: 'home' },
      { navTestId: 'nav-generator', viewTestId: 'generator-view', name: 'generator' },
      {
        navTestId: 'nav-traffic-profiles',
        viewTestId: 'traffic-profiles-view',
        name: 'traffic-profiles',
      },
      {
        navTestId: 'nav-relay-pipelines',
        viewTestId: 'relay-pipelines-view',
        name: 'relay-pipelines',
      },
      {
        navTestId: 'nav-tunnel-proxies',
        viewTestId: 'tunnel-proxies-view',
        name: 'tunnel-proxies',
      },
      { navTestId: 'nav-mcp', viewTestId: 'mcp-view', name: 'mcp' },
      { navTestId: 'nav-local', viewTestId: 'local-data-view', name: 'local' },
      { navTestId: 'nav-settings', viewTestId: 'settings-view', name: 'settings' },
    ];

    for (const theme of ['light', 'dark'] as const) {
      await page.getByTestId('nav-settings').click();
      await expect(page.getByTestId('settings-view')).toBeVisible();
      await page.getByTestId(`theme-option-${theme}`).click();
      if (theme === 'dark') {
        await expect(page.locator('html')).toHaveClass(/dark/);
      } else {
        await expect(page.locator('html')).not.toHaveClass(/dark/);
      }

      for (const view of hubViews) {
        await page.getByTestId(view.navTestId).click();
        await expect(page.getByTestId(view.viewTestId)).toBeVisible();
        await expectNoAriaViolations(page, `${view.name}:${theme}`);
      }
    }
  });

  test('Local Data combobox trigger and clear controls expose localized aria-labels', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await page.getByTestId('nav-local').click();
    await expect(page.getByTestId('local-data-view')).toBeVisible();

    const trigger = page.locator('button[aria-label="Toggle options"]').first();
    await expect(trigger).toBeVisible();
    await expect(trigger).toHaveAttribute('aria-label', 'Toggle options');
    await expectNoAriaViolations(page, 'local-data:combobox-closed');

    // Open combobox and select the first option so ComboboxClear renders
    await trigger.click();
    const firstOption = page.locator('[data-slot="combobox-item"]').first();
    if ((await firstOption.count()) > 0) {
      await firstOption.click();
      const clearBtn = page.locator('button[aria-label="Clear selection"]').first();
      if ((await clearBtn.count()) > 0) {
        await expect(clearBtn).toHaveAttribute('aria-label', 'Clear selection');
      }
    }
    await expectNoAriaViolations(page, 'local-data:combobox-active');
  });

  test('Settings custom accent picker is decoupled from role=radio and supports keyboard navigation', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await page.getByTestId('nav-settings').click();
    await expect(page.getByTestId('settings-view')).toBeVisible();

    const accentGroup = page.getByTestId('appearance-accent-group');
    const customBtn = page.getByTestId('accent-option-custom');
    await expect(accentGroup).toHaveAttribute('role', 'radiogroup');
    await expect(accentGroup.locator('[data-testid="accent-option-custom"]')).toHaveCount(0);
    await expect(customBtn).not.toHaveAttribute('role', 'radio');
    await expect(customBtn).toHaveAttribute('aria-pressed', 'false');
    await expect(customBtn).toHaveAttribute('aria-expanded', 'false');

    // Keyboard navigation moves from the last preset radio to the sibling custom button and back
    const lastPreset = accentGroup.locator('button[role="radio"]').last();
    await lastPreset.focus();
    await page.keyboard.press('ArrowRight');
    await expect(customBtn).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(lastPreset).toBeFocused();

    // Open custom color popover and audit
    await customBtn.click();
    await expect(page.getByTestId('accent-color-popover')).toBeVisible();
    await expect(customBtn).toHaveAttribute('aria-expanded', 'true');
    await expectNoAriaViolations(page, 'settings:custom-accent-popover');

    await page.getByTestId('accent-custom-hex-input').fill('#2563eb');
    await page.getByTestId('accent-custom-apply-btn').click();
    await expect(page.getByTestId('accent-color-popover')).toHaveCount(0);
    await expect(customBtn).toHaveAttribute('aria-pressed', 'true');
    await expectNoAriaViolations(page, 'settings:custom-accent-selected');
  });

  test('QuickSwitcher uses semantic role=group rows without nested buttons in role=option', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    // Seed a site via the Create Site modal so site rows with sibling subtool buttons render in QuickSwitcher
    const createBtn = page
      .getByTestId('open-create-site-btn')
      .or(page.getByTestId('onboarding-create-site-btn'));
    await createBtn.first().click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('A11y Demo Site');
    await page.getByTestId('create-site-endpoint').fill('http://127.0.0.1:1/demo.php');
    const createRespPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createResp = await createRespPromise;
    expect(createResp.ok()).toBeTruthy();
    await expect(page.getByTestId('create-site-modal')).toBeHidden();

    await page.getByTestId('quick-switcher-trigger').click();
    const modal = page.getByTestId('quick-switcher-modal');
    await expect(modal).toBeVisible();

    // Zero invalid listbox/option containers or nested buttons
    await expect(modal.locator('[role="listbox"]')).toHaveCount(0);
    await expect(modal.locator('[role="option"]')).toHaveCount(0);
    await expect(modal.locator('button button')).toHaveCount(0);
    await expect(modal.locator('[role="group"]').first()).toBeVisible();
    await expectNoAriaViolations(page, 'quick-switcher:open');

    // Keyboard navigation and search filtering remain functional
    const input = page.getByTestId('quick-switcher-input');
    await input.fill('MCP');
    await expect(page.locator('#quick-switcher-option-nav\\:mcp')).toHaveAttribute(
      'data-quick-active',
      'true'
    );
    await input.press('Enter');
    await expect(modal).toHaveCount(0);
    await expect(page.getByTestId('mcp-view')).toBeVisible();
  });

  test('Generator history rows have zero nested interactive controls and pass axe', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await page.getByTestId('nav-generator').click();
    await expect(page.getByTestId('generator-view')).toBeVisible();

    await page.getByTestId('builtin-generate-btn').click();
    await expect(page.getByTestId('create-site-copy-script')).toBeVisible();

    await page.getByTestId('generator-history-toggle-btn').click();
    const historyPanel = page.getByTestId('generator-history-panel');
    await expect(historyPanel).toBeVisible();

    // Verify primary history item is a native button with no nested buttons inside
    const firstHistoryItem = historyPanel
      .locator('[data-testid^="generator-history-item-"]')
      .first();
    await expect(firstHistoryItem).toBeVisible();
    const tagName = await firstHistoryItem.evaluate((el) => el.tagName.toLowerCase());
    expect(tagName).toBe('button');
    await expect(historyPanel.locator('[role="button"] button')).toHaveCount(0);
    await expect(historyPanel.locator('button button')).toHaveCount(0);
    await expectNoAriaViolations(page, 'generator:history-open');
  });

  test('MCP disclosure toggles expose accurate aria-expanded and aria-controls states', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    await page.getByTestId('nav-mcp').click();
    await expect(page.getByTestId('mcp-view')).toBeVisible();

    const templateBtn = page.getByTestId('mcp-template-toggle-btn');
    await expect(templateBtn).toHaveAttribute('aria-expanded', 'false');
    await expect(templateBtn).toHaveAttribute('aria-controls', 'mcp-client-template-panel');
    await templateBtn.click();
    await expect(templateBtn).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator('#mcp-client-template-panel')).toBeVisible();

    const toolsBtn = page.getByTestId('mcp-tools-catalog-toggle');
    await expect(toolsBtn).toHaveAttribute('aria-expanded', 'false');
    await expect(toolsBtn).toHaveAttribute('aria-controls', 'mcp-tools-catalog');
    await toolsBtn.click();
    await expect(toolsBtn).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator('#mcp-tools-catalog')).toBeVisible();

    await expectNoAriaViolations(page, 'mcp:disclosures-expanded');
  });

  test('document scroll-padding-top keeps Shift+Tab focus clear of sticky shell header on hub routes', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 520 });
    await page.goto(`${server.baseURL}/tunnel-proxies`);
    await expect(page.getByTestId('tunnel-proxies-view')).toBeVisible();

    const htmlScrollPaddingTop = await page.evaluate(
      () => window.getComputedStyle(document.documentElement).scrollPaddingTop
    );
    expect(htmlScrollPaddingTop).toBe('56px');

    const routes: Array<{ path: string; viewTestId: string }> = [
      { path: '/tunnel-proxies', viewTestId: 'tunnel-proxies-view' },
      { path: '/?tab=mcp', viewTestId: 'mcp-view' },
      { path: '/?tab=local', viewTestId: 'local-data-view' },
    ];

    for (const route of routes) {
      await page.goto(`${server.baseURL}${route.path}`);
      await expect(page.getByTestId(route.viewTestId)).toBeVisible();

      // Scroll to the bottom and focus the last visible focusable control inside <main>
      const focusedLast = await page.evaluate(() => {
        window.scrollTo(0, document.documentElement.scrollHeight);
        const main = document.querySelector('main');
        if (!main) return false;
        const focusables = Array.from(
          main.querySelectorAll<HTMLElement>(
            'button:not([disabled]), a[href], input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])'
          )
        ).filter((el) => {
          const rect = el.getBoundingClientRect();
          return rect.width > 0 && rect.height > 0;
        });
        const last = focusables.at(-1);
        if (!last) return false;
        last.focus();
        return true;
      });
      expect(focusedLast, `Expected focusable controls in ${route.path}`).toBe(true);

      // Step backward through <main> with Shift+Tab and assert no focused control is obscured by the sticky header
      let checkedCount = 0;
      for (let step = 0; step < 30; step++) {
        await page.keyboard.press('Shift+Tab');
        const insideMain = await page.evaluate(() => {
          const active = document.activeElement as HTMLElement | null;
          const main = document.querySelector('main');
          const header = document.querySelector('header');
          return Boolean(
            active && main && header && main.contains(active) && !header.contains(active)
          );
        });
        if (!insideMain) {
          break;
        }
        checkedCount++;
        await expect
          .poll(
            async () =>
              page.evaluate(() => {
                const active = document.activeElement as HTMLElement | null;
                const header = document.querySelector('header');
                if (!active || !header) return -999;
                return active.getBoundingClientRect().top - header.getBoundingClientRect().bottom;
              }),
            {
              timeout: 3_000,
              message: `Focused element inside <main> on ${route.path} remained obscured by sticky header`,
            }
          )
          .toBeGreaterThanOrEqual(-0.5);
      }
      expect(
        checkedCount,
        `Expected to traverse controls inside <main> on ${route.path}`
      ).toBeGreaterThan(0);
    }
  });

  test('sticky TableHeader scroll viewports apply token-driven scroll-padding-top and prevent Shift+Tab occlusion', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 720 });
    await page.goto(server.baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    // Verify CSS token rules on default, compact, h-8, and overridden sticky-table ScrollArea viewports,
    // and confirm reverse Shift+Tab inside a scrolled sticky table keeps focused controls below TableHeader.
    const result = await page.evaluate(() => {
      const host = document.createElement('div');
      host.id = 'a11y-sticky-table-probe';
      host.style.cssText =
        'position:fixed;inset:80px;z-index:9999;background:var(--background);display:flex;gap:16px;';

      const makeTableScroll = (
        id: string,
        opts: { density: 'default' | 'compact'; headClass?: string; overrideVar?: string }
      ) => {
        const scrollArea = document.createElement('div');
        scrollArea.setAttribute('data-slot', 'scroll-area');
        scrollArea.style.cssText =
          'display:flex;flex-direction:column;height:220px;width:280px;overflow:hidden;';

        const viewport = document.createElement('div');
        viewport.id = id;
        viewport.setAttribute('data-slot', 'scroll-area-viewport');
        viewport.className = 'noone-scroll-viewport overflow-auto flex-1 min-h-0';
        if (opts.overrideVar) {
          viewport.style.setProperty('--table-scroll-padding-top', opts.overrideVar);
        }

        const container = document.createElement('div');
        container.setAttribute('data-slot', 'table-container');
        container.className = 'relative w-full overflow-visible';

        const table = document.createElement('table');
        table.setAttribute('data-slot', 'table');
        table.setAttribute('data-density', opts.density);
        table.className = 'w-full';

        const thead = document.createElement('thead');
        thead.setAttribute('data-slot', 'table-header');
        thead.setAttribute('data-sticky', 'true');
        thead.className = 'sticky top-0 z-10 bg-card';
        const headerRow = document.createElement('tr');
        const th = document.createElement('th');
        th.setAttribute('data-slot', 'table-head');
        th.className = opts.headClass ?? (opts.density === 'compact' ? 'h-8' : 'h-10');
        th.textContent = 'Column';
        headerRow.appendChild(th);
        thead.appendChild(headerRow);

        const tbody = document.createElement('tbody');
        for (let i = 0; i < 20; i++) {
          const tr = document.createElement('tr');
          const td = document.createElement('td');
          const btn = document.createElement('button');
          btn.type = 'button';
          btn.id = `${id}-row-${i}`;
          btn.textContent = `Row ${i}`;
          btn.style.height = '28px';
          td.appendChild(btn);
          tr.appendChild(td);
          tbody.appendChild(tr);
        }

        table.appendChild(thead);
        table.appendChild(tbody);
        container.appendChild(table);
        viewport.appendChild(container);
        scrollArea.appendChild(viewport);
        return scrollArea;
      };

      host.appendChild(makeTableScroll('probe-default', { density: 'default' }));
      host.appendChild(makeTableScroll('probe-compact', { density: 'compact' }));
      host.appendChild(makeTableScroll('probe-h8', { density: 'default', headClass: 'h-8' }));
      host.appendChild(
        makeTableScroll('probe-override', {
          density: 'compact',
          headClass: 'h-auto',
          overrideVar: 'calc(var(--sp-12) + var(--sp-2))',
        })
      );
      document.body.appendChild(host);

      const getSpt = (id: string) =>
        window.getComputedStyle(document.getElementById(id)!).scrollPaddingTop;

      const defaultViewport = document.getElementById('probe-default')!;
      defaultViewport.scrollTop = defaultViewport.scrollHeight;
      document.getElementById('probe-default-row-19')!.focus();

      return {
        defaultSpt: getSpt('probe-default'),
        compactSpt: getSpt('probe-compact'),
        h8Spt: getSpt('probe-h8'),
        overrideSpt: getSpt('probe-override'),
      };
    });

    expect(result.defaultSpt).toBe('48px');
    expect(result.compactSpt).toBe('40px');
    expect(result.h8Spt).toBe('40px');
    expect(result.overrideSpt).toBe('56px');

    // Reverse-tab from the bottom row to the top row and ensure every focused row button stays below the sticky TableHeader
    for (let step = 0; step < 19; step++) {
      const expectedId = `probe-default-row-${18 - step}`;
      await page.keyboard.press('Shift+Tab');
      await expect
        .poll(
          async () =>
            page.evaluate((wantId) => {
              const active = document.activeElement as HTMLElement | null;
              const thead = document.querySelector('#probe-default [data-slot="table-header"]')!;
              if (!active || active.id !== wantId) {
                return -999;
              }
              return active.getBoundingClientRect().top - thead.getBoundingClientRect().bottom;
            }, expectedId),
          {
            timeout: 3_000,
            message: `Focused table row control ${expectedId} remained obscured by sticky TableHeader`,
          }
        )
        .toBeGreaterThanOrEqual(-0.5);
    }

    await page.evaluate(() => {
      document.getElementById('a11y-sticky-table-probe')?.remove();
    });
  });

  test('focusable controls avoid outline-color transition flashes and preserve forced-colors outlines', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    const client = await createSessionClient(server.baseURL);
    const seedRes = await client.json('POST', '/api/sites', {
      name: 'Focus Audit Site',
      endpoint: 'http://127.0.0.1:1/focus.php',
      runtime: 'php',
    });
    expect(seedRes.ok).toBe(true);

    await page.goto(server.baseURL);
    const searchInput = page.getByTestId('sites-search-input');
    await expect(searchInput).toBeVisible();

    const probeFocus = async (selector: string, observedSelector = selector) =>
      page.evaluate(
        async ({ sel, obsSel }) => {
          const el = document.querySelector<HTMLElement>(sel);
          const obs = document.querySelector<HTMLElement>(obsSel);
          if (!el || !obs) {
            throw new Error(`Missing element for probe: sel=${sel} obs=${obsSel}`);
          }
          el.blur();
          await new Promise<void>((resolve) =>
            requestAnimationFrame(() => requestAnimationFrame(() => resolve()))
          );
          const beforeOutlineStyle = window.getComputedStyle(obs).outlineStyle;
          el.focus();
          const cs = window.getComputedStyle(obs);
          const outlineStyle = cs.outlineStyle;
          const outlineWidth = cs.outlineWidth;
          const outlineColor = cs.outlineColor;
          const animations = obs.getAnimations();
          const transitionProps = animations
            .filter((anim): anim is CSSTransition => 'transitionProperty' in anim)
            .map((anim) => anim.transitionProperty);
          const focusVisible = el.matches(':focus-visible');
          await Promise.all(animations.map((anim) => anim.finished.catch(() => undefined)));
          const settledBoxShadow = window.getComputedStyle(obs).boxShadow;
          el.blur();
          return {
            focusVisible,
            beforeOutlineStyle,
            outlineStyle,
            outlineWidth,
            outlineColor,
            boxShadow: settledBoxShadow,
            transitionProps,
          };
        },
        { sel: selector, obsSel: observedSelector }
      );

    // Switch input modality to keyboard so programmatic focus triggers :focus-visible across engines.
    await page.keyboard.press('Tab');

    for (const [label, sel, obsSel] of [
      [
        'InputGroup (homepage search)',
        '[data-testid="sites-search-input"]',
        '[data-slot="input-group"]',
      ],
      [
        'InputGroupInput inner control',
        '[data-testid="sites-search-input"]',
        '[data-testid="sites-search-input"]',
      ],
      [
        'NativeSelect (runtime filter)',
        '[data-testid="sites-runtime-filter"]',
        '[data-testid="sites-runtime-filter"]',
      ],
      ['Checkbox (table select all)', '[data-slot="checkbox"]', '[data-slot="checkbox"]'],
    ] as const) {
      const state = await probeFocus(sel, obsSel);
      expect(state.focusVisible, `${label}: expected :focus-visible`).toBe(true);
      expect(state.outlineStyle, `${label}: normal mode must not paint an outline`).toBe('none');
      expect(state.outlineColor, `${label}: outline-color must remain transparent`).toBe(
        'rgba(0, 0, 0, 0)'
      );
      expect(
        state.transitionProps,
        `${label}: must not animate outline-color on focus`
      ).not.toContain('outline-color');
      if (label !== 'InputGroupInput inner control') {
        expect(state.boxShadow, `${label}: focus ring shadow must remain visible`).toContain('2px');
      }
    }

    await page.getByTestId('open-create-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.keyboard.press('Tab');

    for (const [label, sel] of [
      ['Standalone Input', '[data-testid="create-site-name"]'],
      ['RadioCard', '[data-testid="wizard-runtime-card-java"]'],
      ['Button', '[data-testid="create-site-submit"]'],
    ] as const) {
      const state = await probeFocus(sel);
      expect(state.focusVisible, `${label}: expected :focus-visible`).toBe(true);
      expect(state.outlineStyle, `${label}: normal mode must not paint an outline`).toBe('none');
      expect(state.outlineColor, `${label}: outline-color must remain transparent`).toBe(
        'rgba(0, 0, 0, 0)'
      );
      expect(
        state.transitionProps,
        `${label}: must not animate outline-color on focus`
      ).not.toContain('outline-color');
      expect(state.boxShadow, `${label}: focus ring shadow must remain visible`).toContain('2px');
    }

    await page.keyboard.press('Escape');
    await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

    // Emulate forced-colors: active -> focused controls expose a 2px solid HCM outline while unfocused stay none.
    await page.emulateMedia({ forcedColors: 'active' });
    await page.keyboard.press('Tab');

    const hcmSearchGroup = await probeFocus(
      '[data-testid="sites-search-input"]',
      '[data-slot="input-group"]'
    );
    expect(hcmSearchGroup.beforeOutlineStyle).toBe('none');
    expect(hcmSearchGroup.outlineStyle).toBe('solid');
    expect(hcmSearchGroup.outlineWidth).toBe('2px');
    expect(hcmSearchGroup.transitionProps).not.toContain('outline-color');

    const hcmSearchInner = await probeFocus('[data-testid="sites-search-input"]');
    expect(hcmSearchInner.outlineStyle).toBe('none');

    const hcmSelect = await probeFocus('[data-testid="sites-runtime-filter"]');
    expect(hcmSelect.beforeOutlineStyle).toBe('none');
    expect(hcmSelect.outlineStyle).toBe('solid');
    expect(hcmSelect.outlineWidth).toBe('2px');

    await page.emulateMedia({ forcedColors: 'none' });
  });
});
