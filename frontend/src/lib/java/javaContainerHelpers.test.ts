import assert from 'node:assert/strict';
import test from 'node:test';

import {
  buildJavaContainerSearchMatchSpecs,
  buildJavaContainerTabCounts,
  buildVisibleComponentTypes,
  componentMatchesEndpointPath,
  computeVirtualRowLayout,
  filterIndexedJavaContainerComponents,
  indexJavaContainerComponents,
  isOrderedPipelineComponent,
  javaContainerFilterLabelKey,
  shortClassName,
  shortCodeSource,
  typeBadgeVariant,
} from './javaContainerHelpers.ts';
import type { JavaContainerComponent, JavaContainerSnapshotResponse } from '../../types.ts';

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

test('computes tab counts for null, multi-layer Tomcat, WebFlux/Netty, and customizer snapshots', () => {
  const emptyCounts = buildJavaContainerTabCounts(null);
  assert.equal(emptyCounts.byType.all, 0);
  assert.equal(emptyCounts.byType.servlet, 0);
  assert.equal(emptyCounts.suspicious, 0);

  const tomcatSnap: JavaContainerSnapshotResponse = {
    container_type: 'tomcat',
    server_info: 'Apache Tomcat/8.5.97',
    duration_ms: 42,
    contexts: [{ path: '/' }],
    components: [
      makeComponent({ id: 's1', type: 'servlet' }),
      makeComponent({ id: 'f1', type: 'filter', suspicious: true }),
      makeComponent({ id: 'l1', type: 'listener' }),
      makeComponent({ id: 'v1', type: 'valve' }),
      makeComponent({ id: 'ws1', type: 'websocket' }),
      makeComponent({ id: 'i1', type: 'interceptor' }),
      makeComponent({ id: 'c1', type: 'controller' }),
      makeComponent({ id: 'a1', type: 'agent', suspicious: true }),
    ],
    summary: {
      context_count: 6,
      total_count: 440,
      servlet_count: 36,
      filter_count: 25,
      listener_count: 19,
      valve_count: 20,
      websocket_count: 4,
      interceptor_count: 12,
      controller_count: 322,
      agent_count: 2,
      suspicious_count: 6,
    },
  };
  const tomcatCounts = buildJavaContainerTabCounts(tomcatSnap);
  assert.equal(tomcatCounts.byType.all, 440);
  assert.equal(tomcatCounts.byType.servlet, 36);
  assert.equal(tomcatCounts.byType.filter, 25);
  assert.equal(tomcatCounts.byType.listener, 19);
  assert.equal(tomcatCounts.byType.valve, 20);
  assert.equal(tomcatCounts.byType.websocket, 4);
  assert.equal(tomcatCounts.byType.interceptor, 12);
  assert.equal(tomcatCounts.byType.controller, 322);
  assert.equal(tomcatCounts.byType.agent, 2);
  assert.equal(tomcatCounts.suspicious, 6);

  const webFluxSnap: JavaContainerSnapshotResponse = {
    container_type: 'spring_webflux',
    server_info: 'Spring WebFlux/6.1',
    duration_ms: 8,
    contexts: [{ path: '/' }],
    components: [
      makeComponent({ id: 'wf1', type: 'webflux_filter' }),
      makeComponent({ id: 'wm1', type: 'webflux_handler_method' }),
      makeComponent({ id: 'wm2', type: 'webflux_handler_method' }),
      makeComponent({ id: 'wn1', type: 'webflux_handler_function' }),
      makeComponent({ id: 'nh1', type: 'netty_handler', suspicious: true }),
    ],
    summary: {
      context_count: 1,
      total_count: 5,
      servlet_count: 0,
      filter_count: 0,
      listener_count: 0,
      valve_count: 0,
      webflux_filter_count: 1,
      webflux_handler_count: 3,
      netty_handler_count: 1,
      suspicious_count: 1,
    },
  };
  const pills = buildVisibleComponentTypes(webFluxSnap, 'all');
  assert.deepEqual(pills, [
    'all',
    'webflux_filter',
    'webflux_handler_method',
    'webflux_handler_function',
    'netty_handler',
  ]);
  const webFluxCounts = buildJavaContainerTabCounts(webFluxSnap);
  assert.equal(webFluxCounts.byType.all, 5);
  assert.equal(webFluxCounts.byType.webflux_filter, 1);
  assert.equal(webFluxCounts.byType.webflux_handler_method, 2);
  assert.equal(webFluxCounts.byType.webflux_handler_function, 1);
  assert.equal(webFluxCounts.byType.netty_handler, 1);
  assert.equal(webFluxCounts.suspicious, 1);

  const customizerSnap: JavaContainerSnapshotResponse = {
    container_type: 'jetty',
    server_info: 'Jetty/11',
    duration_ms: 5,
    contexts: [{ path: '/' }],
    components: [
      makeComponent({ id: 'cu1', type: 'customizer' }),
      makeComponent({ id: 'cu2', type: 'customizer' }),
    ],
    summary: {
      context_count: 1,
      total_count: 2,
      servlet_count: 0,
      filter_count: 0,
      listener_count: 0,
      valve_count: 0,
      suspicious_count: 0,
    },
  };
  const customizerCounts = buildJavaContainerTabCounts(customizerSnap);
  assert.equal(customizerCounts.byType.customizer, 2);
  assert.equal(customizerCounts.byType.valve, 0);
  assert.equal(javaContainerFilterLabelKey('all'), 'jc.filter_all');
  assert.equal(
    javaContainerFilterLabelKey('webflux_handler_method'),
    'jc.filter_webflux_handler_method'
  );
  assert.equal(javaContainerFilterLabelKey('agent'), 'jc.filter_agent');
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

test('supports phase 3 extended Java container component types in counts, pills, badges, and ordering', () => {
  const snap: JavaContainerSnapshotResponse = {
    container_type: 'dubbo',
    server_info: 'Apache Dubbo 3.2',
    duration_ms: 15,
    contexts: [{ path: '/' }],
    components: [
      makeComponent({ id: 'u1', type: 'upgrade' }),
      makeComponent({ id: 'h1', type: 'handler' }),
      makeComponent({ id: 'scg1', type: 'scg_global_filter', suspicious: true }),
      makeComponent({ id: 'df1', type: 'dubbo_filter' }),
      makeComponent({ id: 'de1', type: 'dubbo_exporter' }),
      makeComponent({ id: 'ds1', type: 'dubbo_service' }),
      makeComponent({ id: 'ts1', type: 'triple_service' }),
      makeComponent({ id: 'gi1', type: 'grpc_interceptor' }),
      makeComponent({ id: 'gs1', type: 'grpc_service' }),
      makeComponent({ id: 'xj1', type: 'xxljob_job_handler' }),
      makeComponent({ id: 'qj1', type: 'quartz_job' }),
    ],
    summary: {
      context_count: 1,
      total_count: 11,
      servlet_count: 0,
      filter_count: 0,
      listener_count: 0,
      valve_count: 0,
      upgrade_count: 1,
      handler_count: 1,
      scg_global_filter_count: 1,
      dubbo_filter_count: 1,
      dubbo_exporter_count: 1,
      dubbo_service_count: 1,
      triple_service_count: 1,
      grpc_interceptor_count: 1,
      grpc_service_count: 1,
      xxljob_job_handler_count: 1,
      quartz_job_count: 1,
      suspicious_count: 1,
    },
  };

  const counts = buildJavaContainerTabCounts(snap);
  assert.equal(counts.byType.upgrade, 1);
  assert.equal(counts.byType.handler, 1);
  assert.equal(counts.byType.scg_global_filter, 1);
  assert.equal(counts.byType.dubbo_filter, 1);
  assert.equal(counts.byType.dubbo_exporter, 1);
  assert.equal(counts.byType.dubbo_service, 1);
  assert.equal(counts.byType.triple_service, 1);
  assert.equal(counts.byType.grpc_interceptor, 1);
  assert.equal(counts.byType.grpc_service, 1);
  assert.equal(counts.byType.xxljob_job_handler, 1);
  assert.equal(counts.byType.quartz_job, 1);

  const visible = buildVisibleComponentTypes(snap, 'all');
  for (const t of [
    'upgrade',
    'handler',
    'scg_global_filter',
    'dubbo_filter',
    'dubbo_exporter',
    'dubbo_service',
    'triple_service',
    'grpc_interceptor',
    'grpc_service',
    'xxljob_job_handler',
    'quartz_job',
  ] as const) {
    assert.ok(visible.includes(t));
    assert.ok(javaContainerFilterLabelKey(t).startsWith('jc.filter_'));
    assert.ok(typeBadgeVariant(t));
  }

  assert.equal(isOrderedPipelineComponent('scg_global_filter'), true);
  assert.equal(isOrderedPipelineComponent('dubbo_filter'), true);
  assert.equal(isOrderedPipelineComponent('dubbo_exporter'), true);
  assert.equal(isOrderedPipelineComponent('dubbo_service'), false);
  assert.equal(isOrderedPipelineComponent('grpc_interceptor'), true);
  assert.equal(isOrderedPipelineComponent('handler'), true);
  assert.equal(isOrderedPipelineComponent('quartz_job'), false);
  assert.equal(
    componentMatchesEndpointPath(makeComponent({ type: 'dubbo_filter' }), 'http://127.0.0.1/api'),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(makeComponent({ type: 'dubbo_exporter' }), 'http://127.0.0.1/api'),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(makeComponent({ type: 'dubbo_service' }), 'http://127.0.0.1/api'),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'dubbo_service' }),
      'dubbo://127.0.0.1:20880'
    ),
    true
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'triple_service', name: '/noone.TripleService' }),
      'http://127.0.0.1:8080/noone.TripleService'
    ),
    true
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({
        type: 'triple_service',
        name: 'TripleService',
        url_patterns: ['/custom.TripleService/*'],
      }),
      'http://127.0.0.1:8080/custom.TripleService/invoke'
    ),
    true
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({
        type: 'triple_service',
        name: 'TripleService',
        url_patterns: ['/other.TripleService'],
      }),
      'http://127.0.0.1:8080/noone.TripleService'
    ),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'grpc_interceptor', active_endpoint: false }),
      'http://127.0.0.1:8080/api'
    ),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'grpc_interceptor', active_endpoint: true }),
      'http://127.0.0.1:8080/api'
    ),
    true
  );

  const indexedWithDetail = indexJavaContainerComponents([
    makeComponent({
      id: 'ds-detail',
      type: 'dubbo_service',
      name: 'com.example.DemoService',
      detail: 'dubbo://0.0.0.0:20880/com.example.DemoService',
    }),
  ]);
  assert.equal(
    filterIndexedJavaContainerComponents(indexedWithDetail, 'all', false, '20880').length,
    1
  );
});

test('componentMatchesEndpointPath ignores grpc interceptors on Dubbo/WebSocket endpoints and resolves bare Triple names', () => {
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'grpc_interceptor', active_endpoint: true }),
      'dubbo://127.0.0.1:20880'
    ),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'grpc_interceptor', active_endpoint: true }),
      'ws://127.0.0.1:8080/ws'
    ),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'grpc_interceptor', active_endpoint: true }),
      'wss://127.0.0.1:8443/ws'
    ),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'triple_service', name: 'EchoService' }),
      'http://127.0.0.1:8080/EchoService'
    ),
    true
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'triple_service', name: 'EchoService' }),
      'http://127.0.0.1:8080/other'
    ),
    false
  );
  assert.equal(
    componentMatchesEndpointPath(
      makeComponent({ type: 'triple_service', name: 'host:20880' }),
      'http://127.0.0.1:8080/host:20880'
    ),
    false
  );
});
