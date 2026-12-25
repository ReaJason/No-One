import type {
  JavaInspectorClassloaderNode,
  JavaInspectorObjectPathSegment,
  JavaInspectorPanelId,
} from '@/types';

const VALID_PANELS = new Set<JavaInspectorPanelId>([
  'threads',
  'objects',
  'classes',
  'heap',
  'classloaders',
]);

export function parseJavaInspectorQueryParams(search: string): {
  panel: JavaInspectorPanelId;
  action?: string;
} {
  const params = new URLSearchParams(search);
  const rawPanel = (params.get('panel') || '').trim().toLowerCase() as JavaInspectorPanelId;
  const panel: JavaInspectorPanelId = VALID_PANELS.has(rawPanel) ? rawPanel : 'threads';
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

export function sanitizeClassFilename(className: string): string {
  const trimmed = className.trim();
  if (!trimmed) return 'Class.class';
  const parts = trimmed.split('.');
  const simple = parts[parts.length - 1] || 'Class';
  const safe = simple.replace(/[^A-Za-z0-9_$]/g, '_') || 'Class';
  return safe.endsWith('.class') ? safe : `${safe}.class`;
}
