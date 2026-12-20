import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  CodeIcon,
  Copy01Icon,
  Delete02Icon,
  Download01Icon,
  Key01Icon,
  PlusSignIcon,
  RefreshIcon,
  SlidersHorizontalIcon,
  Upload01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint } from '@/api';
import { EmptyState } from '@/components/empty/EmptyState';
import { FailedState } from '@/components/empty/FailedState';
import { copyText } from '@/lib/clipboard';
import { saveFileWithPicker } from '@/lib/saveFile';
import { TrafficProfileEditorFields } from '@/components/site-config/TrafficProfileEditorFields';
import { Alert, AlertDescription } from '@/components/ui/alert';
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
import { ScrollArea } from '@/components/ui/scroll-area';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { pushToast } from '@/components/ui/toast';
import { useDelayedAction, useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n, type I18nKey } from '@/lib/i18n';
import { validateJA3Input } from '@/lib/tlsFingerprint';
import {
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
} from '@/lib/trafficProfile';
import type { Site, TrafficProfile, TrafficProfilePreview, TrafficProfileProtocol } from '@/types';

type TrafficTaskCategory =
  | 'json-api'
  | 'form-submit'
  | 'file-upload'
  | 'light-probe'
  | 'raw-message'
  | 'ws-channel';

const TRAFFIC_TASK_CATEGORIES: TrafficTaskCategory[] = [
  'json-api',
  'form-submit',
  'file-upload',
  'light-probe',
  'raw-message',
  'ws-channel',
];

function getTrafficTaskCategory(profile: TrafficProfile): TrafficTaskCategory {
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
  'ws-channel': 'tp.task_ws_channel',
};

const CATEGORY_DESC_KEYS: Record<TrafficTaskCategory, I18nKey> = {
  'json-api': 'tp.task_json_api_desc',
  'form-submit': 'tp.task_form_submit_desc',
  'file-upload': 'tp.task_file_upload_desc',
  'light-probe': 'tp.task_light_probe_desc',
  'raw-message': 'tp.task_raw_message_desc',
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
  const [error, setError] = useState('');
  const [errorRaw, setErrorRaw] = useState<unknown>(null);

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

  // Delete confirm
  const [deleteTarget, setDeleteTarget] = useState<TrafficProfile | null>(null);
  const [deleting, setDeleting] = useState(false);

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
  const importInputRef = useRef<HTMLInputElement | null>(null);

  const selectedProfile = useMemo(
    () => profiles.find((p) => p.id === selectedId) || null,
    [profiles, selectedId]
  );

  const isCustomDirty = useMemo(() => {
    if (!selectedProfile || selectedProfile.builtin) return false;
    const origSerialized = serializeTrafficProfile(selectedProfile);
    return (
      editName !== selectedProfile.name ||
      editDesc !== (selectedProfile.description || '') ||
      rawJSON !== origSerialized
    );
  }, [selectedProfile, editName, editDesc, rawJSON]);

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
  const hasProfileJA3Error =
    (workingProfile?.tls_fingerprint || '').trim().toLowerCase() === 'custom' &&
    validateJA3Input(workingProfile?.tls_ja3 || '') !== null;
  const hasEditorValidationError = Boolean(jsonError) || rawHttpError || hasProfileJA3Error;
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
        profiles.filter((profile) => getTrafficTaskCategory(profile) === category)
      ),
    [visibleCategories, profiles]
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
    if (!selectedProfile && visibleProfiles.length > 0) {
      const first = visibleProfiles[0];
      setSelectedId(first.id);
      loadEditorFromProfile(first);
    }
  }, [selectedProfile, visibleProfiles, loadEditorFromProfile]);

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

  async function handleExportProfileJSON(profile: TrafficProfile) {
    const content = serializeTrafficProfile(profile);
    const slug = (profile.name || profile.id || 'traffic-profile')
      .toLowerCase()
      .replace(/[^a-z0-9._-]+/g, '-');
    try {
      const res = await saveFileWithPicker({
        filename: `${slug}.json`,
        content,
        encoding: 'utf8',
        contentType: 'application/json;charset=utf-8',
      });
      if (res.status === 'saved') {
        pushToast(t('tp.toast_exported', { name: profile.name }), 'success');
      }
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    }
  }

  async function handleImportProfileFile(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = '';
    if (!file) return;
    try {
      const text = await file.text();
      const parsed = parseTrafficProfileJSON(text);
      if (!parsed) throw new Error(t('tp.json_error_title'));
      const importName = parsed.name?.trim() || file.name.replace(/\.json$/i, '');
      const created = await api.createTrafficProfile({
        ...parsed,
        id: '',
        builtin: false,
        hash: '',
        name: importName,
      });
      pushToast(t('tp.toast_imported', { name: created.traffic_profile.name }), 'success');
      await loadProfiles(created.traffic_profile.id);
      if (onRefreshSites) await onRefreshSites();
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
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
      const updated = res.traffic_profile;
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
    if (!isCustomDirty || selectedProfile?.builtin) {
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
    if (!selectedProfile || !editPassword.trim()) return;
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
    if (!selectedProfile) return;
    setSavingAction('rotate-password');
    setError('');
    try {
      const res = await api.updateTrafficProfilePassword(selectedProfile.id, { rotate: true });
      const updated = res.traffic_profile;
      setProfiles((prev) => prev.map((item) => (item.id === updated.id ? updated : item)));
      applyPasswordUpdatePreservingDraft(updated);
      pushToast(t('tp.password_rotated', { name: updated.name }), 'success');
      if (onRefreshSites) await onRefreshSites();
    } catch (err) {
      setError(formatErrorHint(err));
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
    setDialogProtocol(categoryFilter === 'ws-channel' ? 'ws' : 'http');
    setDialogError('');
  }

  function openCloneDialog(source: TrafficProfile) {
    setNameDialogMode('clone');
    setCloneSource(source);
    setDialogName(suggestCloneName(source.name, locale));
    setDialogDesc(source.description || '');
    setDialogPassword('');
    setDialogProtocol(effectiveTrafficProtocol(source));
    setDialogError('');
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
    if (!deleteTarget || deleteTarget.builtin) return;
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
    const category = getTrafficTaskCategory(profile);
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
        data-testid={`traffic-profile-card-${profile.id}`}
        onClick={() => handleSelectItem(profile)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault();
            handleSelectItem(profile);
          }
        }}
        className={cn(
          'flex cursor-pointer flex-col gap-2 rounded-xl border p-3 text-start transition-colors',
          active
            ? 'border-primary bg-primary/5'
            : 'border-border/70 bg-card hover:border-border hover:bg-muted/30'
        )}
      >
        <div className="flex items-start justify-between gap-2">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <TruncatedTooltip
                focusable={false}
                className="text-xs font-semibold text-foreground"
                content={profile.name}
              >
                {profile.name}
              </TruncatedTooltip>
              <span className="text-[11px] text-muted-foreground">
                {t(categoryLabelKey(category))}
              </span>
              <span
                className={cn(
                  'text-[11px] font-medium',
                  profile.builtin ? 'text-muted-foreground' : 'text-primary'
                )}
              >
                {profile.builtin ? t('tp.builtin_badge') : t('tp.custom_badge')}
              </span>
            </div>
            {profile.description && (
              <TruncatedTooltip
                as="p"
                focusable={false}
                className="mt-1 text-[11px] text-muted-foreground"
                content={profile.description}
              >
                {profile.description}
              </TruncatedTooltip>
            )}
          </div>
          <span className="shrink-0 font-mono text-[10px] tabular-nums text-muted-foreground">
            {t('tp.library_ref_sites', { count: refCount })}
          </span>
        </div>

        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 font-mono text-[10px] text-muted-foreground">
          <span className="font-semibold text-foreground">{profile.request.method}</span>
          <span>
            {profile.request.carrier.type}/{profile.request.encoding} →{' '}
            {profile.response.carrier.type}/{profile.response.encoding}
          </span>
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-[10px] tabular-nums text-muted-foreground">
          <span>
            ↑ {formatTrafficByteLimit(reqMax)} · ↓ {formatTrafficByteLimit(respMax)}
          </span>
          {profile.hash && (
            <TooltipLabel content={profile.hash} touchBehavior="tap">
              <span
                tabIndex={0}
                className="rounded-sm outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
              >
                #{shortContractHash(profile.hash)}
              </span>
            </TooltipLabel>
          )}
        </div>
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-6" data-testid="traffic-profiles-view">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex items-center gap-2">
          <HugeiconsIcon
            icon={SlidersHorizontalIcon}
            strokeWidth={2}
            className="size-4 text-muted-foreground"
          />
          <h2 className="font-heading text-sm font-semibold text-foreground">
            <ZhHeadingText>{t('tp.library_title')}</ZhHeadingText>
          </h2>
          <span className="font-mono text-xs tabular-nums text-muted-foreground">
            ({profiles.length})
          </span>
        </div>

        <div className="flex items-center gap-2">
          <Button size="sm" variant="ghost" disabled={loading} onClick={() => void loadProfiles()}>
            <HugeiconsIcon
              icon={RefreshIcon}
              strokeWidth={2}
              data-icon="inline-start"
              className={cn(showRefreshSpin && 'animate-spin')}
            />
            {t('common.refresh')}
          </Button>
          <Button size="sm" data-testid="tp-library-new-btn" onClick={openCreateDialog}>
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
            {t('tp.library_new_btn')}
          </Button>
          <input
            ref={importInputRef}
            type="file"
            accept=".json,application/json"
            className="hidden"
            onChange={(e) => void handleImportProfileFile(e)}
          />
          <Button
            size="sm"
            variant="ghost"
            data-testid="tp-library-import-btn"
            onClick={() => importInputRef.current?.click()}
          >
            <HugeiconsIcon icon={Upload01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('tp.import_json')}
          </Button>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <label
          htmlFor="tp-task-filter-select"
          className="text-xs font-medium text-muted-foreground"
        >
          {t('tp.task_filter_label')}
        </label>
        <NativeSelect
          id="tp-task-filter-select"
          size="sm"
          className="w-56"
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

      {error && !(classifiedError && profiles.length === 0) && (
        <Alert variant="destructive">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {loading && profiles.length === 0 ? (
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-12" data-testid="tp-loading-skeleton">
          <div className="flex flex-col gap-3 lg:col-span-5">
            {[0, 1, 2, 3].map((idx) => (
              <Skeleton key={idx} className="h-24 w-full rounded-xl" />
            ))}
          </div>
          <div className="flex min-w-0 flex-col gap-4 lg:col-span-7">
            <div className="flex items-center justify-between gap-3 border-b border-border/60 pb-3">
              <Skeleton className="h-6 w-48" />
              <Skeleton className="h-6 w-36" />
            </div>
            <Skeleton className="h-32 w-full rounded-2xl" />
            <Skeleton className="h-48 w-full rounded-xl" />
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
        <div className="grid grid-cols-1 gap-6 lg:grid-cols-12">
          {/* Left Library List */}
          <div className="flex flex-col gap-6 lg:col-span-5">
            {visibleCategories.map((category) => {
              const categoryProfiles = profiles.filter(
                (profile) => getTrafficTaskCategory(profile) === category
              );
              if (categoryProfiles.length === 0) return null;
              return (
                <section
                  key={category}
                  className="flex flex-col gap-2"
                  data-testid={`tp-task-section-${category}`}
                >
                  <h3 className="text-xs font-semibold text-foreground">
                    <ZhHeadingText>{t(categoryLabelKey(category))}</ZhHeadingText>
                  </h3>
                  <div className="flex flex-col gap-3">
                    {categoryProfiles.map(renderProfileCard)}
                  </div>
                </section>
              );
            })}
            {visibleProfiles.length === 0 && (
              <EmptyState
                size="page"
                announce
                icon={{ name: 'search', tone: 'accent' }}
                title={t('tp.task_empty_category')}
                description={t('empty.tp_category_desc')}
                actions={
                  categoryFilter !== 'all'
                    ? [
                        {
                          label: t('empty.tp_show_all'),
                          onClick: () => setCategoryFilter('all'),
                          variant: 'secondary',
                        },
                      ]
                    : undefined
                }
              />
            )}
          </div>

          {/* Right Detail / Editor Panel */}
          <div className="flex min-w-0 flex-col gap-4 lg:col-span-7">
            {!selectedProfile ? (
              <EmptyState
                size="page"
                icon={{ name: 'puzzle', tone: 'neutral' }}
                title={t('tp.library_select_hint')}
              />
            ) : (
              <>
                <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border/60 pb-3">
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <TruncatedTooltip
                        as="h3"
                        className="font-heading text-sm font-semibold text-foreground"
                        content={selectedProfile.name}
                      >
                        {selectedProfile.name}
                      </TruncatedTooltip>
                      <span
                        className={cn(
                          'text-[11px] font-medium',
                          selectedProfile.builtin ? 'text-muted-foreground' : 'text-primary'
                        )}
                      >
                        {selectedProfile.builtin ? t('tp.builtin_badge') : t('tp.custom_badge')}
                      </span>
                      {selectedProfile.hash && (
                        <TooltipLabel content={selectedProfile.hash} touchBehavior="tap">
                          <span
                            tabIndex={0}
                            className="rounded-sm font-mono text-[11px] text-muted-foreground outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                          >
                            {t('tp.script_hash_label')} {shortContractHash(selectedProfile.hash)}
                          </span>
                        </TooltipLabel>
                      )}
                    </div>
                    {selectedProfile.builtin && (
                      <p className="mt-1 text-[11px] text-muted-foreground">
                        {t('tp.library_readonly_notice')}
                      </p>
                    )}
                  </div>

                  <div className="flex flex-wrap items-center gap-2">
                    {onOpenGenerator && (
                      <Button
                        size="xs"
                        variant="outline"
                        data-testid="tp-open-generator-btn"
                        onClick={() => onOpenGenerator(selectedProfile.id)}
                      >
                        <HugeiconsIcon icon={CodeIcon} strokeWidth={2} data-icon="inline-start" />
                        {t('tp.open_generator')}
                      </Button>
                    )}
                    <Button
                      size="xs"
                      variant={selectedProfile.builtin ? 'default' : 'ghost'}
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
                    <Button
                      size="xs"
                      variant="ghost"
                      data-testid="tp-library-clone-btn"
                      onClick={() => openCloneDialog(parsedEditingProfile || selectedProfile)}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('common.clone')}
                    </Button>
                    <Button
                      size="xs"
                      variant="ghost"
                      data-testid="tp-library-export-btn"
                      onClick={() =>
                        void handleExportProfileJSON(parsedEditingProfile || selectedProfile)
                      }
                    >
                      <HugeiconsIcon
                        icon={Download01Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                      {t('tp.export_json')}
                    </Button>

                    {!selectedProfile.builtin && (
                      <>
                        <Button
                          size="xs"
                          data-testid="tp-library-save-btn"
                          disabled={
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
                        <Button
                          size="xs"
                          variant="destructive-ghost"
                          data-testid="tp-library-delete-btn"
                          disabled={deleting}
                          onClick={() => setDeleteTarget(selectedProfile)}
                        >
                          <HugeiconsIcon
                            icon={Delete02Icon}
                            strokeWidth={2}
                            data-icon="inline-start"
                          />
                          {t('common.delete')}
                        </Button>
                      </>
                    )}
                  </div>
                </div>

                <section
                  className="flex flex-col gap-3 rounded-xl border border-border bg-card p-4"
                  data-testid="tp-password-card"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <HugeiconsIcon
                        icon={Key01Icon}
                        strokeWidth={2}
                        className="size-4 text-primary"
                      />
                      <h4 className="text-xs font-semibold text-foreground">
                        {t('tp.password_title')}
                      </h4>
                    </div>
                    <div className="flex items-center gap-2">
                      <Button
                        type="button"
                        size="xs"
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
                        size="xs"
                        variant="outline"
                        data-testid="tp-rotate-password-btn"
                        disabled={savingAction !== 'none'}
                        onClick={() => void handleRotatePassword()}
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
                  </div>
                  <p className="text-[11px] text-muted-foreground">{t('tp.password_desc')}</p>
                  <div className="flex flex-wrap items-end gap-2">
                    <Field className="min-w-0 flex-1">
                      <FieldLabel htmlFor="tp-password-input">
                        {t('tp.password_input_label')}
                      </FieldLabel>
                      <Input
                        id="tp-password-input"
                        data-testid="tp-password-input"
                        className="font-mono text-xs"
                        value={editPassword}
                        placeholder={t('tp.password_placeholder')}
                        onChange={(e) => setEditPassword(e.target.value)}
                      />
                    </Field>
                    <Button
                      type="button"
                      size="sm"
                      data-testid="tp-save-password-btn"
                      disabled={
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
                  </div>
                  {selectedProfile.psk_hex && (
                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-2">
                      <span className="text-[11px] text-muted-foreground">
                        {t('tp.password_derived_psk')}
                      </span>
                      <div className="flex min-w-0 items-center gap-2">
                        <code
                          data-testid="tp-derived-psk"
                          className="truncate font-mono text-[11px] text-foreground select-text"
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
                                  t('common.copied_item', { label: t('tp.password_derived_psk') }),
                                  'success'
                                );
                              }
                            });
                          }}
                        >
                          <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} className="size-3.5" />
                        </Button>
                      </div>
                    </div>
                  )}
                </section>

                {!selectedProfile.builtin && (
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <Field>
                      <FieldLabel htmlFor="tp-lib-name">{t('tp.profile_name')}</FieldLabel>
                      <Input
                        id="tp-lib-name"
                        size="sm"
                        data-testid="tp-library-edit-name"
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
                        value={editDesc}
                        onChange={(e) => setEditDesc(e.target.value)}
                      />
                    </Field>
                  </div>
                )}

                {workingProfile && workingCategory && (
                  <div
                    className="flex flex-col gap-4 border-b border-border/60 pb-4"
                    data-testid="tp-task-guidance"
                  >
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="text-[10px] font-semibold uppercase tracking-wide text-muted-foreground">
                            {t('tp.task_scenario_label')}
                          </span>
                          <span className="text-[11px] font-medium text-primary">
                            {t(categoryLabelKey(workingCategory))}
                          </span>
                        </div>
                        <p className="mt-1 text-xs leading-relaxed text-foreground">
                          {t(categoryDescriptionKey(workingCategory))}
                        </p>
                      </div>
                      <span className="font-mono text-[10px] text-muted-foreground">
                        {workingProfile.request.method} · {workingProfile.request.carrier.type} ·{' '}
                        {workingProfile.request.encoding}
                      </span>
                    </div>

                    <div className="grid grid-cols-1 gap-4 sm:grid-cols-3">
                      <section className="min-w-0">
                        <h4 className="text-xs font-medium text-foreground">
                          {t('tp.task_limits_label')}
                        </h4>
                        <PropertyList className="mt-2">
                          <PropertyItem
                            label={t('tp.payload_limit_label')}
                            stacked
                            valueClassName="font-mono text-[11px] tabular-nums"
                          >
                            {isNonBodyCarrier(workingProfile.request.carrier.type)
                              ? '4\u00A0KiB'
                              : '5\u00A0MiB'}
                          </PropertyItem>
                          <PropertyItem
                            label={t('tp.encoded_limit_label')}
                            stacked
                            valueClassName="text-[11px] leading-relaxed"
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
                        <h4 className="text-xs font-medium text-foreground">
                          {t('tp.task_deploy_label')}
                        </h4>
                        <p className="mt-2 text-[11px] leading-relaxed text-pretty text-muted-foreground">
                          {isNonBodyCarrier(workingProfile.request.carrier.type)
                            ? t('tp.task_deploy_non_body')
                            : t('tp.task_deploy_body')}
                        </p>
                      </section>
                      <section className="min-w-0">
                        <h4 className="text-xs font-medium text-foreground">
                          {t('tp.task_compatibility_label')}
                        </h4>
                        <ul className="mt-2 flex flex-col gap-1 text-[11px]">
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

                    <div className="flex flex-col gap-1">
                      <div className="text-[10px] font-semibold text-foreground">
                        {t('tp.task_check_label')}
                      </div>
                      <div className="flex flex-wrap items-center gap-4 text-[11px] text-muted-foreground">
                        <span
                          className={cn(
                            'flex items-center gap-2',
                            workingProfile.request.match?.length
                              ? 'text-status-ok'
                              : 'text-status-warn'
                          )}
                        >
                          <span className="size-1.5 rounded-full bg-current" />
                          {workingProfile.request.match?.length
                            ? t('tp.task_check_gate_ok')
                            : t('tp.task_check_gate_missing')}
                        </span>
                        <span
                          className={cn(
                            'flex items-center gap-2',
                            workingProfile.request.method === 'GET' ||
                              workingProfile.request.content_type
                              ? 'text-status-ok'
                              : 'text-status-warn'
                          )}
                        >
                          <span className="size-1.5 rounded-full bg-current" />
                          {workingProfile.request.method === 'GET' ||
                          workingProfile.request.content_type
                            ? t('tp.task_check_content_ok')
                            : t('tp.task_check_content_missing')}
                        </span>
                      </div>
                    </div>

                    <Field>
                      <FieldLabel htmlFor="tp-preview-sample">
                        {t('tp.preview_sample_label')}
                      </FieldLabel>
                      <Input
                        id="tp-preview-sample"
                        size="sm"
                        data-testid="tp-preview-sample"
                        value={previewSample}
                        onChange={(event) => {
                          setPreviewSample(event.target.value);
                          setPreview(null);
                        }}
                        placeholder={t('tp.preview_sample_placeholder')}
                      />
                    </Field>

                    {(() => {
                      const linkedSites = sites.filter(
                        (site) => getSiteCompatibility(site, workingProfile) !== 'unbound'
                      );
                      const displayedSites = showAllSites ? sites : linkedSites;
                      return (
                        <div className="border-t border-border/60 pt-2">
                          <div className="mb-1 flex items-center justify-between gap-2">
                            <span className="text-[10px] font-semibold text-foreground">
                              {t('tp.task_sites_label')}
                            </span>
                            {sites.length > linkedSites.length &&
                              (showAllSites || linkedSites.length > 0) && (
                                <button
                                  type="button"
                                  className="cursor-pointer text-[10px] text-primary hover:underline"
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
                                    className="flex items-center justify-between gap-2 text-[11px]"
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
                                        `tp.task_compatibility_${state}` as Parameters<typeof t>[0]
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

                <TrafficProfileEditorFields
                  profile={parsedEditingProfile || selectedProfile}
                  rawJSON={rawJSON}
                  jsonError={jsonError}
                  mode={editMode}
                  readOnly={selectedProfile.builtin}
                  preview={preview}
                  onChangeMode={setEditMode}
                  onChangeProfile={handleChangeStructuredProfile}
                  onChangeRawJSON={handleChangeRawJSON}
                  onResetToLastValidJSON={handleResetJSON}
                  onRequestPreview={handlePreview}
                  onRequestClone={() => openCloneDialog(parsedEditingProfile || selectedProfile)}
                  onRawHttpValidityChange={setRawHttpError}
                />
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
        <DialogContent className="sm:max-w-md" data-testid="tp-library-name-dialog">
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
                  id="tp-dialog-name"
                  size="sm"
                  data-testid="tp-library-dialog-name"
                  autoFocus
                  value={dialogName}
                  onChange={(e) => setDialogName(e.target.value)}
                  required
                />
              </Field>
              {nameDialogMode === 'create' && (
                <Field>
                  <FieldLabel id="tp-dialog-protocol-label">{t('tp.protocol_label')}</FieldLabel>
                  <SegmentedControl
                    size="xs"
                    aria-labelledby="tp-dialog-protocol-label"
                    data-testid="tp-library-dialog-protocol"
                    value={dialogProtocol}
                    onValueChange={(next) => setDialogProtocol(next === 'ws' ? 'ws' : 'http')}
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
                  data-testid="tp-library-dialog-password"
                  className="font-mono text-xs"
                  placeholder={t('tp.password_placeholder')}
                  value={dialogPassword}
                  onChange={(e) => setDialogPassword(e.target.value)}
                />
                <p className="text-[11px] text-muted-foreground">{t('tp.password_dialog_hint')}</p>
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
    </div>
  );
};
