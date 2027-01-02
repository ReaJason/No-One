import { expect, test, type Page } from '@playwright/test';
import crypto from 'node:crypto';

import { installClipboardSpy, readCopiedText } from './helpers/clipboard';
import { readDownloadBuffer } from './helpers/downloads';
import { requireRealJavaGenDir } from './helpers/javagen';
import { startHeadlessServer, type HeadlessServerHandle } from './helpers/server';
import {
  attachConsoleErrorCollector,
  ensureAdvancedOptionsExpanded,
  ensureScriptOptionsExpanded,
  getSelectOptionValues,
  openGenerator,
  switchEditSiteTab,
} from './helpers/siteWizard';

async function startJavaGenServer(opts: {
  javagenDir?: string;
  prefix: string;
}): Promise<HeadlessServerHandle> {
  return startHeadlessServer(`noone-e2e-${opts.prefix}-`, {
    env: {
      NOONE_JAVAGEN_DIR: opts.javagenDir,
      MYGO_DEV: undefined,
      MYGO_DEV_URL: undefined,
      MYGO_ENV: undefined,
    },
  });
}

async function openNewSiteJava(page: Page) {
  await openGenerator(page);
  await page.getByTestId('wizard-runtime-card-java').click();
  await expect(page.getByTestId('wizard-runtime-card-java')).toHaveAttribute(
    'aria-checked',
    'true'
  );
  await page.getByTestId('javagen-mode-builtin').click();
  const previewPromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('builtin-generate-btn').click();
  const previewResp = await previewPromise;
  expect(previewResp.ok()).toBeTruthy();
  await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();
  await ensureScriptOptionsExpanded(page);
  return previewResp.json();
}

async function expectNoLegacyInlineScriptPreview(page: Page) {
  await expect(page.getByTestId('wizard-tab-script')).toHaveCount(0);
  await expect(page.getByTestId('wizard-inline-script-preview')).toHaveCount(0);
}

async function ensureTrafficGateExpanded(page: Page) {
  const toggle = page.getByTestId('javagen-traffic-gate-toggle');
  await expect(toggle).toBeVisible();
  if ((await toggle.getAttribute('aria-expanded')) !== 'true') {
    await toggle.click();
  }
  await expect(page.getByTestId('javagen-traffic-gate-content')).toBeVisible();
}

async function selectPacker(page: Page, category: string, variant: string) {
  const categoryInput = page.getByTestId('javagen-packer-category');
  await categoryInput.click();
  await categoryInput.fill(category);
  await page.getByTestId(`javagen-packer-category-option-${category}`).click();

  const expectedLabel = variant === 'class' ? 'Class (.class)' : variant;
  const variantInput = page.getByTestId('javagen-packer-variant');
  if (!(await variantInput.isDisabled())) {
    await variantInput.click();
    await variantInput.fill(variant);
    await page.getByTestId(`javagen-packer-variant-option-${variant}`).click();
  }
  await expect(variantInput).toHaveValue(expectedLabel);
}

interface GeneratedJavaArtifact {
  filename: string;
  content: string;
  artifacts: {
    filename: string;
    content_type: string;
    encoding: 'utf8' | 'base64';
    content: string;
    sha256: string;
  }[];
}

async function generateJavaArtifact(page: Page): Promise<GeneratedJavaArtifact> {
  const responsePromise = page.waitForResponse(
    (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
  );
  await page.getByTestId('javagen-generate-btn').click();
  const response = await responsePromise;
  expect(response.ok()).toBeTruthy();
  return (await response.json()).script as GeneratedJavaArtifact;
}

test('1a. 降级状态 E2E：无 NOONE_JAVAGEN_DIR 时 Advanced Connector 禁用且提示清晰，Builtin Template 预览与下载正常', async ({
  page,
}) => {
  const server = await startJavaGenServer({ prefix: 'javagen-degraded' });
  try {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);
    await expect(page.getByTestId('empty-sites-hint')).toBeVisible();

    const statusPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/javagen/status') && r.request().method() === 'GET'
    );
    const previewData = await openNewSiteJava(page);
    const statusResp = await statusPromise;
    expect(statusResp.ok()).toBeTruthy();
    const statusBody = await statusResp.json();
    expect(statusBody.available).toBe(false);

    // Advanced Connector is disabled with a clear explanation; form does not render
    await expect(page.getByTestId('javagen-mode-builtin')).toBeVisible();
    await expect(page.getByTestId('javagen-mode-builtin')).toBeEnabled();
    await expect(page.getByTestId('javagen-mode-advanced')).toBeVisible();
    await expect(page.getByTestId('javagen-mode-advanced')).toBeDisabled();
    const advancedWrapper = page.getByTestId('javagen-mode-advanced').locator('..');
    await page.keyboard.press('Tab');
    await advancedWrapper.focus();
    const unavailablePattern =
      /Requires javagen-cli\.jar with bundled JRE or a host JDK 8\+|需要\s*javagen-cli\.jar\s*配合内置\s*JRE\s*或宿主机\s*JDK\s*8\+/i;
    const disabledTooltip = page.getByRole('tooltip');
    await expect(disabledTooltip).toBeVisible();
    await expect(disabledTooltip).toContainText(unavailablePattern);
    const tooltipId = await disabledTooltip.getAttribute('id');
    expect(tooltipId).toBeTruthy();
    await expect(advancedWrapper).toHaveAttribute('aria-describedby', new RegExp(tooltipId!));
    await page.keyboard.press('Escape');
    await expect(disabledTooltip).toHaveCount(0);
    await expect(page.getByTestId('javagen-unavailable-hint')).toBeVisible();
    await expect(page.getByTestId('javagen-unavailable-hint')).toContainText(unavailablePattern);
    await expect(page.getByTestId('javagen-advanced-form')).toHaveCount(0);

    // Builtin Template generation succeeds without inline source display; users inspect via Copy or Download
    expect(previewData.script.filename).toBe('noone.jsp');
    expect(previewData.script.content).toContain('NN_PSK_HEX');
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toBeVisible();
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('script-artifact-size')).toBeVisible();
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();
    await expect(page.getByTestId('create-site-download-script')).toBeEnabled();

    // Builtin Template download works 100%
    const [download] = await Promise.all([
      page.waitForEvent('download'),
      page.getByTestId('create-site-download-script').click(),
    ]);
    expect(download.suggestedFilename()).toBe('noone.jsp');
    const downloadedBuf = await readDownloadBuffer(download);
    const downloadedText = downloadedBuf.toString('utf8');
    expect(downloadedText).toBe(previewData.script.content);
    expect(downloadedText).toContain('NN_PSK_HEX');

    // Java builtin templates expose JSP and JSPX; non-JSP components are exclusively under Advanced Connector
    expect(previewData.script.available_profiles?.map((p: { id: string }) => p.id)).toEqual([
      'jsp',
      'jspx',
    ]);
    await expect(page.getByTestId('script-profile-option-jsp')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('script-profile-option-jspx')).toBeVisible();
    await page.getByTestId('script-profile-option-jspx').click();
    await expect(page.getByTestId('script-profile-option-jspx')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    const jspxPreviewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const jspxPreviewResp = await jspxPreviewPromise;
    expect(jspxPreviewResp.ok()).toBeTruthy();
    expect(jspxPreviewResp.request().postDataJSON().profile).toBe('jspx');
    const jspxPreviewData = await jspxPreviewResp.json();
    expect(jspxPreviewData.script.filename).toBe('noone.jspx');
    expect(jspxPreviewData.script.profile).toBe('jspx');
    expect(jspxPreviewData.script.content).toContain('<jsp:root');
    expect(jspxPreviewData.script.content).toContain('NN_PSK_HEX');
    const [jspxDownload] = await Promise.all([
      page.waitForEvent('download'),
      page.getByTestId('create-site-download-script').click(),
    ]);
    expect(jspxDownload.suggestedFilename()).toBe('noone.jspx');
    expect((await readDownloadBuffer(jspxDownload)).toString('utf8')).toBe(
      jspxPreviewData.script.content
    );
    await expect(page.getByTestId('script-profile-select')).toHaveCount(0);

    expect(consoleErrors).toEqual([]);
  } finally {
    await server.stop();
  }
});

test.describe('Real build/javagen E2E', () => {
  test.describe.configure({ mode: 'serial' });

  let server: HeadlessServerHandle;
  let cleanupJavaGenDir = () => {};

  test.beforeAll(async () => {
    const staged = requireRealJavaGenDir();
    cleanupJavaGenDir = staged.cleanup;
    server = await startJavaGenServer({
      javagenDir: staged.dir,
      prefix: 'javagen-real',
    });
  });

  test.afterAll(async () => {
    if (server) {
      await server.stop();
    }
    cleanupJavaGenDir();
  });

  test('1b. 可用性状态 E2E：携带真实 build/javagen 启动时 Advanced Connector 可用', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);

    const statusPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/javagen/status') && r.request().method() === 'GET'
    );
    await openNewSiteJava(page);
    const statusResp = await statusPromise;
    expect(statusResp.ok()).toBeTruthy();
    const statusBody = await statusResp.json();
    expect(statusBody.available).toBe(true);
    expect(statusBody.servers.map((item: { name: string }) => item.name)).toEqual([
      'Tomcat',
      'Jetty',
      'Jetty5',
      'Undertow',
      'JBoss',
      'Resin',
      'Resin2',
      'WebLogic',
      'WebSphere',
      'GlassFish',
      'TongWeb',
      'BES',
      'InforSuite',
      'Apusic',
      'SpringWebMvc',
      'SpringWebFlux',
      'XXLJOB',
      'Dubbo',
      'Grpc',
      'SpringCloudGateway',
      'Quartz',
    ]);
    expect(statusBody.packers.length).toBeGreaterThan(30);
    const packerLeaves = statusBody.packers.flatMap(
      (category: { name: string; children: string[] }) =>
        category.children.length > 0 ? category.children : [category.name]
    );
    expect(packerLeaves).toEqual(
      expect.arrayContaining([
        'ClassLoaderJSP',
        'JSPX',
        'DefaultBase64',
        'GzipBase64',
        'SpELSpringGzip',
        'JavaCommonsBeanutils19',
        'Jar',
        'AgentJar',
        'FilelessAgent',
      ])
    );

    await expect(page.getByTestId('javagen-mode-advanced')).toBeVisible();
    await expect(page.getByTestId('javagen-mode-advanced')).toBeEnabled();
    await expect(page.getByTestId('javagen-unavailable-hint')).toHaveCount(0);

    await page.getByTestId('javagen-mode-advanced').click();
    await expect(page.getByTestId('javagen-advanced-form')).toBeVisible();
    await expect(page.getByTestId('javagen-container')).toHaveValue('tomcat');
    await expect(page.getByTestId('javagen-server-version')).toBeVisible();
    await expect(page.getByTestId('javagen-component')).toHaveValue('filter');
    await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('8');
    expect(await getSelectOptionValues(page, 'javagen-target-jdk')).toEqual([
      '6',
      '8',
      '11',
      '17',
      '21',
      '25',
    ]);

    const containerBox = await page.getByTestId('javagen-container').boundingBox();
    const serverVersionBox = await page.getByTestId('javagen-server-version').boundingBox();
    expect(containerBox).not.toBeNull();
    expect(serverVersionBox).not.toBeNull();
    expect(Math.abs(containerBox!.y - serverVersionBox!.y)).toBeLessThan(8);
    expect(serverVersionBox!.x).toBeGreaterThan(containerBox!.x);

    await expect(page.getByTestId('javagen-traffic-gate-toggle')).toHaveAttribute(
      'aria-expanded',
      'false'
    );
    await expect(page.getByTestId('javagen-traffic-gate-content')).toHaveCount(0);
    await expect(page.getByTestId('javagen-traffic-gate-badge')).toContainText('User-Agent');
    await expect(page.getByTestId('javagen-traffic-gate-toggle').locator('svg')).toHaveCount(1);
    await expect(page.getByTestId('javagen-build-options-toggle').locator('svg')).toHaveCount(1);

    await ensureTrafficGateExpanded(page);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-name')).toHaveValue('User-Agent');
    const initialGateToken = await page.getByTestId('javagen-traffic-value').inputValue();
    expect(initialGateToken).toMatch(/^[A-Za-z]{6}$/);
    await page.getByTestId('javagen-regen-gate-value-btn').click();
    const regeneratedGateToken = await page.getByTestId('javagen-traffic-value').inputValue();
    expect(regeneratedGateToken).toMatch(/^[A-Za-z]{6}$/);
    await page.getByTestId('javagen-traffic-gate-toggle').click();
    await expect(page.getByTestId('javagen-traffic-gate-toggle')).toHaveAttribute(
      'aria-expanded',
      'false'
    );
    await page.getByTestId('javagen-server-version').fill('9.0');
    await expect(page.getByTestId('javagen-build-options-toggle')).toHaveAttribute(
      'aria-expanded',
      'false'
    );
    await expect(page.getByTestId('javagen-build-options-badge')).toHaveText('Default');
    await page.getByTestId('javagen-server-version').fill('');

    await page.getByTestId('javagen-component').selectOption('jakarta_filter');
    await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('17');
    await page.getByTestId('javagen-component').selectOption('valve');
    await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('8');
    await page.getByTestId('javagen-component').selectOption('filter');
    const supportedContainers = [
      'tomcat',
      'jetty',
      'jetty5',
      'undertow',
      'jboss',
      'resin',
      'resin2',
      'weblogic',
      'websphere',
      'glassfish',
      'tongweb',
      'bes',
      'inforsuite',
      'apusic',
      'spring_mvc',
      'spring_webflux',
      'xxljob',
      'dubbo',
      'grpc',
      'spring_cloud_gateway',
      'quartz',
    ];
    await expect(page.getByTestId('javagen-container').locator('option')).toHaveText([
      'Tomcat',
      'Jetty',
      'Jetty5',
      'Undertow',
      'JBoss',
      'Resin',
      'Resin2',
      'WebLogic',
      'WebSphere',
      'GlassFish',
      'TongWeb',
      'BES',
      'InforSuite',
      'Apusic',
      'Spring MVC',
      'Spring WebFlux',
      'XXL-JOB',
      'Apache Dubbo',
      'gRPC',
      'Spring Cloud Gateway',
      'Quartz',
    ]);
    for (const container of supportedContainers) {
      await page.getByTestId('javagen-container').selectOption(container);
      await expect(page.getByTestId('javagen-component')).toHaveValue(/.+/);
    }
    await expect(page.getByTestId('javagen-generate-btn')).toBeEnabled();
    await expect(page.getByTestId('javagen-awaiting-artifact')).toBeVisible();
    await expect(page.getByTestId('javagen-awaiting-artifact')).toContainText(
      'Ready to generate connector artifact'
    );
    await expect(page.getByTestId('javagen-delivery-tab-quick-usage')).toHaveCount(0);
    await expect(page.getByTestId('javagen-delivery-tab-generated-result')).toHaveCount(0);
    await expect(page.getByTestId('wizard-tab-deploy')).toHaveCount(0);
    await expect(page.getByTestId('wizard-tab-script')).toHaveCount(0);

    const trafficGateBox = await page.getByTestId('javagen-traffic-gate-section').boundingBox();
    const packagingBox = await page.getByTestId('javagen-packaging-section').boundingBox();
    const footerPlacement = await page.evaluate(() => {
      const optionsCard = document.querySelector('[data-testid="wizard-script-options-content"]');
      const configScroll = document.querySelector('[data-testid="generator-config-scroll"]');
      const footer = document.querySelector('[data-testid="generator-action-footer"]');
      const generateBtn = document.querySelector('[data-testid="javagen-generate-btn"]');
      if (!optionsCard || !configScroll || !footer || !generateBtn) return null;
      const scrollRect = configScroll.getBoundingClientRect();
      const footerRect = footer.getBoundingClientRect();
      const btnRect = generateBtn.getBoundingClientRect();
      return {
        inFooter: footer.contains(generateBtn),
        inOptionsCard: optionsCard.contains(generateBtn),
        inConfigScroll: configScroll.contains(generateBtn),
        footerBelowScroll: footerRect.top >= scrollRect.bottom - 1,
        btnVisibleInViewport: btnRect.top >= 0 && btnRect.bottom <= window.innerHeight + 1,
      };
    });
    expect(trafficGateBox).not.toBeNull();
    expect(packagingBox).not.toBeNull();
    expect(packagingBox!.y).toBeGreaterThanOrEqual(trafficGateBox!.y + trafficGateBox!.height);
    expect(footerPlacement).toEqual({
      inFooter: true,
      inOptionsCard: false,
      inConfigScroll: false,
      footerBelowScroll: true,
      btnVisibleInViewport: true,
    });

    expect(consoleErrors).toEqual([]);
  });

  test('1c. Advanced 交付区域 E2E：初始待生成空白框、统一 Builtin 布局、过期重生成入口与二进制产物', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);

    await openGenerator(page);
    await page.getByTestId('wizard-runtime-card-java').click();
    await page.getByTestId('javagen-mode-advanced').click();
    await expect(page.getByTestId('javagen-advanced-form')).toBeVisible();

    const panel = page.getByTestId('create-site-script-panel');
    await expect(page.getByTestId('javagen-awaiting-artifact')).toBeVisible();
    await expect(page.getByTestId('javagen-awaiting-artifact')).toContainText(
      'Ready to generate connector artifact'
    );
    await expect(page.getByTestId('javagen-delivery-tab-quick-usage')).toHaveCount(0);
    await expect(page.getByTestId('javagen-delivery-tab-generated-result')).toHaveCount(0);
    await expect(page.getByTestId('wizard-tab-deploy')).toHaveCount(0);
    await expect(page.getByTestId('wizard-tab-script')).toHaveCount(0);
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toHaveCount(0);

    const defaultGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const defaultResp = await defaultGenPromise;
    expect(defaultResp.ok()).toBeTruthy();
    const defaultScript = (await defaultResp.json()).script;
    expect(defaultScript.filename).toMatch(/\.b64\.txt$/);
    await expect(panel).toContainText(defaultScript.filename);
    await expect(page.getByTestId('javagen-awaiting-artifact')).toHaveCount(0);
    await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();
    await expect(page.getByTestId('generator-artifact-code')).toContainText(
      defaultScript.content.trim().slice(0, 32)
    );
    await expect(page.getByTestId('generator-toggle-wrap-btn')).toHaveAttribute(
      'aria-pressed',
      'true'
    );
    await expect(page.getByTestId('generator-view')).not.toContainText('Connection Parameters');
    await expect(page.getByTestId('generator-view')).not.toContainText('Quick Usage');
    await expect(page.getByTestId('wizard-tab-deploy')).toBeVisible();
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toBeVisible();
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('script-artifact-size')).toBeVisible();
    await page.getByTestId('wizard-tab-rollback').click();
    await expect(page.getByTestId('wizard-inline-rollback-guide')).toBeVisible();
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();
    await expect(page.getByTestId('create-site-download-script')).toBeEnabled();

    const footerAfterGen = await page.evaluate(() => {
      const optionsCard = document.querySelector('[data-testid="wizard-script-options-content"]');
      const footer = document.querySelector('[data-testid="generator-action-footer"]');
      const generateBtn = document.querySelector('[data-testid="javagen-generate-btn"]');
      if (!optionsCard || !footer || !generateBtn) return null;
      return {
        inFooter: footer.contains(generateBtn),
        inOptionsCard: optionsCard.contains(generateBtn),
      };
    });
    expect(footerAfterGen).toEqual({ inFooter: true, inOptionsCard: false });
    await expect(page.getByTestId('javagen-sync-gate-btn')).toHaveCount(0);

    await ensureTrafficGateExpanded(page);
    await page.getByTestId('javagen-traffic-value').fill('delivery-probe-token');
    await expect(page.getByTestId('script-artifact-stale-badge')).toBeVisible();
    await expect(page.getByTestId('javagen-dirty-hint')).toBeVisible();
    await expect(page.getByTestId('javagen-generate-btn')).toHaveAttribute('data-dirty', 'true');
    await expect(page.getByTestId('javagen-generate-btn')).toContainText('Regenerate Artifact');
    await expect(page.getByTestId('script-card-regen-btn')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Regenerate Artifact' })).toHaveCount(1);
    await expect(page.getByTestId('create-site-copy-script')).toBeDisabled();
    await expect(page.getByTestId('create-site-download-script')).toBeDisabled();

    const regenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    expect((await regenPromise).ok()).toBeTruthy();
    await expect(page.getByTestId('script-artifact-stale-badge')).toHaveCount(0);
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();

    await selectPacker(page, 'class', 'class');
    const classGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const classResp = await classGenPromise;
    expect(classResp.ok()).toBeTruthy();
    const primaryArtifact = (await classResp.json()).script.artifacts[0];
    await expect(panel).toContainText(primaryArtifact.filename);
    await expect(page.getByTestId('generator-artifact-preview')).toBeVisible();
    await expect(page.getByTestId('generator-artifact-hex')).toContainText('ca fe ba be');
    await page.getByTestId('generator-binary-view-base64').click();
    await expect(page.getByTestId('generator-artifact-base64')).toContainText(
      primaryArtifact.content.slice(0, 24)
    );
    await expect(page.getByTestId('generator-copy-base64-btn')).toBeEnabled();
    await page.getByTestId('generator-binary-view-hex').click();
    await expect(page.getByTestId('generator-artifact-hex')).toContainText('ca fe ba be');
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toBeVisible();
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('script-binary-manifest')).toHaveCount(0);
    await expect(page.getByTestId('script-artifact-size')).toBeVisible();
    await expect(page.getByTestId('create-site-copy-script')).toBeDisabled();
    await expect(page.getByTestId('create-site-download-script')).toBeEnabled();

    const configScrollIsolation = await page.evaluate(async () => {
      const docEl = document.scrollingElement || document.documentElement;
      const configEl = document.querySelector<HTMLElement>(
        '[data-testid="generator-config-scroll"]'
      )!;
      const resultEl = document.querySelector<HTMLElement>(
        '[data-testid="generator-result-scroll"]'
      )!;
      const artifactHeader = document.querySelector<HTMLElement>(
        '[data-testid="generator-artifact-header"]'
      )!;
      const generateBtn = document.querySelector<HTMLElement>(
        '[data-testid="javagen-generate-btn"]'
      )!;
      const headerTopBefore = artifactHeader.getBoundingClientRect().top;
      const generateBtnTopBefore = generateBtn.getBoundingClientRect().top;
      configEl.scrollTop = 140;
      await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
      const state = {
        docLocked: docEl.scrollHeight <= docEl.clientHeight,
        docScrollTop: docEl.scrollTop,
        configCanScroll: configEl.scrollHeight > configEl.clientHeight,
        configScrollTop: configEl.scrollTop,
        resultScrollTop: resultEl.scrollTop,
        headerTopBefore,
        headerTopAfter: artifactHeader.getBoundingClientRect().top,
        generateBtnTopBefore,
        generateBtnTopAfter: generateBtn.getBoundingClientRect().top,
      };
      configEl.scrollTop = 0;
      return state;
    });
    expect(configScrollIsolation.docLocked).toBe(true);
    expect(configScrollIsolation.docScrollTop).toBe(0);
    expect(configScrollIsolation.resultScrollTop).toBe(0);
    if (configScrollIsolation.configCanScroll) {
      expect(configScrollIsolation.configScrollTop).toBeGreaterThan(0);
    }
    expect(
      Math.abs(configScrollIsolation.headerTopAfter - configScrollIsolation.headerTopBefore)
    ).toBeLessThan(1);
    expect(
      Math.abs(
        configScrollIsolation.generateBtnTopAfter - configScrollIsolation.generateBtnTopBefore
      )
    ).toBeLessThan(1);

    expect(consoleErrors).toEqual([]);
  });

  test('1d. packer 全量目录 E2E：分类/变体切换、JSPX/Base64/Jar/序列化产物与 Agent 过滤', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);
    await openNewSiteJava(page);
    await page.getByTestId('javagen-mode-advanced').click();
    await expect(page.getByTestId('javagen-advanced-form')).toBeVisible();

    const categoryInput = page.getByTestId('javagen-packer-category');
    const variantInput = page.getByTestId('javagen-packer-variant');
    await expect(categoryInput).toHaveValue('Base64');
    await expect(variantInput).toHaveValue('DefaultBase64');

    await selectPacker(page, 'JSP', 'JSPX');
    const jspx = await generateJavaArtifact(page);
    expect(jspx.filename).toMatch(/\.jspx$/);
    expect(jspx.artifacts[0].encoding).toBe('utf8');
    expect(jspx.content).toContain('<jsp:root');
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();

    await selectPacker(page, 'Base64', 'GzipBase64');
    const gzip = await generateJavaArtifact(page);
    expect(gzip.filename).toMatch(/\.b64\.txt$/);
    expect(gzip.artifacts[0].encoding).toBe('utf8');
    expect(Buffer.from(gzip.content.trim(), 'base64').subarray(0, 2).toString('hex')).toBe('1f8b');
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();

    await selectPacker(page, 'Jar', 'Jar');
    const jar = await generateJavaArtifact(page);
    expect(jar.filename).toMatch(/Payload\.jar$/);
    expect(jar.artifacts[0].encoding).toBe('base64');
    await expect(page.getByTestId('create-site-script-panel')).toContainText(jar.filename);
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('create-site-copy-script')).toBeDisabled();

    await selectPacker(page, 'JavaDeserialize', 'JavaCommonsBeanutils19');
    const serialized = await generateJavaArtifact(page);
    expect(serialized.filename).toMatch(/\.serialized\.bin$/);
    expect(serialized.artifacts[0].encoding).toBe('base64');
    await expect(page.getByTestId('create-site-script-panel')).toContainText(serialized.filename);
    await expectNoLegacyInlineScriptPreview(page);

    await page.getByTestId('javagen-component').selectOption('agent_filter_chain');
    await expect(categoryInput).toHaveValue('AgentJar');
    await expect(variantInput).toHaveValue('AgentJar');
    const agent = await generateJavaArtifact(page);
    expect(agent.filename).toMatch(/Agent\.jar$/);
    expect(agent.artifacts[0].encoding).toBe('base64');

    await page.getByTestId('javagen-component').selectOption('filter');
    await expect(categoryInput).toHaveValue('Base64');
    await expect(variantInput).toHaveValue('DefaultBase64');

    expect(consoleErrors).toEqual([]);
  });

  test('1e. 回显模式 E2E：开关/方式/响应头校验、请求规范化、产物回显元数据与不支持组合', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);
    await openNewSiteJava(page);
    await page.getByTestId('javagen-mode-advanced').click();
    await expect(page.getByTestId('javagen-advanced-form')).toBeVisible();

    const buildOptionsToggle = page.getByTestId('javagen-build-options-toggle');
    const buildOptionsBadge = page.getByTestId('javagen-build-options-badge');
    await expect(buildOptionsToggle).toHaveAttribute('aria-expanded', 'false');
    await expect(buildOptionsBadge).toHaveText('Default');
    await buildOptionsToggle.click();
    await expect(page.getByTestId('javagen-build-options-content')).toBeVisible();

    const probeSection = page.getByTestId('javagen-probe-section');
    const probeSwitch = page.getByTestId('javagen-probe-switch');
    const probeLabel = probeSection.locator('label[for="javagen-probe"]');
    const probeFields = page.getByTestId('javagen-probe-fields');
    const probeMethod = page.getByTestId('javagen-probe-method');
    const respHeaderInput = page.getByTestId('javagen-probe-resp-header-name');
    const generateBtn = page.getByTestId('javagen-generate-btn');

    await expect(probeSection).toBeVisible();
    await expect(probeSection).toContainText('Probe Mode');
    await expect(probeSwitch).toHaveRole('checkbox');
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'false');
    await expect(probeSwitch).toBeEnabled();
    await expect(probeFields).toHaveCount(0);
    await expect(buildOptionsBadge).toHaveText('Default');

    const [autoClassBox, probeBox, obfuscationBox] = await Promise.all([
      page.getByTestId('javagen-auto-class-name-switch').boundingBox(),
      probeSwitch.boundingBox(),
      page.getByTestId('javagen-obfuscation-switch').boundingBox(),
    ]);
    expect(autoClassBox).not.toBeNull();
    expect(probeBox).not.toBeNull();
    expect(obfuscationBox).not.toBeNull();
    expect(Math.abs(probeBox!.x - autoClassBox!.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(probeBox!.x - obfuscationBox!.x)).toBeLessThanOrEqual(1);

    await probeLabel.click();
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'true');
    await expect(probeFields).toBeVisible();
    await expect(probeMethod).toHaveValue('ResponseBody');
    await expect(respHeaderInput).toHaveCount(0);
    await expect(buildOptionsBadge).toHaveText('1 customized');

    const bodyPreviewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await generateBtn.click();
    const bodyPreviewResp = await bodyPreviewPromise;
    expect(bodyPreviewResp.ok()).toBeTruthy();
    const bodyPreviewReq = bodyPreviewResp.request().postDataJSON();
    expect(bodyPreviewReq.java_options.probe).toEqual({
      enabled: true,
      method: 'ResponseBody',
    });
    expect('resp_header_name' in bodyPreviewReq.java_options.probe).toBe(false);
    const bodyPreview = await bodyPreviewResp.json();
    expect(bodyPreview.script.probe).toEqual({
      enabled: true,
      method: 'ResponseBody',
    });
    expect(bodyPreview.script.deploy_guide).toContain('Probe Mode: ResponseBody\n');
    expect(bodyPreview.script.deploy_guide.toLowerCase()).not.toContain('shell');
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toContainText(
      'Probe Mode: ResponseBody'
    );

    await probeMethod.selectOption('ResponseHeader');
    await expect(respHeaderInput).toBeVisible();
    await expect(respHeaderInput).toHaveAttribute(
      'placeholder',
      'e.g. X-Result; random when empty'
    );
    expect(await respHeaderInput.getAttribute('type')).not.toBe('password');
    await expect(respHeaderInput).toHaveValue('');
    await expect(buildOptionsBadge).toHaveText('1 customized');

    const randomHeaderPreviewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await generateBtn.click();
    const randomHeaderResp = await randomHeaderPreviewPromise;
    expect(randomHeaderResp.ok()).toBeTruthy();
    const randomHeaderReq = randomHeaderResp.request().postDataJSON();
    expect(randomHeaderReq.java_options.probe).toEqual({
      enabled: true,
      method: 'ResponseHeader',
    });
    expect('resp_header_name' in randomHeaderReq.java_options.probe).toBe(false);
    const randomHeaderPreview = await randomHeaderResp.json();
    expect(randomHeaderPreview.script.probe.enabled).toBe(true);
    expect(randomHeaderPreview.script.probe.method).toBe('ResponseHeader');
    const randomHeader = randomHeaderPreview.script.probe.resp_header_name as string;
    expect(randomHeader).toMatch(/^X-[!#$%&'*+.^_`|~0-9A-Za-z-]+$/);
    expect(randomHeaderPreview.script.deploy_guide).toContain(
      `Probe Mode: ResponseHeader (Header: ${randomHeader})\n`
    );
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toContainText(
      `Probe Mode: ResponseHeader (Header: ${randomHeader})`
    );

    await respHeaderInput.fill('X Bad Header');
    await expect(page.getByTestId('javagen-probe-resp-header-name-error')).toBeVisible();
    await expect(page.getByTestId('javagen-probe-resp-header-name-error')).toContainText(
      'Header name may only contain letters, digits and HTTP header token characters'
    );
    await expect(respHeaderInput).toHaveAttribute('aria-invalid', 'true');
    await expect(generateBtn).toBeDisabled();

    await respHeaderInput.fill('   ');
    await expect(page.getByTestId('javagen-probe-resp-header-name-error')).toHaveCount(0);
    await expect(generateBtn).toBeEnabled();
    await respHeaderInput.fill('  X-Result  ');
    await expect(page.getByTestId('javagen-probe-resp-header-name-error')).toHaveCount(0);
    await expect(generateBtn).toBeEnabled();

    const explicitHeaderPreviewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await generateBtn.click();
    const explicitHeaderResp = await explicitHeaderPreviewPromise;
    expect(explicitHeaderResp.ok()).toBeTruthy();
    const explicitHeaderReq = explicitHeaderResp.request().postDataJSON();
    expect(explicitHeaderReq.java_options.probe).toEqual({
      enabled: true,
      method: 'ResponseHeader',
      resp_header_name: 'X-Result',
    });
    const explicitHeaderPreview = await explicitHeaderResp.json();
    expect(explicitHeaderPreview.script.probe).toEqual({
      enabled: true,
      method: 'ResponseHeader',
      resp_header_name: 'X-Result',
    });
    expect(explicitHeaderPreview.script.deploy_guide).toContain(
      'Probe Mode: ResponseHeader (Header: X-Result)\n'
    );
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toContainText(
      'Probe Mode: ResponseHeader (Header: X-Result)'
    );

    await probeMethod.selectOption('ResponseBody');
    await expect(respHeaderInput).toHaveCount(0);
    await probeMethod.selectOption('ResponseHeader');
    await expect(respHeaderInput).toHaveValue('');
    await probeMethod.selectOption('ResponseBody');

    await probeSwitch.click();
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'false');
    await expect(probeFields).toHaveCount(0);
    await expect(buildOptionsBadge).toHaveText('Default');

    const disabledProbePreviewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await generateBtn.click();
    const disabledProbeResp = await disabledProbePreviewPromise;
    expect(disabledProbeResp.ok()).toBeTruthy();
    const disabledProbeReq = disabledProbeResp.request().postDataJSON();
    expect(disabledProbeReq.java_options).toBeDefined();
    expect('probe' in disabledProbeReq.java_options).toBe(false);
    const disabledProbePreview = await disabledProbeResp.json();
    expect(disabledProbePreview.script.probe).toBeUndefined();
    expect(disabledProbePreview.script.deploy_guide).not.toContain('Probe Mode');
    await expect(page.getByTestId('wizard-inline-deploy-guide')).not.toContainText('Probe Mode');

    const containerSelect = page.getByTestId('javagen-container');
    const componentSelect = page.getByTestId('javagen-component');

    await containerSelect.selectOption('spring_webflux');
    await expect(componentSelect).toHaveValue('spring_webflux_filter');
    await expect(probeSwitch).toBeDisabled();
    await expect(probeSwitch).toHaveAttribute('data-disabled', '');
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'false');
    await probeLabel.click({ force: true });
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'false');
    await expect(probeFields).toHaveCount(0);
    await expect(probeSection.getByRole('button', { name: 'Probe Mode info' })).toBeVisible();

    await containerSelect.selectOption('xxljob');
    await expect(componentSelect).toHaveValue('xxljob_netty_handler');
    await expect(probeSwitch).toBeDisabled();

    await containerSelect.selectOption('tomcat');
    await componentSelect.selectOption('agent_filter_chain');
    await expect(probeSwitch).toBeDisabled();
    await componentSelect.selectOption('filter');
    await expect(probeSwitch).toBeEnabled();

    await probeSwitch.click();
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'true');
    await expect(probeFields).toBeVisible();
    await containerSelect.selectOption('spring_webflux');
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'true');
    await expect(probeSwitch).toBeEnabled();
    await expect(page.getByTestId('javagen-probe-unsupported-error')).toBeVisible();
    await expect(page.getByTestId('javagen-probe-unsupported-error')).toContainText(
      'Probe mode is not supported for this container or component.'
    );
    await expect(generateBtn).toBeDisabled();
    await probeSwitch.click();
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'false');
    await expect(probeFields).toHaveCount(0);
    await expect(page.getByTestId('javagen-probe-unsupported-error')).toHaveCount(0);
    await expect(probeSwitch).toBeDisabled();
    await expect(generateBtn).toBeEnabled();

    await containerSelect.selectOption('tomcat');
    await expect(probeSwitch).toBeEnabled();
    await probeSwitch.click();
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'true');
    await componentSelect.selectOption('agent_filter_chain');
    await expect(page.getByTestId('javagen-probe-unsupported-error')).toBeVisible();
    await expect(generateBtn).toBeDisabled();
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'true');
    await expect(probeSwitch).toBeEnabled();
    await probeSwitch.click();
    await expect(page.getByTestId('javagen-probe-unsupported-error')).toHaveCount(0);
    await expect(probeFields).toHaveCount(0);
    await expect(probeSwitch).toBeDisabled();
    await expect(generateBtn).toBeEnabled();

    expect(consoleErrors).toEqual([]);
  });

  test('1f. 编辑站点回显模式与轮换密钥 E2E：非法响应头拦截、请求规范化、产物回显元数据', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);
    await openNewSiteJava(page);
    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('JavaGen Probe Edit Site');
    const createPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createResp = await createPromise;
    expect(createResp.status()).toBe(201);
    const siteId: string = (await createResp.json()).site.id;

    await page.getByTestId('nav-home').click();
    await page.getByTestId(`site-actions-menu-${siteId}`).click();
    const getSitePromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'GET'
    );
    await page.getByTestId(`edit-site-${siteId}`).click();
    expect((await getSitePromise).ok()).toBeTruthy();
    await expect(page.getByTestId('edit-site-modal')).toBeVisible();

    await switchEditSiteTab(page, 'script');
    await page.getByTestId('javagen-mode-advanced').click();
    const buildOptionsToggle = page.getByTestId('javagen-build-options-toggle');
    if ((await buildOptionsToggle.getAttribute('aria-expanded')) !== 'true') {
      await buildOptionsToggle.click();
    }
    const probeSwitch = page.getByTestId('javagen-probe-switch');
    await expect(probeSwitch).toBeEnabled();
    await probeSwitch.click();
    await expect(probeSwitch).toHaveAttribute('aria-checked', 'true');
    await page.getByTestId('javagen-probe-method').selectOption('ResponseHeader');

    const respHeaderInput = page.getByTestId('javagen-probe-resp-header-name');
    const generateBtn = page.getByTestId('javagen-generate-btn');
    await respHeaderInput.fill('X Bad Header');
    await expect(page.getByTestId('javagen-probe-resp-header-name-error')).toBeVisible();
    await expect(generateBtn).toBeDisabled();

    let rotateRequestCount = 0;
    page.on('request', (req) => {
      if (req.url().endsWith(`/api/sites/${siteId}/rotate-key`)) rotateRequestCount += 1;
    });
    await page.getByTestId('rotate-key-btn').click();
    await page.getByRole('button', { name: 'Confirm Key Rotation' }).click();
    await expect(page.getByTestId('edit-site-modal')).toBeVisible();
    await expect(
      page.getByTestId('edit-site-modal').locator('[data-slot="alert"]').filter({
        hasText: 'Header name may only contain letters, digits and HTTP header token characters',
      })
    ).toBeVisible();
    expect(rotateRequestCount).toBe(0);

    await respHeaderInput.fill('  X-Edit  ');
    await expect(page.getByTestId('javagen-probe-resp-header-name-error')).toHaveCount(0);
    await expect(generateBtn).toBeEnabled();
    const editPreviewPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/script`) && r.request().method() === 'POST'
    );
    await generateBtn.click();
    const editPreviewResp = await editPreviewPromise;
    expect(editPreviewResp.ok()).toBeTruthy();
    const editPreviewReq = editPreviewResp.request().postDataJSON();
    expect(editPreviewReq.java_options.probe).toEqual({
      enabled: true,
      method: 'ResponseHeader',
      resp_header_name: 'X-Edit',
    });
    const editPreviewData = await editPreviewResp.json();
    expect(editPreviewData.probe).toEqual({
      enabled: true,
      method: 'ResponseHeader',
      resp_header_name: 'X-Edit',
    });
    expect(editPreviewData.deploy_guide).toContain('Probe Mode: ResponseHeader (Header: X-Edit)\n');
    await expect(page.getByTestId('deploy-guide-box')).toContainText(
      'Probe Mode: ResponseHeader (Header: X-Edit)'
    );

    const rotatePromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/rotate-key`) && r.request().method() === 'POST'
    );
    await page.getByTestId('rotate-key-btn').click();
    await page.getByRole('button', { name: 'Confirm Key Rotation' }).click();
    const rotateResp = await rotatePromise;
    expect(rotateResp.ok()).toBeTruthy();
    const rotateReq = rotateResp.request().postDataJSON();
    expect(rotateReq.java_options.probe).toEqual({
      enabled: true,
      method: 'ResponseHeader',
      resp_header_name: 'X-Edit',
    });
    const rotateData = await rotateResp.json();
    expect(rotateData.probe).toEqual({
      enabled: true,
      method: 'ResponseHeader',
      resp_header_name: 'X-Edit',
    });
    expect(rotateData.deploy_guide).toContain('Probe Mode: ResponseHeader (Header: X-Edit)\n');
    await expect(page.getByTestId('key-rotated-redeploy-banner')).toBeVisible();
    await expect(page.getByTestId('deploy-guide-box')).toContainText(
      'Probe Mode: ResponseHeader (Header: X-Edit)'
    );
    expect(rotateRequestCount).toBe(1);

    expect(consoleErrors).toEqual([]);
  });

  test('2. 表单联动与回归防线 E2E：Container/Component 联动、脏状态一致性、New/Custom PSK 重生成、切回 Builtin 不报错', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);

    await openNewSiteJava(page);
    await page.getByTestId('javagen-mode-advanced').click();
    await expect(page.getByTestId('javagen-advanced-form')).toBeVisible();

    // --- 2a. Container / Component / URL Pattern / Traffic Gate linkage ---
    // Servlet API selector is removed; Jakarta variants are selectable directly in Component.
    await expect(page.getByTestId('javagen-servlet-api')).toHaveCount(0);

    // Default: Tomcat -> Filter (full-traffic with URL Pattern)
    expect(await getSelectOptionValues(page, 'javagen-component')).toEqual([
      'listener',
      'jakarta_listener',
      'filter',
      'jakarta_filter',
      'valve',
      'jakarta_valve',
      'proxy_valve',
      'jakarta_proxy_valve',
      'servlet',
      'jakarta_servlet',
      'agent_filter_chain',
      'catalina_agent_context_valve',
      'websocket',
      'jakarta_websocket',
      'raw_websocket',
      'jakarta_raw_websocket',
      'upgrade',
    ]);
    await expect(page.getByTestId('javagen-component')).toHaveValue('filter');
    await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('8');
    await expect(page.getByTestId('javagen-url-pattern')).toBeVisible();
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/*');
    await expect(page.getByTestId('javagen-traffic-gate-toggle')).toHaveAttribute(
      'aria-expanded',
      'false'
    );
    await ensureTrafficGateExpanded(page);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-mode-none')).toBeDisabled();
    await expect(page.getByTestId('javagen-traffic-name')).toBeVisible();
    await expect(page.getByTestId('javagen-traffic-value')).toBeVisible();

    // Tomcat -> JakartaFilter (auto-switches Target JDK to 17, keeps URL Pattern /*)
    await page.getByTestId('javagen-component').selectOption('jakarta_filter');
    await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('17');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/*');
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );

    // Tomcat -> Valve (full-traffic, no URL Pattern)
    await page.getByTestId('javagen-component').selectOption('valve');
    await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('8');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveCount(0);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-mode-none')).toBeDisabled();

    // Tomcat -> Listener (full-traffic, no URL Pattern)
    await page.getByTestId('javagen-component').selectOption('listener');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveCount(0);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-mode-none')).toBeDisabled();

    // Tomcat -> Servlet (standalone: URL Pattern shown with /noone, Traffic Gate defaults to none)
    await page.getByTestId('javagen-component').selectOption('servlet');
    await expect(page.getByTestId('javagen-url-pattern')).toBeVisible();
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/noone');
    await expect(page.getByTestId('javagen-traffic-mode-none')).toBeEnabled();
    await expect(page.getByTestId('javagen-traffic-mode-none')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-name')).toHaveCount(0);
    await expect(page.getByTestId('javagen-traffic-value')).toHaveCount(0);

    // Tomcat -> JakartaServlet (standalone + JDK 17)
    await page.getByTestId('javagen-component').selectOption('jakarta_servlet');
    await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('17');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/noone');
    await expect(page.getByTestId('javagen-traffic-mode-none')).toHaveAttribute(
      'aria-checked',
      'true'
    );

    // Tomcat -> back to Filter (full-traffic: URL Pattern resets to /*, Traffic Gate switches back to header)
    await page.getByTestId('javagen-component').selectOption('filter');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/*');
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-name')).toBeVisible();

    // Spring MVC -> Interceptor (full-traffic, no URL Pattern) & Controller (standalone)
    await page.getByTestId('javagen-container').selectOption('spring_mvc');
    expect(await getSelectOptionValues(page, 'javagen-component')).toEqual([
      'spring_interceptor',
      'spring_jakarta_interceptor',
      'spring_controller',
      'spring_jakarta_controller',
      'spring_agent_framework_servlet',
    ]);
    await expect(page.getByTestId('javagen-component')).toHaveValue('spring_interceptor');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveCount(0);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-mode-none')).toBeDisabled();

    await page.getByTestId('javagen-component').selectOption('spring_controller');
    await expect(page.getByTestId('javagen-url-pattern')).toBeVisible();
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/noone');
    await expect(page.getByTestId('javagen-traffic-mode-none')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-mode-none')).toBeEnabled();

    // Jetty -> Listener / Filter / Servlet
    await page.getByTestId('javagen-container').selectOption('jetty');
    expect(await getSelectOptionValues(page, 'javagen-component')).toEqual([
      'listener',
      'jakarta_listener',
      'filter',
      'jakarta_filter',
      'servlet',
      'jakarta_servlet',
      'handler',
      'jakarta_handler',
      'customizer',
      'jetty_agent_handler',
      'websocket',
      'jakarta_websocket',
      'raw_websocket',
      'jakarta_raw_websocket',
    ]);
    await expect(page.getByTestId('javagen-component')).toHaveValue('listener');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveCount(0);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );

    await page.getByTestId('javagen-component').selectOption('filter');
    await expect(page.getByTestId('javagen-url-pattern')).toBeVisible();
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/*');
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );

    await page.getByTestId('javagen-component').selectOption('servlet');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/noone');
    await expect(page.getByTestId('javagen-traffic-mode-none')).toHaveAttribute(
      'aria-checked',
      'true'
    );

    // Undertow -> Listener / Filter / Servlet
    await page.getByTestId('javagen-container').selectOption('undertow');
    expect(await getSelectOptionValues(page, 'javagen-component')).toEqual([
      'listener',
      'jakarta_listener',
      'filter',
      'jakarta_filter',
      'websocket',
      'jakarta_websocket',
      'servlet',
      'jakarta_servlet',
      'raw_websocket',
      'jakarta_raw_websocket',
      'undertow_agent_servlet_handler',
    ]);
    await expect(page.getByTestId('javagen-component')).toHaveValue('listener');
    await expect(page.getByTestId('javagen-url-pattern')).toHaveCount(0);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );

    await page.getByTestId('javagen-component').selectOption('filter');
    await expect(page.getByTestId('javagen-url-pattern')).toBeVisible();
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );

    await page.getByTestId('javagen-component').selectOption('servlet');
    await expect(page.getByTestId('javagen-url-pattern')).toBeVisible();
    await expect(page.getByTestId('javagen-traffic-mode-none')).toHaveAttribute(
      'aria-checked',
      'true'
    );

    // --- 2b. Dirty state consistency between form and Generate button ---
    await page.getByTestId('javagen-container').selectOption('tomcat');
    await page.getByTestId('javagen-component').selectOption('filter');
    await expect(page.getByTestId('javagen-component')).toHaveValue('filter');
    await page.getByTestId('javagen-traffic-name').fill('X-Dirty-Gate');
    await page.getByTestId('javagen-traffic-value').fill('initial-val-1');

    // Before first generation in Advanced mode: Generate is dirty, no manual sync button
    await expect(page.getByTestId('javagen-generate-btn')).toHaveAttribute('data-dirty', 'true');
    await expect(page.getByTestId('javagen-generate-btn')).toContainText('Generate Artifact');
    await expect(page.getByTestId('javagen-sync-gate-btn')).toHaveCount(0);

    const firstGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const firstGenResp = await firstGenPromise;
    expect(firstGenResp.ok()).toBeTruthy();
    const firstGenData = await firstGenResp.json();
    expect(firstGenData.script.profile).toBe('javagen:tomcat-filter-defaultbase64');
    expect(firstGenData.script.connection_patch?.suggested_headers?.['X-Dirty-Gate']).toBe(
      'initial-val-1'
    );
    const firstDraftId: string = firstGenData.draft_id;
    expect(firstDraftId).toMatch(/^draft_/);
    expect(firstGenData.psk_hex).toBeUndefined();

    // Clean state: Generate marked up-to-date
    await expect(page.getByTestId('javagen-generate-btn')).toHaveAttribute('data-dirty', 'false');
    await expect(page.getByTestId('javagen-generate-btn')).toContainText('Generated');
    await expect(page.getByTestId('javagen-dirty-hint')).toHaveCount(0);
    await expect(page.getByTestId('javagen-sync-gate-btn')).toHaveCount(0);

    // Mutate form -> Generate flips dirty, dirty hint appears without duplicate regenerate button
    await page.getByTestId('javagen-traffic-value').fill('mutated-val-2');
    await expect(page.getByTestId('javagen-generate-btn')).toHaveAttribute('data-dirty', 'true');
    await expect(page.getByTestId('javagen-generate-btn')).toContainText('Regenerate Artifact');
    await expect(page.getByTestId('javagen-dirty-hint')).toBeVisible();
    await expect(page.getByTestId('script-artifact-stale-badge')).toBeVisible();
    await expect(page.getByTestId('script-card-regen-btn')).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'Regenerate Artifact' })).toHaveCount(1);

    // Regenerate -> clean state restored with updated connection_patch
    const secondGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const secondGenResp = await secondGenPromise;
    expect(secondGenResp.ok()).toBeTruthy();
    const secondGenData = await secondGenResp.json();
    expect(secondGenData.script.connection_patch?.suggested_headers?.['X-Dirty-Gate']).toBe(
      'mutated-val-2'
    );
    await expect(page.getByTestId('javagen-generate-btn')).toHaveAttribute('data-dirty', 'false');
    await expect(page.getByTestId('javagen-dirty-hint')).toHaveCount(0);
    await expect(page.getByTestId('script-artifact-stale-badge')).toHaveCount(0);

    // --- 2c. P0 Regression Guard C: PSK controls stay hidden and server-held draft_id is reused ---
    await expect(page.getByTestId('create-site-toggle-psk')).toHaveCount(0);
    await expect(page.getByTestId('create-site-psk-input')).toHaveCount(0);
    await expect(page.getByTestId('create-site-regen-psk')).toHaveCount(0);
    expect(secondGenData.draft_id).toBe(firstDraftId);
    expect(secondGenData.psk_hex).toBeUndefined();

    // --- 2d. P0 Regression Guard B: Advanced -> Generate -> switch back to Builtin Template without error ---
    await page.getByTestId('javagen-mode-builtin').click();
    await expect(page.getByTestId('builtin-awaiting-artifact')).toBeVisible();
    await expect(page.getByTestId('javagen-advanced-form')).toHaveCount(0);
    const builtinSwitchPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const builtinResp = await builtinSwitchPromise;
    expect(builtinResp.ok()).toBeTruthy();
    const builtinReqBody = builtinResp.request().postDataJSON();
    expect(builtinReqBody.java_options).toBeUndefined();
    expect(builtinReqBody.profile).toBe('jsp');
    const builtinData = await builtinResp.json();
    expect(builtinData.script.filename).toBe('noone.jsp');
    expect(builtinData.script.profile).toBe('jsp');
    expect(builtinData.script.available_profiles?.map((p: { id: string }) => p.id)).toEqual([
      'jsp',
      'jspx',
    ]);
    expect(builtinData.script.connection_patch).toBeUndefined();
    await expect(page.getByTestId('script-profile-select')).toHaveCount(0);

    await page.getByTestId('javagen-mode-advanced').click();
    await expect(page.getByTestId('javagen-awaiting-artifact')).toBeVisible();
    await page.getByTestId('javagen-mode-builtin').click();
    await expect(page.getByTestId('builtin-awaiting-artifact')).toBeVisible();
    const restoredBuiltinPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('builtin-generate-btn').click();
    const restoredBuiltinResp = await restoredBuiltinPromise;
    expect(restoredBuiltinResp.ok()).toBeTruthy();
    expect(restoredBuiltinResp.request().postDataJSON().profile).toBe('jsp');
    expect((await restoredBuiltinResp.json()).script.profile).toBe('jsp');

    await expect(page.getByTestId('javagen-advanced-form')).toHaveCount(0);
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();
    await expect(page.getByTestId('create-site-download-script')).toBeEnabled();
    await expect(page.getByTestId('create-site-modal').locator('[role="alert"]')).toHaveCount(0);

    expect(consoleErrors).toEqual([]);
  });

  test('3. 流量门控一键同步与持久化 E2E：header & req_param 同步、保存后 Edit Site 回显与修改/删除', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);

    await openNewSiteJava(page);
    await page.getByTestId('javagen-mode-advanced').click();

    // --- 3a-0. Default User-Agent + 6-letter token embeds inside realistic fake UA in Step 3 ---
    await page.getByTestId('javagen-container').selectOption('tomcat');
    await page.getByTestId('javagen-component').selectOption('filter');
    await ensureTrafficGateExpanded(page);
    await expect(page.getByTestId('javagen-traffic-name')).toHaveValue('User-Agent');
    const defaultToken = await page.getByTestId('javagen-traffic-value').inputValue();
    expect(defaultToken).toMatch(/^[A-Za-z]{6}$/);

    const defaultUaGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const defaultUaResp = await defaultUaGenPromise;
    expect(defaultUaResp.ok()).toBeTruthy();
    const defaultUaData = await defaultUaResp.json();
    const suggestedUA: string =
      defaultUaData.script.connection_patch?.suggested_headers?.['User-Agent'] || '';
    expect(suggestedUA).toMatch(/^Mozilla\/5\.0 \(/);
    const tokenPos = suggestedUA.indexOf(defaultToken);
    expect(tokenPos).toBeGreaterThan(0);
    expect(tokenPos + defaultToken.length).toBeLessThan(suggestedUA.length);

    // --- 3a. Header mode traffic gate emits suggested_headers ---
    await ensureTrafficGateExpanded(page);
    await page.getByTestId('javagen-traffic-mode-header').click();
    await page.getByTestId('javagen-traffic-name').fill('X-E2E-Gate');
    await page.getByTestId('javagen-traffic-value').fill('hdr-token-alpha');

    const hdrGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const hdrGenResp = await hdrGenPromise;
    expect(hdrGenResp.ok()).toBeTruthy();
    const hdrPatch = (await hdrGenResp.json()).script.connection_patch;
    expect(hdrPatch?.suggested_headers?.['X-E2E-Gate']).toBe('hdr-token-alpha');
    await expect(page.getByTestId('javagen-sync-gate-btn')).toHaveCount(0);

    // --- 3b. Switch to req_param mode, regenerate, emits suggested_query_params ---
    await ensureTrafficGateExpanded(page);
    await page.getByTestId('javagen-traffic-mode-req_param').click();
    await page.getByTestId('javagen-traffic-name').fill('e2e_gate_param');
    await page.getByTestId('javagen-traffic-value').fill('qry-token-beta');

    const qryGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const qryGenResp = await qryGenPromise;
    expect(qryGenResp.ok()).toBeTruthy();
    const qryPatch = (await qryGenResp.json()).script.connection_patch;
    expect(qryPatch?.suggested_query_params?.e2e_gate_param).toBe('qry-token-beta');

    // --- 3c. Pair site via CreateSiteModal: query gate pre-populates automatically from connection_patch ---
    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('JavaGen Gate Persist');
    await ensureAdvancedOptionsExpanded(page);
    await expect(page.getByTestId('custom-query-params-editor')).toBeVisible();
    await expect(page.getByTestId('custom-query-param-name-0')).toHaveValue('e2e_gate_param');
    await expect(page.getByTestId('custom-query-param-value-0')).toHaveValue('qry-token-beta');
    await page.getByTestId('toggle-custom-headers-btn').click();
    await page.getByTestId('add-custom-header-btn').click();
    await page.getByTestId('custom-header-name-0').fill('X-E2E-Gate');
    await page.getByTestId('custom-header-value-0').fill('hdr-token-alpha');

    const createPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createResp = await createPromise;
    expect(createResp.status()).toBe(201);
    const siteId: string = (await createResp.json()).site.id;

    // Reopen Edit Site modal
    await page.getByTestId('nav-home').click();
    await page.getByTestId(`site-actions-menu-${siteId}`).click();
    const getSitePromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'GET'
    );
    await page.getByTestId(`edit-site-${siteId}`).click();
    expect((await getSitePromise).ok()).toBeTruthy();
    await expect(page.getByTestId('edit-site-modal')).toBeVisible();
    await switchEditSiteTab(page, 'transport');

    await expect(page.getByTestId('custom-headers-editor')).toBeVisible();
    await expect(page.getByTestId('custom-header-name-0')).toHaveValue('X-E2E-Gate');
    await expect(page.getByTestId('custom-header-value-0')).toHaveValue('hdr-token-alpha');

    await expect(page.getByTestId('custom-query-params-editor')).toBeVisible();
    await expect(page.getByTestId('custom-query-param-name-0')).toHaveValue('e2e_gate_param');
    await expect(page.getByTestId('custom-query-param-value-0')).toHaveValue('qry-token-beta');

    // --- 3d. Modify custom header & query param in UI, save, and verify echo ---
    await page.getByTestId('custom-header-value-0').fill('hdr-token-modified');
    await page.getByTestId('custom-query-param-value-0').fill('qry-token-modified');
    const patchModifyPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'PATCH'
    );
    await page.getByTestId('create-site-submit').click();
    expect((await patchModifyPromise).ok()).toBeTruthy();

    await page.getByTestId(`site-actions-menu-${siteId}`).click();
    const getModifiedPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'GET'
    );
    await page.getByTestId(`edit-site-${siteId}`).click();
    expect((await getModifiedPromise).ok()).toBeTruthy();
    await switchEditSiteTab(page, 'transport');
    await expect(page.getByTestId('custom-header-value-0')).toHaveValue('hdr-token-modified');
    await expect(page.getByTestId('custom-query-param-value-0')).toHaveValue('qry-token-modified');

    // --- 3e. Delete both entries in UI, save, and verify removal persists ---
    await page.getByTestId('remove-custom-header-0').click();
    await page.getByTestId('remove-custom-query-param-0').click();
    await expect(page.getByTestId('custom-header-name-0')).toHaveCount(0);
    await expect(page.getByTestId('custom-query-param-name-0')).toHaveCount(0);

    const patchDeletePromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'PATCH'
    );
    await page.getByTestId('create-site-submit').click();
    expect((await patchDeletePromise).ok()).toBeTruthy();

    await page.getByTestId(`site-actions-menu-${siteId}`).click();
    const getDeletedPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'GET'
    );
    await page.getByTestId(`edit-site-${siteId}`).click();
    const deletedDetail = await (await getDeletedPromise).json();
    expect(deletedDetail.site.custom_headers).toBeUndefined();
    expect(deletedDetail.site.custom_query_params).toBeUndefined();

    // Expand both editors manually and verify 0 rows remain
    await switchEditSiteTab(page, 'transport');
    await page.getByTestId('toggle-custom-headers-btn').click();
    await expect(page.getByTestId('custom-header-name-0')).toHaveCount(0);
    await page.getByTestId('toggle-custom-query-params-btn').click();
    await expect(page.getByTestId('custom-query-param-name-0')).toHaveCount(0);

    expect(consoleErrors).toEqual([]);
  });

  test('3b. 编辑已有站点回显高级连接器 User-Agent 门控令牌且重生成不漂移 E2E', async ({ page }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);

    // 1. Create a Java site using Advanced Connector with default User-Agent + embedded token
    await openNewSiteJava(page);
    await page.getByTestId('javagen-mode-advanced').click();
    await ensureTrafficGateExpanded(page);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-name')).toHaveValue('User-Agent');
    await page.getByTestId('javagen-traffic-value').fill('lLAqLK');

    const firstGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const firstGenResp = await firstGenPromise;
    expect(firstGenResp.ok()).toBeTruthy();
    const initialUA: string =
      (await firstGenResp.json()).script.connection_patch?.suggested_headers?.['User-Agent'] || '';
    expect(initialUA).toContain('lLAqLK');
    expect(initialUA).toMatch(/^Mozilla\/5\.0 \(/);

    await page.getByTestId('generator-pair-site-btn').click();
    await expect(page.getByTestId('create-site-modal')).toBeVisible();
    await page.getByTestId('create-site-name').fill('JavaGen UA Site');
    await ensureAdvancedOptionsExpanded(page);
    await expect(page.getByTestId('custom-headers-editor')).toBeVisible();
    await expect(page.getByTestId('custom-header-name-0')).toHaveValue('User-Agent');
    await expect(page.getByTestId('custom-header-value-0')).toHaveValue(initialUA);
    const createPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/sites') && r.request().method() === 'POST'
    );
    await page.getByTestId('create-site-submit').click();
    const createResp = await createPromise;
    expect(createResp.status()).toBe(201);
    const siteId: string = (await createResp.json()).site.id;

    // 2. Reopen Edit Site modal: Transport tab has full UA, Script & Keys -> Advanced Connector hydrates "lLAqLK"
    await page.getByTestId('nav-home').click();
    await page.getByTestId(`site-actions-menu-${siteId}`).click();
    const getSitePromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'GET'
    );
    await page.getByTestId(`edit-site-${siteId}`).click();
    expect((await getSitePromise).ok()).toBeTruthy();
    await expect(page.getByTestId('edit-site-modal')).toBeVisible();

    await switchEditSiteTab(page, 'transport');
    await expect(page.getByTestId('custom-header-name-0')).toHaveValue('User-Agent');
    await expect(page.getByTestId('custom-header-value-0')).toHaveValue(initialUA);

    await switchEditSiteTab(page, 'script');
    await page.getByTestId('javagen-mode-advanced').click();
    await ensureTrafficGateExpanded(page);
    await expect(page.getByTestId('javagen-traffic-mode-header')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-traffic-name')).toHaveValue('User-Agent');
    await expect(page.getByTestId('javagen-traffic-value')).toHaveValue('lLAqLK');

    // 3. Regenerating with the same token keeps the original User-Agent unchanged and leaves modal clean
    const regenSamePromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/script`) && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const regenSameResp = await regenSamePromise;
    expect(regenSameResp.ok()).toBeTruthy();
    const regenSameData = await regenSameResp.json();
    expect(regenSameData.connection_patch?.suggested_headers?.['User-Agent']).toBe(initialUA);

    await switchEditSiteTab(page, 'transport');
    await expect(page.getByTestId('custom-header-value-0')).toHaveValue(initialUA);

    // 4. Editing gate token to a new value updates Transport User-Agent and persists across reopen
    await switchEditSiteTab(page, 'script');
    await ensureTrafficGateExpanded(page);
    await page.getByTestId('javagen-traffic-value').fill('AbCdEf');
    const regenChangedPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}/script`) && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const regenChangedResp = await regenChangedPromise;
    expect(regenChangedResp.ok()).toBeTruthy();
    const updatedUA: string =
      (await regenChangedResp.json()).connection_patch?.suggested_headers?.['User-Agent'] || '';
    expect(updatedUA).toContain('AbCdEf');
    expect(updatedUA).not.toContain('lLAqLK');

    await switchEditSiteTab(page, 'transport');
    await expect(page.getByTestId('custom-header-value-0')).toHaveValue(updatedUA);

    const patchPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'PATCH'
    );
    await page.getByTestId('create-site-submit').click();
    expect((await patchPromise).ok()).toBeTruthy();
    await expect(page.getByTestId('edit-site-modal')).toHaveCount(0);

    await page.getByTestId(`site-actions-menu-${siteId}`).click();
    const getUpdatedPromise = page.waitForResponse(
      (r) => r.url().endsWith(`/api/sites/${siteId}`) && r.request().method() === 'GET'
    );
    await page.getByTestId(`edit-site-${siteId}`).click();
    expect((await getUpdatedPromise).ok()).toBeTruthy();
    await switchEditSiteTab(page, 'script');
    await page.getByTestId('javagen-mode-advanced').click();
    await ensureTrafficGateExpanded(page);
    await expect(page.getByTestId('javagen-traffic-name')).toHaveValue('User-Agent');
    await expect(page.getByTestId('javagen-traffic-value')).toHaveValue('AbCdEf');

    expect(consoleErrors).toEqual([]);
  });

  test('4. 文本产物与二进制产物渲染/下载 E2E：packer=jsp/base64 预览/复制/下载；packer=class manifest/禁用Copy/CAFEBABE 下载', async ({
    page,
    context,
    browserName,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    if (browserName === 'chromium') {
      await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    }

    await installClipboardSpy(page);

    await page.goto(server.baseURL);
    await openNewSiteJava(page);
    await page.getByTestId('javagen-mode-advanced').click();

    // --- 4a. packer = jsp: source preview, copy, download ---
    await page.getByTestId('javagen-container').selectOption('tomcat');
    await page.getByTestId('javagen-component').selectOption('filter');
    await selectPacker(page, 'JSP', 'ClassLoaderJSP');

    const jspGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const jspResp = await jspGenPromise;
    expect(jspResp.ok()).toBeTruthy();
    const jspScript = (await jspResp.json()).script;
    expect(jspScript.filename).toMatch(/\.jsp$/);
    expect(jspScript.content).toContain('<%');
    await expect(page.getByTestId('create-site-script-panel')).toContainText(jspScript.filename);
    await expect(page.getByTestId('wizard-inline-deploy-guide')).toBeVisible();
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('script-binary-manifest')).toHaveCount(0);
    await expect(page.getByTestId('script-artifact-size')).toBeVisible();
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();

    // Verify Deploy Guide is selectable and supports per-field copy (without copy-all or Target/Packer/Deploy copy buttons)
    const deployGuideUserSelect = await page
      .getByTestId('wizard-inline-deploy-guide')
      .evaluate((el) => getComputedStyle(el).userSelect);
    expect(deployGuideUserSelect).toBe('text');
    await expect(page.getByTestId('wizard-inline-deploy-guide-copy')).toHaveCount(0);
    await expect(page.getByTestId('wizard-inline-deploy-guide-copy-target')).toHaveCount(0);
    await expect(page.getByTestId('wizard-inline-deploy-guide-copy-packer')).toHaveCount(0);
    await expect(page.getByTestId('wizard-inline-deploy-guide-copy-deploy')).toHaveCount(0);

    const connectorClassMatch = (jspScript.deploy_guide as string).match(
      /^Connector Class:\s+(.+)$/m
    );
    const injectorClassMatch = (jspScript.deploy_guide as string).match(
      /^Injector Class:\s+(.+)$/m
    );
    expect(connectorClassMatch?.[1]).toBeTruthy();
    expect(injectorClassMatch?.[1]).toBeTruthy();

    await page.getByTestId('wizard-inline-deploy-guide-copy-connector-class').click();
    expect(await readCopiedText(page)).toBe(connectorClassMatch![1].trim());

    await page.getByTestId('wizard-inline-deploy-guide-copy-injector-class').click();
    expect(await readCopiedText(page)).toBe(injectorClassMatch![1].trim());

    await page.getByTestId('create-site-copy-script').click();
    await expect(page.getByTestId('toast-container')).toContainText(
      `Copied ${jspScript.filename} to clipboard`
    );
    expect(await readCopiedText(page)).toBe(jspScript.content);

    const [jspDownload] = await Promise.all([
      page.waitForEvent('download'),
      page.getByTestId('create-site-download-script').click(),
    ]);
    expect(jspDownload.suggestedFilename()).toBe(jspScript.filename);
    const jspBytes = await readDownloadBuffer(jspDownload);
    expect(jspBytes.toString('utf8')).toBe(jspScript.content);

    // --- 4b. packer = base64: no inline source, copy & download ---
    await selectPacker(page, 'Base64', 'DefaultBase64');
    const b64GenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const b64Resp = await b64GenPromise;
    expect(b64Resp.ok()).toBeTruthy();
    const b64Script = (await b64Resp.json()).script;
    expect(b64Script.filename).toMatch(/\.b64\.txt$/);
    // Base64 text decodes to a JVM classfile starting with 0xCAFEBABE
    const decodedFromB64Text = Buffer.from(b64Script.content.trim(), 'base64');
    expect(decodedFromB64Text.subarray(0, 4).toString('hex')).toBe('cafebabe');

    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('script-binary-manifest')).toHaveCount(0);
    await expect(page.getByTestId('script-artifact-size')).toBeVisible();
    await expect(page.getByTestId('create-site-copy-script')).toBeEnabled();

    await page.getByTestId('create-site-copy-script').click();
    await expect(page.getByTestId('toast-container')).toContainText(
      `Copied ${b64Script.filename} to clipboard`
    );
    expect(await readCopiedText(page)).toBe(b64Script.content);

    const [b64Download] = await Promise.all([
      page.waitForEvent('download'),
      page.getByTestId('create-site-download-script').click(),
    ]);
    expect(b64Download.suggestedFilename()).toBe(b64Script.filename);
    const b64Bytes = await readDownloadBuffer(b64Download);
    expect(b64Bytes.toString('utf8')).toBe(b64Script.content);

    // --- 4c. packer = class: metadata in card (filename, size, SHA-256), Copy disabled, download starts with 0xCAFEBABE ---
    await selectPacker(page, 'class', 'class');
    const classGenPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const classResp = await classGenPromise;
    expect(classResp.ok()).toBeTruthy();
    const classScript = (await classResp.json()).script;
    const primaryArt = classScript.artifacts?.[0];
    expect(primaryArt).toBeTruthy();
    expect(primaryArt.encoding).toBe('base64');
    expect(primaryArt.filename).toMatch(/\.class$/);
    const expectedClassBytes = Buffer.from(primaryArt.content, 'base64');
    expect(expectedClassBytes.length).toBeGreaterThan(100);

    // Artifact card displays filename, size, and SHA-256; source tab & box removed; Copy disabled
    await expectNoLegacyInlineScriptPreview(page);
    await expect(page.getByTestId('script-binary-manifest')).toHaveCount(0);
    const artifactPanel = page.getByTestId('create-site-script-panel');
    await expect(artifactPanel).toContainText(primaryArt.filename);
    await expect(page.getByTestId('script-artifact-size')).toBeVisible();
    await expect(page.getByTestId('script-artifact-sha256')).toContainText(
      primaryArt.sha256.slice(0, 16)
    );
    await expect(page.getByTestId('create-site-copy-script')).toBeDisabled();
    await expect(page.getByTestId('create-site-download-script')).toBeEnabled();

    // Download binary .class and verify first 4 bytes are 0xCAFEBABE + SHA-256 matches
    const [classDownload] = await Promise.all([
      page.waitForEvent('download'),
      page.getByTestId('create-site-download-script').click(),
    ]);
    expect(classDownload.suggestedFilename()).toBe(primaryArt.filename);
    const downloadedClassBytes = await readDownloadBuffer(classDownload);
    expect(downloadedClassBytes.length).toBe(expectedClassBytes.length);
    expect(downloadedClassBytes.subarray(0, 4).toString('hex')).toBe('cafebabe');
    const actualSha256 = crypto.createHash('sha256').update(downloadedClassBytes).digest('hex');
    expect(actualSha256).toBe(primaryArt.sha256);

    expect(consoleErrors).toEqual([]);
  });

  test('1g. 原生 Dubbo 组件 E2E：协议模板过滤、真实生成与混淆、门控约束、Java 8+ JDK 约束与模板库反向跳转', async ({
    page,
  }) => {
    const consoleErrors = attachConsoleErrorCollector(page);
    await page.goto(server.baseURL);

    await openGenerator(page);
    await page.getByTestId('wizard-runtime-card-java').click();
    await page.getByTestId('javagen-mode-advanced').click();
    await expect(page.getByTestId('javagen-advanced-form')).toBeVisible();

    // Verify Java 8+ containers/components disable JDK 6 and auto-upgrade JDK 6 -> JDK 8
    const java8Targets: Array<{ container: string; component?: string }> = [
      { container: 'dubbo', component: 'dubbo_filter' },
      { container: 'dubbo', component: 'triple_service' },
      { container: 'grpc' },
      { container: 'spring_cloud_gateway' },
      { container: 'spring_webflux', component: 'scg_global_filter' },
      { container: 'xxljob' },
      { container: 'quartz' },
    ];
    for (const target of java8Targets) {
      await page.getByTestId('javagen-container').selectOption('tomcat');
      await page.getByTestId('javagen-component').selectOption('filter');
      await expect(
        page.getByTestId('javagen-target-jdk').locator('option[value="6"]')
      ).toBeEnabled();
      await page.getByTestId('javagen-target-jdk').selectOption('6');
      await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('6');

      await page.getByTestId('javagen-container').selectOption(target.container);
      if (target.component) {
        await page.getByTestId('javagen-component').selectOption(target.component);
      }
      await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('8');
      await expect(
        page.getByTestId('javagen-target-jdk').locator('option[value="6"]')
      ).toBeDisabled();
    }

    await page.getByTestId('javagen-container').selectOption('dubbo');
    await page.getByTestId('javagen-component').selectOption('dubbo_filter');
    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-dubbo-tcp-v1');
    const dubboProfiles = await getSelectOptionValues(page, 'generator-profile-select');
    expect(dubboProfiles).toContain('nnep-dubbo-tcp-v1');
    expect(dubboProfiles).not.toContain('nnep-http-raw-v1');
    expect(dubboProfiles).not.toContain('nnep-ws-channel-v1');
    await expect(page.getByTestId('javagen-dubbo-protocol-hint')).toBeVisible();
    await expect(page.getByTestId('javagen-target-jdk')).toHaveValue('8');
    await expect(
      page.getByTestId('javagen-target-jdk').locator('option[value="6"]')
    ).toBeDisabled();

    await expect(page.getByTestId('javagen-traffic-gate-badge')).toContainText(
      /Profile match|以模板规则为准/
    );
    await ensureTrafficGateExpanded(page);
    await expect(page.getByTestId('javagen-traffic-gate-profile-override-note')).toBeVisible();
    await expect(page.getByTestId('javagen-traffic-mode-header')).toBeDisabled();
    await expect(page.getByTestId('javagen-traffic-mode-req_param')).toBeDisabled();

    // Real generation for dubbo_exporter
    await page.getByTestId('javagen-component').selectOption('dubbo_exporter');
    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-dubbo-tcp-v1');
    const exporterPreviewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const exporterResponse = await exporterPreviewPromise;
    expect(exporterResponse.ok()).toBeTruthy();
    const exporterReq = exporterResponse.request().postDataJSON() as {
      traffic_profile_id?: string;
      java_options?: { component?: string };
    };
    expect(exporterReq.java_options?.component).toBe('dubbo_exporter');
    expect(exporterReq.traffic_profile_id).toBe('nnep-dubbo-tcp-v1');
    const exporterScript = (await exporterResponse.json()).script as GeneratedJavaArtifact & {
      traffic_profile_id?: string;
      traffic_profile?: { id?: string };
    };
    expect(exporterScript.filename).toBeTruthy();
    expect(exporterScript.content.length).toBeGreaterThan(0);
    expect(exporterScript.traffic_profile_id).toBe('nnep-dubbo-tcp-v1');
    expect(exporterScript.traffic_profile?.id).toBe('nnep-dubbo-tcp-v1');

    // Real generation for dubbo_service with obfuscation enabled
    const buildOptionsToggle = page.getByTestId('javagen-build-options-toggle');
    if ((await buildOptionsToggle.getAttribute('aria-expanded')) !== 'true') {
      await buildOptionsToggle.click();
    }
    await page.getByTestId('javagen-obfuscation-switch').click();
    await expect(page.getByTestId('javagen-obfuscation-switch')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await page.getByTestId('javagen-component').selectOption('dubbo_service');
    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-dubbo-tcp-v1');
    const servicePreviewPromise = page.waitForResponse(
      (r) => r.url().endsWith('/api/scripts/preview') && r.request().method() === 'POST'
    );
    await page.getByTestId('javagen-generate-btn').click();
    const serviceResp = await servicePreviewPromise;
    expect(serviceResp.ok()).toBeTruthy();
    const serviceReq = serviceResp.request().postDataJSON();
    expect(serviceReq.java_options.component).toBe('dubbo_service');
    expect(serviceReq.java_options.obfuscation).toEqual({ enabled: true });
    expect(serviceReq.traffic_profile_id).toBe('nnep-dubbo-tcp-v1');
    const serviceScript = (await serviceResp.json()).script as GeneratedJavaArtifact & {
      traffic_profile_id?: string;
      traffic_profile?: { id?: string };
    };
    expect(serviceScript.filename).toBeTruthy();
    expect(serviceScript.content.length).toBeGreaterThan(0);
    expect(serviceScript.traffic_profile_id).toBe('nnep-dubbo-tcp-v1');
    expect(serviceScript.traffic_profile?.id).toBe('nnep-dubbo-tcp-v1');

    await page.getByTestId('javagen-component').selectOption('triple_service');
    await expect(page.getByTestId('javagen-triple-protocol-hint')).toBeVisible();
    await expect(page.getByTestId('javagen-url-pattern')).toHaveValue('/noone.TripleService');
    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-http-raw-v1');
    expect(await getSelectOptionValues(page, 'generator-profile-select')).not.toContain(
      'nnep-dubbo-tcp-v1'
    );
    await expect(
      page.getByTestId('javagen-target-jdk').locator('option[value="6"]')
    ).toBeDisabled();

    await page.getByTestId('nav-traffic-profiles').click();
    await expect(page.getByTestId('traffic-profiles-view')).toBeVisible();
    await page.getByTestId('traffic-profile-card-nnep-dubbo-tcp-v1').click();
    await page.getByTestId('tp-open-generator-btn').click();
    await expect(page.getByTestId('generator-view')).toBeVisible();
    await expect(page.getByTestId('wizard-runtime-card-java')).toHaveAttribute(
      'aria-checked',
      'true'
    );
    await expect(page.getByTestId('javagen-advanced-form')).toBeVisible();
    await expect(page.getByTestId('javagen-container')).toHaveValue('dubbo');
    await expect(page.getByTestId('javagen-component')).toHaveValue('dubbo_filter');
    await expect(page.getByTestId('generator-profile-select')).toHaveValue('nnep-dubbo-tcp-v1');

    expect(consoleErrors).toEqual([]);
  });
});
