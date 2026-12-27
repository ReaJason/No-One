import { expect } from '@playwright/test';

import type { SessionClient } from './server';

export interface MCPClient {
  rpc: (
    method: string,
    params: Record<string, unknown>,
    siteId?: string
  ) => Promise<Record<string, unknown>>;
  tools: (siteId?: string) => Promise<string[]>;
  call: (
    name: string,
    args: Record<string, unknown>,
    siteId?: string
  ) => Promise<Record<string, unknown>>;
}

export async function rotateMCPKey(client: SessionClient): Promise<string> {
  const rotated = await client.json<{ token: string }>('POST', '/api/mcp/key/rotate');
  expect(rotated.status, JSON.stringify(rotated.data)).toBe(200);
  return rotated.data.token;
}

export async function setMCPPermission(
  client: SessionClient,
  siteId: string,
  scopes: string[],
  allowedRoots: string[]
): Promise<void> {
  const response = await client.json('PUT', `/api/mcp/permissions/${siteId}`, {
    scopes,
    allowed_roots: allowedRoots,
  });
  expect(response.status, JSON.stringify(response.data)).toBe(200);
}

export function createMCPClient(mcpAddr: string, token: string): MCPClient {
  let requestId = 1;

  async function rpc(
    method: string,
    params: Record<string, unknown>,
    siteId?: string
  ): Promise<Record<string, unknown>> {
    const suffix = siteId ? `?site_id=${encodeURIComponent(siteId)}` : '';
    const response = await fetch(`http://${mcpAddr}/mcp${suffix}`, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${token}`,
        'Content-Type': 'application/json',
        Accept: 'application/json, text/event-stream',
      },
      body: JSON.stringify({
        jsonrpc: '2.0',
        id: requestId++,
        method,
        params,
      }),
    });
    expect(response.status, await response.clone().text()).toBe(200);
    return (await response.json()) as Record<string, unknown>;
  }

  async function tools(siteId?: string): Promise<string[]> {
    const response = await rpc('tools/list', {}, siteId);
    const result = response.result as { tools?: Array<{ name: string }> } | undefined;
    return (result?.tools ?? []).map((tool) => tool.name);
  }

  async function call(
    name: string,
    args: Record<string, unknown>,
    siteId?: string
  ): Promise<Record<string, unknown>> {
    const response = await rpc('tools/call', { name, arguments: args }, siteId);
    return response.result as Record<string, unknown>;
  }

  return { rpc, tools, call };
}

export function mcpText(result: Record<string, unknown>): string {
  const content = (result.content ?? []) as Array<{ type?: string; text?: string }>;
  return content
    .filter((item) => item.type === 'text' && item.text)
    .map((item) => item.text)
    .join('\n');
}

export function mcpStructured(result: Record<string, unknown>): Record<string, unknown> {
  if (result.structuredContent && typeof result.structuredContent === 'object') {
    return result.structuredContent as Record<string, unknown>;
  }
  const text = mcpText(result);
  if (!text) throw new Error('MCP tool result has no structured content');
  return JSON.parse(text) as Record<string, unknown>;
}
