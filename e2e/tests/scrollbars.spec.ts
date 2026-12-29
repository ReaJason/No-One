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
    await page.getByTestId('nav-settings').click();
    const settingsBody = page.getByTestId('settings-body');
    await expect(settingsBody).toBeVisible();

    const bar = settingsBody
      .locator('xpath=ancestor::*[@data-slot="scroll-area"][1]')
      .locator('[data-slot="scroll-bar"][data-axis="y"]');
    await expect(bar).toHaveAttribute('aria-hidden', 'true');
    await expect
      .poll(() =>
        settingsBody.evaluate((el) => {
          const host = el.closest<HTMLElement>('[data-slot="scroll-area"]');
          const b = host?.querySelector<HTMLElement>('[data-slot="scroll-bar"][data-axis="y"]');
          const overflows = el.scrollHeight > el.clientHeight + 2;
          return !overflows || b?.getAttribute('data-scrollable') === 'true';
        })
      )
      .toBe(true);

    const metrics = await settingsBody.evaluate((el: HTMLElement) => {
      const host = el.closest<HTMLElement>('[data-slot="scroll-area"]');
      const barEl = host?.querySelector<HTMLElement>('[data-slot="scroll-bar"][data-axis="y"]');
      const thumb = barEl?.querySelector<HTMLElement>('[data-slot="scroll-thumb"]');
      const style = window.getComputedStyle(el);
      const barStyle = barEl ? window.getComputedStyle(barEl) : null;
      const thumbRect = thumb ? thumb.getBoundingClientRect() : null;
      const barRect = barEl ? barEl.getBoundingClientRect() : null;
      return {
        scrollbarWidth: style.scrollbarWidth,
        widthLoss: el.offsetWidth - el.clientWidth,
        scrollHeight: el.scrollHeight,
        clientHeight: el.clientHeight,
        barAriaHidden: barEl?.getAttribute('aria-hidden'),
        barScrollable: barEl?.getAttribute('data-scrollable'),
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
          bar
            .locator('[data-slot="scroll-thumb"]')
            .evaluate((el) => el.getBoundingClientRect().width)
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
      const host = el.closest<HTMLElement>('[data-slot="scroll-area"]');
      const barEl = host?.querySelector<HTMLElement>('[data-slot="scroll-bar"][data-axis="y"]');
      return {
        scrollbarWidth: window.getComputedStyle(el).scrollbarWidth,
        barDisplay: barEl ? window.getComputedStyle(barEl).display : 'none',
      };
    });
    expect(forcedState.scrollbarWidth).toBe('auto');
    expect(forcedState.barDisplay).toBe('none');
    await page.emulateMedia({ forcedColors: 'none' });

    // Emulate reduced motion -> transitions disabled
    await page.emulateMedia({ reducedMotion: 'reduce' });
    const reducedTransition = await settingsBody.evaluate((el) => {
      const host = el.closest<HTMLElement>('[data-slot="scroll-area"]');
      const barEl = host?.querySelector<HTMLElement>('[data-slot="scroll-bar"][data-axis="y"]');
      return barEl ? window.getComputedStyle(barEl).transitionDuration : '';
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

    // Seed enough sites via API so pagination, QuickSwitcher, SitesTable, and MCP table all overflow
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
      for (let i = 1; i <= 25; i += 1) {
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
    expect(seeded).toBe(25);

    await page.reload();
    await expect(page.getByTestId('sites-table')).toBeVisible();
    await expect(page.getByTestId('sites-pagination')).toBeVisible();
    await expect(page.getByTestId('sites-page-info')).toHaveText(/1\s*(?:of|\/)\s*2.*25/);
    await expect(page.getByTestId('sites-table').locator('tbody tr')).toHaveCount(20);
    await flushBrowserTasks(page);

    const sitesScrollViewport = page.getByTestId('sites-table-scroll');
    const sitesScrollArea = sitesScrollViewport.locator(
      'xpath=ancestor::*[@data-slot="scroll-area"][1]'
    );
    await expect(
      sitesScrollArea.locator('[data-slot="scroll-bar"][data-axis="y"]')
    ).toHaveAttribute('data-scrollable', 'true');
    await expect(
      sitesScrollArea.locator('[data-slot="scroll-bar"][data-axis="x"]')
    ).toHaveAttribute('data-scrollable', 'true');

    // Scroll inside SitesTable both vertically and horizontally and verify Actions stays confined inside the table
    await sitesScrollViewport.evaluate((el) => {
      el.scrollTop = 180;
      el.scrollLeft = 100;
    });
    await flushBrowserTasks(page);

    const sitesContainment = await page.evaluate(() => {
      const docEl = document.scrollingElement ?? document.documentElement;
      const appHeader = document.querySelector('header') as HTMLElement;
      const quickTrigger = document.querySelector(
        '[data-testid="quick-switcher-trigger"]'
      ) as HTMLElement;
      const viewport = document.querySelector('[data-testid="sites-table-scroll"]') as HTMLElement;
      const scrollArea = viewport.closest('[data-slot="scroll-area"]') as HTMLElement;
      const pagination = document.querySelector('[data-testid="sites-pagination"]') as HTMLElement;
      const thead = viewport.querySelector('thead') as HTMLElement;
      const actionsHeader = viewport.querySelector('thead th:last-child') as HTMLElement;
      const actionCells = Array.from(viewport.querySelectorAll<HTMLElement>('tbody td:last-child'));

      const appHeaderRect = appHeader.getBoundingClientRect();
      const quickRect = quickTrigger.getBoundingClientRect();
      const scrollAreaRect = scrollArea.getBoundingClientRect();
      const paginationRect = pagination.getBoundingClientRect();
      const theadRect = thead.getBoundingClientRect();
      const actionsHeaderRect = actionsHeader.getBoundingClientRect();
      const visibleActionRects = actionCells
        .map((cell) => ({ cell, rect: cell.getBoundingClientRect() }))
        .filter(
          ({ rect }) => rect.bottom > theadRect.bottom + 2 && rect.top < scrollAreaRect.bottom - 2
        );
      const visibleActionRights = visibleActionRects.map(({ rect }) => rect.right);

      const topAtQuickTrigger = document.elementFromPoint(
        quickRect.left + quickRect.width / 2,
        quickRect.top + quickRect.height / 2
      );
      const firstVisibleAction = visibleActionRects[0];
      const topAtRightEdge = firstVisibleAction
        ? document.elementFromPoint(
            scrollAreaRect.right - 6,
            firstVisibleAction.rect.top + firstVisibleAction.rect.height / 2
          )
        : null;
      const rightEdgeOccludedByActions = Boolean(
        firstVisibleAction &&
        topAtRightEdge &&
        (firstVisibleAction.cell.contains(topAtRightEdge) ||
          topAtRightEdge.closest('[data-slot="scroll-bar"]') !== null)
      );

      return {
        pageCustomScroll: document.documentElement.classList.contains('noone-page-scroll-custom'),
        docScrollableOverflow: docEl.scrollHeight - window.innerHeight,
        viewportScrollbarWidth: window.getComputedStyle(viewport).scrollbarWidth,
        viewportWidthLoss: viewport.offsetWidth - viewport.clientWidth,
        scrollAreaOverflow: window.getComputedStyle(scrollArea).overflow,
        theadPosition: window.getComputedStyle(thead).position,
        scrollAreaTopDelta: scrollAreaRect.top - appHeaderRect.bottom,
        scrollAreaBottomDelta: paginationRect.top - scrollAreaRect.bottom,
        theadTopDelta: theadRect.top - appHeaderRect.bottom,
        actionsHeaderTopDelta: actionsHeaderRect.top - appHeaderRect.bottom,
        actionsHeaderRightDelta: scrollAreaRect.right - actionsHeaderRect.right,
        maxActionRightGap:
          visibleActionRights.length > 0
            ? Math.max(
                ...visibleActionRights.map((right) => Math.abs(scrollAreaRect.right - right))
              )
            : 999,
        rightEdgeOccludedByActions,
        quickTriggerUnobscured: Boolean(
          topAtQuickTrigger &&
          (quickTrigger.contains(topAtQuickTrigger) || appHeader.contains(topAtQuickTrigger))
        ),
      };
    });

    expect(sitesContainment.pageCustomScroll).toBe(false);
    expect(sitesContainment.docScrollableOverflow).toBeLessThanOrEqual(1);
    expect(sitesContainment.viewportScrollbarWidth).toBe('none');
    expect(sitesContainment.viewportWidthLoss).toBe(0);
    expect(sitesContainment.scrollAreaOverflow).toBe('hidden');
    expect(sitesContainment.theadPosition).toBe('sticky');
    expect(sitesContainment.scrollAreaTopDelta).toBeGreaterThanOrEqual(-1);
    expect(sitesContainment.scrollAreaBottomDelta).toBeGreaterThanOrEqual(-1);
    expect(sitesContainment.theadTopDelta).toBeGreaterThanOrEqual(-1);
    expect(sitesContainment.actionsHeaderTopDelta).toBeGreaterThanOrEqual(-1);
    expect(Math.abs(sitesContainment.actionsHeaderRightDelta)).toBeLessThanOrEqual(1);
    expect(sitesContainment.maxActionRightGap).toBeLessThanOrEqual(1);
    expect(sitesContainment.rightEdgeOccludedByActions).toBe(true);
    expect(sitesContainment.quickTriggerUnobscured).toBe(true);

    // Header select-all selects only the current page's 20 visible rows
    await page.getByTestId('sites-select-all').click();
    await expect(page.getByTestId('sites-bulk-toolbar')).toContainText('20');
    await page.getByTestId('sites-select-all').click();
    await expect(page.getByTestId('sites-bulk-toolbar')).toHaveCount(0);

    // Navigate to page 2 -> renders remaining 5 rows and resets table scrollTop to 0
    await page.getByTestId('sites-next-page').click();
    await expect(page.getByTestId('sites-page-info')).toHaveText(/2\s*(?:of|\/)\s*2.*25/);
    await expect(page.getByTestId('sites-table').locator('tbody tr')).toHaveCount(5);
    await expect(page.getByTestId('sites-next-page')).toBeDisabled();
    await expect(page.getByTestId('sites-prev-page')).toBeEnabled();
    await expect.poll(() => sitesScrollViewport.evaluate((el) => el.scrollTop)).toBe(0);

    // Increase page size to 50 -> resets to page 1 of 1 with all 25 rows visible
    await page.getByTestId('sites-pagesize-select').selectOption('50');
    await expect(page.getByTestId('sites-page-info')).toHaveText(/1\s*(?:of|\/)\s*1.*25/);
    await expect(page.getByTestId('sites-table').locator('tbody tr')).toHaveCount(25);

    // Verify sticky horizontal scrollbar on document-scrolled wide tables (MCP site permissions table)
    await page.getByTestId('nav-mcp').click();
    await expect(page.getByTestId('mcp-site-perms-table')).toBeVisible();
    await flushBrowserTasks(page);

    await expect
      .poll(() =>
        page.evaluate(() => {
          const table = document.querySelector<HTMLElement>('[data-testid="mcp-site-perms-table"]');
          const host = table?.closest<HTMLElement>('[data-slot="table-host"]');
          const rail = host?.querySelector<HTMLElement>('.noone-scroll-sticky-rail');
          return Boolean(host && rail);
        })
      )
      .toBe(true);
    const tableMetrics = await page.evaluate(() => {
      const table = document.querySelector('[data-testid="mcp-site-perms-table"]') as HTMLElement;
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

    const jcTableScrollArea = tableViewport.locator(
      'xpath=ancestor::*[@data-slot="scroll-area"][1]'
    );
    const jcBarY = jcTableScrollArea.locator('[data-slot="scroll-bar"][data-axis="y"]');
    await expect(jcBarY).toHaveAttribute('data-scrollable', 'true');

    const jcMetrics = await tableViewport.evaluate((el: HTMLElement) => {
      const style = window.getComputedStyle(el);
      const thead = el.querySelector('thead');
      const theadStyle = thead ? window.getComputedStyle(thead) : null;
      const ctxHost = document.querySelector<HTMLElement>(
        '[data-testid="java-container-context-details"]'
      );
      const ctxViewport = ctxHost?.querySelector<HTMLElement>('[data-slot="scroll-area-viewport"]');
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
      .getByTestId(
        'java-container-row-filter-org.apache.http.web.handlers.deploy.ArchiveRefreshFilter'
      )
      .first()
      .click();
    const detailAside = page.getByTestId('java-container-detail-aside');
    await expect(detailAside).toBeVisible();
    const asideMetrics = await detailAside.evaluate((el) => {
      const vp = el.querySelector<HTMLElement>('[data-slot="scroll-area-viewport"]');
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
      const vp = el.querySelector<HTMLElement>('[data-slot="scroll-area-viewport"]');
      const bar = el.querySelector<HTMLElement>('[data-slot="scroll-bar"][data-axis="y"]');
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
      const stripHost = document.querySelector<HTMLElement>('[data-testid="db-tab-strip"]');
      const stripVp = stripHost?.querySelector<HTMLElement>('[data-slot="scroll-area-viewport"]');
      const ta = document.querySelector<HTMLElement>('[data-testid="db-sql-textarea"]');
      const sqlHost = ta?.closest<HTMLElement>('.noone-scroll-host');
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

  test('PluginsView locks viewport with independent left/right overlay scrollbars, group bubble, scroll reset, search filter, and non-shifting slots popover', async ({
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

    await page.setViewportSize({ width: 1180, height: 640 });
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

      const createRes = await fetch('/api/sites', {
        method: 'POST',
        headers,
        body: JSON.stringify({
          name: 'Plugins Dual Scroll Probe Site',
          runtime: 'java',
          endpoint: 'http://127.0.0.1:1/unreachable-plugins-probe',
        }),
      });
      if (!createRes.ok) throw new Error(`create site failed: ${createRes.status}`);
      const created = (await createRes.json()) as { site: { id: string } };

      const scriptedBatch = Array.from({ length: 10 }, (_, idx) => ({
        id: `scroll_script_${String(idx + 1).padStart(2, '0')}`,
        name: `Scroll Script Probe ${String(idx + 1).padStart(2, '0')}`,
        description: `Scripted probe plugin #${idx + 1} for independent dual-pane scroll verification`,
        source: `public class Probe${idx + 1} {\n  public static String run(java.util.Map<String, String> params) {\n    return "probe-${idx + 1}";\n  }\n}`,
        method: 'run',
        parent_spec: { kind: 'tccl' },
        target_release: 0,
        args_schema: [
          {
            key: 'target',
            label: 'Target Key',
            type: 'string',
            default: `key-${idx + 1}`,
          },
        ],
      }));

      const importRes = await fetch('/api/java-script-plugins/import', {
        method: 'POST',
        headers,
        body: JSON.stringify({ plugins: scriptedBatch, overwrite: true }),
      });
      if (!importRes.ok) throw new Error(`import scripted plugins failed: ${importRes.status}`);

      return created.site.id;
    });

    const snapshotPayload = {
      site_id: javaSiteId,
      runtime: 'java',
      cache_mode: 'resident',
      cache_count: 2,
      connector_cache_count: 2,
      cache_cap: 16,
      cache_bytes: 16384,
      cache_max_bytes: 4194304,
      max_payload_bytes: 2097152,
      plugins: [
        {
          PluginID: 'java.shiro_key',
          PluginVer: '1.0.0',
          SizeBytes: 8192,
          Hits: 3,
          LoadedAt: '2026-12-22T01:00:00Z',
        },
        {
          PluginID: 'custom.scroll_probe',
          PluginVer: '1.2.0',
          SizeBytes: 8192,
          Hits: 5,
          LoadedAt: '2026-12-22T01:02:00Z',
        },
      ],
      builtins: [
        {
          plugin_id: 'java.shiro_key',
          plugin_ver: '1.0.0',
          category: 'extension',
          description: 'Inspect or update Apache Shiro rememberMe cipher key.',
          supported: true,
          loaded: true,
          size_bytes: 8192,
          args_schema: [
            {
              key: 'action',
              type: 'select',
              label: 'plugins.schema.shiro_action',
              required: true,
              default: 'show',
              options: [
                { value: 'show', label: 'plugins.schema.shiro_action_show' },
                { value: 'set', label: 'plugins.schema.shiro_action_set' },
              ],
            },
            {
              key: 'key',
              type: 'string',
              label: 'plugins.schema.shiro_key',
              required: true,
              visible_when: [{ key: 'action', equals: ['set'] }],
            },
          ],
        },
        {
          plugin_id: 'net.http_download',
          plugin_ver: '1.0.0',
          category: 'extension',
          description: 'Download remote files via HTTP directly from target.',
          supported: true,
          loaded: false,
          size_bytes: 12288,
          args_schema: [
            { key: 'url', type: 'string', label: 'URL', required: true },
            { key: 'dest_path', type: 'string', label: 'Destination', required: true },
            { key: 'headers', type: 'textarea', label: 'Headers' },
            {
              key: 'connect_timeout_ms',
              type: 'number',
              label: 'Connect Timeout',
              default: '10000',
            },
            { key: 'read_timeout_ms', type: 'number', label: 'Read Timeout', default: '30000' },
          ],
        },
      ],
    };

    const historyRows = Array.from({ length: 10 }, (_, idx) => ({
      id: `plug-scroll-hist-${idx + 1}`,
      created_at: `2026-12-22T01:${String(10 + idx).padStart(2, '0')}:00Z`,
      action: 'exec',
      plugin_id: 'java.shiro_key',
      plugin_ver: '1.0.0',
      duration_ms: 18 + idx,
      request_json: JSON.stringify({ args: { action: 'show', probe: String(idx + 1) } }),
      response_json: JSON.stringify({
        plugin_id: 'java.shiro_key',
        status: 'ok',
        duration_ms: 18 + idx,
        result: { ok: '1', key_length: '16', key_base64: `kPH+bIxk5D2deZiIxcaaa${idx}==` },
      }),
    }));

    const dbPath = path.join(server!.workspaceDir, 'noone.db');
    execFileSync(
      'python3',
      [
        '-c',
        `import json, sqlite3, sys
conn = sqlite3.connect(sys.argv[1])
site_id = sys.argv[2]
conn.execute(
  "INSERT OR REPLACE INTO site_plugin_snapshots (site_id, cached_at, snapshot_json) VALUES (?, ?, ?)",
  (site_id, "2026-12-22T01:30:00Z", sys.argv[3])
)
for row in json.loads(sys.argv[4]):
  conn.execute(
    "INSERT OR REPLACE INTO site_plugin_history (id, site_id, created_at, action, plugin_id, plugin_ver, duration_ms, error_message, request_json, response_json) VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?)",
    (row["id"], site_id, row["created_at"], row["action"], row["plugin_id"], row["plugin_ver"], row["duration_ms"], row["request_json"], row["response_json"])
  )
conn.commit()
conn.close()`,
        dbPath,
        javaSiteId,
        JSON.stringify(snapshotPayload),
        JSON.stringify(historyRows),
      ],
      { stdio: 'pipe' }
    );

    await page.goto(`${baseURL}/sites/${javaSiteId}?tab=plugins&mode=cached`);
    await expect(page.getByTestId('plugins-view')).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId('plugins-catalog-scroll')).toBeVisible();
    await expect(page.getByTestId('plugins-workbench-scroll')).toBeVisible();
    await expect(page.getByTestId('plugins-workbench-header')).toBeVisible();

    // Deterministically select java.shiro_key (which owns the 10 seeded history rows)
    await page.getByTestId('extension-plugin-java.shiro_key').click();
    await expect(page.getByTestId('plugins-history-show-all')).toBeVisible({ timeout: 10_000 });

    // Expand history list so the right pane overflows generously on 640px viewport
    await page.getByTestId('plugins-history-show-all').click();
    await flushBrowserTasks(page);

    const catalogViewport = page.getByTestId('plugins-catalog-scroll');
    const workbenchViewport = page.getByTestId('plugins-workbench-scroll');
    await workbenchViewport.evaluate((el) => {
      el.scrollTop = 0;
    });
    const catalogBarY = catalogViewport
      .locator('xpath=ancestor::*[@data-slot="scroll-area"][1]')
      .locator('[data-slot="scroll-bar"][data-axis="y"]');
    const workbenchBarY = workbenchViewport
      .locator('xpath=ancestor::*[@data-slot="scroll-area"][1]')
      .locator('[data-slot="scroll-bar"][data-axis="y"]');

    await expect(catalogBarY).toHaveAttribute('data-scrollable', 'true');
    await expect(workbenchBarY).toHaveAttribute('data-scrollable', 'true');

    const lockMetrics = await page.evaluate(() => {
      const cat = document.querySelector('[data-testid="plugins-catalog-scroll"]') as HTMLElement;
      const wb = document.querySelector('[data-testid="plugins-workbench-scroll"]') as HTMLElement;
      return {
        pageCustomScroll: document.documentElement.classList.contains('noone-page-scroll-custom'),
        catScrollbarWidth: window.getComputedStyle(cat).scrollbarWidth,
        catWidthLoss: cat.offsetWidth - cat.clientWidth,
        wbScrollbarWidth: window.getComputedStyle(wb).scrollbarWidth,
        wbWidthLoss: wb.offsetWidth - wb.clientWidth,
      };
    });
    expect(lockMetrics.pageCustomScroll).toBe(false);
    expect(lockMetrics.catScrollbarWidth).toBe('none');
    expect(lockMetrics.catWidthLoss).toBe(0);
    expect(lockMetrics.wbScrollbarWidth).toBe('none');
    expect(lockMetrics.wbWidthLoss).toBe(0);

    // Scroll left catalog down and confirm right workbench remains at top
    await catalogViewport.evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    const leftScrolled = await catalogViewport.evaluate((el) => el.scrollTop);
    const rightBefore = await workbenchViewport.evaluate((el) => el.scrollTop);
    expect(leftScrolled).toBeGreaterThan(80);
    expect(rightBefore).toBe(0);

    // Scroll right workbench down and confirm left catalog keeps its exact scrollTop and header remains pinned
    await workbenchViewport.evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    const rightScrolled = await workbenchViewport.evaluate((el) => el.scrollTop);
    const leftAfter = await catalogViewport.evaluate((el) => el.scrollTop);
    expect(rightScrolled).toBeGreaterThan(80);
    expect(leftAfter).toBe(leftScrolled);
    await expect(page.getByTestId('plugins-workbench-header')).toBeVisible();

    // Drag left catalog thumb to verify group position bubble
    const catThumb = catalogBarY.locator('[data-slot="scroll-thumb"]');
    const catBarBox = await catalogBarY.boundingBox();
    expect(catBarBox).not.toBeNull();
    await expect
      .poll(async () => {
        const box = await catThumb.boundingBox();
        return box ? box.y - catBarBox!.y : 0;
      })
      .toBeGreaterThan(20);
    const catThumbBox = await catThumb.boundingBox();
    expect(catThumbBox).not.toBeNull();
    await page.mouse.move(
      catThumbBox!.x + catThumbBox!.width / 2,
      catThumbBox!.y + catThumbBox!.height / 2
    );
    await page.mouse.down();
    await page.mouse.move(catThumbBox!.x + catThumbBox!.width / 2, catBarBox!.y + 12, { steps: 6 });
    const groupBubble = page.getByTestId('scroll-group-bubble');
    await expect(groupBubble).toHaveAttribute('data-shown', 'true');
    await page.mouse.up();
    await expect(groupBubble).toHaveAttribute('data-shown', 'false');

    // Switching plugins resets right workbench scrollTop back to 0
    await page.getByTestId('extension-plugin-net.http_download').click();
    await expect.poll(() => workbenchViewport.evaluate((el) => el.scrollTop)).toBe(0);

    // Cache slots popover opens without pushing down the split workbench
    const splitBoxBefore = await page.getByTestId('plugins-split-layout').boundingBox();
    expect(splitBoxBefore).not.toBeNull();
    await page.getByTestId('plugins-cache-slots-toggle').click();
    await expect(page.getByTestId('plugins-cache-slots-panel')).toBeVisible();
    await expect(page.getByTestId('plugins-cache-slot-row-java.shiro_key')).toBeVisible();
    const splitBoxAfter = await page.getByTestId('plugins-split-layout').boundingBox();
    expect(Math.abs(splitBoxAfter!.y - splitBoxBefore!.y)).toBeLessThanOrEqual(1);
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('plugins-cache-slots-panel')).toHaveCount(0);

    // Catalog search filters scripted plugins cleanly and clear button restores full catalog
    await page.getByTestId('plugins-catalog-search').fill('Probe 09');
    await expect(page.getByTestId('scripted-plugin-scroll_script_09')).toBeVisible();
    await expect(page.getByTestId('scripted-plugin-scroll_script_01')).toHaveCount(0);
    await page.getByTestId('plugins-catalog-search-clear').click();
    await expect(page.getByTestId('scripted-plugin-scroll_script_01')).toBeVisible();

    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });
});
