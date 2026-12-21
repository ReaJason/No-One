import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Copy01Icon, Download01Icon, Key01Icon, RefreshIcon } from '@hugeicons/core-free-icons';

import type { AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState } from '@/components/empty/EmptyState';
import { MarkupCodeView } from '@/components/http-repeater/MarkupCodeView';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { saveBlobWithPicker } from '@/lib/saveFile';
import type {
  DatabaseColumnMeta,
  DatabaseConstraintMeta,
  DatabaseIndexMeta,
  DatabaseTriggerMeta,
} from '@/types';

interface Props {
  mode: 'structure' | 'ddl';
  tableName: string;
  loading: boolean;
  columns: DatabaseColumnMeta[];
  indexes: DatabaseIndexMeta[];
  constraints: DatabaseConstraintMeta[];
  triggers: DatabaseTriggerMeta[];
  ddl: string;
  error?: AppError | null;
  onRetry?: () => void;
}

export const DatabaseStructureView: React.FC<Props> = ({
  mode,
  tableName,
  loading,
  columns,
  indexes,
  constraints,
  triggers,
  ddl,
  error = null,
  onRetry,
}) => {
  const { t } = useI18n();

  const renderErrorBanner = () =>
    error ? (
      <div className="flex flex-col gap-2" data-testid="db-structure-error">
        <ErrorFeedbackPanel error={error} compact showTechnicalDetails />
        {onRetry && (
          <div>
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="db-structure-retry-btn"
              onClick={onRetry}
            >
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              {t('common.retry')}
            </Button>
          </div>
        )}
      </div>
    ) : null;

  if (loading) {
    return (
      <div className="flex flex-1 flex-col gap-3 p-4" data-testid="db-structure-loading">
        <Skeleton className="h-6 w-40" />
        <Skeleton className="h-32 w-full rounded-md" />
        <Skeleton className="h-24 w-full rounded-md" />
      </div>
    );
  }

  if (mode === 'ddl') {
    const handleCopyDdl = () => {
      void copyText(ddl).then((ok) => {
        pushToast(ok ? t('common.copied') : t('common.copy_failed'), ok ? 'success' : 'error');
      });
    };

    const handleDownloadDdl = () => {
      const blob = new Blob([ddl], { type: 'text/sql;charset=utf-8' });
      const safeName = tableName.replace(/[^A-Za-z0-9_.-]/g, '_') || 'table';
      void saveBlobWithPicker(`${safeName}.sql`, blob, 'text/sql');
    };

    return (
      <div className="flex min-h-0 flex-1 flex-col gap-3 p-3" data-testid="db-ddl-view">
        <div className="flex shrink-0 items-center justify-between gap-2">
          <span className="font-mono text-xs font-medium text-foreground">{tableName}</span>
          <div className="flex items-center gap-2">
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={!ddl}
              data-testid="db-ddl-copy-btn"
              onClick={handleCopyDdl}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('common.copy')}
            </Button>
            <Button
              type="button"
              size="xs"
              variant="outline"
              disabled={!ddl}
              data-testid="db-ddl-download-btn"
              onClick={handleDownloadDdl}
            >
              <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('db.download_sql')}
            </Button>
          </div>
        </div>
        {renderErrorBanner()}
        {ddl ? (
          <MarkupCodeView source={ddl} mode="text" pretty={false} className="select-text" />
        ) : !error ? (
          <EmptyState
            size="card"
            icon={{ name: 'log', tone: 'neutral' }}
            title={t('db.ddl_unavailable')}
          />
        ) : null}
      </div>
    );
  }

  return (
    <ScrollArea
      className="min-h-0 flex-1"
      viewportClassName="flex flex-col gap-6 p-4 pr-6"
      data-testid="db-structure-view"
    >
      {renderErrorBanner()}
      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between">
          <h3 className="text-xs font-semibold text-foreground">{t('db.struct_columns')}</h3>
          <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
            {columns.length}
          </span>
        </div>
        {columns.length === 0 ? (
          <EmptyState size="row" title={t('db.struct_no_columns')} />
        ) : (
          <Table data-testid="db-structure-columns-table">
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>{t('db.col_name')}</TableHead>
                <TableHead>{t('db.col_type')}</TableHead>
                <TableHead>{t('db.col_nullable')}</TableHead>
                <TableHead>{t('db.col_default')}</TableHead>
                <TableHead>{t('db.col_flags')}</TableHead>
                <TableHead>{t('db.col_comment')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {columns.map((col) => (
                <TableRow key={col.name}>
                  <TableCell className="font-mono text-xs font-medium text-foreground select-text">
                    <span className="inline-flex items-center gap-1">
                      {col.primary_key && (
                        <HugeiconsIcon
                          icon={Key01Icon}
                          strokeWidth={2}
                          className="size-3 text-status-warn"
                        />
                      )}
                      {col.name}
                    </span>
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground select-text">
                    {col.native_type || col.kind || 'unknown'}
                  </TableCell>
                  <TableCell className="font-mono text-xs">
                    {col.nullable === false ? t('db.not_null') : t('db.nullable')}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground select-text">
                    {col.default_value ?? '—'}
                  </TableCell>
                  <TableCell>
                    <div className="flex flex-wrap items-center gap-1">
                      {col.primary_key && (
                        <Badge variant="outline" className="h-4 px-1 font-mono text-[10px]">
                          <span>PK</span>
                        </Badge>
                      )}
                      {col.foreign_key && (
                        <Badge variant="outline" className="h-4 px-1 font-mono text-[10px]">
                          <span>FK</span>
                        </Badge>
                      )}
                      {col.auto_increment && (
                        <Badge variant="secondary" className="h-4 px-1 font-mono text-[10px]">
                          <span>AUTO</span>
                        </Badge>
                      )}
                    </div>
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground select-text">
                    {col.comment || '—'}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </section>

      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between">
          <h3 className="text-xs font-semibold text-foreground">{t('db.struct_indexes')}</h3>
          <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
            {indexes.length}
          </span>
        </div>
        {indexes.length === 0 ? (
          <EmptyState size="row" title={t('db.struct_no_indexes')} />
        ) : (
          <Table data-testid="db-structure-indexes-table">
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>{t('db.col_name')}</TableHead>
                <TableHead>{t('db.struct_columns')}</TableHead>
                <TableHead>{t('db.col_flags')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {indexes.map((idx) => (
                <TableRow key={idx.name}>
                  <TableCell className="font-mono text-xs font-medium select-text">
                    {idx.name}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground select-text">
                    {(idx.columns || []).join(', ') || idx.definition || '—'}
                  </TableCell>
                  <TableCell>
                    <div className="flex items-center gap-1">
                      {idx.primary && (
                        <Badge variant="default" className="h-4 px-1 font-mono text-[10px]">
                          <span>PRIMARY</span>
                        </Badge>
                      )}
                      {idx.unique && (
                        <Badge variant="outline" className="h-4 px-1 font-mono text-[10px]">
                          <span>UNIQUE</span>
                        </Badge>
                      )}
                      {idx.type && (
                        <Badge variant="secondary" className="h-4 px-1 font-mono text-[10px]">
                          <span>{idx.type}</span>
                        </Badge>
                      )}
                    </div>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </section>

      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between">
          <h3 className="text-xs font-semibold text-foreground">{t('db.struct_constraints')}</h3>
          <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
            {constraints.length}
          </span>
        </div>
        {constraints.length === 0 ? (
          <EmptyState size="row" title={t('db.struct_no_constraints')} />
        ) : (
          <Table data-testid="db-structure-constraints-table">
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>{t('db.col_name')}</TableHead>
                <TableHead>{t('db.col_type')}</TableHead>
                <TableHead>{t('db.struct_definition')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {constraints.map((c) => (
                <TableRow key={c.name}>
                  <TableCell className="font-mono text-xs font-medium select-text">
                    {c.name}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">
                    {c.type}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground select-text">
                    {c.definition ||
                      (c.ref_table
                        ? `${(c.columns || []).join(', ')} -> ${c.ref_table}(${(c.ref_columns || []).join(', ')})`
                        : (c.columns || []).join(', ') || '—')}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </section>

      {triggers.length > 0 && (
        <section className="flex flex-col gap-2">
          <div className="flex items-center justify-between">
            <h3 className="text-xs font-semibold text-foreground">{t('db.struct_triggers')}</h3>
            <span className="font-mono text-[11px] tabular-nums text-muted-foreground">
              {triggers.length}
            </span>
          </div>
          <Table data-testid="db-structure-triggers-table">
            <TableHeader>
              <TableRow className="hover:bg-transparent">
                <TableHead>{t('db.col_name')}</TableHead>
                <TableHead>{t('db.struct_event')}</TableHead>
                <TableHead>{t('db.struct_definition')}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {triggers.map((tr) => (
                <TableRow key={tr.name}>
                  <TableCell className="font-mono text-xs font-medium select-text">
                    {tr.name}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">
                    {[tr.timing, tr.event].filter(Boolean).join(' ') || '—'}
                  </TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground select-text">
                    {tr.definition || '—'}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </section>
      )}
    </ScrollArea>
  );
};
