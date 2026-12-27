import type http from 'node:http';
import Module from 'node:module';

import { REPO_ROOT } from './server';

export type NodeMiddleware = (
  req: http.IncomingMessage,
  res: http.ServerResponse,
  next: () => void
) => void;

interface NodeModuleExports {
  nooneMiddleware?: unknown;
  createNoOneMiddleware?: unknown;
}

interface CompilableNodeModule {
  paths: string[];
  exports: unknown;
  _compile(code: string, filename: string): void;
}

interface NodeModuleConstructor {
  new (id: string): CompilableNodeModule;
  _nodeModulePaths(from: string): string[];
}

function isNodeMiddleware(value: unknown): value is NodeMiddleware {
  return typeof value === 'function';
}

export function loadNodeMiddleware(code: string, filename = 'noone-middleware.js'): NodeMiddleware {
  const ModuleCtor = Module as unknown as NodeModuleConstructor;
  const mod = new ModuleCtor(filename);
  mod.paths = ModuleCtor._nodeModulePaths(REPO_ROOT);
  mod._compile(code, filename);
  const exported = mod.exports;
  if (isNodeMiddleware(exported)) return exported;
  if (exported && typeof exported === 'object') {
    const modExports = exported as NodeModuleExports;
    if (isNodeMiddleware(modExports.nooneMiddleware)) {
      return modExports.nooneMiddleware;
    }
    if (typeof modExports.createNoOneMiddleware === 'function') {
      const created: unknown = (modExports.createNoOneMiddleware as () => unknown)();
      if (isNodeMiddleware(created)) return created;
    }
  }
  throw new Error('Could not resolve middleware export from generated script');
}
