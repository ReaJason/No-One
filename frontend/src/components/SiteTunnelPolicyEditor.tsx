import React, {
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
} from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  Delete02Icon,
  PlusSignIcon,
  RefreshIcon,
  Shield01Icon,
} from '@hugeicons/core-free-icons';

import { api, formatErrorHint } from '@/api';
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
import { Field, FieldDescription, FieldGroup, FieldLabel } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { pushToast } from '@/components/ui/toast';
import { useI18n } from '@/lib/i18n';
import { isTunnelCapableRuntime } from '@/lib/siteProxy';
import { formatLocalDateTime } from '@/lib/time';
import type { RuntimeType, SiteTunnelPolicy, TunnelPolicyMode, TunnelPolicyRule } from '@/types';

export interface SiteTunnelPolicyEditorHandle {
  isDirty: () => boolean;
  saveIfDirty: () => Promise<boolean>;
}

interface Props {
  siteId: string;
  runtime: RuntimeType;
  disabled?: boolean;
  onDirtyChange?: (dirty: boolean) => void;
}

interface RuleRow extends TunnelPolicyRule {
  rowId: number;
}

const DEFAULT_POLICY: Omit<SiteTunnelPolicy, 'site_id'> = {
  policy_mode: 'allow_all',
  rules: [],
  max_concurrent_streams: 64,
  max_streams_per_client: 32,
};

function serializeTunnelPolicy(
  policyMode: TunnelPolicyMode,
  rules: readonly TunnelPolicyRule[],
  maxConcurrentStreams: string,
  maxStreamsPerClient: string
): string {
  return JSON.stringify([
    policyMode,
    rules.map(({ action, target, ports, note }) => ({
      action,
      target: target.trim(),
      ports: (ports || '').trim(),
      note: (note || '').trim(),
    })),
    maxConcurrentStreams.trim(),
    maxStreamsPerClient.trim(),
  ]);
}

export const SiteTunnelPolicyEditor = React.forwardRef<SiteTunnelPolicyEditorHandle, Props>(
  function SiteTunnelPolicyEditor({ siteId, runtime, disabled = false, onDirtyChange }, ref) {
    const { t } = useI18n();
    const supported = isTunnelCapableRuntime(runtime);

    const [loading, setLoading] = useState(false);
    const [saving, setSaving] = useState(false);
    const [resetting, setResetting] = useState(false);
    const [resetConfirmOpen, setResetConfirmOpen] = useState(false);
    const [error, setError] = useState('');
    const [policyMode, setPolicyMode] = useState<TunnelPolicyMode>('allow_all');
    const [rules, setRules] = useState<RuleRow[]>([]);
    const [maxConcurrentStreams, setMaxConcurrentStreams] = useState('64');
    const [maxStreamsPerClient, setMaxStreamsPerClient] = useState('32');
    const [savedSnapshot, setSavedSnapshot] = useState('');
    const [updatedAt, setUpdatedAt] = useState<string | undefined>(undefined);
    const [nextRowId, setNextRowId] = useState(1);

    const applyPolicy = useCallback((policy: Omit<SiteTunnelPolicy, 'site_id'>) => {
      const nextMode: TunnelPolicyMode = policy.policy_mode || 'allow_all';
      const incoming = Array.isArray(policy.rules) ? policy.rules : [];
      const nextRules: RuleRow[] = incoming.map((rule, idx) => ({
        rowId: idx + 1,
        action: rule.action === 'deny' ? 'deny' : 'allow',
        target: rule.target || '',
        ports: rule.ports || '',
        note: rule.note || '',
      }));
      const nextMaxStreams = String(policy.max_concurrent_streams || 64);
      const nextMaxPerClient = String(policy.max_streams_per_client || 32);
      setPolicyMode(nextMode);
      setRules(nextRules);
      setNextRowId(incoming.length + 1);
      setMaxConcurrentStreams(nextMaxStreams);
      setMaxStreamsPerClient(nextMaxPerClient);
      setSavedSnapshot(
        serializeTunnelPolicy(nextMode, nextRules, nextMaxStreams, nextMaxPerClient)
      );
      setUpdatedAt(policy.updated_at);
    }, []);

    const reqSeqRef = useRef(0);
    const siteIdRef = useRef(siteId);
    siteIdRef.current = siteId;

    const loadPolicy = useCallback(async () => {
      if (!siteId || !supported) return;
      const seq = ++reqSeqRef.current;
      const requestedSiteId = siteId;
      setLoading(true);
      setError('');
      try {
        const policy = await api.getSiteTunnelPolicy(requestedSiteId);
        if (seq !== reqSeqRef.current || siteIdRef.current !== requestedSiteId) return;
        applyPolicy(policy);
      } catch (err) {
        if (seq !== reqSeqRef.current || siteIdRef.current !== requestedSiteId) return;
        setError(formatErrorHint(err));
      } finally {
        if (seq === reqSeqRef.current && siteIdRef.current === requestedSiteId) {
          setLoading(false);
        }
      }
    }, [siteId, supported, applyPolicy]);

    const invalidatePending = useCallback(() => {
      reqSeqRef.current++;
    }, []);

    useEffect(() => {
      void loadPolicy();
      return () => {
        invalidatePending();
      };
    }, [loadPolicy, invalidatePending]);

    const handleAddRule = () => {
      const defaultAction: 'allow' | 'deny' = policyMode === 'allowlist' ? 'allow' : 'deny';
      setRules((prev) => [
        ...prev,
        { rowId: nextRowId, action: defaultAction, target: '', ports: '', note: '' },
      ]);
      setNextRowId((id) => id + 1);
    };

    const handleUpdateRule = (rowId: number, patch: Partial<TunnelPolicyRule>) => {
      setRules((prev) => prev.map((r) => (r.rowId === rowId ? { ...r, ...patch } : r)));
    };

    const handleRemoveRule = (rowId: number) => {
      setRules((prev) => prev.filter((r) => r.rowId !== rowId));
    };

    const handleSave = useCallback(async (): Promise<boolean> => {
      setError('');
      for (const rule of rules) {
        if (!rule.target.trim()) {
          setError(t('tunnel_policy.rule_target_required'));
          return false;
        }
      }
      const maxStreams = Number.parseInt(maxConcurrentStreams, 10);
      const maxPerClient = Number.parseInt(maxStreamsPerClient, 10);
      if (
        !Number.isFinite(maxStreams) ||
        maxStreams < 1 ||
        maxStreams > 4096 ||
        !Number.isFinite(maxPerClient) ||
        maxPerClient < 1 ||
        maxPerClient > 4096
      ) {
        setError(t('tunnel_proxies.settings_range_error'));
        return false;
      }

      const saveSiteId = siteId;
      const seq = ++reqSeqRef.current;
      setSaving(true);
      try {
        const saved = await api.updateSiteTunnelPolicy(saveSiteId, {
          policy_mode: policyMode,
          rules: rules.map(({ action, target, ports, note }) => ({
            action,
            target: target.trim(),
            ...(ports?.trim() ? { ports: ports.trim() } : {}),
            ...(note?.trim() ? { note: note.trim() } : {}),
          })),
          max_concurrent_streams: maxStreams,
          max_streams_per_client: maxPerClient,
        });
        if (seq !== reqSeqRef.current || siteIdRef.current !== saveSiteId) return false;
        applyPolicy(saved);
        pushToast(t('tunnel_policy.toast_saved'), 'success');
        return true;
      } catch (err) {
        if (seq !== reqSeqRef.current || siteIdRef.current !== saveSiteId) return false;
        setError(formatErrorHint(err));
        return false;
      } finally {
        if (seq === reqSeqRef.current && siteIdRef.current === saveSiteId) {
          setSaving(false);
        }
      }
    }, [applyPolicy, maxConcurrentStreams, maxStreamsPerClient, policyMode, rules, siteId, t]);

    const dirty = useMemo(() => {
      if (!supported || disabled || loading || !savedSnapshot) return false;
      return (
        serializeTunnelPolicy(policyMode, rules, maxConcurrentStreams, maxStreamsPerClient) !==
        savedSnapshot
      );
    }, [
      supported,
      disabled,
      loading,
      savedSnapshot,
      policyMode,
      rules,
      maxConcurrentStreams,
      maxStreamsPerClient,
    ]);

    useEffect(() => {
      onDirtyChange?.(dirty);
    }, [dirty, onDirtyChange]);

    useEffect(() => {
      return () => {
        onDirtyChange?.(false);
      };
    }, [onDirtyChange]);

    useImperativeHandle(
      ref,
      () => ({
        isDirty: () => dirty,
        saveIfDirty: async () => {
          if (!supported || disabled || loading || !dirty) return true;
          return handleSave();
        },
      }),
      [dirty, supported, disabled, loading, handleSave]
    );

    const handleReset = async () => {
      setError('');
      const resetSiteId = siteId;
      const seq = ++reqSeqRef.current;
      setResetting(true);
      try {
        const next = await api.deleteSiteTunnelPolicy(resetSiteId);
        if (seq !== reqSeqRef.current || siteIdRef.current !== resetSiteId) return;
        applyPolicy(next || DEFAULT_POLICY);
        setResetConfirmOpen(false);
        pushToast(t('tunnel_policy.toast_reset'), 'info');
      } catch (err) {
        if (seq !== reqSeqRef.current || siteIdRef.current !== resetSiteId) return;
        setError(formatErrorHint(err));
        setResetConfirmOpen(false);
      } finally {
        if (seq === reqSeqRef.current && siteIdRef.current === resetSiteId) {
          setResetting(false);
        }
      }
    };

    const modeDescription =
      policyMode === 'allowlist'
        ? t('tunnel_policy.mode_allowlist_desc')
        : policyMode === 'denylist'
          ? t('tunnel_policy.mode_denylist_desc')
          : t('tunnel_policy.mode_allow_all_desc');

    if (!supported) {
      return (
        <Alert data-testid="tunnel-policy-unsupported">
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} />
          <AlertDescription>{t('tunnel_policy.unsupported_runtime')}</AlertDescription>
        </Alert>
      );
    }

    return (
      <div className="flex flex-col gap-4" data-testid="site-tunnel-policy-editor">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex flex-col gap-1">
            <div className="flex items-center gap-2 text-xs font-semibold text-foreground">
              <HugeiconsIcon icon={Shield01Icon} strokeWidth={2} className="size-4 text-primary" />
              <span>{t('tunnel_policy.title')}</span>
            </div>
            <p className="text-xs text-muted-foreground">{t('tunnel_policy.subtitle')}</p>
          </div>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            disabled={loading || saving || resetting}
            onClick={() => void loadPolicy()}
            data-testid="tunnel-policy-refresh-btn"
          >
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('common.refresh')}
          </Button>
        </div>

        {error && (
          <Alert variant="destructive" data-testid="tunnel-policy-error">
            <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}

        {loading ? (
          <div className="flex items-center gap-2 py-6 text-xs text-muted-foreground">
            <Spinner className="size-4" />
            <span>{t('common.loading')}</span>
          </div>
        ) : (
          <FieldGroup className="gap-4">
            <Field>
              <FieldLabel htmlFor="tunnel-policy-mode-select">
                {t('tunnel_policy.mode_label')}
              </FieldLabel>
              <NativeSelect
                id="tunnel-policy-mode-select"
                size="sm"
                className="w-full"
                data-testid="tunnel-policy-mode-select"
                disabled={disabled || saving || resetting}
                value={policyMode}
                onChange={(e) => {
                  const nextMode = e.target.value as TunnelPolicyMode;
                  setPolicyMode(nextMode);
                  if (nextMode === 'allowlist' || nextMode === 'denylist') {
                    const defaultAction: 'allow' | 'deny' =
                      nextMode === 'allowlist' ? 'allow' : 'deny';
                    setRules((prev) => prev.map((r) => ({ ...r, action: defaultAction })));
                  }
                }}
              >
                <NativeSelectOption value="allow_all">
                  {t('tunnel_policy.mode_allow_all')}
                </NativeSelectOption>
                <NativeSelectOption value="allowlist">
                  {t('tunnel_policy.mode_allowlist')}
                </NativeSelectOption>
                <NativeSelectOption value="denylist">
                  {t('tunnel_policy.mode_denylist')}
                </NativeSelectOption>
              </NativeSelect>
              <FieldDescription>{modeDescription}</FieldDescription>
            </Field>

            <div className="flex flex-col gap-3 rounded-3xl border border-border bg-card p-4">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-foreground">
                  {t('tunnel_policy.rules_title')}
                </span>
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={disabled || saving || resetting}
                  data-testid="tunnel-policy-add-rule-btn"
                  onClick={handleAddRule}
                >
                  <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
                  {t('tunnel_policy.add_rule')}
                </Button>
              </div>

              {rules.length === 0 ? (
                <p
                  className="text-xs text-muted-foreground"
                  data-testid="tunnel-policy-rules-empty"
                >
                  {t('tunnel_policy.rules_empty')}
                </p>
              ) : (
                <div className="flex flex-col gap-2" data-testid="tunnel-policy-rules-list">
                  {rules.map((rule, idx) => (
                    <div
                      key={rule.rowId}
                      className="grid grid-cols-1 gap-2 rounded-lg border border-border/70 bg-muted/20 p-3 sm:grid-cols-[110px_1fr_140px_1fr_auto]"
                      data-testid={`tunnel-policy-rule-row-${idx}`}
                    >
                      <NativeSelect
                        size="sm"
                        aria-label={t('tunnel_policy.rule_action')}
                        data-testid={`tunnel-policy-rule-action-${idx}`}
                        value={rule.action}
                        disabled={disabled || saving || resetting}
                        onChange={(e) =>
                          handleUpdateRule(rule.rowId, {
                            action: e.target.value as 'allow' | 'deny',
                          })
                        }
                      >
                        <NativeSelectOption value="allow">
                          {t('tunnel_policy.rule_action_allow')}
                        </NativeSelectOption>
                        <NativeSelectOption value="deny">
                          {t('tunnel_policy.rule_action_deny')}
                        </NativeSelectOption>
                      </NativeSelect>
                      <Input
                        size="sm"
                        className="font-mono text-xs"
                        aria-label={t('tunnel_policy.rule_target')}
                        data-testid={`tunnel-policy-rule-target-${idx}`}
                        value={rule.target}
                        disabled={disabled || saving || resetting}
                        placeholder={t('tunnel_policy.rule_target_placeholder')}
                        onChange={(e) => handleUpdateRule(rule.rowId, { target: e.target.value })}
                      />
                      <Input
                        size="sm"
                        className="font-mono text-xs"
                        aria-label={t('tunnel_policy.rule_ports')}
                        data-testid={`tunnel-policy-rule-ports-${idx}`}
                        value={rule.ports || ''}
                        disabled={disabled || saving || resetting}
                        placeholder={t('tunnel_policy.rule_ports_placeholder')}
                        onChange={(e) => handleUpdateRule(rule.rowId, { ports: e.target.value })}
                      />
                      <Input
                        size="sm"
                        className="text-xs"
                        aria-label={t('tunnel_policy.rule_note')}
                        data-testid={`tunnel-policy-rule-note-${idx}`}
                        value={rule.note || ''}
                        disabled={disabled || saving || resetting}
                        placeholder={t('tunnel_policy.rule_note_placeholder')}
                        onChange={(e) => handleUpdateRule(rule.rowId, { note: e.target.value })}
                      />
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        aria-label={t('common.delete')}
                        data-testid={`tunnel-policy-rule-remove-${idx}`}
                        disabled={disabled || saving || resetting}
                        onClick={() => handleRemoveRule(rule.rowId)}
                      >
                        <HugeiconsIcon icon={Delete02Icon} strokeWidth={2} />
                      </Button>
                    </div>
                  ))}
                </div>
              )}
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="tunnel-policy-max-streams">
                  {t('tunnel_policy.max_concurrent_streams')}
                </FieldLabel>
                <Input
                  id="tunnel-policy-max-streams"
                  size="sm"
                  type="number"
                  min={1}
                  max={4096}
                  className="font-mono"
                  data-testid="tunnel-policy-max-streams"
                  disabled={disabled || saving || resetting}
                  value={maxConcurrentStreams}
                  onChange={(e) => setMaxConcurrentStreams(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="tunnel-policy-max-per-client">
                  {t('tunnel_policy.max_streams_per_client')}
                </FieldLabel>
                <Input
                  id="tunnel-policy-max-per-client"
                  size="sm"
                  type="number"
                  min={1}
                  max={4096}
                  className="font-mono"
                  data-testid="tunnel-policy-max-per-client"
                  disabled={disabled || saving || resetting}
                  value={maxStreamsPerClient}
                  onChange={(e) => setMaxStreamsPerClient(e.target.value)}
                />
              </Field>
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-3">
              <span className="font-mono text-caption text-muted-foreground">
                {updatedAt
                  ? t('tunnel_policy.updated_at', { time: formatLocalDateTime(updatedAt) })
                  : ''}
              </span>
              <div className="flex items-center gap-2">
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  disabled={disabled || saving || resetting}
                  data-testid="tunnel-policy-reset-btn"
                  onClick={() => setResetConfirmOpen(true)}
                >
                  {resetting && <Spinner data-icon="inline-start" />}
                  {t('tunnel_policy.reset_btn')}
                </Button>
                <Button
                  type="button"
                  size="xs"
                  disabled={disabled || saving || resetting}
                  data-testid="tunnel-policy-save-btn"
                  onClick={() => void handleSave()}
                >
                  {saving && <Spinner data-icon="inline-start" />}
                  {t('tunnel_policy.save_btn')}
                </Button>
              </div>
            </div>
          </FieldGroup>
        )}

        <AlertDialog
          open={resetConfirmOpen}
          onOpenChange={(nextOpen) => {
            if (!nextOpen && !resetting) setResetConfirmOpen(false);
          }}
        >
          <AlertDialogContent data-testid="tunnel-policy-reset-confirm-dialog">
            <AlertDialogHeader>
              <AlertDialogTitle>{t('tunnel_policy.reset_confirm_title')}</AlertDialogTitle>
              <AlertDialogDescription>
                {t('tunnel_policy.reset_confirm_desc')}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel disabled={resetting}>{t('common.cancel')}</AlertDialogCancel>
              <AlertDialogAction
                variant="destructive"
                disabled={resetting}
                data-testid="tunnel-policy-reset-confirm-btn"
                onClick={(e) => {
                  e.preventDefault();
                  void handleReset();
                }}
              >
                {resetting && <Spinner data-icon="inline-start" />}
                {t('common.reset')}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </div>
    );
  }
);
