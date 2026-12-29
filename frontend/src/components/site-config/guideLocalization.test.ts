import assert from 'node:assert/strict';
import test from 'node:test';

import {
  localizeGuideFieldLabel,
  localizeGuideHeading,
  localizeGuideText,
} from './guideLocalization.ts';

test('localizeGuideHeading localizes runtime guide headings in zh while preserving inline backticks', () => {
  assert.equal(localizeGuideHeading('Native `node:http`', 'zh'), '原生 `node:http`');
  assert.equal(localizeGuideHeading('Native `node:http`', 'en'), 'Native `node:http`');
  assert.equal(
    localizeGuideHeading('ASP.NET Core Deployment Guide', 'zh'),
    'ASP.NET Core 部署指南'
  );
  assert.equal(
    localizeGuideHeading('PHP Auto-Prepend Rollback Guide', 'zh'),
    'PHP 自动预加载（auto_prepend_file）回滚指南'
  );
  assert.equal(
    localizeGuideHeading('Java (Tomcat 9 / Tomcat 10) Deployment Guide', 'zh'),
    'Java（Tomcat 9 / Tomcat 10）部署指南'
  );
});

test('localizeGuideFieldLabel and localizeGuideText replace internal terms with UI terms in zh', () => {
  assert.equal(localizeGuideFieldLabel('Component Class', 'zh'), '组件类名');
  assert.equal(localizeGuideFieldLabel('Traffic Gate', 'zh'), '流量门控');
  assert.equal(localizeGuideFieldLabel('Traffic Gate', 'en'), 'Traffic Gate');

  const dotnetRollback = localizeGuideText(
    'Disable or remove `NoOneStartupFilter` at runtime via `dotnet.container`, or remove the host registration snippet.',
    'zh'
  );
  assert.doesNotMatch(dotnetRollback, /dotnet\.container/);
  assert.match(dotnetRollback, /容器组件/);
  assert.match(dotnetRollback, /`NoOneStartupFilter`/);

  const javaStep = localizeGuideText(
    'Enter the endpoint URL in NoOne Control (e.g., `http://<host>:8080/noone.jsp` or `https://<host>/noone.jsp`) and click "Test Connection" or "Save & Enter Site".',
    'zh'
  );
  assert.doesNotMatch(javaStep, /NoOne Control/);
  assert.doesNotMatch(javaStep, /Save & Enter Site/);
  assert.match(javaStep, /配对目标 URL/);
  assert.match(javaStep, /保存并进入站点/);
});
