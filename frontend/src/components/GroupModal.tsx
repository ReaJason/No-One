import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon, Folder01Icon, FolderAddIcon } from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { flattenGroupOptions, MAX_GROUP_DEPTH } from '@/lib/site/siteGroups';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import type { SiteGroup } from '@/types';

interface Props {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  groups: SiteGroup[];
  /** When set, edits this group; otherwise creates a new group. */
  editingGroup?: SiteGroup | null;
  /** Default parent_id when creating a subgroup. */
  defaultParentId?: string | null;
  onSaved: (group: SiteGroup, mode: 'create' | 'edit') => Promise<void> | void;
}

export const GroupModal: React.FC<Props> = ({
  open,
  onOpenChange,
  groups,
  editingGroup = null,
  defaultParentId = null,
  onSaved,
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');
  const isEdit = Boolean(editingGroup);
  const [name, setName] = useState('');
  const [parentId, setParentId] = useState('');
  const [saving, setSaving] = useState(false);
  const showSavingSpinner = useDelayedLoading(saving);
  const [error, setError] = useState('');
  const savingRef = useRef(false);
  const sessionSeqRef = useRef(0);
  const nameInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    sessionSeqRef.current++;
    if (!open) {
      setName('');
      setParentId('');
      setSaving(false);
      savingRef.current = false;
      setError('');
      return;
    }
    setError('');
    setSaving(false);
    savingRef.current = false;
    if (editingGroup) {
      setName(editingGroup.name);
      setParentId(editingGroup.parent_id || '');
    } else {
      setName('');
      setParentId(defaultParentId || '');
    }
  }, [open, editingGroup, defaultParentId]);

  const parentOptions = useMemo(
    () =>
      flattenGroupOptions(groups, {
        excludeSubtreeOf: editingGroup?.id || null,
        includeDefault: false,
        maxDepth: MAX_GROUP_DEPTH - 1,
        defaultLabel: defaultGroupLabel,
      }),
    [groups, editingGroup?.id, defaultGroupLabel]
  );

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (savingRef.current) return;
    const trimmed = name.trim();
    if (!trimmed) {
      setError(t('groups.name_required'));
      return;
    }
    const sessionSeq = sessionSeqRef.current;
    savingRef.current = true;
    setSaving(true);
    setError('');
    let savedGroup: SiteGroup;
    const mode: 'create' | 'edit' = isEdit && editingGroup ? 'edit' : 'create';
    try {
      if (mode === 'edit' && editingGroup) {
        const res = await api.updateGroup(editingGroup.id, {
          name: trimmed,
          parent_id: parentId || null,
        });
        savedGroup = res.group;
      } else {
        const res = await api.createGroup({
          name: trimmed,
          parent_id: parentId || null,
        });
        savedGroup = res.group;
      }
    } catch (err) {
      if (sessionSeq === sessionSeqRef.current) {
        setError(formatErrorHint(err));
        savingRef.current = false;
        setSaving(false);
      }
      return;
    }

    if (sessionSeq === sessionSeqRef.current) {
      savingRef.current = false;
      setSaving(false);
      onOpenChange(false);
    }

    const syncAfterSave = async () => {
      try {
        await onSaved(savedGroup, mode);
        pushToast(
          t(mode === 'edit' ? 'groups.toast_updated' : 'groups.toast_created', {
            name: savedGroup.name,
          }),
          'success'
        );
      } catch (refreshErr) {
        pushToast(
          t('groups.toast_saved_refresh_failed', {
            name: savedGroup.name,
            reason: formatErrorHint(refreshErr),
          }),
          'error',
          6500,
          {
            label: t('common.retry'),
            onClick: syncAfterSave,
          }
        );
      }
    };

    await syncAfterSave();
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && savingRef.current) return;
        onOpenChange(next);
      }}
    >
      <DialogContent initialFocus={nameInputRef} className="sm:max-w-md" data-testid="group-modal">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <HugeiconsIcon
              icon={isEdit ? Folder01Icon : FolderAddIcon}
              strokeWidth={2}
              className="size-4 text-primary"
            />
            {isEdit
              ? t('groups.modal_edit', { name: editingGroup?.name || '' })
              : t('groups.modal_new')}
          </DialogTitle>
        </DialogHeader>

        {error && (
          <Alert variant="destructive" data-testid="group-modal-error">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}

        <form onSubmit={handleSubmit} className="flex flex-col gap-4">
          <FieldGroup className="gap-3">
            <Field>
              <FieldLabel htmlFor="group-name-input">{t('groups.name_label')}</FieldLabel>
              <Input
                ref={nameInputRef}
                id="group-name-input"
                size="sm"
                data-testid="group-name-input"
                maxLength={80}
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t('groups.name_placeholder')}
                required
              />
            </Field>

            <Field>
              <FieldLabel htmlFor="group-parent-select">{t('groups.parent_label')}</FieldLabel>
              <NativeSelect
                id="group-parent-select"
                size="sm"
                className="w-full"
                data-testid="group-parent-select"
                value={parentId}
                disabled={parentOptions.length === 0}
                onChange={(e) => setParentId(e.target.value)}
              >
                <NativeSelectOption value="">{t('groups.parent_top')}</NativeSelectOption>
                {parentOptions.map((opt) => (
                  <NativeSelectOption key={opt.id} value={opt.id}>
                    {opt.pathLabel}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
              {parentOptions.length === 0 && (
                <FieldDescription>{t('groups.parent_none_available')}</FieldDescription>
              )}
            </Field>
          </FieldGroup>

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={saving}
              onClick={() => onOpenChange(false)}
            >
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              size="sm"
              disabled={saving || !name.trim()}
              data-testid="group-submit-btn"
            >
              {showSavingSpinner && <Spinner data-icon="inline-start" />}
              {isEdit ? t('modal.save_changes') : t('groups.create_btn')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
};
