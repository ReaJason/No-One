import assert from 'node:assert/strict';
import test from 'node:test';

import {
  ApiError,
  buildBoundaryAppError,
  classifyError,
  formatErrorMessage,
  runtimesMatch,
  type ErrorCategory,
} from './errors.ts';

test('classifies all required connection and runtime error categories with actionable next steps', () => {
  const cases: Array<{
    name: string;
    input: unknown;
    wantCategory: ErrorCategory;
  }> = [
    {
      name: 'structured connection_refused',
      input: new ApiError(
        'connection_refused',
        'dial tcp 127.0.0.1:19999: connect: connection refused',
        502
      ),
      wantCategory: 'connection_refused',
    },
    {
      name: 'legacy network_error with Go connection refused',
      input: new ApiError(
        'network_error',
        'Post "http://127.0.0.1:19999/dead.php": dial tcp 127.0.0.1:19999: connect: connection refused',
        502
      ),
      wantCategory: 'connection_refused',
    },
    {
      name: 'structured dns_failed',
      input: new ApiError('dns_failed', 'dial tcp: lookup missing.invalid: no such host', 502),
      wantCategory: 'dns_failed',
    },
    {
      name: 'legacy network_error with Go DNS error',
      input: new ApiError(
        'network_error',
        'Post "http://bad.invalid": dial tcp: lookup bad.invalid: no such host',
        502
      ),
      wantCategory: 'dns_failed',
    },
    {
      name: 'timeout',
      input: new ApiError('timeout', 'context deadline exceeded (Client.Timeout exceeded)', 504),
      wantCategory: 'timeout',
    },
    {
      name: 'tls_verify_failed',
      input: new ApiError(
        'tls_verify_failed',
        'x509: certificate signed by unknown authority',
        502
      ),
      wantCategory: 'tls_failed',
    },
    {
      name: 'auth_failed via unauthenticated_response',
      input: new ApiError('unauthenticated_response', 'invalid NNEP response frame', 502),
      wantCategory: 'auth_failed',
    },
    {
      name: 'auth_failed via credential_missing',
      input: new ApiError('credential_missing', 'secret not found', 412),
      wantCategory: 'auth_failed',
    },
    {
      name: 'runtime_mismatch',
      input: { code: 'runtime_mismatch', message: 'expected=php, reported=java-17' },
      wantCategory: 'runtime_mismatch',
    },
    {
      name: 'script_not_deployed structured',
      input: new ApiError('script_not_deployed', 'endpoint returned HTTP 404 (text/html)', 502),
      wantCategory: 'script_not_deployed',
    },
    {
      name: 'script_not_deployed from legacy unauthenticated_response 404',
      input: new ApiError(
        'unauthenticated_response',
        'endpoint returned invalid NNEP response HTTP 404 (text/html): bad status',
        502
      ),
      wantCategory: 'script_not_deployed',
    },
    {
      name: 'proxy_failed structured',
      input: new ApiError(
        'proxy_failed',
        'proxyconnect tcp: dial tcp 127.0.0.1:8080: connect: connection refused',
        502
      ),
      wantCategory: 'proxy_failed',
    },
    {
      name: 'proxy_failed from legacy network_error proxyconnect',
      input: new ApiError(
        'network_error',
        'Post "http://target/noone.php": proxyconnect tcp: dial tcp 127.0.0.1:8080: connect: connection refused',
        502
      ),
      wantCategory: 'proxy_failed',
    },
    {
      name: 'proxy_failed from socks connect failure',
      input: new ApiError(
        'network_error',
        'Post "http://target/noone.php": socks connect tcp 127.0.0.1:1080->target:80: dial tcp 127.0.0.1:1080: connect: connection refused',
        502
      ),
      wantCategory: 'proxy_failed',
    },
    {
      name: 'proxy_failed from invalid_proxy',
      input: new ApiError(
        'invalid_proxy',
        'proxy scheme must be http://, https://, socks5://, or socks5h://',
        400
      ),
      wantCategory: 'proxy_failed',
    },
  ];

  for (const tc of cases) {
    for (const locale of ['zh', 'en'] as const) {
      const info = classifyError(tc.input, locale);
      assert.equal(info.category, tc.wantCategory, `${tc.name} (${locale})`);
      assert.ok(info.title.length > 0, `${tc.name} (${locale}) missing title`);
      assert.ok(info.summary.length > 0, `${tc.name} (${locale}) missing summary`);
      assert.ok(info.nextSteps.length > 0, `${tc.name} (${locale}) missing nextSteps`);
      assert.equal(info.nextStep, info.nextSteps[0]);
      const formatted = formatErrorMessage(info, locale);
      assert.ok(
        !formatted.includes('dial tcp'),
        `${tc.name} (${locale}) leaked Go dial error: ${formatted}`
      );
      assert.ok(
        !formatted.includes('network_error'),
        `${tc.name} (${locale}) leaked raw error code: ${formatted}`
      );
      assert.ok(
        !formatted.startsWith('['),
        `${tc.name} (${locale}) used [code] prefix: ${formatted}`
      );
    }
  }
});

test('auth failure copy identifies the current NNEP/5.0 protocol', () => {
  const err = new ApiError('unauthenticated_response', 'invalid NNEP response frame', 502);

  assert.equal(
    classifyError(err, 'en').summary,
    'The target did not complete NNEP/5.0 authentication.'
  );
  assert.equal(classifyError(err, 'zh').summary, '目标未通过 NNEP/5.0 协议认证握手。');
});

test('unknown errors do not display raw [code] message to end users while preserving technicalDetail', () => {
  const err = new ApiError('mystery_backend_fault', 'internal panic at line 42', 500);

  const zh = classifyError(err, 'zh');
  assert.equal(zh.category, 'unknown');
  assert.ok(!zh.summary.includes('mystery_backend_fault'));
  assert.ok(!zh.summary.includes('internal panic'));
  assert.ok(zh.nextSteps.length > 0);
  assert.equal(zh.technicalDetail, '[mystery_backend_fault] internal panic at line 42');
  const zhFormatted = formatErrorMessage(zh, 'zh');
  assert.ok(!zhFormatted.includes('[mystery_backend_fault]'));

  const en = classifyError(err, 'en');
  assert.equal(en.category, 'unknown');
  assert.ok(!en.summary.includes('mystery_backend_fault'));
  assert.ok(en.nextSteps.length > 0);
  assert.equal(en.technicalDetail, '[mystery_backend_fault] internal panic at line 42');
});

test('bare stored error codes like site.last_error classify cleanly', () => {
  const info = classifyError('connection_refused', 'zh');
  assert.equal(info.category, 'connection_refused');
  assert.equal(info.title, '连接被拒绝');
  assert.equal(info.technicalDetail, 'connection_refused');

  const legacy = classifyError('network_error', 'zh');
  assert.equal(legacy.category, 'network_error');
  assert.equal(legacy.title, '网络连接异常');
});

test('runtimesMatch normalizes runtime families consistently with Go backend', () => {
  assert.equal(runtimesMatch('nodejs', 'node-22.1.0'), true);
  assert.equal(runtimesMatch('nodejs', 'node v22.1.0'), true);
  assert.equal(runtimesMatch('php', 'PHP 8.4.1'), true);
  assert.equal(runtimesMatch('php', 'php 8.3.6'), true);
  assert.equal(runtimesMatch('java', 'java-17'), true);
  assert.equal(runtimesMatch('java', 'java 1.8.0_342'), true);
  assert.equal(runtimesMatch('dotnet', '.NET 8.0'), true);
  assert.equal(runtimesMatch('dotnet', 'dotnet 8.0.0'), true);
  assert.equal(runtimesMatch('asp', 'JScript 5.8'), true);
  assert.equal(runtimesMatch('java', '1.8.0_342'), true);
  assert.equal(runtimesMatch('php', '8.3.6'), true);
  assert.equal(runtimesMatch('nodejs', '1.8.0_342'), false);
  assert.equal(runtimesMatch('dotnet', '8.3.6'), false);
  assert.equal(runtimesMatch('asp', '1.8.0_342'), false);
  assert.equal(runtimesMatch('php', 'java-17'), false);
  assert.equal(runtimesMatch('php', 'java 1.8.0_342'), false);
  assert.equal(runtimesMatch('java', 'php 8.3.6'), false);
  assert.equal(runtimesMatch('nodejs', 'php-8.3'), false);
});

test('classifies database-specific error codes with bilingual titles, next steps, and SQLSTATE technical details', () => {
  const cases: Array<{ code: string; status: number; wantCategory: ErrorCategory }> = [
    { code: 'connection_lost', status: 502, wantCategory: 'network_error' },
    { code: 'driver_missing', status: 502, wantCategory: 'plugin_error' },
    { code: 'driver_load_failed', status: 502, wantCategory: 'plugin_error' },
    { code: 'driver_jvm_incompatible', status: 502, wantCategory: 'plugin_error' },
    { code: 'provider_missing', status: 502, wantCategory: 'plugin_error' },
    { code: 'cli_missing', status: 502, wantCategory: 'plugin_error' },
    { code: 'constraint_violation', status: 409, wantCategory: 'invalid_config' },
    { code: 'transaction_state_error', status: 409, wantCategory: 'invalid_config' },
    { code: 'worker_affinity_lost', status: 409, wantCategory: 'network_error' },
    { code: 'session_not_found', status: 404, wantCategory: 'network_error' },
    { code: 'session_expired', status: 410, wantCategory: 'network_error' },
    { code: 'read_only_violation', status: 403, wantCategory: 'permission_denied' },
    { code: 'cancelled', status: 499, wantCategory: 'canceled' },
    { code: 'export_cancelled', status: 499, wantCategory: 'canceled' },
    { code: 'result_too_large', status: 413, wantCategory: 'plugin_error' },
    { code: 'auth_failed', status: 403, wantCategory: 'auth_failed' },
  ];

  for (const tc of cases) {
    const err = new ApiError(tc.code, 'raw database error detail', tc.status, {
      sqlState: '23505',
      vendorCode: '1062',
    });
    for (const locale of ['en', 'zh'] as const) {
      const info = classifyError(err, locale);
      assert.equal(info.category, tc.wantCategory, `${tc.code} (${locale})`);
      assert.notEqual(info.title, 'Request Failed', `${tc.code} (${locale}) fell back to generic`);
      assert.notEqual(info.title, '操作失败', `${tc.code} (${locale}) fell back to generic zh`);
      assert.ok(info.summary.length > 0, `${tc.code} (${locale}) missing summary`);
      assert.ok(info.nextSteps.length > 0, `${tc.code} (${locale}) missing nextSteps`);
      assert.match(info.technicalDetail, new RegExp(`\\[${tc.code}\\]`));
      assert.match(info.technicalDetail, /SQLSTATE=23505/);
      assert.match(info.technicalDetail, /vendor=1062/);
      const formatted = formatErrorMessage(info, locale);
      assert.ok(!formatted.includes(`[${tc.code}]`), `${tc.code} (${locale}) leaked raw code`);
    }
  }
});

test('database SQL, object, capability, and exec errors never show remote command or plugin generator copy', () => {
  const dbCases: Array<{ err: ApiError; forbidden: RegExp }> = [
    {
      err: new ApiError('sql_syntax_error', 'syntax error at or near "FRM"', 400, {
        sqlState: '42601',
      }),
      forbidden: /Request Failed|Command Execution|plugin generator/i,
    },
    {
      err: new ApiError('object_not_found', 'relation "missing" does not exist', 404, {
        sqlState: '42P01',
      }),
      forbidden: /Command Execution|plugin generator/i,
    },
    {
      err: new ApiError('capability_unsupported', 'Feature not implemented: cancel.', 400, {
        sqlState: '0A000',
        vendorCode: '20000',
      }),
      forbidden: /plugin generator|selected plugin/i,
    },
    {
      err: new ApiError('exec_failed', "SQLServerException: Incorrect syntax near 'FRM'.", 502, {
        sqlState: 'S0001',
        vendorCode: '102',
      }),
      forbidden: /Command Execution|working directory|system command/i,
    },
    {
      err: new ApiError(
        'exec_failed',
        'SQLiteException: [SQLITE_NOTADB] File opened that is not a database file',
        502,
        { vendorCode: '26' }
      ),
      forbidden: /Command Execution|working directory|system command/i,
    },
  ];

  for (const tc of dbCases) {
    for (const locale of ['en', 'zh'] as const) {
      const info = classifyError(tc.err, locale);
      assert.doesNotMatch(info.title, tc.forbidden);
      assert.doesNotMatch(info.summary, tc.forbidden);
      assert.doesNotMatch(info.nextSteps.join(' '), tc.forbidden);
    }
  }

  // Non-database shell exec_failed keeps command execution copy
  const shellErr = new ApiError('exec_failed', 'exit status 127: command not found', 502);
  assert.equal(classifyError(shellErr, 'en').title, 'Command Execution Failed');
});

test('classifies archive password and terminal option validation errors cleanly', () => {
  const cases: Array<{ code: string; status: number; wantCategory: ErrorCategory }> = [
    { code: 'password_required', status: 422, wantCategory: 'filesystem_error' },
    { code: 'invalid_password', status: 422, wantCategory: 'filesystem_error' },
    { code: 'invalid_shell_path', status: 400, wantCategory: 'invalid_config' },
    { code: 'invalid_command_template', status: 400, wantCategory: 'invalid_config' },
  ];

  for (const tc of cases) {
    const err = new ApiError(tc.code, 'backend detail', tc.status);
    for (const locale of ['en', 'zh'] as const) {
      const info = classifyError(err, locale);
      assert.equal(info.category, tc.wantCategory, `${tc.code} (${locale})`);
      assert.notEqual(info.title, 'Request Failed', `${tc.code} (${locale}) generic en`);
      assert.notEqual(info.title, '操作失败', `${tc.code} (${locale}) generic zh`);
      assert.ok(info.summary.length > 0);
      assert.ok(info.nextSteps.length > 0);
      const formatted = formatErrorMessage(info, locale);
      assert.ok(!formatted.includes(`[${tc.code}]`));
    }
  }
});

test('buildBoundaryAppError preserves verbatim message and stack without overwriting localized summary', () => {
  const errWithStack = new TypeError("Cannot read properties of undefined (reading 'interfaces')");
  errWithStack.stack =
    "TypeError: Cannot read properties of undefined (reading 'interfaces')\n    at DiagnosticsView (DiagnosticsView.tsx:142:29)";

  const boundaryErr = buildBoundaryAppError(
    errWithStack,
    'Failed to load this view',
    'An unexpected error occurred while rendering this section.'
  );
  assert.equal(boundaryErr.code, 'RENDER_ERROR');
  assert.equal(boundaryErr.title, 'Failed to load this view');
  assert.equal(boundaryErr.summary, 'An unexpected error occurred while rendering this section.');
  assert.equal(boundaryErr.technicalDetail, errWithStack.stack);
  assert.equal(boundaryErr.retryable, true);

  const errSeparateStack = new Error('raw token=abc123 failure');
  errSeparateStack.stack = '    at renderPanel (Panel.tsx:10:5)';
  const combined = buildBoundaryAppError(errSeparateStack, 'Title', 'Localized desc');
  assert.equal(
    combined.technicalDetail,
    'raw token=abc123 failure\n    at renderPanel (Panel.tsx:10:5)'
  );

  const errMessageOnly = new Error('plain message only');
  errMessageOnly.stack = '';
  const messageOnly = buildBoundaryAppError(errMessageOnly, 'Title', 'Localized desc');
  assert.equal(messageOnly.technicalDetail, 'plain message only');
});

test('classifies session auth and loopback origin/host codes distinctly and preserves invalid_argument detail', () => {
  for (const locale of ['en', 'zh'] as const) {
    const unauth = classifyError(
      new ApiError('unauthorized', 'invalid session token', 401),
      locale
    );
    assert.equal(unauth.category, 'auth_failed');
    assert.doesNotMatch(unauth.summary, /NNEP\/4\.0|PSK/i);

    const originErr = classifyError(
      new ApiError('forbidden_origin', 'origin http://127.0.0.1:4173 not allowed', 403),
      locale
    );
    assert.equal(originErr.category, 'permission_denied');
    assert.match(originErr.summary, /Origin|来源/);

    const hostErr = classifyError(
      new ApiError('forbidden_host', 'host example.com not allowed', 403),
      locale
    );
    assert.equal(hostErr.category, 'permission_denied');
    assert.match(hostErr.summary, /Host/);

    const invalidArg = classifyError(
      new ApiError('invalid_argument', 'source_sql or table_ref.table is required', 400),
      locale
    );
    assert.equal(invalidArg.category, 'invalid_config');
    assert.ok(invalidArg.summary.includes('source_sql or table_ref.table is required'));
    assert.ok(
      formatErrorMessage(invalidArg, locale).includes('source_sql or table_ref.table is required')
    );
  }
});

test('decouples database, filesystem, container, privilege, and local tool error contexts without false MCP or NNEP copy', () => {
  for (const locale of ['en', 'zh'] as const) {
    // 1. Database auth_failed must never show NNEP/5.0 handshake or PSK copy
    const dbAuth = classifyError(
      new ApiError(
        'auth_failed',
        "SQLException: Access denied for user ''@'192.168.15.228' (using password: NO)",
        403,
        {
          path: '/api/sites/s1/database/connections/c1/test',
          sqlState: '28000',
          vendorCode: '1045',
        }
      ),
      locale
    );
    assert.equal(dbAuth.context, 'database');
    assert.equal(dbAuth.isSiteTransportError, false);
    assert.doesNotMatch(dbAuth.summary, /NNEP|PSK/i);
    assert.doesNotMatch(dbAuth.nextSteps.join(' '), /NNEP|PSK|redeploy|重部署/i);

    // 2. Desktop filesystem permission_denied must not blame MCP policy and includeDetail preserves OS path reason
    const fsDenied = classifyError(
      new ApiError(
        'permission_denied',
        'Access to the path "C:\\inetpub\\wwwroot\\shell.ashx" is denied.',
        403,
        { path: '/api/sites/s1/files/delete' }
      ),
      locale
    );
    assert.equal(fsDenied.category, 'permission_denied');
    assert.doesNotMatch(fsDenied.summary, /MCP/i);
    assert.doesNotMatch(fsDenied.nextSteps.join(' '), /MCP/i);
    const fsHint = formatErrorMessage(fsDenied, locale, { includeDetail: true });
    assert.ok(fsHint.includes('C:\\inetpub\\wwwroot\\shell.ashx'));

    // 3. HTTP 403 platform/feature errors must not fall back to MCP permission_denied copy
    const unsupportedPlatform = classifyError(
      new ApiError('unsupported_platform', 'linux_audit only runs on Linux targets', 403, {
        path: '/api/sites/s1/linux-audit',
      }),
      locale
    );
    assert.equal(unsupportedPlatform.category, 'plugin_error');
    assert.doesNotMatch(unsupportedPlatform.summary, /MCP/i);

    const unknown403 = classifyError(
      new ApiError('custom_policy_gate', 'custom gate rejected request', 403),
      locale
    );
    assert.equal(unknown403.category, 'unknown');
    assert.ok(
      formatErrorMessage(unknown403, locale, { includeDetail: true }).includes(
        'custom gate rejected request'
      )
    );

    // 4. Database connect_failed must not be hijacked as site offline / proxy error
    const dbConnect = classifyError(
      new ApiError('connect_failed', 'dial tcp 10.0.0.5:3306: connect: connection refused', 502, {
        path: '/api/sites/s1/database/connections/c1/test',
      }),
      locale
    );
    assert.equal(dbConnect.category, 'plugin_error');
    assert.equal(dbConnect.isSiteTransportError, false);
    assert.doesNotMatch(dbConnect.nextSteps.join(' '), /cache|缓存/i);

    // 5. transaction_conflict & container immutable/protected components must not show "Fix highlighted fields"
    const txConflict = classifyError(
      new ApiError('transaction_conflict', 'SQLITE_BUSY: database is locked', 409, {
        path: '/api/sites/s1/database/connections/c1/execute',
      }),
      locale
    );
    assert.doesNotMatch(txConflict.nextSteps.join(' '), /highlighted|高亮/i);

    for (const code of [
      'cannot_remove_basic_valve',
      'cannot_remove_active_endpoint',
      'immutable_component',
      'active_connector_component',
      'component_not_found',
      'context_not_found',
    ]) {
      const info = classifyError(new ApiError(code, 'container detail', 409), locale);
      assert.equal(info.category, 'plugin_error', `${code} (${locale})`);
      assert.doesNotMatch(info.nextSteps.join(' '), /highlighted|高亮/i);
    }

    // 6. invalid_input preserves validation detail like invalid_argument
    const invalidInput = classifyError(
      new ApiError('invalid_input', 'parent kind requires .NET 8', 400),
      locale
    );
    assert.ok(invalidInput.summary.includes('parent kind requires .NET 8'));

    // 7. payload_too_large distinguishes line/listing cap from single-write upload
    const lineCap = classifyError(
      new ApiError('payload_too_large', 'line exceeds 512 KiB limit; use bytes mode', 413, {
        path: '/api/sites/s1/files/read',
      }),
      locale
    );
    assert.doesNotMatch(lineCap.nextSteps.join(' '), /chunked upload|分片上传/i);

    // 8. not_found outside filesystem must not blame Remote FS
    const missingRoslyn = classifyError(
      new ApiError('not_found', 'Roslyn compiler pack not found', 404, {
        path: '/api/sites/s1/dotnet-exec/compiler/install',
      }),
      locale
    );
    assert.equal(missingRoslyn.category, 'plugin_error');
    assert.doesNotMatch(missingRoslyn.summary, /Remote FS|远端文件系统/i);

    // 9. output_exists does not hardcode Archive copy
    const hprofExists = classifyError(
      new ApiError('output_exists', '/tmp/heap.hprof already exists', 409, {
        path: '/api/sites/s1/java-inspector/memory',
      }),
      locale
    );
    assert.doesNotMatch(hprofExists.summary, /Archive|归档/i);

    // 10. javagen_timeout & DB session cap & opsec_blocked & scan_failed / scan_timeout
    const javagenTimeout = classifyError(
      new ApiError('javagen_timeout', 'javagen exceeded 30s', 504, { path: '/api/generate' }),
      locale
    );
    assert.equal(javagenTimeout.isSiteTransportError, false);
    assert.doesNotMatch(javagenTimeout.nextSteps.join(' '), /proxy|代理/i);

    const dbCap = classifyError(
      new ApiError('exec_failed', 'maximum active database sessions reached (16)', 502),
      locale
    );
    assert.doesNotMatch(dbCap.title, /Command Execution|命令执行/i);

    const opsec = classifyError(
      new ApiError('opsec_blocked', 'blocked by opsec rule', 403),
      locale
    );
    assert.match(opsec.title, /OPSEC/);

    for (const code of [
      'scan_failed',
      'scan_timeout',
      'elevation_unsupported',
      'all_chains_failed',
      'unsupported_parent_context',
      'handle_not_found',
      'driver_native_load_failed',
      'stream_unsupported',
      'shiro_not_detected',
      'display_not_found',
    ]) {
      const info = classifyError(new ApiError(code, 'detail', 422), locale);
      assert.notEqual(info.category, 'unknown', `${code} (${locale}) fell into unknown`);
    }
  }
});
