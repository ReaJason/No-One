import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  CheckmarkCircle02Icon,
  Link01Icon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
import { ConnectionTestBar } from '@/components/site-config/ConnectionTestBar';
import { HEADER_PRESETS } from '@/components/site-config/AdvancedOptionsAccordion';
import { KeyValueListEditor } from '@/components/site-config/KeyValueListEditor';
import { SiteProxyField } from '@/components/SiteProxyField';
import {
  SiteTunnelPolicyEditor,
  type SiteTunnelPolicyEditorHandle,
} from '@/components/SiteTunnelPolicyEditor';
import { ScriptPreviewPanel } from '@/components/site-config/ScriptPreviewPanel';
import { RelayBindingSection } from '@/components/site-config/RelayBindingSection';
import { SiteConfigConfirmDialogs } from '@/components/site-config/SiteConfigConfirmDialogs';
import { TlsOptionsSection } from '@/components/site-config/TlsOptionsSection';
import { TrafficProfileSection } from '@/components/site-config/TrafficProfileSection';
import {
  ConnectionRoutingSection,
  type ConnectionRoutingSectionHandle,
} from '@/components/site-config/ConnectionRoutingSection';
import {
  useSiteConfigController,
  type SiteConfigModalProps,
} from '@/components/site-config/useSiteConfigController';
import { Alert, AlertAction, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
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
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import { Spinner } from '@/components/ui/spinner';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { pushToast } from '@/components/ui/toast';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { useDelayedAction } from '@/hooks/useDelayedLoading';
import {
  canNormalizeDubboEndpoint,
  endpointPlaceholderForProtocol,
  normalizeDubboEndpointUrl,
} from '@/lib/endpointUrl';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta, RUNTIME_ORDER } from '@/lib/runtimeMeta';
import { generateRandomBrowserUA } from '@/lib/tlsFingerprint';
import { formatLocalDateTime } from '@/lib/time';
import {
  effectiveTrafficProtocol,
  hasTrafficProfileDrift,
  isRawWebSocketComponent,
  isSoapTrafficProfileCompatible,
  serializeTrafficProfile,
  shortContractHash,
  trafficProtocolForEndpoint,
} from '@/lib/traffic/trafficProfile';
import type { RuntimeType } from '@/types';

type EditSiteTab = 'connection' | 'transport' | 'tunnel' | 'script' | 'maintenance';

export const EditSiteModal: React.FC<SiteConfigModalProps> = (props) => {
  const { open, onOpenChange, onOpenTrafficProfilesLibrary, onOpenProxyPresetsSettings } = props;
  const { t } = useI18n();
  const [activeTab, setActiveTab] = useState<EditSiteTab>('connection');
  const [routingDirty, setRoutingDirty] = useState(false);
  const [tunnelPolicyDirty, setTunnelPolicyDirty] = useState(false);
  const routingRef = useRef<ConnectionRoutingSectionHandle | null>(null);
  const tunnelPolicyRef = useRef<SiteTunnelPolicyEditorHandle | null>(null);

  const c = useSiteConfigController(props, {
    extraDirty: routingDirty || tunnelPolicyDirty,
  });
  const showSavingSpinner = useDelayedAction(c.savingMode, 'none');
  const runtimeMeta = getRuntimeMeta(c.runtime, t);
  const endpointProtocol = trafficProtocolForEndpoint(c.endpoint);
  const isDubboEndpoint = endpointProtocol === 'dubbo';
  const effectivePlaceholderProtocol =
    c.endpoint.trim() && endpointProtocol !== 'http'
      ? endpointProtocol
      : effectiveTrafficProtocol(c.parsedTrafficProfile);
  const endpointPlaceholder = endpointPlaceholderForProtocol(
    runtimeMeta.endpointPlaceholder,
    effectivePlaceholderProtocol
  );
  const normalizedDubboEndpoint = normalizeDubboEndpointUrl(c.endpoint);
  const showNormalizeDubboButton = canNormalizeDubboEndpoint(c.endpoint);

  useEffect(() => {
    if (!open) {
      setActiveTab('connection');
      setRoutingDirty(false);
      setTunnelPolicyDirty(false);
    }
  }, [open]);

  const relayError = isDubboEndpoint ? '' : c.relayVarsError;

  const submitDisabled =
    c.isBusy ||
    !c.name.trim() ||
    Boolean(c.endpointError) ||
    Boolean(c.configurationError) ||
    Boolean(c.proxyError) ||
    c.hasKeyValueError ||
    Boolean(c.tlsJa3Error) ||
    Boolean(relayError) ||
    Boolean(c.trafficJsonError) ||
    c.trafficRawHttpError;
  let submitDisabledReason: string | undefined;
  if (!c.name.trim()) submitDisabledReason = t('modal.name_required_tooltip');
  else if (c.endpointError) submitDisabledReason = c.endpointError;
  else if (c.configurationError) submitDisabledReason = c.configurationError;
  else if (c.proxyError) submitDisabledReason = c.proxyError;
  else if (c.hasKeyValueError) submitDisabledReason = t('modal.kv_empty_key_error');
  else if (c.tlsJa3Error) submitDisabledReason = c.tlsJa3Error;
  else if (relayError) submitDisabledReason = relayError;
  else if (c.trafficJsonError || c.trafficRawHttpError)
    submitDisabledReason = t('modal.traffic_json_invalid_tooltip');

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
        <DialogHeader className="shrink-0 border-b border-border px-6 py-4">
          <DialogTitle className="flex items-center gap-2 pe-8">
            <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-4 text-primary" />
            <span className="truncate">{c.localSite?.name || ''}</span>
          </DialogTitle>
        </DialogHeader>

        {c.error && (
          <Alert variant="destructive" className="mx-6 mt-3 w-auto shrink-0">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription>{c.error}</AlertDescription>
          </Alert>
        )}

        {c.redeployRequiredFilename && (
          <Alert
            className="mx-6 mt-3 w-auto shrink-0 border-status-warn/40 bg-status-warn/8"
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
            className="mx-6 mt-3 w-auto shrink-0 border-status-warn/40"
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
            void (async () => {
              if (routingRef.current) {
                const ok = await routingRef.current.saveIfDirty();
                if (!ok) {
                  setActiveTab('transport');
                  return;
                }
              }
              if (tunnelPolicyRef.current) {
                const ok = await tunnelPolicyRef.current.saveIfDirty();
                if (!ok) {
                  setActiveTab('tunnel');
                  return;
                }
              }
              await c.handleSubmit(false);
            })();
          }}
          className="flex min-h-0 flex-1 flex-col"
        >
          <Tabs
            value={activeTab}
            onValueChange={(val) => setActiveTab(val as EditSiteTab)}
            className="flex min-h-0 flex-1 flex-col gap-0"
          >
            <ScrollArea
              orientation="horizontal"
              variant="compact"
              className="min-w-0 shrink-0 border-b border-border bg-muted/20"
              viewportClassName="px-6 py-2"
            >
              <TabsList aria-label={t('edit_site.tabs_aria')}>
                <TabsTrigger value="connection" data-testid="edit-site-tab-connection">
                  {t('edit_site.tab_connection')}
                </TabsTrigger>
                <TabsTrigger value="transport" data-testid="edit-site-tab-transport">
                  {t('edit_site.tab_transport')}
                </TabsTrigger>
                <TabsTrigger value="tunnel" data-testid="edit-site-tab-tunnel">
                  {t('edit_site.tab_tunnel')}
                </TabsTrigger>
                <TabsTrigger value="script" data-testid="edit-site-tab-script">
                  {t('edit_site.tab_script')}
                </TabsTrigger>
                <TabsTrigger value="maintenance" data-testid="edit-site-tab-maintenance">
                  {t('edit_site.tab_maintenance')}
                </TabsTrigger>
              </TabsList>
            </ScrollArea>

            <ScrollArea className="min-h-0 flex-1" viewportClassName="px-6 py-4" padContent={false}>
              <TabsContent value="connection" keepMounted className="mt-0 flex flex-col gap-6">
                <FieldGroup className="gap-3">
                  <Field>
                    <FieldLabel htmlFor="edit-site-name-input">{t('modal.site_name')}</FieldLabel>
                    <Input
                      id="edit-site-name-input"
                      size="sm"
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

                    <Field>
                      <FieldLabel htmlFor="edit-site-runtime-select">
                        {t('modal.runtime')}
                      </FieldLabel>
                      <NativeSelect
                        id="edit-site-runtime-select"
                        size="sm"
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
                      size="sm"
                      className="font-mono"
                      data-testid="create-site-endpoint"
                      aria-invalid={Boolean(c.endpointError || c.configurationError) || undefined}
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
                  </Field>

                  <SiteProxyField
                    inputId="edit-site-proxy-input"
                    currentSiteId={c.localSite?.id || null}
                    allSites={c.allSites}
                    maxHopDepth={c.maxHopDepth}
                    proxyMode={c.proxyMode}
                    proxyUrl={c.proxyUrl}
                    proxySiteId={c.proxySiteId}
                    onChangeProxyMode={c.setProxyMode}
                    onChangeProxyUrl={c.setProxyUrl}
                    onChangeProxySiteId={c.setProxySiteId}
                    onManagePresets={
                      onOpenProxyPresetsSettings
                        ? () => c.requestClose(onOpenProxyPresetsSettings)
                        : undefined
                    }
                  />
                </FieldGroup>

                <div className="border-t border-border/60 pt-4">
                  <ConnectionTestBar
                    state={c.testState}
                    runtimeLabel={runtimeMeta.label}
                    disabled={
                      !c.endpoint.trim() ||
                      Boolean(c.endpointError) ||
                      Boolean(c.configurationError) ||
                      Boolean(c.proxyError) ||
                      c.hasKeyValueError ||
                      Boolean(c.tlsJa3Error) ||
                      Boolean(relayError) ||
                      c.isBusy ||
                      c.scriptLoading ||
                      Boolean(c.trafficJsonError) ||
                      c.trafficRawHttpError
                    }
                    onTest={c.handleTestConnection}
                    onCancel={c.resetTestState}
                  />
                </div>
              </TabsContent>

              <TabsContent value="transport" keepMounted className="mt-0 flex flex-col gap-4">
                {c.localSite?.id && (
                  <ConnectionRoutingSection
                    ref={routingRef}
                    siteId={c.localSite.id}
                    primaryEndpoint={c.endpoint}
                    onDirtyChange={setRoutingDirty}
                  />
                )}
                {!isDubboEndpoint && (
                  <TlsOptionsSection
                    expanded={c.showAdvancedTLS}
                    onToggleExpanded={() => c.setShowAdvancedTLS((v) => !v)}
                    tlsVerify={c.tlsVerify}
                    onChangeTlsVerify={c.setTlsVerify}
                    caCertPem={c.caCertPem}
                    onChangeCaCertPem={c.setCaCertPem}
                    tlsFingerprint={c.tlsFingerprint}
                    onChangeTlsFingerprint={c.setTlsFingerprint}
                    tlsJa3={c.tlsJa3}
                    onChangeTlsJa3={c.setTlsJa3}
                  />
                )}

                <KeyValueListEditor
                  title={t('modal.custom_headers')}
                  expanded={c.showCustomHeaders}
                  onToggleExpanded={() => c.setShowCustomHeaders((v) => !v)}
                  rows={c.headerRows}
                  presets={HEADER_PRESETS}
                  onAddPreset={(presetName, presetValue) => {
                    const resolvedValue =
                      presetName.toLowerCase() === 'user-agent'
                        ? generateRandomBrowserUA(
                            c.tlsFingerprint || c.parsedTrafficProfile?.tls_fingerprint || 'random'
                          )
                        : presetValue;
                    c.setShowCustomHeaders(true);
                    c.setHeaderRows((prev) => {
                      if (
                        prev.some((r) => r.name.trim().toLowerCase() === presetName.toLowerCase())
                      ) {
                        return prev;
                      }
                      return [
                        ...prev,
                        { id: c.nextRowId(), name: presetName, value: resolvedValue },
                      ];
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
                  namePlaceholder={t('modal.header_name_placeholder')}
                  valuePlaceholder={t('modal.header_value_placeholder')}
                  nameAriaLabel={t('modal.header_name_placeholder')}
                  valueAriaLabel={t('modal.header_value_placeholder')}
                  removeAriaLabel={t('common.delete')}
                  toggleTestId="toggle-custom-headers-btn"
                  editorTestId="custom-headers-editor"
                  editorId="custom-headers-editor"
                  addTestId="add-custom-header-btn"
                  rowNameTestIdPrefix="custom-header-name"
                  rowValueTestIdPrefix="custom-header-value"
                  rowRemoveTestIdPrefix="remove-custom-header"
                  caseInsensitiveKeys
                />

                {!isDubboEndpoint && (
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
                )}

                {!isDubboEndpoint && (
                  <RelayBindingSection
                    idPrefix="edit-site"
                    pipelines={c.relayPipelines}
                    selectedPipelineId={c.relayPipelineId}
                    relayVars={c.relayVars}
                    onSelectPipeline={c.handleSelectRelayPipeline}
                    onChangeRelayVar={c.handleChangeRelayVar}
                  />
                )}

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
                  protocolFilter={trafficProtocolForEndpoint(
                    c.endpoint,
                    c.runtime === 'java' &&
                      c.javaGenMode === 'advanced' &&
                      isRawWebSocketComponent(c.javaOpts.component)
                  )}
                  profileFilter={
                    c.scriptProfile === 'iis-asmx' ? isSoapTrafficProfileCompatible : undefined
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
                  lockedProfileIds={c.lockedTrafficProfileIds}
                  profilesError={c.profilesError}
                  onRawHttpValidityChange={c.setTrafficRawHttpError}
                  onError={c.setError}
                />
              </TabsContent>

              <TabsContent value="tunnel" keepMounted className="mt-0 flex flex-col gap-4">
                {isDubboEndpoint && (
                  <Alert>
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertDescription>{t('edit_site.dubbo_tunnel_limit')}</AlertDescription>
                  </Alert>
                )}
                {!isDubboEndpoint && c.localSite?.id && (
                  <SiteTunnelPolicyEditor
                    ref={tunnelPolicyRef}
                    siteId={c.localSite.id}
                    runtime={c.runtime}
                    disabled={Boolean(c.localSite.archived_at)}
                    onDirtyChange={setTunnelPolicyDirty}
                  />
                )}
              </TabsContent>

              <TabsContent value="script" keepMounted className="mt-0 flex flex-col">
                <ScriptPreviewPanel
                  isEdit
                  embedded
                  localSite={c.localSite}
                  runtime={c.runtime}
                  runtimeFilename={runtimeMeta.scriptFilename}
                  script={c.script}
                  scriptLoading={c.scriptLoading}
                  scriptError={c.scriptError}
                  scriptProfile={c.scriptProfile}
                  dotnetTargetVersion={c.dotnetTargetVersion}
                  onChangeDotnetTargetVersion={(ver) => {
                    c.setDotnetTargetVersion(ver);
                    void c.refreshPreviewForRuntime(
                      c.runtime,
                      false,
                      c.scriptProfile,
                      null,
                      undefined,
                      ver,
                      null
                    );
                  }}
                  dotnetGenMode={c.dotnetGenMode}
                  dotnetOpts={c.dotnetOpts}
                  isDotNetOptsDirty={c.isDotNetOptsDirty}
                  hasGeneratedDotNetOpts={c.generatedDotNetOptsKey !== null}
                  onChangeDotNetMode={(nextMode) => {
                    c.setDotnetGenMode(nextMode);
                    c.setGeneratedDotNetOptsKey(null);
                    c.setScript(null);
                    if (nextMode === 'builtin') {
                      void c.refreshPreviewForRuntime(
                        'dotnet',
                        false,
                        c.scriptProfile,
                        null,
                        undefined,
                        c.dotnetTargetVersion,
                        null
                      );
                    }
                  }}
                  onChangeDotNetOpts={c.setDotnetOpts}
                  onGenerateDotNetArtifact={() =>
                    void c.refreshPreviewForRuntime(
                      'dotnet',
                      false,
                      undefined,
                      null,
                      undefined,
                      undefined,
                      c.dotnetOpts
                    )
                  }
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
                      void c.refreshPreviewForRuntime(
                        'java',
                        false,
                        c.scriptProfile || 'jsp',
                        null
                      );
                    }
                  }}
                  onChangeJavaOpts={c.setJavaOpts}
                  onGenerateJavaArtifact={() =>
                    c.refreshPreviewForRuntime('java', false, undefined, c.javaOpts)
                  }
                  activeProfileMatchCount={
                    (c.parsedTrafficProfile ?? c.localSite?.traffic_profile)?.request.match
                      ?.length ?? 0
                  }
                  activeProfileMatchRules={
                    (c.parsedTrafficProfile ?? c.localSite?.traffic_profile)?.request.match
                  }
                  editedProfileDirtyForScript={c.editedProfileDirtyForScript}
                  editedProfileValid={
                    !c.trafficJsonError &&
                    !c.trafficRawHttpError &&
                    !c.tlsJa3Error &&
                    Boolean(c.parsedTrafficProfile)
                  }
                  onRegenerateForEditedProfile={c.handleRegenerateForEditedProfile}
                  onApplyEditedProfileToSite={c.handleApplyTrafficProfileToSite}
                />
              </TabsContent>

              <TabsContent value="maintenance" keepMounted className="mt-0 flex flex-col gap-6">
                <section className="flex flex-col gap-3 border-b border-border/60 pb-4 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-semibold text-foreground">
                      {t('edit_site.credential_status')}
                    </span>
                    {c.localSite?.credential_bound ? (
                      <span className="inline-flex items-center gap-2 text-status-ok">
                        <HugeiconsIcon
                          icon={CheckmarkCircle02Icon}
                          strokeWidth={2}
                          className="size-4"
                        />
                        {t('edit_site.credential_bound_ok')}
                      </span>
                    ) : (
                      <span className="inline-flex items-center gap-2 text-status-warn">
                        <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-4" />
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
                </section>

                {c.localSite && pendingOrDriftHash && !c.localSite.archived_at && (
                  <section className="-mx-6 flex flex-wrap items-center justify-between gap-2 border-y border-status-warn/30 bg-status-warn/5 px-6 py-3 text-xs">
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
                  </section>
                )}

                {c.localSite && (
                  <PropertyList className="sm:grid-cols-2">
                    <PropertyItem
                      label={t('edit_site.site_id_label')}
                      valueClassName="font-mono break-all"
                    >
                      {c.localSite.id}
                    </PropertyItem>
                    <PropertyItem
                      label={t('edit_site.created_at_label')}
                      valueClassName="font-mono tabular-nums"
                    >
                      {formatLocalDateTime(c.localSite.created_at)}
                    </PropertyItem>
                  </PropertyList>
                )}
              </TabsContent>
            </ScrollArea>
          </Tabs>

          {contractChanged && (
            <div className="border-t border-status-warn/30 bg-status-warn/10 px-6 py-2 text-2xs text-status-warn">
              {t('modal.contract_change_warning')}
            </div>
          )}

          <DialogFooter className="shrink-0 border-t border-border bg-muted/20 px-6 py-4">
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => c.requestClose()}
              disabled={c.isBusy}
            >
              {t('common.cancel')}
            </Button>
            <DisabledTooltipWrapper reason={submitDisabledReason}>
              <Button
                type="submit"
                size="sm"
                data-testid="create-site-submit"
                disabled={submitDisabled}
              >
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
        hopUpgradePrompt={c.hopUpgradePrompt}
        onDismissHopUpgrade={c.dismissHopUpgradePrompt}
        onConfirmHopUpgrade={c.confirmHopUpgradeAndRetry}
      />
    </Dialog>
  );
};
