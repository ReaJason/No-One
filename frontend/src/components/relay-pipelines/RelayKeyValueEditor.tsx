import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Delete02Icon, PlusSignIcon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { useI18n } from '@/lib/i18n';

interface RowItem {
  id: number;
  key: string;
  value: string;
}

interface Props {
  label: string;
  record?: Record<string, string>;
  readOnly?: boolean;
  keyPlaceholder: string;
  valuePlaceholder: string;
  onChange: (next: Record<string, string> | undefined) => void;
}

function recordSignature(rec?: Record<string, string>): string {
  if (!rec) return '{}';
  const keys = Object.keys(rec).sort();
  const normalized: Record<string, string> = {};
  for (const key of keys) {
    normalized[key] = rec[key];
  }
  return JSON.stringify(normalized);
}

export const RelayKeyValueEditor: React.FC<Props> = ({
  label,
  record,
  readOnly = false,
  keyPlaceholder,
  valuePlaceholder,
  onChange,
}) => {
  const { t } = useI18n();
  const idRef = useRef(1);
  const [rows, setRows] = useState<RowItem[]>(() =>
    Object.entries(record || {}).map(([key, value]) => ({
      id: idRef.current++,
      key,
      value,
    }))
  );
  const lastEmittedSigRef = useRef(recordSignature(record));

  useEffect(() => {
    const incomingSig = recordSignature(record);
    if (incomingSig === lastEmittedSigRef.current) return;
    lastEmittedSigRef.current = incomingSig;
    setRows(
      Object.entries(record || {}).map(([key, value]) => ({
        id: idRef.current++,
        key,
        value,
      }))
    );
  }, [record]);

  function commit(nextRows: RowItem[]) {
    setRows(nextRows);
    const nextRec: Record<string, string> = {};
    for (const row of nextRows) {
      const k = row.key.trim();
      if (!k) continue;
      nextRec[k] = row.value;
    }
    const keys = Object.keys(nextRec);
    const emitted = keys.length > 0 ? nextRec : undefined;
    lastEmittedSigRef.current = recordSignature(emitted);
    onChange(emitted);
  }

  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2">
        <span className="text-2xs font-medium text-muted-foreground">{label}</span>
        {!readOnly && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            onClick={() => commit([...rows, { id: idRef.current++, key: '', value: '' }])}
          >
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
            {t('relay.add_entry')}
          </Button>
        )}
      </div>
      {rows.length === 0 ? (
        <p className="text-2xs text-muted-foreground">{t('relay.kv_empty')}</p>
      ) : (
        <div className="flex flex-col gap-2">
          {rows.map((row) => (
            <div key={row.id} className="flex items-center gap-2">
              <Input
                size="sm"
                disabled={readOnly}
                className="flex-1 font-mono text-xs"
                placeholder={keyPlaceholder}
                aria-label={keyPlaceholder}
                value={row.key}
                onChange={(e) =>
                  commit(rows.map((r) => (r.id === row.id ? { ...r, key: e.target.value } : r)))
                }
              />
              <Input
                size="sm"
                disabled={readOnly}
                className="flex-1 font-mono text-xs"
                placeholder={valuePlaceholder}
                aria-label={valuePlaceholder}
                value={row.value}
                onChange={(e) =>
                  commit(rows.map((r) => (r.id === row.id ? { ...r, value: e.target.value } : r)))
                }
              />
              {!readOnly && (
                <Button
                  type="button"
                  size="icon-sm"
                  variant="ghost"
                  aria-label={t('common.delete')}
                  onClick={() => commit(rows.filter((r) => r.id !== row.id))}
                >
                  <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                </Button>
              )}
            </div>
          ))}
        </div>
      )}
    </div>
  );
};
