import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  CodeIcon,
  Copy01Icon,
  Download01Icon,
  Key01Icon,
  Link01Icon,
  RefreshIcon,
  SlidersHorizontalIcon,
} from '@hugeicons/core-free-icons';

import { api, classifyError, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { FailedState } from '@/components/empty/FailedState';
import { GuideStepsBox } from '@/components/site-config/GuideStepsBox';
import {
  defaultJavaOptions,
  JavaGenAdvancedForm,
} from '@/components/site-config/JavaGenAdvancedForm';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { pushToast } from '@/components/ui/toast';
import { DisabledTooltipWrapper, TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  DEFAULT_RUNTIME,
  getBuiltinProfiles,
  getDefaultBuiltinProfileId,
  getRuntimeMeta,
  RUNTIME_ORDER,
} from '@/lib/runtimeMeta';
import { saveFileWithPicker } from '@/lib/saveFile';
import {
  DEFAULT_HTTP_TRAFFIC_PROFILE_ID,
  DEFAULT_SOAP_TRAFFIC_PROFILE_ID,
  DEFAULT_WS_TRAFFIC_PROFILE_ID,
  effectiveTrafficProtocol,
  isRawWebSocketComponent,
  isSoapTrafficProfileCompatible,
  isTrafficProfileCompatibleWithProtocol,
  shortContractHash,
} from '@/lib/trafficProfile';
import type {
  ConnectionPatch,
  GeneratedScript,
  JavaGenOptions,
  JavaGenServer,
  JavaPackerCategory,
  RuntimeType,
  TrafficProfile,
} from '@/types';

type ScriptArtifactItem = NonNullable<GeneratedScript['artifacts']>[number];

interface Props {
  initialProfileId?: string | null;
  onOpenTrafficProfilesLibrary?: () => void;
  onPairSite?: (runtime: RuntimeType, profileId: string, connectionPatch?: ConnectionPatch) => void;
}

function splitProfileLabel(raw: string): { title: string; file?: string } {
  const match = raw.match(/^(.*?)\s*\(([^()]+)\)\s*$/);
  if (!match) return { title: raw };
  return { title: match[1].trim(), file: match[2].trim() };
}

function decodedBase64ByteLength(value: string): number {
  const clean = value.replace(/\s+/g, '');
  if (!clean) return 0;
  const padding = clean.endsWith('==') ? 2 : clean.endsWith('=') ? 1 : 0;
  return Math.max(0, Math.floor((clean.length * 3) / 4) - padding);
}

export const GeneratorView: React.FC<Props> = ({
  initialProfileId,
  onOpenTrafficProfilesLibrary,
  onPairSite,
}) => {
  const { t, locale } = useI18n();

  const [profiles, setProfiles] = useState<TrafficProfile[]>([]);
  const [profilesLoading, setProfilesLoading] = useState(true);
  const [profilesErrorRaw, setProfilesErrorRaw] = useState<unknown>(null);
  const [selectedProfileId, setSelectedProfileId] = useState('');

  const [runtime, setRuntime] = useState<RuntimeType>(DEFAULT_RUNTIME);
  const [scriptProfile, setScriptProfile] = useState<string>(
    getDefaultBuiltinProfileId(DEFAULT_RUNTIME)
  );
  const [javaGenStatus, setJavaGenStatus] = useState<'loading' | 'available' | 'unavailable'>(
    'loading'
  );
  const [javaGenPackers, setJavaGenPackers] = useState<JavaPackerCategory[]>([]);
  const [javaGenServers, setJavaGenServers] = useState<JavaGenServer[]>([]);
  const [javaGenMode, setJavaGenMode] = useState<'builtin' | 'advanced'>('builtin');
  const [javaOpts, setJavaOpts] = useState<JavaGenOptions>(defaultJavaOptions);

  const [script, setScript] = useState<GeneratedScript | null>(null);
  const [scriptLoading, setScriptLoading] = useState(false);
  const [scriptErrorRaw, setScriptErrorRaw] = useState<unknown>(null);
  const [generatedBuiltinKey, setGeneratedBuiltinKey] = useState<string | null>(null);
  const [generatedJavaOptsKey, setGeneratedJavaOptsKey] = useState<string | null>(null);
  const [draftState, setDraftState] = useState<{ id: string; profileKey: string } | null>(null);
  const [downloading, setDownloading] = useState(false);

  const seqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);

  const loadProfiles = useCallback(async () => {
    setProfilesLoading(true);
    setProfilesErrorRaw(null);
    try {
      const res = await api.listTrafficProfiles();
      const list = res.traffic_profiles || [];
      setProfiles(list);
      setSelectedProfileId((prev) => {
        if (initialProfileId && list.some((p) => p.id === initialProfileId)) {
          return initialProfileId;
        }
        if (prev && list.some((p) => p.id === prev)) {
          return prev;
        }
        return (
          list.find((p) => p.id === DEFAULT_HTTP_TRAFFIC_PROFILE_ID)?.id ||
          list.find((p) => p.builtin)?.id ||
          list[0]?.id ||
          ''
        );
      });
    } catch (err) {
      setProfilesErrorRaw(err);
    } finally {
      setProfilesLoading(false);
    }
  }, [initialProfileId]);

  useEffect(() => {
    void loadProfiles();
  }, [loadProfiles]);

  useEffect(() => {
    if (!initialProfileId || profiles.length === 0) return;
    if (profiles.some((p) => p.id === initialProfileId)) {
      setSelectedProfileId(initialProfileId);
    }
  }, [initialProfileId, profiles]);

  useEffect(() => {
    let cancelled = false;
    setJavaGenStatus('loading');
    api
      .javagenStatus()
      .then((st) => {
        if (cancelled) return;
        setJavaGenStatus(st.available ? 'available' : 'unavailable');
        setJavaGenPackers(st.packers ?? []);
        setJavaGenServers(st.servers ?? []);
      })
      .catch(() => {
        if (cancelled) return;
        setJavaGenStatus('unavailable');
        setJavaGenPackers([]);
        setJavaGenServers([]);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    return () => {
      abortRef.current?.abort();
    };
  }, []);

  const selectedProfile = useMemo(
    () => profiles.find((p) => p.id === selectedProfileId) || null,
    [profiles, selectedProfileId]
  );

  // Sync profile protocol when switching into/out of RawWebSocket component
  const desiredProtocol =
    runtime === 'java' && javaGenMode === 'advanced' && isRawWebSocketComponent(javaOpts.component)
      ? 'ws'
      : 'http';
  const prevDesiredProtocolRef = useRef(desiredProtocol);
  useEffect(() => {
    if (prevDesiredProtocolRef.current === desiredProtocol) return;
    prevDesiredProtocolRef.current = desiredProtocol;
    if (profiles.length === 0) return;
    if (selectedProfile && effectiveTrafficProtocol(selectedProfile) === desiredProtocol) {
      return;
    }
    const preferredID =
      desiredProtocol === 'ws' ? DEFAULT_WS_TRAFFIC_PROFILE_ID : DEFAULT_HTTP_TRAFFIC_PROFILE_ID;
    const replacement =
      profiles.find((p) => p.id === preferredID) ||
      profiles.find((p) => isTrafficProfileCompatibleWithProtocol(p, desiredProtocol));
    if (replacement) {
      setSelectedProfileId(replacement.id);
    }
  }, [desiredProtocol, profiles, selectedProfile]);

  // Auto-select SOAP 1.1 template for .NET IIS ASMX and restore previous profile when leaving
  const isAsmxMode = runtime === 'dotnet' && scriptProfile === 'iis-asmx';
  const asmxHandledRef = useRef(false);
  const asmxRestoreRef = useRef<{ beforeId: string; appliedId: string } | null>(null);
  useEffect(() => {
    if (!isAsmxMode) {
      asmxHandledRef.current = false;
      const snapshot = asmxRestoreRef.current;
      asmxRestoreRef.current = null;
      if (snapshot && selectedProfileId === snapshot.appliedId) {
        setSelectedProfileId(snapshot.beforeId);
      }
      return;
    }
    if (asmxHandledRef.current || profiles.length === 0) return;
    if (selectedProfile && isSoapTrafficProfileCompatible(selectedProfile)) {
      asmxHandledRef.current = true;
      return;
    }
    const replacement =
      profiles.find((p) => p.id === DEFAULT_SOAP_TRAFFIC_PROFILE_ID) ||
      profiles.find((p) => isSoapTrafficProfileCompatible(p));
    if (!replacement) return;
    asmxRestoreRef.current = { beforeId: selectedProfileId, appliedId: replacement.id };
    asmxHandledRef.current = true;
    setSelectedProfileId(replacement.id);
  }, [isAsmxMode, profiles, selectedProfile, selectedProfileId]);

  const visibleProfiles = useMemo(() => {
    if (isAsmxMode) {
      return profiles.filter((p) => isSoapTrafficProfileCompatible(p));
    }
    if (desiredProtocol === 'ws') {
      return profiles.filter(
        (p) => isTrafficProfileCompatibleWithProtocol(p, 'ws') || p.id === selectedProfileId
      );
    }
    return profiles;
  }, [isAsmxMode, desiredProtocol, profiles, selectedProfileId]);

  const builtinKey = useMemo(
    () =>
      JSON.stringify([
        runtime,
        scriptProfile || getDefaultBuiltinProfileId(runtime),
        selectedProfile?.id || '',
        selectedProfile?.hash || '',
        selectedProfile?.psk_hex || '',
      ]),
    [runtime, scriptProfile, selectedProfile]
  );

  const javaOptsKey = useMemo(
    () =>
      JSON.stringify([
        javaOpts,
        selectedProfile?.id || '',
        selectedProfile?.hash || '',
        selectedProfile?.psk_hex || '',
      ]),
    [javaOpts, selectedProfile]
  );

  const isBuiltinDirty = generatedBuiltinKey === null || generatedBuiltinKey !== builtinKey;
  const isJavaOptsDirty = generatedJavaOptsKey === null || generatedJavaOptsKey !== javaOptsKey;
  const isAdvancedJava = runtime === 'java' && javaGenMode === 'advanced';
  const isActiveDirty = isAdvancedJava ? isJavaOptsDirty : isBuiltinDirty;
  const awaitingGenerate = isAdvancedJava
    ? generatedJavaOptsKey === null
    : generatedBuiltinKey === null;

  const runtimeMeta = getRuntimeMeta(runtime, t);
  const builtinProfiles = useMemo(() => getBuiltinProfiles(runtime), [runtime]);
  const profilesError = useMemo(
    () => (profilesErrorRaw ? classifyError(profilesErrorRaw, locale) : null),
    [profilesErrorRaw, locale]
  );
  const scriptError = useMemo(
    () => (scriptErrorRaw ? classifyError(scriptErrorRaw, locale) : null),
    [scriptErrorRaw, locale]
  );

  const primaryBinaryArtifact =
    script?.artifacts?.[0]?.encoding === 'base64' ? script.artifacts[0] : null;
  const isBinary = Boolean(primaryBinaryArtifact);
  const artifactByteSize = primaryBinaryArtifact
    ? decodedBase64ByteLength(primaryBinaryArtifact.content)
    : script?.content
      ? new TextEncoder().encode(script.content).length
      : 0;
  const compiledHash = script?.traffic_profile_hash || script?.traffic_profile?.hash || '';

  const handleSelectRuntime = useCallback(
    (nextRt: RuntimeType) => {
      if (nextRt === runtime) return;
      abortRef.current?.abort();
      seqRef.current++;
      setRuntime(nextRt);
      setScriptProfile(getDefaultBuiltinProfileId(nextRt));
      setJavaGenMode('builtin');
      asmxRestoreRef.current = null;
      asmxHandledRef.current = false;
      setScript(null);
      setScriptErrorRaw(null);
      setScriptLoading(false);
      setGeneratedBuiltinKey(null);
      setGeneratedJavaOptsKey(null);
      setDraftState(null);
    },
    [runtime]
  );

  const currentProfileDraftKey = `${selectedProfile?.id || ''}:${selectedProfile?.psk_hex || ''}`;
  const activeDraftId =
    draftState?.profileKey === currentProfileDraftKey ? draftState.id : undefined;

  const handleGenerate = useCallback(async () => {
    if (!selectedProfile) {
      pushToast(t('gen.select_profile_hint'), 'error');
      return;
    }
    abortRef.current?.abort();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    const seq = ++seqRef.current;

    setScriptLoading(true);
    setScriptErrorRaw(null);
    const activeBuiltin = scriptProfile || getDefaultBuiltinProfileId(runtime);
    const activeJavaOpts = isAdvancedJava ? javaOpts : undefined;

    try {
      const res = await api.previewScript(
        runtime,
        activeDraftId,
        ctrl.signal,
        isAdvancedJava ? undefined : activeBuiltin,
        activeJavaOpts,
        undefined,
        selectedProfile.id
      );
      if (seq !== seqRef.current) return;
      setScript(res.script);
      if (res.draft_id) {
        setDraftState({ id: res.draft_id, profileKey: currentProfileDraftKey });
      }
      if (isAdvancedJava) {
        setGeneratedJavaOptsKey(javaOptsKey);
      } else {
        setGeneratedBuiltinKey(builtinKey);
      }
      pushToast(t('wizard.script_artifact_ready'), 'success');
    } catch (err) {
      if (seq !== seqRef.current || ctrl.signal.aborted) return;
      setScriptErrorRaw(err);
      pushToast(formatErrorHint(err), 'error');
    } finally {
      if (seq === seqRef.current) {
        setScriptLoading(false);
      }
    }
  }, [
    selectedProfile,
    activeDraftId,
    currentProfileDraftKey,
    scriptProfile,
    runtime,
    isAdvancedJava,
    javaOpts,
    javaOptsKey,
    builtinKey,
    t,
  ]);

  const handleCopyScript = useCallback(async () => {
    if (!script?.content || isBinary) return;
    const ok = await copyText(script.content);
    if (ok) {
      pushToast(t('modal.toast_copied_script', { filename: script.filename }), 'success');
    }
  }, [script, isBinary, t]);

  const handleDownloadArtifact = useCallback(
    async (target?: ScriptArtifactItem) => {
      if (!script || downloading) return;
      setDownloading(true);
      try {
        const artifact = target ?? script.artifacts?.[0];
        const encoding = artifact?.encoding === 'base64' ? 'base64' : 'utf8';
        const content = artifact ? artifact.content : script.content;
        const filename = artifact?.filename || script.filename;
        const res = await saveFileWithPicker({
          filename,
          content,
          encoding,
          contentType: artifact?.content_type || script.content_type,
        });
        if (res.status === 'saved') {
          pushToast(t('modal.toast_downloaded_script', { filename }), 'success');
        }
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      } finally {
        setDownloading(false);
      }
    },
    [script, downloading, t]
  );

  const handleDownloadScript = useCallback(async () => {
    await handleDownloadArtifact();
  }, [handleDownloadArtifact]);

  return (
    <div className="flex flex-col gap-6" data-testid="generator-view">
      <div className="flex flex-wrap items-start justify-between gap-4 border-b border-border/70 pb-4">
        <div className="flex flex-col gap-1">
          <h2 className="font-heading text-base font-semibold text-foreground">
            <ZhHeadingText>{t('nav.generator')}</ZhHeadingText>
          </h2>
          <p className="text-xs text-muted-foreground">{t('gen.subtitle')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {onOpenTrafficProfilesLibrary && (
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={onOpenTrafficProfilesLibrary}
            >
              <HugeiconsIcon
                icon={SlidersHorizontalIcon}
                strokeWidth={2}
                data-icon="inline-start"
              />
              {t('gen.manage_profiles')}
            </Button>
          )}
          {onPairSite && selectedProfile && (
            <Button
              type="button"
              size="sm"
              data-testid="generator-pair-site-btn"
              onClick={() =>
                onPairSite(
                  runtime,
                  selectedProfile.id,
                  !isActiveDirty ? script?.connection_patch : undefined
                )
              }
            >
              <HugeiconsIcon icon={Link01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('gen.pair_site_btn')}
            </Button>
          )}
        </div>
      </div>

      {profilesLoading ? (
        <div className="flex flex-col gap-4" data-testid="generator-loading">
          <Skeleton className="h-24 w-full rounded-xl" />
          <Skeleton className="h-48 w-full rounded-xl" />
        </div>
      ) : profilesError ? (
        <FailedState
          size="page"
          error={profilesError}
          title={t('empty.tp_failed')}
          onRetry={() => void loadProfiles()}
          retrying={profilesLoading}
        />
      ) : (
        <div className="flex flex-col gap-6">
          {/* 1. Profile binding */}
          <section className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4">
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
              <div className="lg:col-span-5">
                <Field>
                  <FieldLabel htmlFor="generator-profile-select">
                    {t('gen.profile_label')}
                  </FieldLabel>
                  <NativeSelect
                    id="generator-profile-select"
                    data-testid="generator-profile-select"
                    className="w-full"
                    value={selectedProfileId}
                    onChange={(e) => {
                      asmxRestoreRef.current = null;
                      setSelectedProfileId(e.target.value);
                    }}
                  >
                    {visibleProfiles.map((p) => (
                      <NativeSelectOption key={p.id} value={p.id}>
                        {p.name} ({effectiveTrafficProtocol(p).toUpperCase()})
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </Field>
              </div>
              {selectedProfile && (
                <div className="flex flex-col justify-center gap-1 lg:col-span-7">
                  <div className="flex flex-wrap items-center gap-2 text-[11px] text-muted-foreground">
                    <span className="rounded-sm bg-primary/10 px-2 py-0 font-mono font-medium text-primary">
                      {effectiveTrafficProtocol(selectedProfile).toUpperCase()}
                    </span>
                    <span className="font-mono">
                      {selectedProfile.request.method} · {selectedProfile.request.carrier.type} ·{' '}
                      {selectedProfile.request.encoding}
                    </span>
                    {selectedProfile.hash && (
                      <span className="font-mono">#{shortContractHash(selectedProfile.hash)}</span>
                    )}
                  </div>
                  {selectedProfile.password && (
                    <div className="flex flex-wrap items-center gap-2 text-[11px]">
                      <HugeiconsIcon
                        icon={Key01Icon}
                        strokeWidth={2}
                        className="size-3.5 shrink-0 text-primary"
                      />
                      <span className="text-muted-foreground">{t('gen.pw_badge')}:</span>
                      <code
                        data-testid="generator-profile-password"
                        className="font-mono text-foreground select-text"
                      >
                        {selectedProfile.password}
                      </code>
                    </div>
                  )}
                </div>
              )}
            </div>
          </section>

          {/* 2. Runtime selection */}
          <section className="flex flex-col gap-3">
            <h3 className="text-xs font-semibold text-foreground">{t('gen.runtime_label')}</h3>
            <RadioGroup
              value={runtime}
              onValueChange={(val) => handleSelectRuntime(val)}
              className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5"
            >
              {RUNTIME_ORDER.map((rt) => {
                const meta = getRuntimeMeta(rt, t);
                return (
                  <RadioOption
                    key={rt}
                    value={rt}
                    variant="card"
                    testId={`wizard-runtime-card-${rt}`}
                    label={meta.optionLabel}
                    description={meta.label}
                  />
                );
              })}
            </RadioGroup>
          </section>

          {/* 3. Format / JavaGen advanced configuration */}
          <section
            className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
            data-testid="wizard-script-options-content"
          >
            {runtime === 'java' ? (
              <JavaGenAdvancedForm
                javaGenAvailable={javaGenStatus === 'available'}
                javaGenStatusLoading={javaGenStatus === 'loading'}
                javaGenPackers={javaGenPackers}
                javaGenServers={javaGenServers}
                javaGenMode={javaGenMode}
                javaOpts={javaOpts}
                isDirty={isJavaOptsDirty}
                hasGenerated={generatedJavaOptsKey !== null}
                scriptLoading={scriptLoading}
                generateDisabled={!selectedProfile}
                onChangeMode={(mode) => {
                  if (mode === javaGenMode) return;
                  abortRef.current?.abort();
                  seqRef.current++;
                  setJavaGenMode(mode);
                  setScript(null);
                  setScriptErrorRaw(null);
                  setScriptLoading(false);
                  setGeneratedBuiltinKey(null);
                  setGeneratedJavaOptsKey(null);
                }}
                onChangeOpts={setJavaOpts}
                onGenerate={() => void handleGenerate()}
              />
            ) : null}

            {(!isAdvancedJava || runtime !== 'java') && (
              <div className="flex flex-col gap-3">
                <RadioGroup
                  value={scriptProfile}
                  onValueChange={(val) => setScriptProfile(val)}
                  className="grid grid-cols-1 gap-3 sm:grid-cols-2"
                >
                  {builtinProfiles.map((bp) => {
                    const parts = splitProfileLabel(bp.label);
                    return (
                      <RadioOption
                        key={bp.id}
                        value={bp.id}
                        testId={`script-profile-option-${bp.id}`}
                        label={parts.title}
                        description={
                          parts.file ? <span className="font-mono">{parts.file}</span> : undefined
                        }
                      />
                    );
                  })}
                </RadioGroup>

                <div className="flex items-center justify-end gap-2">
                  <Button
                    type="button"
                    size="sm"
                    data-testid="builtin-generate-btn"
                    disabled={scriptLoading || !selectedProfile}
                    onClick={() => void handleGenerate()}
                  >
                    {scriptLoading ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                    )}
                    {t('modal.javagen_generate')}
                  </Button>
                </div>
              </div>
            )}
          </section>

          {/* 4. Generated artifact & deploy/rollback guide */}
          <section className="flex flex-col gap-3">
            <div
              className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
              data-testid="create-site-script-panel"
            >
              {scriptLoading && (
                <div className="flex h-20 items-center justify-center gap-2 text-xs text-muted-foreground">
                  <Spinner />
                  {isAdvancedJava
                    ? t('modal.javagen_generating_artifact')
                    : t('modal.generating_script', {
                        filename: script?.filename || runtimeMeta.scriptFilename,
                      })}
                </div>
              )}

              {!scriptLoading && scriptError && !script && (
                <FailedState
                  size="card"
                  className="px-0 py-1"
                  error={scriptError}
                  title={t('empty.script_failed')}
                  onRetry={() => void handleGenerate()}
                  retrying={scriptLoading}
                />
              )}

              {!scriptLoading && !scriptError && awaitingGenerate && (
                <div
                  className="flex items-center justify-center gap-2 py-3 text-xs text-muted-foreground"
                  data-testid={
                    isAdvancedJava ? 'javagen-awaiting-artifact' : 'builtin-awaiting-artifact'
                  }
                >
                  <HugeiconsIcon icon={CodeIcon} strokeWidth={2} className="size-3.5 shrink-0" />
                  <span>{t('wizard.builtin_pending_artifact_title')}</span>
                </div>
              )}

              {!scriptLoading && !awaitingGenerate && script && (
                <>
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="flex min-w-0 flex-1 flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <HugeiconsIcon
                          icon={CodeIcon}
                          strokeWidth={2}
                          className="size-4 shrink-0 text-primary"
                        />
                        <span className="wrap-anywhere font-mono text-xs font-semibold text-foreground">
                          {script.filename}
                        </span>
                        {isActiveDirty ? (
                          <span
                            className="inline-flex items-center gap-1 rounded-sm bg-status-warn/15 px-2 py-1 text-[10px] font-medium text-status-warn"
                            data-testid="script-artifact-stale-badge"
                          >
                            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                            {t('wizard.script_artifact_stale')}
                          </span>
                        ) : (
                          <span className="rounded-sm bg-status-ok/15 px-2 py-1 text-[10px] font-medium text-status-ok">
                            {t('wizard.script_artifact_ready')}
                          </span>
                        )}
                        {compiledHash && (
                          <TooltipLabel
                            content={`${t('tp.script_hash_label')}: ${compiledHash}`}
                            touchBehavior="tap"
                          >
                            <span
                              tabIndex={0}
                              className="whitespace-nowrap rounded-sm bg-primary/10 px-2 py-1 font-mono text-[10px] text-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                              data-testid="script-contract-hash"
                            >
                              {t('tp.script_hash_label')} {shortContractHash(compiledHash)}
                            </span>
                          </TooltipLabel>
                        )}
                      </div>
                      <div className="flex flex-wrap items-center gap-3 font-mono text-[11px] text-muted-foreground">
                        <span>{runtimeMeta.label}</span>
                        {artifactByteSize > 0 && (
                          <span data-testid="script-artifact-size">
                            {formatBytes(artifactByteSize)}
                          </span>
                        )}
                        <TooltipLabel content={`SHA-256 ${script.sha256}`} touchBehavior="tap">
                          <span
                            tabIndex={0}
                            className="outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                            data-testid="script-artifact-sha256"
                          >
                            SHA-256 {script.sha256.slice(0, 16)}
                          </span>
                        </TooltipLabel>
                      </div>
                    </div>

                    {!isActiveDirty && (
                      <div className="flex shrink-0 items-center gap-2">
                        <DisabledTooltipWrapper
                          reason={isBinary ? t('wizard.copy_binary_disabled_hint') : undefined}
                        >
                          <Button
                            type="button"
                            size="xs"
                            variant="outline"
                            data-testid="create-site-copy-script"
                            disabled={scriptLoading || isBinary}
                            onClick={() => void handleCopyScript()}
                          >
                            <HugeiconsIcon
                              icon={Copy01Icon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('common.copy')}
                          </Button>
                        </DisabledTooltipWrapper>
                        <Button
                          type="button"
                          size="xs"
                          variant="default"
                          data-testid="create-site-download-script"
                          disabled={scriptLoading || downloading}
                          onClick={() => void handleDownloadScript()}
                        >
                          <HugeiconsIcon
                            icon={Download01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('modal.download')}
                        </Button>
                      </div>
                    )}
                  </div>

                  {!isActiveDirty && (script.artifacts?.length ?? 0) > 1 && (
                    <div
                      className="flex flex-col gap-2 border-t border-border/60 pt-2"
                      data-testid="generator-multi-artifacts"
                    >
                      {script.artifacts?.map((art, idx) => {
                        const byteLen =
                          art.encoding === 'base64'
                            ? decodedBase64ByteLength(art.content)
                            : new TextEncoder().encode(art.content).length;
                        return (
                          <div
                            key={`${art.filename}-${idx}`}
                            className="flex flex-wrap items-center justify-between gap-2 rounded-md bg-muted/30 px-3 py-2 text-xs"
                          >
                            <div className="flex min-w-0 items-center gap-2 font-mono">
                              <span className="truncate text-foreground">{art.filename}</span>
                              {byteLen > 0 && (
                                <span className="shrink-0 text-[11px] text-muted-foreground">
                                  {formatBytes(byteLen)}
                                </span>
                              )}
                            </div>
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              data-testid={`generator-download-artifact-${idx}`}
                              disabled={scriptLoading || downloading}
                              onClick={() => void handleDownloadArtifact(art)}
                            >
                              <HugeiconsIcon
                                icon={Download01Icon}
                                strokeWidth={2}
                                data-icon="inline-start"
                              />
                              {t('modal.download')}
                            </Button>
                          </div>
                        );
                      })}
                    </div>
                  )}

                  {scriptError && (
                    <Alert variant="destructive">
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>{formatErrorHint(scriptErrorRaw)}</AlertDescription>
                    </Alert>
                  )}

                  {isActiveDirty && (
                    <p className="text-[11px] text-status-warn">
                      {t('wizard.script_artifact_stale_desc')}
                    </p>
                  )}
                </>
              )}
            </div>

            {!scriptLoading &&
              !awaitingGenerate &&
              script &&
              (script.deploy_guide || script.rollback_guide) && (
                <Tabs
                  key={script.sha256}
                  defaultValue={script.deploy_guide ? 'deploy' : 'rollback'}
                  className="flex flex-col gap-2"
                >
                  <TabsList className="w-fit" aria-label={t('modal.script_tabs_aria')}>
                    {script.deploy_guide && (
                      <TabsTrigger value="deploy" data-testid="wizard-tab-deploy">
                        {t('modal.tab_deploy')}
                      </TabsTrigger>
                    )}
                    {script.rollback_guide && (
                      <TabsTrigger value="rollback" data-testid="wizard-tab-rollback">
                        {t('modal.tab_rollback')}
                      </TabsTrigger>
                    )}
                  </TabsList>
                  {script.deploy_guide && (
                    <TabsContent value="deploy" className="mt-0">
                      <GuideStepsBox
                        text={script.deploy_guide}
                        testId="wizard-inline-deploy-guide"
                      />
                    </TabsContent>
                  )}
                  {script.rollback_guide && (
                    <TabsContent value="rollback" className="mt-0">
                      <GuideStepsBox
                        text={script.rollback_guide}
                        testId="wizard-inline-rollback-guide"
                      />
                    </TabsContent>
                  )}
                </Tabs>
              )}
          </section>
        </div>
      )}
    </div>
  );
};
