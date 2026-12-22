import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildJavaContainerKpis,
  buildJavaContainerSearchMatchSpecs,
  buildVisibleComponentTypes,
  componentMatchesEndpointPath,
  computeVirtualRowLayout,
  filterIndexedJavaContainerComponents,
  indexJavaContainerComponents,
  isOrderedPipelineComponent,
  shortClassName,
  shortCodeSource,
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

test('pre-indexes components and supports zero-copy passthrough and haystack filtering', () => {
  const components = [
    makeComponent({
      id: 'c1',
      type: 'filter',
      context_path: '/cloudrasp-vulns',
      name: 'ArchiveRefreshFilter',
      class_name: 'org.apache.http.web.handlers.deploy.ArchiveRefreshFilter',
      url_patterns: ['/*'],
      class_loader: 'org.apache.catalina.loader.ParallelWebappClassLoader',
      code_source: 'file:/opt/tomcat/lib/example-filter.jar/',
      class_sha256: 'deadbeef1234',
      suspicious: true,
      anomaly_reasons: ['no_class_on_disk', 'wildcard_intercept'],
    }),
    makeComponent({
      id: 'c2',
      type: 'listener',
      context_path: '/',
      name: '',
      class_name: 'org.example.BootListener',
      interfaces: ['javax.servlet.ServletContextListener', 'javax.servlet.ServletRequestListener'],
    }),
  ];

  const indexed = indexJavaContainerComponents(components);
  assert.equal(shortClassName('org.example.BootListener'), 'BootListener');
  assert.equal(shortCodeSource('file:/opt/tomcat/lib/example-filter.jar/'), 'example-filter.jar');
  assert.equal(indexed[0].originMeta, 'ParallelWebappClassLoader · example-filter.jar');
  assert.deepEqual(indexed[0].visibleAnomalies, ['wildcard_intercept']);
  assert.equal(indexed[1].displayName, 'BootListener');
  assert.equal(indexed[1].shortListenerInterfaces.length, 2);
  assert.equal(indexed[1].shortListenerInterfaces[0].short, 'ServletContextListener');

  const unfiltered = filterIndexedJavaContainerComponents(indexed, 'all', false, '   ');
  assert.equal(unfiltered, indexed);

  const bySha = filterIndexedJavaContainerComponents(indexed, 'all', false, 'deadbeef');
  assert.deepEqual(
    bySha.map((item) => item.comp.id),
    ['c1']
  );

  const byType = filterIndexedJavaContainerComponents(indexed, 'listener', false, '');
  assert.deepEqual(
    byType.map((item) => item.comp.id),
    ['c2']
  );
});

test('computes virtual row layout for small full-coverage lists and 440-row scrolled windows', () => {
  const small = computeVirtualRowLayout({
    count: 20,
    getRowHeight: () => 58,
    scrollTop: 0,
    viewportHeight: 560,
    overscan: 12,
    headerHeight: 40,
  });
  assert.equal(small.startIndex, 0);
  assert.equal(small.endIndex, 20);
  assert.equal(small.topSpacerHeight, 0);
  assert.equal(small.bottomSpacerHeight, 0);
  assert.equal(small.totalBodyHeight, 20 * 58);

  const topWindow = computeVirtualRowLayout({
    count: 440,
    getRowHeight: () => 58,
    scrollTop: 0,
    viewportHeight: 464,
    overscan: 12,
    headerHeight: 40,
  });
  assert.equal(topWindow.startIndex, 0);
  assert.equal(topWindow.endIndex, 20);
  assert.equal(topWindow.topSpacerHeight, 0);
  assert.equal(topWindow.bottomSpacerHeight, (440 - 20) * 58);

  const midScrollTop = 40 + 200 * 58;
  const midWindow = computeVirtualRowLayout({
    count: 440,
    getRowHeight: (i) => (i % 5 === 0 ? 80 : 58),
    scrollTop: midScrollTop,
    viewportHeight: 464,
    overscan: 10,
    headerHeight: 40,
  });
  assert.ok(midWindow.startIndex > 150 && midWindow.startIndex < 200);
  assert.ok(midWindow.endIndex > midWindow.startIndex && midWindow.endIndex < 250);
  assert.equal(
    midWindow.topSpacerHeight +
      (midWindow.offsets[midWindow.endIndex] - midWindow.offsets[midWindow.startIndex]) +
      midWindow.bottomSpacerHeight,
    midWindow.totalBodyHeight
  );
});

test('builds capped data-driven scrollbar search match specs with accurate snippets and ratios', () => {
  const components = Array.from({ length: 440 }, (_, i) =>
    makeComponent({
      id: `comp-${i}`,
      type: 'controller',
      context_path: i < 220 ? '/cloudrasp-vulns' : '/docs',
      name: i === 0 ? 'ArchiveRefreshFilter' : `OrderController${i}`,
      class_name: `com.example.web.OrderController${i}`,
      url_patterns: [`/api/orders/${i}`],
    })
  );
  const indexed = indexJavaContainerComponents(components);
  const layout = computeVirtualRowLayout({
    count: indexed.length,
    getRowHeight: () => 58,
    scrollTop: 0,
    viewportHeight: 480,
    overscan: 12,
    headerHeight: 40,
  });

  const broadSpecs = buildJavaContainerSearchMatchSpecs({
    items: indexed,
    searchNeedle: 'o',
    offsets: layout.offsets,
    totalScrollHeight: 40 + layout.totalBodyHeight + 16,
    headerHeight: 40,
    maxTicks: 120,
  });
  assert.equal(broadSpecs.length, 120);
  assert.equal(broadSpecs[0].rowIndex, 0);
  assert.ok(broadSpecs[119].rowIndex >= 430);
  assert.ok(broadSpecs[0].ratio < 0.05);
  assert.ok(broadSpecs[119].ratio > 0.95);

  const exactFiltered = filterIndexedJavaContainerComponents(
    indexed,
    'all',
    false,
    'ArchiveRefreshFilter'
  );
  const exactLayout = computeVirtualRowLayout({
    count: exactFiltered.length,
    getRowHeight: () => 58,
    scrollTop: 0,
    viewportHeight: 480,
    overscan: 12,
    headerHeight: 40,
  });
  const exactSpecs = buildJavaContainerSearchMatchSpecs({
    items: exactFiltered,
    searchNeedle: 'ArchiveRefreshFilter',
    offsets: exactLayout.offsets,
    totalScrollHeight: 40 + exactLayout.totalBodyHeight + 16,
    headerHeight: 40,
    maxTicks: 120,
  });
  assert.equal(exactSpecs.length, 1);
  assert.equal(exactSpecs[0].match, 'ArchiveRefreshFilter');
  assert.equal(exactSpecs[0].tag, '/cloudrasp-vulns');
});
