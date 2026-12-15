import React from 'react';

export type EmptyIconName =
  | 'alert'
  | 'offline'
  | 'lock'
  | 'search'
  | 'folder'
  | 'terminal'
  | 'puzzle'
  | 'transfer'
  | 'log'
  | 'globe'
  | 'snapshot'
  | 'check';

interface Glyph {
  body: React.ReactNode;
  mark: React.ReactNode;
}

const CLOUD = 'M7.25 18.5h9.5a3.75 3.75 0 0 0 .55-7.46 5.5 5.5 0 0 0-10.6 1.21A3.13 3.13 0 0 0 7.25 18.5Z';
const FOLDER =
  'M3.5 7.5a2 2 0 0 1 2-2h3.59a1 1 0 0 1 .7.29L11.5 7.5h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2Z';
const PUZZLE =
  'M5 8.5A1.5 1.5 0 0 1 6.5 7H9a2 2 0 1 1 4 0h2.5A1.5 1.5 0 0 1 17 8.5V11a2 2 0 1 1 0 4v2.5a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 5 17.5Z';
const MERIDIAN =
  'M12 3c2.4 2.6 3.6 5.6 3.6 9s-1.2 6.4-3.6 9c-2.4-2.6-3.6-5.6-3.6-9S9.6 5.6 12 3Z';

const GLYPHS: Record<EmptyIconName, Glyph> = {
  alert: {
    body: <circle cx="12" cy="12" r="9" />,
    mark: (
      <>
        <circle cx="12" cy="12" r="9" />
        <path d="M12 7.75v5" />
        <path d="M12 16.25h.01" strokeWidth="2.25" />
      </>
    ),
  },
  offline: {
    body: <path d={CLOUD} />,
    mark: (
      <>
        <path d={CLOUD} />
        <path d="m4 4 16 16" />
      </>
    ),
  },
  lock: {
    body: <rect x="4.5" y="10" width="15" height="10.5" rx="2.5" />,
    mark: (
      <>
        <rect x="4.5" y="10" width="15" height="10.5" rx="2.5" />
        <path d="M8 10V7.5a4 4 0 0 1 8 0V10" />
        <path d="M12 14v2.5" />
      </>
    ),
  },
  search: {
    body: <circle cx="10.5" cy="10.5" r="6.5" />,
    mark: (
      <>
        <circle cx="10.5" cy="10.5" r="6.5" />
        <path d="m15.5 15.5 4.5 4.5" />
      </>
    ),
  },
  folder: {
    body: <path d={FOLDER} />,
    mark: (
      <>
        <path d={FOLDER} />
        <path d="M3.5 10.5h17" />
      </>
    ),
  },
  terminal: {
    body: <rect x="3" y="4.5" width="18" height="15" rx="2.5" />,
    mark: (
      <>
        <rect x="3" y="4.5" width="18" height="15" rx="2.5" />
        <path d="m7.5 10 2.5 2-2.5 2" />
        <path d="M12.5 15h4" />
      </>
    ),
  },
  puzzle: {
    body: <path d={PUZZLE} />,
    mark: <path d={PUZZLE} />,
  },
  transfer: {
    body: <rect x="3.5" y="3.5" width="17" height="17" rx="3" />,
    mark: (
      <>
        <rect x="3.5" y="3.5" width="17" height="17" rx="3" />
        <path d="M9 16.5v-9M6.75 9.75 9 7.5l2.25 2.25" />
        <path d="M15 7.5v9M12.75 14.25 15 16.5l2.25-2.25" />
      </>
    ),
  },
  log: {
    body: <rect x="5" y="3.5" width="14" height="17" rx="2.5" />,
    mark: (
      <>
        <rect x="5" y="3.5" width="14" height="17" rx="2.5" />
        <path d="M8.5 8.5h7M8.5 12h7M8.5 15.5h4" />
      </>
    ),
  },
  globe: {
    body: <circle cx="12" cy="12" r="9" />,
    mark: (
      <>
        <circle cx="12" cy="12" r="9" />
        <path d="M3 12h18" />
        <path d={MERIDIAN} />
      </>
    ),
  },
  snapshot: {
    body: <rect x="3" y="4.5" width="18" height="15" rx="2.5" />,
    mark: (
      <>
        <rect x="3" y="4.5" width="18" height="15" rx="2.5" />
        <path d="M6.5 12H9l1.5-3 3 6 1.5-3h2.5" />
      </>
    ),
  },
  check: {
    body: <circle cx="12" cy="12" r="9" />,
    mark: (
      <>
        <circle cx="12" cy="12" r="9" />
        <path d="m8 12.25 2.75 2.75L16 9.5" />
      </>
    ),
  },
};

export type EmptyTone = 'accent' | 'neutral';

interface EmptyIconProps {
  name: EmptyIconName;
  size: number;
  tone: EmptyTone;
  className?: string;
}

// Body fill at 38% over the surface and full-strength mark, both driven by currentColor.
export const EmptyIcon: React.FC<EmptyIconProps> = ({ name, size, tone, className }) => {
  const glyph = GLYPHS[name];
  const strokeWidth = size >= 40 ? 1.25 : 1.5;
  return (
    <svg
      aria-hidden="true"
      focusable="false"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      className={className}
      style={{ color: tone === 'accent' ? 'var(--empty-mark)' : 'var(--empty-faint)' }}
    >
      <g fill="currentColor" fillOpacity={0.38} stroke="none">
        {glyph.body}
      </g>
      <g
        fill="none"
        stroke="currentColor"
        strokeWidth={strokeWidth}
        strokeLinecap="round"
        strokeLinejoin="round"
      >
        {glyph.mark}
      </g>
    </svg>
  );
};
