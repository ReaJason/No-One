import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { REPO_ROOT, allocateFreePort, stopChildProcess, waitForHTTPReady } from './server';

export type DesktopScreenshotRuntime = 'java' | 'dotnet' | 'nodejs' | 'php' | 'asp';

export interface JavaHostReady {
  url: string;
  port: number;
  jvm_version: string;
  os_name: string;
  os_arch: string;
  headless_property: boolean;
  headless_runtime: boolean;
  headless: boolean;
  desktop_module_present: boolean;
  display: string;
  wayland_display: string;
  connector_path: string;
  plugin_path: string;
  response_carrier: string;
  response_encoding: string;
  response_field: string;
  response_content_type: string;
}

export interface DesktopScreenshotHost {
  runtime: DesktopScreenshotRuntime;
  endpoint: string;
  statsURL: string;
  pskHex: string;
  javaReady?: JavaHostReady;
  frames: () => Promise<number>;
  stop: () => Promise<void>;
}

export interface DesktopScreenshotHostOptions {
  headless?: boolean;
  croppedJre?: boolean;
  javaExecutable?: string;
  javacExecutable?: string;
  jlinkExecutable?: string;
  responseCarrier?: 'raw_body' | 'header' | 'cookie';
  responseEncoding?: 'raw' | 'base64url' | 'hex';
  responseField?: string;
  responseContentType?: string;
}

const CONNECTOR_DIR = path.join(REPO_ROOT, 'internal', 'assets', 'dist');
const JAVA_TARGET_SOURCE = path.join(
  REPO_ROOT,
  'tests',
  'interop',
  'java',
  'DesktopScreenshotTarget.java'
);

interface SpawnedHost {
  proc: ChildProcess;
  output: () => string;
}

function readOutput(chunks: string[]): string {
  return chunks.join('').slice(-20_000);
}

function formatExecError(error: unknown): string {
  if (!(error instanceof Error)) return String(error);
  const detail = error as Error & {
    stdout?: string | Buffer;
    stderr?: string | Buffer;
  };
  const stdout = detail.stdout ? String(detail.stdout) : '';
  const stderr = detail.stderr ? String(detail.stderr) : '';
  return [error.message, stdout, stderr].filter(Boolean).join('\n');
}

function runCommand(command: string, args: string[], cwd = REPO_ROOT): void {
  try {
    execFileSync(command, args, {
      cwd,
      env: process.env,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
  } catch (error) {
    throw new Error(`${command} failed:\n${formatExecError(error)}`, { cause: error });
  }
}

function spawnHost(
  command: string,
  args: string[],
  cwd: string,
  env: NodeJS.ProcessEnv
): SpawnedHost {
  const chunks: string[] = [];
  const proc = spawn(command, args, {
    cwd,
    env,
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  proc.stdout?.on('data', (chunk) => chunks.push(String(chunk)));
  proc.stderr?.on('data', (chunk) => chunks.push(String(chunk)));
  return { proc, output: () => readOutput(chunks) };
}

async function waitForHostReady(host: SpawnedHost, statsURL: string, label: string): Promise<void> {
  try {
    await waitForHTTPReady(statsURL, 20_000, () => host.proc.exitCode !== null);
  } catch (error) {
    throw new Error(`${label} host failed to start: ${String(error)}\n${host.output()}`, {
      cause: error,
    });
  }
  if (host.proc.exitCode !== null) {
    throw new Error(`${label} host exited with code ${host.proc.exitCode}\n${host.output()}`);
  }
}

function createHostHandle(
  runtime: DesktopScreenshotRuntime,
  proc: ChildProcess,
  tempDir: string,
  pskHex: string,
  endpoint: string,
  statsURL: string,
  javaReady?: JavaHostReady
): DesktopScreenshotHost {
  let stopPromise: Promise<void> | null = null;
  return {
    runtime,
    endpoint,
    statsURL,
    pskHex,
    javaReady,
    frames: async () => {
      const response = await fetch(statsURL);
      if (!response.ok) {
        throw new Error(`GET ${statsURL} failed with HTTP ${response.status}`);
      }
      const payload = (await response.json()) as { frames?: unknown };
      if (typeof payload.frames !== 'number' || !Number.isFinite(payload.frames)) {
        throw new Error(`invalid frames payload from ${statsURL}: ${JSON.stringify(payload)}`);
      }
      return payload.frames;
    },
    stop: async () => {
      if (!stopPromise) {
        stopPromise = (async () => {
          await stopChildProcess(proc);
          fs.rmSync(tempDir, { recursive: true, force: true });
        })();
      }
      await stopPromise;
    },
  };
}

function resolveSiblingExecutable(executable: string | undefined, name: string): string {
  if (!executable) return name;
  const candidate = path.join(path.dirname(executable), name);
  return fs.existsSync(candidate) ? candidate : name;
}

function jlinkCompression(jlinkExecutable: string): string {
  try {
    const output = execFileSync(jlinkExecutable, ['--version'], {
      cwd: REPO_ROOT,
      env: process.env,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    const major = Number.parseInt(output.trim().split('.')[0], 10);
    return Number.isFinite(major) && major >= 21 ? 'zip-6' : '2';
  } catch {
    return '2';
  }
}

function buildCroppedJre(tempDir: string, jlinkExecutable: string): string {
  const outputDir = path.join(tempDir, 'cropped-jre');
  const baseArgs = [
    '--add-modules',
    'java.base,jdk.httpserver',
    '--output',
    outputDir,
    '--strip-debug',
    '--no-man-pages',
    '--no-header-files',
  ];
  const preferred = jlinkCompression(jlinkExecutable);
  try {
    runCommand(jlinkExecutable, [...baseArgs, `--compress=${preferred}`]);
    return path.join(outputDir, 'bin', 'java');
  } catch (primaryError) {
    fs.rmSync(outputDir, { recursive: true, force: true });
    if (preferred !== '2') {
      try {
        runCommand(jlinkExecutable, [...baseArgs, '--compress=2']);
        return path.join(outputDir, 'bin', 'java');
      } catch {
        fs.rmSync(outputDir, { recursive: true, force: true });
      }
    }
    try {
      runCommand(jlinkExecutable, baseArgs);
      return path.join(outputDir, 'bin', 'java');
    } catch {
      fs.rmSync(outputDir, { recursive: true, force: true });
      throw primaryError;
    }
  }
}

const compiledJavaTargetCache = new Map<string, string>();
let javaCacheCleanupRegistered = false;

function getOrCompileDesktopScreenshotTarget(javacExecutable: string): string {
  const cached = compiledJavaTargetCache.get(javacExecutable);
  if (cached && fs.existsSync(path.join(cached, 'DesktopScreenshotTarget.class'))) {
    return cached;
  }
  const classesDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-desktop-target-cls-'));
  try {
    runCommand(javacExecutable, [
      '-g:none',
      '-source',
      '1.8',
      '-target',
      '1.8',
      '-d',
      classesDir,
      JAVA_TARGET_SOURCE,
    ]);
  } catch (error) {
    fs.rmSync(classesDir, { recursive: true, force: true });
    throw error;
  }
  compiledJavaTargetCache.set(javacExecutable, classesDir);
  if (!javaCacheCleanupRegistered) {
    javaCacheCleanupRegistered = true;
    process.once('exit', () => {
      for (const dir of compiledJavaTargetCache.values()) {
        fs.rmSync(dir, { recursive: true, force: true });
      }
      compiledJavaTargetCache.clear();
    });
  }
  return classesDir;
}

async function startJavaHost(
  tempDir: string,
  pskHex: string,
  options: DesktopScreenshotHostOptions
): Promise<DesktopScreenshotHost> {
  const javacExecutable = options.javacExecutable ?? 'javac';
  const jlinkExecutable =
    options.jlinkExecutable ??
    resolveSiblingExecutable(options.javaExecutable ?? options.javacExecutable, 'jlink');
  const classesDir = getOrCompileDesktopScreenshotTarget(javacExecutable);

  const readyFile = path.join(tempDir, 'ready.json');
  const headless = options.headless ?? true;
  const hasResponseOptions =
    options.responseCarrier !== undefined ||
    options.responseEncoding !== undefined ||
    options.responseField !== undefined ||
    options.responseContentType !== undefined;
  const responseCarrier = options.responseCarrier ?? 'raw_body';
  const responseEncoding = options.responseEncoding ?? 'raw';
  const responseField = options.responseField ?? '';
  const responseContentType = options.responseContentType ?? 'application/octet-stream';
  const command = options.croppedJre
    ? buildCroppedJre(tempDir, jlinkExecutable)
    : (options.javaExecutable ?? 'java');
  const args = [
    `-Djava.awt.headless=${headless ? 'true' : 'false'}`,
    '-cp',
    classesDir,
    'DesktopScreenshotTarget',
    path.join(CONNECTOR_DIR, 'NoOneConnector.class'),
    path.join(CONNECTOR_DIR, 'plugins', 'DesktopScreenshotPlugin.class'),
    pskHex,
    readyFile,
    ...(hasResponseOptions
      ? [responseCarrier, responseEncoding, responseField, responseContentType]
      : []),
  ];
  const host = spawnHost(command, args, REPO_ROOT, process.env);
  const proc = host.proc;

  const deadline = Date.now() + 20_000;
  while (Date.now() < deadline) {
    if (proc.exitCode !== null) {
      throw new Error(`Java host exited with code ${proc.exitCode}\n${host.output()}`);
    }
    if (fs.existsSync(readyFile) && fs.statSync(readyFile).size > 0) break;
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  if (!fs.existsSync(readyFile) || fs.statSync(readyFile).size === 0) {
    await stopChildProcess(proc);
    throw new Error(`Java host did not publish readiness\n${host.output()}`);
  }

  const ready = JSON.parse(fs.readFileSync(readyFile, 'utf8')) as JavaHostReady;
  if (!ready.url || typeof ready.port !== 'number') {
    await stopChildProcess(proc);
    throw new Error(`Java host readiness payload is incomplete: ${JSON.stringify(ready)}`);
  }
  const statsURL = `http://127.0.0.1:${ready.port}/stats`;
  try {
    await waitForHostReady(host, statsURL, 'Java');
  } catch (error) {
    await stopChildProcess(proc);
    throw error;
  }
  return createHostHandle('java', proc, tempDir, pskHex, ready.url, statsURL, ready);
}

function writeNodeServer(tempDir: string, connectorPath: string, aspMode: boolean): string {
  const serverPath = path.join(tempDir, 'server.cjs');
  const source = aspMode
    ? `'use strict';
const crypto = require('node:crypto');
const fs = require('node:fs');
const http = require('node:http');
const vm = require('node:vm');

const raw = fs.readFileSync(${JSON.stringify(connectorPath)}, 'utf8');
const match = raw.match(/^<%@\\s*Language="JScript"\\s*%><%([\\s\\S]*)%>\\s*$/);
if (!match) throw new Error('invalid Classic ASP wrapper');
const sandbox = {
  Enumerator: function (col) {
    let index = 0;
    const items = (col && col._items) || [];
    this.atEnd = () => index >= items.length;
    this.item = () => items[index];
    this.moveNext = () => {
      index += 1;
    };
  },
  ScriptEngine: () => 'JScript',
  ScriptEngineMajorVersion: () => 5,
  ScriptEngineMinorVersion: () => 8,
  Server: {
    ScriptTimeout: 90,
    MapPath: () => 'C:\\\\inetpub\\\\wwwroot\\\\app',
    CreateObject: () => {
      throw new Error('COM unavailable');
    },
  },
  Request: {
    ServerVariables: () => '',
    Cookies: { _keys: [] },
  },
};
vm.createContext(sandbox);
vm.runInContext(match[1], sandbox, { filename: 'NoOneConnector.asp' });
const Connector = sandbox.NoOneConnector;
const psk = Array.from(Buffer.from(process.env.DESKTOP_SCREENSHOT_PSK_HEX, 'hex'));
const connector = new Connector(psk, null, 0);
let frames = 0;

const server = http.createServer((req, res) => {
  const pathname = new URL(req.url || '/', 'http://127.0.0.1').pathname;
  if (req.method === 'GET' && pathname === '/stats') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ frames }));
    return;
  }
  if (req.method !== 'POST' || pathname !== '/nnep') {
    res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' });
    res.end('not found');
    return;
  }
  frames += 1;
  const chunks = [];
  req.on('data', (chunk) => chunks.push(chunk));
  req.on('end', () => {
    try {
      const wire = Array.from(Buffer.concat(chunks));
      const output = connector.handleInboundFrame(wire, Math.floor(Date.now() / 1000));
      if (!output) {
        res.writeHead(422, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('invalid NNEP frame');
        return;
      }
      res.writeHead(200, { 'Content-Type': 'application/octet-stream' });
      res.end(Buffer.from(output));
    } catch (error) {
      res.writeHead(500, { 'Content-Type': 'text/plain; charset=utf-8' });
      res.end(String(error && error.stack ? error.stack : error));
    }
  });
});

server.listen(Number(process.env.DESKTOP_SCREENSHOT_PORT), '127.0.0.1');
for (const signal of ['SIGTERM', 'SIGINT']) {
  process.on(signal, () => {
    server.close(() => process.exit(0));
    if (typeof server.closeAllConnections === 'function') server.closeAllConnections();
  });
}
`
    : `'use strict';
const http = require('node:http');
const { NoOneConnector } = require(process.env.DESKTOP_SCREENSHOT_CONNECTOR);

const psk = Buffer.from(process.env.DESKTOP_SCREENSHOT_PSK_HEX, 'hex');
const connector = new NoOneConnector(psk, undefined, Buffer.alloc(4));
let frames = 0;

const server = http.createServer((req, res) => {
  const pathname = new URL(req.url || '/', 'http://127.0.0.1').pathname;
  if (req.method === 'GET' && pathname === '/stats') {
    res.writeHead(200, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify({ frames }));
    return;
  }
  if (req.method !== 'POST' || pathname !== '/nnep') {
    res.writeHead(404, { 'Content-Type': 'text/plain; charset=utf-8' });
    res.end('not found');
    return;
  }
  frames += 1;
  const chunks = [];
  let total = 0;
  req.on('data', (chunk) => {
    total += chunk.length;
    if (total > 2 * 1024 * 1024) {
      req.destroy();
      return;
    }
    chunks.push(chunk);
  });
  req.on('end', async () => {
    try {
      const output = await connector.handleInboundFrameAsync(
        Buffer.concat(chunks),
        Math.floor(Date.now() / 1000)
      );
      if (!output) {
        res.writeHead(422, { 'Content-Type': 'text/plain; charset=utf-8' });
        res.end('invalid NNEP frame');
        return;
      }
      res.writeHead(200, { 'Content-Type': 'application/octet-stream' });
      res.end(output);
    } catch (error) {
      res.writeHead(500, { 'Content-Type': 'text/plain; charset=utf-8' });
      res.end(String(error && error.stack ? error.stack : error));
    }
  });
});

server.listen(Number(process.env.DESKTOP_SCREENSHOT_PORT), '127.0.0.1');
for (const signal of ['SIGTERM', 'SIGINT']) {
  process.on(signal, () => {
    server.close(() => process.exit(0));
    if (typeof server.closeAllConnections === 'function') server.closeAllConnections();
  });
}
`;
  fs.writeFileSync(serverPath, source, 'utf8');
  return serverPath;
}

async function startNodeHost(
  tempDir: string,
  pskHex: string,
  aspMode: boolean
): Promise<DesktopScreenshotHost> {
  const port = await allocateFreePort();
  const connectorPath = aspMode
    ? path.join(CONNECTOR_DIR, 'NoOneConnector.asp')
    : path.join(CONNECTOR_DIR, 'NoOneConnector.js');
  const serverPath = writeNodeServer(tempDir, connectorPath, aspMode);
  const host = spawnHost(process.execPath, [serverPath], tempDir, {
    ...process.env,
    DESKTOP_SCREENSHOT_PORT: String(port),
    DESKTOP_SCREENSHOT_PSK_HEX: pskHex,
    DESKTOP_SCREENSHOT_CONNECTOR: connectorPath,
  });
  const statsURL = `http://127.0.0.1:${port}/stats`;
  try {
    await waitForHostReady(host, statsURL, aspMode ? 'Classic ASP' : 'Node.js');
  } catch (error) {
    await stopChildProcess(host.proc);
    throw error;
  }
  return createHostHandle(
    aspMode ? 'asp' : 'nodejs',
    host.proc,
    tempDir,
    pskHex,
    `http://127.0.0.1:${port}/nnep`,
    statsURL
  );
}

function writePhpRouter(tempDir: string): string {
  const routerPath = path.join(tempDir, 'router.php');
  fs.writeFileSync(
    routerPath,
    `<?php
require_once getenv('DESKTOP_SCREENSHOT_CONNECTOR');

$path = parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH);
$method = $_SERVER['REQUEST_METHOD'];
$statsFile = getenv('DESKTOP_SCREENSHOT_STATS_FILE');

if ($method === 'GET' && $path === '/stats') {
    $frames = 0;
    if (is_file($statsFile)) {
        $raw = @file_get_contents($statsFile);
        if (is_string($raw) && trim($raw) !== '') $frames = (int) trim($raw);
    }
    header('Content-Type: application/json');
    echo json_encode(array('frames' => $frames));
    return true;
}

if ($method !== 'POST' || $path !== '/nnep') {
    http_response_code(404);
    header('Content-Type: text/plain; charset=utf-8');
    echo 'not found';
    return true;
}

$lock = fopen($statsFile, 'c+');
if ($lock !== false) {
    flock($lock, LOCK_EX);
    $raw = stream_get_contents($lock);
    $frames = (is_string($raw) && trim($raw) !== '') ? (int) trim($raw) : 0;
    $frames += 1;
    ftruncate($lock, 0);
    rewind($lock);
    fwrite($lock, (string) $frames);
    fflush($lock);
    flock($lock, LOCK_UN);
    fclose($lock);
}

$wire = file_get_contents('php://input');
$connector = new NoOneConnector(
    hex2bin(getenv('DESKTOP_SCREENSHOT_PSK_HEX')),
    null,
    0,
    null,
    'ephemeral'
);
$output = $connector->handleInboundFrame($wire, time());
if (!is_string($output)) {
    http_response_code(422);
    header('Content-Type: text/plain; charset=utf-8');
    echo 'invalid NNEP frame';
    return true;
}
header('Content-Type: application/octet-stream');
echo $output;
return true;
`,
    'utf8'
  );
  return routerPath;
}

async function startPhpHost(tempDir: string, pskHex: string): Promise<DesktopScreenshotHost> {
  const port = await allocateFreePort();
  const routerPath = writePhpRouter(tempDir);
  const statsFile = path.join(tempDir, 'frames.txt');
  fs.writeFileSync(statsFile, '0', 'utf8');
  const host = spawnHost('php', ['-S', `127.0.0.1:${port}`, routerPath], tempDir, {
    ...process.env,
    DESKTOP_SCREENSHOT_PSK_HEX: pskHex,
    DESKTOP_SCREENSHOT_STATS_FILE: statsFile,
    DESKTOP_SCREENSHOT_CONNECTOR: path.join(CONNECTOR_DIR, 'NoOneConnector.php'),
  });
  const statsURL = `http://127.0.0.1:${port}/stats`;
  try {
    await waitForHostReady(host, statsURL, 'PHP');
  } catch (error) {
    await stopChildProcess(host.proc);
    throw error;
  }
  return createHostHandle(
    'php',
    host.proc,
    tempDir,
    pskHex,
    `http://127.0.0.1:${port}/nnep`,
    statsURL
  );
}

function writeDotNetProject(tempDir: string): { projectPath: string; outputDir: string } {
  const projectDir = path.join(tempDir, 'dotnet-host');
  const outputDir = path.join(projectDir, 'out');
  fs.mkdirSync(projectDir, { recursive: true });
  const middlewareSource = path.join(
    REPO_ROOT,
    'runtimes',
    'connectors',
    'dotnet',
    'NoOneMiddleware.cs'
  );
  const projectPath = path.join(projectDir, 'DesktopScreenshotHost.csproj');
  fs.writeFileSync(
    projectPath,
    `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <ImplicitUsings>enable</ImplicitUsings>
    <Nullable>enable</Nullable>
    <OutputType>Exe</OutputType>
  </PropertyGroup>
  <ItemGroup>
    <Compile Include="${middlewareSource.replace(/&/g, '&amp;').replace(/"/g, '&quot;')}" Link="NoOneMiddleware.cs" />
  </ItemGroup>
</Project>
`,
    'utf8'
  );
  fs.writeFileSync(
    path.join(projectDir, 'Program.cs'),
    `using System.Security.Cryptography;
using System.Text;

namespace DesktopScreenshotHost;

public static class Program
{
    private static int frames;

    public static void Main(string[] args)
    {
        if (args.Length != 3) throw new ArgumentException("connector path, psk hex and port are required");
        byte[] psk = Convert.FromHexString(args[1]);
        byte[] siteBaseId = SHA256.HashData(Encoding.UTF8.GetBytes("NNEP2-EP").Concat(psk).ToArray()).AsSpan(0, 12).ToArray();
        object connector = NoOne.Management.NoOneMiddleware.CreateConnector(
            psk,
            siteBaseId,
            File.ReadAllBytes(args[0])
        );
        NoOne.Management.NoOneMiddleware.Configure(connector);

        var builder = WebApplication.CreateBuilder(Array.Empty<string>());
        builder.WebHost.UseUrls($"http://127.0.0.1:{args[2]}");
        var app = builder.Build();
        app.Use(async (context, next) =>
        {
            if (context.Request.Method == "POST" && context.Request.Path == "/nnep")
            {
                Interlocked.Increment(ref frames);
                await next();
                return;
            }
            if (context.Request.Method == "GET" && context.Request.Path == "/stats")
            {
                context.Response.ContentType = "application/json";
                await context.Response.WriteAsync($"{{\\"frames\\":{Volatile.Read(ref frames)}}}");
                return;
            }
            await next();
        });
        app.UseMiddleware<NoOne.Management.NoOneMiddleware>();
        app.Run(async context =>
        {
            context.Response.StatusCode = 404;
            await context.Response.WriteAsync("not found");
        });
        app.Run();
    }
}
`,
    'utf8'
  );
  return { projectPath, outputDir };
}

async function startDotNetHost(tempDir: string, pskHex: string): Promise<DesktopScreenshotHost> {
  const { projectPath, outputDir } = writeDotNetProject(tempDir);
  runCommand('dotnet', [
    'build',
    projectPath,
    '-c',
    'Release',
    '-nologo',
    '-v',
    'quiet',
    '-o',
    outputDir,
  ]);
  const hostDll = path.join(outputDir, 'DesktopScreenshotHost.dll');
  if (!fs.existsSync(hostDll)) {
    throw new Error(`.NET host build did not produce ${hostDll}`);
  }
  const port = await allocateFreePort();
  const host = spawnHost(
    'dotnet',
    [hostDll, path.join(CONNECTOR_DIR, 'NoOneConnector_net8.dll'), pskHex, String(port)],
    outputDir,
    {
      ...process.env,
      ASPNETCORE_ENVIRONMENT: 'Production',
      DOTNET_CLI_TELEMETRY_OPTOUT: '1',
    }
  );
  const statsURL = `http://127.0.0.1:${port}/stats`;
  try {
    await waitForHostReady(host, statsURL, '.NET');
  } catch (error) {
    await stopChildProcess(host.proc);
    throw error;
  }
  return createHostHandle(
    'dotnet',
    host.proc,
    tempDir,
    pskHex,
    `http://127.0.0.1:${port}/nnep`,
    statsURL
  );
}

export async function startDesktopScreenshotHost(
  runtime: DesktopScreenshotRuntime,
  options: DesktopScreenshotHostOptions = {}
): Promise<DesktopScreenshotHost> {
  const tempDir = fs.mkdtempSync(path.join(os.tmpdir(), `noone-desktop-host-${runtime}-`));
  const pskHex = crypto.randomBytes(32).toString('hex');
  try {
    switch (runtime) {
      case 'java':
        return await startJavaHost(tempDir, pskHex, options);
      case 'nodejs':
        return await startNodeHost(tempDir, pskHex, false);
      case 'php':
        return await startPhpHost(tempDir, pskHex);
      case 'asp':
        return await startNodeHost(tempDir, pskHex, true);
      case 'dotnet':
        return await startDotNetHost(tempDir, pskHex);
    }
  } catch (error) {
    fs.rmSync(tempDir, { recursive: true, force: true });
    throw error;
  }
}
