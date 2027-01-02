import type { MCPNetworkSettings } from '@/types';

export type ClientTemplateFormat = 'claude-code' | 'cursor' | 'codex' | 'json';
export type ClientHostTarget = 'localhost' | 'docker';

export const DEFAULT_MCP_NETWORK_SETTINGS: MCPNetworkSettings = {
  listen_addr: '127.0.0.1:18765',
  auto_start: true,
  allow_container_hosts: false,
  allowed_hosts: [],
  allowed_origins: [],
  allow_non_loopback_bind: false,
};

export function buildClientConfig(
  format: ClientTemplateFormat,
  url: string,
  token: string
): string {
  switch (format) {
    case 'claude-code':
      return `claude mcp add --transport http noone ${url} \\\n  --header "Authorization: Bearer ${token}"`;
    case 'codex':
      return `[mcp_servers.noone]\nurl = "${url}"\nhttp_headers = { Authorization = "Bearer ${token}" }`;
    case 'cursor':
      return JSON.stringify(
        {
          mcpServers: {
            noone: {
              url,
              headers: {
                Authorization: `Bearer ${token}`,
              },
            },
          },
        },
        null,
        2
      );
    case 'json':
    default:
      return JSON.stringify(
        {
          mcpServers: {
            noone: {
              type: 'streamable-http',
              url,
              headers: {
                Authorization: `Bearer ${token}`,
              },
            },
          },
        },
        null,
        2
      );
  }
}

export function extractListenPort(addr: string, fallback = '18765'): string {
  const trimmed = addr.trim();
  if (!trimmed) return fallback;
  const colonIdx = trimmed.lastIndexOf(':');
  if (colonIdx <= 0) return fallback;
  const portPart = trimmed.slice(colonIdx + 1).trim();
  if (!/^\d+$/.test(portPart)) return fallback;
  const num = Number(portPart);
  return num > 0 && num <= 65535 ? portPart : fallback;
}

export function resolveClientTemplateUrl(
  target: ClientHostTarget,
  statusUrl: string,
  listenAddr: string
): string {
  const activeHostPort = (() => {
    const trimmedUrl = statusUrl.trim();
    if (trimmedUrl) {
      try {
        const parsed = new URL(trimmedUrl);
        if (parsed.host) return parsed.host;
      } catch {
        // fall through to listenAddr
      }
    }
    return listenAddr.trim();
  })();

  const port = extractListenPort(activeHostPort, extractListenPort(listenAddr));
  if (target === 'docker') {
    return `http://host.docker.internal:${port}/mcp`;
  }
  if (
    activeHostPort.startsWith('0.0.0.0:') ||
    activeHostPort.startsWith('[::]:') ||
    activeHostPort.startsWith(':::')
  ) {
    return `http://127.0.0.1:${port}/mcp`;
  }
  return statusUrl.trim() || `http://${listenAddr.trim() || '127.0.0.1:18765'}/mcp`;
}

export function parseCommaSeparatedEntries(raw: string): string[] {
  return raw
    .split(/[\s,]+/)
    .map((item) => item.trim())
    .filter(Boolean);
}
