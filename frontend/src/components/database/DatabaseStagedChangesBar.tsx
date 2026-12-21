import React, { useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { CheckmarkCircle02Icon, CodeIcon, Copy01Icon, UndoIcon } from '@hugeicons/core-free-icons';

import { buildMutationPreviewSql } from '@/components/database/dbUtils';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useTabActiveRef } from '@/hooks/useTabActive';
import { useI18n } from '@/lib/i18n';
import { isEditableKeyboardTarget } from '@/lib/keyboard';
import type { DatabaseStagedMutation } from '@/types';

const OPEN_MODAL_SELECTOR =
  '[role="dialog"][data-state="open"], [role="dialog"][data-open], [role="alertdialog"][data-state="open"], [role="alertdialog"][data-open]';

interface Props {
  engine?: string;
  database?: string;
  schema?: string;
  table: string;
  columnTypes?: Record<string, string>;
  mutations: DatabaseStagedMutation[];
  submitting: boolean;
  disabled?: boolean;
  onDiscardAll: () => void;
  onCommitAll: () => Promise<void> | void;
}

export const DatabaseStagedChangesBar: React.FC<Props> = ({
  engine,
  database,
  schema,
  table,
  columnTypes,
  mutations,
  submitting,
  disabled = false,
  onDiscardAll,
  onCommitAll,
}) => {
  const { t } = useI18n();
  const isTabActiveRef = useTabActiveRef('database');
  const [previewOpen, setPreviewOpen] = useState(false);
  const [discardConfirmOpen, setDiscardConfirmOpen] = useState(false);

  const counts = useMemo(() => {
    let inserts = 0;
    let updates = 0;
    let deletes = 0;
    for (const m of mutations) {
      if (m.op === 'insert') inserts++;
      else if (m.op === 'update') updates++;
      else if (m.op === 'delete') deletes++;
    }
    return { inserts, updates, deletes };
  }, [mutations]);

  const previewSql = useMemo(
    () => buildMutationPreviewSql(engine, database, schema, table, mutations, columnTypes),
    [columnTypes, database, engine, mutations, schema, table]
  );

  // Cmd+S / Ctrl+S commits staged changes only when Database tab is active, no modal is open, and focus is not inside an editable input
  useEffect(() => {
    if (mutations.length === 0 || disabled) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (
        !isTabActiveRef.current ||
        e.isComposing ||
        e.defaultPrevented ||
        previewOpen ||
        discardConfirmOpen
      ) {
        return;
      }
      if (isEditableKeyboardTarget(e.target)) return;
      if (document.querySelector(OPEN_MODAL_SELECTOR)) return;
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 's') {
        e.preventDefault();
        if (!submitting) {
          void onCommitAll();
        }
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [
    disabled,
    discardConfirmOpen,
    isTabActiveRef,
    mutations.length,
    onCommitAll,
    previewOpen,
    submitting,
  ]);

  if (mutations.length === 0) return null;

  return (
    <>
      <div
        data-testid="db-staged-changes-bar"
        className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-status-warn/40 bg-status-warn/10 px-3 py-2 text-xs"
      >
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium text-foreground">
            {t('db.staged_summary', { count: mutations.length })}
          </span>
          {counts.inserts > 0 && (
            <Badge
              variant="outline"
              className="h-5 border-status-ok/50 px-2 font-mono text-[10px] text-status-ok"
            >
              <span>
                +{counts.inserts} {t('db.staged_insert')}
              </span>
            </Badge>
          )}
          {counts.updates > 0 && (
            <Badge
              variant="outline"
              className="h-5 border-status-warn/50 px-2 font-mono text-[10px] text-status-warn"
            >
              <span>
                ~{counts.updates} {t('db.staged_update')}
              </span>
            </Badge>
          )}
          {counts.deletes > 0 && (
            <Badge
              variant="outline"
              className="h-5 border-destructive/50 px-2 font-mono text-[10px] text-destructive"
            >
              <span>
                -{counts.deletes} {t('db.staged_delete')}
              </span>
            </Badge>
          )}
        </div>

        <div className="flex items-center gap-2">
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="db-staged-preview-sql-btn"
            disabled={submitting}
            onClick={() => setPreviewOpen(true)}
          >
            <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
            {t('db.staged_preview_sql')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="db-staged-discard-btn"
            disabled={submitting}
            onClick={() => setDiscardConfirmOpen(true)}
          >
            <HugeiconsIcon icon={UndoIcon} strokeWidth={2} data-icon="inline-start" />
            {t('db.staged_discard')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="default"
            data-testid="db-staged-commit-btn"
            disabled={submitting || disabled}
            onClick={() => {
              if (!submitting) void onCommitAll();
            }}
          >
            {submitting ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon
                icon={CheckmarkCircle02Icon}
                strokeWidth={2}
                data-icon="inline-start"
              />
            )}
            {t('db.staged_commit')}
          </Button>
        </div>
      </div>

      <Dialog open={previewOpen} onOpenChange={setPreviewOpen}>
        <DialogContent className="sm:max-w-2xl" data-testid="db-staged-sql-preview-dialog">
          <DialogHeader>
            <DialogTitle>{t('db.staged_preview_title', { table })}</DialogTitle>
          </DialogHeader>
          <ScrollArea
            as="pre"
            orientation="both"
            className="max-h-80 rounded-md border border-border bg-muted/30"
            viewportClassName="p-3 pr-4 pb-4 font-mono text-xs leading-relaxed text-foreground select-text"
            padContent={false}
          >
            {previewSql}
          </ScrollArea>
          <DialogFooter>
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => {
                void copyText(previewSql).then((ok) => {
                  pushToast(
                    ok ? t('common.copied') : t('common.copy_failed'),
                    ok ? 'success' : 'error'
                  );
                });
              }}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('common.copy')}
            </Button>
            <Button type="button" size="sm" variant="default" onClick={() => setPreviewOpen(false)}>
              {t('common.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog open={discardConfirmOpen} onOpenChange={setDiscardConfirmOpen}>
        <AlertDialogContent data-testid="db-staged-discard-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('db.staged_discard_confirm_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('db.staged_discard_confirm_desc', { count: mutations.length })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="db-staged-discard-confirm-btn"
              onClick={() => {
                setDiscardConfirmOpen(false);
                onDiscardAll();
              }}
            >
              {t('db.staged_discard')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
};
