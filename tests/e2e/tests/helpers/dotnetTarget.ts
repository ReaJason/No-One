import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { REPO_ROOT, stopChildProcess } from './server';

export const CONNECTOR_NET8_DLL = path.join(
  REPO_ROOT,
  'internal',
  'assets',
  'dist',
  'NoOneConnector_net8.dll'
);
export const MIDDLEWARE_CS = path.join(
  REPO_ROOT,
  'runtimes',
  'connectors',
  'dotnet',
  'NoOneMiddleware.cs'
);

const EXEC_HOST_CSPROJ = `<Project Sdk="Microsoft.NET.Sdk.Web">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>DotNetExecE2EHost</AssemblyName>
    <Nullable>disable</Nullable>
    <ImplicitUsings>disable</ImplicitUsings>
  </PropertyGroup>
</Project>
`;

const EXEC_HOST_PROGRAM_CS = `using System;
using System.IO;
using System.Linq;
using System.Threading.Tasks;
using Microsoft.AspNetCore.Builder;
using Microsoft.AspNetCore.Hosting;
using Microsoft.AspNetCore.Hosting.Server;
using Microsoft.AspNetCore.Hosting.Server.Features;
using Microsoft.AspNetCore.Http;
using Microsoft.Extensions.DependencyInjection;
using Microsoft.Extensions.Hosting;
using Microsoft.Extensions.Logging;
using NoOne.Management;

namespace DotNetExecE2EHost
{
    public static class Program
    {
        public static async Task Main(string[] args)
        {
            Environment.CurrentDirectory = AppContext.BaseDirectory;
            string pskHex = Environment.GetEnvironmentVariable("NOONE_PSK_HEX") ?? "";
            string baseHex = Environment.GetEnvironmentVariable("NOONE_SITE_BASE_ID_HEX") ?? "";
            string connPath = Path.Combine(AppContext.BaseDirectory, "NoOneConnector_net8.dll");
            var connector = NoOneMiddleware.CreateConnector(
                Convert.FromHexString(pskHex),
                Convert.FromHexString(baseHex),
                File.ReadAllBytes(connPath));
            NoOneMiddleware.Configure(connector);

            var builder = WebApplication.CreateBuilder(args);
            builder.Logging.ClearProviders();
            builder.WebHost.UseUrls("http://127.0.0.1:0");

            var app = builder.Build();
            app.UseWebSockets();
            app.Use(next => next.UseNoOneManagement());
            app.MapFallback(async context =>
            {
                context.Response.ContentType = "application/json";
                await context.Response.WriteAsync("{\\"ok\\":true}", context.RequestAborted);
            });

            await app.StartAsync();
            var address = app.Services
                .GetRequiredService<IServer>()
                .Features
                .Get<IServerAddressesFeature>()
                .Addresses
                .First();
            Console.WriteLine("READY:" + address);
            Console.Out.Flush();
            await app.WaitForShutdownAsync();
        }
    }
}
`;

export function resolveDotNetBin(): string {
  const candidates = [process.env.DOTNET_BIN || '', 'dotnet'];
  for (const bin of candidates) {
    if (!bin) continue;
    try {
      const out = execFileSync(bin, ['--version'], {
        encoding: 'utf8',
        stdio: ['ignore', 'pipe', 'ignore'],
      }).trim();
      if (out) return bin;
    } catch {
      // Try next candidate.
    }
  }
  return '';
}

export function resolveRoslynPackPath(): string {
  const candidates = [
    process.env.NOONE_DOTNET_ROSLYN_PACK || '',
    path.join(
      os.homedir(),
      '.noone',
      'assets',
      'dotnet-code-exec',
      'roslyn-net8',
      'roslyn-net8.zip'
    ),
  ];
  for (const candidate of candidates) {
    if (candidate && fs.existsSync(candidate) && fs.statSync(candidate).isFile()) {
      return candidate;
    }
  }
  return '';
}

export function defaultSiteBaseIdHex(pskHex: string): string {
  const psk = Buffer.from(pskHex, 'hex');
  return crypto
    .createHash('sha256')
    .update(Buffer.concat([Buffer.from('NNEP2-EP', 'utf8'), psk]))
    .digest()
    .subarray(0, 12)
    .toString('hex');
}

function formatExecOutput(value: unknown): string {
  if (typeof value === 'string') return value;
  if (Buffer.isBuffer(value)) return value.toString('utf8');
  return '';
}

export function runDotNetBuild(
  dotnetBin: string,
  projectPathOrDir: string,
  outputDir: string,
  cwd: string
): void {
  try {
    execFileSync(
      dotnetBin,
      ['build', projectPathOrDir, '-c', 'Release', '-o', outputDir, '--nologo', '-v', 'quiet'],
      { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], timeout: 180_000 }
    );
  } catch (error) {
    const execError = error as { stdout?: unknown; stderr?: unknown };
    const details =
      error instanceof Error
        ? [error.message, formatExecOutput(execError.stdout), formatExecOutput(execError.stderr)]
        : [String(error)];
    throw new Error(`dotnet build failed\n${details.join('\n')}`, { cause: error });
  }
}

export function buildDotNetLibrary(
  dotnetBin: string,
  workDir: string,
  assemblyName: string,
  csSource: string
): string {
  const projDir = path.join(workDir, `lib_${assemblyName}`);
  const outDir = path.join(projDir, 'out');
  fs.mkdirSync(projDir, { recursive: true });
  fs.writeFileSync(
    path.join(projDir, `${assemblyName}.csproj`),
    `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup>
    <TargetFramework>net8.0</TargetFramework>
    <AssemblyName>${assemblyName}</AssemblyName>
    <ImplicitUsings>disable</ImplicitUsings>
    <Nullable>disable</Nullable>
  </PropertyGroup>
</Project>
`,
    'utf8'
  );
  fs.writeFileSync(path.join(projDir, `${assemblyName}.cs`), csSource, 'utf8');
  runDotNetBuild(dotnetBin, projDir, outDir, projDir);
  return path.join(outDir, `${assemblyName}.dll`);
}

export interface RunningDotNetHost {
  baseURL: string;
  proc: ChildProcess;
  stop: () => Promise<void>;
}

export async function spawnDotNetHostReady(
  dotnetBin: string,
  dllPath: string,
  envOverrides: Record<string, string>,
  timeoutMs = 45_000
): Promise<RunningDotNetHost> {
  const proc = spawn(dotnetBin, [dllPath], {
    stdio: ['ignore', 'pipe', 'pipe'],
    env: { ...process.env, ...envOverrides },
  });

  let logs = '';
  const baseURL = await new Promise<string>((resolve, reject) => {
    let settled = false;
    let buffered = '';
    const finish = (err: Error | null, url?: string) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (err) reject(err);
      else resolve(url || '');
    };
    const timer = setTimeout(() => {
      finish(new Error(`ASP.NET Core host timed out waiting for READY.\n${logs}`));
    }, timeoutMs);

    proc.stdout?.on('data', (chunk: Buffer) => {
      const text = chunk.toString('utf8');
      logs += text;
      buffered += text;
      let idx = buffered.indexOf('\n');
      while (idx >= 0) {
        const line = buffered.slice(0, idx).replace(/\r$/, '');
        buffered = buffered.slice(idx + 1);
        if (line.startsWith('READY:')) {
          finish(null, line.slice('READY:'.length).trim());
          return;
        }
        idx = buffered.indexOf('\n');
      }
    });
    proc.stderr?.on('data', (chunk: Buffer) => {
      logs += chunk.toString('utf8');
    });
    proc.once('error', (err) => finish(new Error(`failed to spawn dotnet host: ${err.message}`)));
    proc.once('exit', (code, signal) =>
      finish(
        new Error(`ASP.NET Core host exited before READY (code=${code}, signal=${signal})\n${logs}`)
      )
    );
  }).catch(async (err) => {
    await stopChildProcess(proc);
    throw err;
  });

  return {
    baseURL,
    proc,
    stop: () => stopChildProcess(proc),
  };
}

export interface DotNet8TargetHandle {
  endpoint: string;
  proc: ChildProcess;
  tmpDir: string;
  stop: () => Promise<void>;
}

export async function startDotNet8Target(
  dotnetBin: string,
  pskHex: string
): Promise<DotNet8TargetHandle> {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-e2e-dotnet-exec-'));
  try {
    const hostSrcDir = path.join(tmpDir, 'host');
    const hostOutDir = path.join(tmpDir, 'host-out');
    fs.mkdirSync(hostSrcDir, { recursive: true });
    fs.writeFileSync(path.join(hostSrcDir, 'DotNetExecE2EHost.csproj'), EXEC_HOST_CSPROJ, 'utf8');
    fs.writeFileSync(path.join(hostSrcDir, 'Program.cs'), EXEC_HOST_PROGRAM_CS, 'utf8');
    fs.copyFileSync(MIDDLEWARE_CS, path.join(hostSrcDir, 'NoOneMiddleware.cs'));

    runDotNetBuild(dotnetBin, hostSrcDir, hostOutDir, hostSrcDir);
    fs.copyFileSync(CONNECTOR_NET8_DLL, path.join(hostOutDir, 'NoOneConnector_net8.dll'));

    const running = await spawnDotNetHostReady(
      dotnetBin,
      path.join(hostOutDir, 'DotNetExecE2EHost.dll'),
      {
        NOONE_PSK_HEX: pskHex,
        NOONE_SITE_BASE_ID_HEX: defaultSiteBaseIdHex(pskHex),
      }
    );

    return {
      endpoint: `${running.baseURL}/agent`,
      proc: running.proc,
      tmpDir,
      stop: async () => {
        await running.stop();
        fs.rmSync(tmpDir, { recursive: true, force: true });
      },
    };
  } catch (err) {
    fs.rmSync(tmpDir, { recursive: true, force: true });
    throw err;
  }
}
