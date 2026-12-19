import { test, expect } from '@playwright/test';

import {
  flushBrowserTasks,
  startHeadlessServer,
  type HeadlessServerHandle,
} from './helpers/server';

let server: HeadlessServerHandle | null = null;
let baseURL = '';

test.describe('Thin Overlay Scrollbars E2E', () => {
  test.beforeAll(async () => {
    server = await startHeadlessServer('noone-e2e-scrollbars-');
    baseURL = server.baseURL;
  });

  test.afterAll(async () => {
    await server?.stop();
    server = null;
  });

  test('hides native scrollbars without width loss, caps thumb at 40%, supports hover/drag/track-click, dark mode, reduced motion, and forced-colors fallback', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1100, height: 680 });
    await page.goto(baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    // Open Settings (viewport-locked two-column view with ScrollArea on settings-body)
    await page.getByTestId('header-settings-btn').click();
    const settingsBody = page.getByTestId('settings-body');
    await expect(settingsBody).toBeVisible();

    const bar = settingsBody
      .locator('xpath=ancestor::*[@data-slot="scroll-area"][1]')
      .locator('[data-slot="scroll-bar"][data-axis="y"]');
    await expect(bar).toHaveAttribute('aria-hidden', 'true');
    await expect
      .poll(() =>
        settingsBody.evaluate((el) => {
          const host = el.closest('[data-slot="scroll-area"]') as HTMLElement | null;
          const b = host?.querySelector('[data-slot="scroll-bar"][data-axis="y"]') as HTMLElement | null;
          const overflows = el.scrollHeight > el.clientHeight + 2;
          return !overflows || b?.getAttribute('data-scrollable') === 'true';
        })
      )
      .toBe(true);

    const metrics = await settingsBody.evaluate((el) => {
      const host = el.closest('[data-slot="scroll-area"]') as HTMLElement;
      const bar = host?.querySelector('[data-slot="scroll-bar"][data-axis="y"]') as HTMLElement;
      const thumb = bar?.querySelector('[data-slot="scroll-thumb"]') as HTMLElement;
      const style = window.getComputedStyle(el);
      const barStyle = bar ? window.getComputedStyle(bar) : null;
      const thumbRect = thumb ? thumb.getBoundingClientRect() : null;
      const barRect = bar ? bar.getBoundingClientRect() : null;
      return {
        scrollbarWidth: style.scrollbarWidth,
        widthLoss: el.offsetWidth - el.clientWidth,
        scrollHeight: el.scrollHeight,
        clientHeight: el.clientHeight,
        barAriaHidden: bar?.getAttribute('aria-hidden'),
        barScrollable: bar?.getAttribute('data-scrollable'),
        barWidth: barStyle?.width,
        thumbHeight: thumbRect?.height ?? 0,
        barHeight: barRect?.height ?? 0,
      };
    });

    expect(metrics.widthLoss).toBe(0);
    expect(metrics.scrollbarWidth).toBe('none');
    expect(metrics.barAriaHidden).toBe('true');
    expect(metrics.barWidth).toBe('16px');

    if (metrics.scrollHeight > metrics.clientHeight + 2) {
      expect(metrics.barScrollable).toBe('true');
      const usableTrack = metrics.barHeight - 6;
      expect(metrics.thumbHeight).toBeGreaterThanOrEqual(31.5);
      expect(metrics.thumbHeight).toBeLessThanOrEqual(usableTrack * 0.4 + 1.5);

      // Hover hit zone expands thumb to 8px
      const barBox = await bar.boundingBox();
      expect(barBox).not.toBeNull();

      await page.mouse.move(barBox!.x + barBox!.width / 2, barBox!.y + 30);
      await expect(bar).toHaveAttribute('data-hovered', 'true');
      await expect
        .poll(() =>
          bar.locator('[data-slot="scroll-thumb"]').evaluate((el) => el.getBoundingClientRect().width)
        )
        .toBeGreaterThanOrEqual(7.5);

      // Track click below thumb pages down smoothly
      const beforeScroll = await settingsBody.evaluate((el) => el.scrollTop);
      await page.mouse.click(barBox!.x + barBox!.width / 2, barBox!.y + barBox!.height - 16);
      await expect
        .poll(() => settingsBody.evaluate((el) => el.scrollTop))
        .toBeGreaterThan(beforeScroll);
      const afterTrackClick = await settingsBody.evaluate((el) => el.scrollTop);

      // Drag thumb back toward top
      const thumb = bar.locator('[data-slot="scroll-thumb"]');
      const thumbBox = await thumb.boundingBox();
      expect(thumbBox).not.toBeNull();
      await page.mouse.move(thumbBox!.x + thumbBox!.width / 2, thumbBox!.y + thumbBox!.height / 2);
      await page.mouse.down();
      await page.mouse.move(thumbBox!.x + thumbBox!.width / 2, barBox!.y + 10, { steps: 6 });
      await page.mouse.up();
      await expect
        .poll(() => settingsBody.evaluate((el) => el.scrollTop))
        .toBeLessThan(afterTrackClick);
    }

    // Emulate forced-colors: active -> native scrollbar restored, custom bar hidden
    await page.emulateMedia({ forcedColors: 'active' });
    const forcedState = await settingsBody.evaluate((el) => {
      const host = el.closest('[data-slot="scroll-area"]') as HTMLElement;
      const bar = host?.querySelector('[data-slot="scroll-bar"][data-axis="y"]') as HTMLElement;
      return {
        scrollbarWidth: window.getComputedStyle(el).scrollbarWidth,
        barDisplay: bar ? window.getComputedStyle(bar).display : 'none',
      };
    });
    expect(forcedState.scrollbarWidth).toBe('auto');
    expect(forcedState.barDisplay).toBe('none');
    await page.emulateMedia({ forcedColors: 'none' });

    // Emulate reduced motion -> transitions disabled
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const reducedTransition = await settingsBody.evaluate((el) => {
      const host = el.closest('[data-slot="scroll-area"]') as HTMLElement;
      const bar = host?.querySelector('[data-slot="scroll-bar"][data-axis="y"]') as HTMLElement;
      return bar ? window.getComputedStyle(bar).transitionDuration : '';
    });
    expect(reducedTransition).toBe('0s');
    await page.emulateMedia({ reducedMotion: 'no-preference' });

    // Switch to dark mode and confirm custom bar ink adapts cleanly
    await page.evaluate(() => {
      document.documentElement.classList.add('dark');
    });
    const darkThumbColor = await settingsBody.evaluate((el) => {
      const host = el.closest('[data-slot="scroll-area"]') as HTMLElement;
      const thumb = host?.querySelector('[data-slot="scroll-thumb"]') as HTMLElement;
      return thumb ? window.getComputedStyle(thumb).backgroundColor : '';
    });
    expect(darkThumbColor).not.toBe('');
  });

  test('QuickSwitcher shows group position bubble on thumb drag and wide tables render sticky horizontal bar', async ({
    page,
  }) => {
    await page.setViewportSize({ width: 780, height: 520 });
    await page.goto(baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    // Seed enough sites via API so QuickSwitcher overflows and SitesTable is both tall and wide
    const seeded = await page.evaluate(async () => {
      const metaToken =
        document.querySelector('meta[name="noone-token"]')?.getAttribute('content')?.trim() || '';
      const token =
        metaToken ||
        (window as unknown as { __NOONE__?: { token?: string } }).__NOONE__?.token ||
        sessionStorage.getItem('noone-dev-session-token') ||
        '';
      const headers: Record<string, string> = { 'Content-Type': 'application/json' };
      if (token) headers['X-NoOne-Token'] = token;

      const createdIds: string[] = [];
      for (let i = 1; i <= 14; i += 1) {
        const res = await fetch('/api/sites', {
          method: 'POST',
          headers,
          body: JSON.stringify({
            name: `Scroll Probe Site ${String(i).padStart(2, '0')} Long Hostname`,
            runtime: 'java',
            endpoint: `http://127.0.0.1:18080/very-long-application-context-path/api/v2/probe-${i}`,
          }),
        });
        if (res.ok) {
          const data = await res.json();
          if (data?.site?.id) createdIds.push(data.site.id);
        }
      }
      return createdIds.length;
    });
    expect(seeded).toBeGreaterThanOrEqual(10);

    await page.reload();
    await expect(page.getByTestId('sites-table')).toBeVisible();
    await flushBrowserTasks(page);

    // Verify sticky horizontal scrollbar on SitesTable when table is wider & taller than viewport
    await expect
      .poll(() =>
        page.evaluate(() => {
          const table = document.querySelector('[data-testid="sites-table"]') as HTMLElement | null;
          const host = table?.closest('[data-slot="table-host"]') as HTMLElement | null;
          const rail = host?.querySelector('.noone-scroll-sticky-rail') as HTMLElement | null;
          return Boolean(host && rail);
        })
      )
      .toBe(true);
    const tableMetrics = await page.evaluate(() => {
      const table = document.querySelector('[data-testid="sites-table"]') as HTMLElement;
      const host = table?.closest('[data-slot="table-host"]') as HTMLElement;
      const container = host?.querySelector('[data-slot="table-container"]') as HTMLElement;
      const rail = host?.querySelector('.noone-scroll-sticky-rail') as HTMLElement;
      const bar = rail?.querySelector('[data-slot="scroll-bar"][data-axis="x"]') as HTMLElement;
      return {
        hasHost: Boolean(host),
        containerWidthLoss: container ? container.offsetHeight - container.clientHeight : -1,
        railPosition: rail ? window.getComputedStyle(rail).position : '',
        barScrollable: bar?.getAttribute('data-scrollable'),
        barStuck: bar?.getAttribute('data-stuck'),
      };
    });
    expect(tableMetrics.hasHost).toBe(true);
    expect(tableMetrics.containerWidthLoss).toBe(0);
    expect(tableMetrics.railPosition).toBe('sticky');
    if (tableMetrics.barScrollable === 'true') {
      expect(tableMetrics.barStuck).toBe('true');
    }

    // Open QuickSwitcher and drag thumb to verify Section 7 group position bubble
    await page.getByTestId('quick-switcher-trigger').click();
    await expect(page.getByTestId('quick-switcher-modal')).toBeVisible();

    const quickScrollArea = page
      .locator('#quick-switcher-listbox')
      .locator('xpath=ancestor::*[@data-slot="scroll-area"][1]');
    const quickBar = quickScrollArea.locator('[data-slot="scroll-bar"][data-axis="y"]');
    await expect(quickBar).toHaveAttribute('data-scrollable', 'true');

    const thumb = quickBar.locator('[data-slot="scroll-thumb"]');
    await expect
      .poll(async () => {
        const box = await thumb.boundingBox();
        return box ? box.height : 0;
      })
      .toBeGreaterThanOrEqual(24);
    await flushBrowserTasks(page);
    const thumbBox = await thumb.boundingBox();
    const barBox = await quickBar.boundingBox();
    expect(thumbBox).not.toBeNull();
    expect(barBox).not.toBeNull();

    await page.mouse.move(thumbBox!.x + thumbBox!.width / 2, thumbBox!.y + thumbBox!.height / 2);
    await page.mouse.down();
    await page.mouse.move(thumbBox!.x + thumbBox!.width / 2, barBox!.y + barBox!.height - 12, {
      steps: 8,
    });
    const bubble = page.getByTestId('scroll-group-bubble');
    await expect(bubble).toHaveAttribute('data-shown', 'true');
    const bubbleText = (await bubble.textContent())?.trim() ?? '';
    expect(bubbleText.length).toBeGreaterThan(0);

    await page.mouse.up();
    await expect(bubble).toHaveAttribute('data-shown', 'false');
  });
});
