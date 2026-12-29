import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { AlertCircleIcon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { RuntimeIcon } from '@/components/sites/RuntimeIcon';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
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
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { Spinner } from '@/components/ui/spinner';
import { useI18n } from '@/lib/i18n';
import {
  getActiveScopePreset,
  getSelectedRiskWarnings,
  type MCPScopeDefinition,
  type MCPScopeDomainGroup,
  type MCPScopePreset,
} from '@/lib/mcpScopes';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import type { Site } from '@/types';

interface Props {
  editingSite: Site | null;
  editingSiteGroupLabel?: string;
  selectedScopes: string[];
  allowedRootsInput: string;
  allowUnrestrictedRoots: boolean;
  suggestedRoots: string[];
  expiresAt: string;
  permSaveError: string;
  permSubmitted: boolean;
  needsFileRoots: boolean;
  parsedAllowedRoots: string[];
  isUnrestrictedRootsBlocked: boolean;
  expiresAtInPast: boolean;
  savingPerm: boolean;
  showSaveSpinner: boolean;
  pluginScopes: readonly MCPScopeDefinition[];
  scopeGroups: readonly MCPScopeDomainGroup[];
  scopePresets: readonly MCPScopePreset[];
  onClosePermModal: () => void;
  onChangeSelectedScopes: (scopes: string[]) => void;
  onSetScopeChecked: (scopeId: string, checked: boolean) => void;
  onChangeAllowedRootsInput: (value: string) => void;
  onChangeAllowUnrestrictedRoots: (checked: boolean) => void;
  onAppendSuggestedRoot: (rootPath: string) => void;
  onChangeExpiresAt: (value: string) => void;
  onSetExpiryPresetHours: (hours: number | null) => void;
  onSubmitPerm: (e: React.FormEvent) => void;

  keyActionConfirm: 'rotate' | 'disable' | null;
  onCloseKeyConfirm: () => void;
  onConfirmKeyAction: (action: 'rotate' | 'disable') => void;

  revokePermTarget: Site | null;
  revokingPerm: boolean;
  onCloseRevokeConfirm: () => void;
  onConfirmRevokePerm: (site: Site) => Promise<void>;
}

export const MCPSitePermissionDialogs: React.FC<Props> = ({
  editingSite,
  editingSiteGroupLabel,
  selectedScopes,
  allowedRootsInput,
  allowUnrestrictedRoots,
  suggestedRoots,
  expiresAt,
  permSaveError,
  permSubmitted,
  needsFileRoots,
  parsedAllowedRoots,
  isUnrestrictedRootsBlocked,
  expiresAtInPast,
  savingPerm,
  showSaveSpinner,
  pluginScopes,
  scopeGroups,
  scopePresets,
  onClosePermModal,
  onChangeSelectedScopes,
  onSetScopeChecked,
  onChangeAllowedRootsInput,
  onChangeAllowUnrestrictedRoots,
  onAppendSuggestedRoot,
  onChangeExpiresAt,
  onSetExpiryPresetHours,
  onSubmitPerm,
  keyActionConfirm,
  onCloseKeyConfirm,
  onConfirmKeyAction,
  revokePermTarget,
  revokingPerm,
  onCloseRevokeConfirm,
  onConfirmRevokePerm,
}) => {
  const { t } = useI18n();
  const activePreset = getActiveScopePreset(scopePresets, selectedScopes);
  const riskWarnings = getSelectedRiskWarnings(pluginScopes, selectedScopes);

  return (
    <>
      <Dialog
        open={Boolean(editingSite)}
        onOpenChange={(open) => {
          if (!open) onClosePermModal();
        }}
      >
        <DialogContent className="max-h-[90vh] sm:max-w-2xl" data-testid="mcp-site-perm-modal">
          <DialogHeader>
            <DialogTitle className="flex flex-wrap items-center gap-2">
              {editingSite && <RuntimeIcon runtime={editingSite.runtime} className="size-4" />}
              <span>{t('mcp.perm_modal_title', { name: editingSite?.name || '' })}</span>
              {editingSite && (
                <Badge variant="secondary" className="text-3xs">
                  {getRuntimeMeta(editingSite.runtime, t).label}
                </Badge>
              )}
              {editingSiteGroupLabel && (
                <Badge variant="outline" className="text-3xs">
                  {editingSiteGroupLabel}
                </Badge>
              )}
            </DialogTitle>
            {editingSite?.endpoint && (
              <DialogDescription
                className="font-mono text-2xs break-all"
                data-testid="mcp-site-perm-modal-endpoint"
              >
                {editingSite.endpoint}
              </DialogDescription>
            )}
          </DialogHeader>

          <form onSubmit={onSubmitPerm} className="flex flex-col gap-4">
            {permSaveError && (
              <Alert variant="destructive" data-testid="mcp-site-perm-error">
                <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                <AlertDescription>{permSaveError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup>
              <FieldSet>
                <div className="flex flex-col gap-2">
                  <FieldLegend variant="label" className="mb-0">
                    {t('mcp.col_scopes')}
                  </FieldLegend>
                  <div
                    className="flex flex-wrap items-center gap-2"
                    data-testid="mcp-scope-presets"
                  >
                    {scopePresets.map((preset) => {
                      const isActive = activePreset === preset.id;
                      return (
                        <Button
                          key={preset.id}
                          type="button"
                          size="xs"
                          variant={isActive ? 'default' : 'outline'}
                          data-testid={preset.testId}
                          aria-pressed={isActive}
                          onClick={() => onChangeSelectedScopes([...preset.scopes])}
                        >
                          {t(preset.labelKey)}
                        </Button>
                      );
                    })}
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="mcp-scopes-clear"
                      onClick={() => onChangeSelectedScopes([])}
                    >
                      {t('mcp.clear_scopes')}
                    </Button>
                  </div>
                </div>

                <div
                  className="grid grid-cols-1 gap-3 sm:grid-cols-2"
                  data-testid="mcp-scope-domain-groups"
                >
                  {scopeGroups.map((group) => (
                    <div
                      key={group.id}
                      data-testid={`mcp-scope-group-${group.id}`}
                      className="flex flex-col gap-2 rounded-lg border border-border/80 bg-muted/30 p-3"
                    >
                      <h4 className="text-xs font-semibold text-foreground">{t(group.titleKey)}</h4>
                      <div className="grid grid-cols-2 gap-2">
                        {group.scopes.map((sc) => (
                          <div
                            key={sc.id}
                            className="flex items-center gap-2"
                            title={t(sc.descKey)}
                          >
                            <Checkbox
                              id={`mcp-scope-check-${sc.id}`}
                              data-testid={`mcp-scope-${sc.id}`}
                              checked={selectedScopes.includes(sc.id)}
                              onCheckedChange={(checked) => onSetScopeChecked(sc.id, checked)}
                            />
                            <FieldLabel
                              htmlFor={`mcp-scope-check-${sc.id}`}
                              className={cn(
                                'cursor-pointer font-mono text-2xs font-normal',
                                sc.highRisk && 'font-medium text-destructive'
                              )}
                            >
                              {sc.label}
                            </FieldLabel>
                          </div>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>

                {riskWarnings.length > 0 && (
                  <Alert variant="warning" className="p-3" data-testid="mcp-high-risk-warnings">
                    <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                    <AlertTitle>{t('mcp.high_risk_warnings_title')}</AlertTitle>
                    <AlertDescription>
                      <ul className="mt-1 flex list-disc flex-col gap-1 pl-4 text-2xs">
                        {riskWarnings.map((item) => (
                          <li key={item.id} data-testid={item.testId}>
                            <code className="font-mono font-semibold">{item.id}</code> —{' '}
                            {t(item.warningKey)}
                          </li>
                        ))}
                      </ul>
                    </AlertDescription>
                  </Alert>
                )}
              </FieldSet>

              <Field>
                <FieldLabel htmlFor="mcp-site-allowed-roots-input">
                  {t('mcp.allowed_roots')}
                </FieldLabel>
                <Input
                  id="mcp-site-allowed-roots-input"
                  size="sm"
                  className="font-mono"
                  data-testid="mcp-site-allowed-roots"
                  aria-invalid={permSubmitted && isUnrestrictedRootsBlocked ? true : undefined}
                  value={allowedRootsInput}
                  onChange={(e) => onChangeAllowedRootsInput(e.target.value)}
                  placeholder={suggestedRoots[0] || '/var/www/html, /tmp'}
                />
                {needsFileRoots && (
                  <FieldDescription>{t('mcp.allowed_roots_guide')}</FieldDescription>
                )}
                {needsFileRoots && parsedAllowedRoots.length === 0 && (
                  <div className="mt-2 flex flex-col gap-2">
                    <Alert
                      id="mcp-unrestricted-roots-warning"
                      variant="destructive"
                      data-testid="mcp-unrestricted-roots-warning"
                    >
                      <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
                      <AlertDescription>{t('mcp.unrestricted_roots_warning')}</AlertDescription>
                    </Alert>
                    <Field orientation="horizontal">
                      <Checkbox
                        id="mcp-allow-all-roots-check"
                        data-testid="mcp-allow-all-roots"
                        aria-describedby="mcp-unrestricted-roots-warning"
                        checked={allowUnrestrictedRoots}
                        onCheckedChange={(checked) => onChangeAllowUnrestrictedRoots(checked)}
                      />
                      <FieldLabel
                        htmlFor="mcp-allow-all-roots-check"
                        className="font-normal text-destructive"
                      >
                        {t('mcp.allow_unrestricted_roots_confirm')}
                      </FieldLabel>
                    </Field>
                    {permSubmitted && isUnrestrictedRootsBlocked && (
                      <FieldError data-testid="mcp-roots-field-error">
                        {t('mcp.roots_required_toast')}
                      </FieldError>
                    )}
                  </div>
                )}
                {suggestedRoots.length > 0 && (
                  <div className="flex flex-wrap items-center gap-1 pt-1">
                    {suggestedRoots.map((r) => (
                      <Button
                        key={r}
                        type="button"
                        size="xs"
                        variant="ghost"
                        className="font-mono text-3xs text-muted-foreground hover:text-foreground"
                        onClick={() => onAppendSuggestedRoot(r)}
                      >
                        + {r}
                      </Button>
                    ))}
                  </div>
                )}
              </Field>

              <Field>
                <FieldLabel htmlFor="mcp-site-expires-input">{t('mcp.expires_at')}</FieldLabel>
                <Input
                  id="mcp-site-expires-input"
                  size="sm"
                  type="datetime-local"
                  aria-invalid={expiresAtInPast}
                  data-testid="mcp-site-expires-at"
                  value={expiresAt}
                  onChange={(e) => onChangeExpiresAt(e.target.value)}
                />
                {expiresAtInPast && (
                  <FieldError data-testid="mcp-expires-field-error">{t('mcp.expired')}</FieldError>
                )}
                <div className="flex flex-wrap items-center gap-1 pt-1">
                  {[
                    { label: '+1h', hours: 1 },
                    { label: '+24h', hours: 24 },
                    { label: '+7d', hours: 24 * 7 },
                    { label: t('mcp.no_expiry'), hours: null },
                  ].map((preset) => (
                    <Button
                      key={preset.label}
                      type="button"
                      size="xs"
                      variant="ghost"
                      className="font-mono text-3xs text-muted-foreground hover:text-foreground"
                      onClick={() => onSetExpiryPresetHours(preset.hours)}
                    >
                      {preset.label}
                    </Button>
                  ))}
                </div>
              </Field>
            </FieldGroup>

            <DialogFooter>
              <Button type="button" variant="outline" size="sm" onClick={onClosePermModal}>
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                size="sm"
                data-testid="mcp-site-perm-submit"
                disabled={savingPerm}
              >
                {showSaveSpinner && <Spinner data-icon="inline-start" />}
                {t('mcp.save_auth')}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={keyActionConfirm !== null}
        onOpenChange={(open) => {
          if (!open) onCloseKeyConfirm();
        }}
      >
        <AlertDialogContent data-testid="mcp-key-action-confirm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {keyActionConfirm === 'rotate'
                ? t('mcp.rotate_key_confirm_title')
                : t('mcp.disable_key_confirm_title')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {keyActionConfirm === 'rotate'
                ? t('mcp.rotate_key_confirm_desc')
                : t('mcp.disable_key_confirm_desc')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={onCloseKeyConfirm}>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="mcp-key-action-confirm-btn"
              onClick={() => {
                if (keyActionConfirm) {
                  onConfirmKeyAction(keyActionConfirm);
                }
              }}
            >
              {keyActionConfirm === 'rotate' ? t('mcp.rotate_key') : t('mcp.disable_key')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={Boolean(revokePermTarget)}
        onOpenChange={(open) => {
          if (!open && !revokingPerm) onCloseRevokeConfirm();
        }}
      >
        <AlertDialogContent data-testid="mcp-revoke-site-perm-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('mcp.revoke_perm_title', { name: revokePermTarget?.name || '' })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('mcp.revoke_perm_desc', { name: revokePermTarget?.name || '' })}
            </AlertDialogDescription>
            {revokePermTarget?.endpoint && (
              <div
                className="font-mono text-2xs break-all text-muted-foreground"
                data-testid="mcp-revoke-site-perm-endpoint"
              >
                {revokePermTarget.endpoint}
              </div>
            )}
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={revokingPerm} onClick={onCloseRevokeConfirm}>
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={revokingPerm}
              data-testid="mcp-confirm-revoke-site-perm-btn"
              onClick={async () => {
                if (!revokePermTarget) return;
                await onConfirmRevokePerm(revokePermTarget);
              }}
            >
              {revokingPerm && <Spinner data-icon="inline-start" />}
              {t('mcp.revoke')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
};
