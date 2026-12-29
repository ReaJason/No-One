import type { I18nKey } from '@/lib/i18n';
import { clamp, extractMatchSnippet } from '../scrollManager.ts';
import { isDubboEndpointUrl, isWebSocketEndpointUrl } from '../traffic/trafficProfile.ts';
export {
  computeVirtualRowLayout,
  type VirtualRowLayout,
  type VirtualRowLayoutParams,
} from '../virtualTable.ts';
import type {
  JavaContainerComponent,
  JavaContainerComponentType,
  JavaContainerSnapshotResponse,
} from '@/types';

export type JavaContainerTypeFilter = 'all' | JavaContainerComponentType;

export const BASELINE_SERVLET_TYPES: JavaContainerComponentType[] = [
  'servlet',
  'filter',
  'listener',
  'valve',
];

export const EXTENDED_JAVA_COMPONENT_TYPES: JavaContainerComponentType[] = [
  'customizer',
  'websocket',
  'upgrade',
  'handler',
  'interceptor',
  'controller',
  'webflux_filter',
  'webflux_handler_method',
  'webflux_handler_function',
  'scg_global_filter',
  'netty_handler',
  'dubbo_filter',
  'dubbo_exporter',
  'dubbo_service',
  'triple_service',
  'grpc_interceptor',
  'grpc_service',
  'xxljob_job_handler',
  'quartz_job',
  'agent',
];

export function buildVisibleComponentTypes(
  snapshot: JavaContainerSnapshotResponse | null,
  currentFilter: JavaContainerTypeFilter
): JavaContainerTypeFilter[] {
  const present = new Set<JavaContainerComponentType>();
  for (const comp of snapshot?.components ?? []) {
    present.add(comp.type);
  }
  const containerType = snapshot?.container_type ?? '';
  const isReactiveOrNetty = containerType === 'spring_webflux' || containerType === 'netty';

  const result: JavaContainerTypeFilter[] = ['all'];
  if (!isReactiveOrNetty) {
    for (const base of BASELINE_SERVLET_TYPES) {
      result.push(base);
    }
  } else {
    for (const base of BASELINE_SERVLET_TYPES) {
      if (present.has(base) || currentFilter === base) {
        result.push(base);
      }
    }
  }
  for (const ext of EXTENDED_JAVA_COMPONENT_TYPES) {
    if (
      present.has(ext) ||
      currentFilter === ext ||
      (isReactiveOrNetty &&
        (ext === 'webflux_filter' ||
          ext === 'webflux_handler_method' ||
          ext === 'webflux_handler_function' ||
          ext === 'netty_handler'))
    ) {
      result.push(ext);
    }
  }
  return result;
}

export interface JavaContainerTabCounts {
  byType: Record<JavaContainerTypeFilter, number>;
  suspicious: number;
}

export function javaContainerFilterLabelKey(filter: JavaContainerTypeFilter): I18nKey {
  switch (filter) {
    case 'all':
      return 'jc.filter_all';
    case 'servlet':
      return 'jc.filter_servlet';
    case 'filter':
      return 'jc.filter_filter';
    case 'listener':
      return 'jc.filter_listener';
    case 'valve':
      return 'jc.filter_valve';
    case 'customizer':
      return 'jc.filter_customizer';
    case 'websocket':
      return 'jc.filter_websocket';
    case 'upgrade':
      return 'jc.filter_upgrade';
    case 'handler':
      return 'jc.filter_handler';
    case 'interceptor':
      return 'jc.filter_interceptor';
    case 'controller':
      return 'jc.filter_controller';
    case 'webflux_filter':
      return 'jc.filter_webflux_filter';
    case 'webflux_handler_method':
      return 'jc.filter_webflux_handler_method';
    case 'webflux_handler_function':
      return 'jc.filter_webflux_handler_function';
    case 'scg_global_filter':
      return 'jc.filter_scg_global_filter';
    case 'netty_handler':
      return 'jc.filter_netty_handler';
    case 'dubbo_filter':
      return 'jc.filter_dubbo_filter';
    case 'dubbo_exporter':
      return 'jc.filter_dubbo_exporter';
    case 'dubbo_service':
      return 'jc.filter_dubbo_service';
    case 'triple_service':
      return 'jc.filter_triple_service';
    case 'grpc_interceptor':
      return 'jc.filter_grpc_interceptor';
    case 'grpc_service':
      return 'jc.filter_grpc_service';
    case 'xxljob_job_handler':
      return 'jc.filter_xxljob_job_handler';
    case 'quartz_job':
      return 'jc.filter_quartz_job';
    case 'agent':
      return 'jc.filter_agent';
  }
}

export function buildJavaContainerTabCounts(
  snapshot: JavaContainerSnapshotResponse | null
): JavaContainerTabCounts {
  const byType: Record<JavaContainerTypeFilter, number> = {
    all: 0,
    servlet: 0,
    filter: 0,
    listener: 0,
    valve: 0,
    customizer: 0,
    websocket: 0,
    upgrade: 0,
    handler: 0,
    interceptor: 0,
    controller: 0,
    webflux_filter: 0,
    webflux_handler_method: 0,
    webflux_handler_function: 0,
    scg_global_filter: 0,
    netty_handler: 0,
    dubbo_filter: 0,
    dubbo_exporter: 0,
    dubbo_service: 0,
    triple_service: 0,
    grpc_interceptor: 0,
    grpc_service: 0,
    xxljob_job_handler: 0,
    quartz_job: 0,
    agent: 0,
  };
  if (!snapshot) {
    return { byType, suspicious: 0 };
  }

  const componentCounts: Record<JavaContainerComponentType, number> = {
    servlet: 0,
    filter: 0,
    listener: 0,
    valve: 0,
    customizer: 0,
    websocket: 0,
    upgrade: 0,
    handler: 0,
    interceptor: 0,
    controller: 0,
    webflux_filter: 0,
    webflux_handler_method: 0,
    webflux_handler_function: 0,
    scg_global_filter: 0,
    netty_handler: 0,
    dubbo_filter: 0,
    dubbo_exporter: 0,
    dubbo_service: 0,
    triple_service: 0,
    grpc_interceptor: 0,
    grpc_service: 0,
    xxljob_job_handler: 0,
    quartz_job: 0,
    agent: 0,
  };
  let suspiciousFromComponents = 0;
  for (const comp of snapshot.components) {
    componentCounts[comp.type] += 1;
    if (comp.suspicious) {
      suspiciousFromComponents += 1;
    }
  }

  const summary = snapshot.summary;
  byType.all = summary.total_count || snapshot.components.length;
  byType.servlet = summary.servlet_count || componentCounts.servlet;
  byType.filter = summary.filter_count || componentCounts.filter;
  byType.listener = summary.listener_count || componentCounts.listener;
  byType.valve = summary.valve_count || componentCounts.valve;
  byType.customizer = summary.customizer_count ?? componentCounts.customizer;
  byType.websocket = summary.websocket_count ?? componentCounts.websocket;
  byType.upgrade = summary.upgrade_count ?? componentCounts.upgrade;
  byType.handler = summary.handler_count ?? componentCounts.handler;
  byType.interceptor = summary.interceptor_count ?? componentCounts.interceptor;
  byType.controller = summary.controller_count ?? componentCounts.controller;
  byType.webflux_filter = summary.webflux_filter_count ?? componentCounts.webflux_filter;
  byType.webflux_handler_method = componentCounts.webflux_handler_method;
  byType.webflux_handler_function = componentCounts.webflux_handler_function;
  byType.scg_global_filter = summary.scg_global_filter_count ?? componentCounts.scg_global_filter;
  byType.netty_handler = summary.netty_handler_count ?? componentCounts.netty_handler;
  byType.dubbo_filter = summary.dubbo_filter_count ?? componentCounts.dubbo_filter;
  byType.dubbo_exporter = summary.dubbo_exporter_count ?? componentCounts.dubbo_exporter;
  byType.dubbo_service = summary.dubbo_service_count ?? componentCounts.dubbo_service;
  byType.triple_service = summary.triple_service_count ?? componentCounts.triple_service;
  byType.grpc_interceptor = summary.grpc_interceptor_count ?? componentCounts.grpc_interceptor;
  byType.grpc_service = summary.grpc_service_count ?? componentCounts.grpc_service;
  byType.xxljob_job_handler =
    summary.xxljob_job_handler_count ?? componentCounts.xxljob_job_handler;
  byType.quartz_job = summary.quartz_job_count ?? componentCounts.quartz_job;
  byType.agent = summary.agent_count ?? componentCounts.agent;

  return {
    byType,
    suspicious: summary.suspicious_count || suspiciousFromComponents,
  };
}

export function componentMatchesEndpointPath(
  comp: JavaContainerComponent,
  endpoint?: string
): boolean {
  if (
    comp.type === 'dubbo_filter' ||
    comp.type === 'dubbo_exporter' ||
    comp.type === 'dubbo_service'
  ) {
    return isDubboEndpointUrl(endpoint);
  }
  if (comp.type === 'grpc_interceptor') {
    if (isDubboEndpointUrl(endpoint) || isWebSocketEndpointUrl(endpoint)) return false;
    return Boolean(comp.active_endpoint);
  }
  if (comp.active_endpoint) return true;
  if (
    comp.type === 'customizer' ||
    comp.type === 'netty_handler' ||
    comp.type === 'webflux_filter' ||
    comp.type === 'scg_global_filter' ||
    comp.type === 'agent'
  ) {
    return true;
  }
  let epPath = '/';
  if (endpoint) {
    try {
      epPath = new URL(endpoint).pathname || '/';
    } catch {
      epPath = '/';
    }
  }
  const ctxPrefix =
    comp.context_path && comp.context_path !== '/' && comp.context_path.startsWith('/')
      ? comp.context_path.replace(/\/+$/, '')
      : '';
  if (comp.type === 'valve') {
    if (comp.scope === 'engine' || comp.scope === 'host') return true;
    return !ctxPrefix || epPath === ctxPrefix || epPath.startsWith(`${ctxPrefix}/`);
  }
  if (
    (comp.servlet_names?.length ?? 0) > 0 &&
    (!comp.url_patterns || comp.url_patterns.length === 0)
  ) {
    return !ctxPrefix || epPath === ctxPrefix || epPath.startsWith(`${ctxPrefix}/`);
  }
  const tripleNamePatterns =
    comp.type === 'triple_service'
      ? comp.name.startsWith('/')
        ? [comp.name]
        : comp.name.length > 0 && !comp.name.includes(':')
          ? [`/${comp.name}`]
          : []
      : [];
  const urlPatterns =
    comp.type === 'triple_service'
      ? [...(comp.url_patterns ?? []), ...tripleNamePatterns]
      : (comp.url_patterns ?? []);
  if (urlPatterns.length === 0) return false;
  let relPath = epPath;
  if (ctxPrefix) {
    if (epPath === ctxPrefix) {
      relPath = '/';
    } else if (epPath.startsWith(`${ctxPrefix}/`)) {
      relPath = epPath.slice(ctxPrefix.length);
    } else {
      return false;
    }
  }
  return urlPatterns.some((raw) => {
    const p = raw.trim();
    if (p === '/*' || p === '/**' || p === '/' || p === '*') return true;
    if (p.endsWith('/**')) {
      const prefix = p.slice(0, -2);
      return relPath.startsWith(prefix);
    }
    if (p.endsWith('/*')) {
      const prefix = p.slice(0, -1);
      return relPath.startsWith(prefix);
    }
    if (p.startsWith('*.')) {
      return relPath.endsWith(p.slice(1));
    }
    return relPath === p;
  });
}

export function typeBadgeVariant(
  type: JavaContainerComponentType
): 'default' | 'secondary' | 'outline' | 'destructive' {
  switch (type) {
    case 'filter':
    case 'webflux_filter':
    case 'scg_global_filter':
    case 'dubbo_filter':
    case 'dubbo_exporter':
    case 'grpc_interceptor':
    case 'interceptor':
      return 'default';
    case 'listener':
    case 'websocket':
    case 'upgrade':
    case 'quartz_job':
    case 'xxljob_job_handler':
      return 'outline';
    case 'agent':
    case 'valve':
    case 'handler':
    case 'customizer':
    case 'netty_handler':
    case 'servlet':
    case 'controller':
    case 'dubbo_service':
    case 'triple_service':
    case 'grpc_service':
    case 'webflux_handler_method':
    case 'webflux_handler_function':
      return 'secondary';
  }
}

export function isOrderedPipelineComponent(type: JavaContainerComponentType): boolean {
  return (
    type === 'filter' ||
    type === 'valve' ||
    type === 'handler' ||
    type === 'customizer' ||
    type === 'interceptor' ||
    type === 'webflux_filter' ||
    type === 'scg_global_filter' ||
    type === 'dubbo_filter' ||
    type === 'dubbo_exporter' ||
    type === 'grpc_interceptor' ||
    type === 'netty_handler'
  );
}

export function shortClassName(fqcn: string): string {
  const idx = fqcn.lastIndexOf('.');
  return idx >= 0 ? fqcn.slice(idx + 1) : fqcn;
}

export function shortCodeSource(src?: string): string {
  if (!src) return '';
  const cleaned = src.replace(/\/+$/, '');
  const idx = cleaned.lastIndexOf('/');
  return idx >= 0 ? cleaned.slice(idx + 1) : cleaned;
}

export interface ListenerInterfaceChip {
  full: string;
  short: string;
}

export interface IndexedJavaContainerComponent {
  comp: JavaContainerComponent;
  displayClass: string;
  groupLabel: string;
  displayName: string;
  originMeta: string;
  shortListenerInterfaces: ReadonlyArray<ListenerInterfaceChip>;
  valveScopeLabel: string;
  visibleAnomalies: ReadonlyArray<string>;
  previewText: string;
  previewTextLower: string;
  extraSearchText: string;
  extraSearchTextLower: string;
  searchHaystack: string;
}

const EMPTY_LISTENER_CHIPS: ReadonlyArray<ListenerInterfaceChip> = [];
const EMPTY_STRING_LIST: ReadonlyArray<string> = [];

export function indexJavaContainerComponents(
  components: ReadonlyArray<JavaContainerComponent>
): IndexedJavaContainerComponent[] {
  return components.map((comp) => {
    const displayClass = comp.instance_class || comp.class_name;
    const groupLabel = comp.scope !== 'context' ? comp.scope : comp.context_path || '/';
    const displayName = comp.name || shortClassName(displayClass);
    const originMeta =
      comp.class_loader || comp.code_source
        ? `${shortClassName(comp.class_loader || '')}${
            comp.code_source ? ` · ${shortCodeSource(comp.code_source)}` : ''
          }`
        : '';
    const shortListenerInterfaces =
      comp.type === 'listener' && (comp.interfaces?.length ?? 0) > 0
        ? (comp.interfaces ?? []).slice(0, 2).map((iface) => ({
            full: iface,
            short: shortClassName(iface),
          }))
        : EMPTY_LISTENER_CHIPS;
    const valveScopeLabel = comp.type === 'valve' ? `${comp.scope}:${comp.context_path}` : '';
    const visibleAnomalies =
      comp.anomaly_reasons && comp.anomaly_reasons.length > 0
        ? comp.anomaly_reasons.filter((r) => r !== 'no_class_on_disk')
        : EMPTY_STRING_LIST;

    const previewParts: string[] = [groupLabel, displayName, displayClass];
    if (comp.detail) {
      previewParts.push(comp.detail);
    }
    if (comp.url_patterns?.length) {
      previewParts.push(...comp.url_patterns);
    }
    if (comp.servlet_names?.length) {
      for (const sn of comp.servlet_names) {
        previewParts.push(`servlet:${sn}`);
      }
    }
    for (const chip of shortListenerInterfaces) {
      previewParts.push(chip.short);
    }
    if (valveScopeLabel) {
      previewParts.push(valveScopeLabel);
    }
    if (originMeta) {
      previewParts.push(originMeta);
    }
    const previewText = previewParts.filter(Boolean).join(' ');
    const previewTextLower = previewText.toLowerCase();

    const extraParts: string[] = [
      comp.name,
      comp.detail ?? '',
      comp.class_name,
      comp.instance_class ?? '',
      comp.context_path,
      comp.scope,
      comp.class_loader ?? '',
      comp.code_source ?? '',
      comp.class_sha256 ?? '',
      ...(comp.url_patterns ?? []),
      ...(comp.servlet_names ?? []),
      ...(comp.interfaces ?? []),
      ...(comp.anomaly_reasons ?? []),
    ];
    const extraSearchText = extraParts.filter(Boolean).join(' ');
    const extraSearchTextLower = extraSearchText.toLowerCase();

    return {
      comp,
      displayClass,
      groupLabel,
      displayName,
      originMeta,
      shortListenerInterfaces,
      valveScopeLabel,
      visibleAnomalies,
      previewText,
      previewTextLower,
      extraSearchText,
      extraSearchTextLower,
      searchHaystack: `${previewTextLower} ${extraSearchTextLower}`,
    };
  });
}

export function filterIndexedJavaContainerComponents(
  items: ReadonlyArray<IndexedJavaContainerComponent>,
  typeFilter: JavaContainerTypeFilter,
  suspiciousOnly: boolean,
  searchNeedle: string
): ReadonlyArray<IndexedJavaContainerComponent> {
  const needle = searchNeedle.trim().toLowerCase();
  if (typeFilter === 'all' && !suspiciousOnly && !needle) {
    return items;
  }
  return items.filter((item) => {
    if (typeFilter !== 'all' && item.comp.type !== typeFilter) return false;
    if (suspiciousOnly && !item.comp.suspicious) return false;
    if (!needle) return true;
    return item.searchHaystack.includes(needle);
  });
}

export interface JavaContainerSearchMatchSpec {
  id: string;
  rowIndex: number;
  ratio: number;
  before: string;
  match: string;
  after: string;
  cutStart: boolean;
  cutEnd: boolean;
  tag: string;
}

export interface BuildJavaContainerSearchMatchSpecsParams {
  items: ReadonlyArray<IndexedJavaContainerComponent>;
  searchNeedle: string;
  offsets: Float64Array;
  totalScrollHeight: number;
  headerHeight: number;
  maxTicks: number;
}

export function buildJavaContainerSearchMatchSpecs(
  params: BuildJavaContainerSearchMatchSpecsParams
): JavaContainerSearchMatchSpec[] {
  const { items, searchNeedle, offsets, totalScrollHeight, headerHeight, maxTicks } = params;
  const trimmed = searchNeedle.trim();
  if (!trimmed || items.length === 0 || maxTicks <= 0) {
    return [];
  }

  const lowerNeedle = trimmed.toLowerCase();
  const safeTotalHeight = Math.max(1, totalScrollHeight);
  const tickCount = Math.min(items.length, maxTicks);
  const specs: JavaContainerSearchMatchSpec[] = [];

  for (let tickIdx = 0; tickIdx < tickCount; tickIdx += 1) {
    const rowIndex =
      items.length <= maxTicks ? tickIdx : Math.floor((tickIdx * items.length) / tickCount);
    const item = items[rowIndex];
    const rowTop = offsets[rowIndex] ?? 0;
    const rowBottom = offsets[rowIndex + 1] ?? rowTop;
    const rowHeight = Math.max(1, rowBottom - rowTop);
    const absTop = headerHeight + rowTop + rowHeight / 2;
    const ratio = clamp(absTop / safeTotalHeight, 0, 1);

    let sourceText = item.previewText;
    let matchStart = item.previewTextLower.indexOf(lowerNeedle);
    if (matchStart < 0) {
      sourceText = item.extraSearchText;
      matchStart = item.extraSearchTextLower.indexOf(lowerNeedle);
    }
    const safeStart = matchStart >= 0 ? matchStart : 0;
    const snippet = extractMatchSnippet(sourceText, safeStart, trimmed.length, 30, 44);

    specs.push({
      id: `match-${rowIndex}`,
      rowIndex,
      ratio,
      before: snippet.before,
      match: snippet.match || trimmed,
      after: snippet.after,
      cutStart: snippet.cutStart,
      cutEnd: snippet.cutEnd,
      tag: item.groupLabel,
    });
  }

  return specs;
}
