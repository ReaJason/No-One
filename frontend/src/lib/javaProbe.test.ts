import assert from 'node:assert/strict';
import test from 'node:test';

import {
  defaultJavaProbe,
  isJavaProbeHeaderNameValid,
  isJavaProbeUnsupported,
  javaProbeValidationErrorKey,
  normalizeJavaOptionsForRequest,
  normalizeJavaOptionsForState,
  normalizeJavaProbeForRequest,
  normalizeJavaProbeState,
} from './javaProbe.ts';

test('probe header name validation accepts blank names and HTTP token characters', () => {
  assert.equal(isJavaProbeHeaderNameValid(undefined), true);
  assert.equal(isJavaProbeHeaderNameValid(''), true);
  assert.equal(isJavaProbeHeaderNameValid('   '), true);
  assert.equal(isJavaProbeHeaderNameValid('X-Result'), true);
  assert.equal(isJavaProbeHeaderNameValid("!#$%&'*+.^_`|~09AZaz-"), true);
  assert.equal(isJavaProbeHeaderNameValid('  X-Result  '), true);
  assert.equal(isJavaProbeHeaderNameValid('X Result'), false);
  assert.equal(isJavaProbeHeaderNameValid('X:Result'), false);
  assert.equal(isJavaProbeHeaderNameValid('X-Res\tult'), false);
  assert.equal(isJavaProbeHeaderNameValid('X-结果'), false);
});

test('probe unsupported combinations match control-plane validation', () => {
  assert.equal(isJavaProbeUnsupported('tomcat', 'filter'), false);
  assert.equal(isJavaProbeUnsupported('spring_mvc', 'spring_controller'), false);
  assert.equal(isJavaProbeUnsupported('spring_webflux', 'spring_webflux_handler_method'), true);
  assert.equal(isJavaProbeUnsupported('xxljob', 'xxljob_netty_handler'), true);
  assert.equal(isJavaProbeUnsupported('tomcat', 'xxljob_netty_handler'), true);
  assert.equal(isJavaProbeUnsupported('tomcat', 'agent_filter_chain'), true);
  assert.equal(isJavaProbeUnsupported('jetty', 'jetty_agent_handler'), true);
  assert.equal(isJavaProbeUnsupported('spring_cloud_gateway', 'scg_global_filter'), true);
  assert.equal(isJavaProbeUnsupported('dubbo', 'dubbo_filter'), true);
  assert.equal(isJavaProbeUnsupported('grpc', 'grpc_interceptor'), true);
  assert.equal(isJavaProbeUnsupported('quartz', 'quartz_job'), true);
  assert.equal(isJavaProbeUnsupported('xxljob', 'xxljob_job_handler'), true);
});

test('probe state normalization fills defaults without mutating input', () => {
  const legacy = undefined;
  assert.deepEqual(normalizeJavaProbeState(legacy), defaultJavaProbe());

  const input = { enabled: true, method: 'ResponseHeader' as const };
  const normalized = normalizeJavaProbeState(input);
  assert.deepEqual(normalized, {
    enabled: true,
    method: 'ResponseHeader',
    resp_header_name: '',
  });
  assert.equal('resp_header_name' in input, false);

  assert.equal(
    normalizeJavaProbeState({ enabled: true, method: 'Sleep' as never }).method,
    'ResponseBody'
  );

  const opts = normalizeJavaOptionsForState({
    container: 'tomcat',
    component: 'filter',
    target_jdk: 8,
    packer: 'JSP',
    probe: { enabled: true, method: 'ResponseBody', resp_header_name: 'X-Stale' },
  });
  assert.deepEqual(opts.probe, {
    enabled: true,
    method: 'ResponseBody',
    resp_header_name: 'X-Stale',
  });
});

test('probe request normalization omits disabled probe and trims header names', () => {
  assert.equal(normalizeJavaProbeForRequest(undefined), undefined);
  assert.equal(normalizeJavaProbeForRequest(defaultJavaProbe()), undefined);
  assert.deepEqual(normalizeJavaProbeForRequest({ enabled: true }), {
    enabled: true,
    method: 'ResponseBody',
  });
  assert.deepEqual(
    normalizeJavaProbeForRequest({
      enabled: true,
      method: 'ResponseBody',
      resp_header_name: 'X-Ignored',
    }),
    { enabled: true, method: 'ResponseBody' }
  );
  assert.deepEqual(normalizeJavaProbeForRequest({ enabled: true, method: 'ResponseHeader' }), {
    enabled: true,
    method: 'ResponseHeader',
  });
  assert.deepEqual(
    normalizeJavaProbeForRequest({
      enabled: true,
      method: 'ResponseHeader',
      resp_header_name: '   ',
    }),
    { enabled: true, method: 'ResponseHeader' }
  );
  assert.deepEqual(
    normalizeJavaProbeForRequest({
      enabled: true,
      method: 'ResponseHeader',
      resp_header_name: '  X-Result  ',
    }),
    { enabled: true, method: 'ResponseHeader', resp_header_name: 'X-Result' }
  );
});

test('java options request normalization removes probe when disabled', () => {
  const base = {
    container: 'tomcat' as const,
    component: 'filter' as const,
    target_jdk: 8,
    packer: 'JSP',
    shell_tool: 'noone' as const,
  };
  const disabled = normalizeJavaOptionsForRequest({ ...base, probe: defaultJavaProbe() });
  assert.equal('probe' in disabled, false);
  assert.equal('shell_tool' in disabled && disabled.shell_tool, 'noone');

  const enabled = normalizeJavaOptionsForRequest({
    ...base,
    probe: { enabled: true, method: 'ResponseHeader', resp_header_name: ' X-Probe ' },
  });
  assert.deepEqual(enabled.probe, {
    enabled: true,
    method: 'ResponseHeader',
    resp_header_name: 'X-Probe',
  });
});

test('probe validation returns unsupported and malformed header errors only when enabled', () => {
  assert.equal(
    javaProbeValidationErrorKey({
      container: 'tomcat',
      component: 'filter',
      probe: { enabled: false, method: 'ResponseHeader', resp_header_name: 'bad header' },
    }),
    null
  );
  assert.equal(
    javaProbeValidationErrorKey({
      container: 'spring_webflux',
      component: 'spring_webflux_handler_method',
      probe: { enabled: false },
    }),
    null
  );
  assert.equal(
    javaProbeValidationErrorKey({
      container: 'tomcat',
      component: 'agent_filter_chain',
      probe: { enabled: true, method: 'ResponseBody' },
    }),
    'modal.javagen_probe_unsupported'
  );
  assert.equal(
    javaProbeValidationErrorKey({
      container: 'tomcat',
      component: 'filter',
      probe: { enabled: true, method: 'ResponseHeader', resp_header_name: 'bad header' },
    }),
    'modal.javagen_probe_resp_header_name_invalid'
  );
  assert.equal(
    javaProbeValidationErrorKey({
      container: 'tomcat',
      component: 'filter',
      probe: { enabled: true, method: 'ResponseHeader', resp_header_name: ' X-OK ' },
    }),
    null
  );
  assert.equal(
    javaProbeValidationErrorKey({
      container: 'tomcat',
      component: 'filter',
      probe: { enabled: true, method: 'ResponseHeader', resp_header_name: '' },
    }),
    null
  );
});
