import assert from 'node:assert/strict';
import test from 'node:test';

import { classifyError } from '../../lib/errors.ts';
import { sanitizeConnectionTestError } from './connectionTestError.ts';
import {
  consumePendingPairGeneratorPreference,
  resolveSiteScriptDefaults,
  stashPendingPairGeneratorPreference,
} from './siteGeneratorPrefs.ts';
import type { GeneratorHistoryEntry, Site } from '../../types.ts';

function makeSite(patch: Partial<Site>): Site {
  return {
    id: 'site-1',
    group_id: 'default',
    name: 'Test Site',
    runtime: 'dotnet',
    endpoint: 'http://127.0.0.1:5000/',
    tls_verify: false,
    credential_ref: 'cred-1',
    credential_bound: true,
    created_at: '2026-12-29T00:00:00Z',
    protocol: 'http',
    tls_mode: 'http',
    status: 'connected',
    snapshot_count: 1,
    ...patch,
  };
}

test('resolveSiteScriptDefaults infers ASP.NET Core .NET 8 for Linux ASP.NET Core sites (DNT-03)', () => {
  const site = makeSite({
    runtime: 'dotnet',
    endpoint: 'http://127.0.0.1:41100/',
    host_os: { os_family: 'linux', os_name: 'Debian GNU/Linux' },
    runtime_info: { version: '8.0.34', container: 'aspnet-core' },
  });

  const resolved = resolveSiteScriptDefaults(site);
  assert.equal(resolved.dotnetGenMode, 'builtin');
  assert.equal(resolved.scriptProfile, 'aspnet-core');
  assert.equal(resolved.dotnetTargetVersion, 'net8');
  assert.equal(resolved.explicitRequest, true);
});

test('resolveSiteScriptDefaults infers IIS ASMX / ASHX and .NET 4.5+ target version', () => {
  const asmxSite = makeSite({
    runtime: 'dotnet',
    endpoint: 'http://192.168.15.84/noone.asmx',
    host_os: { os_family: 'windows' },
    runtime_info: { version: '4.8.4762.0', container: 'iis' },
  });

  const resolved = resolveSiteScriptDefaults(asmxSite);
  assert.equal(resolved.scriptProfile, 'iis-asmx');
  assert.equal(resolved.dotnetTargetVersion, 'net45');
  assert.equal(resolved.explicitRequest, true);
});

test('resolveSiteScriptDefaults restores saved Java advanced connector preference (JAVA-09)', () => {
  const site = makeSite({
    runtime: 'java',
    endpoint: 'http://127.0.0.1:8080/api',
    traffic_profile_id: 'nnep-json-api-v1',
    traffic_profile_hash: 'hash-json',
  });

  const resolved = resolveSiteScriptDefaults(site, {
    javaGenAvailable: true,
    savedPref: {
      runtime: 'java',
      javaGenMode: 'advanced',
      javaOpts: {
        container: 'spring_mvc',
        component: 'spring_agent_framework_servlet',
        target_jdk: 17,
        packer: 'AgentJar',
        shell_tool: 'noone',
      },
    },
  });

  assert.equal(resolved.javaGenMode, 'advanced');
  assert.equal(resolved.javaOpts.container, 'spring_mvc');
  assert.equal(resolved.javaOpts.component, 'spring_agent_framework_servlet');
  assert.equal(resolved.javaOpts.packer, 'AgentJar');
  assert.equal(resolved.explicitRequest, true);
});

test('resolveSiteScriptDefaults falls back to matching generator history for Java advanced connector', () => {
  const site = makeSite({
    runtime: 'java',
    endpoint: 'http://127.0.0.1:8080/spring-app',
    traffic_profile_id: 'nnep-http-raw-v1',
    traffic_profile_hash: 'hash-raw',
  });

  const history: GeneratorHistoryEntry[] = [
    {
      id: 'h-1',
      created_at: '2026-12-29T01:00:00Z',
      runtime: 'java',
      mode: 'javagen',
      profile_id: 'spring_mvc/spring_agent_framework_servlet/AgentJar',
      traffic_profile_id: 'nnep-http-raw-v1',
      traffic_profile_hash: 'hash-raw',
      filename: 'agent.jar',
      sha256: 'abc',
      byte_size: 1024,
      java_options: {
        container: 'spring_mvc',
        component: 'spring_agent_framework_servlet',
        target_jdk: 11,
        packer: 'AgentJar',
        shell_tool: 'noone',
      },
      script: {
        runtime: 'java',
        filename: 'agent.jar',
        content_type: 'application/java-archive',
        content: '',
        deploy_guide: '',
        rollback_guide: '',
        sha256: 'abc',
      },
    },
  ];

  const resolved = resolveSiteScriptDefaults(site, { history, javaGenAvailable: true });
  assert.equal(resolved.javaGenMode, 'advanced');
  assert.equal(resolved.javaOpts.container, 'spring_mvc');
  assert.equal(resolved.javaOpts.component, 'spring_agent_framework_servlet');
  assert.equal(resolved.javaOpts.packer, 'AgentJar');
});

test('stashPendingPairGeneratorPreference consumes once and respects runtime match', () => {
  stashPendingPairGeneratorPreference({
    runtime: 'java',
    javaGenMode: 'advanced',
    javaOpts: { container: 'tomcat', component: 'filter', target_jdk: 8, packer: 'DefaultBase64' },
  });
  assert.equal(consumePendingPairGeneratorPreference('dotnet'), null);

  stashPendingPairGeneratorPreference({
    runtime: 'dotnet',
    scriptProfile: 'aspnet-core',
    dotnetTargetVersion: 'net8',
    dotnetGenMode: 'builtin',
  });
  const pref = consumePendingPairGeneratorPreference('dotnet');
  assert.ok(pref);
  assert.equal(pref.scriptProfile, 'aspnet-core');
  assert.equal(consumePendingPairGeneratorPreference('dotnet'), null);
});

test('sanitizeConnectionTestError hides offline cached mode suggestions in CreateSiteModal (NODE-02)', () => {
  const errZh = classifyError(new Error('connect ECONNREFUSED 127.0.0.1:41315'), 'zh');
  const sanitizedZh = sanitizeConnectionTestError(
    errZh,
    false,
    '核对目标监听地址（容器或远端服务请监听 0.0.0.0）与端口映射后重试连接。'
  );
  assert.equal(sanitizedZh.recommendedActions.includes('view_cached'), false);
  assert.equal(
    sanitizedZh.nextSteps.some((step) => /离线缓存|历史快照/.test(step)),
    false
  );

  const errEn = classifyError(new Error('connect ECONNREFUSED 127.0.0.1:41315'), 'en');
  const sanitizedEn = sanitizeConnectionTestError(
    errEn,
    false,
    'Verify the target bind address (use 0.0.0.0 for container or remote hosts) and port mapping, then retry.'
  );
  assert.equal(sanitizedEn.recommendedActions.includes('view_cached'), false);
  assert.equal(
    sanitizedEn.nextSteps.some((step) => /cached mode|offline snapshot/i.test(step)),
    false
  );
});
