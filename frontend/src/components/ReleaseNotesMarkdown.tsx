import React from 'react';
import { cn } from 'cn';

import { ScrollArea } from '@/components/ui/scroll-area';
import { useI18n } from '@/lib/i18n';
import {
  parseInlineMarkdown,
  parseReleaseNotesMarkdown,
  selectReleaseNotesLocale,
  splitTrailingVersion,
  type ReleaseNoteInlineToken,
} from '@/lib/releaseNotesMarkdown';

function renderInlineTokens(
  tokens: ReleaseNoteInlineToken[],
  keyPrefix: string
): React.ReactNode[] {
  return tokens.map((token, idx) => {
    const key = `${keyPrefix}-${idx}`;
    switch (token.type) {
      case 'text':
        return <React.Fragment key={key}>{token.text}</React.Fragment>;
      case 'code':
        return (
          <code
            key={key}
            className="rounded-sm bg-muted px-1 font-mono text-caption text-foreground"
          >
            {token.text}
          </code>
        );
      case 'strong':
        return (
          <strong key={key} className="font-semibold text-foreground">
            {renderInlineTokens(token.children, key)}
          </strong>
        );
      case 'em':
        return (
          <em key={key} className="italic">
            {renderInlineTokens(token.children, key)}
          </em>
        );
      case 'strike':
        return (
          <del key={key} className="line-through opacity-75">
            {renderInlineTokens(token.children, key)}
          </del>
        );
      case 'link':
        return (
          <a
            key={key}
            href={token.href}
            target="_blank"
            rel="noreferrer"
            className="font-medium text-primary underline-offset-2 hover:underline"
          >
            {token.label}
          </a>
        );
      case 'version':
        return (
          <span
            key={key}
            className="ml-2 font-mono text-caption tabular-nums text-muted-foreground/80"
          >
            {token.text}
          </span>
        );
    }
  });
}

function renderListItemText(raw: string, keyPrefix: string): React.ReactNode {
  const { body, version } = splitTrailingVersion(raw);
  const tokens = parseInlineMarkdown(body);
  return (
    <>
      {renderInlineTokens(tokens, keyPrefix)}
      {version && (
        <span className="ml-2 font-mono text-caption tabular-nums text-muted-foreground/75">
          {version}
        </span>
      )}
    </>
  );
}

interface Props {
  content: string;
  className?: string;
  testId?: string;
}

export function ReleaseNotesMarkdown({ content, className, testId }: Props) {
  const { locale } = useI18n();
  const blocks = parseReleaseNotesMarkdown(selectReleaseNotesLocale(content, locale));
  if (blocks.length === 0) {
    return null;
  }

  return (
    <div
      data-testid={testId}
      className={cn('flex flex-col gap-3 text-xs leading-relaxed text-foreground/90', className)}
    >
      {blocks.map((block, idx) => {
        const key = `rn-block-${idx}`;
        switch (block.type) {
          case 'heading': {
            const headingClasses =
              block.level === 1
                ? 'text-sm font-semibold text-foreground'
                : block.level === 2
                  ? 'text-xs font-semibold text-foreground'
                  : 'text-xs font-semibold text-foreground';
            return (
              <div key={key} className={cn('flex items-baseline gap-2', idx > 0 && 'pt-1')}>
                <span className={headingClasses}>
                  {renderInlineTokens(parseInlineMarkdown(block.text), key)}
                </span>
                {block.itemCount !== undefined && (
                  <span className="font-mono text-caption tabular-nums text-muted-foreground">
                    {block.itemCount}
                  </span>
                )}
              </div>
            );
          }

          case 'paragraph':
            return (
              <p key={key} className="text-xs leading-relaxed text-muted-foreground">
                {block.lines.map((line, lineIdx) => (
                  <React.Fragment key={`${key}-line-${lineIdx}`}>
                    {lineIdx > 0 && <br />}
                    {renderInlineTokens(parseInlineMarkdown(line), `${key}-line-${lineIdx}`)}
                  </React.Fragment>
                ))}
              </p>
            );

          case 'list':
            if (block.ordered) {
              return (
                <ol
                  key={key}
                  className="flex list-decimal flex-col gap-2 pl-4 text-xs leading-relaxed text-foreground/90 marker:text-muted-foreground"
                >
                  {block.items.map((item, itemIdx) => (
                    <li key={`${key}-item-${itemIdx}`} className="pl-1">
                      {renderListItemText(item, `${key}-item-${itemIdx}`)}
                    </li>
                  ))}
                </ol>
              );
            }
            return (
              <ul
                key={key}
                className="flex list-disc flex-col gap-2 pl-4 text-xs leading-relaxed text-foreground/90 marker:text-muted-foreground/80"
              >
                {block.items.map((item, itemIdx) => (
                  <li key={`${key}-item-${itemIdx}`} className="pl-1">
                    {renderListItemText(item, `${key}-item-${itemIdx}`)}
                  </li>
                ))}
              </ul>
            );

          case 'quote':
            return (
              <blockquote
                key={key}
                className="border-l-2 border-border pl-3 text-xs leading-relaxed text-muted-foreground"
              >
                {block.lines.map((line, lineIdx) => (
                  <React.Fragment key={`${key}-q-${lineIdx}`}>
                    {lineIdx > 0 && <br />}
                    {renderInlineTokens(parseInlineMarkdown(line), `${key}-q-${lineIdx}`)}
                  </React.Fragment>
                ))}
              </blockquote>
            );

          case 'code':
            return (
              <ScrollArea
                key={key}
                orientation="horizontal"
                variant="compact"
                className="rounded-md border border-border/70 bg-muted/50"
                viewportClassName="px-3 py-2"
              >
                <pre className="font-mono text-caption leading-relaxed text-foreground">
                  <code>{block.code}</code>
                </pre>
              </ScrollArea>
            );

          case 'hr':
            return <hr key={key} className="border-border/70" />;
        }
      })}
    </div>
  );
}
