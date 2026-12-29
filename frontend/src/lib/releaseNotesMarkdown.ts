export type ReleaseNoteInlineToken =
  | { type: 'text'; text: string }
  | { type: 'code'; text: string }
  | { type: 'strong'; children: ReleaseNoteInlineToken[] }
  | { type: 'em'; children: ReleaseNoteInlineToken[] }
  | { type: 'strike'; children: ReleaseNoteInlineToken[] }
  | { type: 'link'; label: string; href: string }
  | { type: 'version'; text: string };

export type ReleaseNoteBlock =
  | { type: 'heading'; level: 1 | 2 | 3 | 4; text: string; itemCount?: number }
  | { type: 'paragraph'; lines: string[] }
  | { type: 'list'; ordered: boolean; items: string[] }
  | { type: 'code'; lang: string; code: string }
  | { type: 'quote'; lines: string[] }
  | { type: 'hr' };

const RELEASE_VERSION_RE = /^v?\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?$/;
const TRAILING_VERSION_RE = /^(.*\S)\s+(v\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)$/;
const HEADING_RE = /^(#{1,4})\s+(.+?)\s*#*$/;
const UNORDERED_ITEM_RE = /^\s*[-*+]\s+(.*)$/;
const ORDERED_ITEM_RE = /^\s*\d+[.)]\s+(.*)$/;
const HR_RE = /^\s*(?:---+|\*\*\*+|___+)\s*$/;
const FENCE_RE = /^\s*```([A-Za-z0-9_+-]*)\s*$/;
const QUOTE_RE = /^\s*>\s?(.*)$/;
const HTML_COMMENT_RE = /^\s*<!--.*-->\s*$/;
const ZH_LANG_MARKER = '<!-- lang:zh -->';

export function selectReleaseNotesLocale(raw: string, locale: string): string {
  const markerIndex = raw.indexOf(ZH_LANG_MARKER);
  if (markerIndex < 0) {
    return raw;
  }
  const enPart = raw.slice(0, markerIndex).trim();
  const zhPart = raw.slice(markerIndex + ZH_LANG_MARKER.length).trim();
  if (locale.trim().toLowerCase().startsWith('zh') && zhPart !== '') {
    return zhPart;
  }
  return enPart || zhPart;
}

export function formatDisplayVersion(raw?: string | null): string {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) {
    return 'dev';
  }
  if (RELEASE_VERSION_RE.test(trimmed)) {
    return trimmed.startsWith('v') ? trimmed : `v${trimmed}`;
  }
  return trimmed;
}

export function isSafeHttpUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw.trim());
    return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && parsed.hostname !== '';
  } catch {
    return false;
  }
}

export function parseReleaseNotesMarkdown(raw: string): ReleaseNoteBlock[] {
  const normalized = raw.replace(/\r\n?/g, '\n');
  const lines = normalized.split('\n');
  const blocks: ReleaseNoteBlock[] = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];
    if (line.trim() === '' || HTML_COMMENT_RE.test(line)) {
      i += 1;
      continue;
    }

    const fenceMatch = line.match(FENCE_RE);
    if (fenceMatch) {
      const lang = fenceMatch[1] ?? '';
      const codeLines: string[] = [];
      i += 1;
      while (i < lines.length && !FENCE_RE.test(lines[i])) {
        codeLines.push(lines[i]);
        i += 1;
      }
      if (i < lines.length) {
        i += 1;
      }
      blocks.push({ type: 'code', lang, code: codeLines.join('\n') });
      continue;
    }

    if (HR_RE.test(line)) {
      blocks.push({ type: 'hr' });
      i += 1;
      continue;
    }

    const headingMatch = line.match(HEADING_RE);
    if (headingMatch) {
      const level = Math.min(4, Math.max(1, headingMatch[1].length)) as 1 | 2 | 3 | 4;
      blocks.push({ type: 'heading', level, text: headingMatch[2].trim() });
      i += 1;
      continue;
    }

    if (QUOTE_RE.test(line)) {
      const quoteLines: string[] = [];
      while (i < lines.length) {
        const qm = lines[i].match(QUOTE_RE);
        if (!qm) break;
        quoteLines.push(qm[1]);
        i += 1;
      }
      blocks.push({ type: 'quote', lines: quoteLines });
      continue;
    }

    const unorderedMatch = line.match(UNORDERED_ITEM_RE);
    const orderedMatch = line.match(ORDERED_ITEM_RE);
    if (unorderedMatch || orderedMatch) {
      const ordered = Boolean(orderedMatch);
      const itemPattern = ordered ? ORDERED_ITEM_RE : UNORDERED_ITEM_RE;
      const items: string[] = [];
      while (i < lines.length) {
        const current = lines[i];
        const m = current.match(itemPattern);
        if (m) {
          items.push(m[1].trim());
          i += 1;
          continue;
        }
        if (current.trim() !== '' && /^\s{2,}\S/.test(current) && items.length > 0) {
          items[items.length - 1] = `${items[items.length - 1]} ${current.trim()}`;
          i += 1;
          continue;
        }
        break;
      }
      blocks.push({ type: 'list', ordered, items });
      continue;
    }

    const paragraphLines: string[] = [];
    while (i < lines.length) {
      const current = lines[i];
      if (
        current.trim() === '' ||
        HTML_COMMENT_RE.test(current) ||
        FENCE_RE.test(current) ||
        HR_RE.test(current) ||
        HEADING_RE.test(current) ||
        QUOTE_RE.test(current) ||
        UNORDERED_ITEM_RE.test(current) ||
        ORDERED_ITEM_RE.test(current)
      ) {
        break;
      }
      paragraphLines.push(current.trim());
      i += 1;
    }
    if (paragraphLines.length > 0) {
      blocks.push({ type: 'paragraph', lines: paragraphLines });
    }
  }

  // Annotate section headings directly followed by a list with their item count.
  for (let idx = 0; idx < blocks.length - 1; idx += 1) {
    const cur = blocks[idx];
    const next = blocks[idx + 1];
    if (cur.type === 'heading' && next.type === 'list' && next.items.length > 0) {
      cur.itemCount = next.items.length;
    }
  }

  return blocks;
}

export function splitTrailingVersion(text: string): { body: string; version?: string } {
  const match = text.match(TRAILING_VERSION_RE);
  if (!match) {
    return { body: text };
  }
  return { body: match[1], version: match[2] };
}

const INLINE_TOKEN_RE =
  /`([^`\n]+)`|\[([^\]\n]+)\]\(([^)\s]+)\)|\*\*([^*\n]+)\*\*|__([^_\n]+)__|~~([^~\n]+)~~|\*([^*\n]+)\*|(https?:\/\/[^\s)<>]+)/g;

export function parseInlineMarkdown(text: string): ReleaseNoteInlineToken[] {
  const tokens: ReleaseNoteInlineToken[] = [];
  const pushText = (value: string) => {
    if (!value) return;
    const prev = tokens[tokens.length - 1];
    if (prev && prev.type === 'text') {
      prev.text += value;
      return;
    }
    tokens.push({ type: 'text', text: value });
  };
  let lastIndex = 0;

  for (const match of text.matchAll(INLINE_TOKEN_RE)) {
    const start = match.index ?? 0;
    if (start > lastIndex) {
      pushText(text.slice(lastIndex, start));
    }

    if (match[1] !== undefined) {
      tokens.push({ type: 'code', text: match[1] });
    } else if (match[2] !== undefined && match[3] !== undefined) {
      if (isSafeHttpUrl(match[3])) {
        tokens.push({ type: 'link', label: match[2], href: match[3] });
      } else {
        pushText(match[0]);
      }
    } else if (match[4] !== undefined || match[5] !== undefined) {
      const inner = match[4] ?? match[5];
      tokens.push({ type: 'strong', children: parseInlineMarkdown(inner) });
    } else if (match[6] !== undefined) {
      tokens.push({ type: 'strike', children: parseInlineMarkdown(match[6]) });
    } else if (match[7] !== undefined) {
      tokens.push({ type: 'em', children: parseInlineMarkdown(match[7]) });
    } else if (match[8] !== undefined) {
      let url = match[8];
      let trailing = '';
      while (/[.,;:!?]$/.test(url)) {
        trailing = url.slice(-1) + trailing;
        url = url.slice(0, -1);
      }
      if (isSafeHttpUrl(url)) {
        tokens.push({ type: 'link', label: url, href: url });
        if (trailing) {
          pushText(trailing);
        }
      } else {
        pushText(match[0]);
      }
    }

    lastIndex = start + match[0].length;
  }

  if (lastIndex < text.length) {
    pushText(text.slice(lastIndex));
  }

  return tokens;
}
