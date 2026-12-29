import { expect, test } from '@playwright/test';

import { assertVisibleBadgesUnclipped } from './helpers/badgeAssertions';
import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import { openGenerator, selectWizardRuntime } from './helpers/siteWizard';

test.describe('Tokenized 4px Spatial System & Semantic Pair Bindings', () => {
  let server: HeadlessServerHandle;

  test.beforeEach(async () => {
    server = await startHeadlessServer('noone-spatial-');
  });

  test.afterEach(async () => {
    if (server) {
      await server.stop();
    }
  });

  test('enforces CSS 4px spacing tokens, 1:3 proximity ratio, monotonic nesting, and aria-describedby bindings in rendered DOM', async ({
    page,
  }) => {
    await page.goto(server.baseURL);
    await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

    // 1. Verify CSS spacing tokens on :root resolve to exact 4px multiples.
    const tokens = await page.evaluate(() => {
      const style = getComputedStyle(document.documentElement);
      return {
        sp1: style.getPropertyValue('--sp-1').trim(),
        sp2: style.getPropertyValue('--sp-2').trim(),
        sp3: style.getPropertyValue('--sp-3').trim(),
        sp4: style.getPropertyValue('--sp-4').trim(),
        sp6: style.getPropertyValue('--sp-6').trim(),
        sp8: style.getPropertyValue('--sp-8').trim(),
      };
    });
    expect(tokens).toEqual({
      sp1: '4px',
      sp2: '8px',
      sp3: '12px',
      sp4: '16px',
      sp6: '24px',
      sp8: '32px',
    });

    // 2. Open single-step Create Site modal and verify FieldError aria-describedby,
    //    1:3 intra/inter ratio, and FieldDescription <-> Input aria-describedby binding.
    await page
      .getByTestId('open-create-site-btn')
      .or(page.getByTestId('onboarding-create-site-btn'))
      .first()
      .click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();

    // Trigger empty name validation to verify FieldError <-> Input aria-describedby binding.
    await page.getByTestId('create-site-submit').click();
    await expect(page.getByTestId('create-site-name-error')).toBeVisible();

    const modalAudit = await page.evaluate(() => {
      const modal = document.querySelector('[data-testid="create-site-modal"]');
      const fieldGroup = modal?.querySelector('[data-slot="field-group"]');
      const nameField = document
        .querySelector('[data-testid="create-site-name"]')
        ?.closest('[data-slot="field"]');
      const nameInput = document.querySelector('[data-testid="create-site-name"]');
      const nameError = document.querySelector('[data-testid="create-site-name-error"]');

      const px = (el: Element | null | undefined, prop: 'rowGap' | 'paddingTop') =>
        el ? parseFloat(getComputedStyle(el)[prop]) : NaN;

      const nameDescribedBy = (nameInput?.getAttribute('aria-describedby') || '')
        .split(/\s+/)
        .filter(Boolean);
      const nameErrorId = nameError?.getAttribute('id') || '';

      const dangling: string[] = [];
      for (const el of document.querySelectorAll('[aria-describedby]')) {
        const ids = (el.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean);
        for (const id of ids) {
          if (!document.getElementById(id)) {
            dangling.push(`${el.tagName}:${id}`);
          }
        }
      }

      return {
        gapIntra: px(nameField, 'rowGap'),
        gapInter: px(fieldGroup, 'rowGap'),
        nameErrorBound: Boolean(nameErrorId && nameDescribedBy.includes(nameErrorId)),
        dangling,
      };
    });

    expect(modalAudit.gapIntra).toBe(4);
    expect(modalAudit.gapInter).toBe(12);
    expect(modalAudit.gapInter / modalAudit.gapIntra).toBeGreaterThanOrEqual(3);
    expect(modalAudit.nameErrorBound).toBe(true);
    expect(modalAudit.dangling).toEqual([]);

    // Verify HTTPS unverified TLS hint binds via aria-describedby on endpoint input.
    await selectWizardRuntime(page, 'php');
    await page.getByTestId('create-site-name').fill('Spatial Audit Site');
    await page.getByTestId('create-site-endpoint').fill('https://127.0.0.1:8443/noone.php');
    await expect(page.getByTestId('wizard-https-unverified-hint')).toBeVisible();

    const httpsAudit = await page.evaluate(() => {
      const endpoint = document.querySelector('[data-testid="create-site-endpoint"]');
      const field = endpoint?.closest('[data-slot="field"]');
      const desc = field?.querySelector('[data-slot="field-description"]');
      const describedBy = (endpoint?.getAttribute('aria-describedby') || '')
        .split(/\s+/)
        .filter(Boolean);
      const descId = desc?.getAttribute('id') || '';

      const dangling: string[] = [];
      for (const el of document.querySelectorAll('[aria-describedby]')) {
        const ids = (el.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean);
        for (const id of ids) {
          if (!document.getElementById(id)) {
            dangling.push(`${el.tagName}:${id}`);
          }
        }
      }

      return {
        descBound: Boolean(descId && describedBy.includes(descId)),
        httpsHintBound: describedBy.includes('wizard-https-unverified-hint'),
        dangling,
      };
    });

    expect(httpsAudit.descBound).toBe(true);
    expect(httpsAudit.httpsHintBound).toBe(true);
    expect(httpsAudit.dangling).toEqual([]);

    // Close modal (discard dirty form) and audit standalone Generator spatial grid.
    await page.keyboard.press('Escape');
    await expect(page.getByTestId('site-config-unsaved-modal')).toBeVisible();
    await page.getByTestId('site-config-discard-btn').click();
    await expect(page.getByTestId('create-site-modal')).toHaveCount(0);

    await openGenerator(page);
    await expect(page.getByTestId('wizard-runtime-card-php')).toBeVisible();
    const generatorAudit = await page.evaluate(() => {
      const view = document.querySelector('[data-testid="generator-view"]');
      const radioCard = document.querySelector('[data-testid="wizard-runtime-card-php"]');
      const optionsCard = document.querySelector('[data-testid="wizard-script-options-content"]');

      const px = (el: Element | null | undefined, prop: 'rowGap' | 'paddingTop') =>
        el ? parseFloat(getComputedStyle(el)[prop]) : NaN;

      const radioDescribedBy = radioCard?.getAttribute('aria-describedby') || '';
      const radioDescEl = radioDescribedBy ? document.getElementById(radioDescribedBy) : null;

      return {
        sectionGap: px(view, 'rowGap'),
        cardPadding: px(radioCard, 'paddingTop'),
        optionsPadding: px(optionsCard, 'paddingTop'),
        optionsInnerGap: px(optionsCard, 'rowGap'),
        radioHasDesc: Boolean(radioDescEl && radioDescEl.textContent?.trim()),
      };
    });

    expect(generatorAudit.cardPadding).toBe(8);
    expect(generatorAudit.optionsInnerGap).toBe(12);
    expect(generatorAudit.optionsPadding).toBe(16);
    expect(generatorAudit.sectionGap).toBe(24);
    expect(generatorAudit.cardPadding).toBeLessThan(generatorAudit.optionsPadding);
    expect(generatorAudit.optionsInnerGap).toBeLessThan(generatorAudit.optionsPadding);
    expect(generatorAudit.optionsPadding).toBeLessThan(generatorAudit.sectionGap);
    expect(generatorAudit.radioHasDesc).toBe(true);

    // Verify switching across all built-in profiles keeps generator-profile-card height stable
    // (no 1-line/2-line wrap jitter) at both lg (1100px) and default desktop widths.
    const profileSelect = page.getByTestId('generator-profile-select');
    const profileOptions = await profileSelect
      .locator('option')
      .evaluateAll((opts) =>
        opts
          .map((opt) => (opt as HTMLOptionElement).value)
          .filter((value) => value.trim().length > 0)
      );
    expect(profileOptions.length).toBeGreaterThanOrEqual(4);

    const originalViewport = page.viewportSize();
    try {
      for (const width of [originalViewport?.width ?? 1280, 1100]) {
        await page.setViewportSize({ width, height: originalViewport?.height ?? 800 });
        let baselineCardHeight: number | null = null;
        let baselineRuntimeY: number | null = null;
        for (const profileId of profileOptions) {
          await profileSelect.selectOption(profileId);
          await expect(profileSelect).toHaveValue(profileId);
          const cardBox = await page.getByTestId('generator-profile-card').boundingBox();
          const manageBtnBox = await page
            .getByTestId('generator-manage-profiles-btn')
            .boundingBox();
          const metaBox = await page.getByTestId('generator-profile-meta').boundingBox();
          const runtimeCardBox = await page.getByTestId('wizard-runtime-card-php').boundingBox();
          expect(cardBox && manageBtnBox && metaBox && runtimeCardBox).toBeTruthy();
          expect(metaBox!.y).toBeGreaterThanOrEqual(manageBtnBox!.y + manageBtnBox!.height - 1);
          if (baselineCardHeight === null) {
            baselineCardHeight = cardBox!.height;
            baselineRuntimeY = runtimeCardBox!.y;
          } else {
            expect(Math.abs(cardBox!.height - baselineCardHeight)).toBeLessThanOrEqual(1);
            expect(Math.abs(runtimeCardBox!.y - baselineRuntimeY!)).toBeLessThanOrEqual(1);
          }
        }
      }
    } finally {
      if (originalViewport) {
        await page.setViewportSize(originalViewport);
      }
    }

    // 3. Verify Settings -> Process Tags & About badges render with overflow: visible, round corner-shape, and zero clipping.
    await page.goto(`${server.baseURL}/?tab=settings&settingsTab=process_tags`);
    await expect(page.getByTestId('settings-pane-process_tags')).toBeVisible();
    await assertVisibleBadgesUnclipped(page, 'spatial-settings-process-tags');

    await page.goto(`${server.baseURL}/?tab=settings&settingsTab=about`);
    await expect(page.getByTestId('settings-pane-about')).toBeVisible();
    await assertVisibleBadgesUnclipped(page, 'spatial-settings-about');
  });
});
