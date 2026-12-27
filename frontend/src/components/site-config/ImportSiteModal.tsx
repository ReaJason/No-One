import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  ArrowUpRight01Icon,
  Copy01Icon,
  Download01Icon,
  Link01Icon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { ProxyUrlField } from '@/components/site-config/ProxyUrlField';
import { RuntimeIcon } from '@/components/sites/RuntimeIcon';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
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
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { flattenGroupOptions } from '@/lib/site/siteGroups';
import { shortContractHash } from '@/lib/traffic/trafficProfile';
import {
  DEFAULT_GROUP_ID,
  type ImportSiteShareResponse,
  type ParseSiteShareLinksResponse,
  type Site,
  type SiteGroup,
  type SiteShareConflictPolicy,
  type SiteShareProxyMode,
} from '@/types';

export interface ImportSiteModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  groups: SiteGroup[];
  defaultGroupId?: string | null;
  onManageProxyPresets?: () => void;
  onImported: (
    result: ImportSiteShareResponse,
    options: { enterSite?: Site }
  ) => Promise<void> | void;
}

const HAS_SHARE_PREFIX_RE = /noone:\/\//i;

export const ImportSiteModal: React.FC<ImportSiteModalProps> = ({
  open,
  onOpenChange,
  groups,
  defaultGroupId,
  onManageProxyPresets,
  onImported,
}) => {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');

  const [rawText, setRawText] = useState('');
  const [parseResult, setParseResult] = useState<ParseSiteShareLinksResponse | null>(null);
  const [parsing, setParsing] = useState(false);
  const [parseError, setParseError] = useState('');
  const [submitError, setSubmitError] = useState('');

  const [nameOverride, setNameOverride] = useState('');
  const [nameTouched, setNameTouched] = useState(false);
  const [groupId, setGroupId] = useState<string>(defaultGroupId || DEFAULT_GROUP_ID);
  const [preserveGroupPath, setPreserveGroupPath] = useState(false);
  const [proxyMode, setProxyMode] = useState<SiteShareProxyMode>('keep');
  const [overrideProxyUrl, setOverrideProxyUrl] = useState('');
  const [conflictPolicy, setConflictPolicy] = useState<SiteShareConflictPolicy>('update_existing');
  const [submittingMode, setSubmittingMode] = useState<'none' | 'import' | 'enter'>('none');

  const showParsingSpinner = useDelayedLoading(parsing);
  const showSubmitSpinner = useDelayedAction(submittingMode, 'none');
  const parseSeqRef = useRef(0);

  const groupOptions = useMemo(() => {
    const opts = flattenGroupOptions(groups, {
      includeDefault: true,
      defaultLabel: defaultGroupLabel,
    });
    if (opts.length > 0) return opts;
    return [{ id: DEFAULT_GROUP_ID, pathLabel: defaultGroupLabel }];
  }, [groups, defaultGroupLabel]);

  useEffect(() => {
    if (!open) {
      parseSeqRef.current++;
      setRawText('');
      setParseResult(null);
      setParsing(false);
      setParseError('');
      setSubmitError('');
      setNameOverride('');
      setNameTouched(false);
      setPreserveGroupPath(false);
      setProxyMode('keep');
      setOverrideProxyUrl('');
      setConflictPolicy('update_existing');
      setSubmittingMode('none');
      return;
    }
    setGroupId(defaultGroupId || DEFAULT_GROUP_ID);
  }, [open, defaultGroupId]);

  useEffect(() => {
    if (!open) return;
    const trimmed = rawText.trim();
    if (!trimmed || !HAS_SHARE_PREFIX_RE.test(trimmed)) {
      parseSeqRef.current++;
      setParseResult(null);
      setParsing(false);
      setParseError('');
      return;
    }

    const seq = ++parseSeqRef.current;
    const controller = new AbortController();
    setParsing(true);
    setParseError('');

    const timer = window.setTimeout(() => {
      api
        .parseSiteShareLinks({ raw_text: trimmed }, controller.signal)
        .then((res) => {
          if (seq !== parseSeqRef.current) return;
          setParseResult(res);
          setParsing(false);
          const validItems = res.items.filter((item) => item.valid && item.payload);
          if (validItems.length === 1 && !nameTouched) {
            setNameOverride(validItems[0].payload?.name || '');
          }
        })
        .catch((err) => {
          if (controller.signal.aborted || seq !== parseSeqRef.current) return;
          setParsing(false);
          setParseResult(null);
          setParseError(formatErrorHint(err));
        });
    }, 120);

    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [open, rawText, nameTouched]);

  const validItems = useMemo(
    () => (parseResult?.items || []).filter((item) => item.valid && Boolean(item.payload)),
    [parseResult]
  );
  const invalidItems = useMemo(
    () => (parseResult?.items || []).filter((item) => !item.valid),
    [parseResult]
  );

  const isSingleValid = validItems.length === 1 && invalidItems.length === 0;
  const hasAnyProxyInLinks = useMemo(() => validItems.some((item) => item.has_proxy), [validItems]);
  const anyClearsSiteProxy = useMemo(
    () => validItems.some((item) => item.clears_site_proxy),
    [validItems]
  );
  const firstLoopbackProxy = useMemo(
    () =>
      validItems.find((item) => item.is_loopback_proxy && item.payload?.proxy_url)?.payload
        ?.proxy_url || '',
    [validItems]
  );
  const sourceGroupPathsSummary = useMemo(() => {
    const unique = new Set<string>();
    for (const item of validItems) {
      const gp = item.payload?.group_path;
      if (gp && gp.length > 0) {
        unique.add(gp.join(' / '));
      }
    }
    return Array.from(unique);
  }, [validItems]);

  const conflictCount = parseResult?.conflict_count ?? 0;
  const isSubmitting = submittingMode !== 'none';
  const initialGroupId = defaultGroupId || DEFAULT_GROUP_ID;
  const isDirty =
    rawText.trim().length > 0 ||
    nameTouched ||
    groupId !== initialGroupId ||
    preserveGroupPath ||
    proxyMode !== 'keep' ||
    overrideProxyUrl.trim().length > 0 ||
    conflictPolicy !== 'update_existing';
  const closeGuard = useDirtyCloseGuard({
    isDirty,
    busy: isSubmitting,
    onClose: () => onOpenChange(false),
  });
  const canSubmit =
    !isSubmitting &&
    !parsing &&
    validItems.length > 0 &&
    invalidItems.length === 0 &&
    (!isSingleValid || Boolean(nameOverride.trim())) &&
    (proxyMode !== 'override' || Boolean(overrideProxyUrl.trim()));

  async function handlePasteFromClipboard() {
    const clip = await readClipboardText();
    if (clip === null) {
      pushToast(t('import_site.paste_failed'), 'info');
      return;
    }
    if (clip.trim()) {
      setNameTouched(false);
      setRawText(clip);
      setSubmitError('');
    }
  }

  async function handleImport(enterAfter: boolean) {
    if (!canSubmit) return;
    setSubmitError('');
    setSubmittingMode(enterAfter ? 'enter' : 'import');
    try {
      const res = await api.importSiteShareLinks({
        raw_text: rawText,
        group_id: groupId,
        preserve_group_path: preserveGroupPath,
        conflict_policy: conflictPolicy,
        proxy_mode: proxyMode,
        ...(proxyMode === 'override' ? { override_proxy_url: overrideProxyUrl.trim() } : {}),
        ...(isSingleValid && nameOverride.trim() ? { name_override: nameOverride.trim() } : {}),
      });
      const primarySite = res.items[0]?.site || res.created[0] || res.updated[0] || res.skipped[0];
      onOpenChange(false);
      await onImported(res, { enterSite: enterAfter ? primarySite : undefined });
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
          data-testid="import-site-modal"
        >
          <DialogHeader className="shrink-0 border-b border-border px-6 py-4">
            <DialogTitle className="flex items-center gap-2 pe-8">
              <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-4 text-primary" />
              <span>{t('import_site.title')}</span>
            </DialogTitle>
            <DialogDescription>{t('import_site.subtitle')}</DialogDescription>
          </DialogHeader>

          {(submitError || parseError) && (
            <Alert
              variant="destructive"
              className="mx-6 mt-3 w-auto shrink-0"
              data-testid="import-site-error"
            >
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{submitError || parseError}</AlertDescription>
            </Alert>
          )}

          <ScrollArea className="min-h-0 flex-1" viewportClassName="px-6 py-4" padContent={false}>
            <div className="flex flex-col gap-6">
              <FieldGroup>
                <Field>
                  <div className="flex items-center justify-between gap-2">
                    <FieldLabel htmlFor="import-site-links-textarea">
                      {t('import_site.input_label')}
                    </FieldLabel>
                    <Button
                      type="button"
                      size="xs"
                      variant="ghost"
                      data-testid="import-site-paste-btn"
                      onClick={() => void handlePasteFromClipboard()}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('import_site.paste_clipboard')}
                    </Button>
                  </div>
                  <Textarea
                    id="import-site-links-textarea"
                    rows={4}
                    data-testid="import-site-textarea"
                    value={rawText}
                    onChange={(e) => {
                      setRawText(e.target.value);
                      setNameTouched(false);
                      if (submitError) setSubmitError('');
                    }}
                    placeholder={t('import_site.input_placeholder')}
                    className="min-h-24 resize-y font-mono text-xs leading-relaxed"
                  />
                </Field>
              </FieldGroup>

              {showParsingSpinner && (
                <div className="flex items-center gap-2 text-xs text-muted-foreground">
                  <Spinner className="size-4 text-primary" />
                  <span>{t('import_site.parsing')}</span>
                </div>
              )}

              {!parsing &&
                rawText.trim() !== '' &&
                (!parseResult || parseResult.total_count === 0) && (
                  <Alert data-testid="import-site-empty-detect">
                    <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                    <AlertDescription>{t('import_site.no_links_detected')}</AlertDescription>
                  </Alert>
                )}

              {invalidItems.length > 0 && (
                <div className="flex flex-col gap-2" data-testid="import-site-invalid-list">
                  {invalidItems.map((item) => (
                    <Alert key={item.index} variant="destructive">
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>
                        <span className="font-medium">
                          {t('import_site.invalid_item_title', { index: item.index + 1 })}:{' '}
                        </span>
                        <span className="font-mono text-xs">{item.error_message}</span>
                      </AlertDescription>
                    </Alert>
                  ))}
                </div>
              )}

              {validItems.length > 0 && (
                <div className="flex flex-col gap-3" data-testid="import-site-preview-section">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs font-medium text-foreground">
                      {validItems.length === 1
                        ? t('import_site.preview_header_single')
                        : t('import_site.preview_header_many', { valid: validItems.length })}
                    </span>
                    {invalidItems.length > 0 && (
                      <span className="rounded-sm bg-destructive/15 px-2 py-1 text-2xs font-medium text-destructive">
                        {t('import_site.preview_invalid_badge', { count: invalidItems.length })}
                      </span>
                    )}
                  </div>

                  <HairlineList className="overflow-hidden rounded-xl border border-border/80 bg-muted/15">
                    {validItems.map((item) => {
                      const p = item.payload!;
                      const rtMeta = getRuntimeMeta(p.runtime, t);
                      const headerCount = Object.keys(p.custom_headers || {}).length;
                      const queryCount = Object.keys(p.custom_query_params || {}).length;
                      return (
                        <HairlineListItem
                          key={item.index}
                          className="flex flex-col gap-1 px-3 py-2 text-xs"
                          data-testid={`import-preview-item-${item.index}`}
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex min-w-0 items-center gap-2">
                              <RuntimeIcon runtime={p.runtime} />
                              <span className="truncate font-medium text-foreground">{p.name}</span>
                              <span className="text-2xs text-muted-foreground">{rtMeta.label}</span>
                            </div>
                            <div className="flex flex-wrap items-center gap-1">
                              {item.clears_site_proxy && (
                                <span
                                  className="rounded-sm bg-status-warn/15 px-2 py-0 text-3xs leading-4 font-medium text-status-warn"
                                  data-testid={`import-clears-site-proxy-badge-${item.index}`}
                                >
                                  {t('import_site.clears_site_proxy_badge')}
                                </span>
                              )}
                              {item.conflict_site && (
                                <span
                                  className="rounded-sm bg-status-warn/15 px-2 py-0 text-3xs leading-4 font-medium text-status-warn"
                                  data-testid={`import-conflict-badge-${item.index}`}
                                >
                                  {item.conflict_site.same_credential
                                    ? t('import_site.conflict_badge_same')
                                    : t('import_site.conflict_badge_diff', {
                                        name: item.conflict_site.name,
                                      })}
                                </span>
                              )}
                              {p.group_path && p.group_path.length > 0 && (
                                <span className="rounded-sm bg-muted px-2 py-0 text-3xs leading-4 text-muted-foreground">
                                  {t('import_site.source_group_badge', {
                                    path: p.group_path.join(' / '),
                                  })}
                                </span>
                              )}
                            </div>
                          </div>

                          <TruncatedTooltip
                            className="font-mono text-2xs text-muted-foreground"
                            content={p.endpoint}
                          >
                            {p.endpoint}
                          </TruncatedTooltip>

                          <div className="flex flex-wrap items-center gap-2 text-2xs text-muted-foreground">
                            <span className="font-mono text-foreground">
                              {item.traffic_profile_name || p.traffic_profile.name}
                              {item.contract_hash
                                ? ` · #${shortContractHash(item.contract_hash)}`
                                : ''}
                            </span>
                            {headerCount > 0 && (
                              <span className="font-mono text-primary">
                                {t('import_site.headers_count', { count: headerCount })}
                              </span>
                            )}
                            {queryCount > 0 && (
                              <span className="font-mono text-primary">
                                {t('import_site.query_count', { count: queryCount })}
                              </span>
                            )}
                            {p.proxy_url && <span className="font-mono">{p.proxy_url}</span>}
                          </div>
                        </HairlineListItem>
                      );
                    })}
                  </HairlineList>
                </div>
              )}

              {validItems.length > 0 && (
                <FieldGroup>
                  {isSingleValid && (
                    <Field>
                      <FieldLabel htmlFor="import-site-name-input">
                        {t('import_site.name_label')}
                      </FieldLabel>
                      <Input
                        id="import-site-name-input"
                        size="sm"
                        data-testid="import-site-name-input"
                        value={nameOverride}
                        onChange={(e) => {
                          setNameTouched(true);
                          setNameOverride(e.target.value);
                        }}
                      />
                    </Field>
                  )}

                  <Field>
                    <FieldLabel htmlFor="import-site-group-select">
                      {t('import_site.group_label')}
                    </FieldLabel>
                    <NativeSelect
                      id="import-site-group-select"
                      size="sm"
                      className="w-full"
                      data-testid="import-site-group-select"
                      value={groupId}
                      disabled={preserveGroupPath && sourceGroupPathsSummary.length > 0}
                      onChange={(e) => setGroupId(e.target.value)}
                    >
                      {groupOptions.map((opt) => (
                        <NativeSelectOption key={opt.id} value={opt.id}>
                          {opt.pathLabel}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                  </Field>

                  {sourceGroupPathsSummary.length > 0 && (
                    <Field orientation="horizontal">
                      <Checkbox
                        id="import-preserve-group-checkbox"
                        data-testid="import-preserve-group-checkbox"
                        checked={preserveGroupPath}
                        onCheckedChange={(checked) => setPreserveGroupPath(checked)}
                      />
                      <FieldLabel htmlFor="import-preserve-group-checkbox" className="font-normal">
                        {sourceGroupPathsSummary.length <= 2
                          ? t('import_site.preserve_group_path', {
                              paths: sourceGroupPathsSummary.join(', '),
                            })
                          : t('import_site.preserve_group_path_generic')}
                      </FieldLabel>
                    </Field>
                  )}

                  {(hasAnyProxyInLinks || proxyMode !== 'keep') && (
                    <Field>
                      <FieldLabel htmlFor="import-site-proxy-mode">
                        {t('import_site.proxy_mode_label')}
                      </FieldLabel>
                      <NativeSelect
                        id="import-site-proxy-mode"
                        size="sm"
                        className="w-full"
                        data-testid="import-site-proxy-mode"
                        value={proxyMode}
                        onChange={(e) => setProxyMode(e.target.value as SiteShareProxyMode)}
                      >
                        <NativeSelectOption value="keep">
                          {t('import_site.proxy_keep')}
                        </NativeSelectOption>
                        <NativeSelectOption value="clear">
                          {t('import_site.proxy_clear')}
                        </NativeSelectOption>
                        <NativeSelectOption value="override">
                          {t('import_site.proxy_override')}
                        </NativeSelectOption>
                      </NativeSelect>
                      {firstLoopbackProxy && proxyMode === 'keep' && (
                        <FieldDescription className="text-status-warn">
                          {t('import_site.loopback_proxy_notice', { proxy: firstLoopbackProxy })}
                        </FieldDescription>
                      )}
                    </Field>
                  )}

                  {proxyMode === 'override' && (
                    <ProxyUrlField
                      inputId="import-site-override-proxy"
                      value={overrideProxyUrl}
                      onChange={setOverrideProxyUrl}
                      onManagePresets={onManageProxyPresets}
                    />
                  )}

                  {anyClearsSiteProxy && conflictPolicy === 'update_existing' && (
                    <Alert data-testid="import-clears-site-proxy-notice">
                      <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
                      <AlertDescription>
                        {t('import_site.clears_site_proxy_notice')}
                      </AlertDescription>
                    </Alert>
                  )}

                  {conflictCount > 0 && (
                    <Field>
                      <FieldLabel htmlFor="import-site-conflict-policy">
                        {t('import_site.conflict_label', { count: conflictCount })}
                      </FieldLabel>
                      <NativeSelect
                        id="import-site-conflict-policy"
                        size="sm"
                        className="w-full"
                        data-testid="import-site-conflict-policy"
                        value={conflictPolicy}
                        onChange={(e) =>
                          setConflictPolicy(e.target.value as SiteShareConflictPolicy)
                        }
                      >
                        <NativeSelectOption value="update_existing">
                          {t('import_site.conflict_update')}
                        </NativeSelectOption>
                        <NativeSelectOption value="skip_existing">
                          {t('import_site.conflict_skip')}
                        </NativeSelectOption>
                        <NativeSelectOption value="create">
                          {t('import_site.conflict_create')}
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
            {isSingleValid ? (
              <>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  disabled={!canSubmit}
                  data-testid="import-site-submit-btn"
                  onClick={() => void handleImport(false)}
                >
                  {showSubmitSpinner === 'import' ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {t('import_site.submit_single')}
                </Button>
                <Button
                  type="button"
                  size="sm"
                  disabled={!canSubmit}
                  data-testid="import-site-submit-enter-btn"
                  onClick={() => void handleImport(true)}
                >
                  {showSubmitSpinner === 'enter' && <Spinner data-icon="inline-start" />}
                  {t('import_site.submit_and_enter')}
                  <HugeiconsIcon icon={ArrowUpRight01Icon} strokeWidth={2} data-icon="inline-end" />
                </Button>
              </>
            ) : (
              <Button
                type="button"
                size="sm"
                disabled={!canSubmit}
                data-testid="import-site-submit-btn"
                onClick={() => void handleImport(false)}
              >
                {showSubmitSpinner === 'import' ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                )}
                {t('import_site.submit_many', { count: validItems.length })}
              </Button>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <UnsavedChangesDialog
        open={closeGuard.confirmOpen}
        onOpenChange={closeGuard.setConfirmOpen}
        onConfirmDiscard={closeGuard.confirmDiscard}
        contentTestId="import-site-unsaved-modal"
        keepTestId="import-site-unsaved-keep-btn"
        discardTestId="import-site-unsaved-discard-btn"
      />
    </>
  );
};
