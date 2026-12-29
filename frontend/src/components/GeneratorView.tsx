import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  Alert02Icon,
  AlertCircleIcon,
  CheckmarkCircle02Icon,
  CodeIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  Key01Icon,
  Link01Icon,
  RefreshIcon,
  TestTube01Icon,
  VenetianMaskIcon,
} from '@hugeicons/core-free-icons';

import { cn } from 'cn';

import { ApiError, api, classifyError, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { formatHexAsciiDump } from '@/components/file-manager/viewerUtils';
import { GuideStepsBox } from '@/components/site-config/GuideStepsBox';
import {
  defaultJavaOptions,
  JavaGenAdvancedForm,
  selectJavaContainerComponent,
} from '@/components/site-config/JavaGenAdvancedForm';
import {
  defaultDotNetOptions,
  DotNetGenAdvancedForm,
} from '@/components/site-config/DotNetGenAdvancedForm';
import {
  consumePendingGeneratorHandoff,
  type GeneratorHandoffPayload,
} from '@/components/site-config/generatorHandoff';
import { stashPendingPairGeneratorPreference } from '@/components/site-config/siteGeneratorPrefs';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldDescription, FieldLabel } from '@/components/ui/field';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { pushToast, pushUndoToast } from '@/components/ui/toast';
import { DisabledTooltipWrapper, TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { copyText } from '@/lib/clipboard';
import { useI18n } from '@/lib/i18n';
import {
  javaProbeValidationErrorKey,
  normalizeJavaOptionsForRequest,
  normalizeJavaOptionsForState,
  normalizeJavaProbeState,
} from '@/lib/java/javaProbe';
import {
  DEFAULT_RUNTIME,
  getBuiltinProfiles,
  getDefaultBuiltinProfileId,
  getRuntimeMeta,
  RUNTIME_ORDER,
} from '@/lib/runtimeMeta';
import {
  DOTNET_TARGET_VERSION_ORDER,
  formatCipherSuiteLabel,
  getDotNetTargetVersionConfig,
  normalizeDotNetTargetVersion,
} from '@/lib/site/siteProxy';
import { saveFileWithPicker } from '@/lib/saveFile';
import { FileToMemoryDialog } from '@/components/FileToMemoryDialog';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
import {
  DEFAULT_DUBBO_TRAFFIC_PROFILE_ID,
  DEFAULT_HTTP_TRAFFIC_PROFILE_ID,
  DEFAULT_SOAP_TRAFFIC_PROFILE_ID,
  DEFAULT_WS_TRAFFIC_PROFILE_ID,
  effectiveTrafficProtocol,
  filterGeneratorTrafficProfiles,
  isNativeDubboComponent,
  isRawWebSocketComponent,
  isRuntimeWebSocketSupported,
  isSoapTrafficProfileCompatible,
  isTrafficProfileCompatibleWithProtocol,
  shortContractHash,
} from '@/lib/traffic/trafficProfile';
import type {
  ConnectionPatch,
  DotNetGenMode,
  DotNetGenOptions,
  DotNetTargetVersion,
  GeneratedScript,
  GeneratorHistoryEntry,
  GeneratorSessionSnapshot,
  JavaGenOptions,
  JavaGenServer,
  JavaPackerCategory,
  RuntimeType,
  TrafficProfile,
} from '@/types';

type ScriptArtifactItem = NonNullable<GeneratedScript['artifacts']>[number];

interface Props {
  initialProfileId?: string | null;
  initialRuntime?: RuntimeType | null;
  profileJumpNonce?: number;
  draftConsumedNonce?: number;
  sessionSnapshot?: GeneratorSessionSnapshot | null;
  onSessionSnapshotChange?: (snapshot: GeneratorSessionSnapshot) => void;
  pairModalOpen?: boolean;
  onOpenTrafficProfilesLibrary?: () => void;
  onPairSite?: (
    runtime: RuntimeType,
    profileId: string,
    connectionPatch?: ConnectionPatch,
    trafficProfile?: TrafficProfile,
    draftId?: string
  ) => void;
}

function splitProfileLabel(raw: string): { title: string; file?: string } {
  const match = raw.match(/^(.*?)\s*\(([^()]+)\)\s*$/);
  if (!match) return { title: raw };
  return { title: match[1].trim(), file: match[2].trim() };
}

function isSuo5HistoryEntry(entry: GeneratorHistoryEntry): boolean {
  return (
    entry.runtime === 'java' &&
    entry.mode === 'javagen' &&
    entry.java_options?.shell_tool === 'suo5'
  );
}

const HEX_PREVIEW_MAX_BYTES = 16384;
const BASE64_PREVIEW_MAX_CHARS = Math.ceil((HEX_PREVIEW_MAX_BYTES + 3) / 3) * 4;
const HEX_BYTE_LUT = Array.from({ length: 256 }, (_, i) => i.toString(16).padStart(2, '0'));

function decodedBase64ByteLength(value: string): number {
  const clean = value.replace(/\s+/g, '');
  if (!clean) return 0;
  const padding = clean.endsWith('==') ? 2 : clean.endsWith('=') ? 1 : 0;
  return Math.max(0, Math.floor((clean.length * 3) / 4) - padding);
}

function decodeBase64ToHex(
  rawBase64: string,
  maxBytes = HEX_PREVIEW_MAX_BYTES
): { hex: string; totalBytes: number; truncated: boolean } {
  const clean = rawBase64.replace(/\s+/g, '').replace(/-/g, '+').replace(/_/g, '/');
  if (!clean) return { hex: '', totalBytes: 0, truncated: false };
  const totalBytes = decodedBase64ByteLength(clean);
  const maxChars = Math.ceil((maxBytes + 3) / 3) * 4;
  const slice = clean.length > maxChars ? clean.slice(0, maxChars) : clean;
  try {
    const bin = atob(slice);
    const shown = Math.min(bin.length, maxBytes);
    let hex = '';
    for (let i = 0; i < shown; i++) {
      hex += HEX_BYTE_LUT[bin.charCodeAt(i) & 0xff];
    }
    return { hex, totalBytes, truncated: totalBytes > shown };
  } catch {
    return { hex: '', totalBytes, truncated: false };
  }
}

export const GeneratorView: React.FC<Props> = ({
  initialProfileId,
  initialRuntime,
  profileJumpNonce = 0,
  draftConsumedNonce = 0,
  sessionSnapshot,
  onSessionSnapshotChange,
  pairModalOpen = false,
  onOpenTrafficProfilesLibrary,
  onPairSite,
}) => {
  const { t, locale } = useI18n();
  const initialHandoffRef = useRef<GeneratorHandoffPayload | null | undefined>(undefined);
  if (initialHandoffRef.current === undefined) {
    initialHandoffRef.current = consumePendingGeneratorHandoff();
  }
  const initialHandoff = initialHandoffRef.current;
  const handoffRuntime = initialHandoff?.runtime ?? initialRuntime ?? null;
  const handoffProfileId = initialHandoff?.profileId ?? null;
  const handoffChangedRuntime = Boolean(
    handoffRuntime && sessionSnapshot && handoffRuntime !== sessionSnapshot.runtime
  );
  const resolvedInitialRuntime: RuntimeType =
    handoffRuntime ?? sessionSnapshot?.runtime ?? DEFAULT_RUNTIME;
  const resolvedInitialScriptProfile = handoffChangedRuntime
    ? getDefaultBuiltinProfileId(resolvedInitialRuntime)
    : (sessionSnapshot?.scriptProfile ?? getDefaultBuiltinProfileId(resolvedInitialRuntime));

  const [profiles, setProfiles] = useState<TrafficProfile[]>([]);
  const [profilesLoading, setProfilesLoading] = useState(true);
  const [profilesErrorRaw, setProfilesErrorRaw] = useState<unknown>(null);
  const hasPendingProfileJump = Boolean(
    initialProfileId && profileJumpNonce > (sessionSnapshot?.appliedProfileJumpNonce ?? 0)
  );
  const [selectedProfileId, setSelectedProfileId] = useState(() => {
    if (handoffProfileId) return handoffProfileId;
    if (hasPendingProfileJump && initialProfileId) return initialProfileId;
    return sessionSnapshot?.selectedProfileId ?? '';
  });

  const [runtime, setRuntime] = useState<RuntimeType>(resolvedInitialRuntime);
  const [scriptProfile, setScriptProfile] = useState<string>(resolvedInitialScriptProfile);
  const [dotnetTargetVersion, setDotnetTargetVersion] = useState<DotNetTargetVersion>(() =>
    normalizeDotNetTargetVersion(
      resolvedInitialScriptProfile,
      handoffChangedRuntime ? undefined : sessionSnapshot?.dotnetTargetVersion
    )
  );
  const [dotnetGenMode, setDotnetGenMode] = useState<DotNetGenMode>(() =>
    handoffChangedRuntime ? 'builtin' : (sessionSnapshot?.dotnetGenMode ?? 'builtin')
  );
  const [dotnetOpts, setDotnetOpts] = useState<DotNetGenOptions>(() =>
    handoffChangedRuntime
      ? defaultDotNetOptions()
      : (sessionSnapshot?.dotnetOpts ?? defaultDotNetOptions())
  );
  const [dotnetCatalogReady, setDotnetCatalogReady] = useState(false);
  const [javaGenStatus, setJavaGenStatus] = useState<'loading' | 'available' | 'unavailable'>(
    'loading'
  );
  const [javaGenPackers, setJavaGenPackers] = useState<JavaPackerCategory[]>([]);
  const [javaGenServers, setJavaGenServers] = useState<JavaGenServer[]>([]);
  const [javaGenMode, setJavaGenMode] = useState<'builtin' | 'advanced'>(() =>
    handoffChangedRuntime ? 'builtin' : (sessionSnapshot?.javaGenMode ?? 'builtin')
  );
  const [javaOpts, setJavaOpts] = useState<JavaGenOptions>(() =>
    normalizeJavaOptionsForState(
      handoffChangedRuntime
        ? defaultJavaOptions()
        : (sessionSnapshot?.javaOpts ?? defaultJavaOptions())
    )
  );

  const [script, setScript] = useState<GeneratedScript | null>(() =>
    handoffChangedRuntime ? null : (sessionSnapshot?.script ?? null)
  );
  const [fileToMemoryOpen, setFileToMemoryOpen] = useState(false);
  const [scriptLoading, setScriptLoading] = useState(false);
  const [scriptErrorRaw, setScriptErrorRaw] = useState<unknown>(null);
  const [generatedBuiltinKey, setGeneratedBuiltinKey] = useState<string | null>(() =>
    handoffChangedRuntime ? null : (sessionSnapshot?.generatedBuiltinKey ?? null)
  );
  const [generatedJavaOptsKey, setGeneratedJavaOptsKey] = useState<string | null>(() =>
    handoffChangedRuntime ? null : (sessionSnapshot?.generatedJavaOptsKey ?? null)
  );
  const [generatedDotNetOptsKey, setGeneratedDotNetOptsKey] = useState<string | null>(() =>
    handoffChangedRuntime ? null : (sessionSnapshot?.generatedDotNetOptsKey ?? null)
  );
  const [draftState, setDraftState] = useState<{ id: string; profileKey: string } | null>(() =>
    handoffChangedRuntime ? null : (sessionSnapshot?.draftState ?? null)
  );
  const [history, setHistory] = useState<GeneratorHistoryEntry[]>([]);
  const [outputTab, setOutputTab] = useState<'result' | 'history'>(() =>
    handoffChangedRuntime ? 'result' : (sessionSnapshot?.outputTab ?? 'result')
  );
  const [activeHistoryId, setActiveHistoryId] = useState<string | null>(() =>
    handoffChangedRuntime ? null : (sessionSnapshot?.activeHistoryId ?? null)
  );
  const [downloading, setDownloading] = useState(false);
  const [activeArtifactIndex, setActiveArtifactIndex] = useState(0);
  const [wrapOverrideState, setWrapOverrideState] = useState<{
    artifactIndex: number;
    value: boolean | null;
  }>({ artifactIndex: 0, value: null });
  const [binaryViewMode, setBinaryViewMode] = useState<'hex' | 'base64'>('hex');

  const configScrollRef = useRef<HTMLDivElement | null>(null);
  const resultScrollRef = useRef<HTMLDivElement | null>(null);
  const seqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const appliedJumpNonceRef = useRef(sessionSnapshot?.appliedProfileJumpNonce ?? 0);
  const appliedDraftConsumedRef = useRef(draftConsumedNonce);
  const selectedProfileIdRef = useRef(selectedProfileId);
  selectedProfileIdRef.current = selectedProfileId;
  const modeStateRef = useRef({
    runtime,
    dotnetGenMode,
    scriptProfile,
    javaGenMode,
    javaComponent: javaOpts.component,
  });
  modeStateRef.current = {
    runtime,
    dotnetGenMode,
    scriptProfile,
    javaGenMode,
    javaComponent: javaOpts.component,
  };
  const asmxHandledRef = useRef(
    Boolean(
      sessionSnapshot &&
      sessionSnapshot.runtime === 'dotnet' &&
      sessionSnapshot.scriptProfile === 'iis-asmx' &&
      sessionSnapshot.dotnetGenMode !== 'advanced'
    )
  );
  const asmxRestoreRef = useRef<{ beforeId: string; appliedId: string } | null>(null);
  const protocolRestoreRef = useRef<{ beforeId: string; appliedId: string } | null>(null);

  const resetConflictingModeForProfile = useCallback((targetProfile: TrafficProfile) => {
    protocolRestoreRef.current = null;
    const mode = modeStateRef.current;
    if (
      mode.runtime === 'dotnet' &&
      mode.dotnetGenMode === 'builtin' &&
      mode.scriptProfile === 'iis-asmx' &&
      !isSoapTrafficProfileCompatible(targetProfile)
    ) {
      const nextBuiltin = getDefaultBuiltinProfileId('dotnet');
      asmxRestoreRef.current = null;
      asmxHandledRef.current = false;
      setScriptProfile(nextBuiltin);
      setDotnetTargetVersion(normalizeDotNetTargetVersion(nextBuiltin));
    }
    if (
      mode.runtime === 'java' &&
      mode.javaGenMode === 'advanced' &&
      isRawWebSocketComponent(mode.javaComponent) &&
      !isTrafficProfileCompatibleWithProtocol(targetProfile, 'ws')
    ) {
      setJavaGenMode('builtin');
    }
    if (effectiveTrafficProtocol(targetProfile) === 'dubbo') {
      setRuntime('java');
      setJavaGenMode('advanced');
      setJavaOpts((previous) =>
        selectJavaContainerComponent(
          previous,
          'dubbo',
          isNativeDubboComponent(previous.component) ? previous.component : 'dubbo_filter'
        )
      );
      return;
    }
    if (
      mode.runtime === 'java' &&
      mode.javaGenMode === 'advanced' &&
      isNativeDubboComponent(mode.javaComponent)
    ) {
      setJavaGenMode('builtin');
    }
  }, []);

  useEffect(() => {
    if (draftConsumedNonce <= appliedDraftConsumedRef.current) return;
    appliedDraftConsumedRef.current = draftConsumedNonce;
    setDraftState(null);
  }, [draftConsumedNonce]);

  const loadProfiles = useCallback(async () => {
    setProfilesLoading(true);
    setProfilesErrorRaw(null);
    try {
      const res = await api.listTrafficProfiles();
      const list = res.traffic_profiles || [];
      setProfiles(list);

      const jumpedProfile =
        profileJumpNonce > appliedJumpNonceRef.current && initialProfileId
          ? list.find((p) => p.id === initialProfileId) || null
          : null;
      let nextProfileId: string;
      if (jumpedProfile) {
        appliedJumpNonceRef.current = profileJumpNonce;
        resetConflictingModeForProfile(jumpedProfile);
        nextProfileId = jumpedProfile.id;
      } else {
        const currentId = selectedProfileIdRef.current;
        if (currentId && list.some((p) => p.id === currentId)) {
          nextProfileId = currentId;
        } else if (initialProfileId && list.some((p) => p.id === initialProfileId)) {
          nextProfileId = initialProfileId;
        } else {
          nextProfileId =
            list.find((p) => p.id === DEFAULT_HTTP_TRAFFIC_PROFILE_ID)?.id ||
            list.find((p) => p.builtin)?.id ||
            list[0]?.id ||
            '';
        }
      }
      setSelectedProfileId(nextProfileId);
    } catch (err) {
      setProfilesErrorRaw(err);
    } finally {
      setProfilesLoading(false);
    }
  }, [initialProfileId, profileJumpNonce, resetConflictingModeForProfile]);

  useEffect(() => {
    void loadProfiles();
  }, [loadProfiles]);

  useEffect(() => {
    if (profileJumpNonce <= appliedJumpNonceRef.current || profiles.length === 0) return;
    appliedJumpNonceRef.current = profileJumpNonce;
    const jumpedProfile = initialProfileId
      ? profiles.find((p) => p.id === initialProfileId) || null
      : null;
    if (jumpedProfile) {
      resetConflictingModeForProfile(jumpedProfile);
      setSelectedProfileId(jumpedProfile.id);
    }
  }, [initialProfileId, profileJumpNonce, profiles, resetConflictingModeForProfile]);

  useEffect(() => {
    let cancelled = false;
    api
      .listGeneratorHistory(50)
      .then((res) => {
        if (cancelled) return;
        setHistory(res.entries || []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, []);

  useEffect(() => {
    onSessionSnapshotChange?.({
      selectedProfileId,
      runtime,
      scriptProfile,
      dotnetTargetVersion,
      dotnetGenMode,
      dotnetOpts,
      javaGenMode,
      javaOpts,
      script,
      generatedBuiltinKey,
      generatedJavaOptsKey,
      generatedDotNetOptsKey,
      draftState,
      activeHistoryId,
      outputTab,
      appliedProfileJumpNonce: appliedJumpNonceRef.current,
    });
  }, [
    onSessionSnapshotChange,
    selectedProfileId,
    runtime,
    scriptProfile,
    dotnetTargetVersion,
    dotnetGenMode,
    dotnetOpts,
    javaGenMode,
    javaOpts,
    script,
    generatedBuiltinKey,
    generatedJavaOptsKey,
    generatedDotNetOptsKey,
    draftState,
    activeHistoryId,
    outputTab,
    profileJumpNonce,
  ]);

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

  const desiredProtocol =
    runtime === 'java' && javaGenMode === 'advanced' && isRawWebSocketComponent(javaOpts.component)
      ? 'ws'
      : runtime === 'java' &&
          javaGenMode === 'advanced' &&
          isNativeDubboComponent(javaOpts.component)
        ? 'dubbo'
        : 'http';
  const prevDesiredProtocolRef = useRef(desiredProtocol);
  useEffect(() => {
    const prevProtocol = prevDesiredProtocolRef.current;
    if (prevProtocol === desiredProtocol) return;
    prevDesiredProtocolRef.current = desiredProtocol;
    if (profiles.length === 0) return;

    if (desiredProtocol === 'http') {
      const snapshot = protocolRestoreRef.current;
      protocolRestoreRef.current = null;
      if (snapshot && snapshot.appliedId && selectedProfileId === snapshot.appliedId) {
        const savedHttp = profiles.find(
          (p) => p.id === snapshot.beforeId && isTrafficProfileCompatibleWithProtocol(p, 'http')
        );
        if (savedHttp) {
          setSelectedProfileId(savedHttp.id);
          return;
        }
      }
      if (selectedProfile && effectiveTrafficProtocol(selectedProfile) === 'http') {
        return;
      }
      const replacement =
        profiles.find((p) => p.id === DEFAULT_HTTP_TRAFFIC_PROFILE_ID) ||
        profiles.find((p) => isTrafficProfileCompatibleWithProtocol(p, 'http'));
      if (replacement) {
        setSelectedProfileId(replacement.id);
      }
      return;
    }

    if (prevProtocol === 'http') {
      protocolRestoreRef.current =
        selectedProfile && effectiveTrafficProtocol(selectedProfile) === 'http'
          ? { beforeId: selectedProfile.id, appliedId: '' }
          : null;
    } else if (protocolRestoreRef.current) {
      const snapshot = protocolRestoreRef.current;
      const stillAutoApplied =
        selectedProfileId === snapshot.appliedId ||
        (snapshot.appliedId === '' && selectedProfileId === snapshot.beforeId);
      if (!stillAutoApplied) {
        protocolRestoreRef.current = null;
      }
    }

    if (
      !protocolRestoreRef.current &&
      selectedProfile &&
      effectiveTrafficProtocol(selectedProfile) === 'http'
    ) {
      protocolRestoreRef.current = { beforeId: selectedProfile.id, appliedId: '' };
    }

    if (selectedProfile && effectiveTrafficProtocol(selectedProfile) === desiredProtocol) {
      return;
    }

    const preferredID =
      desiredProtocol === 'dubbo'
        ? DEFAULT_DUBBO_TRAFFIC_PROFILE_ID
        : DEFAULT_WS_TRAFFIC_PROFILE_ID;
    const replacement =
      profiles.find((p) => p.id === preferredID) ||
      profiles.find((p) => isTrafficProfileCompatibleWithProtocol(p, desiredProtocol));
    if (!replacement) {
      if (protocolRestoreRef.current && protocolRestoreRef.current.appliedId === '') {
        protocolRestoreRef.current = null;
      }
      return;
    }
    if (protocolRestoreRef.current) {
      protocolRestoreRef.current = {
        ...protocolRestoreRef.current,
        appliedId: replacement.id,
      };
    }
    setSelectedProfileId(replacement.id);
  }, [desiredProtocol, profiles, selectedProfile, selectedProfileId]);

  // Auto-select SOAP 1.1 template for .NET IIS ASMX and restore previous profile when leaving
  const isAsmxMode =
    runtime === 'dotnet' && dotnetGenMode === 'builtin' && scriptProfile === 'iis-asmx';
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

  const visibleProfiles = useMemo(
    () =>
      filterGeneratorTrafficProfiles(profiles, {
        runtime,
        desiredProtocol,
        isAsmxMode,
      }),
    [profiles, runtime, desiredProtocol, isAsmxMode]
  );

  const hasHiddenWsProfilesForRuntime = useMemo(
    () =>
      !isAsmxMode &&
      desiredProtocol === 'http' &&
      !isRuntimeWebSocketSupported(runtime) &&
      profiles.some((p) => effectiveTrafficProtocol(p) === 'ws'),
    [isAsmxMode, desiredProtocol, runtime, profiles]
  );

  useEffect(() => {
    if (profiles.length === 0 || visibleProfiles.length === 0) return;
    if (visibleProfiles.some((p) => p.id === selectedProfileId)) return;
    const preferredID =
      desiredProtocol === 'dubbo'
        ? DEFAULT_DUBBO_TRAFFIC_PROFILE_ID
        : desiredProtocol === 'ws'
          ? DEFAULT_WS_TRAFFIC_PROFILE_ID
          : isAsmxMode
            ? DEFAULT_SOAP_TRAFFIC_PROFILE_ID
            : DEFAULT_HTTP_TRAFFIC_PROFILE_ID;
    const fallback = visibleProfiles.find((p) => p.id === preferredID) || visibleProfiles[0];
    if (fallback) {
      setSelectedProfileId(fallback.id);
    }
  }, [profiles.length, visibleProfiles, selectedProfileId, desiredProtocol, isAsmxMode]);

  const builtinKey = useMemo(
    () =>
      JSON.stringify([
        runtime,
        scriptProfile || getDefaultBuiltinProfileId(runtime),
        runtime === 'dotnet' ? dotnetTargetVersion : '',
        selectedProfile?.id || '',
        selectedProfile?.hash || '',
        selectedProfile?.psk_hex || '',
      ]),
    [runtime, scriptProfile, dotnetTargetVersion, selectedProfile]
  );

  const javaOptsKey = useMemo(
    () =>
      javaOpts.shell_tool === 'suo5'
        ? JSON.stringify([javaOpts])
        : JSON.stringify([
            javaOpts,
            selectedProfile?.id || '',
            selectedProfile?.hash || '',
            selectedProfile?.psk_hex || '',
          ]),
    [javaOpts, selectedProfile]
  );
  const dotnetOptsKey = useMemo(
    () =>
      JSON.stringify([
        dotnetOpts,
        selectedProfile?.id || '',
        selectedProfile?.hash || '',
        selectedProfile?.psk_hex || '',
      ]),
    [dotnetOpts, selectedProfile]
  );

  const isBuiltinDirty = generatedBuiltinKey === null || generatedBuiltinKey !== builtinKey;
  const isJavaOptsDirty = generatedJavaOptsKey === null || generatedJavaOptsKey !== javaOptsKey;
  const isDotNetOptsDirty =
    generatedDotNetOptsKey === null || generatedDotNetOptsKey !== dotnetOptsKey;
  const isAdvancedJava = runtime === 'java' && javaGenMode === 'advanced';
  const isAdvancedDotNet = runtime === 'dotnet' && dotnetGenMode === 'advanced';
  const isSuo5Tool = isAdvancedJava && javaOpts.shell_tool === 'suo5';
  const showPairTargetAction = Boolean(onPairSite && selectedProfile && !isSuo5Tool);
  const isActiveDirty = isAdvancedJava
    ? isJavaOptsDirty
    : isAdvancedDotNet
      ? isDotNetOptsDirty
      : isBuiltinDirty;
  const awaitingGenerate = isAdvancedJava
    ? generatedJavaOptsKey === null
    : isAdvancedDotNet
      ? generatedDotNetOptsKey === null
      : generatedBuiltinKey === null;
  const hasGeneratedActive = !awaitingGenerate;
  const javaProbeInvalid =
    isAdvancedJava &&
    javaProbeValidationErrorKey({
      probe: normalizeJavaProbeState(javaOpts.probe),
      container: javaOpts.container,
      component: javaOpts.component,
    }) !== null;
  const generateButtonTestId = isAdvancedJava
    ? 'javagen-generate-btn'
    : isAdvancedDotNet
      ? 'dotnetgen-generate-btn'
      : 'builtin-generate-btn';
  const dirtyHintTestId = isAdvancedJava
    ? 'javagen-dirty-hint'
    : isAdvancedDotNet
      ? 'dotnetgen-dirty-hint'
      : 'builtin-dirty-hint';
  const generateButtonDisabled =
    scriptLoading ||
    (!isSuo5Tool && !selectedProfile) ||
    (isAdvancedJava && (javaGenStatus !== 'available' || javaProbeInvalid)) ||
    (isAdvancedDotNet && !dotnetCatalogReady);
  const generateButtonDisabledReason =
    isAdvancedJava && javaGenStatus === 'unavailable' ? t('modal.javagen_unavailable') : undefined;

  const activeHistoryEntry = useMemo(
    () => (activeHistoryId ? history.find((item) => item.id === activeHistoryId) || null : null),
    [activeHistoryId, history]
  );
  const scriptIsSuo5 = Boolean(
    script &&
    (activeHistoryEntry ? isSuo5HistoryEntry(activeHistoryEntry) : isSuo5Tool && !isActiveDirty)
  );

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

  const artifacts = script?.artifacts && script.artifacts.length > 0 ? script.artifacts : null;
  const safeArtifactIndex = artifacts ? Math.min(activeArtifactIndex, artifacts.length - 1) : 0;
  const activeArtifact = artifacts ? artifacts[safeArtifactIndex] : null;
  const isBinary = activeArtifact?.encoding === 'base64';
  const activeFilename = activeArtifact?.filename || script?.filename || '';
  const activeSha256 = activeArtifact?.sha256 || script?.sha256 || '';
  const activeRawContent = activeArtifact ? activeArtifact.content : script?.content || '';
  const artifactByteSize = activeRawContent
    ? isBinary
      ? decodedBase64ByteLength(activeRawContent)
      : new TextEncoder().encode(activeRawContent).length
    : 0;
  const compiledHash = script?.traffic_profile_hash || script?.traffic_profile?.hash || '';

  const textPreviewMeta = useMemo(() => {
    if (!script || isBinary) {
      return {
        linesCount: 0,
        charsCount: 0,
        lineNumbersText: '',
        displayCode: '',
        autoWrap: false,
      };
    }
    const displayCode =
      activeRawContent.length > 1 && activeRawContent.endsWith('\n')
        ? activeRawContent.slice(0, -1)
        : activeRawContent;
    const lines = displayCode ? displayCode.split('\n') : [''];
    const linesCount = lines.length;
    const charsCount = activeRawContent.length;
    const autoWrap = linesCount <= 2 && charsCount > 140;
    const lineNumbersText = Array.from({ length: linesCount }, (_, idx) => String(idx + 1)).join(
      '\n'
    );
    return { linesCount, charsCount, lineNumbersText, displayCode, autoWrap };
  }, [script, isBinary, activeRawContent]);

  const wrapOverride =
    wrapOverrideState.artifactIndex === safeArtifactIndex ? wrapOverrideState.value : null;
  const effectiveWrap = wrapOverride ?? textPreviewMeta.autoWrap;

  const binaryPreviewMeta = useMemo(() => {
    if (!script || !isBinary) return null;
    const decoded = decodeBase64ToHex(activeRawContent, HEX_PREVIEW_MAX_BYTES);
    const hexDump = formatHexAsciiDump(decoded.hex, 0, 16, HEX_PREVIEW_MAX_BYTES);
    return { ...decoded, hexDump };
  }, [script, isBinary, activeRawContent]);

  useEffect(() => {
    setActiveArtifactIndex(0);
    setWrapOverrideState({ artifactIndex: 0, value: null });
    setBinaryViewMode('hex');
    if (resultScrollRef.current) {
      resultScrollRef.current.scrollTop = 0;
    }
  }, [script?.sha256]);

  const handleSelectRuntime = useCallback(
    (nextRt: RuntimeType) => {
      if (nextRt === runtime) return;
      abortRef.current?.abort();
      seqRef.current++;
      setRuntime(nextRt);
      const nextBuiltin = getDefaultBuiltinProfileId(nextRt);
      setScriptProfile(nextBuiltin);
      setDotnetTargetVersion(normalizeDotNetTargetVersion(nextBuiltin));
      setDotnetGenMode('builtin');
      setDotnetOpts(defaultDotNetOptions());
      setDotnetCatalogReady(false);
      setJavaGenMode('builtin');
      asmxRestoreRef.current = null;
      asmxHandledRef.current = false;
      setScript(null);
      setScriptErrorRaw(null);
      setScriptLoading(false);
      setGeneratedBuiltinKey(null);
      setGeneratedJavaOptsKey(null);
      setGeneratedDotNetOptsKey(null);
      setDraftState(null);
      setActiveHistoryId(null);
    },
    [runtime]
  );

  const currentProfileDraftKey = `${selectedProfile?.id || ''}:${selectedProfile?.psk_hex || ''}`;
  const activeDraftId =
    draftState?.profileKey === currentProfileDraftKey ? draftState.id : undefined;

  const handleGenerate = useCallback(async () => {
    if (!isSuo5Tool && !selectedProfile) {
      pushToast(t('gen.select_profile_hint'), 'error');
      return;
    }
    abortRef.current?.abort();
    const ctrl = new AbortController();
    abortRef.current = ctrl;
    const seq = ++seqRef.current;

    setScriptLoading(true);
    setScriptErrorRaw(null);
    setOutputTab('result');
    const activeBuiltin = scriptProfile || getDefaultBuiltinProfileId(runtime);
    const activeJavaOpts = isAdvancedJava ? normalizeJavaOptionsForRequest(javaOpts) : undefined;
    const activeDotNetOpts: DotNetGenOptions | undefined =
      runtime !== 'dotnet'
        ? undefined
        : isAdvancedDotNet
          ? { ...dotnetOpts, mode: 'advanced' }
          : { target_version: normalizeDotNetTargetVersion(activeBuiltin, dotnetTargetVersion) };

    try {
      const requestPreview = (draftIdArg: string | undefined) =>
        api.previewScript(
          runtime,
          draftIdArg,
          ctrl.signal,
          isAdvancedJava || isAdvancedDotNet ? undefined : activeBuiltin,
          activeJavaOpts,
          undefined,
          isSuo5Tool ? undefined : selectedProfile?.id,
          activeDotNetOpts
        );
      let res: Awaited<ReturnType<typeof requestPreview>>;
      try {
        res = await requestPreview(isSuo5Tool ? undefined : activeDraftId);
      } catch (previewErr) {
        if (
          !isSuo5Tool &&
          activeDraftId &&
          previewErr instanceof ApiError &&
          previewErr.status === 400 &&
          /draft_id/i.test(previewErr.message)
        ) {
          setDraftState(null);
          res = await requestPreview(undefined);
        } else {
          throw previewErr;
        }
      }
      if (seq !== seqRef.current) return;
      setScript(res.script);
      if (!isSuo5Tool && res.draft_id) {
        setDraftState({ id: res.draft_id, profileKey: currentProfileDraftKey });
      }
      if (isAdvancedJava) {
        setGeneratedJavaOptsKey(javaOptsKey);
      } else if (isAdvancedDotNet) {
        setGeneratedDotNetOptsKey(dotnetOptsKey);
      } else {
        setGeneratedBuiltinKey(builtinKey);
      }
      setOutputTab('result');
      try {
        const primaryArt = res.script.artifacts?.[0];
        const primaryIsBin = primaryArt?.encoding === 'base64';
        const primaryRaw = primaryArt ? primaryArt.content : res.script.content;
        const primaryBytes = primaryRaw
          ? primaryIsBin
            ? decodedBase64ByteLength(primaryRaw)
            : new TextEncoder().encode(primaryRaw).length
          : 0;
        const mode = isAdvancedJava ? 'javagen' : isAdvancedDotNet ? 'dotnetgen' : 'builtin';
        const profileSummary = isAdvancedJava
          ? `${javaOpts.container}/${javaOpts.component}/${javaOpts.packer}`
          : isAdvancedDotNet
            ? `${dotnetOpts.container}/${dotnetOpts.component}/${dotnetOpts.packer || (dotnetOpts.container === 'aspnet_core' ? 'cs' : 'aspx')}`
            : activeBuiltin;
        const contractHash = isSuo5Tool
          ? ''
          : res.script.traffic_profile_hash ||
            res.script.traffic_profile?.hash ||
            selectedProfile?.hash ||
            '';
        const saved = await api.appendGeneratorHistory({
          runtime,
          mode,
          profile_id: profileSummary,
          traffic_profile_id: isSuo5Tool ? '' : selectedProfile?.id || '',
          traffic_profile_name: isSuo5Tool ? '' : selectedProfile?.name || '',
          traffic_profile_hash: contractHash,
          filename: primaryArt?.filename || res.script.filename,
          sha256: primaryArt?.sha256 || res.script.sha256,
          byte_size: primaryBytes,
          java_options: activeJavaOpts,
          dotnet_options: activeDotNetOpts,
          script: res.script,
        });
        if (seq === seqRef.current) {
          setActiveHistoryId(saved.entry.id);
          setHistory((prev) => [
            saved.entry,
            ...prev
              .filter(
                (item) =>
                  item.id !== saved.entry.id &&
                  !(
                    item.runtime === saved.entry.runtime &&
                    item.mode === saved.entry.mode &&
                    (item.profile_id || '') === (saved.entry.profile_id || '') &&
                    (item.traffic_profile_id || '') === (saved.entry.traffic_profile_id || '') &&
                    item.sha256 === saved.entry.sha256
                  )
              )
              .slice(0, 49),
          ]);
        }
      } catch {}
      pushToast(t('wizard.script_artifact_ready'), 'success');
    } catch (err) {
      if (seq !== seqRef.current || ctrl.signal.aborted) return;
      setScript(null);
      setGeneratedBuiltinKey(null);
      setGeneratedJavaOptsKey(null);
      setGeneratedDotNetOptsKey(null);
      setActiveHistoryId(null);
      setScriptErrorRaw(err);
    } finally {
      if (seq === seqRef.current) {
        setScriptLoading(false);
      }
    }
  }, [
    isSuo5Tool,
    selectedProfile,
    activeDraftId,
    currentProfileDraftKey,
    scriptProfile,
    dotnetTargetVersion,
    runtime,
    isAdvancedJava,
    isAdvancedDotNet,
    javaOpts,
    javaOptsKey,
    dotnetOpts,
    dotnetOptsKey,
    builtinKey,
    t,
  ]);

  const handleCopyScript = useCallback(async () => {
    if (!activeRawContent || isBinary) return;
    const ok = await copyText(activeRawContent);
    if (ok) {
      pushToast(t('modal.toast_copied_script', { filename: activeFilename }), 'success');
    }
  }, [activeRawContent, activeFilename, isBinary, t]);

  const handleCopyBase64 = useCallback(async () => {
    if (!activeRawContent) return;
    const ok = await copyText(activeRawContent);
    if (ok) {
      pushToast(t('modal.toast_copied_script', { filename: activeFilename }), 'success');
    }
  }, [activeRawContent, activeFilename, t]);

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
    await handleDownloadArtifact(activeArtifact ?? undefined);
  }, [handleDownloadArtifact, activeArtifact]);

  const handleRestoreHistoryEntry = useCallback(
    (entry: GeneratorHistoryEntry) => {
      abortRef.current?.abort();
      seqRef.current++;
      setScriptLoading(false);
      setScriptErrorRaw(null);

      const entryIsSuo5 = isSuo5HistoryEntry(entry);
      const nextIsAdvancedJava = entry.runtime === 'java' && entry.mode === 'javagen';
      const nextIsAdvancedDotNet = entry.runtime === 'dotnet' && entry.mode === 'dotnetgen';
      const nextJavaOpts = normalizeJavaOptionsForState(entry.java_options ?? javaOpts);
      const targetProtocol =
        nextIsAdvancedJava && isRawWebSocketComponent(nextJavaOpts.component)
          ? 'ws'
          : nextIsAdvancedJava && isNativeDubboComponent(nextJavaOpts.component)
            ? 'dubbo'
            : 'http';
      const isAsmxEntry =
        entry.runtime === 'dotnet' && entry.mode === 'builtin' && entry.profile_id === 'iis-asmx';

      const matchedProfile =
        !entryIsSuo5 && entry.traffic_profile_id
          ? profiles.find((p) => p.id === entry.traffic_profile_id) || null
          : null;
      if (!entryIsSuo5 && entry.traffic_profile_id && !matchedProfile && profiles.length > 0) {
        pushToast(
          t('gen.history_profile_missing', {
            name: entry.traffic_profile_name || entry.traffic_profile_id,
          }),
          'info'
        );
      }
      const matchedProfileCompatible =
        matchedProfile !== null &&
        (isAsmxEntry
          ? isSoapTrafficProfileCompatible(matchedProfile)
          : isTrafficProfileCompatibleWithProtocol(matchedProfile, targetProtocol));
      const primaryProfile = matchedProfileCompatible ? matchedProfile : null;
      const preferredFallbackId =
        targetProtocol === 'dubbo'
          ? DEFAULT_DUBBO_TRAFFIC_PROFILE_ID
          : targetProtocol === 'ws'
            ? DEFAULT_WS_TRAFFIC_PROFILE_ID
            : isAsmxEntry
              ? DEFAULT_SOAP_TRAFFIC_PROFILE_ID
              : DEFAULT_HTTP_TRAFFIC_PROFILE_ID;
      const fallbackProfile =
        !entryIsSuo5 && !primaryProfile
          ? profiles.find((p) => p.id === preferredFallbackId) ||
            profiles.find((p) =>
              isAsmxEntry
                ? isSoapTrafficProfileCompatible(p)
                : isTrafficProfileCompatibleWithProtocol(p, targetProtocol)
            ) ||
            null
          : null;
      const resolvedProfile = primaryProfile ?? fallbackProfile;
      const effectiveProfile = resolvedProfile ?? selectedProfile;
      const nextDotNetOpts: DotNetGenOptions = nextIsAdvancedDotNet
        ? {
            ...(entry.dotnet_options || defaultDotNetOptions('advanced')),
            mode: 'advanced',
            packer: entry.dotnet_options?.packer || 'cs',
          }
        : defaultDotNetOptions();

      prevDesiredProtocolRef.current = targetProtocol;
      protocolRestoreRef.current = null;
      asmxHandledRef.current = isAsmxEntry;
      asmxRestoreRef.current = null;

      if (resolvedProfile) {
        setSelectedProfileId(resolvedProfile.id);
      }
      if (entry.runtime !== runtime) {
        setDotnetCatalogReady(false);
      }
      setRuntime(entry.runtime);
      setDotnetGenMode(nextIsAdvancedDotNet ? 'advanced' : 'builtin');
      setDotnetOpts(nextDotNetOpts);

      if (nextIsAdvancedJava) {
        setJavaGenMode('advanced');
        if (entry.java_options) {
          setJavaOpts(nextJavaOpts);
        }
        setGeneratedJavaOptsKey(
          nextJavaOpts.shell_tool === 'suo5'
            ? JSON.stringify([nextJavaOpts])
            : JSON.stringify([
                nextJavaOpts,
                effectiveProfile?.id || '',
                effectiveProfile?.hash || '',
                effectiveProfile?.psk_hex || '',
              ])
        );
        setGeneratedBuiltinKey(null);
        setGeneratedDotNetOptsKey(null);
      } else if (nextIsAdvancedDotNet) {
        setJavaGenMode('builtin');
        setScriptProfile(getDefaultBuiltinProfileId(entry.runtime));
        setDotnetTargetVersion(
          normalizeDotNetTargetVersion(
            getDefaultBuiltinProfileId(entry.runtime),
            nextDotNetOpts.target_version
          )
        );
        setGeneratedBuiltinKey(null);
        setGeneratedJavaOptsKey(null);
        setGeneratedDotNetOptsKey(
          JSON.stringify([
            nextDotNetOpts,
            effectiveProfile?.id || '',
            effectiveProfile?.hash || '',
            effectiveProfile?.psk_hex || '',
          ])
        );
      } else {
        setJavaGenMode('builtin');
        const nextBuiltin = entry.profile_id || getDefaultBuiltinProfileId(entry.runtime);
        const nextDotNetVer = normalizeDotNetTargetVersion(
          nextBuiltin,
          entry.dotnet_options?.target_version
        );
        setScriptProfile(nextBuiltin);
        setDotnetTargetVersion(nextDotNetVer);
        setGeneratedBuiltinKey(
          JSON.stringify([
            entry.runtime,
            nextBuiltin,
            entry.runtime === 'dotnet' ? nextDotNetVer : '',
            effectiveProfile?.id || '',
            effectiveProfile?.hash || '',
            effectiveProfile?.psk_hex || '',
          ])
        );
        setGeneratedJavaOptsKey(null);
        setGeneratedDotNetOptsKey(null);
      }

      setScript(entry.script);
      setActiveHistoryId(entry.id);
      setOutputTab('result');
    },
    [profiles, runtime, selectedProfile, javaOpts, t]
  );

  const handlePairHistoryEntry = useCallback(
    (entry: GeneratorHistoryEntry) => {
      handleRestoreHistoryEntry(entry);
      if (!onPairSite) return;
      const matchedProfile = entry.traffic_profile_id
        ? profiles.find((p) => p.id === entry.traffic_profile_id) || null
        : null;
      const effectiveTrafficProfile =
        matchedProfile ?? entry.script.traffic_profile ?? selectedProfile ?? undefined;
      const profileId =
        matchedProfile?.id ||
        entry.script.traffic_profile?.id ||
        entry.traffic_profile_id ||
        selectedProfile?.id ||
        '';
      if (!profileId && !effectiveTrafficProfile) return;
      stashPendingPairGeneratorPreference({
        runtime: entry.runtime,
        scriptProfile: entry.mode === 'builtin' ? entry.profile_id : undefined,
        dotnetTargetVersion: entry.dotnet_options?.target_version,
        dotnetGenMode: entry.mode === 'dotnetgen' ? 'advanced' : 'builtin',
        dotnetOpts: entry.dotnet_options,
        javaGenMode: entry.mode === 'javagen' ? 'advanced' : 'builtin',
        javaOpts: entry.java_options,
      });
      onPairSite(entry.runtime, profileId, entry.script.connection_patch, effectiveTrafficProfile);
    },
    [handleRestoreHistoryEntry, onPairSite, profiles, selectedProfile]
  );

  const handleDeleteHistoryEntry = useCallback(
    async (entryId: string) => {
      const removedIndex = history.findIndex((item) => item.id === entryId);
      const removed = removedIndex >= 0 ? history[removedIndex] : null;
      const wasActive = activeHistoryId === entryId;
      try {
        await api.deleteGeneratorHistory(entryId);
        setHistory((prev) => prev.filter((item) => item.id !== entryId));
        setActiveHistoryId((prev) => (prev === entryId ? null : prev));
        if (removed) {
          pushUndoToast({
            message: t('gen.history_deleted_undo'),
            undoLabel: t('common.undo'),
            restoredMessage: t('common.restored'),
            onUndo: async () => {
              const restored = await api.appendGeneratorHistory({
                runtime: removed.runtime,
                mode: removed.mode,
                profile_id: removed.profile_id,
                traffic_profile_id: removed.traffic_profile_id,
                traffic_profile_name: removed.traffic_profile_name,
                traffic_profile_hash: removed.traffic_profile_hash,
                filename: removed.filename,
                sha256: removed.sha256,
                byte_size: removed.byte_size,
                java_options: removed.java_options,
                dotnet_options: removed.dotnet_options,
                script: removed.script,
              });
              setHistory((prev) => {
                const filtered = prev.filter((item) => item.id !== restored.entry.id);
                const insertAt = Math.min(Math.max(0, removedIndex), filtered.length);
                return [
                  ...filtered.slice(0, insertAt),
                  restored.entry,
                  ...filtered.slice(insertAt),
                ];
              });
              if (wasActive) {
                setActiveHistoryId(restored.entry.id);
              }
            },
          });
        } else {
          pushToast(t('gen.history_deleted'), 'info', 2500);
        }
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      }
    },
    [activeHistoryId, history, t]
  );

  const renderHistoryPanel = () => (
    <div
      className="flex min-h-0 flex-1 flex-col overflow-hidden rounded-xl border border-border bg-card"
      data-testid="generator-history-panel"
    >
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-muted/25 px-3 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <HugeiconsIcon
            icon={Activity01Icon}
            strokeWidth={2}
            className="size-4 shrink-0 text-primary"
          />
          <span className="text-xs font-semibold text-foreground">{t('gen.history_title')}</span>
          <span className="rounded-sm bg-muted px-1 py-0 font-mono text-3xs tabular-nums text-muted-foreground">
            {history.length}
          </span>
        </div>
        {!awaitingGenerate && script && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="generator-history-close-btn"
            onClick={() => setOutputTab('result')}
          >
            {t('gen.history_back_to_result')}
          </Button>
        )}
      </div>
      <p className="shrink-0 border-b border-border/50 px-3 py-2 text-2xs text-muted-foreground">
        {t('gen.history_desc')}
      </p>
      <ScrollArea
        className="min-h-0 flex-1"
        viewportClassName="flex flex-col divide-y divide-border/60"
      >
        {history.map((entry) => {
          const isCurrent =
            activeHistoryId === entry.id && !awaitingGenerate && !isActiveDirty && Boolean(script);
          const entryRuntimeLabel = getRuntimeMeta(entry.runtime, t).label;
          const entryIsSuo5 = isSuo5HistoryEntry(entry);
          const profileTitle = entryIsSuo5
            ? ''
            : entry.traffic_profile_name || entry.traffic_profile_id || '';
          const suo5GateHeader = entry.java_options?.suo5_header_name?.trim() || 'User-Agent';
          const canPairEntry = onPairSite && !entryIsSuo5;
          return (
            <div
              key={entry.id}
              className={cn(
                'flex flex-wrap items-center justify-between gap-2 px-3 py-2 transition-colors',
                isCurrent ? 'bg-primary/5' : 'hover:bg-muted/30'
              )}
            >
              <button
                type="button"
                aria-current={isCurrent ? 'true' : undefined}
                data-testid={`generator-history-item-${entry.id}`}
                onClick={() => handleRestoreHistoryEntry(entry)}
                className="flex min-w-0 flex-1 cursor-pointer flex-col gap-1 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
              >
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate font-mono text-xs font-semibold text-foreground">
                    {entry.filename}
                  </span>
                  <span className="rounded-sm bg-muted px-2 py-0 font-mono text-3xs text-muted-foreground">
                    {entryRuntimeLabel}
                    {entry.profile_id ? ` · ${entry.profile_id}` : ''}
                  </span>
                  {entryIsSuo5 && (
                    <span
                      className="rounded-sm bg-status-info/15 px-2 py-0 font-mono text-3xs font-medium text-status-info"
                      data-testid={`generator-history-suo5-${entry.id}`}
                    >
                      Suo5
                    </span>
                  )}
                  {entry.mode === 'dotnetgen' && (
                    <span
                      className="rounded-sm bg-primary/10 px-2 py-0 font-mono text-3xs font-medium text-primary"
                      data-testid={`generator-history-dotnetgen-${entry.id}`}
                    >
                      {t('gen.dotnet_history_badge')}
                    </span>
                  )}
                  {isCurrent && (
                    <span className="rounded-sm bg-status-ok/15 px-2 py-0 text-3xs font-medium text-status-ok">
                      {t('gen.history_active')}
                    </span>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-2 font-mono text-2xs text-muted-foreground">
                  {entryIsSuo5 ? (
                    <span>{t('gen.history_suo5_gate', { header: suo5GateHeader })}</span>
                  ) : (
                    <>
                      {profileTitle && <span className="truncate">{profileTitle}</span>}
                      {entry.traffic_profile_hash && (
                        <span>#{shortContractHash(entry.traffic_profile_hash)}</span>
                      )}
                    </>
                  )}
                  {entry.byte_size > 0 && <span>{formatBytes(entry.byte_size)}</span>}
                  <TooltipLabel content={formatLocalDateTime(entry.created_at)} touchBehavior="tap">
                    <span>{formatRelativeTime(entry.created_at, locale)}</span>
                  </TooltipLabel>
                </div>
              </button>

              <div className="flex shrink-0 items-center gap-1">
                {canPairEntry && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid={`generator-history-pair-${entry.id}`}
                    onClick={() => handlePairHistoryEntry(entry)}
                  >
                    <HugeiconsIcon icon={Link01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('gen.history_pair')}
                  </Button>
                )}
                <TooltipLabel content={t('gen.history_delete')} side="top">
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={t('gen.history_delete')}
                    data-testid={`generator-history-delete-${entry.id}`}
                    onClick={() => {
                      void handleDeleteHistoryEntry(entry.id);
                    }}
                  >
                    <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                  </Button>
                </TooltipLabel>
              </div>
            </div>
          );
        })}
      </ScrollArea>
    </div>
  );

  return (
    <div
      className="flex h-full min-h-0 flex-1 flex-col gap-6 overflow-hidden"
      data-testid="generator-view"
    >
      {profilesLoading ? (
        <div
          className="grid h-full min-h-0 flex-1 grid-cols-1 gap-4 lg:grid-cols-[464px_minmax(0,1fr)] lg:gap-6 xl:grid-cols-[504px_minmax(0,1fr)]"
          data-testid="generator-loading"
        >
          <div className="flex min-h-0 flex-col gap-4 lg:border-r lg:border-border/70 lg:pr-4">
            <Skeleton className="h-12 w-full rounded-md" />
            <Skeleton className="h-24 w-full rounded-xl" />
            <Skeleton className="h-28 w-full rounded-xl" />
            <Skeleton className="h-48 w-full rounded-xl" />
            <Skeleton className="mt-auto h-8 w-full rounded-md lg:mb-4" />
          </div>
          <div className="flex min-w-0 flex-col gap-4">
            <Skeleton className="h-12 w-full rounded-md" />
            <Skeleton className="h-64 w-full rounded-xl" />
            <Skeleton className="h-40 w-full rounded-xl" />
          </div>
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
        <div className="grid h-full min-h-0 flex-1 grid-cols-1 grid-rows-[minmax(220px,45%)_minmax(0,1fr)] gap-4 overflow-hidden lg:grid-cols-[464px_minmax(0,1fr)] lg:grid-rows-1 lg:gap-6 xl:grid-cols-[504px_minmax(0,1fr)]">
          <div className="flex min-h-0 flex-col overflow-hidden border-b border-border/70 pb-3 lg:border-r lg:border-b-0 lg:pr-4 lg:pb-0">
            <div className="flex shrink-0 flex-col gap-1 border-b border-border/60 pb-3">
              <div className="flex min-h-7 flex-wrap items-center justify-between gap-2">
                <h2 className="flex items-center gap-2 font-heading text-sm font-semibold text-foreground">
                  <HugeiconsIcon
                    icon={TestTube01Icon}
                    strokeWidth={2}
                    className="size-4 shrink-0 text-primary"
                  />
                  <ZhHeadingText>{t('nav.generator')}</ZhHeadingText>
                </h2>
                <div className="flex shrink-0 flex-wrap items-center gap-2">
                  {runtime === 'java' && (
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      data-testid="generator-file-to-memory-btn"
                      disabled={!selectedProfile}
                      onClick={() => setFileToMemoryOpen(true)}
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                      {t('gen.fileless_open')}
                    </Button>
                  )}
                </div>
              </div>
              <p className="truncate text-2xs text-muted-foreground">{t('gen.subtitle')}</p>
            </div>

            <ScrollArea
              className="min-h-0 flex-1"
              viewportRef={configScrollRef}
              viewportClassName="flex flex-col gap-3 pt-3 pr-4 pb-4"
              viewportProps={{ 'data-testid': 'generator-config-scroll' }}
            >
              <div className="grid min-w-0">
                <section
                  aria-hidden={isSuo5Tool || undefined}
                  inert={isSuo5Tool || undefined}
                  data-testid={isSuo5Tool ? undefined : 'generator-profile-card'}
                  className={cn(
                    'col-start-1 row-start-1 flex min-w-0 flex-col gap-2 rounded-2xl border border-border bg-card p-3',
                    isSuo5Tool && 'pointer-events-none invisible select-none'
                  )}
                >
                  <Field>
                    <div className="flex min-w-0 flex-col gap-1">
                      <div className="flex min-h-(--control-h-xs) flex-wrap items-center justify-between gap-2">
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          <FieldLabel
                            htmlFor={isSuo5Tool ? undefined : 'generator-profile-select'}
                            className="font-semibold text-foreground"
                          >
                            {t('gen.profile_label')}
                          </FieldLabel>
                          {isAsmxMode && (
                            <Badge
                              variant="warning"
                              className="text-3xs font-medium"
                              data-testid="generator-asmx-filter-badge"
                            >
                              {t('gen.asmx_soap_filter_badge')}
                            </Badge>
                          )}
                        </div>
                        {onOpenTrafficProfilesLibrary && (
                          <Button
                            type="button"
                            size="xs"
                            variant="ghost"
                            data-testid={isSuo5Tool ? undefined : 'generator-manage-profiles-btn'}
                            onClick={onOpenTrafficProfilesLibrary}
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
                      {selectedProfile && (
                        <div
                          data-testid={isSuo5Tool ? undefined : 'generator-profile-meta'}
                          className="flex min-h-4 min-w-0 items-center gap-1 font-mono text-3xs text-muted-foreground"
                        >
                          <span className="shrink-0 rounded-sm bg-primary/10 px-1 py-0 font-medium text-primary">
                            {effectiveTrafficProtocol(selectedProfile).toUpperCase()}
                          </span>
                          <span className="min-w-0 truncate">
                            {effectiveTrafficProtocol(selectedProfile) === 'dubbo'
                              ? t('tp.dubbo_card_summary')
                              : effectiveTrafficProtocol(selectedProfile) === 'ws'
                                ? `Upgrade · ${selectedProfile.request.carrier.type} · ${selectedProfile.request.encoding}`
                                : `${selectedProfile.request.method} · ${selectedProfile.request.carrier.type} · ${selectedProfile.request.encoding}`}
                          </span>
                          {selectedProfile.hash && (
                            <span className="shrink-0">
                              #{shortContractHash(selectedProfile.hash)}
                            </span>
                          )}
                        </div>
                      )}
                    </div>
                    <NativeSelect
                      id={isSuo5Tool ? undefined : 'generator-profile-select'}
                      size="sm"
                      data-testid={isSuo5Tool ? undefined : 'generator-profile-select'}
                      className="w-full"
                      value={selectedProfileId}
                      onChange={(e) => {
                        asmxRestoreRef.current = null;
                        protocolRestoreRef.current = null;
                        setSelectedProfileId(e.target.value);
                      }}
                    >
                      {visibleProfiles.map((p) => (
                        <NativeSelectOption key={p.id} value={p.id}>
                          {p.name} ({effectiveTrafficProtocol(p).toUpperCase()})
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                    {hasHiddenWsProfilesForRuntime && (
                      <FieldDescription data-testid="generator-php-ws-hint">
                        {t('gen.php_ws_unsupported_hint')}
                      </FieldDescription>
                    )}
                  </Field>

                  {selectedProfile?.password && (
                    <div className="flex min-h-7 items-center justify-between gap-2 rounded-md bg-muted/40 px-3 py-1 text-2xs">
                      <div className="flex min-w-0 items-center gap-2">
                        <HugeiconsIcon
                          icon={Key01Icon}
                          strokeWidth={2}
                          className="size-4 shrink-0 text-primary"
                        />
                        <span className="shrink-0 text-muted-foreground">{t('gen.pw_badge')}:</span>
                        <code
                          data-testid={isSuo5Tool ? undefined : 'generator-profile-password'}
                          className="truncate font-mono text-foreground select-text"
                        >
                          {selectedProfile.password}
                        </code>
                      </div>
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label={t('common.copy')}
                        onClick={() => {
                          if (!selectedProfile.password) return;
                          void copyText(selectedProfile.password).then((ok) => {
                            if (ok) {
                              pushToast(
                                t('common.copied_item', { label: t('gen.pw_badge') }),
                                'success'
                              );
                            }
                          });
                        }}
                      >
                        <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                      </Button>
                    </div>
                  )}
                </section>

                {isSuo5Tool && (
                  <section
                    className="col-start-1 row-start-1 flex min-w-0 flex-col gap-2 rounded-xl border border-dashed border-border/80 bg-muted/20 p-3"
                    data-testid="generator-profile-suo5-bypass"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-xs font-semibold text-muted-foreground">
                        {t('gen.profile_label')}
                      </span>
                      <span className="rounded-sm bg-muted px-2 py-0 font-mono text-3xs font-medium text-muted-foreground">
                        {t('gen.profile_suo5_bypass_badge')}
                      </span>
                    </div>
                    <div className="flex flex-1 items-center rounded-md bg-muted/35 px-3 py-2 text-2xs leading-relaxed text-muted-foreground">
                      {t('gen.profile_suo5_bypass_desc')}
                    </div>
                  </section>
                )}
              </div>

              <section className="flex flex-col gap-1">
                <h3 className="text-xs font-semibold text-foreground">{t('gen.runtime_label')}</h3>
                <RadioGroup
                  aria-label={t('gen.runtime_label')}
                  value={runtime}
                  onValueChange={(val) => handleSelectRuntime(val)}
                  className="grid grid-cols-3 gap-1 sm:grid-cols-5 xl:gap-2"
                >
                  {RUNTIME_ORDER.map((rt) => {
                    const meta = getRuntimeMeta(rt, t);
                    return (
                      <RadioOption
                        key={rt}
                        value={rt}
                        variant="compact-card"
                        testId={pairModalOpen ? undefined : `wizard-runtime-card-${rt}`}
                        label={meta.optionLabel}
                        description={meta.versionHint}
                      />
                    );
                  })}
                </RadioGroup>
              </section>

              <section
                className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4"
                data-testid="wizard-script-options-content"
              >
                {runtime === 'dotnet' ? (
                  <DotNetGenAdvancedForm
                    hideGenerateAction
                    dotnetGenMode={dotnetGenMode}
                    dotnetOpts={dotnetOpts}
                    isDirty={isDotNetOptsDirty}
                    hasGenerated={generatedDotNetOptsKey !== null}
                    scriptLoading={scriptLoading}
                    generateDisabled={!selectedProfile}
                    onCatalogReadyChange={setDotnetCatalogReady}
                    onChangeMode={(mode) => {
                      if (mode === dotnetGenMode) return;
                      abortRef.current?.abort();
                      seqRef.current++;
                      setDotnetGenMode(mode);
                      setDotnetOpts((previous) => ({ ...previous, mode }));
                      setScript(null);
                      setScriptErrorRaw(null);
                      setScriptLoading(false);
                      setGeneratedBuiltinKey(null);
                      setGeneratedDotNetOptsKey(null);
                      setActiveHistoryId(null);
                    }}
                    onChangeOpts={setDotnetOpts}
                    onGenerate={() => void handleGenerate()}
                  />
                ) : null}

                {runtime === 'java' ? (
                  <div className={cn('flex flex-col', isAdvancedJava ? 'gap-3' : 'gap-2')}>
                    <JavaGenAdvancedForm
                      allowSuo5
                      hideGenerateAction
                      javaGenAvailable={javaGenStatus === 'available'}
                      javaGenStatusLoading={javaGenStatus === 'loading'}
                      javaGenPackers={javaGenPackers}
                      javaGenServers={javaGenServers}
                      javaGenMode={javaGenMode}
                      javaOpts={javaOpts}
                      isDirty={isJavaOptsDirty}
                      hasGenerated={generatedJavaOptsKey !== null}
                      scriptLoading={scriptLoading}
                      generateDisabled={!isSuo5Tool && !selectedProfile}
                      activeProfileMatchCount={
                        isSuo5Tool ? 0 : (selectedProfile?.request.match?.length ?? 0)
                      }
                      activeProfileMatchRules={
                        isSuo5Tool ? undefined : selectedProfile?.request.match
                      }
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
                        setActiveHistoryId(null);
                      }}
                      onChangeOpts={setJavaOpts}
                      onGenerate={() => void handleGenerate()}
                    />
                    {isAdvancedJava && javaGenStatus === 'unavailable' && (
                      <Alert
                        className="border-status-warn/40 bg-status-warn/8"
                        data-testid="generator-javagen-unavailable-alert"
                      >
                        <HugeiconsIcon
                          icon={Alert02Icon}
                          strokeWidth={2}
                          className="text-status-warn"
                        />
                        <AlertDescription className="text-2xs leading-relaxed">
                          {t('modal.javagen_unavailable')}
                        </AlertDescription>
                      </Alert>
                    )}
                    {!isSuo5Tool && (
                      <div className="flex items-center gap-2">
                        <Badge
                          variant={
                            isAdvancedJava && javaOpts.target_jdk >= 8 ? 'default' : 'secondary'
                          }
                          data-testid="java-tier-badge"
                        >
                          <span>
                            {isAdvancedJava && javaOpts.target_jdk >= 8
                              ? t('gen.java_tier_jdk8_modern')
                              : t('gen.java_tier_java5_baseline')}
                          </span>
                        </Badge>
                      </div>
                    )}
                  </div>
                ) : null}

                {!isAdvancedJava && !isAdvancedDotNet && (
                  <div className="flex flex-col gap-3">
                    <RadioGroup
                      aria-label={t('gen.script_profile_label')}
                      value={scriptProfile}
                      onValueChange={(val) => {
                        setScriptProfile(val);
                        if (runtime === 'dotnet') {
                          const cfg = getDotNetTargetVersionConfig(val);
                          setDotnetTargetVersion(cfg.defaultVersion);
                        }
                      }}
                      className="grid grid-cols-1 gap-2 sm:grid-cols-2"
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
                              parts.file ? (
                                <span className="font-mono">{parts.file}</span>
                              ) : undefined
                            }
                          />
                        );
                      })}
                    </RadioGroup>

                    {runtime === 'dotnet' && dotnetGenMode === 'builtin' && (
                      <Field>
                        <FieldLabel htmlFor="generator-dotnet-target-version">
                          {t('gen.dotnet_target_version')}
                        </FieldLabel>
                        <NativeSelect
                          id="generator-dotnet-target-version"
                          size="sm"
                          className="w-full"
                          data-testid="dotnet-target-version-select"
                          value={dotnetTargetVersion}
                          onChange={(e) =>
                            setDotnetTargetVersion(e.target.value as DotNetTargetVersion)
                          }
                        >
                          {DOTNET_TARGET_VERSION_ORDER.map((ver) => {
                            const cfg = getDotNetTargetVersionConfig(scriptProfile);
                            const disabled = cfg.disabled.includes(ver);
                            const labelKey =
                              ver === 'net8'
                                ? 'gen.dotnet_target_net8'
                                : ver === 'net45'
                                  ? 'gen.dotnet_target_net45'
                                  : 'gen.dotnet_target_net35';
                            return (
                              <NativeSelectOption key={ver} value={ver} disabled={disabled}>
                                {t(labelKey)}
                              </NativeSelectOption>
                            );
                          })}
                        </NativeSelect>
                        <FieldDescription>
                          {scriptProfile === 'aspnet-core'
                            ? t('gen.dotnet_target_hint_aspnet_core')
                            : t('gen.dotnet_target_hint_iis')}
                        </FieldDescription>
                      </Field>
                    )}
                  </div>
                )}
              </section>
            </ScrollArea>

            <div
              className="flex shrink-0 flex-col gap-2 border-t border-border/60 pt-3 lg:pb-4"
              data-testid="generator-action-footer"
            >
              {isActiveDirty && hasGeneratedActive && (
                <span className="text-2xs text-status-warn" data-testid={dirtyHintTestId}>
                  {t('modal.javagen_dirty_hint')}
                </span>
              )}
              <DisabledTooltipWrapper reason={generateButtonDisabledReason} className="w-full">
                <Button
                  type="button"
                  size="default"
                  variant={isActiveDirty ? 'default' : 'outline'}
                  className="w-full"
                  data-testid={generateButtonTestId}
                  data-dirty={isActiveDirty ? 'true' : 'false'}
                  disabled={generateButtonDisabled}
                  onClick={() => void handleGenerate()}
                >
                  {scriptLoading ? (
                    <Spinner data-icon="inline-start" />
                  ) : !isActiveDirty && hasGeneratedActive ? (
                    <HugeiconsIcon
                      icon={CheckmarkCircle02Icon}
                      strokeWidth={2}
                      data-icon="inline-start"
                      className="text-status-ok"
                    />
                  ) : hasGeneratedActive ? (
                    <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                  ) : (
                    <HugeiconsIcon icon={TestTube01Icon} strokeWidth={2} data-icon="inline-start" />
                  )}
                  {!hasGeneratedActive
                    ? t('modal.javagen_generate')
                    : isActiveDirty
                      ? t('modal.javagen_regenerate')
                      : t('modal.javagen_generated')}
                </Button>
              </DisabledTooltipWrapper>
            </div>
          </div>

          <section
            className="flex min-h-0 min-w-0 flex-col overflow-hidden"
            data-testid="create-site-script-panel"
          >
            <div
              className="flex shrink-0 flex-col gap-1 border-b border-border/60 pb-3"
              data-testid="generator-right-header"
            >
              <div className="flex min-h-7 flex-wrap items-center justify-between gap-2">
                <SegmentedControl
                  size="sm"
                  aria-label={t('gen.output_tab_label')}
                  value={outputTab}
                  onValueChange={(next) => setOutputTab(next === 'history' ? 'history' : 'result')}
                >
                  <SegmentedControlItem value="result" data-testid="generator-output-tab-result">
                    <HugeiconsIcon icon={CodeIcon} strokeWidth={2} className="size-4" />
                    <span>{t('gen.result_tab')}</span>
                    {!awaitingGenerate && script && (
                      <span
                        aria-hidden="true"
                        className={cn(
                          'size-2 rounded-full',
                          isActiveDirty ? 'bg-status-warn' : 'bg-status-ok'
                        )}
                      />
                    )}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="history" data-testid="generator-history-toggle-btn">
                    <HugeiconsIcon icon={Activity01Icon} strokeWidth={2} className="size-4" />
                    <span>{t('gen.history_btn')}</span>
                    <span className="rounded-sm bg-muted px-1 py-0 font-mono text-3xs tabular-nums text-muted-foreground">
                      {history.length}
                    </span>
                  </SegmentedControlItem>
                </SegmentedControl>

                {showPairTargetAction && selectedProfile && onPairSite ? (
                  <div
                    className="flex shrink-0 items-center gap-2"
                    data-testid="generator-pair-site-action"
                  >
                    <DisabledTooltipWrapper
                      reason={scriptError ? t('gen.pair_disabled_error_tip') : undefined}
                    >
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        data-testid="generator-pair-site-btn"
                        disabled={Boolean(scriptError)}
                        className={cn(
                          !awaitingGenerate &&
                            script &&
                            !isActiveDirty &&
                            !scriptError &&
                            'border-primary/40 bg-primary/5 text-primary hover:bg-primary/10 hover:text-primary'
                        )}
                        onClick={() => {
                          stashPendingPairGeneratorPreference({
                            runtime,
                            scriptProfile:
                              !isAdvancedJava && !isAdvancedDotNet ? scriptProfile : undefined,
                            dotnetTargetVersion:
                              runtime === 'dotnet' ? dotnetTargetVersion : undefined,
                            dotnetGenMode: runtime === 'dotnet' ? dotnetGenMode : undefined,
                            dotnetOpts: isAdvancedDotNet ? dotnetOpts : undefined,
                            javaGenMode: runtime === 'java' ? javaGenMode : undefined,
                            javaOpts: isAdvancedJava ? javaOpts : undefined,
                          });
                          onPairSite(
                            runtime,
                            selectedProfile.id,
                            !isActiveDirty ? script?.connection_patch : undefined,
                            selectedProfile,
                            !isActiveDirty ? activeDraftId : undefined
                          );
                        }}
                      >
                        <HugeiconsIcon icon={Link01Icon} strokeWidth={2} data-icon="inline-start" />
                        {t('gen.pair_site_btn')}
                      </Button>
                    </DisabledTooltipWrapper>
                  </div>
                ) : isSuo5Tool ? (
                  <span
                    data-testid="generator-suo5-external-badge"
                    className="inline-flex h-6 shrink-0 items-center rounded-sm bg-muted px-2 font-mono text-3xs font-medium text-muted-foreground"
                  >
                    {t('gen.suo5_external_badge')}
                  </span>
                ) : null}
              </div>
              <p className="truncate text-2xs text-muted-foreground">
                {isSuo5Tool
                  ? t('gen.suo5_pairing_note')
                  : selectedProfile
                    ? !awaitingGenerate && script && !isActiveDirty && script.connection_patch
                      ? t('gen.pair_context_with_gate', { profile: selectedProfile.name })
                      : t('gen.pair_context_profile', { profile: selectedProfile.name })
                    : t('gen.select_profile_hint')}
              </p>
            </div>

            {outputTab === 'history' ? (
              <div className="flex min-h-0 flex-1 flex-col pt-3 pb-4">
                {history.length === 0 ? (
                  <div className="flex min-h-0 flex-1 flex-col items-center justify-center rounded-xl border border-dashed border-border bg-muted/10 p-6">
                    <EmptyState
                      size="card"
                      icon={{ name: 'log', tone: 'neutral' }}
                      data-testid="generator-history-empty"
                      title={t('gen.history_empty_title')}
                      description={t('gen.history_empty_desc')}
                    />
                  </div>
                ) : (
                  renderHistoryPanel()
                )}
              </div>
            ) : (
              <>
                {scriptLoading && (
                  <div className="mt-3 mb-4 flex min-h-0 flex-1 flex-col items-center justify-center gap-2 rounded-4xl border border-border bg-card p-6 text-xs text-muted-foreground">
                    <Spinner />
                    <span>
                      {isAdvancedJava || isAdvancedDotNet
                        ? t('modal.javagen_generating_artifact')
                        : t('modal.generating_script', {
                            filename: script?.filename || runtimeMeta.scriptFilename,
                          })}
                    </span>
                  </div>
                )}

                {!scriptLoading && scriptError && !script && (
                  <div className="mt-3 mb-4 flex min-h-0 flex-1 flex-col items-center justify-center rounded-4xl border border-border bg-card p-6">
                    <FailedState
                      size="card"
                      className="px-0 py-1"
                      error={
                        scriptErrorRaw instanceof Error &&
                        scriptErrorRaw.message &&
                        !scriptError.summary.includes(scriptErrorRaw.message)
                          ? {
                              ...scriptError,
                              summary: `${scriptError.summary} (${scriptErrorRaw.message})`,
                            }
                          : scriptError
                      }
                      title={t('empty.script_failed')}
                      onRetry={() => void handleGenerate()}
                      retrying={scriptLoading}
                    />
                  </div>
                )}

                {!scriptLoading && !scriptError && awaitingGenerate && (
                  <div
                    className="mt-3 mb-4 flex min-h-0 flex-1 flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-border bg-muted/10 p-6 text-center text-xs text-muted-foreground"
                    data-testid={
                      isAdvancedJava
                        ? 'javagen-awaiting-artifact'
                        : isAdvancedDotNet
                          ? 'dotnetgen-awaiting-artifact'
                          : 'builtin-awaiting-artifact'
                    }
                  >
                    <div className="flex size-9 items-center justify-center rounded-lg border border-border/80 bg-card text-muted-foreground">
                      <HugeiconsIcon icon={TestTube01Icon} strokeWidth={2} className="size-4" />
                    </div>
                    <span className="font-medium text-foreground">
                      {t('wizard.builtin_pending_artifact_title')}
                    </span>
                    <span className="font-mono text-2xs text-muted-foreground">
                      {isSuo5Tool
                        ? `${runtimeMeta.label} · Suo5 · ${javaOpts.container}/${javaOpts.component}`
                        : selectedProfile
                          ? `${runtimeMeta.label} · ${selectedProfile.name}`
                          : runtimeMeta.label}
                    </span>
                    {history.length > 0 && (
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        data-testid="generator-awaiting-open-history-btn"
                        onClick={() => setOutputTab('history')}
                      >
                        <HugeiconsIcon
                          icon={Activity01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                        {t('gen.open_history_count', { count: history.length })}
                      </Button>
                    )}
                  </div>
                )}

                {!scriptLoading && !awaitingGenerate && script && (
                  <>
                    <div
                      className="flex shrink-0 flex-col gap-2 border-b border-border/70 py-3"
                      data-testid="generator-artifact-header"
                    >
                      <div className="flex flex-wrap items-start justify-between gap-3">
                        <div className="flex min-w-0 flex-1 flex-col gap-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <HugeiconsIcon
                              icon={CodeIcon}
                              strokeWidth={2}
                              className="size-4 shrink-0 text-primary"
                            />
                            <span className="wrap-anywhere font-mono text-xs font-semibold text-foreground">
                              {activeFilename}
                            </span>
                            {isActiveDirty ? (
                              <span
                                className="inline-flex items-center gap-1 rounded-sm bg-status-warn/15 px-2 py-0 text-3xs font-medium text-status-warn"
                                data-testid="script-artifact-stale-badge"
                              >
                                <HugeiconsIcon
                                  icon={Alert02Icon}
                                  strokeWidth={2}
                                  className="size-3"
                                />
                                {t('wizard.script_artifact_stale')}
                              </span>
                            ) : (
                              <span className="rounded-sm bg-status-ok/15 px-2 py-0 text-3xs font-medium text-status-ok">
                                {t('wizard.script_artifact_ready')}
                              </span>
                            )}
                            {script.target_tier && (
                              <Badge variant="outline" data-testid="script-target-tier-badge">
                                <span className="font-mono">
                                  {t(`gen.tier_badge_${script.target_tier}`)}
                                </span>
                              </Badge>
                            )}
                            {formatCipherSuiteLabel(script.preferred_cipher_suite) && (
                              <Badge variant="outline" data-testid="script-cipher-suite-badge">
                                <span className="font-mono">
                                  {formatCipherSuiteLabel(script.preferred_cipher_suite)}
                                </span>
                              </Badge>
                            )}
                            {scriptIsSuo5 ? (
                              <span
                                data-testid="script-suo5-badge"
                                className="rounded-sm bg-status-info/15 px-2 py-0 font-mono text-3xs font-medium text-status-info"
                              >
                                Suo5
                              </span>
                            ) : (
                              compiledHash && (
                                <TooltipLabel
                                  content={`${t('tp.script_hash_label')}: ${compiledHash} · ${t('common.click_to_copy')}`}
                                  touchBehavior="tap"
                                >
                                  <button
                                    type="button"
                                    data-testid="script-contract-hash"
                                    onClick={() => {
                                      void copyText(compiledHash).then((ok) => {
                                        if (ok) {
                                          pushToast(
                                            t('common.copied_item', {
                                              label: t('tp.script_hash_label'),
                                            }),
                                            'success'
                                          );
                                        }
                                      });
                                    }}
                                    className="cursor-pointer whitespace-nowrap rounded-sm bg-primary/10 px-2 py-0 font-mono text-3xs text-primary outline-none hover:bg-primary/15 focus-visible:ring-1 focus-visible:ring-ring/50"
                                  >
                                    {t('tp.script_hash_label')} {shortContractHash(compiledHash)}
                                  </button>
                                </TooltipLabel>
                              )
                            )}
                          </div>
                          <div className="flex flex-wrap items-center gap-3 font-mono text-2xs text-muted-foreground">
                            <span>{runtimeMeta.label}</span>
                            {artifactByteSize > 0 && (
                              <span data-testid="script-artifact-size">
                                {formatBytes(artifactByteSize)}
                              </span>
                            )}
                            {activeSha256 && (
                              <TooltipLabel
                                content={`SHA-256 ${activeSha256} · ${t('common.click_to_copy')}`}
                                touchBehavior="tap"
                              >
                                <button
                                  type="button"
                                  onClick={() => {
                                    void copyText(activeSha256).then((ok) => {
                                      if (ok) {
                                        pushToast(
                                          t('common.copied_item', { label: 'SHA-256' }),
                                          'success'
                                        );
                                      }
                                    });
                                  }}
                                  className="cursor-pointer rounded-sm text-left outline-none hover:text-foreground focus-visible:ring-1 focus-visible:ring-ring/50"
                                  data-testid="script-artifact-sha256"
                                >
                                  SHA-256 {activeSha256.slice(0, 16)}
                                </button>
                              </TooltipLabel>
                            )}
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-2">
                          <DisabledTooltipWrapper
                            reason={
                              isActiveDirty
                                ? t('gen.dirty_export_tip')
                                : isBinary && binaryViewMode === 'hex'
                                  ? t('gen.copy_hex_disabled_hint')
                                  : undefined
                            }
                          >
                            <Button
                              type="button"
                              size="sm"
                              variant="outline"
                              data-testid="create-site-copy-script"
                              title={
                                isActiveDirty
                                  ? t('gen.dirty_export_tip')
                                  : isBinary && binaryViewMode === 'hex'
                                    ? t('gen.copy_hex_disabled_hint')
                                    : undefined
                              }
                              disabled={
                                isActiveDirty ||
                                scriptLoading ||
                                (isBinary && binaryViewMode === 'hex')
                              }
                              onClick={() =>
                                void (isBinary ? handleCopyBase64() : handleCopyScript())
                              }
                            >
                              <HugeiconsIcon
                                icon={Copy01Icon}
                                strokeWidth={2}
                                data-icon="inline-start"
                              />
                              {t('common.copy')}
                            </Button>
                          </DisabledTooltipWrapper>
                          <DisabledTooltipWrapper
                            reason={isActiveDirty ? t('gen.dirty_export_tip') : undefined}
                          >
                            <Button
                              type="button"
                              size="sm"
                              variant="default"
                              data-testid="create-site-download-script"
                              disabled={isActiveDirty || scriptLoading || downloading}
                              onClick={() => void handleDownloadScript()}
                            >
                              <HugeiconsIcon
                                icon={Download01Icon}
                                strokeWidth={2}
                                data-icon="inline-start"
                              />
                              {t('modal.download')}
                            </Button>
                          </DisabledTooltipWrapper>
                        </div>
                      </div>

                      {scriptError && (
                        <Alert variant="destructive">
                          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                          <AlertDescription>{formatErrorHint(scriptErrorRaw)}</AlertDescription>
                        </Alert>
                      )}

                      {isActiveDirty && (
                        <p className="text-2xs text-status-warn">
                          {t('wizard.script_artifact_stale_desc')}
                        </p>
                      )}
                    </div>

                    <ScrollArea
                      className="min-h-0 flex-1"
                      viewportRef={resultScrollRef}
                      viewportClassName="flex flex-col gap-4 pt-3 pr-4 pb-8"
                      viewportProps={{ 'data-testid': 'generator-result-scroll' }}
                    >
                      <div
                        className={cn(
                          'flex shrink-0 flex-col overflow-hidden rounded-xl border border-border bg-card',
                          isActiveDirty && 'opacity-75'
                        )}
                        data-testid="generator-artifact-preview"
                      >
                        {!isActiveDirty && artifacts && artifacts.length > 1 && (
                          <div
                            className="flex flex-wrap items-center gap-2 border-b border-border/70 bg-muted/35 px-3 py-2"
                            data-testid="generator-multi-artifacts"
                          >
                            {artifacts.map((art, idx) => {
                              const selected = safeArtifactIndex === idx;
                              const byteLen =
                                art.encoding === 'base64'
                                  ? decodedBase64ByteLength(art.content)
                                  : new TextEncoder().encode(art.content).length;
                              return (
                                <div
                                  key={`${art.filename}-${idx}`}
                                  className={cn(
                                    'flex max-w-full items-center gap-2 rounded-md border px-2 py-1 text-xs transition-colors',
                                    selected
                                      ? 'border-primary bg-background text-foreground shadow-xs'
                                      : 'border-border/70 bg-card/60 text-muted-foreground hover:bg-card hover:text-foreground'
                                  )}
                                >
                                  <button
                                    type="button"
                                    aria-current={selected ? 'true' : undefined}
                                    onClick={() => setActiveArtifactIndex(idx)}
                                    className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                                  >
                                    <span className="truncate font-mono font-medium">
                                      {art.filename}
                                    </span>
                                    {byteLen > 0 && (
                                      <span className="shrink-0 font-mono text-3xs text-muted-foreground">
                                        {formatBytes(byteLen)}
                                      </span>
                                    )}
                                  </button>
                                  <TooltipLabel content={t('modal.download')} side="top">
                                    <Button
                                      type="button"
                                      size="icon-xs"
                                      variant="ghost"
                                      aria-label={`${t('modal.download')} ${art.filename}`}
                                      data-testid={`generator-download-artifact-${idx}`}
                                      disabled={scriptLoading || downloading}
                                      onClick={() => {
                                        void handleDownloadArtifact(art);
                                      }}
                                    >
                                      <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
                                    </Button>
                                  </TooltipLabel>
                                </div>
                              );
                            })}
                          </div>
                        )}

                        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-muted/25 px-3 py-2">
                          <div className="flex min-w-0 flex-wrap items-center gap-2">
                            <span className="text-xs font-semibold text-foreground">
                              {t('gen.artifact_title')}
                            </span>
                            <span className="font-mono text-3xs tabular-nums text-muted-foreground">
                              {isBinary
                                ? t('gen.artifact_binary_badge')
                                : textPreviewMeta.linesCount > 1
                                  ? t('gen.artifact_lines', { count: textPreviewMeta.linesCount })
                                  : t('gen.artifact_chars', { count: textPreviewMeta.charsCount })}
                            </span>
                            {isBinary &&
                              binaryViewMode === 'hex' &&
                              binaryPreviewMeta?.truncated && (
                                <span className="text-2xs text-muted-foreground">
                                  ·{' '}
                                  {t('gen.hex_truncated_hint', {
                                    shown: formatBytes(HEX_PREVIEW_MAX_BYTES),
                                    total: formatBytes(binaryPreviewMeta.totalBytes),
                                  })}
                                </span>
                              )}
                            {isBinary &&
                              binaryViewMode === 'base64' &&
                              binaryPreviewMeta?.truncated && (
                                <span
                                  className="text-2xs text-muted-foreground"
                                  data-testid="generator-base64-truncated-hint"
                                >
                                  ·{' '}
                                  {t('gen.base64_truncated_hint', {
                                    shown: formatBytes(HEX_PREVIEW_MAX_BYTES),
                                    total: formatBytes(binaryPreviewMeta.totalBytes),
                                  })}
                                </span>
                              )}
                          </div>

                          <div className="flex shrink-0 items-center gap-2">
                            {isBinary ? (
                              <>
                                <SegmentedControl
                                  size="sm"
                                  aria-label={t('gen.binary_view_mode_label')}
                                  value={binaryViewMode}
                                  onValueChange={(next) =>
                                    setBinaryViewMode(next === 'base64' ? 'base64' : 'hex')
                                  }
                                >
                                  <SegmentedControlItem
                                    value="hex"
                                    data-testid="generator-binary-view-hex"
                                  >
                                    {t('gen.view_hex')}
                                  </SegmentedControlItem>
                                  <SegmentedControlItem
                                    value="base64"
                                    data-testid="generator-binary-view-base64"
                                  >
                                    {t('gen.view_base64')}
                                  </SegmentedControlItem>
                                </SegmentedControl>
                                {binaryViewMode === 'base64' && (
                                  <Button
                                    type="button"
                                    size="xs"
                                    variant="outline"
                                    data-testid="generator-copy-base64-btn"
                                    onClick={() => void handleCopyBase64()}
                                  >
                                    <HugeiconsIcon
                                      icon={Copy01Icon}
                                      strokeWidth={2}
                                      data-icon="inline-start"
                                    />
                                    {t('gen.copy_base64')}
                                  </Button>
                                )}
                              </>
                            ) : (
                              <Button
                                type="button"
                                size="xs"
                                variant={effectiveWrap ? 'secondary' : 'ghost'}
                                aria-pressed={effectiveWrap}
                                data-testid="generator-toggle-wrap-btn"
                                onClick={() =>
                                  setWrapOverrideState((prev) => {
                                    const current =
                                      prev.artifactIndex === safeArtifactIndex ? prev.value : null;
                                    return {
                                      artifactIndex: safeArtifactIndex,
                                      value: !(current ?? textPreviewMeta.autoWrap),
                                    };
                                  })
                                }
                              >
                                {t('gen.wrap_lines')}
                              </Button>
                            )}
                          </div>
                        </div>

                        {isBinary ? (
                          binaryViewMode === 'hex' ? (
                            <ScrollArea
                              as="pre"
                              orientation="both"
                              className={cn(
                                'bg-muted/10',
                                script.deploy_guide || script.rollback_guide
                                  ? 'max-h-[42vh] min-h-40'
                                  : 'max-h-[64vh] min-h-48'
                              )}
                              viewportClassName="p-3 pr-4 pb-4 font-mono text-2xs leading-relaxed whitespace-pre text-foreground select-text"
                              viewportProps={{ 'data-testid': 'generator-artifact-hex' }}
                              padContent={false}
                            >
                              {binaryPreviewMeta?.hexDump || ''}
                            </ScrollArea>
                          ) : (
                            <ScrollArea
                              as="pre"
                              orientation="vertical"
                              className={cn(
                                'bg-muted/10',
                                script.deploy_guide || script.rollback_guide
                                  ? 'max-h-[42vh] min-h-40'
                                  : 'max-h-[64vh] min-h-48'
                              )}
                              viewportClassName="p-3 pr-4 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-foreground select-text"
                              viewportProps={{ 'data-testid': 'generator-artifact-base64' }}
                              padContent={false}
                            >
                              {binaryPreviewMeta?.truncated
                                ? activeRawContent.slice(0, BASE64_PREVIEW_MAX_CHARS)
                                : activeRawContent}
                            </ScrollArea>
                          )
                        ) : effectiveWrap ? (
                          <ScrollArea
                            as="pre"
                            orientation="vertical"
                            className={cn(
                              'bg-muted/10',
                              script.deploy_guide || script.rollback_guide
                                ? 'max-h-[42vh] min-h-40'
                                : 'max-h-[64vh] min-h-48'
                            )}
                            viewportClassName="p-3 pr-4 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-foreground select-text"
                            viewportProps={{ 'data-testid': 'generator-artifact-code' }}
                            padContent={false}
                          >
                            {activeRawContent}
                          </ScrollArea>
                        ) : (
                          <ScrollArea
                            orientation="both"
                            className={cn(
                              'bg-muted/10',
                              script.deploy_guide || script.rollback_guide
                                ? 'max-h-[42vh] min-h-40'
                                : 'max-h-[64vh] min-h-48'
                            )}
                            viewportClassName="flex items-start p-3 pr-4 pb-4 font-mono text-xs leading-relaxed"
                            viewportProps={{ 'data-testid': 'generator-artifact-code' }}
                            padContent={false}
                          >
                            <div
                              aria-hidden="true"
                              className="shrink-0 border-r border-border/50 pr-3 text-right whitespace-pre tabular-nums text-muted-foreground/60 select-none"
                            >
                              {textPreviewMeta.lineNumbersText}
                            </div>
                            <div className="min-w-0 flex-1 pl-3 whitespace-pre text-foreground select-text">
                              {textPreviewMeta.displayCode}
                            </div>
                          </ScrollArea>
                        )}
                      </div>

                      {(script.deploy_guide || script.rollback_guide) && (
                        <Tabs
                          key={script.sha256}
                          defaultValue={script.deploy_guide ? 'deploy' : 'rollback'}
                          className="flex shrink-0 flex-col gap-0 overflow-hidden rounded-xl border border-border bg-card"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-muted/25 px-3 py-2">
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
                          </div>
                          {script.deploy_guide && (
                            <TabsContent value="deploy" className="mt-0">
                              <GuideStepsBox
                                text={script.deploy_guide}
                                testId="wizard-inline-deploy-guide"
                                maxHeightClass="max-h-none"
                                className="rounded-none border-0 bg-transparent"
                              />
                            </TabsContent>
                          )}
                          {script.rollback_guide && (
                            <TabsContent value="rollback" className="mt-0">
                              <GuideStepsBox
                                text={script.rollback_guide}
                                testId="wizard-inline-rollback-guide"
                                maxHeightClass="max-h-none"
                                className="rounded-none border-0 bg-transparent"
                              />
                            </TabsContent>
                          )}
                        </Tabs>
                      )}
                    </ScrollArea>
                  </>
                )}
              </>
            )}
          </section>
        </div>
      )}
      <FileToMemoryDialog
        open={fileToMemoryOpen}
        onOpenChange={setFileToMemoryOpen}
        javaOpts={javaOpts}
        profileId={selectedProfileId || undefined}
        onConverted={(converted, preview) => {
          const nextStateJavaOpts = normalizeJavaOptionsForState({
            ...javaOpts,
            shell_tool: 'noone',
          });
          setScriptErrorRaw(null);
          setJavaGenMode('advanced');
          setJavaOpts(nextStateJavaOpts);
          setScript(converted);
          setGeneratedJavaOptsKey(
            JSON.stringify([
              nextStateJavaOpts,
              selectedProfile?.id || '',
              selectedProfile?.hash || '',
              selectedProfile?.psk_hex || '',
            ])
          );
          setOutputTab('result');
          const primaryArt = converted.artifacts?.[0];
          const primaryIsBin = primaryArt?.encoding === 'base64';
          const primaryRaw = primaryArt ? primaryArt.content : converted.content;
          const primaryBytes = primaryRaw
            ? primaryIsBin
              ? decodedBase64ByteLength(primaryRaw)
              : new TextEncoder().encode(primaryRaw).length
            : 0;
          const contractHash =
            converted.traffic_profile_hash ||
            converted.traffic_profile?.hash ||
            selectedProfile?.hash ||
            '';
          if (
            preview?.matched_traffic_profile_hash &&
            contractHash &&
            preview.matched_traffic_profile_hash !== contractHash
          ) {
            pushToast(
              t('gen.fileless_profile_mismatch_warn', {
                site: preview.matched_site_name || preview.matched_site_id || '',
                expected: shortContractHash(preview.matched_traffic_profile_hash),
                actual: shortContractHash(contractHash),
              }),
              'info',
              7000
            );
          }
          const sanitizedJavaOpts: JavaGenOptions =
            normalizeJavaOptionsForRequest(nextStateJavaOpts);
          void api
            .appendGeneratorHistory({
              runtime: 'java',
              mode: 'javagen',
              profile_id: `${sanitizedJavaOpts.container}/${sanitizedJavaOpts.component}/${sanitizedJavaOpts.packer}`,
              traffic_profile_id: selectedProfile?.id || preview?.matched_traffic_profile_id || '',
              traffic_profile_name: selectedProfile?.name || '',
              traffic_profile_hash: contractHash,
              filename: primaryArt?.filename || converted.filename,
              sha256: primaryArt?.sha256 || converted.sha256,
              byte_size: primaryBytes,
              java_options: sanitizedJavaOpts,
              script: converted,
            })
            .then((saved) => {
              setActiveHistoryId(saved.entry.id);
              setHistory((prev) => [
                saved.entry,
                ...prev.filter((item) => item.id !== saved.entry.id).slice(0, 49),
              ]);
            })
            .catch(() => {});
        }}
      />
    </div>
  );
};
