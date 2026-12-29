import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { api, classifyError, formatErrorHint } from '@/api';
import { defaultJavaOptions } from '@/components/site-config/JavaGenAdvancedForm';
import { defaultDotNetOptions } from '@/components/site-config/DotNetGenAdvancedForm';
import {
  keyValueRowsToRecord,
  type KeyValueRow,
} from '@/components/site-config/KeyValueListEditor';
import {
  loadSiteGeneratorPreference,
  resolveSiteScriptDefaults,
  saveSiteGeneratorPreference,
} from '@/components/site-config/siteGeneratorPrefs';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import { javaProbeValidationErrorKey, normalizeJavaOptionsForRequest } from '@/lib/java/javaProbe';
import {
  deriveJavaTrafficMatchFromConnection,
  isSameJavaTrafficMatch,
} from '@/lib/java/javaTrafficGate';
import { saveFileWithPicker } from '@/lib/saveFile';
import { DEFAULT_RUNTIME, getDefaultBuiltinProfileId } from '@/lib/runtimeMeta';
import { normalizeDotNetTargetVersion } from '@/lib/site/siteProxy';
import { serializeTrafficProfile } from '@/lib/traffic/trafficProfile';
import type {
  ConnectionPatch,
  DotNetGenMode,
  DotNetGenOptions,
  DotNetTargetVersion,
  GeneratedScript,
  JavaGenOptions,
  JavaGenServer,
  JavaPackerCategory,
  RuntimeType,
  Site,
  TrafficProfile,
} from '@/types';

interface UseSiteScriptPreviewParams {
  open: boolean;
  isEdit: boolean;
  site?: Site | null;
  localSite: Site | null;
  setLocalSite: (site: Site | null) => void;
  runtime: RuntimeType;
  setRuntime: (rt: RuntimeType) => void;
  defaultRuntime?: RuntimeType;
  defaultDraftId?: string;
  headerRows: KeyValueRow[];
  queryParamRows: KeyValueRow[];
  trafficProfileJSON: string;
  trafficJsonError: string;
  parsedTrafficProfile: TrafficProfile | undefined;
  selectedTrafficProfileID: string;
  setSelectedTrafficProfileID: (id: string) => void;
  setValidTrafficProfile: (profile: TrafficProfile | undefined, syncInitial?: boolean) => void;
  setError: (err: string) => void;
  onResetConnectionTest: () => void;
  onEditConnectionPatch?: (patch: ConnectionPatch | undefined) => void;
  onUpdated?: (site: Site) => Promise<void> | void;
}

export function useSiteScriptPreview({
  open,
  isEdit,
  site = null,
  localSite,
  setLocalSite,
  runtime,
  setRuntime,
  defaultRuntime,
  defaultDraftId,
  headerRows,
  queryParamRows,
  trafficProfileJSON,
  parsedTrafficProfile,
  selectedTrafficProfileID,
  setValidTrafficProfile,
  setError,
  onResetConnectionTest,
  onEditConnectionPatch,
  onUpdated,
}: UseSiteScriptPreviewParams) {
  const { t, locale } = useI18n();
  const initialRuntime = defaultRuntime ?? DEFAULT_RUNTIME;

  const [javaGenStatus, setJavaGenStatus] = useState<'loading' | 'available' | 'unavailable'>(
    'loading'
  );
  const [javaGenPackers, setJavaGenPackers] = useState<JavaPackerCategory[]>([]);
  const [javaGenServers, setJavaGenServers] = useState<JavaGenServer[]>([]);
  const javaGenAvailable = javaGenStatus === 'available';
  const javaGenStatusLoading = javaGenStatus === 'loading';
  const [javaGenMode, setJavaGenMode] = useState<'builtin' | 'advanced'>('builtin');
  const [javaOpts, setJavaOpts] = useState<JavaGenOptions>(defaultJavaOptions);
  const [generatedJavaOptsKey, setGeneratedJavaOptsKey] = useState<string | null>(null);
  const [dotnetGenMode, setDotnetGenMode] = useState<DotNetGenMode>('builtin');
  const [dotnetOpts, setDotnetOpts] = useState<DotNetGenOptions>(() => defaultDotNetOptions());
  const [generatedDotNetOptsKey, setGeneratedDotNetOptsKey] = useState<string | null>(null);
  const [generatedBuiltinKey, setGeneratedBuiltinKey] = useState<string | null>(null);

  const [draftId, setDraftId] = useState('');
  const [scriptProfile, setScriptProfile] = useState('');
  const [dotnetTargetVersion, setDotnetTargetVersion] = useState<DotNetTargetVersion>('net35');
  const [script, setScript] = useState<GeneratedScript | null>(null);
  const [scriptLoading, setScriptLoading] = useState(false);
  const [scriptErrorRaw, setScriptErrorRaw] = useState<unknown>(null);
  const [scriptCompiledProfileJSON, setScriptCompiledProfileJSON] = useState('');
  const [guideTab, setGuideTab] = useState('deploy');

  const scriptError = useMemo(
    () => (scriptErrorRaw ? classifyError(scriptErrorRaw, locale) : null),
    [scriptErrorRaw, locale]
  );

  const [rotatingKey, setRotatingKey] = useState(false);
  const [rotateConfirmOpen, setRotateConfirmOpen] = useState(false);
  const [redeployRequiredFilename, setRedeployRequiredFilename] = useState('');
  const [runtimeReexportNotice, setRuntimeReexportNotice] = useState('');
  const [scriptExported, setScriptExported] = useState(false);

  const scriptSeqRef = useRef(0);
  const downloadingRef = useRef(false);
  const trafficMatchTouchedRef = useRef(false);

  const updateJavaOpts: React.Dispatch<React.SetStateAction<JavaGenOptions>> = useCallback(
    (updater) => {
      setJavaOpts((prev) => {
        const next = typeof updater === 'function' ? updater(prev) : updater;
        if (!isSameJavaTrafficMatch(prev.traffic_match, next.traffic_match)) {
          trafficMatchTouchedRef.current = true;
        }
        return next;
      });
    },
    []
  );

  const updateJavaGenMode: React.Dispatch<React.SetStateAction<'builtin' | 'advanced'>> =
    useCallback((updater) => {
      setJavaGenMode(updater);
      setScriptErrorRaw(null);
    }, []);

  const updateDotNetGenMode: React.Dispatch<React.SetStateAction<DotNetGenMode>> = useCallback(
    (updater) => {
      setDotnetGenMode(updater);
      setDotnetOpts((previous) => ({
        ...previous,
        mode: typeof updater === 'function' ? updater(previous.mode || 'builtin') : updater,
      }));
      setScriptErrorRaw(null);
    },
    []
  );

  const siteId = site?.id;
  const siteRuntime = site?.runtime;
  const siteRef = useRef(site);
  siteRef.current = site;

  // Initialize / reset script preview on modal open/close
  useEffect(() => {
    if (!open) {
      scriptSeqRef.current++;
      trafficMatchTouchedRef.current = false;
      setScriptCompiledProfileJSON('');
      setJavaGenStatus('loading');
      setJavaGenMode('builtin');
      setDotnetGenMode('builtin');
      setDotnetOpts(defaultDotNetOptions());
      setJavaGenPackers([]);
      setJavaGenServers([]);
      setJavaOpts(defaultJavaOptions());
      setGeneratedJavaOptsKey(null);
      setGeneratedDotNetOptsKey(null);
      setGeneratedBuiltinKey(null);
      setDraftId('');
      setScriptProfile('');
      setDotnetTargetVersion('net35');
      setScript(null);
      setScriptLoading(false);
      setScriptErrorRaw(null);
      setGuideTab('deploy');
      setRotateConfirmOpen(false);
      setRedeployRequiredFilename('');
      setRuntimeReexportNotice('');
      setScriptExported(false);
      return;
    }

    trafficMatchTouchedRef.current = false;
    setDraftId(defaultDraftId || '');
    setJavaOpts(defaultJavaOptions());
    setScriptExported(false);
    setScriptErrorRaw(null);
    setGuideTab('deploy');
    setJavaGenMode('builtin');
    setDotnetGenMode('builtin');
    setDotnetOpts(defaultDotNetOptions());
    setJavaGenPackers([]);
    setJavaGenServers([]);
    setGeneratedJavaOptsKey(null);
    setGeneratedDotNetOptsKey(null);
    setGeneratedBuiltinKey(null);

    let cancelled = false;
    setJavaGenStatus('loading');
    const javaGenPromise = api
      .javagenStatus()
      .then((st) => {
        if (!cancelled) {
          setJavaGenStatus(st.available ? 'available' : 'unavailable');
          setJavaGenPackers(st.packers ?? []);
          setJavaGenServers(st.servers ?? []);
        }
        return st;
      })
      .catch(() => {
        if (!cancelled) {
          setJavaGenStatus('unavailable');
          setJavaGenPackers([]);
          setJavaGenServers([]);
        }
        return {
          available: false,
          packers: [] as JavaPackerCategory[],
          servers: [] as JavaGenServer[],
        };
      });

    const seq = ++scriptSeqRef.current;

    if (siteId) {
      setScriptProfile('');
      setScriptLoading(true);
      setScriptErrorRaw(null);
      const savedPref = loadSiteGeneratorPreference(siteId);
      const initialSite = siteRef.current;
      Promise.all([
        javaGenPromise,
        api
          .getSite(siteId)
          .then((res) => res.site)
          .catch(() => initialSite),
        savedPref
          ? Promise.resolve([])
          : api
              .listGeneratorHistory(50)
              .then((res) => res.entries || [])
              .catch(() => []),
      ])
        .then(async ([javaStatus, detailSite, historyEntries]) => {
          if (cancelled || seq !== scriptSeqRef.current) return;
          const targetSite = detailSite || initialSite;
          const resolved = targetSite
            ? resolveSiteScriptDefaults(targetSite, {
                savedPref,
                history: historyEntries,
                javaGenAvailable: javaStatus.available,
              })
            : null;
          if (resolved) {
            setScriptProfile(resolved.scriptProfile);
            setDotnetTargetVersion(resolved.dotnetTargetVersion);
            setDotnetGenMode(resolved.dotnetGenMode);
            setDotnetOpts(resolved.dotnetOpts);
            setJavaGenMode(resolved.javaGenMode);
            setJavaOpts(resolved.javaOpts);
          }

          const rt = targetSite?.runtime || siteRuntime || initialRuntime;
          if (resolved && rt === 'java' && resolved.javaGenMode === 'advanced') {
            // Advanced Java connector compilation invokes javagen-cli (JVM); wait for explicit
            // user generation rather than racing an automatic compile on modal open.
            setScript(null);
            setScriptErrorRaw(null);
            setScriptCompiledProfileJSON(
              targetSite?.traffic_profile ? serializeTrafficProfile(targetSite.traffic_profile) : ''
            );
            setGeneratedJavaOptsKey(null);
            return;
          }
          const reqDotNetOpts: DotNetGenOptions | undefined =
            resolved && rt === 'dotnet'
              ? resolved.dotnetGenMode === 'advanced'
                ? { ...resolved.dotnetOpts, mode: 'advanced' }
                : { target_version: resolved.dotnetTargetVersion }
              : undefined;
          const reqProfile =
            resolved && reqDotNetOpts?.mode !== 'advanced'
              ? resolved.scriptProfile || undefined
              : undefined;

          const gen = await api.generateScript(
            siteId,
            resolved?.explicitRequest ? rt : undefined,
            resolved?.explicitRequest ? reqProfile : undefined,
            undefined,
            undefined,
            undefined,
            resolved?.explicitRequest ? reqDotNetOpts : undefined
          );
          if (cancelled || seq !== scriptSeqRef.current) return;
          setScript(gen);
          setScriptErrorRaw(null);
          const compiledTrafficJSON = serializeTrafficProfile(gen.traffic_profile);
          setScriptCompiledProfileJSON(compiledTrafficJSON);
          if (resolved && rt === 'dotnet' && resolved.dotnetGenMode === 'advanced') {
            setGeneratedDotNetOptsKey(
              JSON.stringify([
                resolved.dotnetOpts,
                targetSite?.traffic_profile_id || targetSite?.traffic_profile?.id || '',
                compiledTrafficJSON,
              ])
            );
          } else {
            const nextProfile =
              (gen.profile && !gen.profile.startsWith('javagen:') ? gen.profile : undefined) ||
              resolved?.scriptProfile ||
              getDefaultBuiltinProfileId(rt);
            setScriptProfile(nextProfile);
            setDotnetTargetVersion(
              normalizeDotNetTargetVersion(nextProfile, resolved?.dotnetTargetVersion)
            );
          }
        })
        .catch((err) => {
          if (!cancelled && seq === scriptSeqRef.current) {
            setScriptErrorRaw(err);
          }
        })
        .finally(() => {
          if (!cancelled && seq === scriptSeqRef.current) setScriptLoading(false);
        });
    } else {
      // Create wizard waits for an explicit "Generate Artifact" click in both Builtin and Advanced modes.
      setScriptProfile(getDefaultBuiltinProfileId(initialRuntime));
      setDotnetTargetVersion(
        normalizeDotNetTargetVersion(getDefaultBuiltinProfileId(initialRuntime))
      );
      setScript(null);
      setScriptLoading(false);
      setScriptErrorRaw(null);
    }

    return () => {
      cancelled = true;
    };
  }, [open, siteId, siteRuntime, initialRuntime, defaultDraftId]);

  // Hydrate advanced connector traffic gate from existing site headers/query params until manually edited.
  useEffect(() => {
    if (!open || !isEdit || trafficMatchTouchedRef.current) return;
    const derived = deriveJavaTrafficMatchFromConnection(
      keyValueRowsToRecord(headerRows),
      keyValueRowsToRecord(queryParamRows)
    );
    if (!derived) return;
    setJavaOpts((prev) =>
      isSameJavaTrafficMatch(prev.traffic_match, derived)
        ? prev
        : { ...prev, traffic_match: derived }
    );
  }, [open, isEdit, headerRows, queryParamRows]);

  const effectiveBuiltinProfile = useMemo(() => {
    if (scriptProfile && !scriptProfile.startsWith('javagen:')) {
      return scriptProfile;
    }
    return getDefaultBuiltinProfileId(runtime);
  }, [runtime, scriptProfile]);

  const selectRuntimeForCreate = useCallback(
    (nextRt: RuntimeType) => {
      if (nextRt === runtime) return;
      const hadExported = scriptExported;
      scriptSeqRef.current++;
      setRuntime(nextRt);
      const nextBuiltin = getDefaultBuiltinProfileId(nextRt);
      setScriptProfile(nextBuiltin);
      setDotnetTargetVersion(normalizeDotNetTargetVersion(nextBuiltin));
      setJavaGenMode('builtin');
      setDotnetGenMode('builtin');
      setDotnetOpts(defaultDotNetOptions());
      setGeneratedJavaOptsKey(null);
      setGeneratedDotNetOptsKey(null);
      setGeneratedBuiltinKey(null);
      setScript(null);
      setScriptLoading(false);
      setScriptErrorRaw(null);
      setScriptExported(false);
      onResetConnectionTest();
      setError('');
      if (hadExported) {
        setRuntimeReexportNotice(t('wizard.toast_runtime_changed_reexport', { filename: nextRt }));
      } else {
        setRuntimeReexportNotice('');
      }
    },
    [runtime, scriptExported, setRuntime, onResetConnectionTest, setError, t]
  );

  const refreshPreviewForRuntime = useCallback(
    async (
      nextRt: RuntimeType,
      forceNewKey = false,
      nextProfile?: string,
      explicitJavaOpts?: JavaGenOptions | null,
      explicitTrafficProfile?: TrafficProfile,
      explicitDotNetVersion?: DotNetTargetVersion,
      explicitDotNetOptions?: DotNetGenOptions | null
    ) => {
      const runtimeChanged = nextRt !== runtime;
      let targetProfile = scriptProfile;
      if (runtimeChanged) {
        targetProfile = getDefaultBuiltinProfileId(nextRt);
      } else if (nextProfile !== undefined) {
        targetProfile = nextProfile;
      }
      const builtinProfile =
        !targetProfile || targetProfile.startsWith('javagen:')
          ? getDefaultBuiltinProfileId(nextRt)
          : targetProfile;
      const profileChanged =
        runtimeChanged || (nextProfile !== undefined && nextProfile !== scriptProfile);
      const resolvedDotNetVersion = normalizeDotNetTargetVersion(
        builtinProfile,
        explicitDotNetVersion ?? (profileChanged ? undefined : dotnetTargetVersion)
      );
      let requestDotNetOptions: DotNetGenOptions | undefined;
      if (nextRt === 'dotnet') {
        if (explicitDotNetOptions === null) {
          requestDotNetOptions = { target_version: resolvedDotNetVersion };
        } else if (explicitDotNetOptions !== undefined) {
          requestDotNetOptions = explicitDotNetOptions;
        } else if (!runtimeChanged && dotnetGenMode === 'advanced') {
          requestDotNetOptions = { ...dotnetOpts, mode: 'advanced' };
        } else {
          requestDotNetOptions = { target_version: resolvedDotNetVersion };
        }
      }
      if (nextRt === 'dotnet') {
        setDotnetTargetVersion(resolvedDotNetVersion);
      }
      let javaOptions: JavaGenOptions | undefined;
      if (nextRt === 'java') {
        if (explicitJavaOpts === null) {
          javaOptions = undefined;
        } else if (explicitJavaOpts !== undefined) {
          javaOptions = explicitJavaOpts;
        } else if (javaGenMode === 'advanced') {
          javaOptions = javaOpts;
        }
      }
      const requestJavaOptions = javaOptions
        ? normalizeJavaOptionsForRequest(javaOptions)
        : undefined;
      const probeErrorKey = javaOptions ? javaProbeValidationErrorKey(javaOptions) : null;
      if (runtimeChanged && nextRt !== 'java') {
        setJavaGenMode('builtin');
        setGeneratedJavaOptsKey(null);
      }
      if (runtimeChanged) {
        setDotnetGenMode('builtin');
        setDotnetOpts(defaultDotNetOptions());
        setGeneratedDotNetOptsKey(null);
      }
      const targetTraffic = explicitTrafficProfile ?? parsedTrafficProfile;
      const targetTrafficId = selectedTrafficProfileID || undefined;
      const targetTrafficJSON = explicitTrafficProfile
        ? serializeTrafficProfile(explicitTrafficProfile)
        : trafficProfileJSON;

      setRuntime(nextRt);
      setScriptProfile(builtinProfile);
      onResetConnectionTest();
      setError(probeErrorKey ? t(probeErrorKey) : '');
      setScriptErrorRaw(null);
      if (probeErrorKey) return;
      const seq = ++scriptSeqRef.current;
      setScriptLoading(true);
      try {
        if (isEdit && localSite) {
          const gen = await api.generateScript(
            localSite.id,
            nextRt,
            builtinProfile || undefined,
            requestJavaOptions,
            explicitTrafficProfile,
            explicitTrafficProfile ? targetTrafficId : undefined,
            requestDotNetOptions
          );
          if (seq !== scriptSeqRef.current) return;
          setScript(gen);
          setScriptCompiledProfileJSON(
            explicitTrafficProfile
              ? targetTrafficJSON
              : serializeTrafficProfile(gen.traffic_profile)
          );
          if (explicitTrafficProfile) {
            pushToast(t('tp.toast_script_recompiled'), 'success');
          }
          setGeneratedJavaOptsKey(
            javaOptions
              ? JSON.stringify([javaOptions, selectedTrafficProfileID, targetTrafficJSON])
              : null
          );
          setGeneratedDotNetOptsKey(
            requestDotNetOptions?.mode === 'advanced'
              ? JSON.stringify([requestDotNetOptions, selectedTrafficProfileID, targetTrafficJSON])
              : null
          );
          if (javaOptions || requestDotNetOptions?.mode === 'advanced') {
            onEditConnectionPatch?.(gen.connection_patch);
          }
          if (!gen.profile?.startsWith('javagen:')) {
            setScriptProfile(gen.profile || builtinProfile);
          }
          saveSiteGeneratorPreference(localSite.id, {
            runtime: nextRt,
            scriptProfile:
              !javaOptions && requestDotNetOptions?.mode !== 'advanced'
                ? (!gen.profile?.startsWith('javagen:') ? gen.profile : undefined) || builtinProfile
                : undefined,
            dotnetTargetVersion: nextRt === 'dotnet' ? resolvedDotNetVersion : undefined,
            dotnetGenMode:
              nextRt === 'dotnet'
                ? requestDotNetOptions?.mode === 'advanced'
                  ? 'advanced'
                  : 'builtin'
                : undefined,
            dotnetOpts:
              requestDotNetOptions?.mode === 'advanced' ? requestDotNetOptions : undefined,
            javaGenMode: nextRt === 'java' ? (javaOptions ? 'advanced' : 'builtin') : undefined,
            javaOpts: javaOptions,
          });
          if (runtimeChanged) {
            const refreshed = await api.getSite(localSite.id);
            if (seq !== scriptSeqRef.current) return;
            setLocalSite(refreshed.site);
            await onUpdated?.(refreshed.site);
          }
        } else {
          const draftIdToUse = forceNewKey ? '' : draftId;
          const res = await api.previewScript(
            nextRt,
            draftIdToUse || undefined,
            undefined,
            builtinProfile || undefined,
            requestJavaOptions,
            targetTraffic,
            targetTrafficId,
            requestDotNetOptions
          );
          if (seq !== scriptSeqRef.current) return;
          setDraftId(res.draft_id);
          setScript(res.script);
          setScriptExported(false);
          const resolvedTrafficJSON = targetTraffic
            ? targetTrafficJSON
            : serializeTrafficProfile(res.script.traffic_profile);
          setScriptCompiledProfileJSON(resolvedTrafficJSON);
          if (!trafficProfileJSON.trim() && res.script.traffic_profile) {
            setValidTrafficProfile(res.script.traffic_profile, true);
          }
          if (javaOptions) {
            setGeneratedJavaOptsKey(
              JSON.stringify([javaOptions, selectedTrafficProfileID, resolvedTrafficJSON])
            );
            setGeneratedBuiltinKey(null);
          } else {
            const resolvedProfile =
              res.script.profile && !res.script.profile.startsWith('javagen:')
                ? res.script.profile
                : builtinProfile;
            setScriptProfile(resolvedProfile);
            setGeneratedBuiltinKey(
              JSON.stringify([
                nextRt,
                resolvedProfile,
                nextRt === 'dotnet' ? resolvedDotNetVersion : '',
                selectedTrafficProfileID,
                resolvedTrafficJSON,
              ])
            );
            setGeneratedJavaOptsKey(null);
          }
          if (requestDotNetOptions?.mode === 'advanced') {
            setGeneratedDotNetOptsKey(
              JSON.stringify([requestDotNetOptions, selectedTrafficProfileID, resolvedTrafficJSON])
            );
            setGeneratedBuiltinKey(null);
          } else {
            setGeneratedDotNetOptsKey(null);
          }
          if (forceNewKey) {
            pushToast(t('modal.toast_draft_psk'), 'info');
          }
        }
      } catch (err) {
        if (seq === scriptSeqRef.current) {
          setScriptErrorRaw(err);
          setError(formatErrorHint(err));
        }
      } finally {
        if (seq === scriptSeqRef.current) setScriptLoading(false);
      }
    },
    [
      runtime,
      scriptProfile,
      dotnetTargetVersion,
      dotnetGenMode,
      dotnetOpts,
      javaGenMode,
      javaOpts,
      parsedTrafficProfile,
      selectedTrafficProfileID,
      setRuntime,
      onEditConnectionPatch,
      onResetConnectionTest,
      setError,
      isEdit,
      localSite,
      trafficProfileJSON,
      t,
      setLocalSite,
      onUpdated,
      draftId,
      setValidTrafficProfile,
    ]
  );

  const handleRegenerateForEditedProfile = useCallback(() => {
    if (!parsedTrafficProfile) return;
    void refreshPreviewForRuntime(runtime, false, undefined, undefined, parsedTrafficProfile);
  }, [parsedTrafficProfile, refreshPreviewForRuntime, runtime]);

  const handleRotateKeyConfirm = useCallback(async () => {
    if (!localSite) return;
    setRotateConfirmOpen(false);
    setRedeployRequiredFilename('');
    setRuntimeReexportNotice('');
    setError('');
    const rawRotateJavaOpts =
      runtime === 'java' && javaGenMode === 'advanced' ? javaOpts : undefined;
    const rotateProbeErrorKey = rawRotateJavaOpts
      ? javaProbeValidationErrorKey(rawRotateJavaOpts)
      : null;
    if (rotateProbeErrorKey) {
      setError(t(rotateProbeErrorKey));
      return;
    }
    const rotateJavaOpts = rawRotateJavaOpts
      ? normalizeJavaOptionsForRequest(rawRotateJavaOpts)
      : undefined;
    setRotatingKey(true);
    try {
      const rotateDotNetOptions: DotNetGenOptions | undefined =
        runtime === 'dotnet'
          ? dotnetGenMode === 'advanced'
            ? { ...dotnetOpts, mode: 'advanced' }
            : {
                target_version: normalizeDotNetTargetVersion(
                  effectiveBuiltinProfile,
                  dotnetTargetVersion
                ),
              }
          : undefined;
      const gen = await api.rotateKey(
        localSite.id,
        runtime !== localSite.runtime ? runtime : undefined,
        scriptProfile || undefined,
        rotateJavaOpts,
        parsedTrafficProfile,
        selectedTrafficProfileID || undefined,
        rotateDotNetOptions
      );
      setScript(gen);
      setScriptCompiledProfileJSON(
        parsedTrafficProfile ? trafficProfileJSON : serializeTrafficProfile(gen.traffic_profile)
      );
      setGeneratedJavaOptsKey(
        rawRotateJavaOpts
          ? JSON.stringify([rawRotateJavaOpts, selectedTrafficProfileID, trafficProfileJSON])
          : null
      );
      setGeneratedDotNetOptsKey(
        rotateDotNetOptions?.mode === 'advanced'
          ? JSON.stringify([rotateDotNetOptions, selectedTrafficProfileID, trafficProfileJSON])
          : null
      );
      if (rotateJavaOpts || rotateDotNetOptions?.mode === 'advanced') {
        onEditConnectionPatch?.(gen.connection_patch);
      }
      saveSiteGeneratorPreference(localSite.id, {
        runtime,
        scriptProfile:
          !rawRotateJavaOpts && rotateDotNetOptions?.mode !== 'advanced'
            ? effectiveBuiltinProfile
            : undefined,
        dotnetTargetVersion: runtime === 'dotnet' ? dotnetTargetVersion : undefined,
        dotnetGenMode: runtime === 'dotnet' ? dotnetGenMode : undefined,
        dotnetOpts: rotateDotNetOptions?.mode === 'advanced' ? rotateDotNetOptions : undefined,
        javaGenMode: runtime === 'java' ? javaGenMode : undefined,
        javaOpts: rawRotateJavaOpts,
      });
      setGuideTab('deploy');
      const refreshed = await api.getSite(localSite.id);
      setLocalSite(refreshed.site);
      await onUpdated?.(refreshed.site);
      setRedeployRequiredFilename(gen.filename);
      pushToast(t('modal.toast_key_rotated_short'), 'success');
    } catch (err) {
      setError(formatErrorHint(err));
    } finally {
      setRotatingKey(false);
    }
  }, [
    localSite,
    setError,
    runtime,
    javaGenMode,
    javaOpts,
    scriptProfile,
    effectiveBuiltinProfile,
    dotnetTargetVersion,
    dotnetGenMode,
    dotnetOpts,
    parsedTrafficProfile,
    selectedTrafficProfileID,
    trafficProfileJSON,
    setLocalSite,
    onEditConnectionPatch,
    onUpdated,
    t,
  ]);

  const handleDownloadScript = useCallback(async () => {
    if (!script || downloadingRef.current) return;
    downloadingRef.current = true;
    try {
      const primaryArt = script.artifacts?.[0];
      const isBase64 = primaryArt?.encoding === 'base64';
      const result = await saveFileWithPicker({
        filename: primaryArt?.filename || script.filename,
        content: primaryArt ? primaryArt.content : script.content,
        encoding: isBase64 ? 'base64' : 'utf8',
        contentType: isBase64
          ? primaryArt.content_type || 'application/octet-stream'
          : primaryArt?.content_type || script.content_type,
      });
      if (result.status === 'saved') {
        setScriptExported(true);
        setRedeployRequiredFilename('');
        setRuntimeReexportNotice('');
        pushToast(t('modal.toast_downloaded_script', { filename: script.filename }), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      downloadingRef.current = false;
    }
  }, [script, t]);

  const handleCopyScript = useCallback(async () => {
    if (!script) return;
    await copyText(script.content);
    setScriptExported(true);
    setRedeployRequiredFilename('');
    setRuntimeReexportNotice('');
    pushToast(t('modal.toast_copied_script', { filename: script.filename }), 'success');
  }, [script, t]);

  const currentJavaOptsKey = useMemo(
    () => JSON.stringify([javaOpts, selectedTrafficProfileID, trafficProfileJSON]),
    [javaOpts, selectedTrafficProfileID, trafficProfileJSON]
  );
  const isJavaOptsDirty =
    runtime === 'java' && javaGenMode === 'advanced' && generatedJavaOptsKey !== currentJavaOptsKey;

  const currentDotNetOptsKey = useMemo(
    () => JSON.stringify([dotnetOpts, selectedTrafficProfileID, trafficProfileJSON]),
    [dotnetOpts, selectedTrafficProfileID, trafficProfileJSON]
  );
  const isDotNetOptsDirty =
    runtime === 'dotnet' &&
    dotnetGenMode === 'advanced' &&
    generatedDotNetOptsKey !== currentDotNetOptsKey;

  const currentBuiltinKey = useMemo(
    () =>
      JSON.stringify([
        runtime,
        effectiveBuiltinProfile,
        selectedTrafficProfileID,
        trafficProfileJSON,
      ]),
    [runtime, effectiveBuiltinProfile, selectedTrafficProfileID, trafficProfileJSON]
  );
  const isBuiltinDirty =
    !isEdit &&
    (runtime !== 'java' || javaGenMode === 'builtin') &&
    (runtime !== 'dotnet' || dotnetGenMode === 'builtin') &&
    generatedBuiltinKey !== currentBuiltinKey;

  const editedProfileDirtyForScript = Boolean(
    isEdit &&
    trafficProfileJSON.trim() &&
    scriptCompiledProfileJSON &&
    trafficProfileJSON !== scriptCompiledProfileJSON
  );

  return {
    draftId,
    setDraftId,
    javaGenAvailable,
    javaGenStatusLoading,
    javaGenPackers,
    javaGenServers,
    javaGenMode,
    setJavaGenMode: updateJavaGenMode,
    javaOpts,
    setJavaOpts: updateJavaOpts,
    isJavaOptsDirty,
    generatedJavaOptsKey,
    setGeneratedJavaOptsKey,
    dotnetGenMode,
    setDotnetGenMode: updateDotNetGenMode,
    dotnetOpts,
    setDotnetOpts,
    isDotNetOptsDirty,
    generatedDotNetOptsKey,
    setGeneratedDotNetOptsKey,
    isBuiltinDirty,
    generatedBuiltinKey,
    setGeneratedBuiltinKey,
    scriptProfile: effectiveBuiltinProfile,
    setScriptProfile,
    dotnetTargetVersion,
    setDotnetTargetVersion,
    script,
    setScript,
    scriptLoading,
    scriptErrorRaw,
    scriptError,
    scriptExported,
    guideTab,
    setGuideTab,
    rotatingKey,
    rotateConfirmOpen,
    setRotateConfirmOpen,
    redeployRequiredFilename,
    runtimeReexportNotice,
    editedProfileDirtyForScript,
    selectRuntimeForCreate,
    refreshPreviewForRuntime,
    handleRegenerateForEditedProfile,
    handleRotateKeyConfirm,
    handleDownloadScript,
    handleCopyScript,
  };
}
