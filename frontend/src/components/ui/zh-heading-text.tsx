import * as React from 'react';

import { containsHan, segmentChineseHeading } from '@/lib/zhHeadingBreak';

function renderSegmentedString(text: string): {
  node: React.ReactNode;
  segmented: boolean;
} {
  if (!containsHan(text)) {
    return { node: text, segmented: false };
  }
  const chunks = segmentChineseHeading(text);
  if (chunks.length <= 1) {
    return { node: text, segmented: false };
  }
  return {
    segmented: true,
    node: chunks.map((chunk, idx) => (
      <React.Fragment key={idx}>
        {idx > 0 ? <wbr /> : null}
        {chunk}
      </React.Fragment>
    )),
  };
}

/**
 * Inserts BudouX `<wbr>` break points into Chinese heading text.
 * When mixed with sibling elements (e.g. an icon inside a flex heading), each segmented
 * string is wrapped in its own `<span data-zh-breaks="true">` so flex gaps never split words.
 */
export function applyZhHeadingBreaks(
  children: React.ReactNode,
  wrapInline = false
): {
  content: React.ReactNode;
  segmented: boolean;
} {
  if (typeof children === 'string') {
    const res = renderSegmentedString(children);
    if (res.segmented && wrapInline) {
      return {
        content: (
          <span data-zh-breaks="true" className="min-w-0">
            {res.node}
          </span>
        ),
        segmented: false,
      };
    }
    return { content: res.node, segmented: res.segmented };
  }

  if (Array.isArray(children)) {
    const hasElementSibling = children.some((c) => React.isValidElement(c));
    const shouldWrap = wrapInline || hasElementSibling;
    let anyUnwrappedSegmented = false;
    const mapped = children.map((child, idx) => {
      if (typeof child === 'string') {
        const res = renderSegmentedString(child);
        if (!res.segmented) return child;
        if (shouldWrap) {
          return (
            <span key={idx} data-zh-breaks="true" className="min-w-0">
              {res.node}
            </span>
          );
        }
        anyUnwrappedSegmented = true;
        return <React.Fragment key={idx}>{res.node}</React.Fragment>;
      }
      return child;
    });
    return { content: mapped, segmented: anyUnwrappedSegmented };
  }

  return { content: children, segmented: false };
}

export function ZhHeadingText({
  children,
  className,
}: {
  children: React.ReactNode;
  className?: string;
}) {
  const { content, segmented } = applyZhHeadingBreaks(children);
  if (!segmented && !className) {
    return <>{content}</>;
  }
  return (
    <span data-zh-breaks={segmented ? 'true' : undefined} className={className}>
      {content}
    </span>
  );
}
