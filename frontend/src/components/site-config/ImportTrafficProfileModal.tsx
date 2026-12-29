import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  ArrowUpRight01Icon,
  Copy01Icon,
  Download01Icon,
  VenetianMaskIcon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { HairlineList, HairlineListItem } from '@/components/ui/hairline-list';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { TruncatedTooltip } from '@/components/ui/tooltip';
import { UnsavedChangesDialog } from '@/components/ui/unsaved-changes-dialog';
import { useDelayedAction, useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useDirtyCloseGuard } from '@/hooks/useDirtyCloseGuard';
import { readClipboardText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { shortContractHash } from '@/lib/traffic/trafficProfile';
import type { ImportTrafficProfileResultSummary } from '@/lib/traffic/trafficProfileClipboard';
import {
  parseTrafficProfileTransferText,
  resolveTrafficProfileImportPlan,
  type ParsedTrafficProfileTransferItem,
  type TrafficProfileConflictPolicy,
  type TrafficProfilePasswordMode,
} from '@/lib/traffic/trafficProfileTransfer';
import type { TrafficProfile } from '@/types';

export interface ImportTrafficProfileModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  existingProfiles: TrafficProfile[];
  lockedProfileIds?: ReadonlySet<string>;
  allowOpenGenerator?: boolean;
  onImported: (
    result: ImportTrafficProfileResultSummary,
    options: { openGenerator?: boolean }
  ) => Promise<void> | void;
}

interface ContractValidationEntry {
  hash?: string;
  error?: string;
}

export const ImportTrafficProfileModal: React.FC<ImportTrafficProfileModalProps> = ({
  open,
  onOpenChange,
  existingProfiles,
  lockedProfileIds,
  allowOpenGenerator = false,
  onImported,
}) => {
  const { t, locale } = useI18n();

  const [rawText, setRawText] = useState('');
  const [nameDraft, setNameDraft] = useState<string | null>(null);
  const [passwordMode, setPasswordMode] = useState<TrafficProfilePasswordMode>('keep');
  const [conflictPolicy, setConflictPolicy] =
    useState<TrafficProfileConflictPolicy>('update_existing');
  const [contractChecks, setContractChecks] = useState<Record<number, ContractValidationEntry>>({});
  const [validating, setValidating] = useState(false);
  const [submitError, setSubmitError] = useState('');
  const [clipboardHint, setClipboardHint] = useState('');
  const [submittingMode, setSubmittingMode] = useState<'none' | 'import' | 'generator'>('none');

  const showValidatingSpinner = useDelayedLoading(validating);
  const showSubmitSpinner = useDelayedAction(submittingMode, 'none');
  const validateSeqRef = useRef(0);

  useEffect(() => {
    if (!open) {
      validateSeqRef.current++;
      setRawText('');
      setNameDraft(null);
      setPasswordMode('keep');
      setConflictPolicy('update_existing');
      setContractChecks({});
      setValidating(false);
      setSubmitError('');
      setClipboardHint('');
      setSubmittingMode('none');
    }
  }, [open]);

  const parsedResult = useMemo(
    () => parseTrafficProfileTransferText(rawText, t('tp.import_default_name')),
    [rawText, t]
  );

  const structuralValidItems = useMemo(
    () => parsedResult.items.filter((item) => item.valid && Boolean(item.profile)),
    [parsedResult.items]
  );
  const structuralInvalidItems = useMemo(
    () => parsedResult.items.filter((item) => !item.valid),
    [parsedResult.items]
  );

  useEffect(() => {
    if (!open || structuralValidItems.length === 0) {
      validateSeqRef.current++;
      setContractChecks({});
      setValidating(false);
      return;
    }

    const seq = ++validateSeqRef.current;
    setValidating(true);

    const timer = window.setTimeout(() => {
      Promise.all(
        structuralValidItems.map(async (item) => {
          try {
            const preview = await api.previewTrafficProfile({
              traffic_profile: item.profile,
            });
            return [item.index, { hash: preview.contract_hash }] as const;
          } catch (err) {
            return [item.index, { error: formatErrorHint(err) }] as const;
          }
        })
      )
        .then((entries) => {
          if (seq !== validateSeqRef.current) return;
          const nextMap: Record<number, ContractValidationEntry> = {};
          for (const [idx, entry] of entries) {
            nextMap[idx] = entry;
          }
          setContractChecks(nextMap);
          setValidating(false);
        })
        .catch(() => {
          if (seq !== validateSeqRef.current) return;
          setValidating(false);
        });
    }, 120);

    return () => {
      window.clearTimeout(timer);
    };
  }, [open, structuralValidItems]);

  const contractErrorItems = useMemo(
    () =>
      structuralValidItems
        .filter((item) => Boolean(contractChecks[item.index]?.error))
        .map((item) => ({
          index: item.index,
          message: contractChecks[item.index]?.error || '',
        })),
    [structuralValidItems, contractChecks]
  );

  const totalInvalidCount = structuralInvalidItems.length + contractErrorItems.length;
  const isSingleValid = structuralValidItems.length === 1 && structuralInvalidItems.length === 0;
  const singleDefaultName = isSingleValid ? structuralValidItems[0].profile?.name || '' : '';
  const effectiveSingleName = nameDraft !== null ? nameDraft : singleDefaultName;

  const validProfiles = useMemo(
    () => structuralValidItems.map((item) => item.profile!),
    [structuralValidItems]
  );

  const anyHasPassword = useMemo(
    () => structuralValidItems.some((item) => item.hasPassword),
    [structuralValidItems]
  );

  const probePlan = useMemo(
    () =>
      resolveTrafficProfileImportPlan({
        profiles: validProfiles,
        existingProfiles,
        lockedProfileIds,
        conflictPolicy,
        passwordMode,
        singleNameOverride: isSingleValid ? effectiveSingleName : undefined,
        locale,
      }),
    [
      validProfiles,
      existingProfiles,
      lockedProfileIds,
      conflictPolicy,
      passwordMode,
      isSingleValid,
      effectiveSingleName,
      locale,
    ]
  );

  const effectiveConflictPolicy: TrafficProfileConflictPolicy =
    probePlan.customConflictCount === 0 && conflictPolicy === 'update_existing'
      ? 'rename_copy'
      : conflictPolicy;

  const importPlan = useMemo(
    () =>
      effectiveConflictPolicy === conflictPolicy
        ? probePlan
        : resolveTrafficProfileImportPlan({
            profiles: validProfiles,
            existingProfiles,
            lockedProfileIds,
            conflictPolicy: effectiveConflictPolicy,
            passwordMode,
            singleNameOverride: isSingleValid ? effectiveSingleName : undefined,
            locale,
          }),
    [
      effectiveConflictPolicy,
      conflictPolicy,
      probePlan,
      validProfiles,
      existingProfiles,
      lockedProfileIds,
      passwordMode,
      isSingleValid,
      effectiveSingleName,
      locale,
    ]
  );

  const isSubmitting = submittingMode !== 'none';
  const isDirty =
    rawText.trim().length > 0 ||
    nameDraft !== null ||
    passwordMode !== 'keep' ||
    conflictPolicy !== 'update_existing';
  const closeGuard = useDirtyCloseGuard({
    isDirty,
    busy: isSubmitting,
    onClose: () => onOpenChange(false),
  });
  const canSubmit =
    !isSubmitting &&
    !validating &&
    !parsedResult.empty &&
    parsedResult.syntaxError === null &&
    structuralValidItems.length > 0 &&
    totalInvalidCount === 0 &&
    (!isSingleValid || Boolean(effectiveSingleName.trim()));

  const singlePlannedAction = isSingleValid ? importPlan.items[0]?.action : undefined;

  function formatStructuralItemError(item: ParsedTrafficProfileTransferItem): string {
    if (item.errorCode === 'not_object') {
      return t('tp.import_err_not_object');
    }
    if (item.errorCode === 'invalid_ja3') {
      return t('tp.import_err_invalid_ja3', { code: item.ja3ErrorCode || 'custom' });
    }
    return t('tp.import_err_missing_spec');
  }

  async function handlePasteFromClipboard() {
    setClipboardHint('');
    let clip: string | null = null;
    try {
      clip = await readClipboardText();
    } catch {
      clip = null;
    }
    if (clip === null) {
      const msg = t('tp.import_paste_failed');
      setClipboardHint(msg);
      pushToast(msg, 'error');
      return;
    }
    if (clip.trim()) {
      setNameDraft(null);
      setRawText(clip);
      setSubmitError('');
    } else {
      const msg = t('tp.import_paste_empty');
      setClipboardHint(msg);
      pushToast(msg, 'info');
    }
  }

  async function handleImport(openGeneratorAfter: boolean) {
    if (!canSubmit) return;
    setSubmitError('');
    setSubmittingMode(openGeneratorAfter ? 'generator' : 'import');

    const created: TrafficProfile[] = [];
    const updated: TrafficProfile[] = [];
    const skipped: TrafficProfile[] = [];
    const summaryItems: ImportTrafficProfileResultSummary['items'] = [];

    try {
      for (const planItem of importPlan.items) {
        if (planItem.action === 'skip' && planItem.existingProfile) {
          skipped.push(planItem.existingProfile);
          summaryItems.push({ action: 'skipped', profile: planItem.existingProfile });
          continue;
        }

        if (planItem.action === 'update' && planItem.existingProfile) {
          const updateRes = await api.updateTrafficProfile(
            planItem.existingProfile.id,
            planItem.payload
          );
          let saved = updateRes.traffic_profile;
          if (planItem.rotatePasswordAfterUpdate) {
            const rotatedRes = await api.updateTrafficProfilePassword(saved.id, { rotate: true });
            saved = rotatedRes.traffic_profile;
          }
          updated.push(saved);
          summaryItems.push({ action: 'updated', profile: saved });
          continue;
        }

        const createRes = await api.createTrafficProfile(planItem.payload);
        created.push(createRes.traffic_profile);
        summaryItems.push({ action: 'created', profile: createRes.traffic_profile });
      }

      onOpenChange(false);
      await onImported(
        { items: summaryItems, created, updated, skipped },
        { openGenerator: openGeneratorAfter }
      );
    } catch (err) {
      setSubmitError(formatErrorHint(err));
    } finally {
      setSubmittingMode('none');
    }
  }

  return (
    <>
      <Dialog open={open} onOpenChange={closeGuard.handleOpenChange}>
        <DialogContent
          className="flex max-h-[86vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl"
          data-testid="tp-import-modal"
        >
          <DialogHeader className="shrink-0 border-b border-border px-6 py-4">
            <DialogTitle className="flex items-center gap-2 pe-8">
              <HugeiconsIcon
                icon={VenetianMaskIcon}
                strokeWidth={2}
                className="size-4 text-primary"
              />
              <span>{t('tp.import_modal_title')}</span>
            </DialogTitle>
            <DialogDescription>{t('tp.import_modal_subtitle')}</DialogDescription>
          </DialogHeader>

          {submitError && (
            <Alert
              variant="destructive"
              className="mx-6 mt-3 w-auto shrink-0"
              data-testid="tp-import-error"
            >
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{submitError}</AlertDescription>
            </Alert>
          )}

          <ScrollArea className="min-h-0 flex-1" viewportClassName="px-6 py-4" padContent={false}>
            <div className="flex flex-col gap-6">
              <FieldGroup>
                <Field>
                  <div className="flex items-center justify-between gap-2">
                    <FieldLabel htmlFor="tp-import-json-textarea">
                      {t('tp.import_input_label')}
                    </FieldLabel>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      data-testid="tp-import-paste-btn"
                      onClick={() => void handlePasteFromClipboard()}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('tp.import_paste_clipboard')}
                    </Button>
                  </div>
                  <Textarea
                    id="tp-import-json-textarea"
                    rows={8}
                    data-testid="tp-import-textarea"
                    value={rawText}
                    onChange={(e) => {
                      setRawText(e.target.value);
                      setNameDraft(null);
                      if (submitError) setSubmitError('');
                      if (clipboardHint) setClipboardHint('');
                    }}
                    placeholder={t('tp.import_input_placeholder')}
                    className="field-sizing-fixed h-44 max-h-60 min-h-32 resize-y overflow-y-auto font-mono text-xs leading-relaxed"
                  />
                  {clipboardHint && (
                    <p
                      role="status"
                      data-testid="tp-import-clipboard-hint"
                      className="text-2xs leading-relaxed text-status-warn"
                    >
                      {clipboardHint}
                    </p>
                  )}
                </Field>
              </FieldGroup>

              {showValidatingSpinner && (
                <div className="flex items-center gap-2 text-xs text-muted-foreground">
                  <Spinner className="size-4 text-primary" />
                  <span>{t('tp.import_validating')}</span>
                </div>
              )}

              {parsedResult.syntaxError !== null && (
                <Alert variant="destructive" data-testid="tp-import-syntax-error">
                  <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                  <AlertDescription>
                    {t('tp.import_syntax_error', { error: parsedResult.syntaxError })}
                  </AlertDescription>
                </Alert>
              )}

              {!parsedResult.empty &&
                parsedResult.syntaxError === null &&
                parsedResult.items.length === 0 && (
                  <Alert data-testid="tp-import-empty-detect">
                    <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                    <AlertDescription>{t('tp.import_empty_array')}</AlertDescription>
                  </Alert>
                )}

              {(structuralInvalidItems.length > 0 || contractErrorItems.length > 0) && (
                <div className="flex flex-col gap-2" data-testid="tp-import-invalid-list">
                  {structuralInvalidItems.map((item) => (
                    <Alert key={`struct-${item.index}`} variant="destructive">
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>
                        <span className="font-medium">
                          {t('tp.import_invalid_item_title', { index: item.index + 1 })}:{' '}
                        </span>
                        <span className="font-mono text-xs">{formatStructuralItemError(item)}</span>
                      </AlertDescription>
                    </Alert>
                  ))}
                  {contractErrorItems.map((item) => (
                    <Alert key={`contract-${item.index}`} variant="destructive">
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>
                        <span className="font-medium">
                          {t('tp.import_invalid_item_title', { index: item.index + 1 })}:{' '}
                        </span>
                        <span className="font-mono text-xs">{item.message}</span>
                      </AlertDescription>
                    </Alert>
                  ))}
                </div>
              )}

              {structuralValidItems.length > 0 && (
                <div className="flex flex-col gap-3" data-testid="tp-import-preview-section">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-medium text-foreground">
                      {structuralValidItems.length === 1
                        ? t('tp.import_preview_single')
                        : t('tp.import_preview_many', { count: structuralValidItems.length })}
                    </span>
                    {totalInvalidCount > 0 && (
                      <span className="rounded-sm bg-destructive/15 px-2 py-1 text-2xs font-medium text-destructive">
                        {t('tp.import_preview_invalid_badge', { count: totalInvalidCount })}
                      </span>
                    )}
                  </div>

                  <HairlineList className="overflow-hidden rounded-xl border border-border/80 bg-muted/15">
                    {structuralValidItems.map((item, validIdx) => {
                      const p = item.profile!;
                      const planItem = importPlan.items[validIdx];
                      const contractHash = contractChecks[item.index]?.hash || item.sourceHash;
                      const keepsPassword = item.hasPassword && passwordMode === 'keep';

                      return (
                        <HairlineListItem
                          key={item.index}
                          className="flex flex-col gap-1 px-3 py-2 text-xs"
                          data-testid={`tp-import-preview-item-${item.index}`}
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex min-w-0 items-center gap-2">
                              <span className="shrink-0 rounded-sm bg-primary/10 px-1 py-0 font-mono text-3xs leading-4 font-semibold text-primary">
                                {item.protocol === 'dubbo'
                                  ? 'DUBBO'
                                  : item.protocol === 'ws'
                                    ? 'WS'
                                    : p.request.method}
                              </span>
                              <TruncatedTooltip
                                className="font-medium text-foreground"
                                content={planItem?.targetName || p.name}
                              >
                                {planItem?.targetName || p.name}
                              </TruncatedTooltip>
                            </div>

                            <div className="flex flex-wrap items-center gap-1">
                              <span className="rounded-sm bg-muted px-2 py-0 text-3xs leading-4 text-muted-foreground">
                                {keepsPassword
                                  ? t('tp.import_password_included_badge')
                                  : t('tp.import_password_auto_badge')}
                              </span>
                              {planItem && planItem.action !== 'create' && (
                                <span
                                  className="rounded-sm bg-status-warn/15 px-2 py-0 text-3xs leading-4 font-medium text-status-warn"
                                  data-testid={`tp-import-conflict-badge-${item.index}`}
                                >
                                  {planItem.action === 'update'
                                    ? t('tp.import_conflict_badge_update')
                                    : planItem.action === 'rename'
                                      ? t('tp.import_conflict_badge_rename', {
                                          target: planItem.targetName,
                                        })
                                      : t('tp.import_conflict_badge_skip')}
                                </span>
                              )}
                            </div>
                          </div>

                          {p.description && (
                            <TruncatedTooltip
                              className="text-2xs text-muted-foreground"
                              content={p.description}
                            >
                              {p.description}
                            </TruncatedTooltip>
                          )}

                          <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
                            <span className="text-foreground">
                              {item.protocol === 'dubbo'
                                ? t('tp.dubbo_card_summary')
                                : `${p.request.carrier.type}/${p.request.encoding} → ${p.response.carrier.type}/${p.response.encoding}`}
                            </span>
                            {contractHash && <span>#{shortContractHash(contractHash)}</span>}
                            {p.tls_fingerprint && <span>TLS: {p.tls_fingerprint}</span>}
                          </div>
                        </HairlineListItem>
                      );
                    })}
                  </HairlineList>
                </div>
              )}

              {structuralValidItems.length > 0 && (
                <FieldGroup>
                  {isSingleValid && (
                    <Field>
                      <FieldLabel htmlFor="tp-import-name-input">{t('tp.profile_name')}</FieldLabel>
                      <Input
                        id="tp-import-name-input"
                        size="sm"
                        data-testid="tp-import-name-input"
                        value={effectiveSingleName}
                        onChange={(e) => setNameDraft(e.target.value)}
                      />
                    </Field>
                  )}

                  {(anyHasPassword || passwordMode !== 'keep') && (
                    <Field>
                      <FieldLabel htmlFor="tp-import-password-mode">
                        {t('tp.import_password_mode_label')}
                      </FieldLabel>
                      <NativeSelect
                        id="tp-import-password-mode"
                        size="sm"
                        className="w-full"
                        data-testid="tp-import-password-mode"
                        value={passwordMode}
                        onChange={(e) =>
                          setPasswordMode(e.target.value as TrafficProfilePasswordMode)
                        }
                      >
                        <NativeSelectOption value="keep">
                          {t('tp.import_password_keep')}
                        </NativeSelectOption>
                        <NativeSelectOption value="regenerate">
                          {t('tp.import_password_regenerate')}
                        </NativeSelectOption>
                      </NativeSelect>
                    </Field>
                  )}

                  {importPlan.conflictCount > 0 && (
                    <Field>
                      <FieldLabel htmlFor="tp-import-conflict-policy">
                        {t('tp.import_conflict_label', { count: importPlan.conflictCount })}
                      </FieldLabel>
                      <NativeSelect
                        id="tp-import-conflict-policy"
                        size="sm"
                        className="w-full"
                        data-testid="tp-import-conflict-policy"
                        value={effectiveConflictPolicy}
                        onChange={(e) =>
                          setConflictPolicy(e.target.value as TrafficProfileConflictPolicy)
                        }
                      >
                        {importPlan.customConflictCount > 0 && (
                          <NativeSelectOption value="update_existing">
                            {t('tp.import_conflict_update')}
                          </NativeSelectOption>
                        )}
                        <NativeSelectOption value="rename_copy">
                          {t('tp.import_conflict_rename')}
                        </NativeSelectOption>
                        <NativeSelectOption value="skip_existing">
                          {t('tp.import_conflict_skip')}
                        </NativeSelectOption>
                      </NativeSelect>
                    </Field>
                  )}
                </FieldGroup>
              )}
            </div>
          </ScrollArea>

          <DialogFooter className="shrink-0 border-t border-border px-6 py-4">
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={isSubmitting}
              onClick={closeGuard.requestClose}
            >
              {t('common.cancel')}
            </Button>
            {isSingleValid && allowOpenGenerator && singlePlannedAction !== 'skip' ? (
              <>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={!canSubmit}
                  data-testid="tp-import-submit-btn"
                  onClick={() => void handleImport(false)}
                >
                  {showSubmitSpinner === 'import' ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {t('tp.import_submit_single')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  disabled={!canSubmit}
                  data-testid="tp-import-submit-generator-btn"
                  onClick={() => void handleImport(true)}
                >
                  {showSubmitSpinner === 'generator' && <Spinner data-icon="inline-start" />}
                  {t('tp.import_submit_open_generator')}
                  <HugeiconsIcon icon={ArrowUpRight01Icon} strokeWidth={2} data-icon="inline-end" />
                </Button>
              </>
            ) : (
              <Button
                type="button"
                size="sm"
                disabled={!canSubmit}
                data-testid="tp-import-submit-btn"
                onClick={() => void handleImport(false)}
              >
                {showSubmitSpinner === 'import' ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {isSingleValid
                  ? t('tp.import_submit_single')
                  : t('tp.import_submit_many', { count: structuralValidItems.length })}
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <UnsavedChangesDialog
        open={closeGuard.confirmOpen}
        onOpenChange={closeGuard.setConfirmOpen}
        onConfirmDiscard={closeGuard.confirmDiscard}
        contentTestId="tp-import-unsaved-modal"
        keepTestId="tp-import-unsaved-keep-btn"
        discardTestId="tp-import-unsaved-discard-btn"
      />
    </>
  );
};
