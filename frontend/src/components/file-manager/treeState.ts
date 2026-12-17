import {
  getPathBaseName,
  getRootPath,
  isSameRemotePath,
  normalizeRemotePath,
} from './pathUtils.ts';

export interface TreeNode {
  path: string;
  title: string;
  children?: TreeNode[];
  loaded: boolean;
}

function sortRootNodes(nodes: TreeNode[]): TreeNode[] {
  return [...nodes].sort((a, b) =>
    a.path.localeCompare(b.path, undefined, { sensitivity: 'base' })
  );
}

function upsertChainAtDepth(nodes: TreeNode[], chain: string[], isRootLevel: boolean): TreeNode[] {
  const [head, ...rest] = chain;
  if (!head) return nodes;

  let matched = false;
  const next = nodes.map((node) => {
    if (!isSameRemotePath(node.path, head)) return node;
    matched = true;
    if (rest.length === 0) return node;
    return {
      ...node,
      children: upsertChainAtDepth(node.children || [], rest, false),
    };
  });

  if (matched) return next;

  const inserted: TreeNode = {
    path: head,
    title: getPathBaseName(head),
    loaded: false,
    children: rest.length > 0 ? upsertChainAtDepth([], rest, false) : undefined,
  };
  const appended = [...next, inserted];
  return isRootLevel ? sortRootNodes(appended) : appended;
}

export function upsertPathChain(nodes: TreeNode[], chain: string[]): TreeNode[] {
  return upsertChainAtDepth(nodes, chain, true);
}

export function mergeFileRoots(nodes: TreeNode[], fileRoots: readonly string[]): TreeNode[] {
  let next = nodes;
  for (const rawRoot of fileRoots) {
    const trimmed = rawRoot.trim();
    if (!trimmed) continue;
    const root = getRootPath(normalizeRemotePath(trimmed));
    next = upsertPathChain(next, [root]);
  }
  return next;
}

export function resetTreeRoots(currentPath: string, fileRoots: readonly string[]): TreeNode[] {
  const seeds: string[] = [];
  for (const rawRoot of fileRoots) {
    if (rawRoot.trim()) seeds.push(rawRoot);
  }
  if (currentPath.trim()) {
    seeds.push(getRootPath(currentPath));
  }
  if (seeds.length === 0) {
    seeds.push('/');
  }
  return mergeFileRoots([], seeds);
}

export function updateNodeByPath(
  nodes: TreeNode[],
  targetPath: string,
  updater: (node: TreeNode) => TreeNode
): TreeNode[] {
  return nodes.map((node) => {
    if (isSameRemotePath(node.path, targetPath)) return updater(node);
    if (!node.children || node.children.length === 0) return node;
    return {
      ...node,
      children: updateNodeByPath(node.children, targetPath, updater),
    };
  });
}

export function findNode(nodes: TreeNode[], targetPath: string): TreeNode | null {
  for (const node of nodes) {
    if (isSameRemotePath(node.path, targetPath)) return node;
    if (node.children) {
      const hit = findNode(node.children, targetPath);
      if (hit) return hit;
    }
  }
  return null;
}
