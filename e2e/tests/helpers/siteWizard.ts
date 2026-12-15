import { expect, type Page } from '@playwright/test';

export type WizardRuntime = 'java' | 'dotnet' | 'nodejs' | 'php' | 'asp';

export async function openCreateSiteWizard(page: Page) {
  await page.getByTestId('open-create-site-btn').click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
  await expect(page.getByTestId('wizard-panel-runtime')).toBeVisible();
}

export async function selectWizardRuntime(page: Page, runtime: WizardRuntime) {
  await page.getByTestId(`wizard-runtime-card-${runtime}`).click();
  await expect(page.getByTestId(`wizard-runtime-card-${runtime}`)).toHaveAttribute(
    'aria-checked',
    'true'
  );
}

export async function wizardNext(page: Page) {
  await page.getByTestId('wizard-next-btn').click();
}

export async function wizardPrev(page: Page) {
  await page.getByTestId('wizard-prev-btn').click();
}

export async function openScriptPreviewDrawer(page: Page) {
  await page.getByTestId('open-script-preview-drawer-btn').click();
  await expect(page.getByTestId('script-preview-drawer')).toBeVisible();
}

export async function closeScriptPreviewDrawer(page: Page) {
  const drawer = page.getByTestId('script-preview-drawer');
  await drawer.locator('[data-slot="sheet-close"]').click();
  await expect(drawer).toHaveCount(0);
}

export async function ensureScriptOptionsExpanded(page: Page) {
  await expect(page.getByTestId('wizard-script-options-content')).toBeVisible();
}

export async function ensureAdvancedOptionsExpanded(page: Page) {
  await expect(page.getByTestId('advanced-options-content')).toBeVisible();
}

export async function switchEditSiteTab(
  page: Page,
  tab: 'connection' | 'transport' | 'script' | 'maintenance'
) {
  await page.getByTestId(`edit-site-tab-${tab}`).click();
}
