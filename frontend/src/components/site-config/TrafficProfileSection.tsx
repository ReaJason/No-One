import React, { useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowDown01Icon,
  ArrowRight01Icon,
  ArrowUpRight01Icon,
  CodeIcon,
  Copy01Icon,
  Delete02Icon,
  RefreshIcon,
  SlidersHorizontalIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { ImportTrafficProfileModal } from '@/components/site-config/ImportTrafficProfileModal';
import { TrafficProfileEditorFields } from '@/components/site-config/TrafficProfileEditorFields';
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
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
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
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { useDelayedAction, useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { validateJA3Input } from '@/lib/tlsFingerprint';
import {
  cloneTrafficProfile,
  effectiveTrafficProtocol,
  hasTrafficProfileDrift,
  isTrafficProfileCompatibleWithProtocol,
  serializeTrafficProfile,
  shortContractHash,
  suggestCloneName,
} from '@/lib/traffic/trafficProfile';
import {
  copyTrafficProfileJSON,
  showTrafficProfileImportToast,
  type ImportTrafficProfileResultSummary,
} from '@/lib/traffic/trafficProfileClipboard';
import type { Site, TrafficProfile, TrafficProfilePreview, TrafficProfileProtocol } from '@/types';

interface Props {
  expanded: boolean;
  onToggleExpanded: () => void;
  isEdit: boolean;
  localSite: Site | null;
  profiles: TrafficProfile[];
  onProfilesChange: (next: TrafficProfile[]) => void;
  selectedProfileId: string;
  currentProfile: TrafficProfile | undefined;
  rawJSON: string;
  jsonError: string;
  mode: 'structured' | 'json';
  protocolFilter?: TrafficProfileProtocol;
  profileFilter?: (profile: TrafficProfile) => boolean;
  onChangeMode: (nextMode: 'structured' | 'json') => void;
  onSelectProfile: (profile: TrafficProfile | null) => void;
  onChangeProfile: (profile: TrafficProfile) => void;
  onChangeRawJSON: (raw: string) => void;
  onResetToLastValidJSON: () => void;
  onApplyToSite?: () => void;
  onOpenTrafficProfilesLibrary?: () => void;
  referencedSiteCount?: number;
  lockedProfileIds?: ReadonlySet<string>;
  wizardMode?: boolean;
  profilesError?: boolean;
  onRawHttpValidityChange?: (hasError: boolean) => void;
  onError: (msg: string) => void;
}

export const TrafficProfileSection: React.FC<Props> = ({
  expanded,
  onToggleExpanded,
  isEdit,
  localSite,
  profiles,
  onProfilesChange,
  selectedProfileId,
  currentProfile,
  rawJSON,
  jsonError,
  mode,
  protocolFilter,
  profileFilter,
  onChangeMode,
  onSelectProfile,
  onChangeProfile,
  onChangeRawJSON,
  onResetToLastValidJSON,
  onApplyToSite,
  onOpenTrafficProfilesLibrary,
  referencedSiteCount = 0,
  lockedProfileIds,
  wizardMode = false,
  profilesError = false,
  onRawHttpValidityChange,
  onError,
}) => {
  const { t, locale } = useI18n();

  const [preview, setPreview] = useState<TrafficProfilePreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [rawHttpError, setRawHttpError] = useState(false);
  const [savingAction, setSavingAction] = useState<'none' | 'save-custom' | 'clone-dialog'>('none');
  const [syncing, setSyncing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [showFieldEditor, setShowFieldEditor] = useState(false);

  const showPreviewSpinner = useDelayedLoading(previewLoading);
  const showSavingSpinner = useDelayedAction(savingAction, 'none');
  const showSyncSpinner = useDelayedLoading(syncing);
  const showDeleteSpinner = useDelayedLoading(deleting);

  const [cloneModalOpen, setCloneModalOpen] = useState(false);
  const [cloneName, setCloneName] = useState('');
  const [cloneDesc, setCloneDesc] = useState('');
  const cloneNameInputRef = useRef<HTMLInputElement>(null);

  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [importModalOpen, setImportModalOpen] = useState(false);

  const selectedLibraryItem = profiles.find((item) => item.id === selectedProfileId);
  const visibleProfiles = profiles.filter(
    (item) =>
      item.id === selectedProfileId ||
      ((!protocolFilter || isTrafficProfileCompatibleWithProtocol(item, protocolFilter)) &&
        (!profileFilter || profileFilter(item)))
  );
  const activeProtocol: TrafficProfileProtocol =
    protocolFilter || effectiveTrafficProtocol(currentProfile);
  const canEditSelectedCustom = Boolean(selectedLibraryItem && !selectedLibraryItem.builtin);
  const isLibraryItemLocked = Boolean(
    selectedLibraryItem &&
    (referencedSiteCount > 0 || lockedProfileIds?.has(selectedLibraryItem.id))
  );
  const lockedRefCount = Math.max(referencedSiteCount, 1);
  const drift = hasTrafficProfileDrift(localSite);
  const fieldEditorVisible = !wizardMode || showFieldEditor || Boolean(jsonError);
  const isBuiltinReadOnly = Boolean(selectedLibraryItem?.builtin || currentProfile?.builtin);
  const hasProfileJA3Err =
    (currentProfile?.tls_fingerprint || '').trim().toLowerCase() === 'custom' &&
    validateJA3Input(currentProfile?.tls_ja3 || '') !== null;
  const hasTrafficInputError = Boolean(jsonError) || rawHttpError || hasProfileJA3Err;

  async function handlePreview() {
    if (!currentProfile) {
      onError(t('tp.json_error_title'));
      return;
    }
    setPreviewLoading(true);
    try {
      const res = await api.previewTrafficProfile({ traffic_profile: currentProfile });
      setPreview(res);
      onError('');
      pushToast(
        t('tp.toast_preview_ready', { hash: shortContractHash(res.contract_hash) }),
        'success'
      );
    } catch (err) {
      onError(formatErrorHint(err));
    } finally {
      setPreviewLoading(false);
    }
  }

  async function handleUpdateCustomProfile() {
    if (
      !selectedLibraryItem ||
      selectedLibraryItem.builtin ||
      isLibraryItemLocked ||
      !currentProfile
    ) {
      return;
    }
    setSavingAction('save-custom');
    try {
      const payload: TrafficProfile = {
        ...currentProfile,
        id: selectedLibraryItem.id,
        name: currentProfile.name || selectedLibraryItem.name,
        builtin: false,
        hash: '',
      };
      const res = await api.updateTrafficProfile(selectedLibraryItem.id, payload);
      const updated = res.traffic_profile;
      onProfilesChange(profiles.map((item) => (item.id === updated.id ? updated : item)));
      onSelectProfile(updated);
      setPreview(null);
      pushToast(t('tp.toast_updated', { name: updated.name }), 'success');
    } catch (err) {
      onError(formatErrorHint(err));
    } finally {
      setSavingAction('none');
    }
  }

  function openCloneDialog() {
    if (!currentProfile) {
      onError(t('tp.json_error_title'));
      return;
    }
    setCloneName(suggestCloneName(currentProfile.name || 'Traffic Profile', locale));
    setCloneDesc(currentProfile.description || '');
    setCloneModalOpen(true);
  }

  async function handleCloneSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!currentProfile || !cloneName.trim()) return;
    setSavingAction('clone-dialog');
    try {
      const payload = cloneTrafficProfile(currentProfile, cloneName, cloneDesc);
      const res = await api.createTrafficProfile(payload);
      const created = res.traffic_profile;
      onProfilesChange([...profiles.filter((item) => item.id !== created.id), created]);
      onSelectProfile(created);
      setPreview(null);
      setCloneModalOpen(false);
      pushToast(t('tp.toast_created', { name: created.name }), 'success');
    } catch (err) {
      onError(formatErrorHint(err));
    } finally {
      setSavingAction('none');
    }
  }

  async function handleDeleteCustomProfile() {
    if (!selectedLibraryItem || selectedLibraryItem.builtin || isLibraryItemLocked) return;
    setDeleting(true);
    try {
      await api.deleteTrafficProfile(selectedLibraryItem.id);
      const remaining = profiles.filter((item) => item.id !== selectedLibraryItem.id);
      onProfilesChange(remaining);
      setDeleteConfirmOpen(false);
      pushToast(t('tp.toast_deleted', { name: selectedLibraryItem.name }), 'info');
      if (remaining[0]) {
        onSelectProfile(remaining[0]);
      }
    } catch (err) {
      onError(formatErrorHint(err));
    } finally {
      setDeleting(false);
    }
  }

  async function handleSyncLatest() {
    if (!selectedProfileId) return;
    setSyncing(true);
    try {
      const res = await api.listTrafficProfiles();
      const refreshed = res.traffic_profiles || [];
      onProfilesChange(refreshed);
      const latest = refreshed.find((item) => item.id === selectedProfileId);
      if (!latest) {
        pushToast(t('tp.toast_profile_not_found'), 'info');
        return;
      }
      const nextSerialized = serializeTrafficProfile(latest);
      if (nextSerialized === rawJSON) {
        pushToast(t('tp.toast_already_latest'), 'info');
        return;
      }
      onSelectProfile(latest);
      setPreview(null);
      pushToast(t('tp.toast_synced'), 'success');
    } catch (err) {
      onError(formatErrorHint(err));
    } finally {
      setSyncing(false);
    }
  }

  async function handleSectionImported(result: ImportTrafficProfileResultSummary) {
    const refreshed = await api.listTrafficProfiles();
    const list = refreshed.traffic_profiles || [];
    onProfilesChange(list);
    const primary = result.created[0] || result.updated[0] || result.items[0]?.profile;
    if (primary) {
      const latest = list.find((item) => item.id === primary.id) || primary;
      onSelectProfile(latest);
      setPreview(null);
    }
    showTrafficProfileImportToast(result, t);
  }

  return (
    <div
      className={
        wizardMode
          ? 'overflow-hidden rounded-2xl border border-border/80 bg-muted/15'
          : 'flex flex-col gap-2 border-t border-border/60 pt-3'
      }
    >
      <button
        type="button"
        className={
          wizardMode
            ? 'flex w-full cursor-pointer items-center justify-between gap-2 px-3 py-2 text-left text-xs font-medium text-foreground transition-colors hover:bg-muted/40'
            : 'flex cursor-pointer items-center justify-between gap-2 text-left text-xs font-medium text-muted-foreground transition-colors hover:text-foreground'
        }
        onClick={onToggleExpanded}
        aria-expanded={expanded}
        data-testid="toggle-traffic-profile-btn"
      >
        <span className="flex min-w-0 items-center gap-2">
          <HugeiconsIcon
            icon={expanded ? ArrowDown01Icon : ArrowRight01Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-muted-foreground"
          />
          <span>{t('tp.section_title')}</span>
          {currentProfile?.name && (
            <span className="max-w-44 truncate rounded-sm bg-muted px-2 py-1 font-mono text-3xs font-normal text-foreground">
              {currentProfile.name}
            </span>
          )}
          {drift && (
            <span className="rounded-sm bg-status-warn/15 px-2 py-1 text-3xs font-medium text-status-warn">
              {t('sites.profile_drift')}
            </span>
          )}
        </span>
        {currentProfile && (
          <span className="shrink-0 font-mono text-3xs font-normal text-muted-foreground">
            {activeProtocol === 'dubbo'
              ? t('tp.dubbo_card_summary')
              : `${activeProtocol === 'ws' ? 'WS' : currentProfile.request.method} · ${currentProfile.request.carrier.type}`}
          </span>
        )}
      </button>

      {expanded && (
        <Field className={wizardMode ? 'border-t border-border/70 p-4' : undefined}>
          <FieldDescription>{t('tp.description')}</FieldDescription>
          <div
            className={
              wizardMode
                ? 'mt-2 flex flex-col gap-3'
                : 'mt-2 flex flex-col gap-3 rounded-2xl border border-border/70 bg-muted/20 p-4'
            }
          >
            <div className="flex flex-wrap items-center gap-2">
              <label htmlFor="traffic-profile-select-input" className="sr-only">
                {t('tp.select_profile_aria')}
              </label>
              <NativeSelect
                id="traffic-profile-select-input"
                size="sm"
                aria-label={t('tp.select_profile_aria')}
                className="min-w-44 flex-1"
                data-testid="traffic-profile-select"
                value={selectedLibraryItem ? selectedProfileId : ''}
                onChange={(e) => {
                  if (!e.target.value) {
                    onSelectProfile(null);
                    setPreview(null);
                    return;
                  }
                  const selected = profiles.find((item) => item.id === e.target.value);
                  if (selected) {
                    onSelectProfile(selected);
                    setPreview(null);
                  }
                }}
              >
                <NativeSelectOption value="">{t('tp.unbound_option')}</NativeSelectOption>
                {visibleProfiles.map((item) => (
                  <NativeSelectOption key={item.id} value={item.id}>
                    {item.name}
                    {item.builtin ? ` · ${t('tp.builtin_badge')}` : ` · ${t('tp.custom_badge')}`}
                  </NativeSelectOption>
                ))}
                {profilesError && profiles.length === 0 && (
                  <NativeSelectOption value="__error__" disabled>
                    {t('empty.tp_options_failed')}
                  </NativeSelectOption>
                )}
              </NativeSelect>

              {!wizardMode && canEditSelectedCustom && (
                <DisabledTooltipWrapper
                  reason={
                    isLibraryItemLocked
                      ? t('tp.in_use_locked_tooltip', { count: lockedRefCount })
                      : undefined
                  }
                >
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    data-testid="tp-save-custom-btn"
                    disabled={
                      isLibraryItemLocked || savingAction === 'save-custom' || hasTrafficInputError
                    }
                    onClick={handleUpdateCustomProfile}
                  >
                    {showSavingSpinner === 'save-custom' && <Spinner data-icon="inline-start" />}
                    {t('tp.save_changes')}
                  </Button>
                </DisabledTooltipWrapper>
              )}

              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="tp-save-copy-btn"
                disabled={savingAction !== 'none' || hasTrafficInputError}
                onClick={openCloneDialog}
              >
                <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('tp.save_as_copy')}
              </Button>

              {!wizardMode && canEditSelectedCustom && (
                <DisabledTooltipWrapper
                  reason={
                    isLibraryItemLocked
                      ? t('tp.in_use_locked_tooltip', { count: lockedRefCount })
                      : undefined
                  }
                >
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                    data-testid="tp-delete-custom-btn"
                    disabled={isLibraryItemLocked || deleting}
                    onClick={() => setDeleteConfirmOpen(true)}
                  >
                    <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('tp.delete_profile')}
                  </Button>
                </DisabledTooltipWrapper>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <Button
                type="button"
                size="xs"
                variant="outline"
                data-testid="tp-preview-btn"
                disabled={previewLoading || hasTrafficInputError}
                onClick={handlePreview}
              >
                {showPreviewSpinner ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                )}
                {t('tp.preview_wire')}
              </Button>
              {wizardMode && (
                <Button
                  type="button"
                  size="xs"
                  variant={fieldEditorVisible ? 'secondary' : 'outline'}
                  data-testid="tp-toggle-customize-btn"
                  onClick={() => setShowFieldEditor((v) => !v)}
                >
                  <HugeiconsIcon
                    icon={SlidersHorizontalIcon}
                    strokeWidth={2}
                    data-icon="inline-start"
                  />
                  {fieldEditorVisible ? t('tp.hide_custom_fields') : t('tp.customize_fields')}
                </Button>
              )}
              {!wizardMode && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="tp-sync-latest-btn"
                  disabled={!selectedProfileId || syncing}
                  onClick={handleSyncLatest}
                >
                  {showSyncSpinner && <Spinner data-icon="inline-start" />}
                  {t('tp.sync_latest')}
                </Button>
              )}
              {isEdit && onApplyToSite && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="tp-apply-to-site-btn"
                  disabled={hasTrafficInputError}
                  onClick={onApplyToSite}
                >
                  {t('tp.apply_to_site')}
                </Button>
              )}
              {currentProfile && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  data-testid="tp-section-copy-json-btn"
                  disabled={hasTrafficInputError}
                  onClick={() => void copyTrafficProfileJSON(currentProfile, t)}
                >
                  <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('tp.export_json')}
                </Button>
              )}
              <Button
                type="button"
                size="xs"
                variant="ghost"
                data-testid="tp-section-import-json-btn"
                onClick={() => setImportModalOpen(true)}
              >
                <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('tp.import_json')}
              </Button>
              {onOpenTrafficProfilesLibrary && (
                <Button
                  type="button"
                  size="xs"
                  variant="ghost"
                  className="ml-auto text-primary"
                  data-testid="tp-open-library-btn"
                  onClick={onOpenTrafficProfilesLibrary}
                >
                  {t('tp.open_library')}
                  <HugeiconsIcon icon={ArrowUpRight01Icon} strokeWidth={2} data-icon="inline-end" />
                </Button>
              )}
            </div>

            {!fieldEditorVisible && currentProfile && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-sm bg-background/60 px-3 py-2 font-mono text-3xs text-muted-foreground">
                <span>
                  {activeProtocol === 'dubbo'
                    ? t('tp.dubbo_card_summary')
                    : `${currentProfile.request.method} · ${currentProfile.request.carrier.type} (${currentProfile.request.encoding}) → ${currentProfile.response.carrier.type} (${currentProfile.response.encoding})`}
                </span>
                {currentProfile.description && (
                  <span className="truncate font-sans text-2xs">{currentProfile.description}</span>
                )}
              </div>
            )}

            {!fieldEditorVisible && preview && (
              <div className="flex flex-col gap-2 pt-1" data-testid="traffic-profile-preview-box">
                <div className="text-3xs font-semibold text-foreground">
                  {t('tp.preview_run_result')}
                </div>
                <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
                  <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-border/80 bg-muted/20 p-3">
                    <span className="text-3xs font-semibold text-foreground">
                      {t('tp.burp_req_pane')}
                    </span>
                    <ScrollArea
                      as="pre"
                      orientation="both"
                      className="max-h-40 rounded-md bg-background"
                      viewportClassName="p-2 pr-4 pb-4 font-mono text-3xs text-foreground"
                      viewportProps={{ 'data-testid': 'traffic-preview-request' }}
                      padContent={false}
                    >
                      {preview.request_text}
                    </ScrollArea>
                  </div>
                  <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-border/80 bg-muted/20 p-3">
                    <span className="text-3xs font-semibold text-foreground">
                      {t('tp.burp_resp_pane')}
                    </span>
                    <ScrollArea
                      as="pre"
                      orientation="both"
                      className="max-h-40 rounded-md bg-background"
                      viewportClassName="p-2 pr-4 pb-4 font-mono text-3xs text-foreground"
                      viewportProps={{ 'data-testid': 'traffic-preview-response' }}
                      padContent={false}
                    >
                      {preview.response_text}
                    </ScrollArea>
                  </div>
                </div>
              </div>
            )}

            {fieldEditorVisible && (
              <TrafficProfileEditorFields
                profile={currentProfile}
                rawJSON={rawJSON}
                jsonError={jsonError}
                mode={mode}
                protocolMode={activeProtocol}
                preview={preview}
                muteDefaultGateWarning={isBuiltinReadOnly}
                onChangeMode={onChangeMode}
                onChangeProfile={(next) => {
                  onChangeProfile(next);
                  setPreview(null);
                }}
                onChangeRawJSON={(raw) => {
                  onChangeRawJSON(raw);
                  setPreview(null);
                }}
                onResetToLastValidJSON={onResetToLastValidJSON}
                onRequestPreview={handlePreview}
                onRawHttpValidityChange={(hasErr) => {
                  setRawHttpError(hasErr);
                  onRawHttpValidityChange?.(hasErr);
                }}
              />
            )}

            {drift && localSite && (
              <div className="rounded-md border border-status-warn/40 bg-status-warn/10 px-2 py-1 text-2xs text-status-warn">
                {t('tp.drift_banner', {
                  active: shortContractHash(localSite.traffic_profile_hash),
                  deployed: shortContractHash(localSite.deployed_traffic_hash),
                })}
              </div>
            )}
          </div>
        </Field>
      )}

      {/* Save As Copy Dialog */}
      <Dialog open={cloneModalOpen} onOpenChange={setCloneModalOpen}>
        <DialogContent
          initialFocus={cloneNameInputRef}
          className="sm:max-w-md"
          data-testid="tp-clone-dialog"
        >
          <DialogHeader>
            <DialogTitle>{t('tp.clone_dialog_title')}</DialogTitle>
          </DialogHeader>
          <form onSubmit={handleCloneSubmit} className="flex flex-col gap-4">
            <FieldGroup className="gap-3">
              <Field>
                <FieldLabel htmlFor="tp-clone-name-input">{t('tp.profile_name')}</FieldLabel>
                <Input
                  ref={cloneNameInputRef}
                  id="tp-clone-name-input"
                  size="sm"
                  data-testid="tp-clone-name-input"
                  value={cloneName}
                  onChange={(e) => setCloneName(e.target.value)}
                  required
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="tp-clone-desc-input">{t('tp.profile_desc')}</FieldLabel>
                <Input
                  id="tp-clone-desc-input"
                  size="sm"
                  data-testid="tp-clone-desc-input"
                  value={cloneDesc}
                  onChange={(e) => setCloneDesc(e.target.value)}
                />
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={savingAction === 'clone-dialog'}
                onClick={() => setCloneModalOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="tp-clone-submit-btn"
                disabled={savingAction === 'clone-dialog' || !cloneName.trim()}
              >
                {showSavingSpinner === 'clone-dialog' && <Spinner data-icon="inline-start" />}
                {t('common.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Delete Custom Profile Confirm */}
      <AlertDialog open={deleteConfirmOpen} onOpenChange={setDeleteConfirmOpen}>
        <AlertDialogContent data-testid="tp-delete-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('tp.delete_dialog_title', { name: selectedLibraryItem?.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('tp.delete_dialog_desc', {
                name: selectedLibraryItem?.name || '',
                count: referencedSiteCount,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="tp-delete-confirm-btn"
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault();
                void handleDeleteCustomProfile();
              }}
            >
              {showDeleteSpinner && <Spinner data-icon="inline-start" />}
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <ImportTrafficProfileModal
        open={importModalOpen}
        onOpenChange={setImportModalOpen}
        existingProfiles={profiles}
        lockedProfileIds={lockedProfileIds}
        onImported={(result) => handleSectionImported(result)}
      />
    </div>
  );
};
