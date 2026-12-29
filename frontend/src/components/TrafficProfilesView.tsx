import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  Cancel01Icon,
  CodeIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  Key01Icon,
  PlusSignIcon,
  RefreshIcon,
  Search01Icon,
  TestTube01Icon,
  VenetianMaskIcon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { ImportTrafficProfileModal } from '@/components/site-config/ImportTrafficProfileModal';
import { copyText } from '@/lib/clipboard';
import {
  copyTrafficProfileJSON,
  showTrafficProfileImportToast,
  type ImportTrafficProfileResultSummary,
} from '@/lib/traffic/trafficProfileClipboard';
import { TrafficProfileEditorFields } from '@/components/site-config/TrafficProfileEditorFields';
import { Alert, AlertAction, AlertDescription } from '@/components/ui/alert';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import { ScrollArea, scrollElementIntoViewport } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import {
  DisabledTooltipWrapper,
  TooltipGroup,
  TooltipLabel,
  TruncatedTooltip,
} from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { pushToast } from '@/components/ui/toast';
import { useDelayedAction, useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n, type I18nKey } from '@/lib/i18n';
import { validateJA3Input } from '@/lib/tlsFingerprint';
import {
  BUILTIN_TRAFFIC_PROFILE_DESC_KEYS,
  cloneTrafficProfile,
  createBlankTrafficProfile,
  effectiveTrafficProtocol,
  estimateMaxEncodedBytes,
  formatTrafficByteLimit,
  isJsonProfile,
  isNonBodyCarrier,
  parseTrafficProfileJSON,
  serializeTrafficProfile,
  shortContractHash,
  suggestCloneName,
} from '@/lib/traffic/trafficProfile';
import type { Site, TrafficProfile, TrafficProfilePreview, TrafficProfileProtocol } from '@/types';

type TrafficTaskCategory =
  | 'json-api'
  | 'form-submit'
  | 'file-upload'
  | 'light-probe'
  | 'raw-message'
  | 'dubbo-channel'
  | 'ws-channel';

const TRAFFIC_TASK_CATEGORIES: TrafficTaskCategory[] = [
  'json-api',
  'form-submit',
  'file-upload',
  'light-probe',
  'raw-message',
  'dubbo-channel',
  'ws-channel',
];

function getTrafficTaskCategory(profile: TrafficProfile): TrafficTaskCategory {
  if (effectiveTrafficProtocol(profile) === 'dubbo') return 'dubbo-channel';
  if (effectiveTrafficProtocol(profile) === 'ws') return 'ws-channel';
  const requestCarrier = profile.request.carrier.type;
  if (requestCarrier === 'multipart_field') return 'file-upload';
  if (requestCarrier === 'form_field') return 'form-submit';
  if (profile.request.method === 'GET' || isNonBodyCarrier(requestCarrier)) return 'light-probe';
  if (profile.id.includes('json') || isJsonProfile(profile)) return 'json-api';
  return 'raw-message';
}

const CATEGORY_LABEL_KEYS: Record<TrafficTaskCategory, I18nKey> = {
  'json-api': 'tp.task_json_api',
  'form-submit': 'tp.task_form_submit',
  'file-upload': 'tp.task_file_upload',
  'light-probe': 'tp.task_light_probe',
  'raw-message': 'tp.task_raw_message',
  'dubbo-channel': 'tp.task_dubbo_channel',
  'ws-channel': 'tp.task_ws_channel',
};

const CATEGORY_DESC_KEYS: Record<TrafficTaskCategory, I18nKey> = {
  'json-api': 'tp.task_json_api_desc',
  'form-submit': 'tp.task_form_submit_desc',
  'file-upload': 'tp.task_file_upload_desc',
  'light-probe': 'tp.task_light_probe_desc',
  'raw-message': 'tp.task_raw_message_desc',
  'dubbo-channel': 'tp.task_dubbo_channel_desc',
  'ws-channel': 'tp.task_ws_channel_desc',
};

function categoryLabelKey(category: TrafficTaskCategory): I18nKey {
  return CATEGORY_LABEL_KEYS[category];
}

function categoryDescriptionKey(category: TrafficTaskCategory): I18nKey {
  return CATEGORY_DESC_KEYS[category];
}

function getSiteCompatibility(site: Site, profile: TrafficProfile): 'bound' | 'drift' | 'unbound' {
  const siteProfileID = site.traffic_profile_id || site.traffic_profile?.id;
  const activeHash = site.traffic_profile_hash || site.traffic_profile?.hash;
  const sameProfile =
    (Boolean(siteProfileID) && siteProfileID === profile.id) ||
    (Boolean(activeHash) && Boolean(profile.hash) && activeHash === profile.hash);
  if (!sameProfile) return 'unbound';
  if (
    (activeHash && profile.hash && activeHash !== profile.hash) ||
    (site.deployed_traffic_hash && profile.hash && site.deployed_traffic_hash !== profile.hash)
  ) {
    return 'drift';
  }
  return 'bound';
}

interface Props {
  sites: Site[];
  onRefreshSites?: () => Promise<void>;
  onOpenGenerator?: (profileId: string) => void;
}

export const TrafficProfilesView: React.FC<Props> = ({
  sites,
  onRefreshSites,
  onOpenGenerator,
}) => {
  const { t, locale } = useI18n();

  const [profiles, setProfiles] = useState<TrafficProfile[]>([]);
  const [loading, setLoading] = useState(true);
  const [selectedId, setSelectedId] = useState('');
  const [categoryFilter, setCategoryFilter] = useState<'all' | TrafficTaskCategory>('all');
  const [searchQuery, setSearchQuery] = useState('');
  const [error, setError] = useState('');
  const [errorRaw, setErrorRaw] = useState<unknown>(null);

  const listScrollRef = useRef<HTMLDivElement | null>(null);
  const detailScrollRef = useRef<HTMLDivElement | null>(null);
  const pendingScrollCardIdRef = useRef<string | null>(null);

  const classifiedError = useMemo(
    () => (errorRaw ? classifyError(errorRaw, locale) : null),
    [errorRaw, locale]
  );

  // Editor state for the selected profile
  const [editName, setEditName] = useState('');
  const [editDesc, setEditDesc] = useState('');
  const [editPassword, setEditPassword] = useState('');
  const [rawJSON, setRawJSON] = useState('');
  const [lastValidJSON, setLastValidJSON] = useState('');
  const [jsonError, setJsonError] = useState('');
  const [rawHttpError, setRawHttpError] = useState(false);
  const [editMode, setEditMode] = useState<'structured' | 'json'>('structured');
  const [preview, setPreview] = useState<TrafficProfilePreview | null>(null);
  const [previewSample, setPreviewSample] = useState(() => t('tp.preview_sample_default'));
  const [previewLoading, setPreviewLoading] = useState(false);
  const [savingAction, setSavingAction] = useState<
    'none' | 'save-custom' | 'create-dialog' | 'save-password' | 'rotate-password'
  >('none');

  // Create / Clone modal
  const [nameDialogMode, setNameDialogMode] = useState<'none' | 'create' | 'clone'>('none');
  const [dialogName, setDialogName] = useState('');
  const [dialogDesc, setDialogDesc] = useState('');
  const [dialogPassword, setDialogPassword] = useState('');
  const [dialogProtocol, setDialogProtocol] = useState<TrafficProfileProtocol>('http');
  const [cloneSource, setCloneSource] = useState<TrafficProfile | null>(null);
  const [dialogError, setDialogError] = useState('');
  const dialogErrorRef = useRef<HTMLDivElement | null>(null);
  const dialogNameInputRef = useRef<HTMLInputElement>(null);

  // Delete / rotate confirm
  const [deleteTarget, setDeleteTarget] = useState<TrafficProfile | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [rotatePasswordConfirmOpen, setRotatePasswordConfirmOpen] = useState(false);

  const showRefreshSpin = useDelayedLoading(loading);
  const showPreviewSpinner = useDelayedLoading(previewLoading);
  const showSavingSpinner = useDelayedAction(savingAction, 'none');
  const showDeletingSpinner = useDelayedLoading(deleting);

  const siteRefCountByProfileId = useMemo(() => {
    const counts = new Map<string, number>();
    for (const s of sites) {
      const pid = s.traffic_profile_id || s.traffic_profile?.id;
      if (!pid) continue;
      counts.set(pid, (counts.get(pid) || 0) + 1);
    }
    return counts;
  }, [sites]);

  const profileCountByCategory = useMemo(() => {
    const counts = new Map<TrafficTaskCategory, number>();
    for (const profile of profiles) {
      const category = getTrafficTaskCategory(profile);
      counts.set(category, (counts.get(category) || 0) + 1);
    }
    return counts;
  }, [profiles]);
  const [showAllSites, setShowAllSites] = useState(false);
  const [pendingSelectProfile, setPendingSelectProfile] = useState<TrafficProfile | null>(null);
  const [importModalOpen, setImportModalOpen] = useState(false);

  const selectedProfile = useMemo(
    () => profiles.find((p) => p.id === selectedId) || null,
    [profiles, selectedId]
  );

  const selectedRefCount = selectedProfile
    ? siteRefCountByProfileId.get(selectedProfile.id) || 0
    : 0;
  const isSelectedInUse = selectedRefCount > 0;
  const isSelectedReadOnly = Boolean(
    selectedProfile && (selectedProfile.builtin || isSelectedInUse)
  );
  const lockedProfileIds = useMemo(
    () =>
      new Set(
        Array.from(siteRefCountByProfileId.entries())
          .filter(([, count]) => count > 0)
          .map(([id]) => id)
      ),
    [siteRefCountByProfileId]
  );

  const hasCustomSpecDirty = useMemo(() => {
    if (!selectedProfile || isSelectedReadOnly) return false;
    const origSerialized = serializeTrafficProfile(selectedProfile);
    return (
      editName !== selectedProfile.name ||
      editDesc !== (selectedProfile.description || '') ||
      rawJSON !== origSerialized
    );
  }, [selectedProfile, isSelectedReadOnly, editName, editDesc, rawJSON]);

  const isPasswordDirty = useMemo(() => {
    if (!selectedProfile || isSelectedInUse) return false;
    return editPassword !== (selectedProfile.password || '');
  }, [selectedProfile, isSelectedInUse, editPassword]);

  const isCustomDirty = useMemo(() => {
    if (!selectedProfile || isSelectedInUse) return false;
    if (selectedProfile.builtin) return isPasswordDirty;
    return hasCustomSpecDirty || isPasswordDirty;
  }, [selectedProfile, isSelectedInUse, hasCustomSpecDirty, isPasswordDirty]);

  const parsedEditingProfile = useMemo(() => {
    if (!rawJSON.trim()) return undefined;
    try {
      return parseTrafficProfileJSON(rawJSON);
    } catch {
      return undefined;
    }
  }, [rawJSON]);
  const workingProfile = parsedEditingProfile || selectedProfile;
  const workingCategory = workingProfile ? getTrafficTaskCategory(workingProfile) : null;
  const isDubboWorkingProfile =
    workingProfile !== undefined && effectiveTrafficProtocol(workingProfile) === 'dubbo';
  const hasProfileJA3Error =
    (workingProfile?.tls_fingerprint || '').trim().toLowerCase() === 'custom' &&
    validateJA3Input(workingProfile?.tls_ja3 || '') !== null;
  const hasEditorValidationError = Boolean(jsonError) || rawHttpError || hasProfileJA3Error;
  const normalizedQuery = searchQuery.trim().toLowerCase();
  const matchesProfileSearch = useCallback(
    (profile: TrafficProfile) => {
      if (!normalizedQuery) return true;
      const protocol = effectiveTrafficProtocol(profile);
      const haystack = [
        profile.name,
        profile.description || '',
        profile.id,
        profile.hash || '',
        protocol,
        profile.request.method,
        profile.request.carrier.type,
        profile.request.encoding,
        profile.response.carrier.type,
        profile.response.encoding,
      ]
        .join(' ')
        .toLowerCase();
      return haystack.includes(normalizedQuery);
    },
    [normalizedQuery]
  );

  const visibleCategories = useMemo(
    () =>
      categoryFilter === 'all'
        ? TRAFFIC_TASK_CATEGORIES
        : TRAFFIC_TASK_CATEGORIES.filter((category) => category === categoryFilter),
    [categoryFilter]
  );

  const visibleProfiles = useMemo(
    () =>
      visibleCategories.flatMap((category) =>
        profiles.filter(
          (profile) => getTrafficTaskCategory(profile) === category && matchesProfileSearch(profile)
        )
      ),
    [visibleCategories, profiles, matchesProfileSearch]
  );

  const isFiltered = Boolean(normalizedQuery) || categoryFilter !== 'all';
  const isSelectedVisible = Boolean(
    selectedProfile && visibleProfiles.some((p) => p.id === selectedProfile.id)
  );

  const previewSeqRef = useRef(0);

  const loadEditorFromProfile = useCallback(
    (profile: TrafficProfile | null) => {
      previewSeqRef.current++;
      setPreviewLoading(false);
      if (!profile) {
        setEditName('');
        setEditDesc('');
        setEditPassword('');
        setRawJSON('');
        setLastValidJSON('');
        setJsonError('');
        setPreview(null);
        setPreviewSample(t('tp.preview_sample_default'));
        return;
      }
      const serialized = serializeTrafficProfile(profile);
      setEditName(profile.name);
      setEditDesc(profile.description || '');
      setEditPassword(profile.password || '');
      setRawJSON(serialized);
      setLastValidJSON(serialized);
      setJsonError('');
      setRawHttpError(false);
      setPreview(null);
      setPreviewSample(t('tp.preview_sample_default'));
    },
    [t]
  );

  const selectedIdRef = useRef(selectedId);
  selectedIdRef.current = selectedId;

  const loadProfiles = useCallback(
    async (preferId?: string) => {
      setLoading(true);
      setError('');
      setErrorRaw(null);
      try {
        const res = await api.listTrafficProfiles();
        const list = res.traffic_profiles || [];
        setProfiles(list);
        const targetId = preferId || selectedIdRef.current;
        const visualFirst =
          TRAFFIC_TASK_CATEGORIES.flatMap((cat) =>
            list.filter((p) => getTrafficTaskCategory(p) === cat)
          )[0] ||
          list[0] ||
          null;
        const found = list.find((p) => p.id === targetId) || visualFirst;
        setSelectedId(found?.id || '');
        loadEditorFromProfile(found);
      } catch (err) {
        setErrorRaw(err);
        setError(formatErrorHint(err));
      } finally {
        setLoading(false);
      }
    },
    [loadEditorFromProfile]
  );

  useEffect(() => {
    void loadProfiles();
  }, [loadProfiles]);

  useEffect(() => {
    if (loading || profiles.length === 0) return;
    if (isCustomDirty) return;
    if (visibleProfiles.length === 0) return;
    if (!selectedProfile || !visibleProfiles.some((p) => p.id === selectedProfile.id)) {
      const first = visibleProfiles[0];
      setSelectedId(first.id);
      setError('');
      setEditMode('structured');
      setShowAllSites(false);
      loadEditorFromProfile(first);
    }
  }, [
    loading,
    profiles.length,
    isCustomDirty,
    selectedProfile,
    visibleProfiles,
    loadEditorFromProfile,
  ]);

  useEffect(() => {
    if (detailScrollRef.current) {
      detailScrollRef.current.scrollTop = 0;
    }
  }, [selectedId]);

  useEffect(() => {
    const targetId = pendingScrollCardIdRef.current;
    if (!targetId || selectedId !== targetId) return;
    pendingScrollCardIdRef.current = null;
    const listEl = listScrollRef.current;
    if (!listEl) return;
    const escapedId =
      typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
        ? CSS.escape(targetId)
        : targetId;
    const cardEl = listEl.querySelector<HTMLElement>(
      `[data-testid="traffic-profile-card-${escapedId}"]`
    );
    if (cardEl) {
      scrollElementIntoViewport(listEl, cardEl, { targetFraction: 0.3, durationMs: 220 });
    }
  }, [selectedId, profiles]);

  function commitSelectItem(profile: TrafficProfile) {
    setSelectedId(profile.id);
    setError('');
    setEditMode('structured');
    setShowAllSites(false);
    loadEditorFromProfile(profile);
  }

  function handleSelectItem(profile: TrafficProfile) {
    if (profile.id === selectedId) return;
    if (isCustomDirty) {
      setPendingSelectProfile(profile);
      return;
    }
    commitSelectItem(profile);
  }

  function buildExportableProfile(): TrafficProfile | null {
    const base = parsedEditingProfile || selectedProfile;
    if (!base) return null;
    if (selectedProfile && !selectedProfile.builtin) {
      return {
        ...base,
        name: editName.trim() || base.name,
        description: editDesc.trim() || undefined,
      };
    }
    return base;
  }

  async function handleCopyProfileJSON() {
    const target = buildExportableProfile();
    if (!target) return;
    await copyTrafficProfileJSON(target, t);
  }

  async function handleProfilesImported(
    result: ImportTrafficProfileResultSummary,
    options: { openGenerator?: boolean }
  ) {
    const primary =
      result.created[0] || result.updated[0] || result.items[0]?.profile || selectedProfile;
    if (primary) {
      pendingScrollCardIdRef.current = primary.id;
      await loadProfiles(primary.id);
    } else {
      await loadProfiles();
    }
    if (result.updated.length > 0 && onRefreshSites) {
      await onRefreshSites();
    }
    showTrafficProfileImportToast(result, t);
    if (options.openGenerator && primary && onOpenGenerator) {
      onOpenGenerator(primary.id);
    }
  }

  function handleChangeStructuredProfile(next: TrafficProfile) {
    previewSeqRef.current++;
    setPreviewLoading(false);
    const merged: TrafficProfile = {
      ...next,
      name: editName,
      description: editDesc || undefined,
    };
    const serialized = serializeTrafficProfile(merged);
    setRawJSON(serialized);
    setLastValidJSON(serialized);
    setJsonError('');
    setPreview(null);
  }

  function handleChangeRawJSON(raw: string) {
    previewSeqRef.current++;
    setPreviewLoading(false);
    setRawJSON(raw);
    setPreview(null);
    if (!raw.trim()) {
      setJsonError('');
      return;
    }
    try {
      const parsed = parseTrafficProfileJSON(raw);
      setLastValidJSON(raw);
      setJsonError('');
      if (parsed) {
        if (parsed.name) setEditName(parsed.name);
        if (parsed.description !== undefined) setEditDesc(parsed.description || '');
      }
    } catch (err) {
      setJsonError(err instanceof Error ? err.message : String(err));
    }
  }

  function handleResetJSON() {
    previewSeqRef.current++;
    setPreviewLoading(false);
    setRawJSON(lastValidJSON);
    setJsonError('');
    setPreview(null);
  }

  async function handlePreview() {
    if (!parsedEditingProfile || hasEditorValidationError) {
      setError(t('tp.json_error_title'));
      return;
    }
    const seq = ++previewSeqRef.current;
    setPreviewLoading(true);
    setError('');
    try {
      const res = await api.previewTrafficProfile({
        traffic_profile: parsedEditingProfile,
        sample: previewSample,
      });
      if (seq !== previewSeqRef.current) return;
      setPreview(res);
      pushToast(
        t('tp.toast_preview_ready', { hash: shortContractHash(res.contract_hash) }),
        'success'
      );
    } catch (err) {
      if (seq !== previewSeqRef.current) return;
      setError(formatErrorHint(err));
    } finally {
      if (seq === previewSeqRef.current) {
        setPreviewLoading(false);
      }
    }
  }

  async function handleSaveCustomChanges() {
    if (
      !selectedProfile ||
      selectedProfile.builtin ||
      isSelectedInUse ||
      !parsedEditingProfile ||
      hasEditorValidationError
    ) {
      return;
    }
    if (!editName.trim()) {
      setError(t('tp.profile_name'));
      return;
    }
    setSavingAction('save-custom');
    setError('');
    try {
      const payload: TrafficProfile = {
        ...parsedEditingProfile,
        id: selectedProfile.id,
        name: editName.trim(),
        description: editDesc.trim() || undefined,
        builtin: false,
        hash: '',
      };
      const res = await api.updateTrafficProfile(selectedProfile.id, payload);
      let updated = res.traffic_profile;
      const trimmedPassword = editPassword.trim();
      if (trimmedPassword && trimmedPassword !== (updated.password || '')) {
        const pwRes = await api.updateTrafficProfilePassword(selectedProfile.id, {
          password: trimmedPassword,
        });
        updated = pwRes.traffic_profile;
      }
      setProfiles((prev) => prev.map((item) => (item.id === updated.id ? updated : item)));
      loadEditorFromProfile(updated);
      pushToast(t('tp.toast_updated', { name: updated.name }), 'success');
      if (onRefreshSites) await onRefreshSites();
    } catch (err) {
      setError(formatErrorHint(err));
    } finally {
      setSavingAction('none');
    }
  }

  function applyPasswordUpdatePreservingDraft(updated: TrafficProfile) {
    setEditPassword(updated.password || '');
    if (!hasCustomSpecDirty || selectedProfile?.builtin) {
      loadEditorFromProfile(updated);
      return;
    }
    if (parsedEditingProfile && !jsonError) {
      const mergedDraft: TrafficProfile = {
        ...parsedEditingProfile,
        password: updated.password,
        psk_hex: updated.psk_hex,
      };
      const nextSerialized = serializeTrafficProfile(mergedDraft);
      setRawJSON(nextSerialized);
      setLastValidJSON(nextSerialized);
    }
  }

  async function handleSavePassword() {
    if (!selectedProfile || isSelectedInUse || !editPassword.trim()) return;
    setSavingAction('save-password');
    setError('');
    try {
      const res = await api.updateTrafficProfilePassword(selectedProfile.id, {
        password: editPassword.trim(),
      });
      const updated = res.traffic_profile;
      setProfiles((prev) => prev.map((item) => (item.id === updated.id ? updated : item)));
      applyPasswordUpdatePreservingDraft(updated);
      pushToast(t('tp.password_updated', { name: updated.name }), 'success');
      if (onRefreshSites) await onRefreshSites();
    } catch (err) {
      setError(formatErrorHint(err));
    } finally {
      setSavingAction('none');
    }
  }

  async function handleRotatePassword() {
    if (!selectedProfile || isSelectedInUse) return;
    setSavingAction('rotate-password');
    setError('');
    try {
      const res = await api.updateTrafficProfilePassword(selectedProfile.id, { rotate: true });
      const updated = res.traffic_profile;
      setProfiles((prev) => prev.map((item) => (item.id === updated.id ? updated : item)));
      applyPasswordUpdatePreservingDraft(updated);
      setRotatePasswordConfirmOpen(false);
      pushToast(t('tp.password_rotated', { name: updated.name }), 'success');
      if (onRefreshSites) await onRefreshSites();
    } catch (err) {
      setError(formatErrorHint(err));
      setRotatePasswordConfirmOpen(false);
    } finally {
      setSavingAction('none');
    }
  }

  function openCreateDialog() {
    setNameDialogMode('create');
    setCloneSource(null);
    setDialogName('');
    setDialogDesc('');
    setDialogPassword('');
    setDialogProtocol(
      categoryFilter === 'dubbo-channel' ? 'dubbo' : categoryFilter === 'ws-channel' ? 'ws' : 'http'
    );
    setDialogError('');
  }

  function openCloneDialog(source: TrafficProfile) {
    setNameDialogMode('clone');
    setCloneSource(source);
    setDialogName(
      suggestCloneName(
        source.name,
        locale,
        profiles.map((item) => item.name)
      )
    );
    setDialogDesc(resolveProfileDescription(source));
    setDialogPassword('');
    setDialogProtocol(effectiveTrafficProtocol(source));
    setDialogError('');
  }

  function resolveProfileDescription(profile: TrafficProfile): string {
    if (profile.builtin) {
      const descKey = BUILTIN_TRAFFIC_PROFILE_DESC_KEYS[profile.id] as I18nKey | undefined;
      if (locale === 'zh' && descKey) {
        return t(descKey);
      }
      if (profile.description) {
        return profile.description;
      }
      if (descKey) {
        return t(descKey);
      }
    }
    return profile.description || '';
  }

  async function handleNameDialogSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!dialogName.trim()) return;
    setSavingAction('create-dialog');
    setDialogError('');
    try {
      const base =
        nameDialogMode === 'clone' && cloneSource
          ? cloneTrafficProfile(cloneSource, dialogName, dialogDesc)
          : createBlankTrafficProfile(dialogName, dialogDesc, dialogProtocol);
      const payload: TrafficProfile = dialogPassword.trim()
        ? { ...base, password: dialogPassword.trim() }
        : base;
      const res = await api.createTrafficProfile(payload);
      const created = res.traffic_profile;
      pendingScrollCardIdRef.current = created.id;
      setProfiles((prev) => [...prev.filter((item) => item.id !== created.id), created]);
      setSelectedId(created.id);
      loadEditorFromProfile(created);
      setNameDialogMode('none');
      setDialogError('');
      pushToast(t('tp.toast_created', { name: created.name }), 'success');
    } catch (err) {
      setDialogError(formatErrorHint(err));
      requestAnimationFrame(() => dialogErrorRef.current?.focus());
    } finally {
      setSavingAction('none');
    }
  }

  async function handleConfirmDelete() {
    if (
      !deleteTarget ||
      deleteTarget.builtin ||
      (siteRefCountByProfileId.get(deleteTarget.id) || 0) > 0
    ) {
      return;
    }
    const target = deleteTarget;
    setDeleting(true);
    setError('');
    try {
      await api.deleteTrafficProfile(target.id);
      const remaining = profiles.filter((p) => p.id !== target.id);
      setProfiles(remaining);
      setDeleteTarget(null);
      if (selectedId === target.id) {
        const next = remaining[0] || null;
        setSelectedId(next?.id || '');
        loadEditorFromProfile(next);
      }
      pushToast(t('tp.toast_deleted', { name: target.name }), 'info');
      if (onRefreshSites) await onRefreshSites();
    } catch (err) {
      setError(formatErrorHint(err));
    } finally {
      setDeleting(false);
    }
  }

  function renderProfileCard(profile: TrafficProfile) {
    const active = profile.id === selectedId;
    const refCount = siteRefCountByProfileId.get(profile.id) || 0;
    const protocol = effectiveTrafficProtocol(profile);
    const protocolBadge =
      protocol === 'dubbo' ? 'DUBBO' : protocol === 'ws' ? 'WS' : profile.request.method;
    const reqMax = estimateMaxEncodedBytes(
      profile.request.encoding,
      profile.request.carrier.type,
      profile.request.carrier.template?.length || 0
    );
    const respMax = estimateMaxEncodedBytes(
      profile.response.encoding,
      profile.response.carrier.type,
      profile.response.carrier.template?.length || 0
    );

    return (
      <div
        key={profile.id}
        role="button"
        tabIndex={0}
        aria-current={active ? 'true' : undefined}
        data-testid={`traffic-profile-card-${profile.id}`}
        onClick={() => handleSelectItem(profile)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            handleSelectItem(profile);
            return;
          }
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            const listEl = listScrollRef.current;
            if (!listEl) return;
            const cards = Array.from(
              listEl.querySelectorAll<HTMLElement>('[data-testid^="traffic-profile-card-"]')
            );
            const idx = cards.indexOf(e.currentTarget);
            if (idx < 0) return;
            const nextIdx = e.key === 'ArrowDown' ? idx + 1 : idx - 1;
            if (nextIdx >= 0 && nextIdx < cards.length) {
              e.preventDefault();
              cards[nextIdx].focus();
            }
          }
        }}
        className={cn(
          'flex cursor-pointer flex-col gap-1 rounded-xl border p-3 text-start transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
          active
            ? 'border-primary bg-primary/5'
            : 'border-border/70 bg-card hover:border-border hover:bg-muted/30'
        )}
      >
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2">
            <TruncatedTooltip
              focusable={false}
              className="text-xs font-semibold text-foreground"
              content={profile.name}
            >
              {profile.name}
            </TruncatedTooltip>
            {!profile.builtin && (
              <span className="shrink-0 rounded-sm bg-primary/10 px-1 py-0 text-3xs font-medium text-primary">
                {t('tp.custom_badge')}
              </span>
            )}
          </div>
          <span
            className={cn(
              'shrink-0 font-mono text-3xs tabular-nums',
              refCount > 0 ? 'font-medium text-foreground' : 'text-muted-foreground'
            )}
          >
            {t('tp.library_ref_sites', { count: refCount })}
          </span>
        </div>

        {resolveProfileDescription(profile) && (
          <TruncatedTooltip
            as="p"
            focusable={false}
            className="text-2xs text-muted-foreground"
            content={resolveProfileDescription(profile)}
          >
            {resolveProfileDescription(profile)}
          </TruncatedTooltip>
        )}

        <div className="flex items-center gap-1 pt-1 font-mono text-3xs text-muted-foreground">
          <span className="shrink-0 font-semibold text-foreground">{protocolBadge}</span>
          <TruncatedTooltip
            focusable={false}
            className="min-w-0 flex-1"
            content={
              protocol === 'dubbo'
                ? t('tp.dubbo_card_summary')
                : `${profile.request.carrier.type}/${profile.request.encoding} → ${profile.response.carrier.type}/${profile.response.encoding}`
            }
          >
            {protocol === 'dubbo'
              ? t('tp.dubbo_card_summary')
              : `${profile.request.carrier.type}/${profile.request.encoding} → ${profile.response.carrier.type}/${profile.response.encoding}`}
          </TruncatedTooltip>
        </div>

        <div className="flex items-center justify-between gap-2 font-mono text-3xs tabular-nums text-muted-foreground">
          <span>
            ↑ {formatTrafficByteLimit(reqMax)} · ↓ {formatTrafficByteLimit(respMax)}
          </span>
          <div className="flex shrink-0 items-center gap-2">
            {profile.hash && (
              <TooltipLabel content={profile.hash}>
                <span className="shrink-0 tabular-nums">#{shortContractHash(profile.hash)}</span>
              </TooltipLabel>
            )}
            {profile.builtin && <span className="font-sans text-3xs">{t('tp.builtin_badge')}</span>}
          </div>
        </div>
      </div>
    );
  }

  return (
    <div
      className="flex h-full min-h-0 flex-1 flex-col overflow-hidden"
      data-testid="traffic-profiles-view"
    >
      {loading && profiles.length === 0 ? (
        <div
          className="grid h-full min-h-0 flex-1 grid-cols-1 gap-4 lg:grid-cols-[336px_minmax(0,1fr)] lg:gap-6 xl:grid-cols-[360px_minmax(0,1fr)]"
          data-testid="tp-loading-skeleton"
        >
          <div className="flex flex-col gap-3 lg:border-r lg:border-border/70 lg:pr-4">
            <Skeleton className="h-7 w-full rounded-md" />
            <Skeleton className="h-7 w-full rounded-md" />
            {[0, 1, 2, 3].map((idx) => (
              <Skeleton key={idx} className="h-20 w-full rounded-xl" />
            ))}
          </div>
          <div className="flex min-w-0 flex-col gap-4">
            <div className="flex items-center justify-between gap-3 border-b border-border/60 pb-3">
              <Skeleton className="h-7 w-48" />
              <Skeleton className="h-7 w-56" />
            </div>
            <Skeleton className="h-24 w-full rounded-xl" />
            <Skeleton className="h-64 w-full rounded-xl" />
          </div>
        </div>
      ) : classifiedError && profiles.length === 0 ? (
        <FailedState
          size="page"
          error={classifiedError}
          title={t('empty.tp_failed')}
          reassurance={t('empty.tp_failed_safe')}
          onRetry={() => void loadProfiles()}
          retrying={loading}
        />
      ) : (
        <div className="grid h-full min-h-0 flex-1 grid-cols-1 grid-rows-[minmax(168px,34%)_minmax(0,1fr)] gap-4 overflow-hidden lg:grid-cols-[336px_minmax(0,1fr)] lg:grid-rows-1 lg:gap-6 xl:grid-cols-[360px_minmax(0,1fr)]">
          <div className="flex min-h-0 flex-col overflow-hidden border-b border-border/70 pb-3 lg:border-r lg:border-b-0 lg:pr-4 lg:pb-0">
            <div
              className="flex shrink-0 flex-col gap-2 border-b border-border/60 pb-3"
              data-testid="tp-library-header"
            >
              <div className="flex min-h-7 items-center justify-between gap-2">
                <div className="flex min-w-0 items-center gap-2">
                  <h2 className="flex min-w-0 items-center gap-2 font-heading text-sm font-semibold text-foreground">
                    <HugeiconsIcon
                      icon={VenetianMaskIcon}
                      strokeWidth={2}
                      className="size-4 shrink-0 text-primary"
                    />
                    <span className="truncate">
                      <ZhHeadingText>{t('tp.library_title')}</ZhHeadingText>
                    </span>
                  </h2>
                  {!loading && profiles.length > 0 && (
                    <Badge variant="secondary" className="font-mono text-2xs tabular-nums">
                      {isFiltered
                        ? `${visibleProfiles.length}/${profiles.length}`
                        : profiles.length}
                    </Badge>
                  )}
                </div>

                <TooltipGroup
                  tight
                  side="bottom"
                  sideOffset={4}
                  className="flex shrink-0 items-center gap-1"
                >
                  <TooltipLabel content={t('common.refresh')} side="bottom">
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      aria-label={t('common.refresh')}
                      data-testid="tp-library-refresh-btn"
                      disabled={loading}
                      onClick={() => void loadProfiles()}
                    >
                      <HugeiconsIcon
                        icon={RefreshIcon}
                        strokeWidth={2}
                        className={cn(showRefreshSpin && 'animate-spin')}
                      />
                    </Button>
                  </TooltipLabel>
                  <TooltipLabel content={t('tp.import_json')} side="bottom">
                    <Button
                      type="button"
                      size="icon-sm"
                      variant="ghost"
                      aria-label={t('tp.import_json')}
                      data-testid="tp-library-import-btn"
                      onClick={() => setImportModalOpen(true)}
                    >
                      <HugeiconsIcon icon={Download01Icon} strokeWidth={2} />
                    </Button>
                  </TooltipLabel>
                  <TooltipLabel content={t('tp.library_new_btn')} side="bottom">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      aria-label={t('tp.library_new_btn')}
                      data-testid="tp-library-new-btn"
                      onClick={openCreateDialog}
                    >
                      <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
                      {t('nav.new')}
                    </Button>
                  </TooltipLabel>
                </TooltipGroup>
              </div>

              <div className="grid grid-cols-[minmax(0,1fr)_144px] items-center gap-2 xl:grid-cols-[minmax(0,1fr)_156px]">
                <div className="relative min-w-0">
                  <HugeiconsIcon
                    icon={Search01Icon}
                    strokeWidth={2}
                    className="pointer-events-none absolute top-1/2 left-2 size-4 -translate-y-1/2 text-muted-foreground"
                  />
                  <Input
                    size="sm"
                    value={searchQuery}
                    onChange={(e) => setSearchQuery(e.target.value)}
                    placeholder={t('tp.search_placeholder')}
                    aria-label={t('tp.search_aria')}
                    data-testid="tp-library-search-input"
                    className={cn('pl-8 text-xs', searchQuery && 'pr-8')}
                  />
                  {searchQuery && (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-xs"
                      aria-label={t('common.clear')}
                      data-testid="tp-library-search-clear"
                      onClick={() => setSearchQuery('')}
                      className="absolute inset-y-0 right-1 my-auto rounded-sm text-muted-foreground hover:bg-transparent hover:text-foreground"
                    >
                      <HugeiconsIcon icon={Cancel01Icon} strokeWidth={2} className="size-3" />
                    </Button>
                  )}
                </div>

                <NativeSelect
                  id="tp-task-filter-select"
                  size="sm"
                  className="w-full"
                  aria-label={t('tp.task_filter_aria')}
                  data-testid="tp-task-filter-select"
                  value={categoryFilter}
                  onChange={(e) => setCategoryFilter(e.target.value as 'all' | TrafficTaskCategory)}
                >
                  <NativeSelectOption value="all">
                    {t('tp.task_all')} ({profiles.length})
                  </NativeSelectOption>
                  {TRAFFIC_TASK_CATEGORIES.map((category) => (
                    <NativeSelectOption key={category} value={category}>
                      {t(categoryLabelKey(category))} ({profileCountByCategory.get(category) || 0})
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              </div>
            </div>

            <ScrollArea
              className="min-h-0 flex-1"
              viewportRef={listScrollRef}
              groupSelector="[data-scroll-group]"
              viewportClassName="flex flex-col gap-4 pt-3 pr-4 pb-6"
              viewportProps={{ 'data-testid': 'tp-library-scroll' }}
            >
              {visibleCategories.map((category) => {
                const categoryProfiles = profiles.filter(
                  (profile) =>
                    getTrafficTaskCategory(profile) === category && matchesProfileSearch(profile)
                );
                if (categoryProfiles.length === 0) return null;
                return (
                  <section
                    key={category}
                    data-scroll-group={t(categoryLabelKey(category))}
                    className="flex flex-col gap-2"
                    data-testid={`tp-task-section-${category}`}
                  >
                    <div className="flex items-center justify-between gap-2 px-1">
                      <h3 className="text-2xs font-semibold text-muted-foreground">
                        <ZhHeadingText>{t(categoryLabelKey(category))}</ZhHeadingText>
                      </h3>
                      <span className="font-mono text-3xs tabular-nums text-muted-foreground">
                        {categoryProfiles.length}
                      </span>
                    </div>
                    <div className="flex flex-col gap-2">
                      {categoryProfiles.map(renderProfileCard)}
                    </div>
                  </section>
                );
              })}

              {visibleProfiles.length === 0 && (
                <EmptyState
                  size="card"
                  announce
                  icon={{ name: 'search', tone: 'accent' }}
                  title={normalizedQuery ? t('tp.search_empty_title') : t('tp.task_empty_category')}
                  description={
                    normalizedQuery ? t('tp.search_empty_desc') : t('empty.tp_category_desc')
                  }
                  actions={
                    isFiltered
                      ? [
                          {
                            label: normalizedQuery
                              ? t('common.reset_filters')
                              : t('empty.tp_show_all'),
                            onClick: () => {
                              setSearchQuery('');
                              setCategoryFilter('all');
                            },
                            variant: 'secondary',
                          },
                        ]
                      : undefined
                  }
                />
              )}
            </ScrollArea>
          </div>

          <div className="flex min-h-0 min-w-0 flex-col overflow-hidden">
            {visibleProfiles.length === 0 && !isCustomDirty ? (
              <EmptyState
                size="page"
                data-testid="tp-detail-empty-filtered"
                icon={{
                  name: isFiltered ? 'search' : 'puzzle',
                  tone: isFiltered ? 'accent' : 'neutral',
                }}
                title={
                  isFiltered
                    ? normalizedQuery
                      ? t('tp.search_empty_title')
                      : t('tp.task_empty_category')
                    : t('tp.library_select_hint')
                }
                description={
                  isFiltered
                    ? normalizedQuery
                      ? t('tp.search_empty_desc')
                      : t('empty.tp_category_desc')
                    : t('tp.library_subtitle')
                }
                actions={
                  isFiltered
                    ? [
                        {
                          label: t('common.reset_filters'),
                          onClick: () => {
                            setSearchQuery('');
                            setCategoryFilter('all');
                          },
                          variant: 'secondary',
                        },
                      ]
                    : undefined
                }
              />
            ) : !selectedProfile ? (
              <EmptyState
                size="page"
                icon={{ name: 'puzzle', tone: 'neutral' }}
                title={t('tp.library_select_hint')}
                description={t('tp.library_subtitle')}
              />
            ) : (
              <>
                <div
                  className="flex shrink-0 flex-col gap-2 border-b border-border/70 pb-3"
                  data-testid="tp-detail-header"
                >
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div className="flex max-w-full min-w-0 flex-col gap-1">
                      <div className="flex min-h-7 min-w-0 flex-wrap items-center gap-2">
                        <TruncatedTooltip
                          as="h3"
                          className="max-w-full font-heading text-sm font-semibold text-foreground"
                          content={selectedProfile.name}
                        >
                          {selectedProfile.name}
                        </TruncatedTooltip>
                        <Badge variant={selectedProfile.builtin ? 'secondary' : 'info'}>
                          {selectedProfile.builtin ? t('tp.builtin_badge') : t('tp.custom_badge')}
                        </Badge>
                        {isSelectedInUse && (
                          <Badge variant="warning" data-testid="tp-in-use-badge">
                            {t('tp.in_use_badge', { count: selectedRefCount })}
                          </Badge>
                        )}
                        {isCustomDirty && <Badge variant="warning">{t('tp.unsaved_badge')}</Badge>}
                        {selectedProfile.hash && (
                          <TooltipLabel
                            content={`${selectedProfile.hash} · ${t('common.click_to_copy')}`}
                            touchBehavior="tap"
                          >
                            <Button
                              type="button"
                              variant="ghost"
                              size="xs"
                              onClick={() => {
                                if (!selectedProfile.hash) return;
                                void copyText(selectedProfile.hash).then((ok) => {
                                  if (ok) {
                                    pushToast(
                                      t('common.copied_item', { label: t('tp.script_hash_label') }),
                                      'success'
                                    );
                                  }
                                });
                              }}
                              className="shrink-0 rounded-sm px-1 font-mono text-2xs font-normal text-muted-foreground hover:text-foreground"
                            >
                              #{shortContractHash(selectedProfile.hash)}
                            </Button>
                          </TooltipLabel>
                        )}
                      </div>
                      {selectedProfile.builtin && resolveProfileDescription(selectedProfile) && (
                        <p className="max-w-prose text-2xs leading-relaxed font-prose text-muted-foreground">
                          {resolveProfileDescription(selectedProfile)}
                        </p>
                      )}
                    </div>

                    <div className="flex min-w-0 flex-wrap items-center gap-2">
                      {!selectedProfile.builtin && (
                        <DisabledTooltipWrapper
                          reason={
                            isSelectedInUse
                              ? t('tp.in_use_locked_tooltip', { count: selectedRefCount })
                              : undefined
                          }
                        >
                          <Button
                            size="sm"
                            data-testid="tp-library-save-btn"
                            disabled={
                              isSelectedInUse ||
                              savingAction === 'save-custom' ||
                              hasEditorValidationError ||
                              !editName.trim()
                            }
                            onClick={handleSaveCustomChanges}
                          >
                            {showSavingSpinner === 'save-custom' && (
                              <Spinner data-icon="inline-start" />
                            )}
                            {t('tp.save_changes')}
                          </Button>
                        </DisabledTooltipWrapper>
                      )}
                      <Button
                        size="sm"
                        variant={isSelectedReadOnly ? 'default' : 'outline'}
                        data-testid="tp-library-preview-btn"
                        disabled={previewLoading || hasEditorValidationError}
                        onClick={handlePreview}
                      >
                        {showPreviewSpinner ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <HugeiconsIcon
                            icon={RefreshIcon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                        )}
                        {t('tp.task_trial_run')}
                      </Button>
                      {onOpenGenerator && (
                        <Button
                          size="sm"
                          variant="outline"
                          data-testid="tp-open-generator-btn"
                          onClick={() => onOpenGenerator(selectedProfile.id)}
                        >
                          <HugeiconsIcon
                            icon={TestTube01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('tp.open_generator')}
                        </Button>
                      )}
                      <Button
                        size="sm"
                        variant="ghost"
                        data-testid="tp-library-clone-btn"
                        onClick={() => openCloneDialog(parsedEditingProfile || selectedProfile)}
                      >
                        <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                        {t('common.clone')}
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        data-testid="tp-library-export-btn"
                        disabled={hasEditorValidationError}
                        onClick={() => void handleCopyProfileJSON()}
                      >
                        <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                        {t('tp.export_json')}
                      </Button>
                      {!selectedProfile.builtin && (
                        <DisabledTooltipWrapper
                          reason={
                            isSelectedInUse
                              ? t('tp.in_use_locked_tooltip', { count: selectedRefCount })
                              : undefined
                          }
                        >
                          <Button
                            size="sm"
                            variant="destructive-ghost"
                            data-testid="tp-library-delete-btn"
                            disabled={isSelectedInUse || deleting}
                            onClick={() => setDeleteTarget(selectedProfile)}
                          >
                            <HugeiconsIcon
                              icon={Delete02Icon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('common.delete')}
                          </Button>
                        </DisabledTooltipWrapper>
                      )}
                    </div>
                  </div>

                  {error && (
                    <Alert variant="destructive">
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>{error}</AlertDescription>
                    </Alert>
                  )}
                </div>

                <ScrollArea
                  className="min-h-0 flex-1"
                  viewportRef={detailScrollRef}
                  viewportClassName="flex flex-col gap-4 pt-3 pr-4 pb-8"
                  viewportProps={{ 'data-testid': 'tp-detail-scroll' }}
                >
                  {isCustomDirty && !isSelectedVisible && (
                    <Alert
                      className="border-status-warn/40 bg-status-warn/10 text-status-warn"
                      data-testid="tp-hidden-by-filter-banner"
                    >
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription className="text-status-warn">
                        {t('tp.edited_hidden_by_filter')}
                      </AlertDescription>
                      <AlertAction>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          onClick={() => {
                            setSearchQuery('');
                            setCategoryFilter('all');
                          }}
                        >
                          {t('common.reset_filters')}
                        </Button>
                      </AlertAction>
                    </Alert>
                  )}

                  {isSelectedInUse && (
                    <Alert
                      className="border-status-warn/40 bg-status-warn/10 text-status-warn"
                      data-testid="tp-in-use-alert"
                    >
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription className="text-status-warn">
                        {t('tp.in_use_locked_notice', { count: selectedRefCount })}
                      </AlertDescription>
                      <AlertAction>
                        <Button
                          type="button"
                          size="xs"
                          variant="outline"
                          data-testid="tp-in-use-clone-btn"
                          onClick={() => openCloneDialog(selectedProfile)}
                        >
                          <HugeiconsIcon
                            icon={Copy01Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('common.clone')}
                        </Button>
                      </AlertAction>
                    </Alert>
                  )}

                  {!selectedProfile.builtin && (
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Field>
                        <FieldLabel htmlFor="tp-lib-name">{t('tp.profile_name')}</FieldLabel>
                        <Input
                          id="tp-lib-name"
                          size="sm"
                          data-testid="tp-library-edit-name"
                          disabled={isSelectedInUse}
                          value={editName}
                          onChange={(e) => setEditName(e.target.value)}
                        />
                      </Field>
                      <Field>
                        <FieldLabel htmlFor="tp-lib-desc">{t('tp.profile_desc')}</FieldLabel>
                        <Input
                          id="tp-lib-desc"
                          size="sm"
                          data-testid="tp-library-edit-desc"
                          disabled={isSelectedInUse}
                          value={editDesc}
                          onChange={(e) => setEditDesc(e.target.value)}
                        />
                      </Field>
                    </div>
                  )}

                  <section
                    className="flex flex-col gap-2 rounded-xl border border-border bg-card p-3"
                    data-testid="tp-password-card"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <HugeiconsIcon
                          icon={Key01Icon}
                          strokeWidth={2}
                          className="size-4 shrink-0 text-primary"
                        />
                        <h4 className="text-xs font-semibold text-foreground">
                          {t('tp.password_title')}
                        </h4>
                      </div>
                      <span
                        className="text-2xs text-muted-foreground"
                        data-testid="tp-password-desc"
                      >
                        {isSelectedInUse
                          ? t('tp.password_desc_in_use', { count: selectedRefCount })
                          : selectedProfile.builtin
                            ? t('tp.password_desc_builtin_editable')
                            : t('tp.password_desc')}
                      </span>
                    </div>
                    <div className="flex flex-wrap items-end gap-2">
                      <Field className="min-w-48 flex-1">
                        <FieldLabel htmlFor="tp-password-input" className="sr-only">
                          {t('tp.password_input_label')}
                        </FieldLabel>
                        <Input
                          id="tp-password-input"
                          size="sm"
                          data-testid="tp-password-input"
                          disabled={isSelectedInUse}
                          className="font-mono text-xs"
                          value={editPassword}
                          placeholder={t('tp.password_placeholder')}
                          onChange={(e) => setEditPassword(e.target.value)}
                        />
                      </Field>
                      {selectedProfile.builtin && (
                        <Button
                          type="button"
                          size="sm"
                          data-testid="tp-save-password-btn"
                          disabled={
                            isSelectedInUse ||
                            savingAction !== 'none' ||
                            !editPassword.trim() ||
                            editPassword.trim() === (selectedProfile.password || '')
                          }
                          onClick={() => void handleSavePassword()}
                        >
                          {showSavingSpinner === 'save-password' && (
                            <Spinner data-icon="inline-start" />
                          )}
                          {t('tp.password_save')}
                        </Button>
                      )}
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        data-testid="tp-copy-password-btn"
                        disabled={!selectedProfile.password}
                        onClick={() => {
                          if (!selectedProfile.password) return;
                          void copyText(selectedProfile.password).then((ok) => {
                            if (ok) {
                              pushToast(
                                t('common.copied_item', { label: t('tp.password_input_label') }),
                                'success'
                              );
                            }
                          });
                        }}
                      >
                        <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                        {t('common.copy')}
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        data-testid="tp-rotate-password-btn"
                        disabled={isSelectedInUse || savingAction !== 'none'}
                        onClick={() => setRotatePasswordConfirmOpen(true)}
                      >
                        {showSavingSpinner === 'rotate-password' ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <HugeiconsIcon
                            icon={RefreshIcon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                        )}
                        {t('tp.password_rotate')}
                      </Button>
                    </div>
                    {selectedProfile.psk_hex && (
                      <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-2">
                        <span className="text-2xs text-muted-foreground">
                          {t('tp.password_derived_psk')}
                        </span>
                        <div className="flex min-w-0 items-center gap-2">
                          <code
                            data-testid="tp-derived-psk"
                            className="truncate font-mono text-2xs text-foreground select-text"
                          >
                            {selectedProfile.psk_hex}
                          </code>
                          <Button
                            type="button"
                            size="icon-xs"
                            variant="ghost"
                            aria-label={t('common.copy')}
                            data-testid="tp-copy-psk-btn"
                            onClick={() => {
                              if (!selectedProfile.psk_hex) return;
                              void copyText(selectedProfile.psk_hex).then((ok) => {
                                if (ok) {
                                  pushToast(
                                    t('common.copied_item', {
                                      label: t('tp.password_derived_psk'),
                                    }),
                                    'success'
                                  );
                                }
                              });
                            }}
                          >
                            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-4" />
                          </Button>
                        </div>
                      </div>
                    )}
                  </section>

                  <TrafficProfileEditorFields
                    profile={parsedEditingProfile || selectedProfile}
                    rawJSON={rawJSON}
                    jsonError={jsonError}
                    mode={editMode}
                    readOnly={isSelectedReadOnly}
                    preview={preview}
                    previewSample={previewSample}
                    onChangePreviewSample={(next) => {
                      setPreviewSample(next);
                      setPreview(null);
                    }}
                    onChangeMode={setEditMode}
                    onChangeProfile={handleChangeStructuredProfile}
                    onChangeRawJSON={handleChangeRawJSON}
                    onResetToLastValidJSON={handleResetJSON}
                    onRequestPreview={handlePreview}
                    onRequestClone={() => openCloneDialog(parsedEditingProfile || selectedProfile)}
                    onRawHttpValidityChange={setRawHttpError}
                  />

                  {workingProfile && workingCategory && (
                    <div
                      className="flex flex-col gap-3 rounded-xl border border-border/70 bg-muted/15 p-4"
                      data-testid="tp-task-guidance"
                    >
                      <div className="flex flex-wrap items-start justify-between gap-3">
                        <div className="flex min-w-0 flex-col gap-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <h4 className="text-xs font-semibold text-foreground">
                              {t(categoryLabelKey(workingCategory))}
                            </h4>
                            <span className="font-mono text-3xs text-muted-foreground">
                              {isDubboWorkingProfile
                                ? t('tp.dubbo_card_summary')
                                : `${effectiveTrafficProtocol(workingProfile) === 'ws' ? 'WS' : workingProfile.request.method} · ${workingProfile.request.carrier.type} · ${workingProfile.request.encoding}`}
                            </span>
                          </div>
                          <p className="text-xs leading-relaxed text-muted-foreground">
                            {t(categoryDescriptionKey(workingCategory))}
                          </p>
                        </div>

                        <div className="flex flex-wrap items-center gap-3 text-2xs">
                          <span
                            className={cn(
                              'flex items-center gap-2',
                              workingProfile.request.match?.length
                                ? 'text-status-ok'
                                : 'text-status-warn'
                            )}
                          >
                            <span className="size-2 rounded-full bg-current" />
                            {workingProfile.request.match?.length
                              ? t('tp.task_check_gate_ok')
                              : t('tp.task_check_gate_missing')}
                          </span>
                          {!isDubboWorkingProfile && (
                            <span
                              className={cn(
                                'flex items-center gap-2',
                                workingProfile.request.method === 'GET' ||
                                  workingProfile.request.content_type
                                  ? 'text-status-ok'
                                  : 'text-status-warn'
                              )}
                            >
                              <span className="size-2 rounded-full bg-current" />
                              {workingProfile.request.method === 'GET' ||
                              workingProfile.request.content_type
                                ? t('tp.task_check_content_ok')
                                : t('tp.task_check_content_missing')}
                            </span>
                          )}
                        </div>
                      </div>

                      <div className="grid grid-cols-1 gap-4 border-t border-border/60 pt-3 sm:grid-cols-3">
                        <section className="min-w-0">
                          <h5 className="text-xs font-medium text-foreground">
                            {t('tp.task_limits_label')}
                          </h5>
                          <PropertyList className="mt-2">
                            <PropertyItem
                              label={t('tp.payload_limit_label')}
                              stacked
                              valueClassName="font-mono text-2xs tabular-nums"
                            >
                              {isNonBodyCarrier(workingProfile.request.carrier.type)
                                ? '4\u00A0KiB'
                                : '5\u00A0MiB'}
                            </PropertyItem>
                            <PropertyItem
                              label={t('tp.encoded_limit_label')}
                              stacked
                              valueClassName="text-2xs leading-relaxed"
                            >
                              {isNonBodyCarrier(workingProfile.request.carrier.type)
                                ? t('tp.task_limit_non_body')
                                : t('tp.task_limit_body', {
                                    request: formatTrafficByteLimit(
                                      estimateMaxEncodedBytes(
                                        workingProfile.request.encoding,
                                        workingProfile.request.carrier.type,
                                        workingProfile.request.carrier.template?.length || 0
                                      )
                                    ),
                                    response: formatTrafficByteLimit(
                                      estimateMaxEncodedBytes(
                                        workingProfile.response.encoding,
                                        workingProfile.response.carrier.type,
                                        workingProfile.response.carrier.template?.length || 0
                                      )
                                    ),
                                  })}
                            </PropertyItem>
                          </PropertyList>
                        </section>
                        <section className="min-w-0">
                          <h5 className="text-xs font-medium text-foreground">
                            {t('tp.task_deploy_label')}
                          </h5>
                          <p className="mt-2 text-2xs leading-relaxed text-pretty text-muted-foreground">
                            {isDubboWorkingProfile
                              ? t('tp.task_deploy_dubbo')
                              : isNonBodyCarrier(workingProfile.request.carrier.type)
                                ? t('tp.task_deploy_non_body')
                                : t('tp.task_deploy_body')}
                          </p>
                        </section>
                        <section className="min-w-0">
                          <h5 className="text-xs font-medium text-foreground">
                            {t('tp.task_compatibility_label')}
                          </h5>
                          <ul className="mt-2 flex flex-col gap-1 text-2xs">
                            {(['bound', 'drift', 'unbound'] as const).map((state) => {
                              const count = sites.filter(
                                (site) => getSiteCompatibility(site, workingProfile) === state
                              ).length;
                              return (
                                <li key={state} className="flex items-center justify-between gap-2">
                                  <span className="text-muted-foreground">
                                    {t(`tp.task_compatibility_${state}` as Parameters<typeof t>[0])}
                                  </span>
                                  <span
                                    className={cn(
                                      'font-mono font-medium tabular-nums',
                                      state === 'bound' && 'text-status-ok',
                                      state === 'drift' && 'text-status-warn',
                                      state === 'unbound' && 'text-muted-foreground'
                                    )}
                                  >
                                    {count}
                                  </span>
                                </li>
                              );
                            })}
                          </ul>
                        </section>
                      </div>

                      {(() => {
                        const linkedSites = sites.filter(
                          (site) => getSiteCompatibility(site, workingProfile) !== 'unbound'
                        );
                        const displayedSites = showAllSites ? sites : linkedSites;
                        return (
                          <div className="border-t border-border/60 pt-2">
                            <div className="mb-1 flex items-center justify-between gap-2">
                              <span className="text-2xs font-medium text-foreground">
                                {t('tp.task_sites_label')}
                              </span>
                              {sites.length > linkedSites.length &&
                                (showAllSites || linkedSites.length > 0) && (
                                  <button
                                    type="button"
                                    className="cursor-pointer text-2xs text-primary hover:underline"
                                    onClick={() => setShowAllSites((v) => !v)}
                                  >
                                    {showAllSites
                                      ? t('tp.show_linked_only', { count: linkedSites.length })
                                      : t('tp.show_all_sites', { count: sites.length })}
                                  </button>
                                )}
                            </div>
                            {displayedSites.length === 0 ? (
                              sites.length === 0 ? (
                                <EmptyState
                                  size="row"
                                  className="px-0"
                                  title={t('tp.task_sites_empty')}
                                />
                              ) : (
                                <EmptyState
                                  size="row"
                                  className="px-0"
                                  title={t('empty.tp_no_linked_sites')}
                                  actions={[
                                    {
                                      label: t('tp.show_all_sites', { count: sites.length }),
                                      onClick: () => setShowAllSites(true),
                                      variant: 'link',
                                    },
                                  ]}
                                />
                              )
                            ) : (
                              <ScrollArea
                                orientation="both"
                                className="max-h-32"
                                viewportClassName="flex flex-col gap-1 pe-4 pb-4"
                              >
                                {displayedSites.map((site) => {
                                  const state = getSiteCompatibility(site, workingProfile);
                                  return (
                                    <div
                                      key={site.id}
                                      className="flex items-center justify-between gap-2 text-2xs"
                                    >
                                      <TruncatedTooltip
                                        className="min-w-0 text-muted-foreground"
                                        content={site.name}
                                      >
                                        {site.name}
                                      </TruncatedTooltip>
                                      <span
                                        className={cn(
                                          'shrink-0 font-medium',
                                          state === 'bound' && 'text-status-ok',
                                          state === 'drift' && 'text-status-warn',
                                          state === 'unbound' && 'text-muted-foreground'
                                        )}
                                      >
                                        {t(
                                          `tp.task_compatibility_${state}` as Parameters<
                                            typeof t
                                          >[0]
                                        )}
                                      </span>
                                    </div>
                                  );
                                })}
                              </ScrollArea>
                            )}
                          </div>
                        );
                      })()}
                    </div>
                  )}
                </ScrollArea>
              </>
            )}
          </div>
        </div>
      )}

      {/* Create / Clone Dialog */}
      <Dialog
        open={nameDialogMode !== 'none'}
        onOpenChange={(open) => {
          if (!open) {
            setNameDialogMode('none');
            setDialogError('');
          }
        }}
      >
        <DialogContent
          initialFocus={dialogNameInputRef}
          className="sm:max-w-md"
          data-testid="tp-library-name-dialog"
        >
          <DialogHeader>
            <DialogTitle>
              {nameDialogMode === 'clone'
                ? t('tp.clone_dialog_title')
                : t('tp.create_dialog_title')}
            </DialogTitle>
          </DialogHeader>
          <form onSubmit={handleNameDialogSubmit} className="flex flex-col gap-4">
            {dialogError && (
              <Alert
                ref={dialogErrorRef}
                variant="destructive"
                role="alert"
                tabIndex={-1}
                data-testid="tp-library-dialog-error"
              >
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-4" />
                <AlertDescription>{dialogError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup className="gap-3">
              <Field>
                <FieldLabel htmlFor="tp-dialog-name">{t('tp.profile_name')}</FieldLabel>
                <Input
                  ref={dialogNameInputRef}
                  id="tp-dialog-name"
                  size="sm"
                  data-testid="tp-library-dialog-name"
                  value={dialogName}
                  onChange={(e) => setDialogName(e.target.value)}
                  required
                />
              </Field>
              {nameDialogMode === 'create' && (
                <Field>
                  <FieldLabel id="tp-dialog-protocol-label">{t('tp.protocol_label')}</FieldLabel>
                  <SegmentedControl
                    size="sm"
                    aria-labelledby="tp-dialog-protocol-label"
                    data-testid="tp-library-dialog-protocol"
                    value={dialogProtocol}
                    onValueChange={(next) =>
                      setDialogProtocol(next === 'ws' || next === 'dubbo' ? next : 'http')
                    }
                  >
                    <SegmentedControlItem
                      value="http"
                      data-testid="tp-library-dialog-protocol-http"
                    >
                      {t('tp.protocol_http')}
                    </SegmentedControlItem>
                    <SegmentedControlItem value="ws" data-testid="tp-library-dialog-protocol-ws">
                      {t('tp.protocol_ws')}
                    </SegmentedControlItem>
                    <SegmentedControlItem
                      value="dubbo"
                      data-testid="tp-library-dialog-protocol-dubbo"
                    >
                      {t('tp.protocol_dubbo')}
                    </SegmentedControlItem>
                  </SegmentedControl>
                </Field>
              )}
              <Field>
                <FieldLabel htmlFor="tp-dialog-desc">{t('tp.profile_desc')}</FieldLabel>
                <Input
                  id="tp-dialog-desc"
                  size="sm"
                  data-testid="tp-library-dialog-desc"
                  value={dialogDesc}
                  onChange={(e) => setDialogDesc(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="tp-dialog-password">{t('tp.password_input_label')}</FieldLabel>
                <Input
                  id="tp-dialog-password"
                  size="sm"
                  data-testid="tp-library-dialog-password"
                  className="font-mono text-xs"
                  placeholder={t('tp.password_placeholder')}
                  value={dialogPassword}
                  onChange={(e) => setDialogPassword(e.target.value)}
                />
                <p className="text-2xs text-muted-foreground">{t('tp.password_dialog_hint')}</p>
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                disabled={savingAction === 'create-dialog'}
                onClick={() => setNameDialogMode('none')}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="tp-library-dialog-submit"
                disabled={savingAction === 'create-dialog' || !dialogName.trim()}
              >
                {showSavingSpinner === 'create-dialog' && <Spinner data-icon="inline-start" />}
                {nameDialogMode === 'clone' ? t('common.clone') : t('common.create')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      {/* Unsaved Switch Confirm Dialog */}
      <AlertDialog
        open={Boolean(pendingSelectProfile)}
        onOpenChange={(open) => {
          if (!open) setPendingSelectProfile(null);
        }}
      >
        <AlertDialogContent data-testid="tp-unsaved-switch-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('tp.unsaved_switch_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('tp.unsaved_switch_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={() => setPendingSelectProfile(null)}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="tp-unsaved-switch-confirm"
              onClick={() => {
                const next = pendingSelectProfile;
                setPendingSelectProfile(null);
                if (next) commitSelectItem(next);
              }}
            >
              {t('tp.unsaved_switch_discard')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Rotate Password Confirm Dialog */}
      <AlertDialog
        open={rotatePasswordConfirmOpen}
        onOpenChange={(open) => {
          if (!open && savingAction !== 'rotate-password') {
            setRotatePasswordConfirmOpen(false);
          }
        }}
      >
        <AlertDialogContent data-testid="tp-rotate-password-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('tp.rotate_confirm_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('tp.rotate_confirm_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={savingAction === 'rotate-password'}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="tp-rotate-password-confirm-btn"
              disabled={savingAction === 'rotate-password'}
              onClick={(e) => {
                e.preventDefault();
                void handleRotatePassword();
              }}
            >
              {showSavingSpinner === 'rotate-password' && <Spinner data-icon="inline-start" />}
              {t('tp.rotate_confirm_action')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* Delete Confirm Dialog */}
      <AlertDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => {
          if (!open && !deleting) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent data-testid="tp-library-delete-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('tp.delete_dialog_title', { name: deleteTarget?.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('tp.delete_dialog_desc', {
                name: deleteTarget?.name || '',
                count: deleteTarget ? siteRefCountByProfileId.get(deleteTarget.id) || 0 : 0,
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="tp-library-delete-confirm"
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault();
                void handleConfirmDelete();
              }}
            >
              {showDeletingSpinner && <Spinner data-icon="inline-start" />}
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <ImportTrafficProfileModal
        open={importModalOpen}
        onOpenChange={setImportModalOpen}
        existingProfiles={profiles}
        lockedProfileIds={lockedProfileIds}
        allowOpenGenerator={Boolean(onOpenGenerator)}
        onImported={(result, opts) => handleProfilesImported(result, opts)}
      />
    </div>
  );
};
