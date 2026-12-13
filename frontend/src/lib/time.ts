export function formatRelativeTime(ts?: string | null, locale: 'en' | 'zh' = 'en'): string {
  const isZh = locale === 'zh';
  if (!ts) return isZh ? '从未' : 'Never';
  const ms = Date.parse(ts);
  if (Number.isNaN(ms)) return ts;
  const diffSec = Math.round((Date.now() - ms) / 1000);
  if (diffSec < 10) return isZh ? '刚刚' : 'just now';
  if (diffSec < 60) return isZh ? `${diffSec}秒前` : `${diffSec}s ago`;
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) return isZh ? `${diffMin}分钟前` : `${diffMin}m ago`;
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) return isZh ? `${diffHr}小时前` : `${diffHr}h ago`;
  const diffDay = Math.floor(diffHr / 24);
  if (diffDay < 30) return isZh ? `${diffDay}天前` : `${diffDay}d ago`;
  return new Date(ms).toLocaleDateString(isZh ? 'zh-CN' : 'en-US', {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
  });
}

export function formatLocalDateTime(ts?: string | null): string {
  if (!ts) return '-';
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  return d.toLocaleString('en-US', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

export function formatUnixMtime(mtime?: number | null): string {
  if (!mtime || mtime <= 0) return '-';
  // Handle both Unix seconds and milliseconds gracefully
  const ms = mtime > 1e12 ? mtime : mtime * 1000;
  const d = new Date(ms);
  if (Number.isNaN(d.getTime())) return '-';
  return d.toLocaleString('en-US', {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  });
}

/**
 * Converts a UTC ISO-8601 timestamp into the local YYYY-MM-DDTHH:mm string
 * expected by `<input type="datetime-local">` without timezone drift.
 */
export function utcIsoToLocalDatetimeInput(iso?: string | null): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}
