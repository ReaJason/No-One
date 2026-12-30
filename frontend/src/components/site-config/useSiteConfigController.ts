import { useCallback, useEffect, useRef } from 'react';

import { useSiteConnectionTest } from '@/components/site-config/hooks/useSiteConnectionTest';
import { useSiteFormState } from '@/components/site-config/hooks/useSiteFormState';
import { useSiteScriptPreview } from '@/components/site-config/hooks/useSiteScriptPreview';
import {
  DEFAULT_DUBBO_TRAFFIC_PROFILE_ID,
  DEFAULT_HTTP_TRAFFIC_PROFILE_ID,
  DEFAULT_SOAP_TRAFFIC_PROFILE_ID,
  DEFAULT_WS_TRAFFIC_PROFILE_ID,
  effectiveTrafficProtocol,
  isRawWebSocketComponent,
  isRuntimeWebSocketSupported,
  isSoapTrafficProfileCompatible,
  isTrafficProfileCompatibleWithProtocol,
  serializeTrafficProfile,
  trafficProtocolForEndpoint,
} from '@/lib/traffic/trafficProfile';
import type { ConnectionPatch, RuntimeType, Site, SiteGroup, TrafficProfile } from '@/types';

interface AsmxTrafficRestoreSnapshot {
  beforeRawJSON: string;
  beforeSelectedTrafficProfileID: string;
  appliedRawJSON: string;
  appliedSelectedTrafficProfileID: string;
}

export interface SiteConfigModalProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  site?: Site | null;
  groups?: SiteGroup[];
  allSites?: Site[];
  defaultGroupId?: string | null;
  defaultRuntime?: RuntimeType;
  defaultTrafficProfileId?: string;
  defaultTrafficProfile?: TrafficProfile;
  hideTrafficProfileSelector?: boolean;
  defaultConnectionPatch?: ConnectionPatch;
  defaultDraftId?: string;
  onCreated?: (site: Site, options: { enterAfter: boolean }) => Promise<void> | void;
  onUpdated?: (site: Site, options?: { skipAutoProbe?: boolean }) => Promise<void> | void;
  onOpenTrafficProfilesLibrary?: () => void;
  onOpenProxyPresetsSettings?: () => void;
  onOpenOpsecSettings?: () => void;
  onOpenGenerator?: (profileId?: string, runtime?: RuntimeType) => void;
  onSwitchToImport?: () => void;
}

export interface SiteConfigControllerOptions {
  extraDirty?: boolean;
}

export function useSiteConfigController(
  props: SiteConfigModalProps,
  options?: SiteConfigControllerOptions
) {
  const { open, site = null, defaultRuntime, onUpdated } = props;
  const resetTestRef = useRef<() => void>(() => {});
  const onResetConnectionTest = useCallback(() => {
    resetTestRef.current();
  }, []);

  const form = useSiteFormState({ ...props, extraDirty: options?.extraDirty });

  const preview = useSiteScriptPreview({
    open,
    isEdit: form.isEdit,
    site,
    localSite: form.localSite,
    setLocalSite: form.setLocalSite,
    runtime: form.runtime,
    setRuntime: form.setRuntime,
    defaultRuntime,
    defaultDraftId: props.defaultDraftId,
    headerRows: form.headerRows,
    queryParamRows: form.queryParamRows,
    trafficProfileJSON: form.trafficProfileJSON,
    trafficJsonError: form.trafficJsonError,
    parsedTrafficProfile: form.parsedTrafficProfile,
    selectedTrafficProfileID: form.selectedTrafficProfileID,
    setSelectedTrafficProfileID: form.setSelectedTrafficProfileID,
    setValidTrafficProfile: form.setValidTrafficProfile,
    setError: form.setError,
    onResetConnectionTest,
    onEditConnectionPatch: form.syncTrafficGatePatch,
    onUpdated,
  });

  const connTest = useSiteConnectionTest({
    open,
    isEdit: form.isEdit,
    localSite: form.localSite,
    setLocalSite: form.setLocalSite,
    allSites: form.allSites,
    name: form.name,
    groupId: form.groupId,
    runtime: form.runtime,
    endpoint: form.endpoint,
    proxyMode: form.proxyMode,
    proxyUrl: form.proxyUrl,
    proxySiteId: form.proxySiteId,
    proxyError: form.proxyError,
    tlsVerify: form.tlsVerify,
    caCertPem: form.caCertPem,
    tlsFingerprint: form.tlsFingerprint,
    tlsJa3: form.tlsJa3,
    tlsJa3Error: form.tlsJa3Error,
    headerRows: form.headerRows,
    initialHeadersJSON: form.initialHeadersJSON,
    setInitialHeadersJSON: form.setInitialHeadersJSON,
    queryParamRows: form.queryParamRows,
    initialQueryParamsJSON: form.initialQueryParamsJSON,
    setInitialQueryParamsJSON: form.setInitialQueryParamsJSON,
    trafficProfileJSON: form.trafficProfileJSON,
    initialTrafficProfileJSON: form.initialTrafficProfileJSON,
    setInitialTrafficProfileJSON: form.setInitialTrafficProfileJSON,
    trafficJsonError: form.trafficJsonError,
    trafficRawHttpError: form.trafficRawHttpError,
    parsedTrafficProfile: form.parsedTrafficProfile,
    selectedTrafficProfileID: form.selectedTrafficProfileID,
    relayPipelineId: form.relayPipelineId,
    selectedRelayPipeline: form.selectedRelayPipeline,
    initialRelayPipelineId: form.initialRelayPipelineId,
    setInitialRelayPipelineId: form.setInitialRelayPipelineId,
    relayVars: form.relayVars,
    initialRelayVarsJSON: form.initialRelayVarsJSON,
    setInitialRelayVarsJSON: form.setInitialRelayVarsJSON,
    relayVarsError: form.relayVarsError,
    draftId: preview.draftId,
    setError: form.setError,
    onUpdated,
  });

  resetTestRef.current = connTest.resetTestState;

  const prevConnParamsKeyRef = useRef(form.connectionParamsKey);
  const { resetTestState, testState, probeToken } = connTest;
  const {
    setValidTrafficProfile,
    setSelectedTrafficProfileID,
    setShowTrafficProfile,
    applyAutomaticTrafficSnapshot,
    applyAutomaticTrafficProfile,
    parsedTrafficProfile,
    trafficProfiles,
    syncTrafficGatePatch,
    handleSubmit: submitForm,
  } = form;
  const previewPatch = preview.script?.connection_patch;
  const previewDraftId = preview.draftId;

  useEffect(() => {
    if (prevConnParamsKeyRef.current === form.connectionParamsKey) return;
    prevConnParamsKeyRef.current = form.connectionParamsKey;
    if (testState.status !== 'idle' || probeToken) {
      resetTestState();
    }
  }, [form.connectionParamsKey, testState.status, probeToken, resetTestState]);

  const desiredTrafficProtocol = trafficProtocolForEndpoint(
    form.endpoint,
    form.runtime === 'java' &&
      preview.javaGenMode === 'advanced' &&
      isRawWebSocketComponent(preview.javaOpts.component)
  );

  const desiredProtocolSupported =
    (desiredTrafficProtocol !== 'dubbo' || form.runtime === 'java') &&
    (desiredTrafficProtocol !== 'ws' || isRuntimeWebSocketSupported(form.runtime));
  const desiredProtocolKey = `${desiredTrafficProtocol}:${desiredProtocolSupported ? '1' : '0'}`;

  const prevDesiredProtocolKeyRef = useRef(desiredProtocolKey);
  useEffect(() => {
    if (!open || form.isEdit || props.hideTrafficProfileSelector) {
      prevDesiredProtocolKeyRef.current = desiredProtocolKey;
      return;
    }
    if (prevDesiredProtocolKeyRef.current === desiredProtocolKey) return;
    prevDesiredProtocolKeyRef.current = desiredProtocolKey;
    if (!desiredProtocolSupported || form.trafficProfiles.length === 0) return;

    const current = form.parsedTrafficProfile;
    if (current && effectiveTrafficProtocol(current) === desiredTrafficProtocol) {
      return;
    }
    const preferredID =
      desiredTrafficProtocol === 'ws'
        ? DEFAULT_WS_TRAFFIC_PROFILE_ID
        : desiredTrafficProtocol === 'dubbo'
          ? DEFAULT_DUBBO_TRAFFIC_PROFILE_ID
          : DEFAULT_HTTP_TRAFFIC_PROFILE_ID;
    const replacement =
      form.trafficProfiles.find((item) => item.id === preferredID) ||
      form.trafficProfiles.find((item) =>
        isTrafficProfileCompatibleWithProtocol(item, desiredTrafficProtocol)
      );
    if (replacement) {
      setValidTrafficProfile(replacement);
      setSelectedTrafficProfileID(replacement.id);
    }
  }, [
    open,
    form.isEdit,
    props.hideTrafficProfileSelector,
    desiredTrafficProtocol,
    desiredProtocolSupported,
    desiredProtocolKey,
    form.trafficProfiles,
    form.parsedTrafficProfile,
    setValidTrafficProfile,
    setSelectedTrafficProfileID,
  ]);

  useEffect(() => {
    if (!open || form.isEdit || props.hideTrafficProfileSelector) return;
    if (form.trafficProfiles.length === 0 || !form.parsedTrafficProfile) return;
    const currentProto = effectiveTrafficProtocol(form.parsedTrafficProfile);
    const incompatibleWs = !isRuntimeWebSocketSupported(form.runtime) && currentProto === 'ws';
    const incompatibleDubbo = form.runtime !== 'java' && currentProto === 'dubbo';
    if (!incompatibleWs && !incompatibleDubbo) return;
    const replacement =
      form.trafficProfiles.find((item) => item.id === DEFAULT_HTTP_TRAFFIC_PROFILE_ID) ||
      form.trafficProfiles.find((item) => isTrafficProfileCompatibleWithProtocol(item, 'http'));
    if (replacement) {
      setValidTrafficProfile(replacement);
      setSelectedTrafficProfileID(replacement.id);
    }
  }, [
    open,
    form.isEdit,
    form.runtime,
    form.trafficProfiles,
    form.parsedTrafficProfile,
    props.hideTrafficProfileSelector,
    setValidTrafficProfile,
    setSelectedTrafficProfileID,
  ]);

  const isAsmxCreate =
    open && !form.isEdit && form.runtime === 'dotnet' && preview.scriptProfile === 'iis-asmx';
  const asmxTrafficHandledRef = useRef(false);
  const asmxTrafficRestoreRef = useRef<AsmxTrafficRestoreSnapshot | null>(null);
  useEffect(() => {
    if (!open || form.isEdit) {
      asmxTrafficHandledRef.current = false;
      asmxTrafficRestoreRef.current = null;
      return;
    }

    if (!isAsmxCreate) {
      const snapshot = asmxTrafficRestoreRef.current;
      asmxTrafficHandledRef.current = false;
      asmxTrafficRestoreRef.current = null;
      if (!snapshot) return;
      if (
        form.trafficProfileJSON !== snapshot.appliedRawJSON ||
        form.selectedTrafficProfileID !== snapshot.appliedSelectedTrafficProfileID
      ) {
        return;
      }
      applyAutomaticTrafficSnapshot(
        snapshot.beforeRawJSON,
        snapshot.beforeSelectedTrafficProfileID
      );
      return;
    }

    if (asmxTrafficHandledRef.current || trafficProfiles.length === 0) return;
    if (parsedTrafficProfile && isSoapTrafficProfileCompatible(parsedTrafficProfile)) {
      asmxTrafficHandledRef.current = true;
      return;
    }
    const replacement =
      trafficProfiles.find((item) => item.id === DEFAULT_SOAP_TRAFFIC_PROFILE_ID) ||
      trafficProfiles.find((item) => isSoapTrafficProfileCompatible(item));
    if (!replacement) return;

    asmxTrafficHandledRef.current = true;
    asmxTrafficRestoreRef.current = {
      beforeRawJSON: form.trafficProfileJSON,
      beforeSelectedTrafficProfileID: form.selectedTrafficProfileID,
      appliedRawJSON: serializeTrafficProfile(replacement),
      appliedSelectedTrafficProfileID: replacement.id,
    };
    applyAutomaticTrafficProfile(replacement);
  }, [
    open,
    form.isEdit,
    form.trafficProfileJSON,
    form.selectedTrafficProfileID,
    isAsmxCreate,
    trafficProfiles,
    parsedTrafficProfile,
    applyAutomaticTrafficSnapshot,
    applyAutomaticTrafficProfile,
  ]);

  const handleSelectTrafficProfile = useCallback(
    (profile: TrafficProfile | null) => {
      if (!profile) {
        setSelectedTrafficProfileID('');
        return;
      }
      setValidTrafficProfile(profile);
      setSelectedTrafficProfileID(profile.id);
      setShowTrafficProfile(true);
    },
    [setValidTrafficProfile, setSelectedTrafficProfileID, setShowTrafficProfile]
  );

  const syncTrafficGate = useCallback(() => {
    syncTrafficGatePatch(previewPatch);
  }, [syncTrafficGatePatch, previewPatch]);

  const handleSubmit = useCallback(
    (enterAfter: boolean) =>
      submitForm(enterAfter, previewDraftId || undefined, probeToken || undefined),
    [submitForm, previewDraftId, probeToken]
  );

  return {
    isEdit: form.isEdit,
    isBusy: form.isBusy,
    localSite: form.localSite,
    groupOptions: form.groupOptions,
    name: form.name,
    setName: form.setName,
    groupId: form.groupId,
    setGroupId: form.setGroupId,
    runtime: form.runtime,
    endpoint: form.endpoint,
    setEndpoint: form.setEndpoint,
    endpointError: form.endpointError,
    configurationError: form.configurationError,
    proxyMode: form.proxyMode,
    setProxyMode: form.setProxyMode,
    proxyUrl: form.proxyUrl,
    setProxyUrl: form.setProxyUrl,
    proxySiteId: form.proxySiteId,
    setProxySiteId: form.setProxySiteId,
    proxyError: form.proxyError,
    maxHopDepth: form.maxHopDepth,
    allSites: form.allSites,
    tlsVerify: form.tlsVerify,
    setTlsVerify: form.setTlsVerify,
    caCertPem: form.caCertPem,
    setCaCertPem: form.setCaCertPem,
    tlsFingerprint: form.tlsFingerprint,
    setTlsFingerprint: form.setTlsFingerprint,
    tlsJa3: form.tlsJa3,
    setTlsJa3: form.setTlsJa3,
    tlsJa3Error: form.tlsJa3Error,
    showAdvancedTLS: form.showAdvancedTLS,
    setShowAdvancedTLS: form.setShowAdvancedTLS,
    headerRows: form.headerRows,
    setHeaderRows: form.setHeaderRows,
    showCustomHeaders: form.showCustomHeaders,
    setShowCustomHeaders: form.setShowCustomHeaders,
    queryParamRows: form.queryParamRows,
    setQueryParamRows: form.setQueryParamRows,
    showCustomQueryParams: form.showCustomQueryParams,
    setShowCustomQueryParams: form.setShowCustomQueryParams,
    hasKeyValueError: form.hasKeyValueError,
    nextRowId: form.nextRowId,
    trafficProfiles: form.trafficProfiles,
    setTrafficProfiles: form.setTrafficProfiles,
    profilesError: form.profilesError,
    profilesErrorRaw: form.profilesErrorRaw,
    trafficProfileJSON: form.trafficProfileJSON,
    trafficJsonError: form.trafficJsonError,
    trafficRawHttpError: form.trafficRawHttpError,
    setTrafficRawHttpError: form.setTrafficRawHttpError,
    trafficProfileMode: form.trafficProfileMode,
    setTrafficProfileMode: form.setTrafficProfileMode,
    selectedTrafficProfileID: form.selectedTrafficProfileID,
    showTrafficProfile: form.showTrafficProfile,
    setShowTrafficProfile: form.setShowTrafficProfile,
    parsedTrafficProfile: form.parsedTrafficProfile,
    relayPipelines: form.relayPipelines,
    relayPipelineId: form.relayPipelineId,
    relayVars: form.relayVars,
    relayVarsError: form.relayVarsError,
    handleSelectRelayPipeline: form.handleSelectRelayPipeline,
    handleChangeRelayVar: form.handleChangeRelayVar,
    referencedSiteCount: form.referencedSiteCount,
    lockedTrafficProfileIds: form.lockedTrafficProfileIds,
    advancedConfiguredCount: form.advancedConfiguredCount,
    editedProfileDirtyForScript: preview.editedProfileDirtyForScript,
    handleSelectTrafficProfile,
    handleChangeTrafficProfile: form.handleChangeTrafficProfile,
    handleChangeTrafficRawJSON: form.handleChangeTrafficRawJSON,
    handleResetToLastValidJSON: form.handleResetToLastValidJSON,
    handleApplyTrafficProfileToSite: form.handleApplyTrafficProfileToSite,
    handleRegenerateForEditedProfile: preview.handleRegenerateForEditedProfile,
    javaGenAvailable: preview.javaGenAvailable,
    javaGenStatusLoading: preview.javaGenStatusLoading,
    javaGenPackers: preview.javaGenPackers,
    javaGenServers: preview.javaGenServers,
    javaGenMode: preview.javaGenMode,
    setJavaGenMode: preview.setJavaGenMode,
    javaOpts: preview.javaOpts,
    setJavaOpts: preview.setJavaOpts,
    isJavaOptsDirty: preview.isJavaOptsDirty,
    generatedJavaOptsKey: preview.generatedJavaOptsKey,
    setGeneratedJavaOptsKey: preview.setGeneratedJavaOptsKey,
    dotnetGenMode: preview.dotnetGenMode,
    setDotnetGenMode: preview.setDotnetGenMode,
    dotnetOpts: preview.dotnetOpts,
    setDotnetOpts: preview.setDotnetOpts,
    isDotNetOptsDirty: preview.isDotNetOptsDirty,
    generatedDotNetOptsKey: preview.generatedDotNetOptsKey,
    setGeneratedDotNetOptsKey: preview.setGeneratedDotNetOptsKey,
    isBuiltinDirty: preview.isBuiltinDirty,
    generatedBuiltinKey: preview.generatedBuiltinKey,
    setGeneratedBuiltinKey: preview.setGeneratedBuiltinKey,
    draftId: preview.draftId,
    scriptProfile: preview.scriptProfile,
    setScriptProfile: preview.setScriptProfile,
    dotnetTargetVersion: preview.dotnetTargetVersion,
    setDotnetTargetVersion: preview.setDotnetTargetVersion,
    script: preview.script,
    setScript: preview.setScript,
    scriptLoading: preview.scriptLoading,
    scriptError: preview.scriptError,
    scriptErrorRaw: preview.scriptErrorRaw,
    scriptExported: preview.scriptExported,
    guideTab: preview.guideTab,
    setGuideTab: preview.setGuideTab,
    savingMode: form.savingMode,
    rotatingKey: preview.rotatingKey,
    rotateConfirmOpen: preview.rotateConfirmOpen,
    setRotateConfirmOpen: preview.setRotateConfirmOpen,
    redeployRequiredFilename: preview.redeployRequiredFilename,
    runtimeReexportNotice: preview.runtimeReexportNotice,
    discardConfirmOpen: form.discardConfirmOpen,
    setDiscardConfirmOpen: form.setDiscardConfirmOpen,
    confirmDiscard: form.confirmDiscard,
    error: form.error,
    setError: form.setError,
    testState: connTest.testState,
    setTestState: connTest.setTestState,
    resetTestState: connTest.resetTestState,
    testAbortRef: connTest.testAbortRef,
    selectRuntimeForCreate: preview.selectRuntimeForCreate,
    refreshPreviewForRuntime: preview.refreshPreviewForRuntime,
    syncTrafficGate,
    handleTestConnection: connTest.handleTestConnection,
    hopUpgradePrompt: connTest.hopUpgradePrompt,
    dismissHopUpgradePrompt: connTest.dismissHopUpgradePrompt,
    confirmHopUpgradeAndRetry: connTest.confirmHopUpgradeAndRetry,
    handleConfirmCredential: form.handleConfirmCredential,
    handleRotateKeyConfirm: preview.handleRotateKeyConfirm,
    handleSubmit,
    handleDownloadScript: preview.handleDownloadScript,
    handleCopyScript: preview.handleCopyScript,
    hasUnsavedChanges: form.hasUnsavedChanges,
    requestClose: form.requestClose,
    closeWithDraftStash: form.closeWithDraftStash,
    restoredShowAdvanced: form.restoredShowAdvanced,
    restoredHasTrafficProfile: form.restoredHasTrafficProfile,
  };
}

export type SiteConfigController = ReturnType<typeof useSiteConfigController>;
