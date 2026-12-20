import { useCallback, useEffect, useRef, useState } from 'react';

import { api, formatErrorHint, runtimesMatch } from '@/api';
import type { ConnectionTestState } from '@/components/site-config/ConnectionTestBar';
import {
  keyValueRowsToRecord,
  type KeyValueRow,
} from '@/components/site-config/KeyValueListEditor';
import { useI18n } from '@/lib/i18n';
import { postSyncMessage } from '@/lib/windowSync';
import { DEFAULT_GROUP_ID, type RuntimeType, type Site, type TrafficProfile } from '@/types';

interface UseSiteConnectionTestParams {
  open: boolean;
  isEdit: boolean;
  localSite: Site | null;
  setLocalSite: (site: Site | null) => void;
  name: string;
  groupId: string;
  runtime: RuntimeType;
  endpoint: string;
  proxyUrl: string;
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
  draftId: string;
  setError: (err: string) => void;
  onUpdated?: (site: Site, options?: { skipAutoProbe?: boolean }) => Promise<void> | void;
}

export function useSiteConnectionTest({
  open,
  isEdit,
  localSite,
  setLocalSite,
  name,
  groupId,
  runtime,
  endpoint,
  proxyUrl,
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
  draftId,
  setError,
  onUpdated,
}: UseSiteConnectionTestParams) {
  const { t } = useI18n();
  const [testState, setTestState] = useState<ConnectionTestState>({
    status: 'idle',
    elapsedMs: 0,
  });
  const testAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    if (!open) {
      testAbortRef.current?.abort();
      testAbortRef.current = null;
      setTestState({ status: 'idle', elapsedMs: 0 });
      return;
    }
    setTestState({ status: 'idle', elapsedMs: 0 });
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
  }, []);

  const handleTestConnection = useCallback(async () => {
    if (!endpoint.trim()) {
      setTestState({ status: 'error', elapsedMs: 0, errorText: t('modal.test_need_endpoint') });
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
    testAbortRef.current?.abort();
    const ctrl = new AbortController();
    testAbortRef.current = ctrl;
    const isStale = () => testAbortRef.current !== ctrl || ctrl.signal.aborted;
    setError('');
    setTestState({ status: 'testing', elapsedMs: 0 });

    const customHeadersRec = keyValueRowsToRecord(headerRows);
    const headersDirty = JSON.stringify(customHeadersRec) !== initialHeadersJSON;
    const customQueryRec = keyValueRowsToRecord(queryParamRows);
    const queryDirty = JSON.stringify(customQueryRec) !== initialQueryParamsJSON;
    const started = Date.now();
    let checkedSiteId: string | null = null;

    try {
      if (isEdit && localSite) {
        const dirty =
          name !== localSite.name ||
          groupId !== (localSite.group_id || DEFAULT_GROUP_ID) ||
          runtime !== localSite.runtime ||
          endpoint !== (localSite.endpoint || '') ||
          proxyUrl !== (localSite.proxy_url || '') ||
          tlsVerify !== localSite.tls_verify ||
          caCertPem !== (localSite.ca_cert_pem || '') ||
          tlsFingerprint !== (localSite.tls_fingerprint || '') ||
          tlsJa3 !== (localSite.tls_ja3 || '') ||
          headersDirty ||
          queryDirty ||
          trafficProfileJSON !== initialTrafficProfileJSON;
        let targetSite = localSite;
        if (dirty) {
          const updatePayload: Parameters<typeof api.updateSite>[1] = {
            name: name.trim() || localSite.name,
            group_id: groupId,
            runtime,
            endpoint,
            proxy_url: proxyUrl,
            tls_verify: tlsVerify,
            ca_cert_pem: caCertPem,
            tls_fingerprint: tlsFingerprint.trim(),
            tls_ja3: tlsJa3.trim(),
          };
          if (headersDirty) updatePayload.custom_headers = customHeadersRec;
          if (queryDirty) updatePayload.custom_query_params = customQueryRec;
          if (trafficProfileJSON !== initialTrafficProfileJSON) {
            updatePayload.traffic_profile = parsedTrafficProfile;
            updatePayload.traffic_profile_id = selectedTrafficProfileID || undefined;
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
        const res = await api.checkConnection(targetSite.id, ctrl.signal);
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
          proxy_url: proxyUrl,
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
        if (Object.keys(customQueryRec).length > 0) {
          testPayload.custom_query_params = customQueryRec;
        }
        if (parsedTrafficProfile) {
          testPayload.traffic_profile = parsedTrafficProfile;
        }
        if (selectedTrafficProfileID) {
          testPayload.traffic_profile_id = selectedTrafficProfileID;
        }
        const res = await api.testDraftConnection(testPayload, ctrl.signal);
        if (isStale()) return;
        setTestState({
          status: 'ok',
          elapsedMs: Date.now() - started,
          rttMs: res.rtt_ms,
          runtimeReported: res.runtime_reported,
          runtimeMatch: res.runtime_match,
        });
      }
    } catch (err) {
      if (isStale()) return;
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
  }, [
    endpoint,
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
    name,
    groupId,
    runtime,
    proxyUrl,
    tlsVerify,
    caCertPem,
    tlsFingerprint,
    tlsJa3,
    trafficProfileJSON,
    initialTrafficProfileJSON,
    parsedTrafficProfile,
    selectedTrafficProfileID,
    setLocalSite,
    setInitialHeadersJSON,
    setInitialQueryParamsJSON,
    setInitialTrafficProfileJSON,
    onUpdated,
    draftId,
    t,
  ]);

  return {
    testState,
    setTestState,
    testAbortRef,
    resetTestState,
    handleTestConnection,
  };
}
