import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  Cancel01Icon,
  CheckmarkCircle02Icon,
  Delete02Icon,
  Globe02Icon,
  PencilEdit01Icon,
  PlusSignIcon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { HairlineList, HairlineListItem } from '@/components/ui/hairline-list';
import { Input } from '@/components/ui/input';
import { pushToast, pushUndoToast } from '@/components/ui/toast';
import { TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useI18n, type I18nKey } from '@/lib/i18n';
import {
  createProxyPresetId,
  formatProxyPresetScheme,
  isDefaultProxyPresets,
  normalizeProxyUrlKey,
  readLatestProxyPresets,
  reconcileProxyPresetEdit,
  validateProxyPresetUrl,
  type ProxyPreset,
  type ProxyPresetConflictField,
  type ProxyPresetsSaveError,
  type ProxyPresetUrlError,
} from '@/lib/proxyPresets';
import { useSyncedProxyPresets } from '@/lib/windowSync';

interface ProxyPresetEditConflict {
  latest: ProxyPreset;
  fields: readonly ProxyPresetConflictField[];
}

type PresetDraft =
  | {
      mode: 'create';
      id: null;
      name: string;
      url: string;
      builtin?: false;
    }
  | {
      mode: 'edit';
      id: string;
      name: string;
      url: string;
      builtin?: boolean;
      base: ProxyPreset;
      conflict: ProxyPresetEditConflict | null;
    };

const URL_ERROR_KEYS: Record<ProxyPresetUrlError, I18nKey> = {
  empty: 'settings.proxy_presets_need_url',
  invalid_url: 'settings.proxy_presets_invalid_url',
  unsupported_scheme: 'settings.proxy_presets_invalid_scheme',
  has_credentials: 'settings.proxy_presets_no_credentials',
  has_path_or_query: 'settings.proxy_presets_no_path',
};

const SAVE_ERROR_KEYS: Record<ProxyPresetsSaveError, I18nKey> = {
  quota_exceeded: 'settings.proxy_presets_save_failed_quota',
  storage_unavailable: 'settings.proxy_presets_save_failed_storage',
  invalid_data: 'settings.proxy_presets_save_failed_invalid',
  corrupted_storage: 'settings.proxy_presets_save_failed_corrupted',
};

function emptyDraft(): PresetDraft {
  return {
    mode: 'create',
    id: null,
    name: '',
    url: '',
  };
}

export const ProxyPresetsPane: React.FC = () => {
  const { t } = useI18n();
  const { presets, loadState, setPresets, resetPresets } = useSyncedProxyPresets();
  const [draft, setDraft] = useState<PresetDraft | null>(null);
  const [scrollEditFormNonce, setScrollEditFormNonce] = useState(0);
  const editorFormRef = useRef<HTMLFormElement | null>(null);
  const [saveError, setSaveError] = useState<string | null>(null);

  useEffect(() => {
    if (scrollEditFormNonce > 0) {
      editorFormRef.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
    }
  }, [scrollEditFormNonce]);

  const isDefault = useMemo(() => isDefaultProxyPresets(presets), [presets]);
  const loadErrorMessage =
    loadState.error === 'partial_invalid'
      ? t('settings.proxy_presets_load_corrupt_partial', { count: loadState.invalidCount })
      : loadState.error === 'invalid_json' || loadState.error === 'invalid_root'
        ? t('settings.proxy_presets_load_corrupt_all')
        : loadState.error === 'storage_unavailable'
          ? t('settings.proxy_presets_load_failed_storage')
          : null;

  const draftValidation = useMemo(() => {
    if (!draft) return null;
    if (!draft.url.trim()) return null;
    return validateProxyPresetUrl(draft.url);
  }, [draft]);

  const duplicateUrl = useMemo(() => {
    if (!draft || !draftValidation || !draftValidation.valid) return false;
    let effectiveUrl = draftValidation.normalizedUrl;
    if (draft.mode === 'edit') {
      const localUrlChanged =
        normalizeProxyUrlKey(draftValidation.normalizedUrl) !==
        normalizeProxyUrlKey(draft.base.url);
      if (!localUrlChanged) {
        const current = presets.find((p) => p.id === draft.id);
        if (current) {
          effectiveUrl = current.url;
        }
      }
    }
    const key = normalizeProxyUrlKey(effectiveUrl);
    return presets.some((p) => p.id !== draft.id && normalizeProxyUrlKey(p.url) === key);
  }, [draft, draftValidation, presets]);

  function openNewDraft() {
    setSaveError(null);
    setDraft(emptyDraft());
  }

  function openEditDraft(preset: ProxyPreset) {
    const snapshot: ProxyPreset = { ...preset };
    setSaveError(null);
    setDraft({
      mode: 'edit',
      id: snapshot.id,
      name: snapshot.name,
      url: snapshot.url,
      builtin: snapshot.builtin,
      base: snapshot,
      conflict: null,
    });
    setScrollEditFormNonce((n) => n + 1);
  }

  function closeDraft() {
    setSaveError(null);
    setDraft(null);
  }

  function handleLoadLatestOnConflict() {
    if (!draft || draft.mode !== 'edit') return;
    setSaveError(null);
    const latestLoad = readLatestProxyPresets(presets);
    if (latestLoad.error) {
      const message = t(
        SAVE_ERROR_KEYS[latestLoad.corrupted ? 'corrupted_storage' : 'storage_unavailable']
      );
      setSaveError(message);
      pushToast(message, 'error');
      return;
    }
    const latest = latestLoad.presets.find((p) => p.id === draft.id);
    if (!latest) {
      setDraft({
        mode: 'create',
        id: null,
        name: draft.name,
        url: draft.url,
        builtin: false,
      });
      pushToast(t('settings.proxy_presets_conflict_deleted'), 'info');
      return;
    }
    const snapshot: ProxyPreset = { ...latest };
    setDraft({
      mode: 'edit',
      id: snapshot.id,
      name: snapshot.name,
      url: snapshot.url,
      builtin: snapshot.builtin,
      base: snapshot,
      conflict: null,
    });
  }

  function handleSaveDraft(e: React.FormEvent) {
    e.preventDefault();
    if (!draft) return;
    setSaveError(null);
    const name = draft.name.trim();
    if (!name) {
      pushToast(t('settings.proxy_presets_need_name'), 'error');
      return;
    }
    const validation = validateProxyPresetUrl(draft.url);
    if (!validation.valid) {
      pushToast(t(URL_ERROR_KEYS[validation.error]), 'error');
      return;
    }

    const latestLoad = readLatestProxyPresets(presets);
    if (latestLoad.error) {
      const message = t(
        SAVE_ERROR_KEYS[latestLoad.corrupted ? 'corrupted_storage' : 'storage_unavailable']
      );
      setSaveError(message);
      pushToast(message, 'error');
      return;
    }
    const currentPresets = latestLoad.presets;

    if (draft.mode === 'edit') {
      const latest = currentPresets.find((p) => p.id === draft.id);
      if (!latest) {
        setDraft({
          mode: 'create',
          id: null,
          name: draft.name,
          url: draft.url,
          builtin: false,
        });
        pushToast(t('settings.proxy_presets_conflict_deleted'), 'info');
        return;
      }

      const reconciled = reconcileProxyPresetEdit(draft.base, latest, {
        name,
        url: validation.normalizedUrl,
      });

      if (reconciled.status === 'conflict') {
        setDraft({
          mode: 'edit',
          id: draft.id,
          name: reconciled.mergedDraft.name,
          url: reconciled.mergedDraft.url,
          builtin: reconciled.latest.builtin,
          base: reconciled.latest,
          conflict: {
            latest: reconciled.latest,
            fields: reconciled.conflictFields,
          },
        });
        pushToast(t('settings.proxy_presets_conflict_toast'), 'info');
        return;
      }

      const mergedUrlKey = normalizeProxyUrlKey(reconciled.preset.url);
      if (
        currentPresets.some(
          (p) => p.id !== reconciled.preset.id && normalizeProxyUrlKey(p.url) === mergedUrlKey
        )
      ) {
        pushToast(t('settings.proxy_presets_duplicate_url'), 'error');
        return;
      }

      const result = setPresets(
        currentPresets.map((p) => (p.id === reconciled.preset.id ? reconciled.preset : p))
      );
      if (!result.ok) {
        const message = t(SAVE_ERROR_KEYS[result.error]);
        setSaveError(message);
        pushToast(message, 'error');
        return;
      }
      pushToast(
        t(
          reconciled.status === 'merged'
            ? 'settings.proxy_presets_merged'
            : 'settings.proxy_presets_updated',
          { name: reconciled.preset.name }
        ),
        'success'
      );
      setDraft(null);
      return;
    }

    const urlKey = normalizeProxyUrlKey(validation.normalizedUrl);
    if (currentPresets.some((p) => normalizeProxyUrlKey(p.url) === urlKey)) {
      pushToast(t('settings.proxy_presets_duplicate_url'), 'error');
      return;
    }

    const nextPreset: ProxyPreset = {
      id: createProxyPresetId(),
      name: name.slice(0, 40),
      url: validation.normalizedUrl,
      builtin: false,
    };
    const result = setPresets([...currentPresets, nextPreset]);
    if (!result.ok) {
      const message = t(SAVE_ERROR_KEYS[result.error]);
      setSaveError(message);
      pushToast(message, 'error');
      return;
    }
    pushToast(t('settings.proxy_presets_added', { name: nextPreset.name }), 'success');
    setDraft(null);
  }

  function handleDeletePreset(preset: ProxyPreset) {
    const latestLoad = readLatestProxyPresets(presets);
    if (latestLoad.error) {
      pushToast(
        t(SAVE_ERROR_KEYS[latestLoad.corrupted ? 'corrupted_storage' : 'storage_unavailable']),
        'error'
      );
      return;
    }
    const deletedIndex = latestLoad.presets.findIndex((p) => p.id === preset.id);
    const deletedPreset: ProxyPreset = { ...preset };
    const result = setPresets(latestLoad.presets.filter((p) => p.id !== preset.id));
    if (!result.ok) {
      pushToast(t(SAVE_ERROR_KEYS[result.error]), 'error');
      return;
    }
    if (draft?.id === preset.id) {
      setDraft(null);
      setSaveError(null);
    }
    pushUndoToast({
      message: t('settings.preset_deleted_undo'),
      undoLabel: t('common.undo'),
      restoredMessage: t('common.restored'),
      onUndo: () => {
        const currentLoad = readLatestProxyPresets(presets);
        const baseList = currentLoad.error ? presets : currentLoad.presets;
        if (baseList.some((p) => p.id === deletedPreset.id)) return;
        const next = [...baseList];
        const insertAt =
          deletedIndex >= 0 && deletedIndex <= next.length ? deletedIndex : next.length;
        next.splice(insertAt, 0, deletedPreset);
        const restoreResult = setPresets(next);
        if (!restoreResult.ok) {
          return {
            message: t(SAVE_ERROR_KEYS[restoreResult.error]),
            tone: 'error',
          };
        }
      },
    });
  }

  function handleResetDefaults() {
    const result = resetPresets();
    if (!result.ok) {
      pushToast(t(SAVE_ERROR_KEYS[result.error]), 'error');
      return;
    }
    setDraft(null);
    setSaveError(null);
    pushToast(t('settings.proxy_presets_reset_toast'), 'info');
  }

  const inlineUrlError =
    draftValidation && !draftValidation.valid
      ? t(URL_ERROR_KEYS[draftValidation.error])
      : duplicateUrl
        ? t('settings.proxy_presets_duplicate_url')
        : null;

  const activeConflict = draft?.mode === 'edit' ? draft.conflict : null;
  const conflictDescription = activeConflict
    ? activeConflict.fields.length === 2
      ? t('settings.proxy_presets_conflict_desc_both')
      : activeConflict.fields[0] === 'name'
        ? t('settings.proxy_presets_conflict_desc_name', { name: activeConflict.latest.name })
        : t('settings.proxy_presets_conflict_desc_url', { url: activeConflict.latest.url })
    : null;

  return (
    <section
      data-testid="settings-pane-proxy_presets"
      className="flex max-w-[720px] flex-col gap-6"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h2 className="flex min-h-7 items-center font-heading text-base font-semibold tracking-tight text-foreground">
            <ZhHeadingText>{t('settings.tab_proxy_presets')}</ZhHeadingText>
          </h2>
          <p className="text-xs leading-relaxed text-muted-foreground">
            {t('settings.proxy_presets_desc')}
          </p>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={isDefault && !loadState.error}
            onClick={handleResetDefaults}
            data-testid="proxy-presets-reset-btn"
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('settings.proxy_presets_reset')}
          </Button>
          <Button
            type="button"
            size="sm"
            onClick={openNewDraft}
            data-testid="proxy-presets-add-btn"
          >
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
            {t('settings.proxy_presets_add')}
          </Button>
        </div>
      </div>

      {loadErrorMessage && (
        <Alert
          role="alert"
          variant={loadState.corrupted ? 'default' : 'destructive'}
          className={loadState.corrupted ? 'border-status-warn/40 bg-status-warn/8' : undefined}
          data-testid="proxy-presets-corrupt-banner"
        >
          <HugeiconsIcon
            icon={loadState.corrupted ? Alert02Icon : AlertCircleIcon}
            strokeWidth={2}
            className={loadState.corrupted ? 'text-status-warn' : undefined}
          />
          <AlertDescription>{loadErrorMessage}</AlertDescription>
          {loadState.corrupted && (
            <AlertAction>
              <Button
                type="button"
                variant="outline"
                size="xs"
                onClick={handleResetDefaults}
                data-testid="proxy-presets-corrupt-reset-btn"
              >
                {t('settings.proxy_presets_reset')}
              </Button>
            </AlertAction>
          )}
        </Alert>
      )}

      {draft && (
        <form
          ref={editorFormRef}
          onSubmit={handleSaveDraft}
          data-testid="proxy-presets-editor-form"
          className="flex flex-col gap-3 rounded-3xl border border-primary/35 bg-card p-4 shadow-xs"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
              <HugeiconsIcon icon={Globe02Icon} strokeWidth={2} className="size-4 text-primary" />
              <span>
                {draft.id
                  ? t('settings.proxy_presets_edit_title')
                  : t('settings.proxy_presets_new_title')}
              </span>
            </div>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              aria-label={t('common.cancel')}
              onClick={closeDraft}
            >
              <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-4" />
            </Button>
          </div>

          {activeConflict && conflictDescription && (
            <Alert role="alert" variant="warning" data-testid="proxy-presets-conflict-banner">
              <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
              <AlertTitle>{t('settings.proxy_presets_conflict_title')}</AlertTitle>
              <AlertDescription className="flex flex-col gap-2">
                <span>{conflictDescription}</span>
                <div className="flex flex-wrap items-center gap-2 font-mono text-caption text-foreground">
                  <span>{activeConflict.latest.name}</span>
                  <span className="text-muted-foreground">{activeConflict.latest.url}</span>
                </div>
              </AlertDescription>
              <AlertAction>
                <Button
                  type="button"
                  variant="outline"
                  size="xs"
                  onClick={handleLoadLatestOnConflict}
                  data-testid="proxy-presets-conflict-reload-btn"
                >
                  {t('settings.proxy_presets_conflict_use_latest')}
                </Button>
              </AlertAction>
            </Alert>
          )}

          {saveError && (
            <Alert variant="destructive" data-testid="proxy-presets-save-error">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{saveError}</AlertDescription>
            </Alert>
          )}

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="flex flex-col gap-1">
              <span className="text-caption font-medium text-muted-foreground">
                {t('settings.proxy_presets_field_name')}
              </span>
              <Input
                size="sm"
                value={draft.name}
                maxLength={40}
                onChange={(e) => {
                  setSaveError(null);
                  setDraft({ ...draft, name: e.target.value });
                }}
                placeholder={t('settings.proxy_presets_field_name_ph')}
                className="text-xs"
                data-testid="proxy-presets-input-name"
              />
            </label>

            <label className="flex flex-col gap-1">
              <span className="text-caption font-medium text-muted-foreground">
                {t('settings.proxy_presets_field_url')}
              </span>
              <Input
                size="sm"
                value={draft.url}
                onChange={(e) => {
                  setSaveError(null);
                  setDraft({ ...draft, url: e.target.value });
                }}
                placeholder={t('modal.proxy_placeholder')}
                aria-invalid={Boolean(inlineUrlError)}
                className="font-mono text-xs"
                data-testid="proxy-presets-input-url"
              />
              {inlineUrlError && (
                <span
                  className="text-caption text-destructive"
                  data-testid="proxy-presets-url-error"
                >
                  {inlineUrlError}
                </span>
              )}
            </label>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
            <p className="text-caption text-muted-foreground">
              {t('settings.proxy_presets_creds_hint')}
            </p>
            <div className="flex items-center gap-2">
              <Button type="button" variant="outline" size="sm" onClick={closeDraft}>
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={!draft.name.trim() || !draft.url.trim() || Boolean(inlineUrlError)}
                data-testid="proxy-presets-save-btn"
              >
                <HugeiconsIcon
                  icon={CheckmarkCircle02Icon}
                  strokeWidth={2}
                  data-icon="inline-start"
                />
                {activeConflict ? t('settings.proxy_presets_conflict_overwrite') : t('common.save')}
              </Button>
            </div>
          </div>
        </form>
      )}

      <HairlineList>
        {presets.length === 0 ? (
          <EmptyState
            size="row"
            title={t('settings.proxy_presets_empty')}
            actions={[
              {
                label: t('settings.proxy_presets_add'),
                onClick: openNewDraft,
                variant: 'primary',
              },
              {
                label: t('settings.proxy_presets_reset'),
                onClick: handleResetDefaults,
                variant: 'secondary',
              },
            ]}
          />
        ) : (
          presets.map((preset) => (
            <HairlineListItem
              key={preset.id}
              selected={draft?.id === preset.id}
              data-testid={`proxy-preset-item-${preset.id}`}
              className="flex flex-col gap-2 px-4 py-3 sm:flex-row sm:items-center sm:justify-between"
            >
              <div className="flex min-w-0 flex-1 flex-col gap-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs font-semibold text-foreground">{preset.name}</span>
                  <Badge variant="secondary" className="font-mono text-2xs">
                    {formatProxyPresetScheme(preset.url)}
                  </Badge>
                </div>
                <div className="truncate font-mono text-caption text-muted-foreground">
                  {preset.url}
                </div>
              </div>

              <div className="flex shrink-0 items-center gap-2">
                <TooltipLabel content={t('common.edit')}>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={`${t('common.edit')} ${preset.name}`}
                    data-testid={`proxy-preset-edit-${preset.id}`}
                    onClick={() => openEditDraft(preset)}
                  >
                    <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} className="size-4" />
                  </Button>
                </TooltipLabel>
                <TooltipLabel content={t('common.delete')}>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={`${t('common.delete')} ${preset.name}`}
                    data-testid={`proxy-preset-delete-${preset.id}`}
                    onClick={() => handleDeletePreset(preset)}
                    className="text-muted-foreground hover:text-destructive"
                  >
                    <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} className="size-4" />
                  </Button>
                </TooltipLabel>
              </div>
            </HairlineListItem>
          ))
        )}
      </HairlineList>
    </section>
  );
};
