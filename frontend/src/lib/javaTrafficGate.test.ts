import assert from 'node:assert/strict';
import test from 'node:test';

import {
  deriveJavaTrafficMatchFromConnection,
  doesHeaderValueSatisfyGatePatch,
  extractFakeUserAgentToken,
  FAKE_USER_AGENT_TEMPLATES,
  isSameJavaTrafficMatch,
} from './javaTrafficGate.ts';

test('extractFakeUserAgentToken extracts token from all fake UA templates and plain variants', () => {
  const winChrome =
    'Mozilla/5.0 (Windows NT 10.0; Win64; x64; lLAqLK) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36';
  assert.deepEqual(extractFakeUserAgentToken(winChrome), { matched: true, token: 'lLAqLK' });

  for (const tpl of FAKE_USER_AGENT_TEMPLATES) {
    const withToken = tpl.withToken.replace('%s', 'AbC-123_xy');
    assert.deepEqual(extractFakeUserAgentToken(withToken), {
      matched: true,
      token: 'AbC-123_xy',
    });
    assert.deepEqual(extractFakeUserAgentToken(tpl.plain), {
      matched: true,
      token: '',
    });
  }

  const customFull = 'Mozilla/5.0 (CustomClient/1.0) TestEngine/2.0';
  assert.deepEqual(extractFakeUserAgentToken(customFull), {
    matched: false,
    token: customFull,
  });

  assert.deepEqual(extractFakeUserAgentToken('   '), { matched: false, token: '' });
});

test('deriveJavaTrafficMatchFromConnection prioritizes User-Agent, custom headers, then query params', () => {
  assert.deepEqual(
    deriveJavaTrafficMatchFromConnection(
      {
        Authorization: 'Bearer secret',
        'User-Agent':
          'Mozilla/5.0 (Windows NT 10.0; Win64; x64; lLAqLK) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36',
      },
      { nn_gate: 'ignored-when-ua-present' }
    ),
    { mode: 'header', name: 'User-Agent', value: 'lLAqLK' }
  );

  assert.deepEqual(
    deriveJavaTrafficMatchFromConnection(
      { 'user-agent': 'Mozilla/5.0 (CustomClient/1.0) TestEngine/2.0' },
      {}
    ),
    {
      mode: 'header',
      name: 'user-agent',
      value: 'Mozilla/5.0 (CustomClient/1.0) TestEngine/2.0',
    }
  );

  assert.deepEqual(
    deriveJavaTrafficMatchFromConnection(
      { Authorization: 'Bearer secret', 'X-E2E-Gate': 'hdr-token-alpha' },
      { e2e_gate_param: 'qry-token-beta' }
    ),
    { mode: 'header', name: 'X-E2E-Gate', value: 'hdr-token-alpha' }
  );

  assert.deepEqual(
    deriveJavaTrafficMatchFromConnection(
      { Authorization: 'Bearer secret' },
      { nn_gate: 'qry-token-beta' }
    ),
    { mode: 'req_param', name: 'nn_gate', value: 'qry-token-beta' }
  );

  assert.deepEqual(
    deriveJavaTrafficMatchFromConnection({ Authorization: 'Bearer gate-only' }, {}),
    { mode: 'header', name: 'Authorization', value: 'Bearer gate-only' }
  );

  assert.equal(deriveJavaTrafficMatchFromConnection({}, {}), null);
});

test('doesHeaderValueSatisfyGatePatch preserves matching fake UA across different browser templates', () => {
  const chromeWithToken = FAKE_USER_AGENT_TEMPLATES[0].withToken.replace('%s', 'lLAqLK');
  const safariWithSameToken = FAKE_USER_AGENT_TEMPLATES[3].withToken.replace('%s', 'lLAqLK');
  const safariWithOtherToken = FAKE_USER_AGENT_TEMPLATES[3].withToken.replace('%s', 'XyZaBc');
  const plainChrome = FAKE_USER_AGENT_TEMPLATES[0].plain;

  assert.equal(
    doesHeaderValueSatisfyGatePatch('User-Agent', chromeWithToken, safariWithSameToken),
    true
  );
  assert.equal(
    doesHeaderValueSatisfyGatePatch('user-agent', chromeWithToken, safariWithOtherToken),
    false
  );
  assert.equal(
    doesHeaderValueSatisfyGatePatch('User-Agent', chromeWithToken, plainChrome),
    false
  );
  assert.equal(
    doesHeaderValueSatisfyGatePatch('User-Agent', 'MyCustomBot/1.0 lLAqLK', safariWithSameToken),
    true
  );
  assert.equal(
    doesHeaderValueSatisfyGatePatch('User-Agent', 'MyCustomBot/1.0', safariWithSameToken),
    false
  );
  assert.equal(doesHeaderValueSatisfyGatePatch('X-Gate', 'v1', 'v1'), true);
  assert.equal(doesHeaderValueSatisfyGatePatch('X-Gate', 'v1', 'v2'), false);
  assert.equal(doesHeaderValueSatisfyGatePatch('User-Agent', undefined, chromeWithToken), false);
});

test('isSameJavaTrafficMatch compares mode, name, and value', () => {
  assert.equal(
    isSameJavaTrafficMatch(
      { mode: 'header', name: 'User-Agent', value: 'lLAqLK' },
      { mode: 'header', name: 'User-Agent', value: 'lLAqLK' }
    ),
    true
  );
  assert.equal(
    isSameJavaTrafficMatch(
      { mode: 'header', name: 'User-Agent', value: 'lLAqLK' },
      { mode: 'header', name: 'User-Agent', value: 'Other1' }
    ),
    false
  );
  assert.equal(
    isSameJavaTrafficMatch({ mode: 'none' }, { mode: 'none', name: '', value: '' }),
    true
  );
});
