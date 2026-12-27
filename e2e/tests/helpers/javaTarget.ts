import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

import { REPO_ROOT, stopChildProcess } from './server';

export function resolveJdkHome(): string {
  const candidates = [
    process.env.NOONE_TEST_JAVA_HOME || '',
    process.env.JAVA_HOME || '',
    process.env.JDK8_HOME || '',
    '/Library/Java/JavaVirtualMachines/zulu-17.jdk/Contents/Home',
  ];
  try {
    const javacCmd = process.platform === 'win32' ? 'where' : 'which';
    const out = execFileSync(javacCmd, ['javac'], {
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
    })
      .trim()
      .split(/\r?\n/)[0];
    if (out) {
      const real = fs.realpathSync(out);
      candidates.push(path.dirname(path.dirname(real)));
    }
  } catch {
    // Fallback to explicit JDK_HOME candidates.
  }
  const javacExe = process.platform === 'win32' ? 'javac.exe' : 'javac';
  const javaExe = process.platform === 'win32' ? 'java.exe' : 'java';
  for (const dir of candidates) {
    if (!dir) continue;
    if (
      fs.existsSync(path.join(dir, 'bin', javacExe)) &&
      fs.existsSync(path.join(dir, 'bin', javaExe))
    ) {
      return dir;
    }
  }
  return '';
}

export const JDK_HOME = resolveJdkHome();
export const JAVAC_BIN = JDK_HOME
  ? path.join(JDK_HOME, 'bin', process.platform === 'win32' ? 'javac.exe' : 'javac')
  : '';
export const JAVA_BIN = JDK_HOME
  ? path.join(JDK_HOME, 'bin', process.platform === 'win32' ? 'java.exe' : 'java')
  : '';
export const CONNECTOR_CLASS = path.join(
  REPO_ROOT,
  'internal',
  'assets',
  'dist',
  'NoOneConnector.class'
);
export const REAL_JAVAGEN_DIR =
  process.env.NOONE_JAVAGEN_DIR || path.join(REPO_ROOT, 'build', 'javagen');

export function hasJavaTargetPrereqs(): boolean {
  return (
    Boolean(JAVAC_BIN) &&
    fs.existsSync(JAVAC_BIN) &&
    fs.existsSync(CONNECTOR_CLASS) &&
    fs.existsSync(path.join(REAL_JAVAGEN_DIR, 'javagen-cli.jar'))
  );
}

function buildJavaServerSource(className: string, extraStaticDecl = ''): string {
  return `
import com.sun.net.httpserver.HttpExchange;
import com.sun.net.httpserver.HttpHandler;
import com.sun.net.httpserver.HttpServer;
import java.io.ByteArrayOutputStream;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.reflect.Constructor;
import java.net.InetSocketAddress;

public class ${className} extends ClassLoader {
    ${extraStaticDecl}
    private static byte[] readFile(String path) throws Exception {
        FileInputStream in = new FileInputStream(path);
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        in.close();
        return out.toByteArray();
    }
    private static byte[] readAll(InputStream in) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        int n;
        while ((n = in.read(buf)) != -1) out.write(buf, 0, n);
        return out.toByteArray();
    }
    private static byte[] hexDecode(String hex) {
        byte[] out = new byte[hex.length() / 2];
        for (int i = 0; i < out.length; i++) {
            out[i] = (byte) Integer.parseInt(hex.substring(i * 2, i * 2 + 2), 16);
        }
        return out;
    }
    private Class loadConn(byte[] bytes) {
        return defineClass("NoOneConnector", bytes, 0, bytes.length);
    }
    public static void main(String[] args) throws Exception {
        byte[] connBytes = readFile(args[0]);
        byte[] psk = hexDecode(args[1]);
        Class cls = new ${className}().loadConn(connBytes);
        Constructor ctor = cls.getConstructor(new Class[]{byte[].class});
        final Object connector = ctor.newInstance(new Object[]{psk});

        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", 0), 0);
        server.createContext("/nnep", new HttpHandler() {
            public void handle(HttpExchange ex) throws IOException {
                byte[] req = readAll(ex.getRequestBody());
                byte[][] holder = new byte[1][];
                int now = (int) (System.currentTimeMillis() / 1000L);
                boolean ok = connector.equals(new Object[]{"frame", req, holder, Integer.valueOf(now)});
                byte[] resp = holder[0];
                if (!ok || resp == null) {
                    ex.sendResponseHeaders(400, -1);
                    ex.close();
                    return;
                }
                ex.getResponseHeaders().set("Content-Type", "application/octet-stream");
                ex.sendResponseHeaders(200, resp.length);
                OutputStream os = ex.getResponseBody();
                os.write(resp);
                os.close();
                ex.close();
            }
        });
        server.start();
        System.out.println("READY:" + server.getAddress().getPort());
        System.out.flush();
        try {
            Thread.sleep(10 * 60 * 1000L);
        } catch (InterruptedException ignored) {
        } finally {
            server.stop(0);
        }
    }
}
`;
}

const compiledClassDirCache = new Map<string, string>();
let exitCleanupRegistered = false;

function getOrCompileJavaServer(className: string, extraStaticDecl = ''): string {
  const cacheKey = `${JAVAC_BIN}::${className}::${extraStaticDecl}`;
  const cached = compiledClassDirCache.get(cacheKey);
  if (cached && fs.existsSync(path.join(cached, `${className}.class`))) {
    return cached;
  }

  const classesDir = fs.mkdtempSync(path.join(os.tmpdir(), `noone-e2e-java-cls-${className}-`));
  const srcFile = path.join(classesDir, `${className}.java`);
  fs.writeFileSync(srcFile, buildJavaServerSource(className, extraStaticDecl), 'utf8');
  execFileSync(JAVAC_BIN, ['-d', classesDir, srcFile], { stdio: 'pipe' });
  compiledClassDirCache.set(cacheKey, classesDir);

  if (!exitCleanupRegistered) {
    exitCleanupRegistered = true;
    process.once('exit', () => {
      for (const dir of compiledClassDirCache.values()) {
        fs.rmSync(dir, { recursive: true, force: true });
      }
      compiledClassDirCache.clear();
    });
  }
  return classesDir;
}

export interface JavaNnepTargetOptions {
  className?: string;
  extraStaticDecl?: string;
  jvmArgs?: string[];
  env?: Record<string, string>;
}

export interface JavaNnepTargetHandle {
  endpoint: string;
  proc: ChildProcess;
  stop: () => Promise<void>;
}

export async function startJavaNnepTarget(
  pskHex: string,
  options: JavaNnepTargetOptions = {}
): Promise<JavaNnepTargetHandle> {
  const className = options.className ?? 'E2ENNEPServer';
  const classesDir = getOrCompileJavaServer(className, options.extraStaticDecl ?? '');

  const proc = spawn(
    JAVA_BIN,
    [...(options.jvmArgs ?? []), '-cp', classesDir, className, CONNECTOR_CLASS, pskHex],
    {
      stdio: ['ignore', 'pipe', 'pipe'],
      env: options.env ? { ...process.env, ...options.env } : process.env,
    }
  );
  let stderr = '';
  proc.stderr?.on('data', (chunk) => {
    stderr += String(chunk);
  });

  const port = await new Promise<string>((resolve, reject) => {
    const timer = setTimeout(
      () => reject(new Error(`Java target timed out waiting for READY. stderr:\n${stderr}`)),
      15_000
    );
    let buf = '';
    proc.stdout?.on('data', (chunk) => {
      buf += String(chunk);
      const match = buf.match(/READY:(\d+)/);
      if (match) {
        clearTimeout(timer);
        resolve(match[1]);
      }
    });
    proc.once('exit', (code) => {
      clearTimeout(timer);
      reject(new Error(`Java target exited early (${code}). stderr:\n${stderr}`));
    });
  }).catch(async (err) => {
    await stopChildProcess(proc);
    throw err;
  });

  return {
    endpoint: `http://127.0.0.1:${port}/nnep`,
    proc,
    stop: () => stopChildProcess(proc),
  };
}
