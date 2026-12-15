import React, { useId } from 'react';

interface WireframeProps {
  accent: boolean;
  locked: boolean;
}

function useShadowId(): string {
  return `noone-ew-${useId().replace(/[^a-zA-Z0-9_-]/g, '')}`;
}

const Frame: React.FC<{ shadowId: string; children: React.ReactNode }> = ({
  shadowId,
  children,
}) => (
  <svg
    aria-hidden="true"
    focusable="false"
    width={160}
    height={120}
    viewBox="0 0 120 90"
    className="max-w-full"
  >
    <defs>
      <filter id={shadowId} x="-20%" y="-20%" width="140%" height="160%">
        <feGaussianBlur in="SourceAlpha" stdDeviation="1.5" />
        <feOffset dy="2" result="offset" />
        <feFlood className="noone-ew-shadow" />
        <feComposite in2="offset" operator="in" />
        <feMerge>
          <feMergeNode />
          <feMergeNode in="SourceGraphic" />
        </feMerge>
      </filter>
    </defs>
    {children}
  </svg>
);

const Card: React.FC<{ shadowId: string; x: number; y: number; w: number; h: number }> = ({
  shadowId,
  x,
  y,
  w,
  h,
}) => (
  <rect
    className="noone-ew-card"
    x={x + 0.5}
    y={y + 0.5}
    width={w - 1}
    height={h - 1}
    rx={10.5}
    filter={`url(#${shadowId})`}
  />
);

const Bar: React.FC<{ x: number; y: number; w: number; tone: 'slot' | 'bar' | 'title' }> = ({
  x,
  y,
  w,
  tone,
}) => {
  const h = tone === 'title' ? 5 : 4;
  return <rect className={`noone-ew-${tone}`} x={x} y={y} width={w} height={h} rx={h / 2} />;
};

const AddButton: React.FC<{ cx: number; cy: number }> = ({ cx, cy }) => (
  <g>
    <circle className="noone-ew-accent" cx={cx} cy={cy} r={9} />
    <path className="noone-ew-accent-mark" d={`M${cx - 3.5} ${cy}h7M${cx} ${cy - 3.5}v7`} />
  </g>
);

const LockBadge: React.FC<{ shadowId: string; cx: number; cy: number }> = ({
  shadowId,
  cx,
  cy,
}) => (
  <g>
    <circle className="noone-ew-card" cx={cx} cy={cy} r={11.5} filter={`url(#${shadowId})`} />
    <rect className="noone-ew-lock-body" x={cx - 5} y={cy - 1.5} width={10} height={8} rx={2} />
    <path className="noone-ew-line" d={`M${cx - 3} ${cy - 1.5}v-2a3 3 0 0 1 6 0v2`} />
  </g>
);

export const SitesWireframe: React.FC<WireframeProps> = ({ accent, locked }) => {
  const id = useShadowId();
  return (
    <Frame shadowId={id}>
      <Card shadowId={id} x={14} y={14} w={86} h={56} />
      <Bar x={24} y={23} w={30} tone="title" />
      {[35, 46, 57].map((y) => (
        <g key={y}>
          <circle className="noone-ew-slot" cx={27} cy={y + 2} r={3} />
          <Bar x={35} y={y} w={30} tone="bar" />
          <Bar x={72} y={y} w={18} tone="slot" />
        </g>
      ))}
      {accent && <AddButton cx={96} cy={66} />}
      {locked && <LockBadge shadowId={id} cx={57} cy={44} />}
    </Frame>
  );
};

export const DiagnosticsWireframe: React.FC<WireframeProps> = ({ accent, locked }) => {
  const id = useShadowId();
  return (
    <Frame shadowId={id}>
      <Card shadowId={id} x={14} y={16} w={40} h={58} />
      <circle className="noone-ew-ring" cx={34} cy={37} r={10} />
      <circle
        className="noone-ew-ring-value"
        cx={34}
        cy={37}
        r={10}
        strokeDasharray="38 63"
        transform="rotate(-90 34 37)"
      />
      <Bar x={24} y={55} w={20} tone="bar" />
      <Bar x={27} y={63} w={14} tone="slot" />
      <Card shadowId={id} x={60} y={16} w={46} h={26} />
      <Bar x={68} y={23} w={20} tone="title" />
      <Bar x={68} y={32} w={30} tone="bar" />
      <Card shadowId={id} x={60} y={48} w={46} h={26} />
      <Bar x={68} y={55} w={16} tone="title" />
      <Bar x={68} y={64} w={26} tone="bar" />
      {accent && <AddButton cx={96} cy={66} />}
      {locked && <LockBadge shadowId={id} cx={60} cy={45} />}
    </Frame>
  );
};

export const FilesWireframe: React.FC<WireframeProps> = ({ accent, locked }) => {
  const id = useShadowId();
  return (
    <Frame shadowId={id}>
      <Card shadowId={id} x={14} y={14} w={92} h={60} />
      <Bar x={24} y={23} w={28} tone="title" />
      {[35, 47, 59].map((y) => (
        <g key={y}>
          <path className="noone-ew-line" d={`M24 ${y - 1}h3.2l1.3 1.3H33v5.7h-9Z`} />
          <Bar x={39} y={y} w={32} tone="bar" />
          <Bar x={80} y={y} w={16} tone="slot" />
        </g>
      ))}
      {accent && <AddButton cx={96} cy={66} />}
      {locked && <LockBadge shadowId={id} cx={60} cy={46} />}
    </Frame>
  );
};

export const TerminalWireframe: React.FC<WireframeProps> = ({ accent, locked }) => {
  const id = useShadowId();
  return (
    <Frame shadowId={id}>
      <Card shadowId={id} x={14} y={14} w={92} h={60} />
      {[24, 31, 38].map((x) => (
        <circle key={x} className="noone-ew-slot" cx={x} cy={23} r={2.5} />
      ))}
      <path className="noone-ew-line" d="m24 33 3 2.5-3 2.5" />
      <Bar x={32} y={33.5} w={36} tone="title" />
      <Bar x={24} y={45} w={58} tone="bar" />
      <Bar x={24} y={53} w={44} tone="slot" />
      <path className="noone-ew-line" d="m24 61 3 2.5-3 2.5" />
      <Bar x={32} y={61.5} w={18} tone="bar" />
      {accent && <AddButton cx={96} cy={66} />}
      {locked && <LockBadge shadowId={id} cx={60} cy={46} />}
    </Frame>
  );
};

export const PluginsWireframe: React.FC<WireframeProps> = ({ accent, locked }) => {
  const id = useShadowId();
  return (
    <Frame shadowId={id}>
      {[14, 64].map((x) => (
        <g key={x}>
          <Card shadowId={id} x={x} y={20} w={42} h={48} />
          <path
            className="noone-ew-line"
            d={`M${x + 10} ${33}a1.5 1.5 0 0 1 1.5-1.5h2a2 2 0 1 1 4 0h2a1.5 1.5 0 0 1 1.5 1.5v8a1.5 1.5 0 0 1-1.5 1.5h-8a1.5 1.5 0 0 1-1.5-1.5Z`}
          />
          <Bar x={x + 10} y={49} w={22} tone="title" />
          <Bar x={x + 10} y={57} w={16} tone="bar" />
        </g>
      ))}
      {accent && <AddButton cx={96} cy={66} />}
      {locked && <LockBadge shadowId={id} cx={60} cy={44} />}
    </Frame>
  );
};
