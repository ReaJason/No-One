import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildJavaContainerKpis,
  buildVisibleComponentTypes,
  componentMatchesEndpointPath,
  isOrderedPipelineComponent,
  typeBadgeVariant,
} from './javaContainerHelpers.ts';
import type { JavaContainerComponent, JavaContainerSnapshotResponse } from '../types.ts';

function makeComponent(overrides: Partial<JavaContainerComponent>): JavaContainerComponent {
  return {
    id: 'test-id',
    type: 'filter',
    context_path: '/',
    scope: 'context',
    name: 'TestComp',
    class_name: 'com.example.TestComp',
    order: 0,
    load_on_startup: -1,
    async_supported: false,
    declared: true,
    is_basic: false,
    class_on_disk: true,
    suspicious: false,
    ...overrides,
  };
}

test('displays baseline servlet pills plus populated Spring/Agent pills on multi-layer Tomcat', () => {
  const snap: JavaContainerSnapshotResponse = {
    container_type: 'tomcat',
    server_info: 'Apache Tomcat/10.1',
    duration_ms: 10,
    contexts: [{ path: '/' }],
    components: [
      makeComponent({ type: 'filter' }),
      makeComponent({ type: 'interceptor' }),
      makeComponent({ type: 'controller' }),
      makeComponent({ type: 'agent' }),
    ],
    summary: {
      context_count: 1,
      total_count: 4,
      servlet_count: 0,
      filter_count: 1,
      listener_count: 0,
      valve_count: 0,
      interceptor_count: 1,
      controller_count: 1,
      agent_count: 1,
      suspicious_count: 1,
    },
  };
  const pills = buildVisibleComponentTypes(snap, 'all');
  assert.deepEqual(pills, [
    'all',
    'servlet',
    'filter',
    'listener',
    'valve',
    'interceptor',
    'controller',
    'agent',
  ]);
});

test('switches KPI strip and filter pills cleanly for Spring WebFlux + Netty', () => {
  const snap: JavaContainerSnapshotResponse = {
    container_type: 'spring_webflux',
    server_info: 'Spring WebFlux/6.1',
    duration_ms: 8,
    contexts: [{ path: '/' }],
    components: [
      makeComponent({ type: 'webflux_filter' }),
      makeComponent({ type: 'webflux_handler_method' }),
      makeComponent({ type: 'webflux_handler_function' }),
      makeComponent({ type: 'netty_handler' }),
    ],
    summary: {
      context_count: 1,
      total_count: 4,
      servlet_count: 0,
      filter_count: 0,
      listener_count: 0,
      valve_count: 0,
      webflux_filter_count: 1,
      webflux_handler_count: 2,
      netty_handler_count: 1,
      suspicious_count: 1,
    },
  };
  const pills = buildVisibleComponentTypes(snap, 'all');
  assert.deepEqual(pills, [
    'all',
    'webflux_filter',
    'webflux_handler_method',
    'webflux_handler_function',
    'netty_handler',
  ]);
  const kpis = buildJavaContainerKpis(snap, snap.summary);
  assert.deepEqual(
    kpis.map((k) => k.key),
    [
      'all',
      'webflux_filter',
      'webflux_handler_method',
      'webflux_handler_function',
      'netty_handler',
      'suspicious',
    ]
  );
});

test('evaluates self-lockout risk across Spring /** wildcards and pipeline-global hooks', () => {
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'interceptor', url_patterns: ['/api/**'] }),
      'http://127.0.0.1:8080/api/v1/noone'
    ),
    true
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'controller', url_patterns: ['/admin'] }),
      'http://127.0.0.1:8080/api/v1/noone'
    ),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'customizer', scope: 'connector' }),
      'http://127.0.0.1:8080/any'
    ),
    true
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'netty_handler', scope: 'pipeline' }),
      'http://127.0.0.1:8080/any'
    ),
    true
  );
  assert.equal(typeBadgeVariant('webflux_filter'), 'default');
  assert.equal(typeBadgeVariant('websocket'), 'outline');
  assert.equal(isOrderedPipelineComponent('customizer'), true);
});
