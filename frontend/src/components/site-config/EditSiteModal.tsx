import React, { useEffect, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  CheckmarkCircle02Icon,
  EyeIcon,
  Link01Icon,
  ViewOffSlashIcon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { ConnectionTestBar } from '@/components/site-config/ConnectionTestBar';
import { HEADER_PRESETS } from '@/components/site-config/AdvancedOptionsAccordion';
import { KeyValueListEditor } from '@/components/site-config/KeyValueListEditor';
import { ScriptPreviewPanel } from '@/components/site-config/ScriptPreviewPanel';
import { SiteConfigConfirmDialogs } from '@/components/site-config/SiteConfigConfirmDialogs';
import { TlsOptionsSection } from '@/components/site-config/TlsOptionsSection';
import { TrafficProfileSection } from '@/components/site-config/TrafficProfileSection';
import {
  useSiteConfigController,
  type SiteConfigModalProps,
} from '@/components/site-config/useSiteConfigController';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@/components/ui/alert';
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { pushToast } from '@/components/ui/toast';
import { DisabledTooltipWrapper, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedAction } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta, RUNTIME_ORDER } from '@/lib/runtimeMeta';
import { formatLocalDateTime } from '@/lib/time';
import {
  hasTrafficProfileDrift,
  isRawWebSocketComponent,
  isWebSocketEndpointUrl,
  serializeTrafficProfile,
  shortContractHash,
} from '@/lib/trafficProfile';
import type { RuntimeType } from '@/types';

type EditSiteTab = 'connection' | 'transport' | 'script' | 'maintenance';

export const EditSiteModal: React.FC<SiteConfigModalProps> = (props) => {
  const { open, onOpenChange, onOpenTrafficProfilesLibrary } = props;
  const { t } = useI18n();
  const c = useSiteConfigController(props);
  const showSavingSpinner = useDelayedAction(c.savingMode, 'none');
  const runtimeMeta = getRuntimeMeta(c.runtime, t);

  const [activeTab, setActiveTab] = useState<EditSiteTab>('connection');
  const [revealProxyAuth, setRevealProxyAuth] = useState(false);
  const proxyHasInlineAuth = c.proxyUrl.includes('@');

  useEffect(() => {
    if (!open) {
      setActiveTab('connection');
      setRevealProxyAuth(false);
    }
  }, [open]);

  const submitDisabled =
    c.isBusy ||
    !c.name.trim() ||
    Boolean(c.endpointError) ||
    c.hasKeyValueError ||
    Boolean(c.trafficJsonError);
  let submitDisabledReason: string | undefined;
  if (!c.name.trim()) submitDisabledReason = t('modal.name_required_tooltip');
  else if (c.endpointError) submitDisabledReason = c.endpointError;
  else if (c.hasKeyValueError) submitDisabledReason = t('modal.kv_empty_key_error');
  else if (c.trafficJsonError) submitDisabledReason = t('modal.traffic_json_invalid_tooltip');

  const [confirmingDeploy, setConfirmingDeploy] = useState(false);

  const pendingOrDriftHash =
    c.localSite?.pending_hash ||
    (hasTrafficProfileDrift(c.localSite) ? c.localSite?.traffic_profile_hash || '' : '');

  const contractChanged = Boolean(
    c.localSite &&
    (c.runtime !== c.localSite.runtime ||
      c.trafficProfileJSON !== serializeTrafficProfile(c.localSite.traffic_profile))
  );

  async function handleConfirmDeployment() {
    if (!c.localSite || !pendingOrDriftHash) return;
    setConfirmingDeploy(true);
    try {
      const { site: updated } = await api.confirmDeployment(c.localSite.id, pendingOrDriftHash);
      await props.onUpdated?.(updated);
      pushToast(t('modal.confirm_deployed_success'), 'success');
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setConfirmingDeploy(false);
    }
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
        className="flex max-h-[86vh] flex-col gap-0 overflow-hidden p-0 sm:max-w-3xl"
        data-testid="edit-site-modal"
      >
        <DialogHeader className="shrink-0 border-b border-border px-4 py-4 pr-12">
          <DialogTitle className="flex items-center gap-2">
            <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-4 text-primary" />
            <span className="truncate">{c.localSite?.name || ''}</span>
          </DialogTitle>
        </DialogHeader>

        {c.error && (
          <Alert variant="destructive" className="mx-5 mt-3 w-auto shrink-0">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription>{c.error}</AlertDescription>
          </Alert>
        )}

        {c.redeployRequiredFilename && (
          <Alert
            className="mx-5 mt-3 w-auto shrink-0 border-status-warn/40 bg-status-warn/8"
            data-testid="key-rotated-redeploy-banner"
          >
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
            <AlertDescription>
              {t('modal.toast_key_rotated', { filename: c.redeployRequiredFilename })}
            </AlertDescription>
          </Alert>
        )}

        {c.localSite && !c.localSite.credential_bound && !c.localSite.archived_at && (
          <Alert
            className="mx-5 mt-3 w-auto shrink-0 border-status-warn/40"
            data-testid="unbound-credential-banner"
          >
            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
            <AlertTitle>{t('modal.credential_binding_required')}</AlertTitle>
            <AlertAction>
              <Button
                size="xs"
                data-testid="confirm-credential-btn"
                onClick={c.handleConfirmCredential}
              >
                {t('modal.confirm_credential_binding')}
              </Button>
            </AlertAction>
          </Alert>
        )}

        <form
          noValidate
          onSubmit={(e) => {
            e.preventDefault();
            void c.handleSubmit(false);
          }}
          className="flex min-h-0 flex-1 flex-col"
        >
          <Tabs
            value={activeTab}
            onValueChange={(val) => setActiveTab(val as EditSiteTab)}
            className="flex min-h-0 flex-1 flex-col gap-0"
          >
            <div className="shrink-0 border-b border-border bg-muted/20 px-4 py-2">
              <TabsList aria-label={t('edit_site.tabs_aria')}>
                <TabsTrigger value="connection" data-testid="edit-site-tab-connection">
                  {t('edit_site.tab_connection')}
                </TabsTrigger>
                <TabsTrigger value="transport" data-testid="edit-site-tab-transport">
                  {t('edit_site.tab_transport')}
                </TabsTrigger>
                <TabsTrigger value="script" data-testid="edit-site-tab-script">
                  {t('edit_site.tab_script')}
                </TabsTrigger>
                <TabsTrigger value="maintenance" data-testid="edit-site-tab-maintenance">
                  {t('edit_site.tab_maintenance')}
                </TabsTrigger>
              </TabsList>
            </div>

            <div className="min-h-0 flex-1 overflow-y-auto p-4">
              <TabsContent value="connection" className="mt-0 flex flex-col gap-4">
                <FieldGroup className="gap-3">
                  <Field>
                    <FieldLabel htmlFor="edit-site-name-input">{t('modal.site_name')}</FieldLabel>
                    <Input
                      id="edit-site-name-input"
                      data-testid="create-site-name"
                      value={c.name}
                      onChange={(e) => c.setName(e.target.value)}
                      placeholder={runtimeMeta.namePlaceholder}
                      required
                    />
                  </Field>

                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <Field>
                      <FieldLabel htmlFor="edit-site-group-select">{t('modal.group')}</FieldLabel>
                      <NativeSelect
                        id="edit-site-group-select"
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

                    <Field>
                      <FieldLabel htmlFor="edit-site-runtime-select">
                        {t('modal.runtime')}
                      </FieldLabel>
                      <NativeSelect
                        id="edit-site-runtime-select"
                        className="w-full"
                        data-testid="create-site-runtime"
                        value={c.runtime}
                        onChange={(e) => c.refreshPreviewForRuntime(e.target.value as RuntimeType)}
                      >
                        {RUNTIME_ORDER.map((rt) => (
                          <NativeSelectOption key={rt} value={rt}>
                            {getRuntimeMeta(rt, t).optionLabel}
                          </NativeSelectOption>
                        ))}
                      </NativeSelect>
                      {c.runtime === 'asp' && (
                        <FieldDescription>{t('wizard.runtime_asp_desc')}</FieldDescription>
                      )}
                    </Field>
                  </div>

                  <Field>
                    <FieldLabel htmlFor="edit-site-endpoint-input">
                      {t('modal.endpoint')}
                    </FieldLabel>
                    <Input
                      id="edit-site-endpoint-input"
                      className="font-mono"
                      data-testid="create-site-endpoint"
                      aria-invalid={Boolean(c.endpointError) || undefined}
                      value={c.endpoint}
                      onChange={(e) => c.setEndpoint(e.target.value)}
                      placeholder={runtimeMeta.endpointPlaceholder}
                    />
                    {c.endpointError && (
                      <p className="text-[11px] text-destructive">{c.endpointError}</p>
                    )}
                  </Field>

                  <Field>
                    <FieldLabel htmlFor="edit-site-proxy-input">{t('modal.proxy')}</FieldLabel>
                    <div className="relative flex items-center">
                      <Input
                        id="edit-site-proxy-input"
                        type={proxyHasInlineAuth && !revealProxyAuth ? 'password' : 'text'}
                        className={proxyHasInlineAuth ? 'pr-8 font-mono' : 'font-mono'}
                        data-testid="create-site-proxy"
                        value={c.proxyUrl}
                        onChange={(e) => {
                          const next = e.target.value;
                          c.setProxyUrl(next);
                          if (!next.includes('@')) setRevealProxyAuth(false);
                        }}
                        placeholder={t('modal.proxy_placeholder')}
                      />
                      {proxyHasInlineAuth && (
                        <TooltipLabel
                          content={
                            revealProxyAuth ? t('modal.hide_secret') : t('modal.reveal_secret')
                          }
                        >
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            className="absolute right-1"
                            data-testid="toggle-proxy-visibility-btn"
                            aria-label={
                              revealProxyAuth ? t('modal.hide_secret') : t('modal.reveal_secret')
                            }
                            onClick={() => setRevealProxyAuth((v) => !v)}
                          >
                            <HugeiconsIcon
                              icon={revealProxyAuth ? ViewOffSlashIcon : EyeIcon}
                              strokeWidth={2}
                              className="size-3.5"
                            />
                          </Button>
                        </TooltipLabel>
                      )}
                    </div>
                    {c.localSite?.proxy_has_auth && (
                      <FieldDescription>{t('modal.proxy_auth_stored')}</FieldDescription>
                    )}
                  </Field>
                </FieldGroup>

                <div className="rounded-2xl border border-border bg-card p-3">
                  <ConnectionTestBar
                    state={c.testState}
                    runtimeLabel={runtimeMeta.label}
                    disabled={
                      !c.endpoint.trim() ||
                      Boolean(c.endpointError) ||
                      c.hasKeyValueError ||
                      c.isBusy ||
                      c.scriptLoading ||
                      Boolean(c.trafficJsonError)
                    }
                    onTest={c.handleTestConnection}
                    onCancel={() => c.testAbortRef.current?.abort()}
                  />
                </div>
              </TabsContent>

              <TabsContent value="transport" className="mt-0 flex flex-col gap-3">
                <TlsOptionsSection
                  expanded={c.showAdvancedTLS}
                  onToggleExpanded={() => c.setShowAdvancedTLS((v) => !v)}
                  tlsVerify={c.tlsVerify}
                  onChangeTlsVerify={c.setTlsVerify}
                  caCertPem={c.caCertPem}
                  onChangeCaCertPem={c.setCaCertPem}
                />

                <KeyValueListEditor
                  title={t('modal.custom_headers')}
                  expanded={c.showCustomHeaders}
                  onToggleExpanded={() => c.setShowCustomHeaders((v) => !v)}
                  rows={c.headerRows}
                  presets={HEADER_PRESETS}
                  onAddPreset={(presetName, presetValue) => {
                    c.setShowCustomHeaders(true);
                    c.setHeaderRows((prev) => {
                      if (
                        prev.some((r) => r.name.trim().toLowerCase() === presetName.toLowerCase())
                      ) {
                        return prev;
                      }
                      return [...prev, { id: c.nextRowId(), name: presetName, value: presetValue }];
                    });
                  }}
                  onAddRow={() => {
                    c.setShowCustomHeaders(true);
                    c.setHeaderRows((prev) => [
                      ...prev,
                      { id: c.nextRowId(), name: '', value: '' },
                    ]);
                  }}
                  onUpdateRow={(id, field, val) =>
                    c.setHeaderRows((prev) =>
                      prev.map((r) => (r.id === id ? { ...r, [field]: val } : r))
                    )
                  }
                  onRemoveRow={(id) => c.setHeaderRows((prev) => prev.filter((r) => r.id !== id))}
                  emptyTitle={t('empty.kv_headers')}
                  helperNote={t('modal.headers_secret_hint')}
                  namePlaceholder={t('modal.header_name_placeholder')}
                  valuePlaceholder={t('modal.header_value_placeholder')}
                  removeAriaLabel={t('common.delete')}
                  toggleTestId="toggle-custom-headers-btn"
                  editorTestId="custom-headers-editor"
                  addTestId="add-custom-header-btn"
                  rowNameTestIdPrefix="custom-header-name"
                  rowValueTestIdPrefix="custom-header-value"
                  rowRemoveTestIdPrefix="remove-custom-header"
                  caseInsensitiveKeys
                />

                <KeyValueListEditor
                  title={t('modal.custom_query_params')}
                  expanded={c.showCustomQueryParams}
                  onToggleExpanded={() => c.setShowCustomQueryParams((v) => !v)}
                  rows={c.queryParamRows}
                  onAddRow={() => {
                    c.setShowCustomQueryParams(true);
                    c.setQueryParamRows((prev) => [
                      ...prev,
                      { id: c.nextRowId(), name: '', value: '' },
                    ]);
                  }}
                  onUpdateRow={(id, field, val) =>
                    c.setQueryParamRows((prev) =>
                      prev.map((r) => (r.id === id ? { ...r, [field]: val } : r))
                    )
                  }
                  onRemoveRow={(id) =>
                    c.setQueryParamRows((prev) => prev.filter((r) => r.id !== id))
                  }
                  emptyTitle={t('empty.kv_query')}
                  namePlaceholder={t('modal.query_name_placeholder')}
                  valuePlaceholder={t('modal.query_value_placeholder')}
                  nameAriaLabel={t('modal.query_name_placeholder')}
                  valueAriaLabel={t('modal.query_value_placeholder')}
                  removeAriaLabel={t('common.delete')}
                  toggleTestId="toggle-custom-query-params-btn"
                  editorTestId="custom-query-params-editor"
                  editorId="custom-query-params-editor"
                  addTestId="add-custom-query-param-btn"
                  rowNameTestIdPrefix="custom-query-param-name"
                  rowValueTestIdPrefix="custom-query-param-value"
                  rowRemoveTestIdPrefix="remove-custom-query-param"
                />

                <TrafficProfileSection
                  expanded={c.showTrafficProfile}
                  onToggleExpanded={() => c.setShowTrafficProfile((v) => !v)}
                  isEdit
                  localSite={c.localSite}
                  profiles={c.trafficProfiles}
                  onProfilesChange={c.setTrafficProfiles}
                  selectedProfileId={c.selectedTrafficProfileID}
                  currentProfile={c.parsedTrafficProfile}
                  rawJSON={c.trafficProfileJSON}
                  jsonError={c.trafficJsonError}
                  mode={c.trafficProfileMode}
                  protocolFilter={
                    isWebSocketEndpointUrl(c.endpoint) ||
                    (c.runtime === 'java' &&
                      c.javaGenMode === 'advanced' &&
                      isRawWebSocketComponent(c.javaOpts.component))
                      ? 'ws'
                      : 'http'
                  }
                  onChangeMode={c.setTrafficProfileMode}
                  onSelectProfile={c.handleSelectTrafficProfile}
                  onChangeProfile={c.handleChangeTrafficProfile}
                  onChangeRawJSON={c.handleChangeTrafficRawJSON}
                  onResetToLastValidJSON={c.handleResetToLastValidJSON}
                  onApplyToSite={c.handleApplyTrafficProfileToSite}
                  onOpenTrafficProfilesLibrary={
                    onOpenTrafficProfilesLibrary
                      ? () => c.requestClose(onOpenTrafficProfilesLibrary)
                      : undefined
                  }
                  referencedSiteCount={c.referencedSiteCount}
                  profilesError={c.profilesError}
                  onError={c.setError}
                />
              </TabsContent>

              <TabsContent value="script" className="mt-0 flex flex-col">
                <ScriptPreviewPanel
                  isEdit
                  localSite={c.localSite}
                  runtime={c.runtime}
                  runtimeFilename={runtimeMeta.scriptFilename}
                  script={c.script}
                  scriptLoading={c.scriptLoading}
                  scriptError={c.scriptError}
                  scriptProfile={c.scriptProfile}
                  guideTab={c.guideTab}
                  onGuideTabChange={c.setGuideTab}
                  rotatingKey={c.rotatingKey}
                  onOpenRotateConfirm={() => c.setRotateConfirmOpen(true)}
                  onRegenPsk={() => c.refreshPreviewForRuntime(c.runtime, true)}
                  onCopyScript={c.handleCopyScript}
                  onDownloadScript={c.handleDownloadScript}
                  onRetryScript={() => c.refreshPreviewForRuntime(c.runtime)}
                  onChangeScriptProfile={(profId) =>
                    c.refreshPreviewForRuntime(c.runtime, false, profId, null)
                  }
                  javaGenAvailable={c.javaGenAvailable}
                  javaGenStatusLoading={c.javaGenStatusLoading}
                  javaGenPackers={c.javaGenPackers}
                  javaGenServers={c.javaGenServers}
                  javaGenMode={c.javaGenMode}
                  javaOpts={c.javaOpts}
                  isJavaOptsDirty={c.isJavaOptsDirty}
                  hasGeneratedJavaOpts={c.generatedJavaOptsKey !== null}
                  onChangeJavaMode={(nextMode) => {
                    c.setJavaGenMode(nextMode);
                    if (nextMode === 'builtin') {
                      c.setGeneratedJavaOptsKey(null);
                      void c.refreshPreviewForRuntime('java', false, 'jsp', null);
                    }
                  }}
                  onChangeJavaOpts={c.setJavaOpts}
                  onGenerateJavaArtifact={() =>
                    c.refreshPreviewForRuntime('java', false, undefined, c.javaOpts)
                  }
                  editedProfileDirtyForScript={c.editedProfileDirtyForScript}
                  editedProfileValid={!c.trafficJsonError && Boolean(c.parsedTrafficProfile)}
                  onRegenerateForEditedProfile={c.handleRegenerateForEditedProfile}
                  onApplyEditedProfileToSite={c.handleApplyTrafficProfileToSite}
                />
              </TabsContent>

              <TabsContent value="maintenance" className="mt-0 flex flex-col gap-4">
                <div className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-semibold text-foreground">
                      {t('edit_site.credential_status')}
                    </span>
                    {c.localSite?.credential_bound ? (
                      <span className="inline-flex items-center gap-2 text-status-ok">
                        <HugeiconsIcon
                          icon={CheckmarkCircle02Icon}
                          strokeWidth={2}
                          className="size-3.5"
                        />
                        {t('edit_site.credential_bound_ok')}
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-2 text-status-warn">
                        <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3.5" />
                        {t('edit_site.credential_unbound_warn')}
                      </span>
                    )}
                  </div>
                  {c.localSite && !c.localSite.credential_bound && !c.localSite.archived_at && (
                    <div>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        onClick={c.handleConfirmCredential}
                      >
                        {t('modal.confirm_credential_binding')}
                      </Button>
                    </div>
                  )}
                </div>

                {c.localSite && pendingOrDriftHash && !c.localSite.archived_at && (
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-2xl border border-status-warn/40 bg-status-warn/5 p-3 text-xs">
                    <span className="font-mono text-status-warn">
                      {t('sites.profile_drift')} · {shortContractHash(pendingOrDriftHash)}
                    </span>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      disabled={confirmingDeploy}
                      data-testid="edit-site-confirm-deployment-btn"
                      onClick={() => void handleConfirmDeployment()}
                    >
                      {confirmingDeploy && <Spinner data-icon="inline-start" />}
                      {t('modal.confirm_deployed_btn')}
                    </Button>
                  </div>
                )}

                {c.localSite && (
                  <dl className="grid grid-cols-[120px_1fr] gap-y-2 rounded-3xl border border-border bg-muted/20 p-4 text-xs">
                    <dt className="text-muted-foreground">{t('edit_site.site_id_label')}</dt>
                    <dd className="font-mono text-foreground">{c.localSite.id}</dd>
                    <dt className="text-muted-foreground">{t('edit_site.created_at_label')}</dt>
                    <dd className="font-mono text-foreground">
                      {formatLocalDateTime(c.localSite.created_at)}
                    </dd>
                  </dl>
                )}
              </TabsContent>
            </div>
          </Tabs>

          {contractChanged && (
            <div className="border-t border-status-warn/30 bg-status-warn/10 px-5 py-2 text-[11px] text-status-warn">
              {t('modal.contract_change_warning')}
            </div>
          )}

          <DialogFooter className="shrink-0 border-t border-border bg-muted/20 p-4">
            <Button
              type="button"
              variant="outline"
              onClick={() => c.requestClose()}
              disabled={c.isBusy}
            >
              {t('common.cancel')}
            </Button>
            <DisabledTooltipWrapper reason={submitDisabledReason}>
              <Button type="submit" data-testid="create-site-submit" disabled={submitDisabled}>
                {showSavingSpinner === 'save' && <Spinner data-icon="inline-start" />}
                {c.savingMode === 'save' ? t('common.saving') : t('modal.save_changes')}
              </Button>
            </DisabledTooltipWrapper>
          </DialogFooter>
        </form>
      </DialogContent>

      <SiteConfigConfirmDialogs
        rotateConfirmOpen={c.rotateConfirmOpen}
        onRotateConfirmOpenChange={c.setRotateConfirmOpen}
        onConfirmRotateKey={c.handleRotateKeyConfirm}
        discardConfirmOpen={c.discardConfirmOpen}
        onDiscardConfirmOpenChange={c.setDiscardConfirmOpen}
        onConfirmDiscard={c.confirmDiscard}
      />
    </Dialog>
  );
};
