import type { I18nKey } from '@/lib/i18n';
import type {
  DotNetContainerComponent,
  DotNetContainerComponentType,
  DotNetContainerSnapshotResponse,
  DotNetContainerSummary,
} from '@/types';

export type DotNetContainerTypeFilter = 'all' | DotNetContainerComponentType;

export const DOTNET_CONTAINER_COMPONENT_TYPES: readonly DotNetContainerComponentType[] = [
  'http_module',
  'http_handler',
  'http_handler_factory',
  'mvc_route',
  'mvc_controller',
  'mvc_action',
  'mvc_filter',
  'virtual_path_provider',
  'middleware',
  'endpoint',
  'startup_filter',
];

export function dotnetContainerFilterLabelKey(filter: DotNetContainerTypeFilter): I18nKey {
  if (filter === 'all') return 'dc.filter_all';
  return `dc.filter_${filter}`;
}

export function dotnetContainerReasonLabelKey(reason: string): I18nKey | null {
  switch (reason) {
    case 'no_assembly_on_disk':
      return 'dc.reason_no_assembly_on_disk';
    case 'missing_code_source':
      return 'dc.reason_missing_code_source';
    case 'dynamic_assembly':
      return 'dc.reason_dynamic_assembly';
    case 'undeclared_runtime_module':
      return 'dc.reason_undeclared_runtime_module';
    case 'undeclared_runtime_handler':
      return 'dc.reason_undeclared_runtime_handler';
    case 'undeclared_runtime_middleware':
      return 'dc.reason_undeclared_runtime_middleware';
    case 'undeclared_runtime_endpoint':
      return 'dc.reason_undeclared_runtime_endpoint';
    case 'wildcard_route':
      return 'dc.reason_wildcard_route';
    case 'active_connector_component':
      return 'dc.reason_active_connector_component';
    default:
      return null;
  }
}

export function buildVisibleDotNetComponentTypes(
  snapshot: DotNetContainerSnapshotResponse | null,
  currentFilter: DotNetContainerTypeFilter
): DotNetContainerTypeFilter[] {
  if (!snapshot) return ['all'];
  const present = new Set(snapshot.components.map((component) => component.type));
  const visible: DotNetContainerTypeFilter[] = ['all'];
  for (const type of DOTNET_CONTAINER_COMPONENT_TYPES) {
    if (present.has(type) || currentFilter === type) visible.push(type);
  }
  return visible;
}

export function dotnetContainerTypeCount(
  summary: DotNetContainerSummary | undefined,
  type: DotNetContainerTypeFilter,
  components: readonly DotNetContainerComponent[]
): number {
  if (type === 'all') {
    return summary?.total_count || components.length;
  }
  return summary?.counts_by_type?.[type] ?? components.filter((item) => item.type === type).length;
}

export function filterDotNetContainerComponents(
  components: readonly DotNetContainerComponent[],
  typeFilter: DotNetContainerTypeFilter,
  suspiciousOnly: boolean,
  search: string
): DotNetContainerComponent[] {
  const needle = search.trim().toLowerCase();
  return components.filter((component) => {
    if (typeFilter !== 'all' && component.type !== typeFilter) return false;
    if (suspiciousOnly && !component.suspicious) return false;
    if (!needle) return true;
    const haystack = [
      component.type,
      component.application_path,
      component.scope,
      component.name,
      component.class_name,
      component.assembly_name ?? '',
      component.assembly_path ?? '',
      component.url_pattern ?? '',
      component.route_pattern ?? '',
      ...(component.http_methods ?? []),
      ...(component.anomaly_reasons ?? []),
    ]
      .join('\n')
      .toLowerCase();
    return haystack.includes(needle);
  });
}

function routePatternMatches(component: DotNetContainerComponent, endpointPath: string): boolean {
  const contextPath = component.application_path.replace(/\/+$/, '');
  let relativePath = endpointPath;
  if (contextPath && contextPath !== '/') {
    if (endpointPath === contextPath) {
      relativePath = '/';
    } else if (endpointPath.startsWith(`${contextPath}/`)) {
      relativePath = endpointPath.slice(contextPath.length);
    } else {
      return false;
    }
  }
  const patterns = [component.url_pattern, component.route_pattern]
    .map((pattern) => pattern?.trim())
    .filter((pattern): pattern is string => Boolean(pattern));
  for (const pattern of patterns) {
    if (pattern === '*' || pattern === '/*' || pattern === '/**' || pattern === '{*path}') {
      return true;
    }
    const normalized = pattern.startsWith('/') ? pattern : `/${pattern}`;
    const wildcardIndex = normalized.search(/[*{]/);
    if (wildcardIndex >= 0) {
      const prefix = normalized.slice(0, wildcardIndex);
      if (prefix && relativePath.startsWith(prefix)) return true;
      continue;
    }
    if (normalized === relativePath) return true;
  }
  return false;
}

export function dotnetComponentMatchesEndpoint(
  component: DotNetContainerComponent,
  endpoint?: string
): boolean {
  if (component.active_endpoint) return true;
  let endpointPath = '/';
  if (endpoint) {
    try {
      endpointPath = new URL(endpoint).pathname || '/';
    } catch {
      endpointPath = '/';
    }
  }
  return routePatternMatches(component, endpointPath);
}

export function dotnetTypeBadgeVariant(
  type: DotNetContainerComponentType
): 'default' | 'secondary' | 'outline' | 'destructive' {
  switch (type) {
    case 'mvc_filter':
    case 'middleware':
      return 'default';
    case 'http_module':
    case 'http_handler':
    case 'http_handler_factory':
    case 'virtual_path_provider':
    case 'startup_filter':
      return 'outline';
    case 'mvc_route':
    case 'endpoint':
      return 'destructive';
    case 'mvc_controller':
    case 'mvc_action':
      return 'secondary';
  }
}
