import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import path from 'node:path';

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

  test('JavaContainerView, ConnectionInspectorPopover, and DatabaseSqlEditor render thin overlay scrollbars with track search matches and group bubble', async ({
    page,
  }) => {
    const pageErrors: string[] = [];
    const consoleErrors: string[] = [];
    page.on('pageerror', (err) => pageErrors.push(err.message));
    page.on('console', (msg) => {
      if (msg.type() === 'error') {
        consoleErrors.push(msg.text());
      }
    });

    await page.setViewportSize({ width: 1280, height: 900 });
    await page.goto(baseURL);
    await expect(page.getByTestId('home-view')).toBeVisible();

    const javaSiteId = await page.evaluate(async () => {
      const metaToken =
        document.querySelector('meta[name="noone-token"]')?.getAttribute('content')?.trim() || '';
      const token =
        metaToken ||
        (window as unknown as { __NOONE__?: { token?: string } }).__NOONE__?.token ||
        sessionStorage.getItem('noone-dev-session-token') ||
        '';
      const headers: Record<string, string> = { 'Content-Type': 'application/json' };
      if (token) headers['X-NoOne-Token'] = token;

      const res = await fetch('/api/sites', {
        method: 'POST',
        headers,
        body: JSON.stringify({
          name: 'Java Scrollbar Probe Site',
          runtime: 'java',
          endpoint: 'http://127.0.0.1:1/unreachable-probe',
        }),
      });
      if (!res.ok) throw new Error(`create site failed: ${res.status}`);
      const data = (await res.json()) as { site: { id: string } };
      const id = data.site.id;

      await fetch(`/api/sites/${encodeURIComponent(id)}/database/connections`, {
        method: 'POST',
        headers,
        body: JSON.stringify({
          name: 'Local SQLite Probe',
          engine: 'sqlite',
          path: '/tmp/noone-scrollbar-probe.db',
        }),
      });
      return id;
    });

    const contexts = ['/', '/cloudrasp-vulns', '/docs'];
    const components = contexts.flatMap((ctxPath, cIdx) =>
      Array.from({ length: 8 }, (_, idx) => {
        const isSuspicious = idx < 2;
        const name = isSuspicious
          ? idx === 0
            ? 'org.apache.http.web.handlers.deploy.ArchiveRefreshFilter'
            : 'org.apache.http.web.handlers.reverse.VirtualServiceHandshakeFilter'
          : `standardFilter${cIdx}_${idx}`;
        return {
          id: `comp-${cIdx}-${idx}`,
          type: 'filter',
          context_path: ctxPath,
          scope: 'context',
          order: idx,
          name,
          class_name: isSuspicious ? name : `org.example.web.StandardFilter${cIdx}_${idx}`,
          url_patterns: ['/*'],
          class_on_disk: !isSuspicious,
          declared: !isSuspicious,
          suspicious: isSuspicious,
          active_endpoint: idx === 0,
          class_loader: 'org.apache.catalina.loader.ParallelWebappClassLoader',
          code_source: isSuspicious ? '' : 'file:/opt/tomcat/lib/example-filter.jar',
          anomaly_reasons: isSuspicious
            ? ['no_class_on_disk', 'missing_code_source', 'wildcard_intercept']
            : [],
          init_params: {
            mode: 'strict',
            targetContext: ctxPath,
          },
        };
      })
    );

    const snapshotPayload = {
      container_type: 'tomcat',
      server_info: 'Apache Tomcat/9.0.95',
      duration_ms: 42,
      summary: {
        context_count: contexts.length,
        total_count: components.length,
        servlet_count: 0,
        filter_count: components.length,
        listener_count: 0,
        valve_count: 0,
        suspicious_count: 6,
      },
      contexts: contexts.map((ctxPath, idx) => ({
        path: ctxPath,
        state: 'STARTED',
        doc_base: `/opt/tomcat/webapps/app-${idx}`,
        display_name: `App ${idx}`,
        effective_major_version: 4,
        effective_minor_version: 0,
        init_params: Object.fromEntries(
          Array.from({ length: 8 }, (_, k) => [`param_${k}`, `value_${idx}_${k}`])
        ),
        attributes: Object.fromEntries(
          Array.from({ length: 10 }, (_, k) => [`attr.key.${k}`, `attribute-value-${idx}-${k}`])
        ),
      })),
      components,
    };

    const dbPath = path.join(server!.workspaceDir, 'noone.db');
    execFileSync(
      'python3',
      [
        '-c',
        `import sqlite3, sys
conn = sqlite3.connect(sys.argv[1])
conn.execute(
  "INSERT INTO site_java_container_history (id, site_id, created_at, action, target_summary, container_type, server_info, total_count, servlet_count, filter_count, listener_count, valve_count, suspicious_count, duration_ms, error_message, response_json) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
  ("jc-scroll-hist-1", sys.argv[2], "2026-12-22T01:00:00Z", "list", "", "tomcat", "Apache Tomcat/9.0.95", 24, 0, 24, 0, 0, 6, 42, "", sys.argv[3])
)
conn.commit()
conn.close()`,
        dbPath,
        javaSiteId,
        JSON.stringify(snapshotPayload),
      ],
      { stdio: 'pipe' }
    );

    await page.goto(`${baseURL}/sites/${javaSiteId}?tab=container&mode=cached`);
    const tableViewport = page.getByTestId('java-container-table-scroll');
    await expect(tableViewport).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('java-container-context-details')).toBeVisible();
    await page.getByTestId('java-container-context-details-toggle').click();
    await flushBrowserTasks(page);

    const jcTableScrollArea = tableViewport.locator('xpath=ancestor::*[@data-slot="scroll-area"][1]');
    const jcBarY = jcTableScrollArea.locator('[data-slot="scroll-bar"][data-axis="y"]');
    await expect(jcBarY).toHaveAttribute('data-scrollable', 'true');

    const jcMetrics = await tableViewport.evaluate((el) => {
      const style = window.getComputedStyle(el);
      const thead = el.querySelector('thead');
      const theadStyle = thead ? window.getComputedStyle(thead) : null;
      const ctxHost = document.querySelector(
        '[data-testid="java-container-context-details"]'
      ) as HTMLElement | null;
      const ctxViewport = ctxHost?.querySelector(
        '[data-slot="scroll-area-viewport"]'
      ) as HTMLElement | null;
      return {
        scrollbarWidth: style.scrollbarWidth,
        widthLoss: el.offsetWidth - el.clientWidth,
        paddingRight: style.paddingRight,
        paddingBottom: style.paddingBottom,
        theadPosition: theadStyle?.position ?? '',
        ctxScrollbarWidth: ctxViewport ? window.getComputedStyle(ctxViewport).scrollbarWidth : '',
        ctxWidthLoss: ctxViewport ? ctxViewport.offsetWidth - ctxViewport.clientWidth : -1,
      };
    });

    expect(jcMetrics.scrollbarWidth).toBe('none');
    expect(jcMetrics.widthLoss).toBe(0);
    expect(jcMetrics.paddingRight).toBe('16px');
    expect(jcMetrics.paddingBottom).toBe('16px');
    expect(jcMetrics.theadPosition).toBe('sticky');
    expect(jcMetrics.ctxScrollbarWidth).toBe('none');
    expect(jcMetrics.ctxWidthLoss).toBe(0);

    // Drag vertical thumb to verify Section 7 context_path group position bubble
    const jcThumb = jcBarY.locator('[data-slot="scroll-thumb"]');
    await expect
      .poll(async () => {
        const box = await jcThumb.boundingBox();
        return box ? box.height : 0;
      })
      .toBeGreaterThanOrEqual(24);
    await flushBrowserTasks(page);
    const jcThumbBox = await jcThumb.boundingBox();
    const jcBarBox = await jcBarY.boundingBox();
    expect(jcThumbBox).not.toBeNull();
    expect(jcBarBox).not.toBeNull();

    await page.mouse.move(
      jcThumbBox!.x + jcThumbBox!.width / 2,
      jcThumbBox!.y + jcThumbBox!.height / 2
    );
    await page.mouse.down();
    await page.mouse.move(
      jcThumbBox!.x + jcThumbBox!.width / 2,
      jcBarBox!.y + jcBarBox!.height - 14,
      { steps: 8 }
    );
    const jcBubble = page.getByTestId('scroll-group-bubble');
    await expect(jcBubble).toHaveAttribute('data-shown', 'true');
    const jcBubbleText = (await jcBubble.textContent())?.trim() ?? '';
    expect(['/', '/cloudrasp-vulns', '/docs']).toContain(jcBubbleText);
    await page.mouse.up();
    await expect(jcBubble).toHaveAttribute('data-shown', 'false');

    // Type search query to verify Section 5 track match marks and hover preview card
    await page.getByTestId('java-container-search').fill('ArchiveRefreshFilter');
    await expect(tableViewport.locator('mark[data-jc-scroll-match="true"]').first()).toBeVisible();
    const firstMatchMark = jcBarY.locator('.noone-scroll-match').first();
    await expect(firstMatchMark).toBeVisible();
    await firstMatchMark.hover();
    const hoverCard = page.getByTestId('scroll-hover-card');
    await expect(hoverCard).toBeVisible();
    await expect(hoverCard).toContainText('ArchiveRefreshFilter');
    await page.mouse.move(10, 10);

    // Click a row to open detail aside and verify its ScrollArea hides native scrollbar
    await page.getByTestId('java-container-search').fill('');
    await page
      .getByTestId('java-container-row-filter-org.apache.http.web.handlers.deploy.ArchiveRefreshFilter')
      .first()
      .click();
    const detailAside = page.getByTestId('java-container-detail-aside');
    await expect(detailAside).toBeVisible();
    const asideMetrics = await detailAside.evaluate((el) => {
      const vp = el.querySelector('[data-slot="scroll-area-viewport"]') as HTMLElement | null;
      return {
        scrollbarWidth: vp ? window.getComputedStyle(vp).scrollbarWidth : '',
        widthLoss: vp ? vp.offsetWidth - vp.clientWidth : -1,
      };
    });
    expect(asideMetrics.scrollbarWidth).toBe('none');
    expect(asideMetrics.widthLoss).toBe(0);

    // Open ConnectionInspectorPopover and verify menu-variant ScrollArea
    await page.getByTestId('site-connection-trigger').click();
    const connPopover = page.getByTestId('site-connection-popover');
    await expect(connPopover).toBeVisible();
    const popoverMetrics = await connPopover.evaluate((el) => {
      const vp = el.querySelector('[data-slot="scroll-area-viewport"]') as HTMLElement | null;
      const bar = el.querySelector('[data-slot="scroll-bar"][data-axis="y"]') as HTMLElement | null;
      return {
        scrollbarWidth: vp ? window.getComputedStyle(vp).scrollbarWidth : '',
        widthLoss: vp ? vp.offsetWidth - vp.clientWidth : -1,
        barVariant: bar?.getAttribute('data-variant') ?? '',
      };
    });
    expect(popoverMetrics.scrollbarWidth).toBe('none');
    expect(popoverMetrics.widthLoss).toBe(0);
    expect(popoverMetrics.barVariant).toBe('menu');
    await page.keyboard.press('Escape');

    // Switch to Database tab and verify db-tab-strip & DatabaseSqlEditor overlay scrollbars
    await page.getByTestId('site-nav-database').click();
    const dbTabStrip = page.getByTestId('db-tab-strip');
    await expect(dbTabStrip).toBeVisible({ timeout: 15_000 });
    await page.getByTestId('db-new-query-tab-btn').click();
    const sqlTextarea = page.getByTestId('db-sql-textarea');
    await expect(sqlTextarea).toBeVisible();
    const dbMetrics = await page.evaluate(() => {
      const stripHost = document.querySelector('[data-testid="db-tab-strip"]') as HTMLElement | null;
      const stripVp = stripHost?.querySelector(
        '[data-slot="scroll-area-viewport"]'
      ) as HTMLElement | null;
      const ta = document.querySelector('[data-testid="db-sql-textarea"]') as HTMLElement | null;
      const sqlHost = ta?.closest('.noone-scroll-host') as HTMLElement | null;
      const sqlBarY = sqlHost?.querySelector('[data-slot="scroll-bar"][data-axis="y"]');
      return {
        stripScrollbarWidth: stripVp ? window.getComputedStyle(stripVp).scrollbarWidth : '',
        taScrollbarWidth: ta ? window.getComputedStyle(ta).scrollbarWidth : '',
        taWidthLoss: ta ? ta.offsetWidth - ta.clientWidth : -1,
        hasSqlOverlay: Boolean(sqlBarY),
      };
    });
    expect(dbMetrics.stripScrollbarWidth).toBe('none');
    expect(dbMetrics.taScrollbarWidth).toBe('none');
    expect(dbMetrics.taWidthLoss).toBe(0);
    expect(dbMetrics.hasSqlOverlay).toBe(true);

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });
});
