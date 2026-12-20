import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Activity01Icon,
  Alert02Icon,
  AlertCircleIcon,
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

import { api, classifyError, formatErrorHint } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { FailedState } from '@/components/empty/FailedState';
import { formatHexAsciiDump } from '@/components/file-manager/viewerUtils';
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
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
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
import { FileToMemoryDialog } from '@/components/FileToMemoryDialog';
import { formatLocalDateTime, formatRelativeTime } from '@/lib/time';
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
  profileJumpNonce?: number;
  sessionSnapshot?: GeneratorSessionSnapshot | null;
  onSessionSnapshotChange?: (snapshot: GeneratorSessionSnapshot) => void;
  pairModalOpen?: boolean;
  onOpenTrafficProfilesLibrary?: () => void;
  onPairSite?: (
    runtime: RuntimeType,
    profileId: string,
    connectionPatch?: ConnectionPatch,
    trafficProfile?: TrafficProfile
  ) => void;
}

function splitProfileLabel(raw: string): { title: string; file?: string } {
  const match = raw.match(/^(.*?)\s*\(([^()]+)\)\s*$/);
  if (!match) return { title: raw };
  return { title: match[1].trim(), file: match[2].trim() };
}

const HEX_PREVIEW_MAX_BYTES = 16384;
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
  profileJumpNonce = 0,
  sessionSnapshot,
  onSessionSnapshotChange,
  pairModalOpen = false,
  onOpenTrafficProfilesLibrary,
  onPairSite,
}) => {
  const { t, locale } = useI18n();

  const [profiles, setProfiles] = useState<TrafficProfile[]>([]);
  const [profilesLoading, setProfilesLoading] = useState(true);
  const [profilesErrorRaw, setProfilesErrorRaw] = useState<unknown>(null);
  const [selectedProfileId, setSelectedProfileId] = useState(
    () => sessionSnapshot?.selectedProfileId ?? ''
  );

  const [runtime, setRuntime] = useState<RuntimeType>(
    () => sessionSnapshot?.runtime ?? DEFAULT_RUNTIME
  );
  const [scriptProfile, setScriptProfile] = useState<string>(
    () => sessionSnapshot?.scriptProfile ?? getDefaultBuiltinProfileId(DEFAULT_RUNTIME)
  );
  const [javaGenStatus, setJavaGenStatus] = useState<'loading' | 'available' | 'unavailable'>(
    'loading'
  );
  const [javaGenPackers, setJavaGenPackers] = useState<JavaPackerCategory[]>([]);
  const [javaGenServers, setJavaGenServers] = useState<JavaGenServer[]>([]);
  const [javaGenMode, setJavaGenMode] = useState<'builtin' | 'advanced'>(
    () => sessionSnapshot?.javaGenMode ?? 'builtin'
  );
  const [javaOpts, setJavaOpts] = useState<JavaGenOptions>(
    () => sessionSnapshot?.javaOpts ?? defaultJavaOptions()
  );

  const [script, setScript] = useState<GeneratedScript | null>(
    () => sessionSnapshot?.script ?? null
  );
  const [fileToMemoryOpen, setFileToMemoryOpen] = useState(false);
  const [scriptLoading, setScriptLoading] = useState(false);
  const [scriptErrorRaw, setScriptErrorRaw] = useState<unknown>(null);
  const [generatedBuiltinKey, setGeneratedBuiltinKey] = useState<string | null>(
    () => sessionSnapshot?.generatedBuiltinKey ?? null
  );
  const [generatedJavaOptsKey, setGeneratedJavaOptsKey] = useState<string | null>(
    () => sessionSnapshot?.generatedJavaOptsKey ?? null
  );
  const [draftState, setDraftState] = useState<{ id: string; profileKey: string } | null>(
    () => sessionSnapshot?.draftState ?? null
  );
  const [history, setHistory] = useState<GeneratorHistoryEntry[]>([]);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [activeHistoryId, setActiveHistoryId] = useState<string | null>(
    () => sessionSnapshot?.activeHistoryId ?? null
  );
  const [downloading, setDownloading] = useState(false);
  const [activeArtifactIndex, setActiveArtifactIndex] = useState(0);
  const [wrapOverride, setWrapOverride] = useState<boolean | null>(null);
  const [binaryViewMode, setBinaryViewMode] = useState<'hex' | 'base64'>('hex');

  const configScrollRef = useRef<HTMLDivElement | null>(null);
  const resultScrollRef = useRef<HTMLDivElement | null>(null);
  const seqRef = useRef(0);
  const abortRef = useRef<AbortController | null>(null);
  const appliedJumpNonceRef = useRef(sessionSnapshot?.appliedProfileJumpNonce ?? 0);

  const loadProfiles = useCallback(async () => {
    setProfilesLoading(true);
    setProfilesErrorRaw(null);
    try {
      const res = await api.listTrafficProfiles();
      const list = res.traffic_profiles || [];
      setProfiles(list);
      setSelectedProfileId((prev) => {
        if (
          profileJumpNonce > appliedJumpNonceRef.current &&
          initialProfileId &&
          list.some((p) => p.id === initialProfileId)
        ) {
          appliedJumpNonceRef.current = profileJumpNonce;
          return initialProfileId;
        }
        if (prev && list.some((p) => p.id === prev)) {
          return prev;
        }
        if (initialProfileId && list.some((p) => p.id === initialProfileId)) {
          return initialProfileId;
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
  }, [initialProfileId, profileJumpNonce]);

  useEffect(() => {
    void loadProfiles();
  }, [loadProfiles]);

  useEffect(() => {
    if (profileJumpNonce <= appliedJumpNonceRef.current || profiles.length === 0) return;
    appliedJumpNonceRef.current = profileJumpNonce;
    if (initialProfileId && profiles.some((p) => p.id === initialProfileId)) {
      setSelectedProfileId(initialProfileId);
    }
  }, [initialProfileId, profileJumpNonce, profiles]);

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
      javaGenMode,
      javaOpts,
      script,
      generatedBuiltinKey,
      generatedJavaOptsKey,
      draftState,
      activeHistoryId,
      appliedProfileJumpNonce: appliedJumpNonceRef.current,
    });
  }, [
    onSessionSnapshotChange,
    selectedProfileId,
    runtime,
    scriptProfile,
    javaGenMode,
    javaOpts,
    script,
    generatedBuiltinKey,
    generatedJavaOptsKey,
    draftState,
    activeHistoryId,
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
  const asmxHandledRef = useRef(
    Boolean(
      sessionSnapshot &&
      sessionSnapshot.runtime === 'dotnet' &&
      sessionSnapshot.scriptProfile === 'iis-asmx'
    )
  );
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

  const effectiveWrap = wrapOverride ?? textPreviewMeta.autoWrap;

  const binaryPreviewMeta = useMemo(() => {
    if (!script || !isBinary) return null;
    const decoded = decodeBase64ToHex(activeRawContent, HEX_PREVIEW_MAX_BYTES);
    const hexDump = formatHexAsciiDump(decoded.hex, 0, 16, HEX_PREVIEW_MAX_BYTES);
    return { ...decoded, hexDump };
  }, [script, isBinary, activeRawContent]);

  useEffect(() => {
    setActiveArtifactIndex(0);
    setWrapOverride(null);
    setBinaryViewMode('hex');
    if (resultScrollRef.current) {
      resultScrollRef.current.scrollTop = 0;
    }
  }, [script?.sha256]);

  useEffect(() => {
    setWrapOverride(null);
  }, [safeArtifactIndex]);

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
      setActiveHistoryId(null);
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
      setHistoryOpen(false);
      try {
        const primaryArt = res.script.artifacts?.[0];
        const primaryIsBin = primaryArt?.encoding === 'base64';
        const primaryRaw = primaryArt ? primaryArt.content : res.script.content;
        const primaryBytes = primaryRaw
          ? primaryIsBin
            ? decodedBase64ByteLength(primaryRaw)
            : new TextEncoder().encode(primaryRaw).length
          : 0;
        const mode = isAdvancedJava ? 'javagen' : 'builtin';
        const profileSummary = isAdvancedJava
          ? `${javaOpts.container}/${javaOpts.component}/${javaOpts.packer}`
          : activeBuiltin;
        const contractHash =
          res.script.traffic_profile_hash ||
          res.script.traffic_profile?.hash ||
          selectedProfile.hash ||
          '';
        const saved = await api.appendGeneratorHistory({
          runtime,
          mode,
          profile_id: profileSummary,
          traffic_profile_id: selectedProfile.id,
          traffic_profile_name: selectedProfile.name,
          traffic_profile_hash: contractHash,
          filename: primaryArt?.filename || res.script.filename,
          sha256: primaryArt?.sha256 || res.script.sha256,
          byte_size: primaryBytes,
          java_options: isAdvancedJava ? javaOpts : undefined,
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

      const matchedProfile = entry.traffic_profile_id
        ? profiles.find((p) => p.id === entry.traffic_profile_id) || null
        : null;
      if (entry.traffic_profile_id && !matchedProfile && profiles.length > 0) {
        pushToast(
          t('gen.history_profile_missing', {
            name: entry.traffic_profile_name || entry.traffic_profile_id,
          }),
          'info'
        );
      }
      const effectiveProfile = matchedProfile ?? selectedProfile;
      const nextIsAdvanced = entry.runtime === 'java' && entry.mode === 'javagen';
      const nextJavaOpts = entry.java_options ?? javaOpts;

      prevDesiredProtocolRef.current =
        nextIsAdvanced && isRawWebSocketComponent(nextJavaOpts.component) ? 'ws' : 'http';
      asmxHandledRef.current = entry.runtime === 'dotnet' && entry.profile_id === 'iis-asmx';
      asmxRestoreRef.current = null;

      if (matchedProfile) {
        setSelectedProfileId(matchedProfile.id);
      }
      setRuntime(entry.runtime);

      if (nextIsAdvanced) {
        setJavaGenMode('advanced');
        if (entry.java_options) {
          setJavaOpts(entry.java_options);
        }
        setGeneratedJavaOptsKey(
          JSON.stringify([
            nextJavaOpts,
            effectiveProfile?.id || '',
            effectiveProfile?.hash || '',
            effectiveProfile?.psk_hex || '',
          ])
        );
        setGeneratedBuiltinKey(null);
      } else {
        setJavaGenMode('builtin');
        const nextBuiltin = entry.profile_id || getDefaultBuiltinProfileId(entry.runtime);
        setScriptProfile(nextBuiltin);
        setGeneratedBuiltinKey(
          JSON.stringify([
            entry.runtime,
            nextBuiltin,
            effectiveProfile?.id || '',
            effectiveProfile?.hash || '',
            effectiveProfile?.psk_hex || '',
          ])
        );
        setGeneratedJavaOptsKey(null);
      }

      setScript(entry.script);
      setActiveHistoryId(entry.id);
      setHistoryOpen(false);
    },
    [profiles, selectedProfile, javaOpts, t]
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
      onPairSite(entry.runtime, profileId, entry.script.connection_patch, effectiveTrafficProfile);
    },
    [handleRestoreHistoryEntry, onPairSite, profiles, selectedProfile]
  );

  const handleDeleteHistoryEntry = useCallback(
    async (entryId: string) => {
      try {
        await api.deleteGeneratorHistory(entryId);
        setHistory((prev) => prev.filter((item) => item.id !== entryId));
        setActiveHistoryId((prev) => (prev === entryId ? null : prev));
        pushToast(t('gen.history_deleted'), 'info', 2500);
      } catch (err) {
        pushToast(formatErrorHint(err), 'error');
      }
    },
    [t]
  );

  const renderHistoryPanel = (collapsible: boolean) => (
    <div
      className="flex shrink-0 flex-col overflow-hidden rounded-xl border border-border bg-card"
      data-testid="generator-history-panel"
    >
      <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-muted/25 px-3 py-2">
        <div className="flex min-w-0 items-center gap-2">
          <HugeiconsIcon
            icon={Activity01Icon}
            strokeWidth={2}
            className="size-3.5 shrink-0 text-primary"
          />
          <span className="text-xs font-semibold text-foreground">{t('gen.history_title')}</span>
          <span className="rounded-sm bg-muted px-1 py-0 font-mono text-[10px] tabular-nums text-muted-foreground">
            {history.length}
          </span>
        </div>
        {collapsible && (
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="generator-history-close-btn"
            onClick={() => setHistoryOpen(false)}
          >
            {t('gen.history_close')}
          </Button>
        )}
      </div>
      <p className="border-b border-border/50 px-3 py-1 text-[11px] text-muted-foreground">
        {t('gen.history_desc')}
      </p>
      <div className="flex max-h-64 flex-col divide-y divide-border/60 overflow-y-auto">
        {history.map((entry) => {
          const isCurrent =
            activeHistoryId === entry.id && !awaitingGenerate && !isActiveDirty && Boolean(script);
          const entryRuntimeLabel = getRuntimeMeta(entry.runtime, t).label;
          const profileTitle = entry.traffic_profile_name || entry.traffic_profile_id || '';
          return (
            <div
              key={entry.id}
              role="button"
              tabIndex={0}
              aria-current={isCurrent ? 'true' : undefined}
              data-testid={`generator-history-item-${entry.id}`}
              onClick={() => handleRestoreHistoryEntry(entry)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                  e.preventDefault();
                  handleRestoreHistoryEntry(entry);
                }
              }}
              className={cn(
                'flex cursor-pointer flex-wrap items-center justify-between gap-2 px-3 py-2 text-left transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
                isCurrent ? 'bg-primary/5' : 'hover:bg-muted/30'
              )}
            >
              <div className="flex min-w-0 flex-1 flex-col gap-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="truncate font-mono text-xs font-semibold text-foreground">
                    {entry.filename}
                  </span>
                  <span className="rounded-sm bg-muted px-2 py-0 font-mono text-[10px] text-muted-foreground">
                    {entryRuntimeLabel}
                    {entry.profile_id ? ` · ${entry.profile_id}` : ''}
                  </span>
                  {isCurrent && (
                    <span className="rounded-sm bg-status-ok/15 px-2 py-0 text-[10px] font-medium text-status-ok">
                      {t('gen.history_active')}
                    </span>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-2 font-mono text-[11px] text-muted-foreground">
                  {profileTitle && <span className="truncate">{profileTitle}</span>}
                  {entry.traffic_profile_hash && (
                    <span>#{shortContractHash(entry.traffic_profile_hash)}</span>
                  )}
                  {entry.byte_size > 0 && <span>{formatBytes(entry.byte_size)}</span>}
                  <TooltipLabel content={formatLocalDateTime(entry.created_at)} touchBehavior="tap">
                    <span>{formatRelativeTime(entry.created_at, locale)}</span>
                  </TooltipLabel>
                </div>
              </div>

              <div className="flex shrink-0 items-center gap-1">
                {onPairSite && (
                  <Button
                    type="button"
                    size="xs"
                    variant="outline"
                    data-testid={`generator-history-pair-${entry.id}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      handlePairHistoryEntry(entry);
                    }}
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
                    onClick={(e) => {
                      e.stopPropagation();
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
      </div>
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
          <div className="flex flex-col gap-4 lg:border-r lg:border-border/70 lg:pr-4">
            <Skeleton className="h-12 w-full rounded-md" />
            <Skeleton className="h-24 w-full rounded-xl" />
            <Skeleton className="h-28 w-full rounded-xl" />
            <Skeleton className="h-48 w-full rounded-xl" />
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
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h2 className="flex items-center gap-2 font-heading text-xs font-semibold text-foreground">
                  <HugeiconsIcon
                    icon={TestTube01Icon}
                    strokeWidth={2}
                    className="size-4 shrink-0 text-muted-foreground"
                  />
                  <ZhHeadingText>{t('nav.generator')}</ZhHeadingText>
                </h2>
                <div className="flex shrink-0 flex-wrap items-center gap-2">
                  {runtime === 'java' && (
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="generator-file-to-memory-btn"
                      disabled={!selectedProfile}
                      onClick={() => setFileToMemoryOpen(true)}
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                      {t('gen.fileless_open')}
                    </Button>
                  )}
                  {onOpenTrafficProfilesLibrary && (
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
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
                  {onPairSite && selectedProfile && (
                    <Button
                      type="button"
                      size="xs"
                      data-testid="generator-pair-site-btn"
                      onClick={() =>
                        onPairSite(
                          runtime,
                          selectedProfile.id,
                          !isActiveDirty ? script?.connection_patch : undefined,
                          selectedProfile
                        )
                      }
                    >
                      <HugeiconsIcon icon={Link01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('gen.pair_site_btn')}
                    </Button>
                  )}
                </div>
              </div>
              <p className="text-[11px] text-muted-foreground">{t('gen.subtitle')}</p>
            </div>

            <ScrollArea
              className="min-h-0 flex-1"
              viewportRef={configScrollRef}
              viewportClassName="flex flex-col gap-3 pt-3 pr-3 pb-4"
              viewportProps={{ 'data-testid': 'generator-config-scroll' }}
            >
              <section className="flex flex-col gap-2 rounded-xl border border-border bg-card p-3">
                <Field>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <FieldLabel
                      htmlFor="generator-profile-select"
                      className="font-semibold text-foreground"
                    >
                      {t('gen.profile_label')}
                    </FieldLabel>
                    {selectedProfile && (
                      <div className="flex flex-wrap items-center gap-1 font-mono text-[10px] text-muted-foreground">
                        <span className="rounded-sm bg-primary/10 px-1 py-0 font-medium text-primary">
                          {effectiveTrafficProtocol(selectedProfile).toUpperCase()}
                        </span>
                        <span>
                          {selectedProfile.request.method} · {selectedProfile.request.carrier.type}{' '}
                          · {selectedProfile.request.encoding}
                        </span>
                        {selectedProfile.hash && (
                          <span>#{shortContractHash(selectedProfile.hash)}</span>
                        )}
                      </div>
                    )}
                  </div>
                  <NativeSelect
                    id="generator-profile-select"
                    size="sm"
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

                {selectedProfile?.password && (
                  <div className="flex min-h-7 items-center justify-between gap-2 rounded-md bg-muted/40 px-3 py-1 text-[11px]">
                    <div className="flex min-w-0 items-center gap-2">
                      <HugeiconsIcon
                        icon={Key01Icon}
                        strokeWidth={2}
                        className="size-3.5 shrink-0 text-primary"
                      />
                      <span className="shrink-0 text-muted-foreground">{t('gen.pw_badge')}:</span>
                      <code
                        data-testid="generator-profile-password"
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
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3.5" />
                    </Button>
                  </div>
                )}
              </section>

              <section className="flex flex-col gap-1">
                <h3 className="text-xs font-semibold text-foreground">{t('gen.runtime_label')}</h3>
                <RadioGroup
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
                className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
                data-testid="wizard-script-options-content"
              >
                {runtime === 'java' ? (
                  <JavaGenAdvancedForm
                    allowSuo5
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
                      setActiveHistoryId(null);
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
                          <HugeiconsIcon
                            icon={script ? RefreshIcon : TestTube01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                        )}
                        {t('modal.javagen_generate')}
                      </Button>
                    </div>
                  </div>
                )}
              </section>
            </ScrollArea>
          </div>

          <section
            className="flex min-h-0 min-w-0 flex-col overflow-hidden"
            data-testid="create-site-script-panel"
          >
            {scriptLoading && (
              <div className="flex h-full min-h-0 flex-1 flex-col items-center justify-center gap-2 rounded-xl border border-border bg-card p-6 text-xs text-muted-foreground">
                <Spinner />
                <span>
                  {isAdvancedJava
                    ? t('modal.javagen_generating_artifact')
                    : t('modal.generating_script', {
                        filename: script?.filename || runtimeMeta.scriptFilename,
                      })}
                </span>
              </div>
            )}

            {!scriptLoading && scriptError && !script && (
              <div className="flex h-full min-h-0 flex-1 flex-col items-center justify-center rounded-xl border border-border bg-card p-6">
                <FailedState
                  size="card"
                  className="px-0 py-1"
                  error={scriptError}
                  title={t('empty.script_failed')}
                  onRetry={() => void handleGenerate()}
                  retrying={scriptLoading}
                />
              </div>
            )}

            {!scriptLoading &&
              !scriptError &&
              awaitingGenerate &&
              (history.length === 0 ? (
                <div
                  className="flex h-full min-h-0 flex-1 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/10 p-6 text-center text-xs text-muted-foreground"
                  data-testid={
                    isAdvancedJava ? 'javagen-awaiting-artifact' : 'builtin-awaiting-artifact'
                  }
                >
                  <div className="flex size-9 items-center justify-center rounded-lg border border-border/80 bg-card text-muted-foreground">
                    <HugeiconsIcon icon={TestTube01Icon} strokeWidth={2} className="size-4" />
                  </div>
                  <span className="font-medium text-foreground">
                    {t('wizard.builtin_pending_artifact_title')}
                  </span>
                  {selectedProfile && (
                    <span className="font-mono text-[11px] text-muted-foreground">
                      {runtimeMeta.label} · {selectedProfile.name}
                    </span>
                  )}
                </div>
              ) : (
                <ScrollArea
                  className="min-h-0 flex-1"
                  viewportClassName="flex flex-col gap-3 pr-3 pb-6"
                  viewportProps={{ 'data-testid': 'generator-result-scroll' }}
                >
                  <div
                    className="flex shrink-0 flex-col items-center justify-center gap-2 rounded-xl border border-dashed border-border bg-muted/10 p-6 text-center text-xs text-muted-foreground"
                    data-testid={
                      isAdvancedJava ? 'javagen-awaiting-artifact' : 'builtin-awaiting-artifact'
                    }
                  >
                    <div className="flex size-9 items-center justify-center rounded-lg border border-border/80 bg-card text-muted-foreground">
                      <HugeiconsIcon icon={TestTube01Icon} strokeWidth={2} className="size-4" />
                    </div>
                    <span className="font-medium text-foreground">
                      {t('wizard.builtin_pending_artifact_title')}
                    </span>
                    {selectedProfile && (
                      <span className="font-mono text-[11px] text-muted-foreground">
                        {runtimeMeta.label} · {selectedProfile.name}
                      </span>
                    )}
                  </div>
                  {renderHistoryPanel(false)}
                </ScrollArea>
              ))}

            {!scriptLoading && !awaitingGenerate && script && (
              <>
                <div
                  className="flex shrink-0 flex-col gap-2 border-b border-border/70 pb-3"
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
                            className="inline-flex items-center gap-1 rounded-sm bg-status-warn/15 px-2 py-0 text-[10px] font-medium text-status-warn"
                            data-testid="script-artifact-stale-badge"
                          >
                            <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                            {t('wizard.script_artifact_stale')}
                          </span>
                        ) : (
                          <span className="rounded-sm bg-status-ok/15 px-2 py-0 text-[10px] font-medium text-status-ok">
                            {t('wizard.script_artifact_ready')}
                          </span>
                        )}
                        {compiledHash && (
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
                                      t('common.copied_item', { label: t('tp.script_hash_label') }),
                                      'success'
                                    );
                                  }
                                });
                              }}
                              className="cursor-pointer whitespace-nowrap rounded-sm bg-primary/10 px-2 py-0 font-mono text-[10px] text-primary outline-none hover:bg-primary/15 focus-visible:ring-1 focus-visible:ring-ring/50"
                            >
                              {t('tp.script_hash_label')} {shortContractHash(compiledHash)}
                            </button>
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
                        {activeSha256 && (
                          <TooltipLabel content={`SHA-256 ${activeSha256}`} touchBehavior="tap">
                            <span
                              tabIndex={0}
                              className="outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                              data-testid="script-artifact-sha256"
                            >
                              SHA-256 {activeSha256.slice(0, 16)}
                            </span>
                          </TooltipLabel>
                        )}
                      </div>
                    </div>

                    {(history.length > 0 || !isActiveDirty) && (
                      <div className="flex shrink-0 items-center gap-2">
                        {history.length > 0 && (
                          <Button
                            type="button"
                            size="xs"
                            variant={historyOpen ? 'secondary' : 'outline'}
                            aria-pressed={historyOpen}
                            data-testid="generator-history-toggle-btn"
                            onClick={() => setHistoryOpen((v) => !v)}
                          >
                            <HugeiconsIcon
                              icon={Activity01Icon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('gen.history_btn')}
                            <span className="rounded-sm bg-muted px-1 py-0 font-mono text-[10px] tabular-nums text-muted-foreground">
                              {history.length}
                            </span>
                          </Button>
                        )}
                        {!isActiveDirty && (
                          <>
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
                          </>
                        )}
                      </div>
                    )}
                  </div>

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
                </div>

                <ScrollArea
                  className="min-h-0 flex-1"
                  viewportRef={resultScrollRef}
                  viewportClassName="flex flex-col gap-4 pt-3 pr-3 pb-8"
                  viewportProps={{ 'data-testid': 'generator-result-scroll' }}
                >
                  {historyOpen && history.length > 0 && renderHistoryPanel(true)}

                  {!isActiveDirty && artifacts && artifacts.length > 1 && (
                    <div
                      className="flex shrink-0 flex-col gap-2"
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
                            role="button"
                            tabIndex={0}
                            aria-current={selected ? 'true' : undefined}
                            onClick={() => setActiveArtifactIndex(idx)}
                            onKeyDown={(e) => {
                              if (e.key === 'Enter' || e.key === ' ') {
                                e.preventDefault();
                                setActiveArtifactIndex(idx);
                              }
                            }}
                            className={cn(
                              'flex cursor-pointer flex-wrap items-center justify-between gap-2 rounded-lg border px-3 py-2 text-xs transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
                              selected
                                ? 'border-primary bg-primary/5'
                                : 'border-border/70 bg-card hover:bg-muted/30'
                            )}
                          >
                            <div className="flex min-w-0 items-center gap-2 font-mono">
                              <span className="truncate font-medium text-foreground">
                                {art.filename}
                              </span>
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
                              onClick={(e) => {
                                e.stopPropagation();
                                void handleDownloadArtifact(art);
                              }}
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

                  <div
                    className={cn(
                      'flex shrink-0 flex-col overflow-hidden rounded-xl border border-border bg-card',
                      isActiveDirty && 'opacity-75'
                    )}
                    data-testid="generator-artifact-preview"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border/70 bg-muted/25 px-3 py-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <span className="text-xs font-semibold text-foreground">
                          {t('gen.artifact_title')}
                        </span>
                        <span className="font-mono text-[10px] tabular-nums text-muted-foreground">
                          {isBinary
                            ? t('gen.artifact_binary_badge')
                            : textPreviewMeta.linesCount > 1
                              ? t('gen.artifact_lines', { count: textPreviewMeta.linesCount })
                              : t('gen.artifact_chars', { count: textPreviewMeta.charsCount })}
                        </span>
                        {isBinary && binaryViewMode === 'hex' && binaryPreviewMeta?.truncated && (
                          <span className="text-[11px] text-muted-foreground">
                            ·{' '}
                            {t('gen.hex_truncated_hint', {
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
                              size="xs"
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
                              setWrapOverride((prev) => !(prev ?? textPreviewMeta.autoWrap))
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
                          className="max-h-[44vh] min-h-44 bg-muted/10"
                          viewportClassName="p-3 font-mono text-[11px] leading-relaxed whitespace-pre text-foreground select-text"
                          viewportProps={{ 'data-testid': 'generator-artifact-hex' }}
                          padContent={false}
                        >
                          {binaryPreviewMeta?.hexDump || ''}
                        </ScrollArea>
                      ) : (
                        <ScrollArea
                          as="pre"
                          orientation="vertical"
                          className="max-h-[44vh] min-h-44 bg-muted/10"
                          viewportClassName="p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-foreground select-text"
                          viewportProps={{ 'data-testid': 'generator-artifact-base64' }}
                          padContent={false}
                        >
                          {activeRawContent}
                        </ScrollArea>
                      )
                    ) : effectiveWrap ? (
                      <ScrollArea
                        as="pre"
                        orientation="vertical"
                        className="max-h-[48vh] min-h-44 bg-muted/10"
                        viewportClassName="p-3 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap text-foreground select-text"
                        viewportProps={{ 'data-testid': 'generator-artifact-code' }}
                        padContent={false}
                      >
                        {activeRawContent}
                      </ScrollArea>
                    ) : (
                      <ScrollArea
                        orientation="both"
                        className="max-h-[48vh] min-h-48 bg-muted/10"
                        viewportClassName="flex items-start p-3 font-mono text-xs leading-relaxed"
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
                      className="flex shrink-0 flex-col gap-2"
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
                            maxHeightClass="max-h-80"
                          />
                        </TabsContent>
                      )}
                      {script.rollback_guide && (
                        <TabsContent value="rollback" className="mt-0">
                          <GuideStepsBox
                            text={script.rollback_guide}
                            testId="wizard-inline-rollback-guide"
                            maxHeightClass="max-h-80"
                          />
                        </TabsContent>
                      )}
                    </Tabs>
                  )}
                </ScrollArea>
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
          setScriptErrorRaw(null);
          setJavaGenMode('advanced');
          setScript(converted);
          setGeneratedJavaOptsKey(javaOptsKey);
          setHistoryOpen(false);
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
          const sanitizedJavaOpts: JavaGenOptions = { ...javaOpts, shell_tool: 'noone' };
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
