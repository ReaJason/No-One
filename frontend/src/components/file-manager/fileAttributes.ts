export interface ModeBit {
  key: 'owner' | 'group' | 'other';
  action: 'read' | 'write' | 'execute';
  mask: number;
}

export const MODE_BITS: ModeBit[] = [
  { key: 'owner', action: 'read', mask: 0o400 },
  { key: 'owner', action: 'write', mask: 0o200 },
  { key: 'owner', action: 'execute', mask: 0o100 },
  { key: 'group', action: 'read', mask: 0o040 },
  { key: 'group', action: 'write', mask: 0o020 },
  { key: 'group', action: 'execute', mask: 0o010 },
  { key: 'other', action: 'read', mask: 0o004 },
  { key: 'other', action: 'write', mask: 0o002 },
  { key: 'other', action: 'execute', mask: 0o001 },
];

export function hasKnownPermissionMode(mode?: number | null): mode is number {
  return typeof mode === 'number' && Number.isFinite(mode) && mode >= 0 && mode <= 0o7777;
}

export function formatPermissionOctal(mode: number): string {
  const normalized = Number.isFinite(mode) ? Math.max(0, Math.min(0o7777, Math.trunc(mode))) : 0;
  return normalized.toString(8).padStart(4, '0');
}

export function parsePermissionOctal(raw: string): number | null {
  const trimmed = raw.trim();
  if (!/^[0-7]{1,4}$/.test(trimmed)) return null;
  const parsed = Number.parseInt(trimmed, 8);
  if (!Number.isFinite(parsed) || parsed < 0 || parsed > 0o7777) return null;
  return parsed;
}

export function togglePermissionBit(mode: number, mask: number, enabled: boolean): number {
  return enabled ? mode | mask : mode & ~mask;
}

function pad2(value: number): string {
  return String(value).padStart(2, '0');
}

export function unixSecondsToLocalInput(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '';
  const date = new Date(seconds * 1000);
  if (Number.isNaN(date.getTime())) return '';
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())}T${pad2(date.getHours())}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`;
}

export function localInputToUnixSeconds(raw: string): number | null {
  const trimmed = raw.trim();
  if (!trimmed) return null;
  const ms = new Date(trimmed).getTime();
  if (!Number.isFinite(ms) || ms < 0) return null;
  return Math.floor(ms / 1000);
}
