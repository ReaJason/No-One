import { expect, type Page } from '@playwright/test';

export type WizardRuntime = 'java' | 'dotnet' | 'nodejs' | 'php' | 'asp';

export async function openCreateSiteWizard(page: Page) {
  await page
    .getByTestId('open-create-site-btn')
    .or(page.getByTestId('onboarding-create-site-btn'))
    .first()
    .click();
  await expect(page.getByTestId('create-site-modal')).toBeVisible();
}

export const openCreateSiteModal = openCreateSiteWizard;

export async function openGenerator(page: Page) {
  await page.getByTestId('nav-generator').click();
  await expect(page.getByTestId('generator-view')).toBeVisible();
}

export async function selectWizardRuntime(page: Page, runtime: WizardRuntime) {
  await page.getByTestId(`wizard-runtime-card-${runtime}`).click();
  await expect(page.getByTestId(`wizard-runtime-card-${runtime}`)).toHaveAttribute(
    'aria-checked',
    'true'
  );
}

export async function ensureScriptOptionsExpanded(page: Page) {
  await expect(page.getByTestId('wizard-script-options-content')).toBeVisible();
}

export async function ensureAdvancedOptionsExpanded(page: Page) {
  const content = page.getByTestId('advanced-options-content');
  if (!(await content.isVisible())) {
    await page.getByTestId('toggle-advanced-options-btn').click();
  }
  await expect(content).toBeVisible();
}

export async function switchEditSiteTab(
  page: Page,
  tab: 'connection' | 'transport' | 'script' | 'tunnel' | 'maintenance'
) {
  await page.getByTestId(`edit-site-tab-${tab}`).click();
}

export async function getSelectOptionValues(page: Page, testId: string): Promise<string[]> {
  return page
    .getByTestId(testId)
    .locator('option')
    .evaluateAll((els) => els.map((el) => (el as HTMLOptionElement).value));
}

export function attachConsoleErrorCollector(
  page: Page,
  options?: { ignore?: (text: string) => boolean }
): string[] {
  const errors: string[] = [];
  page.on('pageerror', (err) => errors.push(err.message));
  page.on('console', (msg) => {
    if (msg.type() !== 'error') return;
    const text = msg.text();
    if (options?.ignore?.(text)) return;
    errors.push(text);
  });
  return errors;
}
