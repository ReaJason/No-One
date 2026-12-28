import React, { useEffect, useMemo, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  ArrowDataTransferHorizontalIcon,
  ArrowUpRight01Icon,
  ComputerIcon,
  Copy01Icon,
  Download01Icon,
  GithubIcon,
  Globe02Icon,
  HardDriveIcon,
  InformationCircleIcon,
  Moon02Icon,
  PaintBoardIcon,
  PlusSignIcon,
  Radar01Icon,
  RefreshIcon,
  Settings01Icon,
  Sun03Icon,
  Tag01Icon,
} from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import {
  api,
  classifyError,
  formatErrorInline,
  formatErrorMessage,
  type SessionSource,
} from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { OpsecSettingsPane } from '@/components/settings/OpsecSettingsPane';
import { ProcessTagRulesPane } from '@/components/settings/ProcessTagRulesPane';
import { ProxyPresetsPane } from '@/components/settings/ProxyPresetsPane';
import { RiskPortPresetsSettings } from '@/components/settings/RiskPortPresetsSettings';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Field, FieldError, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Progress } from '@/components/ui/progress';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  SegmentedControl,
  SegmentedControlItem,
  SegmentedToggleGroup,
  SegmentedToggleItem,
} from '@/components/ui/segmented-control';
import { RangeSlider } from '@/components/ui/slider';
import { Spinner } from '@/components/ui/spinner';
import { Switch } from '@/components/ui/switch';
import { pushToast } from '@/components/ui/toast';
import { ToolPageHeader } from '@/components/ui/tool-page-header';
import { TooltipGroup, TooltipLabel } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import {
  ACCENT_OPTIONS,
  CUSTOM_COLOR_PALETTE,
  INTERFACE_FONT_DEFAULT,
  INTERFACE_FONT_SYSTEM,
  LOG_FONT_SIZE_MAX,
  LOG_FONT_SIZE_MIN,
  MONO_FONT_DEFAULT,
  PALETTE_COLUMNS,
  TEXT_SIZES,
  getAvailableInterfaceFonts,
  getAvailableMonoFonts,
  isCustomAccent,
  isDefaultAppearanceSettings,
  normalizeTextSize,
  parseHexColor,
  resolveAccentPreviewHex,
  resolveAvailableFont,
  type AccentColorId,
  type AccentPresetId,
  type AppearanceSettings,
  type CustomHexColor,
} from '@/lib/appearanceSettings';
import { copyText } from '@/lib/clipboard';
import {
  applyServerUpdateStatus,
  isUpdatePhaseBusy,
  restartAppUpdate,
  startAppUpdateDownload,
  useAppUpdate,
} from '@/lib/appUpdateStore';
import { useI18n, type I18nKey } from '@/lib/i18n';
import type { SettingsTab } from '@/lib/settingsTabs';
import { formatRelativeTime } from '@/lib/time';
import { exportWorkspaceDatabase } from '@/lib/workspaceExport';
import {
  CHUNK_MAX_RETRIES_PRESETS,
  CHUNK_SIZE_PRESETS_KIB,
  DEFAULT_TRANSFER_SETTINGS,
  MAX_CHUNK_MAX_RETRIES,
  MAX_CHUNK_SIZE_KIB,
  MIN_CHUNK_MAX_RETRIES,
  MIN_CHUNK_SIZE_KIB,
  TRANSFER_SETTINGS_STORAGE_KEY,
  clampChunkMaxRetries,
  clampChunkSizeKiB,
  effectiveChecksumAlgorithm,
  formatChunkSize,
  loadTransferSettings,
  saveTransferSettings,
} from '@/lib/transferSettings';
import { postSyncMessage, type ThemeMode } from '@/lib/windowSync';
import type {
  FileTransferSettings,
  JavaGenStatus,
  UpdateChannel,
  UpdateStatus,
  WorkspaceInfo,
} from '@/types';

const GITHUB_REPO_URL = 'https://github.com/ReaJason/No-One';
const GITHUB_ISSUES_URL = 'https://github.com/ReaJason/No-One/issues';

const JAVAGEN_SOURCE_LABEL_KEYS: Record<string, I18nKey> = {
  bundled: 'settings.javagen_source_bundled',
  custom: 'settings.javagen_source_custom',
  java_home: 'settings.javagen_source_java_home',
  path: 'settings.javagen_source_path',
  system: 'settings.javagen_source_system',
};

const ACCENT_LABEL_KEYS: Record<AccentPresetId, I18nKey> = {
  blue: 'settings.accent_blue',
  purple: 'settings.accent_purple',
  orange: 'settings.accent_orange',
  teal: 'settings.accent_teal',
  pink: 'settings.accent_pink',
  green: 'settings.accent_green',
};

interface Props {
  themeMode: ThemeMode;
  resolvedDark: boolean;
  onChangeTheme: (mode: ThemeMode) => void;
  appearance: AppearanceSettings;
  onUpdateAppearance: (patch: Partial<AppearanceSettings>) => void;
  onResetAppearance: () => void;
  workspace: WorkspaceInfo | null;
  sessionSource: SessionSource;
  onRefreshWorkspace?: () => Promise<void>;
  activeTab: SettingsTab;
  onChangeTab: (tab: SettingsTab) => void;
}

function SettingRow({
  title,
  description,
  control,
  id,
  border = false,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  control: React.ReactNode;
  id?: string;
  border?: boolean;
}) {
  return (
    <div
      className={cn(
        'grid grid-cols-1 items-center gap-x-6 gap-y-2 sm:grid-cols-[minmax(0,1fr)_auto]',
        border && 'border-b border-border/70 pb-4'
      )}
    >
      <div className="flex min-w-0 flex-col gap-1">
        <div id={id} className="text-1xs font-medium text-foreground">
          {title}
        </div>
        {description && (
          <p className="text-xs leading-relaxed font-prose text-muted-foreground">{description}</p>
        )}
      </div>
      <div className="flex shrink-0 items-center sm:col-start-2 sm:row-span-2 sm:justify-self-end">
        {control}
      </div>
    </div>
  );
}

function RangeSliderControl({
  value,
  min,
  max,
  step = 1,
  displayValue,
  ariaLabel,
  ariaLabelledBy,
  testId,
  valueTestId,
  onChange,
}: {
  value: number;
  min: number;
  max: number;
  step?: number;
  displayValue: string;
  ariaLabel: string;
  ariaLabelledBy?: string;
  testId: string;
  valueTestId?: string;
  onChange: (next: number) => void;
}) {
  const pct = max > min ? Math.min(100, Math.max(0, ((value - min) / (max - min)) * 100)) : 0;

  return (
    <div className="flex shrink-0 items-center gap-3">
      <RangeSlider
        min={min}
        max={max}
        step={step}
        value={value}
        aria-label={ariaLabel}
        aria-labelledby={ariaLabelledBy}
        data-testid={testId}
        wrapperClassName="w-36"
        style={{ '--range-fill': `${pct}%` } as React.CSSProperties}
        onChange={(e) => {
          const parsed = Number(e.target.value);
          if (Number.isFinite(parsed)) {
            onChange(parsed);
          }
        }}
      />
      <span
        data-testid={valueTestId}
        className="w-12 shrink-0 text-right font-mono text-xs font-semibold tabular-nums text-foreground"
      >
        {displayValue}
      </span>
    </div>
  );
}

function CustomAccentPicker({
  value,
  onSelect,
  triggerButtonRef,
  onRadioKeyDown,
}: {
  value: AccentColorId;
  onSelect: (hex: CustomHexColor) => void;
  triggerButtonRef?: (el: HTMLButtonElement | null) => void;
  onRadioKeyDown?: (e: React.KeyboardEvent<HTMLButtonElement>) => void;
}) {
  const { t } = useI18n();
  const customSelected = isCustomAccent(value);
  const currentHex = customSelected ? value : '';
  const [open, setOpen] = useState(false);
  const [hexDraft, setHexDraft] = useState<string>(currentHex || '#');
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const dotRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const inputRef = useRef<HTMLInputElement | null>(null);

  const parsedDraft = parseHexColor(hexDraft);
  const draftInvalid = hexDraft.trim().length > 1 && parsedDraft === null;

  function commitColor(hex: CustomHexColor) {
    onSelect(hex);
    setOpen(false);
    triggerRef.current?.focus();
  }

  function handleDotKeyDown(index: number, e: React.KeyboardEvent<HTMLButtonElement>) {
    let nextIdx: number | null = null;
    if (e.key === 'ArrowLeft') nextIdx = index - 1;
    else if (e.key === 'ArrowRight') nextIdx = index + 1;
    else if (e.key === 'ArrowUp') nextIdx = index - PALETTE_COLUMNS;
    else if (e.key === 'ArrowDown') nextIdx = index + PALETTE_COLUMNS;
    if (nextIdx === null) return;
    e.preventDefault();
    if (nextIdx >= 0 && nextIdx < CUSTOM_COLOR_PALETTE.length) {
      dotRefs.current[nextIdx]?.focus();
    } else if (nextIdx >= CUSTOM_COLOR_PALETTE.length) {
      inputRef.current?.focus();
    }
  }

  return (
    <Popover
      open={open}
      onOpenChange={(nextOpen) => {
        setOpen(nextOpen);
        if (nextOpen) {
          setHexDraft(currentHex || '#');
        }
      }}
    >
      <TooltipLabel
        content={
          customSelected
            ? `${t('settings.accent_custom')} (${currentHex.toUpperCase()})`
            : t('settings.accent_custom')
        }
        side="top"
        shouldOpen={() => !open}
      >
        <PopoverTrigger
          render={
            <button
              ref={(el) => {
                triggerRef.current = el;
                triggerButtonRef?.(el);
              }}
              type="button"
              aria-pressed={customSelected}
              aria-label={t('settings.accent_custom')}
              data-testid="accent-option-custom"
              style={customSelected ? { backgroundColor: currentHex } : undefined}
              onKeyDown={(e) => {
                if (!open) {
                  onRadioKeyDown?.(e);
                }
              }}
              className={cn(
                'inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded-full transition-transform outline-none hover:scale-105 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background',
                customSelected
                  ? 'border-0 shadow-[0_0_0_2px_var(--background),0_0_0_4px_var(--foreground)]'
                  : 'border border-dashed border-muted-foreground/55 bg-transparent text-muted-foreground hover:border-foreground hover:text-foreground'
              )}
            />
          }
        >
          {!customSelected && (
            <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2.2} className="size-3" />
          )}
        </PopoverTrigger>
      </TooltipLabel>

      <PopoverContent
        align="end"
        side="bottom"
        sideOffset={4}
        size="sm"
        role="dialog"
        aria-label={t('settings.accent_custom')}
        data-testid="accent-color-popover"
        className="w-auto max-w-[calc(100vw-2rem)] p-0"
      >
        <ScrollArea
          orientation="horizontal"
          variant="compact"
          viewportClassName="flex flex-col gap-2 p-3"
        >
          <div className="grid grid-cols-[repeat(13,20px)] gap-1">
            {CUSTOM_COLOR_PALETTE.map((hex, idx) => {
              const selected = currentHex === hex;
              return (
                <button
                  key={hex}
                  ref={(el) => {
                    dotRefs.current[idx] = el;
                  }}
                  type="button"
                  title={hex.toUpperCase()}
                  aria-label={hex.toUpperCase()}
                  aria-pressed={selected}
                  data-testid={`accent-palette-${hex.slice(1)}`}
                  style={{ backgroundColor: hex }}
                  onClick={() => commitColor(hex)}
                  onKeyDown={(e) => handleDotKeyDown(idx, e)}
                  className={cn(
                    'size-5 cursor-pointer rounded-full border-0 transition-transform outline-none hover:scale-110 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-1 focus-visible:ring-offset-popover',
                    selected
                      ? 'shadow-[0_0_0_2px_var(--popover),0_0_0_3.5px_var(--foreground)]'
                      : 'shadow-[inset_0_0_0_1px_color-mix(in_oklab,var(--foreground)_14%,transparent)]'
                  )}
                />
              );
            })}
          </div>

          <div className="flex items-center gap-2 pt-1">
            <span
              aria-hidden="true"
              style={{ backgroundColor: parsedDraft ?? 'transparent' }}
              className={cn(
                'size-4 shrink-0 rounded-full border',
                parsedDraft ? 'border-foreground/15' : 'border-dashed border-muted-foreground/50'
              )}
            />
            <Input
              ref={inputRef}
              size="sm"
              type="text"
              spellCheck={false}
              maxLength={7}
              value={hexDraft}
              aria-label={t('settings.accent_hex_aria')}
              aria-invalid={draftInvalid}
              placeholder="#4f46e5"
              data-testid="accent-custom-hex-input"
              className={cn(
                'flex-1 font-mono text-xs uppercase',
                draftInvalid && 'border-destructive focus-visible:ring-destructive/40'
              )}
              onChange={(e) => setHexDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && parsedDraft) {
                  e.preventDefault();
                  commitColor(parsedDraft);
                }
              }}
            />
            <Button
              type="button"
              size="sm"
              data-testid="accent-custom-apply-btn"
              disabled={!parsedDraft}
              onClick={() => {
                if (parsedDraft) commitColor(parsedDraft);
              }}
            >
              {t('settings.accent_apply')}
            </Button>
          </div>
        </ScrollArea>
      </PopoverContent>
    </Popover>
  );
}

function MiniThemePreview({ dark, accent }: { dark: boolean; accent: AccentColorId }) {
  const accentColor = resolveAccentPreviewHex(accent, dark);
  const colors = dark
    ? {
        bg: '#16181d',
        side: '#1d2027',
        line: '#2e333e',
        bar: '#687182',
        text: '#9aa3b2',
        accent: accentColor,
        ok: '#3fb68b',
        warn: '#f0b429',
      }
    : {
        bg: '#ffffff',
        side: '#f4f5f8',
        line: '#e2e5ec',
        bar: '#9aa2b1',
        text: '#5c6473',
        accent: accentColor,
        ok: '#16a34a',
        warn: '#d97706',
      };

  const rowWidths = [40, 32, 44, 28];
  const badgeWidths = [18, 22, 14, 20];
  const badgeColors = [colors.ok, colors.ok, colors.warn, colors.ok];
  const sideWidths = [22, 17, 23, 15];

  return (
    <svg viewBox="0 0 132 74" className="block h-auto w-full" aria-hidden="true">
      <rect x="0.5" y="0.5" width="131" height="73" rx="6" fill={colors.bg} stroke={colors.line} />
      <path d="M6.5 0.5h32v73h-32a6 6 0 0 1-6-6v-61a6 6 0 0 1 6-6z" fill={colors.side} />
      <line x1="38.5" y1="0.5" x2="38.5" y2="73.5" stroke={colors.line} strokeWidth="0.8" />
      <circle cx="7" cy="7" r="1.6" fill={colors.bar} />
      <circle cx="12" cy="7" r="1.6" fill={colors.bar} />
      <circle cx="17" cy="7" r="1.6" fill={colors.bar} />
      {sideWidths.map((w, idx) => (
        <rect
          key={idx}
          x="7"
          y={18 + idx * 9}
          width={w}
          height="3"
          rx="1.5"
          fill={idx === 0 ? colors.accent : colors.bar}
        />
      ))}
      <rect x="44" y="30.5" width="82" height="9" rx="2" fill={colors.accent} fillOpacity="0.14" />
      {rowWidths.map((w, idx) => (
        <g key={idx}>
          <rect
            x="48"
            y={22 + idx * 11}
            width={w}
            height="3"
            rx="1.5"
            fill={idx === 1 ? colors.accent : colors.text}
          />
          <rect
            x="96"
            y={22 + idx * 11}
            width={badgeWidths[idx]}
            height="3"
            rx="1.5"
            fill={badgeColors[idx]}
          />
        </g>
      ))}
      <rect x="106" y="61" width="20" height="6" rx="2" fill={colors.accent} />
    </svg>
  );
}

function NoOneBrandMark() {
  return (
    <div
      aria-hidden="true"
      className="flex size-14 shrink-0 items-center justify-center rounded-xl border border-border bg-card shadow-xs"
    >
      <svg viewBox="0 0 48 48" className="size-9">
        <rect
          x="6"
          y="6"
          width="36"
          height="36"
          rx="10"
          fill="currentColor"
          className="text-primary/12"
        />
        <path
          d="M16 32V16l16 16V16"
          fill="none"
          stroke="currentColor"
          strokeWidth="3.2"
          strokeLinecap="round"
          strokeLinejoin="round"
          className="text-primary"
        />
        <circle cx="32" cy="16" r="2.2" fill="currentColor" className="text-status-ok" />
      </svg>
    </div>
  );
}

function WorkspacePathRow({
  label,
  value,
  testId,
  onCopy,
}: {
  label: string;
  value: string;
  testId?: string;
  onCopy: () => void;
}) {
  const { t } = useI18n();
  return (
    <SettingRow
      title={label}
      description={
        <span
          className="font-mono text-xs wrap-anywhere text-foreground select-text"
          data-testid={testId}
        >
          {value}
        </span>
      }
      control={
        <TooltipLabel content={t('common.copy')}>
          <Button
            type="button"
            variant="outline"
            size="xs"
            aria-label={`${t('common.copy')} ${label}`}
            onClick={onCopy}
          >
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('common.copy')}
          </Button>
        </TooltipLabel>
      }
    />
  );
}

export const SettingsView: React.FC<Props> = ({
  themeMode,
  resolvedDark,
  onChangeTheme,
  appearance,
  onUpdateAppearance,
  onResetAppearance,
  workspace,
  sessionSource,
  onRefreshWorkspace,
  activeTab,
  onChangeTab,
}) => {
  const { t, locale, localePreference, setLocale } = useI18n();
  const [transferSettings, setTransferSettings] =
    useState<FileTransferSettings>(loadTransferSettings);
  const [exportingDb, setExportingDb] = useState(false);
  const showExportSpinner = useDelayedLoading(exportingDb);
  const [javagenStatus, setJavagenStatus] = useState<JavaGenStatus | null>(null);
  const [javaPathDraft, setJavaPathDraft] = useState('');
  const [savingJavaPath, setSavingJavaPath] = useState(false);
  const [javaPathError, setJavaPathError] = useState('');
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [savingUpdateSettings, setSavingUpdateSettings] = useState(false);
  const [checkingUpdates, setCheckingUpdates] = useState(false);
  const [installingUpdate, setInstallingUpdate] = useState(false);
  const [updateError, setUpdateError] = useState('');
  const appUpdate = useAppUpdate();
  const appUpdateBusy = isUpdatePhaseBusy(appUpdate.phase);
  const bodyRef = useRef<HTMLDivElement | null>(null);
  const accentRadioRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const settingsTabRefs = useRef<Array<HTMLButtonElement | null>>([]);

  function handleAccentRadioKeyDown(index: number, e: React.KeyboardEvent<HTMLButtonElement>) {
    const total = ACCENT_OPTIONS.length + 1;
    let nextIndex: number | null = null;
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown') nextIndex = (index + 1) % total;
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') nextIndex = (index - 1 + total) % total;
    else if (e.key === 'Home') nextIndex = 0;
    else if (e.key === 'End') nextIndex = total - 1;
    if (nextIndex === null) return;
    e.preventDefault();
    accentRadioRefs.current[nextIndex]?.focus();
    if (nextIndex < ACCENT_OPTIONS.length) {
      onUpdateAppearance({ accent: ACCENT_OPTIONS[nextIndex].id });
    }
  }

  useEffect(() => {
    if (bodyRef.current) {
      bodyRef.current.scrollTop = 0;
    }
  }, [activeTab]);

  useEffect(() => {
    if (activeTab !== 'workspace') return;
    let active = true;
    setJavaPathError('');
    void api
      .javagenStatus()
      .then((status) => {
        if (!active) return;
        setJavagenStatus(status);
        setJavaPathDraft(status.configured_java_path ?? '');
      })
      .catch((err) => {
        if (!active) return;
        setJavaPathError(formatErrorMessage(classifyError(err, locale), locale));
      });
    return () => {
      active = false;
    };
  }, [activeTab, locale]);

  useEffect(() => {
    if (activeTab !== 'about') return;
    let active = true;
    setUpdateError('');
    void api
      .getUpdateStatus()
      .then((status) => {
        if (!active) return;
        setUpdateStatus(status);
        applyServerUpdateStatus(status);
      })
      .catch((err) => {
        if (!active) return;
        setUpdateError(formatErrorMessage(classifyError(err, locale), locale));
      });
    return () => {
      active = false;
    };
  }, [activeTab, locale]);

  useEffect(() => {
    if (appUpdate.serverStatus) {
      setUpdateStatus(appUpdate.serverStatus);
    }
  }, [appUpdate.serverStatus]);

  useEffect(() => {
    const onStorage = (ev: StorageEvent) => {
      if (ev.key === TRANSFER_SETTINGS_STORAGE_KEY) {
        setTransferSettings(loadTransferSettings());
      }
    };
    window.addEventListener('storage', onStorage);
    return () => window.removeEventListener('storage', onStorage);
  }, []);

  function updateTransferSettings(patch: Partial<FileTransferSettings>) {
    setTransferSettings((prev) => {
      const next: FileTransferSettings = {
        ...prev,
        ...patch,
        chunkSizeKiB:
          patch.chunkSizeKiB !== undefined
            ? clampChunkSizeKiB(patch.chunkSizeKiB)
            : prev.chunkSizeKiB,
        chunkMaxRetries:
          patch.chunkMaxRetries !== undefined
            ? clampChunkMaxRetries(patch.chunkMaxRetries)
            : prev.chunkMaxRetries,
      };
      saveTransferSettings(next);
      return next;
    });
  }

  function resetTransferSettings() {
    const next = { ...DEFAULT_TRANSFER_SETTINGS };
    saveTransferSettings(next);
    setTransferSettings(next);
    pushToast(t('settings.transfers_reset_toast'), 'info');
  }

  async function handleCopyPath(label: string, value: string) {
    if (await copyText(value)) {
      pushToast(t('common.copied_item', { label }), 'success');
    }
  }

  async function handleExportDb() {
    setExportingDb(true);
    try {
      await exportWorkspaceDatabase(t, onRefreshWorkspace);
    } finally {
      setExportingDb(false);
    }
  }

  async function handleSaveJavaPath(nextPath: string) {
    setSavingJavaPath(true);
    setJavaPathError('');
    try {
      const status = await api.updateJavagenConfig(nextPath.trim());
      setJavagenStatus(status);
      setJavaPathDraft(status.configured_java_path ?? '');
      pushToast(
        nextPath.trim() ? t('settings.javagen_saved_toast') : t('settings.javagen_reset_toast'),
        'success'
      );
    } catch (err) {
      setJavaPathError(formatErrorMessage(classifyError(err, locale), locale));
    } finally {
      setSavingJavaPath(false);
    }
  }

  async function handleSaveUpdateSettings(channel: UpdateChannel, autoCheck: boolean) {
    setSavingUpdateSettings(true);
    setUpdateError('');
    try {
      const status = await api.saveUpdateSettings({
        channel,
        auto_check: autoCheck,
      });
      setUpdateStatus(status);
      applyServerUpdateStatus(status);
      postSyncMessage({ type: 'app-update-changed' });
    } catch (err) {
      setUpdateError(formatErrorMessage(classifyError(err, locale), locale));
    } finally {
      setSavingUpdateSettings(false);
    }
  }

  async function handleCheckForUpdates() {
    setCheckingUpdates(true);
    setUpdateError('');
    try {
      const status = await api.checkUpdates(true);
      setUpdateStatus(status);
      applyServerUpdateStatus(status);
      postSyncMessage({ type: 'app-update-changed' });
    } catch (err) {
      setUpdateError(formatErrorMessage(classifyError(err, locale), locale));
    } finally {
      setCheckingUpdates(false);
    }
  }

  async function handleInstallUpdate(version: string) {
    setInstallingUpdate(true);
    setUpdateError('');
    try {
      await startAppUpdateDownload(version);
      postSyncMessage({ type: 'app-update-changed' });
    } catch (err) {
      setUpdateError(formatErrorMessage(classifyError(err, locale), locale));
    } finally {
      setInstallingUpdate(false);
    }
  }

  async function handleRestartReadyUpdate() {
    try {
      const result = await restartAppUpdate();
      postSyncMessage({ type: 'app-update-changed' });
      const displayVer = result.version.startsWith('v') ? result.version : `v${result.version}`;
      pushToast(t('settings.updates_installed_toast', { version: displayVer }), 'success');
    } catch {
      pushToast(t('updates.save_failed'), 'error');
    }
  }

  async function handleCopyUpgradeCommand(command: string) {
    if (!command) return;
    if (await copyText(command)) {
      pushToast(t('common.copied'), 'success', 1800);
    }
  }

  const appUpdateVersion = appUpdate.version
    ? appUpdate.version.startsWith('v')
      ? appUpdate.version
      : `v${appUpdate.version}`
    : '';
  const isUpdateLivePhase = checkingUpdates || appUpdateBusy || appUpdate.phase === 'ready';
  let appUpdateMessage = '';
  if (checkingUpdates || appUpdate.phase === 'checking') {
    appUpdateMessage = t('updates.status_checking');
  } else if (appUpdate.phase === 'downloading') {
    appUpdateMessage =
      appUpdate.totalBytes > 0
        ? t('settings.updates_downloading_bytes', {
            version: appUpdateVersion,
            downloaded: formatBytes(appUpdate.downloadedBytes),
            total: formatBytes(appUpdate.totalBytes),
            percent: appUpdate.percent,
          })
        : t('updates.status_downloading', {
            version: appUpdateVersion,
            percent: appUpdate.percent,
          });
  } else if (appUpdate.phase === 'verifying') {
    appUpdateMessage = t('updates.status_verifying');
  } else if (appUpdate.phase === 'installing') {
    appUpdateMessage = t('updates.status_installing');
  } else if (appUpdate.phase === 'ready') {
    appUpdateMessage = t('updates.status_ready', { version: appUpdateVersion });
  }
  const effectiveUpdateError =
    updateError || (appUpdate.phase === 'error' && appUpdate.manual ? appUpdate.error : '');

  const tabs: Array<{ id: SettingsTab; label: string; icon: typeof PaintBoardIcon }> = [
    { id: 'appearance', label: t('settings.tab_appearance'), icon: PaintBoardIcon },
    { id: 'opsec', label: t('settings.tab_opsec'), icon: Alert02Icon },
    {
      id: 'transfers',
      label: t('settings.tab_transfers'),
      icon: ArrowDataTransferHorizontalIcon,
    },
    { id: 'proxy_presets', label: t('settings.tab_proxy_presets'), icon: Globe02Icon },
    { id: 'process_tags', label: t('settings.tab_process_tags'), icon: Tag01Icon },
    { id: 'portscan', label: t('settings.tab_portscan'), icon: Radar01Icon },
    { id: 'workspace', label: t('settings.tab_workspace'), icon: HardDriveIcon },
    { id: 'about', label: t('settings.tab_about'), icon: InformationCircleIcon },
  ];

  const checksumMode = effectiveChecksumAlgorithm(transferSettings);
  const matchedPreset = CHUNK_SIZE_PRESETS_KIB.find((p) => p === transferSettings.chunkSizeKiB);
  const matchedRetryPreset = CHUNK_MAX_RETRIES_PRESETS.find(
    (p) => p === transferSettings.chunkMaxRetries
  );
  const isDefaultTransfers =
    transferSettings.chunkSizeKiB === DEFAULT_TRANSFER_SETTINGS.chunkSizeKiB &&
    transferSettings.chunkMaxRetries === DEFAULT_TRANSFER_SETTINGS.chunkMaxRetries &&
    transferSettings.verifyChecksum === DEFAULT_TRANSFER_SETTINGS.verifyChecksum &&
    transferSettings.checksumAlgorithm === DEFAULT_TRANSFER_SETTINGS.checksumAlgorithm &&
    transferSettings.createParents === DEFAULT_TRANSFER_SETTINGS.createParents &&
    transferSettings.autoSaveBrowserDownloads ===
      DEFAULT_TRANSFER_SETTINGS.autoSaveBrowserDownloads;

  const isDefaultAppearance = isDefaultAppearanceSettings(appearance);
  const availableInterfaceFonts = useMemo(() => getAvailableInterfaceFonts(), []);
  const availableMonoFonts = useMemo(() => getAvailableMonoFonts(), []);
  const effectiveInterfaceFont = resolveAvailableFont(
    appearance.interfaceFont,
    availableInterfaceFonts,
    INTERFACE_FONT_DEFAULT
  );
  const effectiveMonoFont = resolveAvailableFont(
    appearance.monoFont,
    availableMonoFonts,
    MONO_FONT_DEFAULT
  );
  const displayVersion = workspace?.app_version?.trim() || updateStatus?.current_version || 'dev';
  const displayCommit = workspace?.git_commit?.trim() || updateStatus?.git_commit || '';
  const isPrereleaseVersion = Boolean(workspace?.prerelease ?? updateStatus?.prerelease);
  const runtimeModeLabel = workspace?.desktop_mode
    ? t('settings.about_mode_desktop')
    : sessionSource === 'dev_browser' || workspace?.dev_mode
      ? t('settings.about_mode_dev')
      : t('settings.about_mode_browser');

  function handleSettingsTabKeyDown(index: number, e: React.KeyboardEvent<HTMLButtonElement>) {
    const total = tabs.length;
    let nextIndex: number | null = null;
    if (e.key === 'ArrowRight' || e.key === 'ArrowDown') nextIndex = (index + 1) % total;
    else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') nextIndex = (index - 1 + total) % total;
    else if (e.key === 'Home') nextIndex = 0;
    else if (e.key === 'End') nextIndex = total - 1;
    if (nextIndex === null) return;
    e.preventDefault();
    settingsTabRefs.current[nextIndex]?.focus();
    onChangeTab(tabs[nextIndex].id);
  }

  return (
    <div
      data-testid="settings-view"
      className="flex h-full min-h-0 flex-1 flex-col gap-4 overflow-hidden"
    >
      <ToolPageHeader
        icon={Settings01Icon}
        title={t('nav.settings')}
        subtitle={t('settings.subtitle')}
      />
      <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-[auto_minmax(0,1fr)] gap-4 md:grid-cols-[180px_minmax(0,1fr)] md:grid-rows-1 md:gap-8">
        <ScrollArea
          orientation="both"
          variant="compact"
          className="border-b border-border/70 pb-3 md:border-b-0 md:pb-0"
          viewportClassName="py-1"
        >
          <nav
            aria-label={t('settings.tabs_aria')}
            data-testid="settings-tabs"
            className="flex flex-row gap-1 md:flex-col"
          >
            {tabs.map((item, idx) => {
              const active = activeTab === item.id;
              return (
                <button
                  key={item.id}
                  ref={(el) => {
                    settingsTabRefs.current[idx] = el;
                  }}
                  type="button"
                  data-settings-tab={item.id}
                  data-testid={`settings-tab-${item.id}`}
                  aria-current={active ? 'true' : undefined}
                  onClick={() => onChangeTab(item.id)}
                  onKeyDown={(e) => handleSettingsTabKeyDown(idx, e)}
                  className={cn(
                    'flex h-8 shrink-0 cursor-pointer items-center gap-2 rounded-md px-3 text-left text-xs font-medium whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/50 md:w-full',
                    active
                      ? 'bg-card text-foreground shadow-[inset_0_0_0_1px_var(--border)] [&_svg]:text-foreground'
                      : 'text-muted-foreground hover:bg-muted/60 hover:text-foreground [&_svg]:text-muted-foreground'
                  )}
                >
                  <HugeiconsIcon icon={item.icon} strokeWidth={2} className="size-4 shrink-0" />
                  <span>{item.label}</span>
                </button>
              );
            })}
          </nav>
        </ScrollArea>

        <ScrollArea
          className="min-w-0 h-full"
          viewportRef={bodyRef}
          viewportClassName="py-1 pr-4 pb-8"
          viewportProps={{ 'data-testid': 'settings-body' }}
        >
          {activeTab === 'appearance' && (
            <section
              data-testid="settings-pane-appearance"
              className="flex max-w-settings flex-col gap-6"
            >
              <h2 className="flex min-h-7 items-center font-heading text-base font-semibold tracking-tight text-foreground">
                <ZhHeadingText>{t('settings.tab_appearance')}</ZhHeadingText>
              </h2>

              <div className="flex flex-col gap-6">
                <SettingRow
                  id="settings-lang-label"
                  title={t('settings.language_title')}
                  description={t('settings.language_desc')}
                  control={
                    <SegmentedControl
                      size="sm"
                      value={localePreference}
                      onValueChange={(next) => {
                        if (next === 'system' || next === 'en' || next === 'zh') setLocale(next);
                      }}
                      aria-labelledby="settings-lang-label"
                      aria-label={t('nav.language_aria')}
                      data-testid="locale-switcher"
                      data-locale={locale}
                      data-locale-mode={localePreference}
                    >
                      <SegmentedControlItem value="system" data-testid="locale-option-system">
                        <HugeiconsIcon icon={ComputerIcon} strokeWidth={2} className="size-4" />
                        <span>{t('settings.language_system')}</span>
                      </SegmentedControlItem>
                      <SegmentedControlItem value="en" lang="en" data-testid="locale-option-en">
                        {t('settings.language_en')}
                      </SegmentedControlItem>
                      <SegmentedControlItem
                        value="zh"
                        lang="zh-CN"
                        data-testid="locale-option-zh"
                        className="font-sans"
                      >
                        {t('settings.language_zh')}
                      </SegmentedControlItem>
                    </SegmentedControl>
                  }
                />

                <div className="flex flex-col gap-4">
                  <SettingRow
                    id="settings-theme-label"
                    title={t('settings.theme_title')}
                    description={t('settings.theme_desc')}
                    border={false}
                    control={
                      <SegmentedControl
                        size="sm"
                        value={themeMode}
                        onValueChange={(next) => {
                          if (next === 'system' || next === 'light' || next === 'dark') {
                            onChangeTheme(next);
                          }
                        }}
                        aria-labelledby="settings-theme-label"
                        aria-label={t('nav.theme_aria')}
                        data-testid="theme-switcher"
                        data-theme={resolvedDark ? 'dark' : 'light'}
                        data-theme-mode={themeMode}
                      >
                        <SegmentedControlItem value="system" data-testid="theme-option-system">
                          <HugeiconsIcon icon={ComputerIcon} strokeWidth={2} className="size-4" />
                          <span>{t('settings.theme_system_short')}</span>
                        </SegmentedControlItem>
                        <SegmentedControlItem value="light" data-testid="theme-option-light">
                          <HugeiconsIcon icon={Sun03Icon} strokeWidth={2} className="size-4" />
                          <span>{t('settings.theme_light_short')}</span>
                        </SegmentedControlItem>
                        <SegmentedControlItem value="dark" data-testid="theme-option-dark">
                          <HugeiconsIcon icon={Moon02Icon} strokeWidth={2} className="size-4" />
                          <span>{t('settings.theme_dark_short')}</span>
                        </SegmentedControlItem>
                      </SegmentedControl>
                    }
                  />

                  <div
                    className="grid max-w-md grid-cols-2 gap-3"
                    data-testid="theme-preview-cards"
                  >
                    {(
                      [
                        { dark: false, mode: 'light', label: t('settings.theme_light_short') },
                        { dark: true, mode: 'dark', label: t('settings.theme_dark_short') },
                      ] as const
                    ).map((card) => {
                      const inUse = resolvedDark === card.dark;
                      return (
                        <button
                          key={card.mode}
                          type="button"
                          data-testid={`theme-card-${card.mode}`}
                          aria-pressed={inUse}
                          onClick={() => onChangeTheme(card.mode)}
                          className={cn(
                            'flex cursor-pointer flex-col gap-2 rounded-xl border bg-card p-3 text-left transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring/50',
                            inUse
                              ? 'border-primary shadow-[inset_0_0_0_1px_var(--primary)]'
                              : 'border-border hover:border-foreground/25'
                          )}
                        >
                          <MiniThemePreview dark={card.dark} accent={appearance.accent} />
                          <div className="flex items-center justify-between gap-2 text-xs">
                            <span className="font-medium text-foreground">{card.label}</span>
                            {inUse && (
                              <span
                                data-testid={`theme-card-${card.mode}-in-use`}
                                className="text-2xs font-medium text-status-ok"
                              >
                                {t('settings.theme_in_use')}
                              </span>
                            )}
                          </div>
                        </button>
                      );
                    })}
                  </div>
                </div>

                <SettingRow
                  id="settings-accent-label"
                  title={t('settings.accent_title')}
                  description={t('settings.accent_desc')}
                  control={
                    <TooltipGroup tight side="top" sideOffset={4}>
                      <div className="flex items-center gap-3 py-1">
                        <div
                          role="radiogroup"
                          aria-labelledby="settings-accent-label"
                          data-testid="appearance-accent-group"
                          className="flex items-center gap-3"
                        >
                          {ACCENT_OPTIONS.map((opt, idx) => {
                            const checked = appearance.accent === opt.id;
                            const label = t(ACCENT_LABEL_KEYS[opt.id]);
                            const hasPresetSelection = ACCENT_OPTIONS.some(
                              (o) => o.id === appearance.accent
                            );
                            return (
                              <TooltipLabel key={opt.id} content={label} side="top">
                                <button
                                  ref={(el) => {
                                    accentRadioRefs.current[idx] = el;
                                  }}
                                  type="button"
                                  role="radio"
                                  tabIndex={checked || (!hasPresetSelection && idx === 0) ? 0 : -1}
                                  aria-checked={checked}
                                  aria-label={label}
                                  data-testid={`accent-option-${opt.id}`}
                                  style={{ backgroundColor: opt.swatch }}
                                  onClick={() => onUpdateAppearance({ accent: opt.id })}
                                  onKeyDown={(e) => handleAccentRadioKeyDown(idx, e)}
                                  className={cn(
                                    'size-6 shrink-0 cursor-pointer rounded-full border-0 transition-transform outline-none hover:scale-105 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background',
                                    checked &&
                                      'shadow-[0_0_0_2px_var(--background),0_0_0_4px_var(--foreground)]'
                                  )}
                                />
                              </TooltipLabel>
                            );
                          })}
                        </div>
                        <CustomAccentPicker
                          value={appearance.accent}
                          onSelect={(hex) => onUpdateAppearance({ accent: hex })}
                          triggerButtonRef={(el) => {
                            accentRadioRefs.current[ACCENT_OPTIONS.length] = el;
                          }}
                          onRadioKeyDown={(e) => handleAccentRadioKeyDown(ACCENT_OPTIONS.length, e)}
                        />
                      </div>
                    </TooltipGroup>
                  }
                />

                <SettingRow
                  id="settings-ui-font-label"
                  title={t('settings.ui_font_title')}
                  description={t('settings.ui_font_desc')}
                  control={
                    <NativeSelect
                      size="sm"
                      className="w-60"
                      aria-labelledby="settings-ui-font-label"
                      aria-label={t('settings.ui_font_title')}
                      data-testid="appearance-interface-font"
                      value={effectiveInterfaceFont}
                      onChange={(e) => onUpdateAppearance({ interfaceFont: e.target.value })}
                    >
                      {availableInterfaceFonts.map((font) => (
                        <NativeSelectOption key={font} value={font}>
                          {font === INTERFACE_FONT_SYSTEM ? t('settings.font_system') : font}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                  }
                />

                <SettingRow
                  id="settings-mono-font-label"
                  title={t('settings.mono_font_title')}
                  description={t('settings.mono_font_desc')}
                  control={
                    <NativeSelect
                      size="sm"
                      className="w-60"
                      aria-labelledby="settings-mono-font-label"
                      aria-label={t('settings.mono_font_title')}
                      data-testid="appearance-mono-font"
                      value={effectiveMonoFont}
                      onChange={(e) => onUpdateAppearance({ monoFont: e.target.value })}
                    >
                      {availableMonoFonts.map((font) => (
                        <NativeSelectOption key={font} value={font}>
                          {font === MONO_FONT_DEFAULT ? t('settings.font_mono_system') : font}
                        </NativeSelectOption>
                      ))}
                    </NativeSelect>
                  }
                />

                <SettingRow
                  id="settings-text-size-label"
                  title={t('settings.text_size_title')}
                  description={
                    workspace?.desktop_mode
                      ? t('settings.text_size_desc_desktop')
                      : t('settings.text_size_desc_web')
                  }
                  control={
                    <SegmentedControl
                      size="sm"
                      value={String(appearance.textSize)}
                      onValueChange={(next) => {
                        onUpdateAppearance({ textSize: normalizeTextSize(Number(next)) });
                      }}
                      aria-labelledby="settings-text-size-label"
                      aria-label={t('settings.text_size_title')}
                      data-testid="appearance-text-size"
                      data-text-size={String(appearance.textSize)}
                    >
                      {TEXT_SIZES.map((pct) => (
                        <SegmentedControlItem
                          key={pct}
                          value={String(pct)}
                          data-testid={`text-size-option-${pct}`}
                          className="font-mono tabular-nums"
                        >
                          {pct}%
                        </SegmentedControlItem>
                      ))}
                    </SegmentedControl>
                  }
                />

                <SettingRow
                  id="settings-log-fontsize-label"
                  title={t('settings.log_font_size_title')}
                  description={t('settings.log_font_size_desc')}
                  control={
                    <RangeSliderControl
                      value={appearance.logFontSize}
                      min={LOG_FONT_SIZE_MIN}
                      max={LOG_FONT_SIZE_MAX}
                      step={1}
                      displayValue={`${appearance.logFontSize}px`}
                      ariaLabel={t('settings.log_font_size_title')}
                      ariaLabelledBy="settings-log-fontsize-label"
                      testId="appearance-log-font-size"
                      valueTestId="appearance-log-font-size-value"
                      onChange={(next) => onUpdateAppearance({ logFontSize: next })}
                    />
                  }
                />

                <div
                  data-testid="appearance-typography-preview"
                  className="flex flex-col gap-2 rounded-xl border border-border/80 bg-card p-4"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="font-heading text-xs font-semibold text-foreground">
                      {t('settings.preview_title')}
                    </span>
                    <span className="rounded-sm bg-primary/12 px-2 py-1 font-mono text-3xs font-medium text-primary">
                      NNEP/4.0
                    </span>
                  </div>
                  <p className="text-xs text-muted-foreground">{t('settings.preview_body')}</p>
                  <ScrollArea
                    as="pre"
                    orientation="horizontal"
                    className="rounded-md bg-muted/40"
                    viewportClassName="noone-log-text px-3 py-2 pb-4 font-mono leading-relaxed text-foreground"
                    padContent={false}
                  >
                    {t('settings.preview_log_sample')}
                  </ScrollArea>
                </div>

                <SettingRow
                  title={t('settings.appearance_reset_title')}
                  description={t('settings.appearance_reset_desc')}
                  border={false}
                  control={
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      data-testid="appearance-reset-btn"
                      disabled={isDefaultAppearance}
                      onClick={() => {
                        onResetAppearance();
                        pushToast(t('settings.appearance_reset_toast'), 'info');
                      }}
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                      {t('settings.appearance_reset_title')}
                    </Button>
                  }
                />
              </div>
            </section>
          )}

          {activeTab === 'transfers' && (
            <section
              data-testid="settings-pane-transfers"
              className="flex max-w-settings flex-col gap-6"
            >
              <h2 className="font-heading text-base font-semibold tracking-tight text-foreground">
                <ZhHeadingText>{t('settings.tab_transfers')}</ZhHeadingText>
              </h2>

              <div className="flex flex-col gap-6">
                <div className="flex flex-col gap-3">
                  <div className="flex flex-col gap-1">
                    <div
                      id="settings-xfer-chunk-label"
                      className="text-1xs font-medium text-foreground"
                    >
                      {t('fm.chunk_size_label')}
                    </div>
                    <p className="text-xs leading-relaxed font-prose text-muted-foreground">
                      {t('fm.chunk_size_hint')}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <SegmentedToggleGroup
                      size="sm"
                      aria-labelledby="settings-xfer-chunk-label"
                      value={matchedPreset !== undefined ? [String(matchedPreset)] : []}
                      onValueChange={(next) => {
                        const picked = next[0];
                        if (picked) {
                          updateTransferSettings({ chunkSizeKiB: Number(picked) });
                        }
                      }}
                    >
                      {CHUNK_SIZE_PRESETS_KIB.map((preset) => (
                        <SegmentedToggleItem
                          key={preset}
                          value={String(preset)}
                          data-testid={`settings-xfer-chunk-preset-${preset}`}
                        >
                          {formatChunkSize(preset * 1024)}
                        </SegmentedToggleItem>
                      ))}
                    </SegmentedToggleGroup>
                    <div className="flex items-center gap-2">
                      <Input
                        id="settings-xfer-chunk-kib"
                        size="sm"
                        type="number"
                        min={MIN_CHUNK_SIZE_KIB}
                        max={MAX_CHUNK_SIZE_KIB}
                        step={1}
                        data-testid="settings-xfer-chunk-input"
                        aria-label={t('fm.chunk_size_custom_kib')}
                        className="w-24 font-mono text-xs tabular-nums"
                        value={transferSettings.chunkSizeKiB}
                        onChange={(e) => {
                          const n = Number(e.target.value);
                          if (Number.isFinite(n) && n > 0) {
                            updateTransferSettings({ chunkSizeKiB: clampChunkSizeKiB(n) });
                          }
                        }}
                      />
                      <span className="font-mono text-2xs text-muted-foreground">KiB</span>
                    </div>
                  </div>
                </div>

                <div className="flex flex-col gap-3">
                  <div className="flex flex-col gap-1">
                    <div
                      id="settings-xfer-retries-label"
                      className="text-1xs font-medium text-foreground"
                    >
                      {t('fm.chunk_max_retries_label')}
                    </div>
                    <p className="text-xs leading-relaxed font-prose text-muted-foreground">
                      {t('fm.chunk_max_retries_hint')}
                    </p>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <SegmentedToggleGroup
                      size="sm"
                      aria-labelledby="settings-xfer-retries-label"
                      value={matchedRetryPreset !== undefined ? [String(matchedRetryPreset)] : []}
                      onValueChange={(next) => {
                        const picked = next[0];
                        if (picked !== undefined) {
                          updateTransferSettings({
                            chunkMaxRetries: clampChunkMaxRetries(Number(picked)),
                          });
                        }
                      }}
                    >
                      {CHUNK_MAX_RETRIES_PRESETS.map((preset) => (
                        <SegmentedToggleItem
                          key={preset}
                          value={String(preset)}
                          data-testid={`settings-xfer-retries-preset-${preset}`}
                        >
                          {preset === 0 ? t('fm.chunk_max_retries_off') : String(preset)}
                        </SegmentedToggleItem>
                      ))}
                    </SegmentedToggleGroup>
                    <div className="flex items-center gap-2">
                      <Input
                        id="settings-xfer-retries-input"
                        size="sm"
                        type="number"
                        min={MIN_CHUNK_MAX_RETRIES}
                        max={MAX_CHUNK_MAX_RETRIES}
                        step={1}
                        data-testid="settings-xfer-retries-input"
                        aria-label={t('fm.chunk_max_retries_custom')}
                        className="w-20 font-mono text-xs tabular-nums"
                        value={transferSettings.chunkMaxRetries}
                        onChange={(e) => {
                          const raw = e.target.value.trim();
                          if (raw === '') return;
                          const n = Number(raw);
                          if (Number.isFinite(n) && n >= MIN_CHUNK_MAX_RETRIES) {
                            updateTransferSettings({ chunkMaxRetries: clampChunkMaxRetries(n) });
                          }
                        }}
                      />
                      <span className="font-mono text-2xs text-muted-foreground">
                        {t('fm.chunk_max_retries_unit')}
                      </span>
                    </div>
                  </div>
                </div>

                <SettingRow
                  id="settings-xfer-checksum-label"
                  title={t('fm.verify_checksum_label')}
                  description={t('fm.verify_checksum_hint')}
                  control={
                    <SegmentedControl
                      size="sm"
                      value={checksumMode}
                      data-testid="settings-xfer-checksum"
                      aria-labelledby="settings-xfer-checksum-label"
                      onValueChange={(next) => {
                        if (next === 'none') {
                          updateTransferSettings({ verifyChecksum: false });
                        } else if (next === 'md5') {
                          updateTransferSettings({
                            verifyChecksum: true,
                            checksumAlgorithm: 'md5',
                          });
                        } else if (next === 'sha256') {
                          updateTransferSettings({
                            verifyChecksum: true,
                            checksumAlgorithm: 'sha256',
                          });
                        }
                      }}
                    >
                      <SegmentedControlItem value="none" data-testid="settings-xfer-checksum-none">
                        {t('fm.checksum_off')}
                      </SegmentedControlItem>
                      <SegmentedControlItem value="md5" data-testid="settings-xfer-checksum-md5">
                        {t('fm.checksum_md5')}
                      </SegmentedControlItem>
                      <SegmentedControlItem
                        value="sha256"
                        data-testid="settings-xfer-checksum-sha256"
                      >
                        {t('fm.checksum_sha256')}
                      </SegmentedControlItem>
                    </SegmentedControl>
                  }
                />

                <SettingRow
                  id="settings-xfer-parents-label"
                  title={t('fm.create_parents_upload_label')}
                  description={t('settings.transfers_create_parents_desc')}
                  control={
                    <Switch
                      id="settings-xfer-create-parents"
                      data-testid="settings-xfer-create-parents"
                      aria-labelledby="settings-xfer-parents-label"
                      checked={transferSettings.createParents}
                      onCheckedChange={(checked) =>
                        updateTransferSettings({ createParents: checked })
                      }
                    />
                  }
                />

                <SettingRow
                  id="settings-xfer-autosave-label"
                  title={t('fm.auto_save_browser_dl_label')}
                  description={t('settings.transfers_autosave_desc')}
                  control={
                    <Switch
                      id="settings-xfer-auto-save"
                      data-testid="settings-xfer-auto-save"
                      aria-labelledby="settings-xfer-autosave-label"
                      checked={transferSettings.autoSaveBrowserDownloads}
                      onCheckedChange={(checked) =>
                        updateTransferSettings({ autoSaveBrowserDownloads: checked })
                      }
                    />
                  }
                />

                <SettingRow
                  title={t('xfer.settings_reset')}
                  description={t('settings.transfers_reset_desc')}
                  border={false}
                  control={
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      data-testid="settings-xfer-reset-btn"
                      disabled={isDefaultTransfers}
                      onClick={resetTransferSettings}
                    >
                      <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
                      {t('xfer.settings_reset')}
                    </Button>
                  }
                />
              </div>
            </section>
          )}

          {activeTab === 'opsec' && <OpsecSettingsPane />}

          {activeTab === 'proxy_presets' && <ProxyPresetsPane />}

          {activeTab === 'process_tags' && <ProcessTagRulesPane />}

          {activeTab === 'portscan' && (
            <section
              data-testid="settings-pane-portscan"
              className="flex max-w-settings flex-col gap-6"
            >
              <RiskPortPresetsSettings />
            </section>
          )}

          {activeTab === 'workspace' && (
            <section
              data-testid="settings-pane-workspace"
              className="flex max-w-settings flex-col gap-6"
            >
              <h2 className="font-heading text-base font-semibold tracking-tight text-foreground">
                <ZhHeadingText>{t('settings.tab_workspace')}</ZhHeadingText>
              </h2>

              <TooltipGroup side="top" sideOffset={4} className="flex flex-col gap-6">
                {workspace && (
                  <>
                    <WorkspacePathRow
                      label={t('local.ws_dir')}
                      value={workspace.workspace_dir}
                      testId="settings-ws-dir"
                      onCopy={() => void handleCopyPath(t('local.ws_dir'), workspace.workspace_dir)}
                    />
                    <WorkspacePathRow
                      label={t('local.sqlite_db')}
                      value={workspace.db_path}
                      testId="settings-ws-db-path"
                      onCopy={() => void handleCopyPath(t('local.sqlite_db'), workspace.db_path)}
                    />
                    <WorkspacePathRow
                      label={t('local.downloads_dir')}
                      value={workspace.downloads_dir}
                      testId="settings-ws-downloads-dir"
                      onCopy={() =>
                        void handleCopyPath(t('local.downloads_dir'), workspace.downloads_dir)
                      }
                    />
                  </>
                )}

                <SettingRow
                  title={t('settings.workspace_export_title')}
                  description={t('local.restore_hint')}
                  control={
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      data-testid="settings-export-db-btn"
                      disabled={exportingDb}
                      onClick={() => void handleExportDb()}
                    >
                      {showExportSpinner ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <HugeiconsIcon
                          icon={Download01Icon}
                          strokeWidth={2}
                          data-icon="inline-start"
                        />
                      )}
                      {showExportSpinner ? t('local.exporting') : t('local.export_db')}
                    </Button>
                  }
                />

                <div
                  data-testid="settings-javagen-section"
                  className="flex flex-col gap-3 rounded-xl border border-border/80 bg-card p-4"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="text-xs font-semibold text-foreground">
                      {t('settings.javagen_title')}
                    </div>
                    {javagenStatus && (
                      <Badge
                        variant={javagenStatus.available ? 'success' : 'destructive'}
                        data-testid="settings-javagen-badge"
                        className="font-mono text-2xs"
                      >
                        {javagenStatus.available
                          ? t('settings.javagen_ready')
                          : t('settings.javagen_unavailable')}
                      </Badge>
                    )}
                  </div>

                  <p className="text-xs leading-relaxed text-muted-foreground">
                    {t('settings.javagen_desc')}
                  </p>

                  {javagenStatus && (
                    <div className="flex flex-col gap-1 rounded-lg bg-muted/40 px-3 py-2 text-xs">
                      {javagenStatus.java_bin ? (
                        <>
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="text-muted-foreground">
                              {t('settings.javagen_detected_java')}
                            </span>
                            {javagenStatus.java_version && (
                              <span className="font-mono text-foreground">
                                {javagenStatus.java_version}
                              </span>
                            )}
                            {javagenStatus.java_source &&
                              JAVAGEN_SOURCE_LABEL_KEYS[javagenStatus.java_source] && (
                                <Badge variant="outline" className="font-mono text-3xs">
                                  {t(JAVAGEN_SOURCE_LABEL_KEYS[javagenStatus.java_source])}
                                </Badge>
                              )}
                          </div>
                          <span
                            data-testid="settings-javagen-active-bin"
                            className="font-mono text-2xs wrap-anywhere text-muted-foreground select-text"
                          >
                            {javagenStatus.java_bin}
                          </span>
                        </>
                      ) : (
                        javagenStatus.reason && (
                          <div className="flex flex-col gap-1">
                            <span className="text-xs font-medium text-foreground">
                              {formatErrorInline(
                                classifyError(javagenStatus.reason, locale),
                                locale
                              )}
                            </span>
                            <span className="font-mono text-2xs wrap-anywhere text-muted-foreground select-text">
                              {javagenStatus.reason}
                            </span>
                          </div>
                        )
                      )}
                    </div>
                  )}

                  <Field>
                    <FieldLabel htmlFor="settings-javagen-path-input">
                      {t('settings.javagen_path_label')}
                    </FieldLabel>
                    <div className="flex flex-wrap items-center gap-2">
                      <Input
                        id="settings-javagen-path-input"
                        size="sm"
                        type="text"
                        spellCheck={false}
                        value={javaPathDraft}
                        aria-label={t('settings.javagen_path_aria')}
                        aria-invalid={Boolean(javaPathError)}
                        placeholder={t('settings.javagen_path_placeholder')}
                        data-testid="settings-javagen-path-input"
                        className="min-w-60 flex-1 font-mono text-xs"
                        onChange={(e) => {
                          setJavaPathDraft(e.target.value);
                          if (javaPathError) setJavaPathError('');
                        }}
                      />
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        data-testid="settings-javagen-save-btn"
                        disabled={savingJavaPath}
                        onClick={() => void handleSaveJavaPath(javaPathDraft)}
                      >
                        {savingJavaPath ? t('settings.javagen_saving') : t('settings.javagen_save')}
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        data-testid="settings-javagen-reset-btn"
                        disabled={
                          savingJavaPath ||
                          (!javagenStatus?.configured_java_path && javaPathDraft.trim() === '')
                        }
                        onClick={() => void handleSaveJavaPath('')}
                      >
                        {t('settings.javagen_reset')}
                      </Button>
                    </div>
                    {javaPathError && (
                      <FieldError data-testid="settings-javagen-error" className="leading-relaxed">
                        {javaPathError}
                      </FieldError>
                    )}
                  </Field>
                </div>
              </TooltipGroup>
            </section>
          )}

          {activeTab === 'about' &&
            (() => {
              const activeUpdateChannel: UpdateChannel =
                updateStatus?.channel ?? (isPrereleaseVersion ? 'preview' : 'stable');
              const autoCheckEnabled = updateStatus?.auto_check ?? true;
              const lastCheck = updateStatus?.last_check ?? null;
              const hasCheckResult = Boolean(lastCheck) && !isUpdateLivePhase;
              const isUpdateAvailable = Boolean(lastCheck?.update_available);

              return (
                <section
                  data-testid="settings-pane-about"
                  className="flex max-w-settings flex-col gap-6"
                >
                  <div className="flex items-center gap-4">
                    <NoOneBrandMark />
                    <div className="flex min-w-0 flex-col gap-1">
                      <div className="flex flex-wrap items-center gap-2">
                        <h2 className="font-heading text-lg font-bold tracking-tight text-foreground">
                          NoOne
                        </h2>
                        {isPrereleaseVersion && (
                          <Badge
                            variant="outline"
                            data-testid="about-prerelease-badge"
                            className="rounded-full font-mono text-3xs"
                          >
                            <span>{t('settings.about_prerelease_badge')}</span>
                          </Badge>
                        )}
                        {workspace?.dev_mode && (
                          <Badge variant="outline" className="rounded-full font-mono text-3xs">
                            <span>DEV</span>
                          </Badge>
                        )}
                      </div>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        {t('settings.about_tagline')}
                      </p>
                    </div>
                  </div>

                  <div data-testid="settings-updates-section" className="flex flex-col gap-3">
                    <div
                      data-testid={hasCheckResult ? 'settings-updates-result' : undefined}
                      className="flex flex-col gap-3"
                    >
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-xs">
                        <span
                          data-testid="about-version-value"
                          className="font-medium text-foreground tabular-nums"
                        >
                          {t('settings.about_version_inline', { version: displayVersion })}
                        </span>

                        {isUpdateLivePhase ? (
                          <div
                            role="status"
                            data-testid="settings-updates-live-status"
                            className="inline-flex flex-wrap items-center gap-2"
                          >
                            {appUpdate.phase === 'ready' ? (
                              <Badge variant="success" className="rounded-full">
                                <span>{appUpdateMessage}</span>
                              </Badge>
                            ) : (
                              <span className="inline-flex items-center gap-2 text-muted-foreground">
                                <Spinner />
                                <span>{appUpdateMessage}</span>
                              </span>
                            )}
                          </div>
                        ) : lastCheck ? (
                          lastCheck.no_release ? (
                            <Badge
                              variant="secondary"
                              className="rounded-full text-muted-foreground"
                            >
                              <span>{t('settings.updates_no_release')}</span>
                            </Badge>
                          ) : !lastCheck.update_available ? (
                            <Badge variant="success" className="rounded-full">
                              <span>{t('settings.updates_up_to_date_badge')}</span>
                            </Badge>
                          ) : (
                            <div className="inline-flex flex-wrap items-center gap-2">
                              <Badge variant="info" className="rounded-full">
                                <span>
                                  {t('settings.updates_available_badge', {
                                    version: lastCheck.latest_tag || lastCheck.latest_version || '',
                                  })}
                                </span>
                              </Badge>
                              {lastCheck.signed && (
                                <Badge
                                  variant="secondary"
                                  className="rounded-full font-mono text-3xs"
                                >
                                  <span>{t('settings.updates_signed_badge')}</span>
                                </Badge>
                              )}
                            </div>
                          )
                        ) : (
                          <Badge variant="secondary" className="rounded-full text-muted-foreground">
                            <span>{t('settings.updates_not_checked_badge')}</span>
                          </Badge>
                        )}

                        {!isUpdateLivePhase && lastCheck?.checked_at && (
                          <span className="text-muted-foreground tabular-nums">
                            {t('settings.updates_checked_at_inline', {
                              time: formatRelativeTime(lastCheck.checked_at, locale),
                            })}
                          </span>
                        )}

                        {appUpdate.phase === 'ready' && (
                          <Button
                            type="button"
                            size="xs"
                            data-testid="settings-updates-restart-btn"
                            onClick={() => void handleRestartReadyUpdate()}
                          >
                            <HugeiconsIcon
                              icon={RefreshIcon}
                              strokeWidth={2}
                              data-icon="inline-start"
                            />
                            {t('updates.restart_btn')}
                          </Button>
                        )}

                        {hasCheckResult &&
                          isUpdateAvailable &&
                          updateStatus?.target.can_self_update &&
                          lastCheck?.latest_version && (
                            <Button
                              type="button"
                              size="xs"
                              data-testid="settings-updates-install-btn"
                              disabled={installingUpdate || appUpdateBusy}
                              onClick={() =>
                                void handleInstallUpdate(lastCheck.latest_version || '')
                              }
                            >
                              <HugeiconsIcon
                                icon={Download01Icon}
                                strokeWidth={2}
                                data-icon="inline-start"
                              />
                              {installingUpdate || appUpdateBusy
                                ? t('settings.updates_installing')
                                : t('updates.download_btn')}
                            </Button>
                          )}

                        {hasCheckResult &&
                          isUpdateAvailable &&
                          !updateStatus?.target.can_self_update &&
                          updateStatus?.target.managed_upgrade_command && (
                            <Button
                              type="button"
                              size="xs"
                              variant="outline"
                              data-testid="settings-updates-copy-cmd-btn"
                              onClick={() =>
                                void handleCopyUpgradeCommand(
                                  updateStatus.target.managed_upgrade_command || ''
                                )
                              }
                            >
                              <HugeiconsIcon
                                icon={Copy01Icon}
                                strokeWidth={2}
                                data-icon="inline-start"
                              />
                              {t('updates.copy_upgrade_cmd')}
                            </Button>
                          )}

                        {!isUpdateLivePhase && (
                          <button
                            type="button"
                            data-testid="settings-updates-check-btn"
                            disabled={
                              checkingUpdates ||
                              installingUpdate ||
                              appUpdateBusy ||
                              savingUpdateSettings
                            }
                            onClick={() => void handleCheckForUpdates()}
                            className="cursor-pointer text-xs font-medium text-primary underline-offset-4 transition-colors hover:underline focus-visible:rounded-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 disabled:pointer-events-none disabled:opacity-50"
                          >
                            {t('settings.updates_check_btn')}
                          </button>
                        )}
                      </div>

                      {(appUpdate.phase === 'downloading' ||
                        appUpdate.phase === 'verifying' ||
                        appUpdate.phase === 'installing') && (
                        <Progress
                          value={appUpdate.percent}
                          data-testid="settings-updates-progress"
                          className="max-w-md"
                        />
                      )}

                      {effectiveUpdateError && (
                        <p
                          role="alert"
                          data-testid="settings-updates-error"
                          className="text-xs leading-relaxed text-destructive"
                        >
                          {effectiveUpdateError}
                        </p>
                      )}
                    </div>
                  </div>

                  <div className="flex flex-col gap-4">
                    <SettingRow
                      border
                      id="settings-updates-autocheck-label"
                      title={t('settings.updates_autocheck_title')}
                      description={t(
                        autoCheckEnabled
                          ? 'settings.updates_autocheck_on_desc'
                          : 'settings.updates_autocheck_off_desc'
                      )}
                      control={
                        <Switch
                          id="settings-updates-autocheck"
                          data-testid="settings-updates-autocheck"
                          aria-labelledby="settings-updates-autocheck-label"
                          checked={autoCheckEnabled}
                          disabled={savingUpdateSettings}
                          onCheckedChange={(checked) => {
                            void handleSaveUpdateSettings(activeUpdateChannel, checked);
                          }}
                        />
                      }
                    />

                    <SettingRow
                      border
                      id="settings-updates-channel-label"
                      title={t('settings.updates_channel_title')}
                      description={t(
                        activeUpdateChannel === 'preview'
                          ? 'settings.updates_channel_preview_desc'
                          : 'settings.updates_channel_stable_desc'
                      )}
                      control={
                        <SegmentedControl
                          size="sm"
                          value={activeUpdateChannel}
                          aria-labelledby="settings-updates-channel-label"
                          data-testid="settings-updates-channel"
                          onValueChange={(next) => {
                            if (next === 'stable' || next === 'preview') {
                              void handleSaveUpdateSettings(next, autoCheckEnabled);
                            }
                          }}
                        >
                          <SegmentedControlItem
                            value="stable"
                            data-testid="settings-updates-channel-stable"
                          >
                            {t('settings.updates_channel_stable')}
                          </SegmentedControlItem>
                          <SegmentedControlItem
                            value="preview"
                            data-testid="settings-updates-channel-preview"
                          >
                            {t('settings.updates_channel_preview')}
                          </SegmentedControlItem>
                        </SegmentedControl>
                      }
                    />
                  </div>

                  <dl
                    data-testid="settings-about-meta"
                    className="grid grid-cols-1 gap-x-8 gap-y-3 text-xs sm:grid-cols-[120px_minmax(0,1fr)]"
                  >
                    {displayCommit && (
                      <>
                        <dt className="text-muted-foreground">{t('settings.about_commit')}</dt>
                        <dd
                          data-testid="about-commit-value"
                          className="font-mono tabular-nums text-foreground"
                        >
                          {displayCommit}
                        </dd>
                      </>
                    )}

                    <dt className="text-muted-foreground">{t('settings.about_runtime_mode')}</dt>
                    <dd className="text-foreground">{runtimeModeLabel}</dd>

                    <dt className="text-muted-foreground">{t('settings.about_protocol')}</dt>
                    <dd className="font-mono tabular-nums text-foreground">
                      {workspace ? `NNEP/4.0 · SQLite v${workspace.user_version}` : 'NNEP/4.0'}
                    </dd>

                    <dt className="text-muted-foreground">{t('settings.about_runtimes')}</dt>
                    <dd className="text-foreground">{t('settings.about_runtimes_value')}</dd>

                    <dt className="text-muted-foreground">{t('settings.about_repository')}</dt>
                    <dd>
                      <a
                        href={GITHUB_REPO_URL}
                        target="_blank"
                        rel="noreferrer"
                        data-testid="github-link"
                        className="inline-flex items-center gap-1 font-medium text-primary underline-offset-4 transition-colors hover:underline focus-visible:rounded-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                      >
                        <HugeiconsIcon
                          icon={GithubIcon}
                          strokeWidth={2}
                          aria-hidden="true"
                          className="size-4 shrink-0"
                        />
                        <span>github.com/ReaJason/No-One</span>
                        <HugeiconsIcon
                          icon={ArrowUpRight01Icon}
                          strokeWidth={2}
                          aria-hidden="true"
                          className="size-3 shrink-0"
                        />
                      </a>
                    </dd>

                    <dt className="text-muted-foreground">{t('settings.about_feedback')}</dt>
                    <dd>
                      <a
                        href={GITHUB_ISSUES_URL}
                        target="_blank"
                        rel="noreferrer"
                        data-testid="about-issues-link"
                        className="inline-flex items-center gap-1 font-medium text-primary underline-offset-4 transition-colors hover:underline focus-visible:rounded-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50"
                      >
                        <span>{t('settings.about_issues')}</span>
                        <HugeiconsIcon
                          icon={ArrowUpRight01Icon}
                          strokeWidth={2}
                          className="size-3 shrink-0"
                        />
                      </a>
                    </dd>
                  </dl>
                </section>
              );
            })()}
        </ScrollArea>
      </div>
    </div>
  );
};
