import { expect, test } from '@playwright/test';

import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import { selectWizardRuntime, wizardNext } from './helpers/siteWizard';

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

    // 2. Open Create Site Wizard Step 1 and verify RadioOption aria-describedby, FieldError aria-describedby,
    //    1:3 intra/inter ratio, and monotonic nesting (4px < 12px < 16px < 24px).
    await page.getByTestId('open-create-site-btn').or(page.getByTestId('onboarding-create-site-btn')).first().click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();

    // Trigger empty name validation to verify FieldError <-> Input aria-describedby binding.
    await wizardNext(page);
    await expect(page.getByTestId('create-site-name-error')).toBeVisible();

    const step1Audit = await page.evaluate(() => {
      const panel = document.querySelector('[data-testid="wizard-panel-runtime"]');
      const radioCard = document.querySelector('[data-testid="wizard-runtime-card-php"]');
      const fieldGroup = panel?.querySelector('[data-slot="field-group"]');
      const nameField = document.querySelector('[data-testid="create-site-name"]')?.closest('[data-slot="field"]');
      const nameInput = document.querySelector('[data-testid="create-site-name"]');
      const nameError = document.querySelector('[data-testid="create-site-name-error"]');

      const px = (el: Element | null | undefined, prop: 'rowGap' | 'paddingTop') =>
        el ? parseFloat(getComputedStyle(el)[prop]) : NaN;

      const radioDescribedBy = radioCard?.getAttribute('aria-describedby') || '';
      const radioDescEl = radioDescribedBy ? document.getElementById(radioDescribedBy) : null;

      const nameDescribedBy = (nameInput?.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean);
      const nameErrorId = nameError?.getAttribute('id') || '';

      // Check zero dangling aria-describedby across entire DOM.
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
        cardPadding: px(radioCard, 'paddingTop'),
        sectionGap: px(panel, 'rowGap'),
        radioHasDesc: Boolean(radioDescEl && radioDescEl.textContent?.trim()),
        nameErrorBound: Boolean(nameErrorId && nameDescribedBy.includes(nameErrorId)),
        dangling,
      };
    });

    expect(step1Audit.gapIntra).toBe(4);
    expect(step1Audit.gapInter).toBe(12);
    expect(step1Audit.cardPadding).toBe(16);
    expect(step1Audit.sectionGap).toBe(24);
    expect(step1Audit.gapInter / step1Audit.gapIntra).toBeGreaterThanOrEqual(3);
    expect(step1Audit.gapIntra).toBeLessThan(step1Audit.gapInter);
    expect(step1Audit.gapInter).toBeLessThan(step1Audit.cardPadding);
    expect(step1Audit.cardPadding).toBeLessThan(step1Audit.sectionGap);
    expect(step1Audit.radioHasDesc).toBe(true);
    expect(step1Audit.nameErrorBound).toBe(true);
    expect(step1Audit.dangling).toEqual([]);

    // 3. Advance to Step 2 & Step 3 and verify FieldDescription <-> Input aria-describedby binding.
    await selectWizardRuntime(page, 'php');
    await page.getByTestId('create-site-name').fill('Spatial Audit Site');
    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-deploy')).toBeVisible();
    await page.getByTestId('builtin-generate-btn').click();
    await expect(page.getByTestId('wizard-next-btn')).toBeEnabled({ timeout: 15_000 });
    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-connect')).toBeVisible();

    await page.getByTestId('create-site-endpoint').fill('https://127.0.0.1:8443/noone.php');
    await expect(page.getByTestId('wizard-https-unverified-hint')).toBeVisible();

    const step3Audit = await page.evaluate(() => {
      const endpoint = document.querySelector('[data-testid="create-site-endpoint"]');
      const field = endpoint?.closest('[data-slot="field"]');
      const desc = field?.querySelector('[data-slot="field-description"]');
      const describedBy = (endpoint?.getAttribute('aria-describedby') || '').split(/\s+/).filter(Boolean);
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

    expect(step3Audit.descBound).toBe(true);
    expect(step3Audit.httpsHintBound).toBe(true);
    expect(step3Audit.dangling).toEqual([]);

    // 4. Advance to Step 4 Review and verify monotonic card padding (16px) < section gap (24px).
    await wizardNext(page);
    await expect(page.getByTestId('wizard-panel-review')).toBeVisible();
    const step4Audit = await page.evaluate(() => {
      const panel = document.querySelector('[data-testid="wizard-panel-review"]');
      const card = panel?.querySelector('section');
      const panelStyle = panel ? getComputedStyle(panel) : null;
      const cardStyle = card ? getComputedStyle(card) : null;
      return {
        sectionGap: panelStyle ? parseFloat(panelStyle.rowGap) : NaN,
        cardPadding: cardStyle ? parseFloat(cardStyle.paddingTop) : NaN,
        cardInnerGap: cardStyle ? parseFloat(cardStyle.rowGap) : NaN,
      };
    });
    expect(step4Audit.cardInnerGap).toBe(12);
    expect(step4Audit.cardPadding).toBe(16);
    expect(step4Audit.sectionGap).toBe(24);
  });
});
