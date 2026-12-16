import type { I18nKey, TranslateFn } from '@/lib/i18n';
import type { RiskPortPreset } from '@/types';

export const MAX_PRESET_PORTS = 1024;

const BUILTIN_CANONICAL_NAMES: Record<string, { canonical: string; labelKey: I18nKey }> = {
  database: { canonical: 'Database & Cache', labelKey: 'portscan.preset_database' },
  remote_access: { canonical: 'Remote Access', labelKey: 'portscan.preset_remote' },
  container_middleware: {
    canonical: 'Container & Middleware',
    labelKey: 'portscan.preset_container',
  },
  file_sharing: { canonical: 'File Sharing & RPC', labelKey: 'portscan.preset_file_sharing' },
  web_directory: { canonical: 'Web & Directory', labelKey: 'portscan.preset_web_directory' },
};

export function formatPresetDisplayName(preset: RiskPortPreset, t: TranslateFn): string {
  const builtin = BUILTIN_CANONICAL_NAMES[preset.id];
  if (preset.builtin && builtin && preset.name.trim() === builtin.canonical) {
    return t(builtin.labelKey);
  }
  return preset.name;
}

export interface ParsedPortsPreview {
  ports: number[];
  errorKey: 'invalid_token' | 'too_many' | null;
  invalidToken?: string;
}

export function parsePortsExprPreview(expr: string): ParsedPortsPreview {
  const trimmed = expr.trim();
  if (!trimmed) {
    return { ports: [], errorKey: null };
  }
  const tokens = trimmed.split(/[,;\s]+/).filter(Boolean);
  const seen = new Set<number>();
  for (const tok of tokens) {
    const dashIdx = tok.indexOf('-');
    if (dashIdx >= 0) {
      const startStr = tok.slice(0, dashIdx).trim();
      const endStr = tok.slice(dashIdx + 1).trim();
      if (!/^\d+$/.test(startStr) || !/^\d+$/.test(endStr)) {
        return { ports: [], errorKey: 'invalid_token', invalidToken: tok };
      }
      const start = Number.parseInt(startStr, 10);
      const end = Number.parseInt(endStr, 10);
      if (start < 1 || end > 65535 || start > end) {
        return { ports: [], errorKey: 'invalid_token', invalidToken: tok };
      }
      if (seen.size + (end - start + 1) > MAX_PRESET_PORTS) {
        return { ports: [], errorKey: 'too_many' };
      }
      for (let p = start; p <= end; p++) {
        seen.add(p);
        if (seen.size > MAX_PRESET_PORTS) {
          return { ports: [], errorKey: 'too_many' };
        }
      }
      continue;
    }
    if (!/^\d+$/.test(tok)) {
      return { ports: [], errorKey: 'invalid_token', invalidToken: tok };
    }
    const p = Number.parseInt(tok, 10);
    if (p < 1 || p > 65535) {
      return { ports: [], errorKey: 'invalid_token', invalidToken: tok };
    }
    seen.add(p);
    if (seen.size > MAX_PRESET_PORTS) {
      return { ports: [], errorKey: 'too_many' };
    }
  }
  const ports = Array.from(seen).sort((a, b) => a - b);
  return { ports, errorKey: null };
}
