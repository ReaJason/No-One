import { test, expect } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';

const BASE_URL = process.env.LAB_TOMCAT_BASE_URL || 'http://127.0.0.1:38082';
const ENDPOINT = `${BASE_URL}/base64_define_class.jsp`;

test.beforeEach(async () => {
  try {
    const response = await fetch(`${BASE_URL}/index.jsp`, { signal: AbortSignal.timeout(2_000) });
    const body = await response.json();
    test.skip(!response.ok || body?.business_ok !== true, `Tomcat lab unavailable at ${BASE_URL}`);
  } catch {
    test.skip(`Tomcat lab unavailable at ${BASE_URL}`);
  }
});

function compileProbeClass(): string {
  const tempDir = fs.mkdtempSync(path.join(os.tmpdir(), 'noone-base64-define-class-'));
  try {
    const source = 'public class Base64DefineClassProbe { public String toString() { return "base64-define-class-ok"; } }';
    fs.writeFileSync(path.join(tempDir, 'Base64DefineClassProbe.java'), source, 'utf8');
    execFileSync('javac', ['--release', '17', 'Base64DefineClassProbe.java'], {
      cwd: tempDir,
      stdio: 'pipe',
    });
    return fs.readFileSync(path.join(tempDir, 'Base64DefineClassProbe.class')).toString('base64');
  } finally {
    fs.rmSync(tempDir, { recursive: true, force: true });
  }
}

test('Tomcat Base64 defineClass 接口加载并实例化请求中的类', async () => {
  const probeBase64 = compileProbeClass();
  const response = await fetch(ENDPOINT, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams({ data: probeBase64 }),
    signal: AbortSignal.timeout(10_000),
  });

  const body = await response.text();
  expect(response.status, body).toBe(200);
  expect(body).toBe('base64-define-class-ok');
});

test('Tomcat Base64 defineClass 接口拒绝缺失参数与非法输入', async () => {
  const missingResponse = await fetch(ENDPOINT, {
    method: 'POST',
    signal: AbortSignal.timeout(10_000),
  });
  expect(missingResponse.status).toBe(400);

  const invalidResponse = await fetch(ENDPOINT, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams({ data: 'not-valid-base64!' }),
    signal: AbortSignal.timeout(10_000),
  });
  expect(invalidResponse.status).toBe(500);
});
