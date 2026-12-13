import React, { useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { EyeIcon, Search01Icon, ViewOffSlashIcon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { InputGroup, InputGroupAddon, InputGroupInput } from '@/components/ui/input-group';
import { Table, TableBody, TableCell, TableRow } from '@/components/ui/table';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';

const RE_SENSITIVE_KEY = /(?:SECRET|TOKEN|KEY|PASS|PWD|CRED|AUTH|PRIVATE|CANARY)/i;

interface KeyValueListProps {
  data: Record<string, string>;
  title?: string;
  emptyText?: string;
  testId?: string;
  enableSecretMask?: boolean;
}

export const KeyValueList: React.FC<KeyValueListProps> = ({
  data,
  title,
  emptyText,
  testId,
  enableSecretMask = false,
}) => {
  const { t } = useI18n();
  const resolvedEmptyText = emptyText ?? t('common.no_data');
  const [filter, setFilter] = useState('');
  const [maskSecrets, setMaskSecrets] = useState(false);
  const [revealedKeys, setRevealedKeys] = useState<Set<string>>(() => new Set());

  const allEntries = useMemo(() => Object.entries(data || {}), [data]);

  const sensitiveCount = useMemo(
    () => (enableSecretMask ? allEntries.filter(([k]) => RE_SENSITIVE_KEY.test(k)).length : 0),
    [allEntries, enableSecretMask]
  );

  const filteredEntries = useMemo(() => {
    const q = filter.trim().toLowerCase();
    if (!q) return allEntries;
    return allEntries.filter(
      ([k, v]) => k.toLowerCase().includes(q) || String(v).toLowerCase().includes(q)
    );
  }, [allEntries, filter]);

  function toggleRowReveal(key: string) {
    setRevealedKeys((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  return (
    <div className="flex flex-col gap-2.5 pt-2" data-testid={testId}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          {title && (
            <div className="flex items-baseline gap-2 text-xs font-semibold text-foreground">
              <span>{title}</span>
              <span className="font-mono text-[11px] font-normal tabular-nums text-muted-foreground">
                {filteredEntries.length}
              </span>
            </div>
          )}
          {enableSecretMask && sensitiveCount > 0 && (
            <Button
              type="button"
              size="xs"
              variant={maskSecrets ? 'secondary' : 'outline'}
              data-testid="toggle-env-mask-btn"
              onClick={() => {
                setMaskSecrets((v) => !v);
                setRevealedKeys(new Set());
              }}
            >
              <HugeiconsIcon
                icon={maskSecrets ? EyeIcon : ViewOffSlashIcon}
                strokeWidth={2}
                data-icon="inline-start"
              />
              {maskSecrets
                ? t('diag.show_secrets_count', { count: sensitiveCount })
                : t('diag.mask_secrets_count', { count: sensitiveCount })}
            </Button>
          )}
        </div>
        <InputGroup className="w-48 sm:w-60">
          <InputGroupAddon align="inline-start">
            <HugeiconsIcon icon={Search01Icon} strokeWidth={2} />
          </InputGroupAddon>
          <InputGroupInput
            placeholder={t('diag.filter_placeholder')}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
        </InputGroup>
      </div>

      <div className="max-h-80 overflow-auto">
        <Table>
          <TableBody>
            {filteredEntries.map(([k, v]) => {
              const isSensitive = enableSecretMask && RE_SENSITIVE_KEY.test(k);
              const isHidden = isSensitive && maskSecrets && !revealedKeys.has(k);
              return (
                <TableRow key={k}>
                  <TableCell className="w-64 pl-2 align-top font-mono text-xs font-medium break-all whitespace-normal text-foreground">
                    {k}
                  </TableCell>
                  <TableCell className="pr-2 font-mono text-xs break-all whitespace-normal text-muted-foreground">
                    {isHidden ? (
                      <TooltipLabel content={t('diag.reveal_value_title')}>
                        <button
                          type="button"
                          aria-label={t('diag.reveal_value_title')}
                          className="inline-flex items-center gap-1.5 rounded-sm bg-muted px-1.5 py-0.5 text-[11px] text-muted-foreground hover:text-foreground"
                          onClick={() => toggleRowReveal(k)}
                        >
                          <span>••••••••••••</span>
                          <HugeiconsIcon icon={EyeIcon} strokeWidth={2} className="size-3" />
                        </button>
                      </TooltipLabel>
                    ) : (
                      <span>{v}</span>
                    )}
                  </TableCell>
                </TableRow>
              );
            })}
            {filteredEntries.length === 0 && (
              <TableRow>
                <TableCell colSpan={2} className="py-6 text-center text-muted-foreground">
                  {allEntries.length === 0 ? resolvedEmptyText : t('common.no_matches')}
                </TableCell>
              </TableRow>
            )}
          </TableBody>
        </Table>
      </div>
    </div>
  );
};
