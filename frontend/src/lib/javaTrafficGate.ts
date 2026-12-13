import type { JavaTrafficMatch } from '@/types';

export interface FakeUserAgentTemplate {
  withToken: string;
  plain: string;
}

// Keep in sync with fakeUserAgentTemplates in internal/scriptgen/fake_ua.go (enforced by guardrail test).
export const FAKE_USER_AGENT_TEMPLATES: readonly FakeUserAgentTemplate[] = [
  {
    withToken:
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36',
    plain:
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36',
  },
  {
    withToken:
      'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36',
    plain:
      'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/132.0.0.0 Safari/537.36',
  },
  {
    withToken:
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko; %s) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0',
    plain:
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0',
  },
  {
    withToken:
      'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko; %s) Version/18.2 Safari/605.1.15',
    plain:
      'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.2 Safari/605.1.15',
  },
  {
    withToken:
      'Mozilla/5.0 (X11; Linux x86_64; %s) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36',
    plain:
      'Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36',
  },
  {
    withToken:
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64; %s; rv:133.0) Gecko/20100101 Firefox/133.0',
    plain:
      'Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0',
  },
  {
    withToken:
      'Mozilla/5.0 (X11; Ubuntu; Linux x86_64; %s; rv:132.0) Gecko/20100101 Firefox/132.0',
    plain:
      'Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:132.0) Gecko/20100101 Firefox/132.0',
  },
];

const NON_GATE_AUTH_HEADERS = new Set(['authorization', 'cookie', 'proxy-authorization']);

export interface ExtractedUserAgentToken {
  matched: boolean;
  token: string;
}

export function extractFakeUserAgentToken(ua: string): ExtractedUserAgentToken {
  const trimmed = ua.trim();
  if (!trimmed) {
    return { matched: false, token: '' };
  }
  for (const tpl of FAKE_USER_AGENT_TEMPLATES) {
    if (trimmed === tpl.plain) {
      return { matched: true, token: '' };
    }
    const markerIdx = tpl.withToken.indexOf('%s');
    if (markerIdx < 0) continue;
    const prefix = tpl.withToken.slice(0, markerIdx);
    const suffix = tpl.withToken.slice(markerIdx + 2);
    if (
      trimmed.length >= prefix.length + suffix.length &&
      trimmed.startsWith(prefix) &&
      trimmed.endsWith(suffix)
    ) {
      return {
        matched: true,
        token: trimmed.slice(prefix.length, trimmed.length - suffix.length),
      };
    }
  }
  return { matched: false, token: trimmed };
}

export function deriveJavaTrafficMatchFromConnection(
  headers: Record<string, string>,
  queryParams: Record<string, string>
): JavaTrafficMatch | null {
  const headerEntries = Object.entries(headers)
    .map(([name, value]) => [name.trim(), value.trim()] as const)
    .filter(([name]) => name.length > 0);

  const userAgentEntry = headerEntries.find(([name]) => name.toLowerCase() === 'user-agent');
  if (userAgentEntry) {
    const [name, value] = userAgentEntry;
    const extracted = extractFakeUserAgentToken(value);
    return {
      mode: 'header',
      name,
      value: extracted.token,
    };
  }

  const nonAuthHeader = headerEntries.find(
    ([name]) => !NON_GATE_AUTH_HEADERS.has(name.toLowerCase())
  );
  if (nonAuthHeader) {
    const [name, value] = nonAuthHeader;
    return { mode: 'header', name, value };
  }

  const queryEntries = Object.entries(queryParams)
    .map(([name, value]) => [name.trim(), value.trim()] as const)
    .filter(([name]) => name.length > 0);
  if (queryEntries.length > 0) {
    const [name, value] = queryEntries[0];
    return { mode: 'req_param', name, value };
  }

  if (headerEntries.length > 0) {
    const [name, value] = headerEntries[0];
    return { mode: 'header', name, value };
  }

  return null;
}

export function doesHeaderValueSatisfyGatePatch(
  headerName: string,
  currentValue: string | undefined,
  suggestedValue: string
): boolean {
  if (currentValue === undefined) return false;
  if (currentValue === suggestedValue) return true;
  if (headerName.trim().toLowerCase() !== 'user-agent') return false;

  const suggested = extractFakeUserAgentToken(suggestedValue);
  if (!suggested.matched) return false;

  const current = extractFakeUserAgentToken(currentValue);
  if (current.matched) {
    return current.token === suggested.token;
  }
  return suggested.token !== '' && currentValue.includes(suggested.token);
}

export function isSameJavaTrafficMatch(
  a: JavaTrafficMatch | undefined,
  b: JavaTrafficMatch | undefined
): boolean {
  return (
    (a?.mode || '') === (b?.mode || '') &&
    (a?.name || '') === (b?.name || '') &&
    (a?.value || '') === (b?.value || '')
  );
}
