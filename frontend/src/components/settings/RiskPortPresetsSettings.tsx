import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { Add01Icon, Delete02Icon, PencilEdit01Icon, RefreshIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { api, classifyError, formatErrorHint, type AppError } from '@/api';
import { ErrorFeedbackPanel } from '@/components/ErrorFeedbackPanel';
import { EmptyState } from '@/components/empty/EmptyState';
import { DiagnosticsWireframe } from '@/components/empty/EmptyWireframes';
import { FailedState } from '@/components/empty/FailedState';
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
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { SegmentedControl, SegmentedControlItem } from '@/components/ui/segmented-control';
import { Skeleton } from '@/components/ui/skeleton';
import { Spinner } from '@/components/ui/spinner';
import { Textarea } from '@/components/ui/textarea';
import { pushToast } from '@/components/ui/toast';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n, type I18nKey } from '@/lib/i18n';
import {
  MAX_PRESET_PORTS,
  formatPresetDisplayName,
  parsePortsExprPreview,
} from '@/lib/portScanPresets';
import { postSyncMessage, subscribeSyncMessages } from '@/lib/windowSync';
import type { RiskPortPreset } from '@/types';

type PresetRiskLevel = RiskPortPreset['risk_level'];

const RISK_LABEL_KEY: Record<PresetRiskLevel, I18nKey> = {
  critical: 'portscan.risk_critical',
  high: 'portscan.risk_high',
  medium: 'portscan.risk_medium',
};

function riskBadgeClass(level: PresetRiskLevel): string {
  switch (level) {
    case 'critical':
      return 'border-destructive/30 bg-destructive/15 text-destructive';
    case 'high':
      return 'border-status-warn/30 bg-status-warn/15 text-status-warn';
    default:
      return 'border-primary/30 bg-primary/15 text-primary';
  }
}

export const RiskPortPresetsSettings: React.FC = () => {
  const { t, locale } = useI18n();
  const [presets, setPresets] = useState<RiskPortPreset[]>([]);
  const [loading, setLoading] = useState(true);
  const [loadErrorRaw, setLoadErrorRaw] = useState<unknown>(null);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingPreset, setEditingPreset] = useState<RiskPortPreset | null>(null);
  const [formName, setFormName] = useState('');
  const [formRisk, setFormRisk] = useState<PresetRiskLevel>('high');
  const [formPortsExpr, setFormPortsExpr] = useState('');
  const [formDesc, setFormDesc] = useState('');
  const [formErrorRaw, setFormErrorRaw] = useState<unknown>(null);
  const [saving, setSaving] = useState(false);
  const showSaveSpinner = useDelayedLoading(saving);

  const [deleteTarget, setDeleteTarget] = useState<RiskPortPreset | null>(null);
  const [deleting, setDeleting] = useState(false);

  const [resetOpen, setResetOpen] = useState(false);
  const [resetting, setResetting] = useState(false);
  const showResetSpinner = useDelayedLoading(resetting);

  const loadError: AppError | null = useMemo(
    () => (loadErrorRaw ? classifyError(loadErrorRaw, locale) : null),
    [loadErrorRaw, locale]
  );
  const formError: AppError | null = useMemo(
    () => (formErrorRaw ? classifyError(formErrorRaw, locale) : null),
    [formErrorRaw, locale]
  );

  const loadPresets = useCallback(async (showSkeleton = false) => {
    if (showSkeleton) setLoading(true);
    try {
      const res = await api.listPortScanPresets();
      setPresets(res.presets ?? []);
      setLoadErrorRaw(null);
    } catch (err) {
      setLoadErrorRaw(err);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void loadPresets(true);
  }, [loadPresets]);

  useEffect(() => {
    return subscribeSyncMessages((msg) => {
      if (msg.type === 'portscan-presets-changed') {
        void loadPresets(false);
      }
    });
  }, [loadPresets]);

  const parsedPreview = useMemo(() => parsePortsExprPreview(formPortsExpr), [formPortsExpr]);

  const openCreateDialog = () => {
    setEditingPreset(null);
    setFormName('');
    setFormRisk('high');
    setFormPortsExpr('');
    setFormDesc('');
    setFormErrorRaw(null);
    setDialogOpen(true);
  };

  const openEditDialog = (preset: RiskPortPreset) => {
    setEditingPreset(preset);
    setFormName(preset.name);
    setFormRisk(preset.risk_level);
    setFormPortsExpr(preset.ports.join(', '));
    setFormDesc(preset.description ?? '');
    setFormErrorRaw(null);
    setDialogOpen(true);
  };

  async function handleSave(ev: React.FormEvent) {
    ev.preventDefault();
    if (saving) return;
    const trimmedName = formName.trim();
    if (!trimmedName) {
      pushToast(t('settings.portscan_name_required'), 'error');
      return;
    }
    if (parsedPreview.errorKey === 'invalid_token') {
      pushToast(
        t('settings.portscan_ports_invalid', { token: parsedPreview.invalidToken ?? '' }),
        'error'
      );
      return;
    }
    if (parsedPreview.errorKey === 'too_many') {
      pushToast(t('settings.portscan_ports_too_many', { max: MAX_PRESET_PORTS }), 'error');
      return;
    }
    if (parsedPreview.ports.length === 0) {
      pushToast(t('settings.portscan_ports_required'), 'error');
      return;
    }

    setSaving(true);
    setFormErrorRaw(null);
    try {
      const payload = {
        name: trimmedName,
        description: formDesc.trim(),
        risk_level: formRisk,
        ports: parsedPreview.ports,
      };
      if (editingPreset) {
        const res = await api.updatePortScanPreset(editingPreset.id, payload);
        pushToast(t('settings.portscan_toast_updated', { name: res.preset.name }), 'success');
      } else {
        const res = await api.createPortScanPreset(payload);
        pushToast(t('settings.portscan_toast_created', { name: res.preset.name }), 'success');
      }
      setDialogOpen(false);
      await loadPresets(false);
      postSyncMessage({ type: 'portscan-presets-changed' });
    } catch (err) {
      setFormErrorRaw(err);
    } finally {
      setSaving(false);
    }
  }

  async function handleConfirmDelete() {
    if (!deleteTarget || deleting) return;
    setDeleting(true);
    try {
      await api.deletePortScanPreset(deleteTarget.id);
      pushToast(
        t('settings.portscan_toast_deleted', { name: formatPresetDisplayName(deleteTarget, t) }),
        'info'
      );
      setDeleteTarget(null);
      await loadPresets(false);
      postSyncMessage({ type: 'portscan-presets-changed' });
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setDeleting(false);
    }
  }

  async function handleConfirmReset() {
    if (resetting) return;
    setResetting(true);
    try {
      const res = await api.resetPortScanPresets();
      setLoadErrorRaw(null);
      setPresets(res.presets ?? []);
      setResetOpen(false);
      pushToast(t('settings.portscan_toast_reset'), 'info');
      postSyncMessage({ type: 'portscan-presets-changed' });
    } catch (err) {
      pushToast(formatErrorHint(err), 'error');
    } finally {
      setResetting(false);
    }
  }

  const totalUniquePorts = useMemo(() => {
    const set = new Set<number>();
    for (const p of presets) {
      for (const port of p.ports) set.add(port);
    }
    return set.size;
  }, [presets]);

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h2 className="font-heading text-base font-semibold tracking-tight text-foreground">
            <ZhHeadingText>{t('settings.tab_portscan')}</ZhHeadingText>
          </h2>
          <p className="text-xs leading-relaxed text-muted-foreground">
            {t('settings.portscan_desc', { count: presets.length, ports: totalUniquePorts })}
          </p>
        </div>

        <div className="flex shrink-0 items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            data-testid="settings-portscan-reset-btn"
            disabled={resetting}
            onClick={() => setResetOpen(true)}
          >
            {showResetSpinner ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            {t('settings.portscan_reset')}
          </Button>
          <Button
            type="button"
            size="sm"
            data-testid="settings-portscan-new-btn"
            onClick={openCreateDialog}
          >
            <HugeiconsIcon icon={Add01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('settings.portscan_add')}
          </Button>
        </div>
      </div>

      {loading ? (
        <div className="flex flex-col gap-3">
          <Skeleton className="h-20 w-full rounded-xl" />
          <Skeleton className="h-20 w-full rounded-xl" />
          <Skeleton className="h-20 w-full rounded-xl" />
        </div>
      ) : loadError ? (
        <FailedState
          size="card"
          title={loadError.title}
          error={loadError}
          onRetry={() => void loadPresets(true)}
          retrying={loading}
        />
      ) : presets.length === 0 ? (
        <EmptyState
          size="card"
          picture={<DiagnosticsWireframe accent locked={false} />}
          title={t('settings.portscan_empty_title')}
          description={t('settings.portscan_empty_desc')}
          actions={[
            {
              label: t('settings.portscan_add'),
              onClick: openCreateDialog,
              variant: 'primary',
            },
            {
              label: t('settings.portscan_reset'),
              onClick: () => setResetOpen(true),
              variant: 'secondary',
            },
          ]}
        />
      ) : (
        <div className="flex flex-col gap-3" data-testid="settings-portscan-list">
          {presets.map((preset) => {
            const displayName = formatPresetDisplayName(preset, t);
            const previewPorts = preset.ports.slice(0, 18);
            const extraCount = preset.ports.length - previewPorts.length;
            return (
              <div
                key={preset.id}
                data-testid={`settings-portscan-preset-${preset.id}`}
                className="flex flex-col gap-2 rounded-xl border border-border/80 bg-card p-4 transition-colors hover:border-border"
              >
                <div className="flex items-start justify-between gap-3">
                  <div className="flex min-w-0 flex-wrap items-center gap-2">
                    <span className="text-xs font-semibold text-foreground">{displayName}</span>
                    <Badge
                      variant="outline"
                      className={cn('text-[10px]', riskBadgeClass(preset.risk_level))}
                    >
                      {t(RISK_LABEL_KEY[preset.risk_level])}
                    </Badge>
                    <Badge variant="secondary" className="font-mono text-[10px] tabular-nums">
                      {t('settings.portscan_port_count', { count: preset.ports.length })}
                    </Badge>
                    {preset.builtin && (
                      <Badge variant="outline" className="text-[10px] text-muted-foreground">
                        {t('settings.portscan_builtin_badge')}
                      </Badge>
                    )}
                  </div>

                  <div className="flex shrink-0 items-center gap-1">
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      data-testid={`settings-portscan-edit-${preset.id}`}
                      onClick={() => openEditDialog(preset)}
                    >
                      <HugeiconsIcon
                        icon={PencilEdit01Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                      {t('common.edit')}
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      className="text-muted-foreground hover:text-destructive"
                      data-testid={`settings-portscan-delete-${preset.id}`}
                      onClick={() => setDeleteTarget(preset)}
                    >
                      <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('common.delete')}
                    </Button>
                  </div>
                </div>

                {preset.description && (
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    {preset.description}
                  </p>
                )}

                <div className="flex flex-wrap items-center gap-1">
                  {previewPorts.map((port) => (
                    <span
                      key={port}
                      className="rounded border border-border/70 bg-muted/40 px-2 py-0 font-mono text-[11px] leading-5 tabular-nums text-foreground"
                    >
                      {port}
                    </span>
                  ))}
                  {extraCount > 0 && (
                    <span className="px-1 font-mono text-[11px] text-muted-foreground">
                      +{extraCount}
                    </span>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}

      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="sm:max-w-md" data-testid="portscan-preset-dialog">
          <form onSubmit={(ev) => void handleSave(ev)} className="flex flex-col gap-4">
            <DialogHeader>
              <DialogTitle>
                {editingPreset
                  ? t('settings.portscan_dialog_edit_title')
                  : t('settings.portscan_dialog_create_title')}
              </DialogTitle>
              <DialogDescription>{t('settings.portscan_dialog_desc')}</DialogDescription>
            </DialogHeader>

            <FieldGroup>
              <Field>
                <FieldLabel htmlFor="portscan-preset-name">
                  {t('settings.portscan_field_name')}
                </FieldLabel>
                <Input
                  id="portscan-preset-name"
                  value={formName}
                  onChange={(e) => setFormName(e.target.value)}
                  placeholder={t('settings.portscan_field_name_placeholder')}
                  maxLength={64}
                  disabled={saving}
                  data-testid="portscan-preset-name-input"
                />
              </Field>

              <Field>
                <FieldLabel>{t('settings.portscan_field_risk')}</FieldLabel>
                <SegmentedControl
                  size="sm"
                  value={formRisk}
                  onValueChange={(next) => {
                    if (next === 'critical' || next === 'high' || next === 'medium') {
                      setFormRisk(next);
                    }
                  }}
                  data-testid="portscan-preset-risk-control"
                >
                  <SegmentedControlItem
                    value="critical"
                    data-testid="portscan-preset-risk-critical"
                  >
                    {t('portscan.risk_critical')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="high" data-testid="portscan-preset-risk-high">
                    {t('portscan.risk_high')}
                  </SegmentedControlItem>
                  <SegmentedControlItem value="medium" data-testid="portscan-preset-risk-medium">
                    {t('portscan.risk_medium')}
                  </SegmentedControlItem>
                </SegmentedControl>
              </Field>

              <Field>
                <FieldLabel htmlFor="portscan-preset-ports">
                  {t('settings.portscan_field_ports')}
                </FieldLabel>
                <Textarea
                  id="portscan-preset-ports"
                  rows={3}
                  value={formPortsExpr}
                  onChange={(e) => setFormPortsExpr(e.target.value)}
                  placeholder={t('settings.portscan_field_ports_placeholder')}
                  disabled={saving}
                  className="font-mono text-xs"
                  data-testid="portscan-preset-ports-input"
                />
                <FieldDescription>
                  {parsedPreview.errorKey === 'invalid_token' ? (
                    <span className="text-destructive">
                      {t('settings.portscan_ports_invalid', {
                        token: parsedPreview.invalidToken ?? '',
                      })}
                    </span>
                  ) : parsedPreview.errorKey === 'too_many' ? (
                    <span className="text-destructive">
                      {t('settings.portscan_ports_too_many', { max: MAX_PRESET_PORTS })}
                    </span>
                  ) : (
                    <span>
                      {t('settings.portscan_ports_parsed', { count: parsedPreview.ports.length })}
                    </span>
                  )}
                </FieldDescription>
              </Field>

              <Field>
                <FieldLabel htmlFor="portscan-preset-desc">
                  {t('settings.portscan_field_desc')}
                </FieldLabel>
                <Input
                  id="portscan-preset-desc"
                  value={formDesc}
                  onChange={(e) => setFormDesc(e.target.value)}
                  placeholder={t('settings.portscan_field_desc_placeholder')}
                  maxLength={200}
                  disabled={saving}
                  data-testid="portscan-preset-desc-input"
                />
              </Field>
            </FieldGroup>

            {formError && <ErrorFeedbackPanel error={formError} compact />}

            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={saving}
                onClick={() => setDialogOpen(false)}
              >
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                disabled={saving}
                data-testid="portscan-preset-save-btn"
              >
                {showSaveSpinner && <Spinner data-icon="inline-start" />}
                {t('common.save')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent data-testid="portscan-preset-delete-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('settings.portscan_delete_title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {deleteTarget
                ? t('settings.portscan_delete_desc', {
                    name: formatPresetDisplayName(deleteTarget, t),
                  })
                : ''}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deleting}
              data-testid="portscan-preset-delete-confirm-btn"
              onClick={() => void handleConfirmDelete()}
            >
              {t('common.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={resetOpen} onOpenChange={setResetOpen}>
        <AlertDialogContent data-testid="portscan-preset-reset-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('settings.portscan_reset_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('settings.portscan_reset_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={resetting}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={resetting}
              data-testid="portscan-preset-reset-confirm-btn"
              onClick={() => void handleConfirmReset()}
            >
              {t('settings.portscan_reset')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
};
