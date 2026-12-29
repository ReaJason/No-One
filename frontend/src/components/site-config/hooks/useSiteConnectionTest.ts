import { useCallback, useEffect, useRef, useState } from 'react';

import { api, formatErrorHint, runtimesMatch } from '@/api';
import type { ConnectionTestState } from '@/components/site-config/ConnectionTestBar';
import {
  keyValueRowsToRecord,
  type KeyValueRow,
} from '@/components/site-config/KeyValueListEditor';
import { useI18n } from '@/lib/i18n';
import {
  extractHopUpgradeConflict,
  resolveSiteProxyMode,
  type HopUpgradeConflict,
} from '@/lib/site/siteProxy';
import { trafficProtocolForEndpoint } from '@/lib/traffic/trafficProfile';
import { postSyncMessage } from '@/lib/windowSync';
import { filterRelayVarsForSubmit } from '@/components/relay-pipelines/relayPipelineUtils';
import {
  DEFAULT_GROUP_ID,
  type RelayPipelineSpec,
  type RuntimeType,
  type Site,
  type SiteProxyMode,
  type TrafficProfile,
} from '@/types';

interface UseSiteConnectionTestParams {
  open: boolean;
  isEdit: boolean;
  localSite: Site | null;
  setLocalSite: (site: Site | null) => void;
  allSites: readonly Site[];
  name: string;
  groupId: string;
  runtime: RuntimeType;
  endpoint: string;
  proxyMode: SiteProxyMode;
  proxyUrl: string;
  proxySiteId: string;
  proxyError: string;
  tlsVerify: boolean;
  caCertPem: string;
  tlsFingerprint: string;
  tlsJa3: string;
  tlsJa3Error: string;
  headerRows: KeyValueRow[];
  initialHeadersJSON: string;
  setInitialHeadersJSON: (val: string) => void;
  queryParamRows: KeyValueRow[];
  initialQueryParamsJSON: string;
  setInitialQueryParamsJSON: (val: string) => void;
  trafficProfileJSON: string;
  initialTrafficProfileJSON: string;
  setInitialTrafficProfileJSON: (val: string) => void;
  trafficJsonError: string;
  trafficRawHttpError: boolean;
  parsedTrafficProfile: TrafficProfile | undefined;
  selectedTrafficProfileID: string;
  relayPipelineId: string;
  selectedRelayPipeline: RelayPipelineSpec | null;
  initialRelayPipelineId: string;
  setInitialRelayPipelineId: (val: string) => void;
  relayVars: Record<string, string>;
  initialRelayVarsJSON: string;
  setInitialRelayVarsJSON: (val: string) => void;
  relayVarsError: string;
  draftId: string;
  setError: (err: string) => void;
  onUpdated?: (site: Site, options?: { skipAutoProbe?: boolean }) => Promise<void> | void;
}

export function useSiteConnectionTest({
  open,
  isEdit,
  localSite,
  setLocalSite,
  allSites,
  name,
  groupId,
  runtime,
  endpoint,
  proxyMode,
  proxyUrl,
  proxySiteId,
  proxyError,
  tlsVerify,
  caCertPem,
  tlsFingerprint,
  tlsJa3,
  tlsJa3Error,
  headerRows,
  initialHeadersJSON,
  setInitialHeadersJSON,
  queryParamRows,
  initialQueryParamsJSON,
  setInitialQueryParamsJSON,
  trafficProfileJSON,
  initialTrafficProfileJSON,
  setInitialTrafficProfileJSON,
  trafficJsonError,
  trafficRawHttpError,
  parsedTrafficProfile,
  selectedTrafficProfileID,
  relayPipelineId,
  selectedRelayPipeline,
  initialRelayPipelineId,
  setInitialRelayPipelineId,
  relayVars,
  initialRelayVarsJSON,
  setInitialRelayVarsJSON,
  relayVarsError,
  draftId,
  setError,
  onUpdated,
}: UseSiteConnectionTestParams) {
  const { t } = useI18n();
  const [testState, setTestState] = useState<ConnectionTestState>({
    status: 'idle',
    elapsedMs: 0,
  });
  const [probeToken, setProbeToken] = useState('');
  const [hopUpgradePrompt, setHopUpgradePrompt] = useState<HopUpgradeConflict | null>(null);
  const testAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    if (!open) {
      testAbortRef.current?.abort();
      testAbortRef.current = null;
      setTestState({ status: 'idle', elapsedMs: 0 });
      setProbeToken('');
      setHopUpgradePrompt(null);
      return;
    }
    setTestState({ status: 'idle', elapsedMs: 0 });
    setProbeToken('');
    setHopUpgradePrompt(null);
  }, [open]);

  // Live elapsed timer during connection test
  useEffect(() => {
    if (testState.status !== 'testing') return;
    const started = Date.now();
    const id = window.setInterval(() => {
      setTestState((prev) =>
        prev.status === 'testing' ? { ...prev, elapsedMs: Date.now() - started } : prev
      );
    }, 100);
    return () => window.clearInterval(id);
  }, [testState.status]);

  const resetTestState = useCallback(() => {
    const active = testAbortRef.current;
    testAbortRef.current = null;
    active?.abort();
    setTestState({ status: 'idle', elapsedMs: 0 });
    setProbeToken('');
    setHopUpgradePrompt(null);
  }, []);

  const handleTestConnection = useCallback(
    async (options?: { allowHopUpgrade?: boolean }) => {
      if (!endpoint.trim()) {
        setTestState({ status: 'error', elapsedMs: 0, errorText: t('modal.test_need_endpoint') });
        return;
      }
      if (proxyError) {
        setTestState({ status: 'error', elapsedMs: 0, errorText: proxyError });
        return;
      }
      if (tlsJa3Error) {
        setTestState({ status: 'error', elapsedMs: 0, errorText: tlsJa3Error });
        return;
      }
      if (trafficJsonError || trafficRawHttpError) {
        setTestState({
          status: 'error',
          elapsedMs: 0,
          errorText: trafficJsonError || t('tp.json_error_title'),
        });
        return;
      }
      const isDubboEndpointPrecheck = trafficProtocolForEndpoint(endpoint) === 'dubbo';
      if (!isDubboEndpointPrecheck && relayVarsError) {
        setTestState({
          status: 'error',
          elapsedMs: 0,
          errorText: relayVarsError,
        });
        return;
      }
      testAbortRef.current?.abort();
      const ctrl = new AbortController();
      testAbortRef.current = ctrl;
      const isStale = () => testAbortRef.current !== ctrl || ctrl.signal.aborted;
      setError('');
      setProbeToken('');
      setHopUpgradePrompt(null);
      setTestState({ status: 'testing', elapsedMs: 0 });

      const isDubboEndpoint = trafficProtocolForEndpoint(endpoint) === 'dubbo';
      const customHeadersRec = keyValueRowsToRecord(headerRows);
      const headersDirty = JSON.stringify(customHeadersRec) !== initialHeadersJSON;
      const customQueryRec = isDubboEndpoint ? {} : keyValueRowsToRecord(queryParamRows);
      const queryDirty = JSON.stringify(customQueryRec) !== initialQueryParamsJSON;
      const effectiveRelayId = isDubboEndpoint ? '' : relayPipelineId.trim();
      const effectiveRelayVars = effectiveRelayId
        ? filterRelayVarsForSubmit(selectedRelayPipeline?.inputs, relayVars)
        : {};
      const relayDirty =
        effectiveRelayId !== initialRelayPipelineId ||
        JSON.stringify(relayVars) !== initialRelayVarsJSON;
      const resolvedProxyUrl = proxyMode === 'external_proxy' ? proxyUrl : '';
      const resolvedProxySiteId = proxyMode === 'site_proxy' ? proxySiteId.trim() : '';
      const started = Date.now();
      let checkedSiteId: string | null = null;

      try {
        if (isEdit && localSite) {
          const dirty =
            name !== localSite.name ||
            groupId !== (localSite.group_id || DEFAULT_GROUP_ID) ||
            runtime !== localSite.runtime ||
            endpoint !== (localSite.endpoint || '') ||
            proxyMode !== resolveSiteProxyMode(localSite) ||
            resolvedProxyUrl !== (localSite.proxy_url || '') ||
            resolvedProxySiteId !== (localSite.proxy_site_id || '') ||
            tlsVerify !== localSite.tls_verify ||
            caCertPem !== (localSite.ca_cert_pem || '') ||
            tlsFingerprint !== (localSite.tls_fingerprint || '') ||
            tlsJa3 !== (localSite.tls_ja3 || '') ||
            headersDirty ||
            queryDirty ||
            trafficProfileJSON !== initialTrafficProfileJSON ||
            relayDirty;
          let targetSite = localSite;
          if (dirty) {
            const updatePayload: Parameters<typeof api.updateSite>[1] = {
              name: name.trim() || localSite.name,
              group_id: groupId,
              runtime,
              endpoint,
              proxy_mode: proxyMode,
              proxy_url: resolvedProxyUrl,
              proxy_site_id: resolvedProxySiteId,
              tls_verify: tlsVerify,
              ca_cert_pem: caCertPem,
              tls_fingerprint: tlsFingerprint.trim(),
              tls_ja3: tlsJa3.trim(),
            };
            if (headersDirty) updatePayload.custom_headers = customHeadersRec;
            if (queryDirty || isDubboEndpoint) updatePayload.custom_query_params = customQueryRec;
            if (trafficProfileJSON !== initialTrafficProfileJSON) {
              updatePayload.traffic_profile = parsedTrafficProfile;
              updatePayload.traffic_profile_id = selectedTrafficProfileID || undefined;
            }
            if (relayDirty) {
              updatePayload.relay_pipeline_id = effectiveRelayId;
              updatePayload.relay_vars = effectiveRelayVars;
            }
            const { site: updated } = await api.updateSite(localSite.id, updatePayload);
            if (isStale()) return;
            targetSite = updated;
            setLocalSite(updated);
            if (headersDirty) setInitialHeadersJSON(JSON.stringify(customHeadersRec));
            if (queryDirty) setInitialQueryParamsJSON(JSON.stringify(customQueryRec));
            if (trafficProfileJSON !== initialTrafficProfileJSON) {
              setInitialTrafficProfileJSON(trafficProfileJSON);
            }
            if (relayDirty) {
              setInitialRelayPipelineId(effectiveRelayId);
              setInitialRelayVarsJSON(JSON.stringify(relayVars));
            }
            await onUpdated?.(updated);
            if (isStale()) return;
            if (!updated.credential_bound) {
              setTestState({
                status: 'error',
                elapsedMs: Date.now() - started,
                errorText: t('modal.test_need_rebind'),
              });
              return;
            }
          }
          checkedSiteId = targetSite.id;
          const res = await api.checkConnection(targetSite.id, ctrl.signal, {
            allowHopUpgrade: options?.allowHopUpgrade,
          });
          if (isStale()) return;
          setLocalSite(res.site);
          await onUpdated?.(res.site);
          if (isStale()) return;
          setTestState({
            status: 'ok',
            elapsedMs: Date.now() - started,
            rttMs: res.rtt_ms ?? Date.now() - started,
            runtimeReported: res.runtime_reported,
            runtimeMatch: runtimesMatch(runtime, res.runtime_reported),
          });
        } else {
          const testPayload: Parameters<typeof api.testDraftConnection>[0] = {
            runtime,
            endpoint,
            proxy_mode: proxyMode,
            proxy_url: resolvedProxyUrl,
            proxy_site_id: resolvedProxySiteId,
            ...(options?.allowHopUpgrade ? { allow_hop_upgrade: true } : {}),
            tls_verify: tlsVerify,
            ca_cert_pem: caCertPem,
            tls_fingerprint: tlsFingerprint.trim(),
            tls_ja3: tlsJa3.trim(),
          };
          if (draftId) {
            testPayload.draft_id = draftId;
          }
          if (Object.keys(customHeadersRec).length > 0) {
            testPayload.custom_headers = customHeadersRec;
          }
          if (isDubboEndpoint) {
            testPayload.custom_query_params = {};
          } else if (Object.keys(customQueryRec).length > 0) {
            testPayload.custom_query_params = customQueryRec;
          }
          if (parsedTrafficProfile) {
            testPayload.traffic_profile = parsedTrafficProfile;
          }
          if (selectedTrafficProfileID) {
            testPayload.traffic_profile_id = selectedTrafficProfileID;
          }
          if (effectiveRelayId) {
            testPayload.relay_pipeline_id = effectiveRelayId;
            if (Object.keys(effectiveRelayVars).length > 0) {
              testPayload.relay_vars = effectiveRelayVars;
            }
          }
          const res = await api.testDraftConnection(testPayload, ctrl.signal);
          if (isStale()) return;
          setProbeToken(res.probe_token || '');
          setTestState({
            status: 'ok',
            elapsedMs: Date.now() - started,
            rttMs: res.rtt_ms,
            runtimeReported: res.runtime_reported,
            runtimeMatch: res.runtime_match,
          });
        }
      } catch (err) {
        if (testAbortRef.current !== ctrl) return;
        setProbeToken('');
        if (ctrl.signal.aborted) {
          setTestState({ status: 'idle', elapsedMs: 0 });
          return;
        }
        if (checkedSiteId) {
          try {
            const latest = await api.getSite(checkedSiteId);
            if (isStale()) return;
            setLocalSite(latest.site);
            await onUpdated?.(latest.site, { skipAutoProbe: true });
            if (isStale()) return;
          } catch {
            postSyncMessage({ type: 'sites-changed', siteId: checkedSiteId });
          }
        }
        if (isStale()) return;
        const hopConflict = extractHopUpgradeConflict(err, allSites);
        if (hopConflict && !options?.allowHopUpgrade) {
          setHopUpgradePrompt(hopConflict);
          setTestState({ status: 'idle', elapsedMs: 0 });
          return;
        }
        setTestState({
          status: 'error',
          elapsedMs: Date.now() - started,
          errorText: formatErrorHint(err),
          errorRaw: err,
        });
      } finally {
        if (testAbortRef.current === ctrl) {
          testAbortRef.current = null;
        }
      }
    },
    [
      endpoint,
      proxyError,
      tlsJa3Error,
      trafficJsonError,
      trafficRawHttpError,
      setError,
      headerRows,
      initialHeadersJSON,
      queryParamRows,
      initialQueryParamsJSON,
      isEdit,
      localSite,
      allSites,
      name,
      groupId,
      runtime,
      proxyMode,
      proxyUrl,
      proxySiteId,
      tlsVerify,
      caCertPem,
      tlsFingerprint,
      tlsJa3,
      trafficProfileJSON,
      initialTrafficProfileJSON,
      parsedTrafficProfile,
      selectedTrafficProfileID,
      relayPipelineId,
      selectedRelayPipeline,
      initialRelayPipelineId,
      setInitialRelayPipelineId,
      relayVars,
      initialRelayVarsJSON,
      setInitialRelayVarsJSON,
      relayVarsError,
      setLocalSite,
      setInitialHeadersJSON,
      setInitialQueryParamsJSON,
      setInitialTrafficProfileJSON,
      onUpdated,
      draftId,
      t,
    ]
  );

  const dismissHopUpgradePrompt = useCallback(() => {
    setHopUpgradePrompt(null);
  }, []);

  const confirmHopUpgradeAndRetry = useCallback(() => {
    setHopUpgradePrompt(null);
    void handleTestConnection({ allowHopUpgrade: true });
  }, [handleTestConnection]);

  return {
    testState,
    setTestState,
    probeToken,
    testAbortRef,
    resetTestState,
    handleTestConnection,
    hopUpgradePrompt,
    dismissHopUpgradePrompt,
    confirmHopUpgradeAndRetry,
  };
}
