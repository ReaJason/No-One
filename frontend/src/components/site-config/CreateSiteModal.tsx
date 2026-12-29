import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArrowDown01Icon,
  ArrowRight01Icon,
  Download01Icon,
  Key01Icon,
  Link01Icon,
  TestTube01Icon,
  VenetianMaskIcon,
} from '@hugeicons/core-free-icons';

import { AdvancedOptionsFields } from '@/components/site-config/AdvancedOptionsAccordion';
import { ConnectionTestBar } from '@/components/site-config/ConnectionTestBar';
import { setPendingGeneratorHandoff } from '@/components/site-config/generatorHandoff';
import { SiteConfigConfirmDialogs } from '@/components/site-config/SiteConfigConfirmDialogs';
import {
  useSiteConfigController,
  type SiteConfigModalProps,
} from '@/components/site-config/useSiteConfigController';
import { api } from '@/api';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { useDelayedAction } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import {
  canNormalizeDubboEndpoint,
  endpointPlaceholderForProtocol,
  normalizeDubboEndpointUrl,
} from '@/lib/endpointUrl';
import { getRuntimeMeta, RUNTIME_ORDER } from '@/lib/runtimeMeta';
import {
  effectiveTrafficProtocol,
  isRawWebSocketComponent,
  isRuntimeWebSocketSupported,
  isTrafficProfileCompatibleWithProtocol,
  shortContractHash,
  trafficProtocolForEndpoint,
} from '@/lib/traffic/trafficProfile';

export const CreateSiteModal: React.FC<SiteConfigModalProps> = (props) => {
  const {
    open,
    onOpenChange,
    onOpenTrafficProfilesLibrary,
    onOpenProxyPresetsSettings,
    onOpenOpsecSettings,
    onOpenGenerator,
    onSwitchToImport,
    hideTrafficProfileSelector = false,
  } = props;
  const { t } = useI18n();
  const c = useSiteConfigController({ ...props, site: null });
  const showSavingSpinner = useDelayedAction(c.savingMode, 'none');

  const [submitAttempted, setSubmitAttempted] = useState(false);
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [selectorAutoRevealed, setSelectorAutoRevealed] = useState(false);
  const [opsecEnabled, setOpsecEnabled] = useState(false);
  const [opsecStatusLoaded, setOpsecStatusLoaded] = useState(false);
  const nameInputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!open) {
      setSubmitAttempted(false);
      setShowAdvanced(false);
      setSelectorAutoRevealed(false);
      setOpsecStatusLoaded(false);
      return;
    }
    let active = true;
    void api
      .getOpsecStatus()
      .then((status) => {
        if (!active) return;
        setOpsecEnabled(status.enabled);
        setOpsecStatusLoaded(true);
      })
      .catch(() => {
        if (active) setOpsecStatusLoaded(false);
      });
    const hasSuggestedGate =
      Object.keys(props.defaultConnectionPatch?.suggested_headers || {}).length > 0 ||
      Object.keys(props.defaultConnectionPatch?.suggested_query_params || {}).length > 0;
    if (hasSuggestedGate) {
      setShowAdvanced(true);
    }
    return () => {
      active = false;
    };
  }, [open, props.defaultConnectionPatch]);

  useEffect(() => {
    if (open && c.restoredShowAdvanced) {
      setShowAdvanced(true);
    }
  }, [open, c.restoredShowAdvanced]);

  useEffect(() => {
    if (open && hideTrafficProfileSelector && c.configurationError) {
      setSelectorAutoRevealed(true);
    }
  }, [open, hideTrafficProfileSelector, c.configurationError]);

  const { endpoint, trafficProfiles, selectedTrafficProfileID } = c;
  const rawWebSocketComponent =
    c.runtime === 'java' &&
    c.javaGenMode === 'advanced' &&
    isRawWebSocketComponent(c.javaOpts.component);
  const runtimeSupportsWs = isRuntimeWebSocketSupported(c.runtime);
  const desiredTrafficProtocol = trafficProtocolForEndpoint(endpoint, rawWebSocketComponent);
  const compatibleTrafficProfiles = trafficProfiles.filter((profile) => {
    const proto = effectiveTrafficProtocol(profile);
    if (!runtimeSupportsWs && proto === 'ws') return false;
    if (c.runtime !== 'java' && proto === 'dubbo') return false;
    return (
      profile.id === selectedTrafficProfileID ||
      isTrafficProfileCompatibleWithProtocol(profile, desiredTrafficProtocol)
    );
  });
  const hasHiddenWsProfiles =
    !runtimeSupportsWs && trafficProfiles.some((p) => effectiveTrafficProtocol(p) === 'ws');

  const selectedProfile = useMemo(
    () =>
      c.trafficProfiles.find((p) => p.id === c.selectedTrafficProfileID) ||
      c.parsedTrafficProfile ||
      null,
    [c.trafficProfiles, c.selectedTrafficProfileID, c.parsedTrafficProfile]
  );

  const showTrafficProfileSelector = !hideTrafficProfileSelector || selectorAutoRevealed;
  const disableNonJavaRuntime =
    hideTrafficProfileSelector && effectiveTrafficProtocol(selectedProfile) === 'dubbo';

  const runtimeMeta = getRuntimeMeta(c.runtime, t);
  const isSecureEndpoint = /^(https|wss):\/\//i.test(c.endpoint.trim());
  const showUnverifiedTLSHint = isSecureEndpoint && !c.tlsVerify && !c.caCertPem.trim();
  const showNameError = submitAttempted && !c.name.trim();
  const effectivePlaceholderProtocol =
    endpoint.trim() && desiredTrafficProtocol !== 'http'
      ? desiredTrafficProtocol
      : effectiveTrafficProtocol(selectedProfile);
  const endpointPlaceholder = endpointPlaceholderForProtocol(
    runtimeMeta.endpointPlaceholder,
    effectivePlaceholderProtocol
  );
  const normalizedDubboEndpoint = normalizeDubboEndpointUrl(c.endpoint);
  const showNormalizeDubboButton = canNormalizeDubboEndpoint(c.endpoint);

  const isDubboEndpoint = trafficProtocolForEndpoint(c.endpoint) === 'dubbo';
  const relayError = isDubboEndpoint ? '' : c.relayVarsError;

  const submitDisabled =
    c.isBusy ||
    Boolean(c.endpointError) ||
    Boolean(c.configurationError) ||
    Boolean(c.proxyError) ||
    c.hasKeyValueError ||
    Boolean(c.tlsJa3Error) ||
    Boolean(relayError) ||
    Boolean(c.trafficJsonError) ||
    c.trafficRawHttpError;
  let submitDisabledReason: string | undefined;
  if (c.endpointError) submitDisabledReason = c.endpointError;
  else if (c.configurationError) submitDisabledReason = c.configurationError;
  else if (c.proxyError) submitDisabledReason = c.proxyError;
  else if (c.hasKeyValueError) submitDisabledReason = t('modal.kv_empty_key_error');
  else if (c.tlsJa3Error) submitDisabledReason = c.tlsJa3Error;
  else if (relayError) submitDisabledReason = relayError;
  else if (c.trafficJsonError || c.trafficRawHttpError)
    submitDisabledReason = t('modal.traffic_json_invalid_tooltip');

  const testDisabled =
    !c.endpoint.trim() ||
    Boolean(c.endpointError) ||
    Boolean(c.configurationError) ||
    Boolean(c.proxyError) ||
    c.hasKeyValueError ||
    Boolean(c.tlsJa3Error) ||
    Boolean(relayError) ||
    c.isBusy ||
    Boolean(c.trafficJsonError) ||
    c.trafficRawHttpError;

  async function handleFormSubmit(enterAfter: boolean) {
    if (!c.name.trim()) {
      setSubmitAttempted(true);
      nameInputRef.current?.focus();
      return;
    }
    if (submitDisabled) return;
    await c.handleSubmit(enterAfter);
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (nextOpen) onOpenChange(true);
        else c.requestClose();
      }}
    >
      <DialogContent
        className="flex max-h-[86vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl"
        data-testid="create-site-modal"
      >
        <DialogHeader className="shrink-0 border-b border-border px-6 py-4">
          <div className="flex flex-wrap items-center justify-between gap-2 pe-8">
            <DialogTitle className="flex items-center gap-2">
              <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-4 text-primary" />
              <span>{t('create_site.title')}</span>
            </DialogTitle>
            {onSwitchToImport && (
              <Button
                type="button"
                size="xs"
                variant="ghost"
                data-testid="create-site-switch-import-btn"
                onClick={() => c.requestClose(onSwitchToImport)}
              >
                <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                {t('import_site.switch_from_create')}
              </Button>
            )}
          </div>
          <p className="text-xs text-muted-foreground">
            {hideTrafficProfileSelector
              ? selectedProfile?.name
                ? t('create_site.pair_subtitle', { profile: selectedProfile.name })
                : t('create_site.pair_subtitle_default')
              : t('create_site.subtitle')}
          </p>
        </DialogHeader>

        {c.error && (
          <Alert variant="destructive" className="mx-6 mt-3 w-auto shrink-0">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription>{c.error}</AlertDescription>
          </Alert>
        )}

        <form
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            void handleFormSubmit(false);
          }}
          className="flex min-h-0 flex-1 flex-col"
        >
          <ScrollArea className="min-h-0 flex-1" viewportClassName="px-6 py-4" padContent={false}>
            <div className="flex flex-col gap-6">
              {/* Runtime selection */}
              <FieldGroup className="gap-3">
                <Field>
                  <FieldLabel>{t('modal.runtime')}</FieldLabel>
                  <RadioGroup
                    value={c.runtime}
                    onValueChange={(val) => c.selectRuntimeForCreate(val)}
                    className="grid grid-cols-2 gap-2 sm:grid-cols-5"
                  >
                    {RUNTIME_ORDER.map((rt) => {
                      const meta = getRuntimeMeta(rt, t);
                      return (
                        <RadioOption
                          key={rt}
                          value={rt}
                          variant="card"
                          disabled={disableNonJavaRuntime && rt !== 'java'}
                          testId={`wizard-runtime-card-${rt}`}
                          label={meta.optionLabel}
                          className="p-3"
                        />
                      );
                    })}
                  </RadioGroup>
                </Field>
              </FieldGroup>

              {/* Profile + Target URL pairing */}
              <FieldGroup className="gap-3">
                {showTrafficProfileSelector && (
                  <Field>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <FieldLabel htmlFor="create-site-profile-select">
                        {t('create_site.profile_label')}
                      </FieldLabel>
                      <div className="flex flex-wrap items-center gap-2">
                        {onOpenGenerator && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            data-testid="create-site-open-generator-btn"
                            onClick={() =>
                              c.closeWithDraftStash(showAdvanced, () => {
                                setPendingGeneratorHandoff({
                                  runtime: c.runtime,
                                  profileId: c.selectedTrafficProfileID || undefined,
                                });
                                onOpenGenerator(c.selectedTrafficProfileID || undefined, c.runtime);
                              })
                            }
                          >
                            <HugeiconsIcon
                              icon={TestTube01Icon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('create_site.open_generator')}
                          </Button>
                        )}
                        {onOpenTrafficProfilesLibrary && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            data-testid="create-site-manage-profiles-btn"
                            onClick={() =>
                              c.closeWithDraftStash(showAdvanced, onOpenTrafficProfilesLibrary)
                            }
                          >
                            <HugeiconsIcon
                              icon={VenetianMaskIcon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('gen.manage_profiles')}
                          </Button>
                        )}
                      </div>
                    </div>
                    <NativeSelect
                      id="create-site-profile-select"
                      size="sm"
                      className="w-full"
                      data-testid="create-site-profile-select"
                      value={c.selectedTrafficProfileID}
                      onChange={(e) => {
                        const found =
                          c.trafficProfiles.find((p) => p.id === e.target.value) || null;
                        c.handleSelectTrafficProfile(found);
                      }}
                    >
                      {compatibleTrafficProfiles.length === 0 ? (
                        <NativeSelectOption value="">
                          {t('create_site.profile_empty')}
                        </NativeSelectOption>
                      ) : (
                        compatibleTrafficProfiles.map((p) => (
                          <NativeSelectOption key={p.id} value={p.id}>
                            {p.name} ({effectiveTrafficProtocol(p).toUpperCase()})
                          </NativeSelectOption>
                        ))
                      )}
                    </NativeSelect>
                    {selectedProfile && (
                      <div
                        className="flex min-h-7 flex-wrap items-center gap-x-3 gap-y-1 rounded-md border border-border/70 bg-muted/30 px-3 py-1 text-2xs"
                        data-testid="create-site-profile-summary"
                      >
                        <span className="font-mono text-muted-foreground">
                          {effectiveTrafficProtocol(selectedProfile) === 'dubbo'
                            ? t('tp.dubbo_card_summary')
                            : effectiveTrafficProtocol(selectedProfile) === 'ws'
                              ? `WS · Upgrade · ${selectedProfile.request.carrier.type} · ${selectedProfile.request.encoding}`
                              : `${selectedProfile.request.method} · ${selectedProfile.request.carrier.type} · ${selectedProfile.request.encoding}`}
                        </span>
                        {selectedProfile.hash && (
                          <span className="font-mono text-muted-foreground">
                            #{shortContractHash(selectedProfile.hash)}
                          </span>
                        )}
                        {selectedProfile.password && (
                          <span className="inline-flex min-w-0 items-center gap-1 font-mono text-foreground">
                            <HugeiconsIcon
                              icon={Key01Icon}
                              strokeWidth={2}
                              className="size-3 shrink-0 text-primary"
                            />
                            <code
                              data-testid="create-site-profile-password"
                              className="truncate select-text"
                            >
                              {selectedProfile.password}
                            </code>
                          </span>
                        )}
                      </div>
                    )}
                    {hasHiddenWsProfiles && (
                      <FieldDescription data-testid="create-site-php-ws-hint">
                        {t('gen.php_ws_unsupported_hint')}
                      </FieldDescription>
                    )}
                  </Field>
                )}

                <Field>
                  <FieldLabel htmlFor="create-site-endpoint-input">
                    {t('create_site.target_url')}
                  </FieldLabel>
                  <Input
                    id="create-site-endpoint-input"
                    size="sm"
                    data-testid="create-site-endpoint"
                    aria-invalid={Boolean(c.endpointError || c.configurationError) || undefined}
                    className="font-mono text-xs"
                    value={c.endpoint}
                    onChange={(e) => c.setEndpoint(e.target.value)}
                    placeholder={endpointPlaceholder}
                  />
                  {showNormalizeDubboButton && normalizedDubboEndpoint && (
                    <div>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        data-testid="create-site-endpoint-normalize"
                        onClick={() => c.setEndpoint(normalizedDubboEndpoint)}
                      >
                        {t('modal.endpoint_dubbo_normalize')}
                      </Button>
                    </div>
                  )}
                  {c.endpointError && (
                    <FieldError data-testid="create-site-endpoint-error">
                      {c.endpointError}
                    </FieldError>
                  )}
                  {!c.endpointError && c.configurationError && (
                    <FieldError data-testid="create-site-configuration-error">
                      {c.configurationError}
                    </FieldError>
                  )}
                  {showUnverifiedTLSHint && !c.endpointError && !c.configurationError && (
                    <FieldDescription
                      id="wizard-https-unverified-hint"
                      data-testid="wizard-https-unverified-hint"
                    >
                      {t('wizard.https_tls_unverified_hint')}
                    </FieldDescription>
                  )}
                </Field>

                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="create-site-name-input">{t('modal.site_name')}</FieldLabel>
                    <Input
                      id="create-site-name-input"
                      ref={nameInputRef}
                      size="sm"
                      data-testid="create-site-name"
                      aria-invalid={showNameError || undefined}
                      value={c.name}
                      onChange={(e) => c.setName(e.target.value)}
                      placeholder={runtimeMeta.namePlaceholder}
                      required
                    />
                    {showNameError && (
                      <FieldError data-testid="create-site-name-error">
                        {t('modal.name_required')}
                      </FieldError>
                    )}
                  </Field>

                  <Field>
                    <FieldLabel htmlFor="create-site-group-select">{t('modal.group')}</FieldLabel>
                    <NativeSelect
                      id="create-site-group-select"
                      size="sm"
                      className="w-full"
                      data-testid="create-site-group"
                      value={c.groupId}
                      onChange={(e) => c.setGroupId(e.target.value)}
                    >
                      {c.groupOptions.map((opt) => (
                        <NativeSelectOption key={opt.id} value={opt.id}>
                          {opt.pathLabel}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                  </Field>
                </div>
              </FieldGroup>

              {/* Inline connection test */}
              <div className="border-t border-border/70 pt-4">
                <ConnectionTestBar
                  state={c.testState}
                  runtimeLabel={runtimeMeta.label}
                  disabled={testDisabled}
                  allowCachedModeHint={false}
                  onTest={() => void c.handleTestConnection()}
                  onCancel={c.resetTestState}
                />
              </div>

              {c.runtime !== 'asp' && opsecStatusLoaded && opsecEnabled && (
                <div
                  data-testid="create-site-opsec-note"
                  className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-status-warn/40 bg-status-warn/8 px-3 py-2 text-2xs"
                >
                  <span className="min-w-0 flex-1 leading-relaxed text-muted-foreground">
                    {t('create_site.opsec_enabled_note')}
                  </span>
                  {onOpenOpsecSettings && (
                    <Button
                      type="button"
                      size="xs"
                      variant="link"
                      className="h-auto shrink-0 px-0 text-2xs"
                      data-testid="create-site-open-opsec-settings-btn"
                      onClick={() => c.closeWithDraftStash(showAdvanced, onOpenOpsecSettings)}
                    >
                      {t('create_site.open_opsec_settings')}
                    </Button>
                  )}
                </div>
              )}

              {/* Collapsible advanced options */}
              <div className="flex flex-col gap-3 border-t border-border/70 pt-4">
                <button
                  type="button"
                  className="flex cursor-pointer items-center justify-between gap-2 text-left text-xs font-medium text-muted-foreground transition-colors hover:text-foreground"
                  aria-expanded={showAdvanced}
                  data-testid="toggle-advanced-options-btn"
                  onClick={() => setShowAdvanced((v) => !v)}
                >
                  <span className="flex items-center gap-2">
                    <HugeiconsIcon
                      icon={showAdvanced ? ArrowDown01Icon : ArrowRight01Icon}
                      strokeWidth={2}
                      className="size-4 shrink-0"
                    />
                    <span>{t('wizard.advanced_options')}</span>
                  </span>
                  {c.advancedConfiguredCount > 0 && (
                    <span className="rounded-sm bg-primary/15 px-2 py-0 font-mono text-3xs text-primary">
                      {c.advancedConfiguredCount}
                    </span>
                  )}
                </button>
                {showAdvanced && (
                  <AdvancedOptionsFields
                    controller={c}
                    onOpenProxyPresetsSettings={
                      onOpenProxyPresetsSettings
                        ? () => c.requestClose(onOpenProxyPresetsSettings)
                        : undefined
                    }
                  />
                )}
              </div>
            </div>
          </ScrollArea>

          <DialogFooter className="shrink-0 border-t border-border bg-muted/20 px-6 py-3">
            <Button
              type="button"
              size="sm"
              variant="ghost"
              disabled={c.isBusy}
              onClick={() => c.requestClose()}
            >
              {t('common.cancel')}
            </Button>
            {c.testState.status === 'ok' && (
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="create-site-submit-enter"
                disabled={submitDisabled}
                onClick={() => void handleFormSubmit(true)}
              >
                {showSavingSpinner === 'enter' && <Spinner data-icon="inline-start" />}
                {t('modal.save_enter')}
              </Button>
            )}
            <DisabledTooltipWrapper reason={submitDisabledReason}>
              <Button
                type="submit"
                size="sm"
                data-testid="create-site-submit"
                disabled={submitDisabled}
              >
                {showSavingSpinner === 'save' && <Spinner data-icon="inline-start" />}
                {c.savingMode === 'save' ? t('modal.adding') : t('modal.add_site')}
              </Button>
            </DisabledTooltipWrapper>
          </DialogFooter>
        </form>

        <SiteConfigConfirmDialogs
          rotateConfirmOpen={c.rotateConfirmOpen}
          onRotateConfirmOpenChange={c.setRotateConfirmOpen}
          onConfirmRotateKey={c.handleRotateKeyConfirm}
          discardConfirmOpen={c.discardConfirmOpen}
          onDiscardConfirmOpenChange={c.setDiscardConfirmOpen}
          onConfirmDiscard={c.confirmDiscard}
          hopUpgradePrompt={c.hopUpgradePrompt}
          onDismissHopUpgrade={c.dismissHopUpgradePrompt}
          onConfirmHopUpgrade={c.confirmHopUpgradeAndRetry}
        />
      </DialogContent>
    </Dialog>
  );
};
