import type {
  JavaInspectorClassloaderNode,
  JavaInspectorHeapHistogramRow,
  JavaInspectorObjectPathSegment,
  JavaInspectorObjectRootItem,
  JavaInspectorPrimaryView,
  JavaInspectorThreadItem,
} from '@/types';

const PRIMARY_VIEWS = new Set<JavaInspectorPrimaryView>(['classes', 'objects', 'threads', 'heap']);

export function normalizeJavaInspectorView(panel?: string): JavaInspectorPrimaryView {
  const normalized = (panel || '').trim().toLowerCase();
  if (normalized === 'classloaders') return 'classes';
  if (PRIMARY_VIEWS.has(normalized as JavaInspectorPrimaryView)) {
    return normalized as JavaInspectorPrimaryView;
  }
  return 'classes';
}

export function parseJavaInspectorQueryParams(search: string): {
  panel: JavaInspectorPrimaryView;
  action?: string;
} {
  const params = new URLSearchParams(search);
  const panel = normalizeJavaInspectorView(params.get('panel') || undefined);
  const rawAction = (params.get('action') || '').trim().toLowerCase();
  return rawAction ? { panel, action: rawAction } : { panel };
}

export interface FlattenedClassloaderRow {
  node: JavaInspectorClassloaderNode;
  depth: number;
  hasChildren: boolean;
  expanded: boolean;
}

export function flattenClassloaderTree(
  roots: JavaInspectorClassloaderNode[],
  expandedIds?: ReadonlySet<string>
): FlattenedClassloaderRow[] {
  const out: FlattenedClassloaderRow[] = [];
  const visit = (nodes: JavaInspectorClassloaderNode[], depth: number) => {
    for (const node of nodes) {
      const children = Array.isArray(node.children) ? node.children : [];
      const hasChildren = children.length > 0;
      const expanded = hasChildren ? (expandedIds ? expandedIds.has(node.loader_id) : true) : false;
      out.push({ node, depth, hasChildren, expanded });
      if (hasChildren && expanded) {
        visit(children, depth + 1);
      }
    }
  };
  visit(roots, 0);
  return out;
}

export function collectAllClassloaderIds(roots: JavaInspectorClassloaderNode[]): string[] {
  const ids: string[] = [];
  const visit = (nodes: JavaInspectorClassloaderNode[]) => {
    for (const node of nodes) {
      if (node.loader_id) ids.push(node.loader_id);
      if (Array.isArray(node.children) && node.children.length > 0) {
        visit(node.children);
      }
    }
  };
  visit(roots);
  return ids;
}

function classloaderNodeMatchesQuery(node: JavaInspectorClassloaderNode, needle: string): boolean {
  const haystacks: string[] = [
    node.loader_id || '',
    node.class_name || '',
    node.display_name || '',
    node.name || '',
    node.label || '',
    node.jar_id || '',
    node.jar_label || '',
  ];
  if (Array.isArray(node.context_refs)) {
    for (const cr of node.context_refs) {
      if (typeof cr === 'string') {
        haystacks.push(cr);
      } else if (cr && typeof cr === 'object') {
        if (cr.context_path) haystacks.push(cr.context_path);
        if (cr.type) haystacks.push(cr.type);
      }
    }
  }
  return haystacks.some((h) => h.toLowerCase().includes(needle));
}

export function filterClassloaderTree(
  roots: JavaInspectorClassloaderNode[],
  query: string
): JavaInspectorClassloaderNode[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return roots;
  const visit = (nodes: JavaInspectorClassloaderNode[]): JavaInspectorClassloaderNode[] => {
    const out: JavaInspectorClassloaderNode[] = [];
    for (const node of nodes) {
      const children = Array.isArray(node.children) ? visit(node.children) : [];
      if (classloaderNodeMatchesQuery(node, needle) || children.length > 0) {
        out.push({
          ...node,
          children,
        });
      }
    }
    return out;
  };
  return visit(roots);
}

export function isBootstrapClassloaderId(loaderId?: string): boolean {
  const normalized = (loaderId || '').trim().toLowerCase();
  return normalized === 'bootstrap@0:0' || normalized === 'bootstrap';
}

export interface JavaInspectorCapabilityDef {
  key:
    | 'thread_mxbean'
    | 'deadlock_detection'
    | 'lock_details'
    | 'thread_cpu_time'
    | 'diagnostic_command'
    | 'heap_dump'
    | 'module_access_restricted'
    | 'classloader_classes_readable'
    | 'thread_locals_readable';
  inverted?: boolean;
}

export const JAVA_INSPECTOR_CAPABILITY_DEFS: readonly JavaInspectorCapabilityDef[] = [
  { key: 'thread_mxbean' },
  { key: 'deadlock_detection' },
  { key: 'lock_details' },
  { key: 'thread_cpu_time' },
  { key: 'diagnostic_command' },
  { key: 'heap_dump' },
  { key: 'classloader_classes_readable' },
  { key: 'thread_locals_readable' },
  { key: 'module_access_restricted', inverted: true },
] as const;

export interface CapabilitySummaryItem {
  key: JavaInspectorCapabilityDef['key'];
  rawValue: boolean;
  ok: boolean;
  inverted: boolean;
}

export interface CapabilitySummary {
  ready: number;
  total: number;
  items: CapabilitySummaryItem[];
}

export function summarizeRuntimeCapabilities(
  caps?: Partial<Record<string, boolean>> | null
): CapabilitySummary {
  const source: Partial<Record<string, boolean>> = caps ?? {};
  const items: CapabilitySummaryItem[] = JAVA_INSPECTOR_CAPABILITY_DEFS.map((def) => {
    const rawValue = source[def.key] === true;
    const inverted = def.inverted === true;
    const ok = inverted ? !rawValue : rawValue;
    return { key: def.key, rawValue, ok, inverted };
  });
  const ready = items.filter((item) => item.ok).length;
  return { ready, total: items.length, items };
}

export type ObjectRootGroupKey =
  | 'web_contexts'
  | 'mounted_jars'
  | 'classloaders'
  | 'active_threads'
  | 'all_threads';

export interface ObjectRootOption {
  value: string;
  group: ObjectRootGroupKey;
  rootKind: 'servlet_context' | 'spring_context' | 'classloader' | 'thread' | 'thread_tccl';
  label: string;
  detail?: string;
  contextPath?: string;
  contextId?: string;
  threadId?: number;
  loaderId?: string;
  jarId?: string;
  jarLabel?: string;
}

export interface ObjectRootOptionGroup {
  key: ObjectRootGroupKey;
  options: ObjectRootOption[];
}

function collectMountedJarLoadersFromTree(
  nodes: JavaInspectorClassloaderNode[],
  out: Map<string, { loaderId: string; className: string; jarId: string; jarLabel: string }>
): void {
  for (const node of nodes) {
    const jarId = (node.jar_id || '').trim();
    const jarLabel = (node.jar_label || '').trim();
    const isJarSource = Array.isArray(node.sources) && node.sources.includes('jar_host');
    if (node.loader_id && (jarId || isJarSource || node.loader_id.startsWith('jar_'))) {
      out.set(node.loader_id, {
        loaderId: node.loader_id,
        className: node.class_name || '',
        jarId,
        jarLabel,
      });
    }
    if (Array.isArray(node.children) && node.children.length > 0) {
      collectMountedJarLoadersFromTree(node.children, out);
    }
  }
}

function simpleClassName(fqcn: string): string {
  const trimmed = fqcn.trim();
  if (!trimmed) return '';
  const idx = trimmed.lastIndexOf('.');
  return idx >= 0 ? trimmed.slice(idx + 1) : trimmed;
}

export function buildObjectRootGroups(
  roots: readonly JavaInspectorObjectRootItem[],
  classloaderRoots?: readonly JavaInspectorClassloaderNode[]
): ObjectRootOptionGroup[] {
  const webContexts: ObjectRootOption[] = [];
  const mountedJars: ObjectRootOption[] = [];
  const classloaders: ObjectRootOption[] = [];
  const activeThreads: ObjectRootOption[] = [];
  const allThreads: ObjectRootOption[] = [];

  const jarByLoaderId = new Map<
    string,
    { loaderId: string; className: string; jarId: string; jarLabel: string }
  >();
  if (classloaderRoots && classloaderRoots.length > 0) {
    collectMountedJarLoadersFromTree([...classloaderRoots], jarByLoaderId);
  }

  const seenWebKeys = new Set<string>();
  const seenJarLoaderIds = new Set<string>();
  const seenClassloaderIds = new Set<string>();
  const seenThreadIds = new Set<number>();

  for (const rt of roots) {
    const kind = (rt.kind || '').trim().toLowerCase();
    if (kind === 'servlet_context' || kind === 'spring_context') {
      const ctxPath = (rt.context_path || '').trim();
      const ctxId = (rt.id || '').trim();
      const rawLabel = (rt.label || ctxPath || ctxId || kind).trim();
      const dedupeKey = `${kind}:${ctxPath}:${ctxId}:${rawLabel}`;
      if (seenWebKeys.has(dedupeKey)) continue;
      seenWebKeys.add(dedupeKey);
      const tag = kind === 'spring_context' ? 'Spring' : 'Servlet';
      // Include a unique discriminator so sibling Spring root/servlet contexts sharing one context_path never collide.
      const disc = (
        ctxId ||
        rt.loader_id ||
        rawLabel ||
        ctxPath ||
        String(webContexts.length)
      ).trim();
      webContexts.push({
        value: `${kind}:${ctxPath}:${disc}`,
        group: 'web_contexts',
        rootKind: kind,
        label:
          ctxPath && rawLabel !== ctxPath
            ? `[${tag}] ${ctxPath} (${rawLabel})`
            : `[${tag}] ${rawLabel}`,
        detail: rt.loader_id || rt.class_name,
        contextPath: ctxPath || undefined,
        contextId: ctxId || undefined,
        loaderId: rt.loader_id || undefined,
      });
      continue;
    }

    if (kind === 'classloader') {
      const lid = (rt.loader_id || '').trim();
      if (!lid || isBootstrapClassloaderId(lid)) continue;
      const treeJar = jarByLoaderId.get(lid);
      const jarId = (rt.jar_id || treeJar?.jarId || '').trim();
      const jarLabel = (rt.jar_label || treeJar?.jarLabel || '').trim();
      const isJar =
        Boolean(jarId) ||
        lid.startsWith('jar_') ||
        (Array.isArray(rt.sources) && rt.sources.includes('jar_host'));
      if (isJar) {
        if (seenJarLoaderIds.has(lid)) continue;
        seenJarLoaderIds.add(lid);
        mountedJars.push({
          value: `jar:${lid}`,
          group: 'mounted_jars',
          rootKind: 'classloader',
          label: `${jarLabel || jarId || simpleClassName(rt.label || rt.class_name || lid)} (${jarId || lid})`,
          detail: lid,
          loaderId: lid,
          jarId: jarId || undefined,
          jarLabel: jarLabel || undefined,
        });
      } else {
        if (seenClassloaderIds.has(lid)) continue;
        seenClassloaderIds.add(lid);
        const cls = simpleClassName(rt.label || rt.class_name || lid) || lid;
        classloaders.push({
          value: `classloader:${lid}`,
          group: 'classloaders',
          rootKind: 'classloader',
          label: `${cls} (${lid})`,
          detail: rt.class_name || rt.label,
          loaderId: lid,
        });
      }
      continue;
    }

    if (kind === 'thread' || kind === 'thread_tccl') {
      const tid = rt.thread_id ?? 0;
      if (!Number.isFinite(tid) || tid <= 0 || seenThreadIds.has(tid)) continue;
      seenThreadIds.add(tid);
      const tName = (rt.thread_name || rt.label || `Thread-${tid}`).trim();
      const tState = (rt.state || '').trim().toUpperCase();
      const stateSuffix = tState ? ` [${tState}]` : '';
      const display = `#${tid} ${tName}${stateSuffix}`;
      if (tState === 'RUNNABLE') {
        activeThreads.push({
          value: `active_thread:${tid}`,
          group: 'active_threads',
          rootKind: 'thread',
          label: display,
          detail: rt.group || undefined,
          threadId: tid,
        });
      }
      allThreads.push({
        value: `thread:${tid}`,
        group: 'all_threads',
        rootKind: 'thread',
        label: display,
        detail: rt.group || undefined,
        threadId: tid,
      });
    }
  }

  for (const jar of jarByLoaderId.values()) {
    if (seenJarLoaderIds.has(jar.loaderId)) continue;
    seenJarLoaderIds.add(jar.loaderId);
    mountedJars.push({
      value: `jar:${jar.loaderId}`,
      group: 'mounted_jars',
      rootKind: 'classloader',
      label: `${jar.jarLabel || jar.jarId || simpleClassName(jar.className) || jar.loaderId} (${jar.jarId || jar.loaderId})`,
      detail: jar.loaderId,
      loaderId: jar.loaderId,
      jarId: jar.jarId || undefined,
      jarLabel: jar.jarLabel || undefined,
    });
  }

  const ordered: ObjectRootOptionGroup[] = [
    { key: 'web_contexts', options: webContexts },
    { key: 'mounted_jars', options: mountedJars },
    { key: 'classloaders', options: classloaders },
    { key: 'active_threads', options: activeThreads },
    { key: 'all_threads', options: allThreads },
  ];
  return ordered.filter((g) => g.options.length > 0);
}

export function findObjectRootOptionValue(
  groups: readonly ObjectRootOptionGroup[],
  selection: {
    rootKind: string;
    contextPath?: string;
    contextId?: string;
    threadId?: string | number;
    loaderId?: string;
  }
): string {
  const rk = (selection.rootKind || '').trim().toLowerCase();
  const tid = Number(selection.threadId ?? 0);
  const lid = (selection.loaderId || '').trim();
  const ctx = (selection.contextPath || '').trim();
  const cid = (selection.contextId || '').trim();

  const allOptions = groups.flatMap((g) => g.options);
  if (rk === 'classloader' && lid) {
    const match = allOptions.find((o) => o.rootKind === 'classloader' && o.loaderId === lid);
    if (match) return match.value;
  }
  if (rk === 'servlet_context' || rk === 'spring_context') {
    if (cid) {
      const byId = allOptions.find(
        (o) => o.rootKind === rk && (o.contextPath || '') === ctx && o.contextId === cid
      );
      if (byId) return byId.value;
    }
    if (lid) {
      const byLoader = allOptions.find(
        (o) => o.rootKind === rk && (o.contextPath || '') === ctx && o.loaderId === lid
      );
      if (byLoader) return byLoader.value;
    }
    const exact = allOptions.find((o) => o.rootKind === rk && (o.contextPath || '') === ctx);
    if (exact) return exact.value;
    if (!ctx) {
      const firstOfKind = allOptions.find((o) => o.rootKind === rk);
      if (firstOfKind) return firstOfKind.value;
    }
  }
  if ((rk === 'thread' || rk === 'thread_tccl') && Number.isFinite(tid) && tid > 0) {
    const active = allOptions.find((o) => o.group === 'active_threads' && o.threadId === tid);
    if (active) return active.value;
    const anyThread = allOptions.find((o) => o.group === 'all_threads' && o.threadId === tid);
    if (anyThread) return anyThread.value;
  }
  return '';
}

export function getObjectRootOptionByValue(
  groups: readonly ObjectRootOptionGroup[],
  value: string
): ObjectRootOption | null {
  for (const g of groups) {
    const found = g.options.find((o) => o.value === value);
    if (found) return found;
  }
  return null;
}

export interface JavaInspectorObjectPreset {
  id:
    | 'spring_beans'
    | 'jdbc_datasources'
    | 'property_sources'
    | 'shiro_security_manager'
    | 'servlet_components';
  labelKey:
    | 'ji.preset_spring_beans'
    | 'ji.preset_jdbc_datasources'
    | 'ji.preset_property_sources'
    | 'ji.preset_shiro_security_manager'
    | 'ji.preset_servlet_components';
  classFilter: string;
  match: 'glob';
  includeSubtypes: true;
}

export const JAVA_INSPECTOR_OBJECT_PRESETS: readonly JavaInspectorObjectPreset[] = [
  {
    id: 'spring_beans',
    labelKey: 'ji.preset_spring_beans',
    classFilter: '*ApplicationContext*',
    match: 'glob',
    includeSubtypes: true,
  },
  {
    id: 'jdbc_datasources',
    labelKey: 'ji.preset_jdbc_datasources',
    classFilter: '*DataSource*',
    match: 'glob',
    includeSubtypes: true,
  },
  {
    id: 'property_sources',
    labelKey: 'ji.preset_property_sources',
    classFilter: '*PropertySource*',
    match: 'glob',
    includeSubtypes: true,
  },
  {
    id: 'shiro_security_manager',
    labelKey: 'ji.preset_shiro_security_manager',
    classFilter: '*SecurityManager*',
    match: 'glob',
    includeSubtypes: true,
  },
  {
    id: 'servlet_components',
    labelKey: 'ji.preset_servlet_components',
    classFilter: '*ServletContext*',
    match: 'glob',
    includeSubtypes: true,
  },
] as const;

export const THREAD_STATE_PILLS = [
  'ALL',
  'RUNNABLE',
  'WAITING',
  'TIMED_WAITING',
  'BLOCKED',
] as const;

export type ThreadStatePill = (typeof THREAD_STATE_PILLS)[number];

export interface ThreadStateCounts {
  ALL: number;
  RUNNABLE: number;
  WAITING: number;
  TIMED_WAITING: number;
  BLOCKED: number;
  OTHER: number;
}

export function countThreadStates(
  threads: readonly Pick<JavaInspectorThreadItem, 'state'>[]
): ThreadStateCounts {
  const counts: ThreadStateCounts = {
    ALL: threads.length,
    RUNNABLE: 0,
    WAITING: 0,
    TIMED_WAITING: 0,
    BLOCKED: 0,
    OTHER: 0,
  };
  for (const th of threads) {
    const st = (th.state || '').trim().toUpperCase();
    if (st === 'RUNNABLE') counts.RUNNABLE++;
    else if (st === 'WAITING') counts.WAITING++;
    else if (st === 'TIMED_WAITING') counts.TIMED_WAITING++;
    else if (st === 'BLOCKED') counts.BLOCKED++;
    else counts.OTHER++;
  }
  return counts;
}

export function filterThreads<
  T extends Pick<JavaInspectorThreadItem, 'id' | 'name' | 'state' | 'group'>,
>(threads: readonly T[], stateFilter: string, textQuery = ''): T[] {
  const wantState = (stateFilter || '').trim().toUpperCase();
  const needle = textQuery.trim().toLowerCase();
  return threads.filter((th) => {
    if (wantState && wantState !== 'ALL') {
      if ((th.state || '').trim().toUpperCase() !== wantState) {
        return false;
      }
    }
    if (needle) {
      const matchesName = (th.name || '').toLowerCase().includes(needle);
      const matchesGroup = (th.group || '').toLowerCase().includes(needle);
      const matchesId = String(th.id).includes(needle);
      if (!matchesName && !matchesGroup && !matchesId) return false;
    }
    return true;
  });
}

export function filterHeapHistogramRows<
  T extends Pick<JavaInspectorHeapHistogramRow, 'class_name' | 'display_name' | 'module'>,
>(rows: readonly T[], query: string): T[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [...rows];
  return rows.filter((row) => {
    const display = (row.display_name || '').toLowerCase();
    const cls = (row.class_name || '').toLowerCase();
    const mod = (row.module || '').toLowerCase();
    return display.includes(needle) || cls.includes(needle) || mod.includes(needle);
  });
}

const PRIMITIVE_ARRAY_RE = /^\[+[BCDFIJSZ]$/;

export function normalizeJvmClassNameForInspect(rawClassName: string): string {
  const trimmed = rawClassName.trim();
  if (!trimmed || PRIMITIVE_ARRAY_RE.test(trimmed)) return '';
  const objArrMatch = /^\[+L([^;]+);$/.exec(trimmed);
  if (objArrMatch) {
    return objArrMatch[1].replace(/\//g, '.');
  }
  if (trimmed.endsWith('[]')) {
    const base = trimmed.replace(/(\[\])+$/, '');
    if (['boolean', 'byte', 'char', 'double', 'float', 'int', 'long', 'short'].includes(base)) {
      return '';
    }
    return base;
  }
  return trimmed;
}

export function formatObjectPathSegments(segments: JavaInspectorObjectPathSegment[]): string {
  if (!segments || segments.length === 0) return '$root';
  let out = '$root';
  for (const seg of segments) {
    switch (seg.type) {
      case 'field':
        out += `.${seg.name || '?'}`;
        break;
      case 'static_field':
        out += `::${seg.name || '?'}`;
        break;
      case 'array_index':
      case 'list_index':
      case 'collection_index':
        out += `[${seg.index ?? 0}]`;
        break;
      case 'map_key':
        out += `{key:${seg.value ?? ''}}`;
        break;
      case 'map_entry':
        if (seg.index !== undefined && !seg.value) {
          out += `[entry#${seg.index}.${seg.side || 'value'}]`;
        } else {
          out += `{${seg.side || 'val'}:${seg.value ?? ''}}`;
        }
        break;
      case 'thread_local':
        out += `[tl:${seg.name || seg.value || ''}]`;
        break;
      default:
        out += `.${seg.type}${seg.name ? `(${seg.name})` : ''}`;
        break;
    }
  }
  return out;
}

export function base64ToUint8Array(b64: string): Uint8Array {
  const cleaned = b64.replace(/\s+/g, '');
  const bin = atob(cleaned);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i);
  }
  return bytes;
}

export function formatBytecodeHexPreview(bytes: Uint8Array, maxBytes = 512): string {
  const limit = Math.min(bytes.length, Math.max(0, maxBytes));
  const lines: string[] = [];
  for (let offset = 0; offset < limit; offset += 16) {
    const slice = bytes.subarray(offset, Math.min(offset + 16, limit));
    const addr = offset.toString(16).padStart(8, '0');
    const hexParts: string[] = [];
    let ascii = '';
    for (let i = 0; i < 16; i++) {
      if (i < slice.length) {
        const b = slice[i];
        hexParts.push(b.toString(16).padStart(2, '0'));
        ascii += b >= 0x20 && b <= 0x7e ? String.fromCharCode(b) : '.';
      } else {
        hexParts.push('  ');
        ascii += ' ';
      }
    }
    const leftHex = hexParts.slice(0, 8).join(' ');
    const rightHex = hexParts.slice(8).join(' ');
    lines.push(`${addr}  ${leftHex}  ${rightHex}  |${ascii}|`);
  }
  return lines.join('\n');
}

export function sanitizeClassFilename(className: string): string {
  const trimmed = className.trim();
  if (!trimmed) return 'Class.class';
  const parts = trimmed.split('.');
  const simple = parts[parts.length - 1] || 'Class';
  const safe = simple.replace(/[^A-Za-z0-9_$]/g, '_') || 'Class';
  return safe.endsWith('.class') ? safe : `${safe}.class`;
}
