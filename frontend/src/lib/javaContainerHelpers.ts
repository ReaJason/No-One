import type { I18nKey } from '@/lib/i18n';
import type {
  JavaContainerComponent,
  JavaContainerComponentType,
  JavaContainerSnapshotResponse,
  JavaContainerSummary,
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
  'interceptor',
  'controller',
  'webflux_filter',
  'webflux_handler_method',
  'webflux_handler_function',
  'netty_handler',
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

export interface JavaContainerKpiSpec {
  key: 'all' | 'suspicious' | JavaContainerComponentType;
  labelKey: I18nKey;
  value: number;
  alert: boolean;
}

export function buildJavaContainerKpis(
  snapshot: JavaContainerSnapshotResponse | null,
  summary: JavaContainerSummary
): JavaContainerKpiSpec[] {
  const ct = snapshot?.container_type ?? '';
  const isWebFlux = ct === 'spring_webflux';
  const isNetty = ct === 'netty';

  let middle: JavaContainerKpiSpec[];
  if (isWebFlux) {
    const methodCount =
      snapshot?.components.filter((c) => c.type === 'webflux_handler_method').length ?? 0;
    const fnCount =
      snapshot?.components.filter((c) => c.type === 'webflux_handler_function').length ?? 0;
    middle = [
      {
        key: 'webflux_filter',
        labelKey: 'jc.kpi_webflux_filters',
        value: summary.webflux_filter_count ?? 0,
        alert: false,
      },
      {
        key: 'webflux_handler_method',
        labelKey: 'jc.filter_webflux_handler_method',
        value: methodCount,
        alert: false,
      },
      {
        key: 'webflux_handler_function',
        labelKey: 'jc.filter_webflux_handler_function',
        value: fnCount,
        alert: false,
      },
      {
        key: 'netty_handler',
        labelKey: 'jc.kpi_netty_handlers',
        value: summary.netty_handler_count ?? 0,
        alert: false,
      },
    ];
  } else if (isNetty) {
    middle = [
      {
        key: 'netty_handler',
        labelKey: 'jc.kpi_netty_handlers',
        value: summary.netty_handler_count ?? 0,
        alert: false,
      },
      {
        key: 'agent',
        labelKey: 'jc.kpi_agents',
        value: summary.agent_count ?? 0,
        alert: false,
      },
      {
        key: 'filter',
        labelKey: 'jc.kpi_filters',
        value: summary.filter_count,
        alert: false,
      },
      {
        key: 'servlet',
        labelKey: 'jc.kpi_servlets',
        value: summary.servlet_count,
        alert: false,
      },
    ];
  } else {
    middle = [
      {
        key: 'servlet',
        labelKey: 'jc.kpi_servlets',
        value: summary.servlet_count,
        alert: false,
      },
      {
        key: 'filter',
        labelKey: 'jc.kpi_filters',
        value: summary.filter_count,
        alert: false,
      },
      {
        key: 'listener',
        labelKey: 'jc.kpi_listeners',
        value: summary.listener_count,
        alert: false,
      },
      {
        key:
          summary.valve_count === 0 && (summary.controller_count ?? 0) > 0
            ? 'controller'
            : summary.valve_count === 0 && (summary.customizer_count ?? 0) > 0
              ? 'customizer'
              : 'valve',
        labelKey:
          summary.valve_count === 0 && (summary.controller_count ?? 0) > 0
            ? 'jc.kpi_controllers'
            : summary.valve_count === 0 && (summary.customizer_count ?? 0) > 0
              ? 'jc.kpi_customizers'
              : 'jc.kpi_valves',
        value:
          summary.valve_count === 0 && (summary.controller_count ?? 0) > 0
            ? (summary.controller_count ?? 0)
            : summary.valve_count === 0 && (summary.customizer_count ?? 0) > 0
              ? (summary.customizer_count ?? 0)
              : summary.valve_count,
        alert: false,
      },
    ];
  }

  return [
    { key: 'all', labelKey: 'jc.kpi_total', value: summary.total_count, alert: false },
    ...middle,
    {
      key: 'suspicious',
      labelKey: 'jc.kpi_suspicious',
      value: summary.suspicious_count,
      alert: summary.suspicious_count > 0,
    },
  ];
}

export function componentMatchesEndpointPath(
  comp: JavaContainerComponent,
  endpoint?: string
): boolean {
  if (comp.active_endpoint) return true;
  if (
    comp.type === 'customizer' ||
    comp.type === 'netty_handler' ||
    comp.type === 'webflux_filter' ||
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
  if (!comp.url_patterns || comp.url_patterns.length === 0) return false;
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
  return comp.url_patterns.some((raw) => {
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
    case 'interceptor':
      return 'default';
    case 'listener':
    case 'websocket':
      return 'outline';
    case 'agent':
    case 'valve':
    case 'customizer':
    case 'netty_handler':
    case 'servlet':
    case 'controller':
    case 'webflux_handler_method':
    case 'webflux_handler_function':
      return 'secondary';
  }
}

export function isOrderedPipelineComponent(type: JavaContainerComponentType): boolean {
  return (
    type === 'filter' ||
    type === 'valve' ||
    type === 'customizer' ||
    type === 'interceptor' ||
    type === 'webflux_filter' ||
    type === 'netty_handler'
  );
}
