import { spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import Module from 'node:module';

import { allocateFreePort, REPO_ROOT, stopChildProcess, waitForHTTPReady } from './server';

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

export interface InProcessNodeTargetOptions {
  pathname?: string;
  port?: number;
  intercept?: (req: http.IncomingMessage, res: http.ServerResponse, next: () => void) => void;
}

export interface InProcessNodeTarget {
  port: number;
  url: string;
  server: http.Server;
  setMiddleware: (mw: NodeMiddleware | null) => void;
  setMiddlewareFromCode: (code: string, filename?: string) => void;
  stop: () => Promise<void>;
}

export async function startInProcessNodeTarget(
  options: InProcessNodeTargetOptions = {}
): Promise<InProcessNodeTarget> {
  let activeMiddleware: NodeMiddleware | null = null;
  let stopped = false;

  const dispatch = (req: http.IncomingMessage, res: http.ServerResponse) => {
    if (activeMiddleware) {
      activeMiddleware(req, res, () => {
        res.writeHead(404);
        res.end('not handled');
      });
      return;
    }
    res.writeHead(503);
    res.end('middleware not loaded');
  };

  const server = http.createServer((req, res) => {
    if (options.intercept) {
      options.intercept(req, res, () => dispatch(req, res));
      return;
    }
    dispatch(req, res);
  });

  await new Promise<void>((resolve, reject) => {
    server.once('error', reject);
    server.listen(options.port ?? 0, '127.0.0.1', () => resolve());
  });
  const addr = server.address();
  if (!addr || typeof addr === 'string') {
    server.close();
    throw new Error('unexpected in-process Node target address');
  }
  const pathname = options.pathname ?? '/';
  const url = `http://127.0.0.1:${addr.port}${pathname.startsWith('/') ? pathname : `/${pathname}`}`;

  return {
    port: addr.port,
    url,
    server,
    setMiddleware: (mw) => {
      activeMiddleware = mw;
    },
    setMiddlewareFromCode: (code, filename) => {
      activeMiddleware = loadNodeMiddleware(code, filename);
    },
    stop: async () => {
      if (stopped) return;
      stopped = true;
      activeMiddleware = null;
      const closable = server as http.Server & { closeAllConnections?: () => void };
      closable.closeAllConnections?.();
      await new Promise<void>((resolve) => server.close(() => resolve()));
    },
  };
}

export interface SpawnedNodeTargetOptions {
  prefix?: string;
  tmpDir?: string;
  args?: string[];
  cwd?: string;
  installWebSocket?: boolean;
  fallbackHandlerSource?: string;
  middlewareFilename?: string;
}

export interface SpawnedNodeTarget {
  port: number;
  url: string;
  wsUrl: string;
  proc: ChildProcess;
  pid: number;
  tmpDir: string;
  serverPath: string;
  stop: () => Promise<void>;
}

export async function startSpawnedNodeTarget(
  middlewareCode: string,
  options: SpawnedNodeTargetOptions = {}
): Promise<SpawnedNodeTarget> {
  const ownsTmpDir = !options.tmpDir;
  const tmpDir =
    options.tmpDir ??
    fs.mkdtempSync(path.join(os.tmpdir(), options.prefix ?? 'noone-node-target-'));
  const mwPath = path.join(tmpDir, options.middlewareFilename ?? 'noone-middleware.js');
  const serverPath = path.join(tmpDir, 'server.js');
  fs.writeFileSync(mwPath, middlewareCode, 'utf8');

  const port = await allocateFreePort();
  const url = `http://127.0.0.1:${port}/`;
  const wsUrl = `ws://127.0.0.1:${port}/`;
  const fallbackBody =
    options.fallbackHandlerSource ??
    `res.writeHead(200, { 'Content-Type': 'text/plain' });\n  res.end('ok');`;
  const wsInstallLine = options.installWebSocket ? 'mw.install(server);\n' : '';
  const serverSource = `const http = require('node:http');
const mw = require(${JSON.stringify(mwPath)});
const server = http.createServer((req, res) => mw(req, res, () => {
  ${fallbackBody}
}));
${wsInstallLine}server.listen(${port}, '127.0.0.1');
`;
  fs.writeFileSync(serverPath, serverSource, 'utf8');

  const proc = spawn(process.execPath, [serverPath, ...(options.args ?? [])], {
    stdio: 'pipe',
    cwd: options.cwd ?? tmpDir,
  });

  try {
    await waitForHTTPReady(url, 15_000, () => proc.exitCode !== null);
  } catch (err) {
    await stopChildProcess(proc);
    if (ownsTmpDir) fs.rmSync(tmpDir, { recursive: true, force: true });
    throw err;
  }

  let stopped = false;
  return {
    port,
    url,
    wsUrl,
    proc,
    pid: proc.pid!,
    tmpDir,
    serverPath,
    stop: async () => {
      if (stopped) return;
      stopped = true;
      await stopChildProcess(proc);
      if (ownsTmpDir) fs.rmSync(tmpDir, { recursive: true, force: true });
    },
  };
}
