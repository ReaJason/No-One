import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { api, formatErrorHint } from '@/api';
import {
  clearCreateSiteDraft,
  consumeCreateSiteDraft,
  stashCreateSiteDraft,
} from '@/components/site-config/createSiteDraft';
import {
  consumePendingPairGeneratorPreference,
  saveSiteGeneratorPreference,
  stashPendingPairGeneratorPreference,
} from '@/components/site-config/siteGeneratorPrefs';
import {
  keyValueRowsToRecord,
  recordToKeyValueRows,
  validateKeyValueRows,
  type KeyValueRow,
} from '@/components/site-config/KeyValueListEditor';
import { pushToast } from '@/components/ui/toast';
import { validateEndpointUrl } from '@/lib/endpointUrl';
import { useI18n } from '@/lib/i18n';
import { doesHeaderValueSatisfyGatePatch } from '@/lib/java/javaTrafficGate';
import { DEFAULT_RUNTIME } from '@/lib/runtimeMeta';
import { flattenGroupOptions } from '@/lib/site/siteGroups';
import {
  computeSiteProxyChain,
  DEFAULT_MAX_HOP_DEPTH,
  resolveSiteProxyMode,
} from '@/lib/site/siteProxy';
import { validateJA3Input } from '@/lib/tlsFingerprint';
import {
  effectiveTrafficProtocol,
  isRuntimeWebSocketSupported,
  parseTrafficProfileJSON,
  serializeTrafficProfile,
  trafficProtocolForEndpoint,
} from '@/lib/traffic/trafficProfile';
import {
  filterRelayVarsForSubmit,
  findMissingRequiredRelayInputs,
  resolveRelayInputVars,
} from '@/components/relay-pipelines/relayPipelineUtils';
import {
  DEFAULT_GROUP_ID,
  type ConnectionPatch,
  type RelayPipelineSpec,
  type RuntimeType,
  type Site,
  type SiteGroup,
  type SiteProxyMode,
  type TrafficProfile,
} from '@/types';

export interface SiteFormInitParams {
  open: boolean;
  site?: Site | null;
  groups?: SiteGroup[];
  allSites?: Site[];
  defaultGroupId?: string | null;
  defaultRuntime?: RuntimeType;
  defaultTrafficProfileId?: string;
  defaultTrafficProfile?: TrafficProfile;
  defaultConnectionPatch?: ConnectionPatch;
  extraDirty?: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated?: (site: Site, options: { enterAfter: boolean }) => Promise<void> | void;
  onUpdated?: (site: Site) => Promise<void> | void;
}

export function useSiteFormState({
  open,
  site = null,
  groups = [],
  allSites = [],
  defaultGroupId = null,
  defaultRuntime,
  defaultTrafficProfileId,
  defaultTrafficProfile,
  defaultConnectionPatch,
  extraDirty = false,
  onOpenChange,
  onCreated,
  onUpdated,
}: SiteFormInitParams) {
  const { t } = useI18n();
  const defaultGroupLabel = t('groups.default_name');
  const isEdit = Boolean(site);
  const initialRuntime = defaultRuntime ?? DEFAULT_RUNTIME;

  const [name, setName] = useState('');
  const [groupId, setGroupId] = useState<string>(DEFAULT_GROUP_ID);
  const [runtime, setRuntime] = useState<RuntimeType>(initialRuntime);
  const [endpoint, setEndpoint] = useState('');
  const [proxyMode, setProxyModeRaw] = useState<SiteProxyMode>('direct');
  const [proxyUrl, setProxyUrlRaw] = useState('');
  const [proxySiteId, setProxySiteIdRaw] = useState('');
  const [maxHopDepth, setMaxHopDepth] = useState(DEFAULT_MAX_HOP_DEPTH);
  const [tlsVerify, setTlsVerify] = useState(false);
  const [caCertPem, setCaCertPem] = useState('');
  const [tlsFingerprint, setTlsFingerprintRaw] = useState('');
  const [tlsJa3, setTlsJa3Raw] = useState('');
  const [showAdvancedTLS, setShowAdvancedTLS] = useState(false);

  const [headerRows, setHeaderRowsRaw] = useState<KeyValueRow[]>([]);
  const [initialHeadersJSON, setInitialHeadersJSON] = useState('{}');
  const [showCustomHeaders, setShowCustomHeaders] = useState(false);

  const [queryParamRows, setQueryParamRowsRaw] = useState<KeyValueRow[]>([]);
  const [initialQueryParamsJSON, setInitialQueryParamsJSON] = useState('{}');
  const [showCustomQueryParams, setShowCustomQueryParams] = useState(false);

  const [trafficProfiles, setTrafficProfiles] = useState<TrafficProfile[]>([]);
  const [profilesErrorRaw, setProfilesErrorRaw] = useState<unknown>(null);
  const [trafficProfileJSON, setTrafficProfileJSON] = useState('');
  const [lastValidTrafficJSON, setLastValidTrafficJSON] = useState('');
  const [initialTrafficProfileJSON, setInitialTrafficProfileJSON] = useState('');
  const [trafficJsonError, setTrafficJsonError] = useState('');
  const [trafficRawHttpError, setTrafficRawHttpError] = useState(false);
  const [trafficProfileMode, setTrafficProfileMode] = useState<'structured' | 'json'>('structured');
  const [selectedTrafficProfileID, setSelectedTrafficProfileIDRaw] = useState('');
  const [showTrafficProfile, setShowTrafficProfile] = useState(false);

  const [relayPipelines, setRelayPipelines] = useState<RelayPipelineSpec[]>([]);
  const [relayPipelineId, setRelayPipelineIdRaw] = useState('');
  const [initialRelayPipelineId, setInitialRelayPipelineId] = useState('');
  const [relayVars, setRelayVarsRaw] = useState<Record<string, string>>({});
  const [initialRelayVarsJSON, setInitialRelayVarsJSON] = useState('{}');
  const relayVarsByPipelineRef = useRef<Record<string, Record<string, string>>>({});

  const [savingMode, setSavingMode] = useState<'none' | 'save' | 'enter'>('none');
  const [discardConfirmOpen, setDiscardConfirmOpen] = useState(false);
  const [error, setError] = useState('');
  const [localSite, setLocalSite] = useState<Site | null>(site);
  const [restoredShowAdvanced, setRestoredShowAdvanced] = useState(false);
  const [restoredHasTrafficProfile, setRestoredHasTrafficProfile] = useState(false);

  const rowIdRef = useRef(1);
  const detailSeqRef = useRef(0);
  const headersTouchedRef = useRef(false);
  const queryTouchedRef = useRef(false);
  const trafficTouchedRef = useRef(false);
  const proxyTouchedRef = useRef(false);
  const tlsTouchedRef = useRef(false);
  const relayTouchedRef = useRef(false);
  const pendingCloseActionRef = useRef<(() => void) | null>(null);
  const lastSyncedGatePatchRef = useRef<ConnectionPatch | undefined>(undefined);
  const nextRowId = useCallback(() => rowIdRef.current++, []);

  const setProxyMode = useCallback((value: React.SetStateAction<SiteProxyMode>) => {
    proxyTouchedRef.current = true;
    setProxyModeRaw(value);
  }, []);

  const setProxyUrl = useCallback((value: React.SetStateAction<string>) => {
    proxyTouchedRef.current = true;
    setProxyUrlRaw(value);
  }, []);

  const setProxySiteId = useCallback((value: React.SetStateAction<string>) => {
    proxyTouchedRef.current = true;
    setProxySiteIdRaw(value);
  }, []);

  const setTlsFingerprint = useCallback((value: React.SetStateAction<string>) => {
    tlsTouchedRef.current = true;
    setTlsFingerprintRaw(value);
  }, []);

  const setTlsJa3 = useCallback((value: React.SetStateAction<string>) => {
    tlsTouchedRef.current = true;
    setTlsJa3Raw(value);
  }, []);

  const setHeaderRows = useCallback((value: React.SetStateAction<KeyValueRow[]>) => {
    headersTouchedRef.current = true;
    setHeaderRowsRaw(value);
  }, []);

  const setQueryParamRows = useCallback((value: React.SetStateAction<KeyValueRow[]>) => {
    queryTouchedRef.current = true;
    setQueryParamRowsRaw(value);
  }, []);

  const setSelectedTrafficProfileID = useCallback((value: React.SetStateAction<string>) => {
    trafficTouchedRef.current = true;
    setSelectedTrafficProfileIDRaw(value);
  }, []);

  const selectedRelayPipeline = useMemo(
    () => relayPipelines.find((item) => item.id === relayPipelineId) || null,
    [relayPipelines, relayPipelineId]
  );

  const handleSelectRelayPipeline = useCallback(
    (nextPipelineId: string) => {
      relayTouchedRef.current = true;
      if (relayPipelineId) {
        relayVarsByPipelineRef.current[relayPipelineId] = { ...relayVars };
      }
      setRelayPipelineIdRaw(nextPipelineId);
      if (!nextPipelineId) {
        setRelayVarsRaw({});
        return;
      }
      const nextPipeline = relayPipelines.find((item) => item.id === nextPipelineId) || null;
      const stashedForPipeline = relayVarsByPipelineRef.current[nextPipelineId];
      setRelayVarsRaw(resolveRelayInputVars(nextPipeline?.inputs, stashedForPipeline));
    },
    [relayPipelineId, relayVars, relayPipelines]
  );

  const handleChangeRelayVar = useCallback(
    (key: string, value: string) => {
      relayTouchedRef.current = true;
      setRelayVarsRaw((prev) => {
        const next = { ...prev, [key]: value };
        if (relayPipelineId) {
          relayVarsByPipelineRef.current[relayPipelineId] = next;
        }
        return next;
      });
    },
    [relayPipelineId]
  );

  const relayVarsError = useMemo(() => {
    if (!relayPipelineId || !selectedRelayPipeline) return '';
    const missing = findMissingRequiredRelayInputs(selectedRelayPipeline.inputs, relayVars);
    if (missing.length === 0) return '';
    return t('relay.input_required_error', {
      label: missing[0].label || missing[0].key,
    });
  }, [relayPipelineId, selectedRelayPipeline, relayVars, t]);

  const endpointError = useMemo(() => {
    const err = validateEndpointUrl(endpoint);
    if (err === 'protocol') return t('modal.endpoint_protocol_error');
    if (err === 'credentials') return t('modal.endpoint_credentials_error');
    if (err === 'query') return t('modal.endpoint_query_error');
    if (err === 'dubbo') return t('modal.endpoint_dubbo_error');
    if (err === 'invalid') return t('modal.endpoint_invalid_error');
    return '';
  }, [endpoint, t]);

  const isDubboEndpoint = trafficProtocolForEndpoint(endpoint) === 'dubbo';
  const headerValidation = useMemo(() => validateKeyValueRows(headerRows, true), [headerRows]);
  const queryParamValidation = useMemo(
    () => validateKeyValueRows(queryParamRows, false),
    [queryParamRows]
  );
  const hasKeyValueError =
    headerValidation.hasEmptyKey || (!isDubboEndpoint && queryParamValidation.hasEmptyKey);

  const proxyError = useMemo(() => {
    if (proxyMode !== 'site_proxy') return '';
    if (!proxySiteId.trim()) return t('site_proxy.select_required');
    const chain = computeSiteProxyChain(proxySiteId, allSites, {
      currentSiteId: localSite?.id || site?.id || null,
      maxHopDepth,
    });
    if (chain.hasCycle) return t('site_proxy.chain_cycle_error');
    if (chain.exceedsDepth) return t('site_proxy.chain_depth_error', { max: maxHopDepth });
    return '';
  }, [proxyMode, proxySiteId, allSites, localSite?.id, site?.id, maxHopDepth, t]);

  const connectionParamsKey = useMemo(
    () =>
      JSON.stringify([
        runtime,
        endpoint,
        proxyMode,
        proxyUrl,
        proxySiteId,
        tlsVerify,
        caCertPem,
        tlsFingerprint,
        tlsJa3,
        headerRows.map((r) => [r.name, r.value]),
        queryParamRows.map((r) => [r.name, r.value]),
        selectedTrafficProfileID,
        trafficProfileJSON,
        relayPipelineId,
        relayVars,
      ]),
    [
      runtime,
      endpoint,
      proxyMode,
      proxyUrl,
      proxySiteId,
      tlsVerify,
      caCertPem,
      tlsFingerprint,
      tlsJa3,
      headerRows,
      queryParamRows,
      selectedTrafficProfileID,
      trafficProfileJSON,
      relayPipelineId,
      relayVars,
    ]
  );

  const groupOptions = useMemo(() => {
    const opts = flattenGroupOptions(groups, {
      includeDefault: true,
      defaultLabel: defaultGroupLabel,
    });
    if (opts.length === 0) {
      return [
        {
          id: DEFAULT_GROUP_ID,
          pathLabel: defaultGroupLabel,
        },
      ];
    }
    return opts;
  }, [groups, defaultGroupLabel]);

  const parsedTrafficProfile = useMemo(() => {
    if (!trafficProfileJSON.trim()) return undefined;
    try {
      return parseTrafficProfileJSON(trafficProfileJSON);
    } catch {
      return undefined;
    }
  }, [trafficProfileJSON]);

  const configurationError = useMemo(() => {
    if (
      parsedTrafficProfile &&
      effectiveTrafficProtocol(parsedTrafficProfile) === 'dubbo' &&
      runtime !== 'java'
    ) {
      return t('modal.dubbo_runtime_error');
    }
    if (
      !isRuntimeWebSocketSupported(runtime) &&
      parsedTrafficProfile &&
      effectiveTrafficProtocol(parsedTrafficProfile) === 'ws'
    ) {
      return t('modal.php_ws_runtime_error');
    }
    if (!endpoint.trim()) return '';
    const endpointProtocol = trafficProtocolForEndpoint(endpoint);
    if (endpointProtocol === 'dubbo' && runtime !== 'java') {
      return t('modal.dubbo_runtime_error');
    }
    if (endpointProtocol === 'ws' && !isRuntimeWebSocketSupported(runtime)) {
      return t('modal.php_ws_runtime_error');
    }
    if (!parsedTrafficProfile) return '';
    const profileProtocol = effectiveTrafficProtocol(parsedTrafficProfile);
    if (profileProtocol === endpointProtocol) return '';
    return t('modal.traffic_protocol_mismatch', {
      endpoint: endpointProtocol.toUpperCase(),
      profile: profileProtocol.toUpperCase(),
    });
  }, [endpoint, runtime, parsedTrafficProfile, t]);

  const tlsJa3Error = useMemo(() => {
    const mapCode = (code: ReturnType<typeof validateJA3Input>): string => {
      switch (code) {
        case 'empty':
          return t('modal.tls_ja3_err_empty');
        case 'md5_only':
          return t('modal.tls_ja3_err_md5_only');
        case 'field_count':
          return t('modal.tls_ja3_err_field_count');
        case 'invalid_version':
          return t('modal.tls_ja3_err_invalid_version');
        case 'empty_ciphers':
          return t('modal.tls_ja3_err_empty_ciphers');
        case 'invalid_number':
          return t('modal.tls_ja3_err_invalid_number');
        case 'too_many_grease':
          return t('modal.tls_ja3_err_too_many_grease');
        default:
          return '';
      }
    };
    if (tlsFingerprint.trim().toLowerCase() === 'custom') {
      const siteCode = validateJA3Input(tlsJa3);
      if (siteCode) return mapCode(siteCode);
    }
    if ((parsedTrafficProfile?.tls_fingerprint || '').trim().toLowerCase() === 'custom') {
      const profCode = validateJA3Input(parsedTrafficProfile?.tls_ja3 || '');
      if (profCode) return mapCode(profCode);
    }
    return '';
  }, [tlsFingerprint, tlsJa3, parsedTrafficProfile, t]);

  const setValidTrafficProfile = useCallback(
    (profile: TrafficProfile | undefined, syncInitial = false) => {
      if (!syncInitial) {
        trafficTouchedRef.current = true;
      }
      const raw = serializeTrafficProfile(profile);
      setTrafficProfileJSON(raw);
      setLastValidTrafficJSON(raw);
      setTrafficJsonError('');
      if (syncInitial) setInitialTrafficProfileJSON(raw);
    },
    []
  );

  const handleChangeTrafficProfile = useCallback(
    (profile: TrafficProfile) => {
      setValidTrafficProfile(profile);
    },
    [setValidTrafficProfile]
  );

  const applyAutomaticTrafficSnapshot = useCallback((rawJSON: string, profileID: string) => {
    setTrafficProfileJSON(rawJSON);
    setLastValidTrafficJSON(rawJSON);
    setTrafficJsonError('');
    setSelectedTrafficProfileIDRaw(profileID);
  }, []);

  const applyAutomaticTrafficProfile = useCallback(
    (profile: TrafficProfile) => {
      applyAutomaticTrafficSnapshot(serializeTrafficProfile(profile), profile.id);
    },
    [applyAutomaticTrafficSnapshot]
  );

  const handleChangeTrafficRawJSON = useCallback((raw: string) => {
    trafficTouchedRef.current = true;
    setTrafficProfileJSON(raw);
    if (!raw.trim()) {
      setTrafficJsonError('');
      return;
    }
    try {
      parseTrafficProfileJSON(raw);
      setLastValidTrafficJSON(raw);
      setTrafficJsonError('');
    } catch (err) {
      setTrafficJsonError(err instanceof Error ? err.message : String(err));
    }
  }, []);

  const handleResetToLastValidJSON = useCallback(() => {
    trafficTouchedRef.current = true;
    setTrafficProfileJSON(lastValidTrafficJSON);
    setTrafficJsonError('');
  }, [lastValidTrafficJSON]);

  const siteRef = useRef(site);
  siteRef.current = site;

  // Initialize / reset form state when dialog opens or closes
  useEffect(() => {
    if (!open) {
      detailSeqRef.current++;
      headersTouchedRef.current = false;
      queryTouchedRef.current = false;
      trafficTouchedRef.current = false;
      proxyTouchedRef.current = false;
      tlsTouchedRef.current = false;
      relayTouchedRef.current = false;
      setName('');
      setGroupId(DEFAULT_GROUP_ID);
      setRuntime(initialRuntime);
      setEndpoint('');
      setProxyModeRaw('direct');
      setProxyUrlRaw('');
      setProxySiteIdRaw('');
      setTlsVerify(false);
      setCaCertPem('');
      setTlsFingerprintRaw('');
      setTlsJa3Raw('');
      setShowAdvancedTLS(false);
      setHeaderRowsRaw([]);
      setInitialHeadersJSON('{}');
      setShowCustomHeaders(false);
      setQueryParamRowsRaw([]);
      setInitialQueryParamsJSON('{}');
      setShowCustomQueryParams(false);
      setTrafficProfiles([]);
      setProfilesErrorRaw(null);
      setTrafficProfileJSON('');
      setLastValidTrafficJSON('');
      setInitialTrafficProfileJSON('');
      setTrafficJsonError('');
      setTrafficRawHttpError(false);
      setShowTrafficProfile(false);
      setSelectedTrafficProfileIDRaw('');
      setTrafficProfileMode('structured');
      setRelayPipelines([]);
      setRelayPipelineIdRaw('');
      setInitialRelayPipelineId('');
      setRelayVarsRaw({});
      setInitialRelayVarsJSON('{}');
      relayVarsByPipelineRef.current = {};
      setError('');
      setSavingMode('none');
      setDiscardConfirmOpen(false);
      pendingCloseActionRef.current = null;
      lastSyncedGatePatchRef.current = undefined;
      setLocalSite(null);
      setRestoredShowAdvanced(false);
      setRestoredHasTrafficProfile(false);
      return;
    }

    headersTouchedRef.current = false;
    queryTouchedRef.current = false;
    trafficTouchedRef.current = false;
    proxyTouchedRef.current = false;
    tlsTouchedRef.current = false;
    relayTouchedRef.current = false;
    setError('');
    setTrafficJsonError('');
    setTrafficRawHttpError(false);
    setProfilesErrorRaw(null);

    const loadSeq = ++detailSeqRef.current;
    api
      .getTunnelSettings()
      .then((ts) => {
        if (loadSeq === detailSeqRef.current && ts.max_hop_depth > 0) {
          setMaxHopDepth(ts.max_hop_depth);
        }
      })
      .catch(() => {});
    api
      .listRelayPipelines()
      .then((res) => {
        if (loadSeq === detailSeqRef.current) {
          setRelayPipelines(res.relay_pipelines || []);
        }
      })
      .catch(() => {
        if (loadSeq === detailSeqRef.current) {
          setRelayPipelines([]);
        }
      });
    api
      .listTrafficProfiles()
      .then((res) => {
        if (loadSeq !== detailSeqRef.current) return;
        const list = res.traffic_profiles || [];
        setTrafficProfiles(list);
        setProfilesErrorRaw(null);
        if (!siteRef.current && list.length > 0 && !trafficTouchedRef.current) {
          const matchedById = defaultTrafficProfileId
            ? list.find((item) => item.id === defaultTrafficProfileId)
            : undefined;
          if (matchedById) {
            setValidTrafficProfile(matchedById, true);
            setSelectedTrafficProfileIDRaw(matchedById.id);
          } else if (!defaultTrafficProfile) {
            const fallbackProfile =
              list.find((item) => item.id === 'nnep-http-raw-v1') ||
              list.find((item) => item.builtin) ||
              list[0];
            setValidTrafficProfile(fallbackProfile, true);
            setSelectedTrafficProfileIDRaw(fallbackProfile.id);
          }
        }
      })
      .catch((err) => {
        if (loadSeq === detailSeqRef.current) {
          setTrafficProfiles([]);
          setProfilesErrorRaw(err);
        }
      });

    const currentSite = siteRef.current;
    if (currentSite) {
      setLocalSite(currentSite);
      setName(currentSite.name);
      setGroupId(currentSite.group_id || DEFAULT_GROUP_ID);
      setRuntime(currentSite.runtime);
      setEndpoint(currentSite.endpoint || '');
      setProxyModeRaw(resolveSiteProxyMode(currentSite));
      setProxyUrlRaw(currentSite.proxy_url || '');
      setProxySiteIdRaw(currentSite.proxy_site_id || '');
      setTlsVerify(currentSite.tls_verify);
      setCaCertPem(currentSite.ca_cert_pem || '');
      setTlsFingerprintRaw(currentSite.tls_fingerprint || '');
      setTlsJa3Raw(currentSite.tls_ja3 || '');
      setShowAdvancedTLS(
        Boolean(
          currentSite.tls_verify ||
          currentSite.ca_cert_pem ||
          currentSite.tls_fingerprint ||
          currentSite.tls_ja3
        )
      );
      const initialRec = currentSite.custom_headers || {};
      setHeaderRowsRaw(recordToKeyValueRows(initialRec, nextRowId));
      setInitialHeadersJSON(JSON.stringify(initialRec));
      setShowCustomHeaders((currentSite.custom_header_names?.length || 0) > 0);
      const initialQRec = currentSite.custom_query_params || {};
      setQueryParamRowsRaw(recordToKeyValueRows(initialQRec, nextRowId));
      setInitialQueryParamsJSON(JSON.stringify(initialQRec));
      setShowCustomQueryParams(
        (currentSite.custom_query_param_names?.length || Object.keys(initialQRec).length) > 0
      );
      setValidTrafficProfile(currentSite.traffic_profile, true);
      setShowTrafficProfile(Boolean(currentSite.traffic_profile));
      setSelectedTrafficProfileIDRaw(
        currentSite.traffic_profile_id || currentSite.traffic_profile?.id || ''
      );
      const initRelayId = currentSite.relay_pipeline_id || currentSite.relay_pipeline?.id || '';
      const initRelayVars = { ...currentSite.relay_vars };
      setRelayPipelineIdRaw(initRelayId);
      setInitialRelayPipelineId(initRelayId);
      setRelayVarsRaw(initRelayVars);
      setInitialRelayVarsJSON(JSON.stringify(initRelayVars));
      relayVarsByPipelineRef.current = initRelayId ? { [initRelayId]: { ...initRelayVars } } : {};

      api
        .getSite(currentSite.id)
        .then(({ site: detail }) => {
          if (loadSeq !== detailSeqRef.current) return;
          setLocalSite(detail);
          if (!proxyTouchedRef.current) {
            setProxyModeRaw(resolveSiteProxyMode(detail));
            setProxyUrlRaw(detail.proxy_url || '');
            setProxySiteIdRaw(detail.proxy_site_id || '');
          }
          if (!tlsTouchedRef.current) {
            if (detail.tls_fingerprint !== undefined)
              setTlsFingerprintRaw(detail.tls_fingerprint || '');
            if (detail.tls_ja3 !== undefined) setTlsJa3Raw(detail.tls_ja3 || '');
          }
          if (detail.tls_verify || detail.ca_cert_pem || detail.tls_fingerprint || detail.tls_ja3) {
            setShowAdvancedTLS(true);
          }
          const rec = detail.custom_headers || {};
          setInitialHeadersJSON(JSON.stringify(rec));
          if (!headersTouchedRef.current) {
            setHeaderRowsRaw(recordToKeyValueRows(rec, nextRowId));
            if (Object.keys(rec).length > 0) setShowCustomHeaders(true);
          }
          const qrec = detail.custom_query_params || {};
          setInitialQueryParamsJSON(JSON.stringify(qrec));
          if (!queryTouchedRef.current) {
            setQueryParamRowsRaw(recordToKeyValueRows(qrec, nextRowId));
            if (Object.keys(qrec).length > 0) setShowCustomQueryParams(true);
          }
          const detailTrafficRaw = serializeTrafficProfile(detail.traffic_profile);
          setInitialTrafficProfileJSON(detailTrafficRaw);
          if (!trafficTouchedRef.current) {
            setValidTrafficProfile(detail.traffic_profile, true);
            setShowTrafficProfile(Boolean(detail.traffic_profile));
            setSelectedTrafficProfileIDRaw(
              detail.traffic_profile_id || detail.traffic_profile?.id || ''
            );
          }
          const detailRelayId = detail.relay_pipeline_id || detail.relay_pipeline?.id || '';
          const detailRelayVars = { ...detail.relay_vars };
          setInitialRelayPipelineId(detailRelayId);
          setInitialRelayVarsJSON(JSON.stringify(detailRelayVars));
          if (!relayTouchedRef.current) {
            setRelayPipelineIdRaw(detailRelayId);
            setRelayVarsRaw(detailRelayVars);
            relayVarsByPipelineRef.current = detailRelayId
              ? { [detailRelayId]: { ...detailRelayVars } }
              : {};
          }
        })
        .catch(() => {});
    } else {
      const prefilledHeaders = defaultConnectionPatch?.suggested_headers || {};
      const prefilledQuery = defaultConnectionPatch?.suggested_query_params || {};
      const stashed = consumeCreateSiteDraft();
      setLocalSite(null);
      lastSyncedGatePatchRef.current = defaultConnectionPatch;
      if (stashed) {
        setName(stashed.name);
        setGroupId(stashed.groupId || defaultGroupId || DEFAULT_GROUP_ID);
        setRuntime(defaultRuntime ?? stashed.runtime);
        setEndpoint(stashed.endpoint);
        setProxyModeRaw(stashed.proxyMode);
        setProxyUrlRaw(stashed.proxyUrl);
        setProxySiteIdRaw(stashed.proxySiteId);
        setTlsVerify(stashed.tlsVerify);
        setCaCertPem(stashed.caCertPem);
        setTlsFingerprintRaw(stashed.tlsFingerprint);
        setTlsJa3Raw(stashed.tlsJa3);
        setShowAdvancedTLS(stashed.showAdvancedTLS);
        const restoredHeaders =
          Object.keys(prefilledHeaders).length > 0 && stashed.headerRows.length === 0
            ? recordToKeyValueRows(prefilledHeaders, nextRowId)
            : stashed.headerRows.map((row) => ({
                id: nextRowId(),
                name: row.name,
                value: row.value,
              }));
        setHeaderRowsRaw(restoredHeaders);
        setInitialHeadersJSON(JSON.stringify(prefilledHeaders));
        setShowCustomHeaders(stashed.showCustomHeaders || restoredHeaders.length > 0);
        const restoredQuery =
          Object.keys(prefilledQuery).length > 0 && stashed.queryParamRows.length === 0
            ? recordToKeyValueRows(prefilledQuery, nextRowId)
            : stashed.queryParamRows.map((row) => ({
                id: nextRowId(),
                name: row.name,
                value: row.value,
              }));
        setQueryParamRowsRaw(restoredQuery);
        setInitialQueryParamsJSON(JSON.stringify(prefilledQuery));
        setShowCustomQueryParams(stashed.showCustomQueryParams || restoredQuery.length > 0);
        setRestoredShowAdvanced(stashed.showAdvanced || Boolean(stashed.relayPipelineId));
        setRelayPipelineIdRaw(stashed.relayPipelineId || '');
        setInitialRelayPipelineId('');
        setRelayVarsRaw({ ...stashed.relayVars });
        setInitialRelayVarsJSON('{}');
        relayVarsByPipelineRef.current = stashed.relayVarsByPipeline
          ? { ...stashed.relayVarsByPipeline }
          : stashed.relayPipelineId
            ? { [stashed.relayPipelineId]: { ...stashed.relayVars } }
            : {};

        if (defaultTrafficProfile || defaultTrafficProfileId) {
          setValidTrafficProfile(defaultTrafficProfile, true);
          setShowTrafficProfile(false);
          setSelectedTrafficProfileIDRaw(
            defaultTrafficProfileId || defaultTrafficProfile?.id || ''
          );
          setRestoredHasTrafficProfile(false);
        } else if (stashed.trafficProfileJSON || stashed.selectedTrafficProfileID) {
          trafficTouchedRef.current = true;
          setTrafficProfileJSON(stashed.trafficProfileJSON);
          setLastValidTrafficJSON(stashed.trafficProfileJSON);
          setInitialTrafficProfileJSON(stashed.trafficProfileJSON);
          setTrafficJsonError('');
          setSelectedTrafficProfileIDRaw(stashed.selectedTrafficProfileID);
          setTrafficProfileMode(stashed.trafficProfileMode);
          setShowTrafficProfile(stashed.showTrafficProfile);
          setRestoredHasTrafficProfile(Boolean(stashed.selectedTrafficProfileID));
        } else {
          setValidTrafficProfile(undefined, true);
          setShowTrafficProfile(false);
          setSelectedTrafficProfileIDRaw('');
          setRestoredHasTrafficProfile(false);
        }
      } else {
        setName('');
        setGroupId(defaultGroupId || DEFAULT_GROUP_ID);
        setRuntime(initialRuntime);
        setEndpoint('');
        setProxyModeRaw('direct');
        setProxyUrlRaw('');
        setProxySiteIdRaw('');
        setTlsVerify(false);
        setCaCertPem('');
        setTlsFingerprintRaw('');
        setTlsJa3Raw('');
        setShowAdvancedTLS(false);
        setHeaderRowsRaw(recordToKeyValueRows(prefilledHeaders, nextRowId));
        setInitialHeadersJSON(JSON.stringify(prefilledHeaders));
        setShowCustomHeaders(Object.keys(prefilledHeaders).length > 0);
        setQueryParamRowsRaw(recordToKeyValueRows(prefilledQuery, nextRowId));
        setInitialQueryParamsJSON(JSON.stringify(prefilledQuery));
        setShowCustomQueryParams(Object.keys(prefilledQuery).length > 0);
        setValidTrafficProfile(defaultTrafficProfile, true);
        setShowTrafficProfile(false);
        setSelectedTrafficProfileIDRaw(defaultTrafficProfileId || defaultTrafficProfile?.id || '');
        setRelayPipelineIdRaw('');
        setInitialRelayPipelineId('');
        setRelayVarsRaw({});
        setInitialRelayVarsJSON('{}');
        relayVarsByPipelineRef.current = {};
        setRestoredShowAdvanced(false);
        setRestoredHasTrafficProfile(false);
      }
    }
  }, [
    open,
    site?.id,
    defaultGroupId,
    defaultRuntime,
    initialRuntime,
    defaultTrafficProfileId,
    defaultTrafficProfile,
    defaultConnectionPatch,
    nextRowId,
    setValidTrafficProfile,
  ]);

  const syncTrafficGatePatch = useCallback(
    (patch: ConnectionPatch | undefined) => {
      const prevPatch = lastSyncedGatePatchRef.current;
      const prevHeaders = prevPatch?.suggested_headers || {};
      const prevQuery = prevPatch?.suggested_query_params || {};
      const nextHeaders = patch?.suggested_headers || {};
      const nextQuery = patch?.suggested_query_params || {};

      const nextHeaderKeysLower = new Set(Object.keys(nextHeaders).map((k) => k.toLowerCase()));
      const removedHeaderEntries = Object.entries(prevHeaders).filter(
        ([k]) => !nextHeaderKeysLower.has(k.toLowerCase())
      );
      const hasNextHeaders = Object.keys(nextHeaders).length > 0;
      if (hasNextHeaders || removedHeaderEntries.length > 0) {
        if (hasNextHeaders) setShowCustomHeaders(true);
        setHeaderRows((prev) => {
          let changed = false;
          let next = prev.filter((row) => {
            const nameLower = row.name.trim().toLowerCase();
            const shouldRemove = removedHeaderEntries.some(
              ([rk, rv]) =>
                rk.toLowerCase() === nameLower && doesHeaderValueSatisfyGatePatch(rk, row.value, rv)
            );
            if (shouldRemove) changed = true;
            return !shouldRemove;
          });
          for (const [k, v] of Object.entries(nextHeaders)) {
            const idx = next.findIndex((r) => r.name.trim().toLowerCase() === k.toLowerCase());
            if (idx >= 0) {
              if (doesHeaderValueSatisfyGatePatch(k, next[idx].value, v)) {
                continue;
              }
              next[idx] = { ...next[idx], name: k, value: v };
              changed = true;
            } else {
              next = [...next, { id: nextRowId(), name: k, value: v }];
              changed = true;
            }
          }
          return changed ? next : prev;
        });
      }

      const nextQueryKeys = new Set(Object.keys(nextQuery));
      const removedQueryEntries = Object.entries(prevQuery).filter(([k]) => !nextQueryKeys.has(k));
      const hasNextQuery = Object.keys(nextQuery).length > 0;
      if (hasNextQuery || removedQueryEntries.length > 0) {
        if (hasNextQuery) setShowCustomQueryParams(true);
        setQueryParamRows((prev) => {
          let next = prev.filter((row) => {
            const rowName = row.name.trim();
            return !removedQueryEntries.some(([rk, rv]) => rk === rowName && row.value === rv);
          });
          for (const [k, v] of Object.entries(nextQuery)) {
            const idx = next.findIndex((r) => r.name.trim() === k);
            if (idx >= 0) next[idx] = { ...next[idx], name: k, value: v };
            else next = [...next, { id: nextRowId(), name: k, value: v }];
          }
          return next;
        });
      }

      lastSyncedGatePatchRef.current = patch;
    },
    [nextRowId, setHeaderRows, setQueryParamRows]
  );

  const handleConfirmCredential = useCallback(async () => {
    if (!localSite) return;
    setError('');
    try {
      const { site: bound } = await api.confirmCredential(localSite.id);
      setLocalSite(bound);
      await onUpdated?.(bound);
      pushToast(t('modal.toast_credential_confirmed'), 'success');
    } catch (err) {
      setError(formatErrorHint(err));
    }
  }, [localSite, onUpdated, t]);

  const handleApplyTrafficProfileToSite = useCallback(async () => {
    if (!isEdit || !localSite) return;
    if (!parsedTrafficProfile || trafficJsonError || trafficRawHttpError) {
      setError(t('tp.json_error_title'));
      return;
    }
    if (tlsJa3Error) {
      setError(tlsJa3Error);
      return;
    }
    try {
      const result = await api.updateSite(localSite.id, {
        traffic_profile: parsedTrafficProfile,
        traffic_profile_id: selectedTrafficProfileID || parsedTrafficProfile.id || undefined,
      });
      setLocalSite(result.site);
      setInitialTrafficProfileJSON(trafficProfileJSON);
      await onUpdated?.(result.site);
      pushToast(t('tp.toast_applied_site'), 'success');
    } catch (err) {
      setError(formatErrorHint(err));
    }
  }, [
    isEdit,
    localSite,
    parsedTrafficProfile,
    trafficJsonError,
    trafficRawHttpError,
    tlsJa3Error,
    selectedTrafficProfileID,
    trafficProfileJSON,
    onUpdated,
    t,
  ]);

  const handleSubmit = useCallback(
    async (enterAfter: boolean, draftId?: string, probeToken?: string) => {
      if (!name.trim()) {
        setError(t('modal.name_required'));
        return;
      }
      if (endpointError) {
        setError(endpointError);
        return;
      }
      if (configurationError) {
        setError(configurationError);
        return;
      }
      if (proxyError) {
        setError(proxyError);
        return;
      }
      if (hasKeyValueError) {
        setError(t('modal.kv_empty_key_error'));
        return;
      }
      if (tlsJa3Error) {
        setError(tlsJa3Error);
        return;
      }
      if (trafficJsonError || trafficRawHttpError) {
        setError(trafficJsonError || t('tp.json_error_title'));
        return;
      }
      if (!isDubboEndpoint && relayVarsError) {
        setError(relayVarsError);
        return;
      }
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

      setError('');
      setSavingMode(enterAfter ? 'enter' : 'save');
      try {
        if (isEdit && localSite) {
          const updatePayload: Parameters<typeof api.updateSite>[1] = {
            name: name.trim(),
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
          onOpenChange(false);
          await onUpdated?.(updated);
          pushToast(t('modal.toast_saved_settings', { name: updated.name }), 'success');
        } else {
          const createPayload: Parameters<typeof api.createSite>[0] = {
            name: name.trim(),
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
          if (Object.keys(customHeadersRec).length > 0) {
            createPayload.custom_headers = customHeadersRec;
          }
          if (isDubboEndpoint) {
            createPayload.custom_query_params = {};
          } else if (Object.keys(customQueryRec).length > 0) {
            createPayload.custom_query_params = customQueryRec;
          }
          if (parsedTrafficProfile) {
            createPayload.traffic_profile = parsedTrafficProfile;
          }
          if (selectedTrafficProfileID) {
            createPayload.traffic_profile_id = selectedTrafficProfileID;
          }
          if (effectiveRelayId) {
            createPayload.relay_pipeline_id = effectiveRelayId;
            if (Object.keys(effectiveRelayVars).length > 0) {
              createPayload.relay_vars = effectiveRelayVars;
            }
          }
          if (draftId) {
            createPayload.draft_id = draftId;
          }
          if (probeToken) {
            createPayload.probe_token = probeToken;
          }
          const { site: created } = await api.createSite(createPayload);
          const pendingPref = consumePendingPairGeneratorPreference(runtime);
          if (pendingPref) {
            saveSiteGeneratorPreference(created.id, pendingPref);
          }
          clearCreateSiteDraft();
          onOpenChange(false);
          await onCreated?.(created, { enterAfter });
        }
      } catch (err) {
        setError(formatErrorHint(err));
      } finally {
        setSavingMode('none');
      }
    },
    [
      name,
      endpointError,
      configurationError,
      proxyError,
      hasKeyValueError,
      tlsJa3Error,
      trafficJsonError,
      trafficRawHttpError,
      headerRows,
      initialHeadersJSON,
      isDubboEndpoint,
      queryParamRows,
      initialQueryParamsJSON,
      isEdit,
      localSite,
      groupId,
      runtime,
      endpoint,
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
      relayVars,
      relayVarsError,
      initialRelayPipelineId,
      initialRelayVarsJSON,
      onOpenChange,
      onUpdated,
      onCreated,
      t,
    ]
  );

  const hasUnsavedChanges = useMemo(() => {
    if (extraDirty) return true;
    const curHeaders = JSON.stringify(keyValueRowsToRecord(headerRows));
    const curQuery = JSON.stringify(isDubboEndpoint ? {} : keyValueRowsToRecord(queryParamRows));
    if (isEdit && localSite) {
      return (
        name !== localSite.name ||
        groupId !== (localSite.group_id || DEFAULT_GROUP_ID) ||
        runtime !== localSite.runtime ||
        endpoint !== (localSite.endpoint || '') ||
        proxyMode !== resolveSiteProxyMode(localSite) ||
        proxyUrl !== (localSite.proxy_url || '') ||
        proxySiteId !== (localSite.proxy_site_id || '') ||
        tlsVerify !== localSite.tls_verify ||
        caCertPem !== (localSite.ca_cert_pem || '') ||
        tlsFingerprint !== (localSite.tls_fingerprint || '') ||
        tlsJa3 !== (localSite.tls_ja3 || '') ||
        curHeaders !== initialHeadersJSON ||
        curQuery !== initialQueryParamsJSON ||
        trafficProfileJSON !== initialTrafficProfileJSON ||
        relayPipelineId !== initialRelayPipelineId ||
        JSON.stringify(relayVars) !== initialRelayVarsJSON
      );
    }
    return (
      Boolean(name.trim()) ||
      Boolean(endpoint.trim()) ||
      proxyMode !== 'direct' ||
      Boolean(proxyUrl.trim()) ||
      Boolean(proxySiteId.trim()) ||
      tlsVerify ||
      Boolean(caCertPem.trim()) ||
      Boolean(tlsFingerprint.trim()) ||
      Boolean(tlsJa3.trim()) ||
      curHeaders !== initialHeadersJSON ||
      curQuery !== initialQueryParamsJSON ||
      trafficProfileJSON !== initialTrafficProfileJSON ||
      Boolean(relayPipelineId.trim())
    );
  }, [
    isEdit,
    localSite,
    name,
    groupId,
    runtime,
    endpoint,
    proxyMode,
    proxyUrl,
    proxySiteId,
    tlsVerify,
    caCertPem,
    tlsFingerprint,
    tlsJa3,
    headerRows,
    isDubboEndpoint,
    queryParamRows,
    initialHeadersJSON,
    initialQueryParamsJSON,
    trafficProfileJSON,
    initialTrafficProfileJSON,
    relayPipelineId,
    initialRelayPipelineId,
    relayVars,
    initialRelayVarsJSON,
    extraDirty,
  ]);

  const referencedSiteCount = useMemo(() => {
    if (!selectedTrafficProfileID) return 0;
    return allSites.filter(
      (item) => (item.traffic_profile_id || item.traffic_profile?.id) === selectedTrafficProfileID
    ).length;
  }, [allSites, selectedTrafficProfileID]);

  const lockedTrafficProfileIds = useMemo(() => {
    const ids = new Set<string>();
    for (const item of allSites) {
      const pid = item.traffic_profile_id || item.traffic_profile?.id;
      if (pid) ids.add(pid);
    }
    return ids;
  }, [allSites]);

  const advancedConfiguredCount = useMemo(() => {
    const hideHttpTransport =
      isDubboEndpoint ||
      (!endpoint.trim() && effectiveTrafficProtocol(parsedTrafficProfile) === 'dubbo');
    let count = 0;
    if (proxyUrl.trim() || proxySiteId.trim()) count++;
    if (
      !hideHttpTransport &&
      (tlsVerify || caCertPem.trim() || tlsFingerprint.trim() || tlsJa3.trim())
    )
      count++;
    const headerCount = Object.keys(keyValueRowsToRecord(headerRows)).length;
    if (headerCount > 0) count++;
    if (!hideHttpTransport) {
      const queryCount = Object.keys(keyValueRowsToRecord(queryParamRows)).length;
      if (queryCount > 0) count++;
      if (relayPipelineId.trim()) count++;
    }
    return count;
  }, [
    isDubboEndpoint,
    endpoint,
    parsedTrafficProfile,
    proxyUrl,
    proxySiteId,
    tlsVerify,
    caCertPem,
    tlsFingerprint,
    tlsJa3,
    headerRows,
    queryParamRows,
    relayPipelineId,
  ]);

  const isBusy = savingMode !== 'none';

  const requestClose = useCallback(
    (afterClose?: () => void) => {
      if (isBusy) return;
      if (hasUnsavedChanges) {
        pendingCloseActionRef.current = afterClose ?? null;
        setDiscardConfirmOpen(true);
        return;
      }
      pendingCloseActionRef.current = null;
      if (!isEdit) {
        clearCreateSiteDraft();
        stashPendingPairGeneratorPreference(null);
      }
      onOpenChange(false);
      afterClose?.();
    },
    [isBusy, isEdit, hasUnsavedChanges, onOpenChange]
  );

  const closeWithDraftStash = useCallback(
    (showAdvanced: boolean, afterClose?: () => void) => {
      if (isBusy) return;
      if (!isEdit) {
        stashCreateSiteDraft({
          name,
          groupId,
          runtime,
          endpoint,
          proxyMode,
          proxyUrl,
          proxySiteId,
          tlsVerify,
          caCertPem,
          tlsFingerprint,
          tlsJa3,
          showAdvancedTLS,
          headerRows: headerRows.map((row) => ({ name: row.name, value: row.value })),
          showCustomHeaders,
          queryParamRows: queryParamRows.map((row) => ({ name: row.name, value: row.value })),
          showCustomQueryParams,
          trafficProfileJSON,
          selectedTrafficProfileID,
          trafficProfileMode,
          showTrafficProfile,
          relayPipelineId,
          relayVars,
          relayVarsByPipeline: relayVarsByPipelineRef.current,
          showAdvanced,
        });
      }
      pendingCloseActionRef.current = null;
      onOpenChange(false);
      afterClose?.();
    },
    [
      isBusy,
      isEdit,
      name,
      groupId,
      runtime,
      endpoint,
      proxyMode,
      proxyUrl,
      proxySiteId,
      tlsVerify,
      caCertPem,
      tlsFingerprint,
      tlsJa3,
      showAdvancedTLS,
      headerRows,
      showCustomHeaders,
      queryParamRows,
      showCustomQueryParams,
      trafficProfileJSON,
      selectedTrafficProfileID,
      trafficProfileMode,
      showTrafficProfile,
      relayPipelineId,
      relayVars,
      onOpenChange,
    ]
  );

  const handleDiscardConfirmOpenChange = useCallback((nextOpen: boolean) => {
    setDiscardConfirmOpen(nextOpen);
    if (!nextOpen) {
      pendingCloseActionRef.current = null;
    }
  }, []);

  const confirmDiscard = useCallback(() => {
    const action = pendingCloseActionRef.current;
    pendingCloseActionRef.current = null;
    setDiscardConfirmOpen(false);
    if (!isEdit) {
      clearCreateSiteDraft();
      stashPendingPairGeneratorPreference(null);
    }
    onOpenChange(false);
    action?.();
  }, [isEdit, onOpenChange]);

  return {
    isEdit,
    isBusy,
    localSite,
    setLocalSite,
    groupOptions,
    name,
    setName,
    groupId,
    setGroupId,
    runtime,
    setRuntime,
    endpoint,
    setEndpoint,
    endpointError,
    configurationError,
    proxyMode,
    setProxyMode,
    proxyUrl,
    setProxyUrl,
    proxySiteId,
    setProxySiteId,
    proxyError,
    maxHopDepth,
    allSites,
    tlsVerify,
    setTlsVerify,
    caCertPem,
    setCaCertPem,
    tlsFingerprint,
    setTlsFingerprint,
    tlsJa3,
    setTlsJa3,
    tlsJa3Error,
    showAdvancedTLS,
    setShowAdvancedTLS,
    headerRows,
    setHeaderRows,
    initialHeadersJSON,
    setInitialHeadersJSON,
    showCustomHeaders,
    setShowCustomHeaders,
    queryParamRows,
    setQueryParamRows,
    initialQueryParamsJSON,
    setInitialQueryParamsJSON,
    showCustomQueryParams,
    setShowCustomQueryParams,
    hasKeyValueError,
    connectionParamsKey,
    nextRowId,
    trafficProfiles,
    setTrafficProfiles,
    profilesError: Boolean(profilesErrorRaw),
    profilesErrorRaw,
    trafficProfileJSON,
    initialTrafficProfileJSON,
    setInitialTrafficProfileJSON,
    trafficJsonError,
    trafficRawHttpError,
    setTrafficRawHttpError,
    trafficProfileMode,
    setTrafficProfileMode,
    selectedTrafficProfileID,
    setSelectedTrafficProfileID,
    showTrafficProfile,
    setShowTrafficProfile,
    parsedTrafficProfile,
    relayPipelines,
    relayPipelineId,
    selectedRelayPipeline,
    initialRelayPipelineId,
    setInitialRelayPipelineId,
    relayVars,
    initialRelayVarsJSON,
    setInitialRelayVarsJSON,
    relayVarsError,
    handleSelectRelayPipeline,
    handleChangeRelayVar,
    referencedSiteCount,
    lockedTrafficProfileIds,
    advancedConfiguredCount,
    setValidTrafficProfile,
    applyAutomaticTrafficSnapshot,
    applyAutomaticTrafficProfile,
    handleChangeTrafficProfile,
    handleChangeTrafficRawJSON,
    handleResetToLastValidJSON,
    syncTrafficGatePatch,
    handleConfirmCredential,
    handleApplyTrafficProfileToSite,
    handleSubmit,
    savingMode,
    discardConfirmOpen,
    setDiscardConfirmOpen: handleDiscardConfirmOpenChange,
    confirmDiscard,
    error,
    setError,
    hasUnsavedChanges,
    requestClose,
    closeWithDraftStash,
    restoredShowAdvanced,
    restoredHasTrafficProfile,
  };
}
