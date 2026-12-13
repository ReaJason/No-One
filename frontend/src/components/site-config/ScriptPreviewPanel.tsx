import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  CodeIcon,
  Copy01Icon,
  Download01Icon,
  Key01Icon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';

import { GuideStepsBox } from '@/components/site-config/GuideStepsBox';
import { JavaGenAdvancedForm } from '@/components/site-config/JavaGenAdvancedForm';
import { Button } from '@/components/ui/button';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { Spinner } from '@/components/ui/spinner';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { shortContractHash } from '@/lib/trafficProfile';
import type {
  GeneratedScript,
  JavaGenOptions,
  JavaPackerCategory,
  RuntimeType,
  Site,
} from '@/types';

function decodedBase64ByteLength(b64: string): number {
  const clean = b64.replace(/\s+/g, '');
  if (!clean) return 0;
  const padding = clean.endsWith('==') ? 2 : clean.endsWith('=') ? 1 : 0;
  return Math.max(0, Math.floor((clean.length * 3) / 4) - padding);
}

interface Props {
  isEdit: boolean;
  localSite: Site | null;
  runtime: RuntimeType;
  runtimeFilename: string;
  script: GeneratedScript | null;
  scriptLoading: boolean;
  scriptProfile: string;
  guideTab: string;
  onGuideTabChange: (tab: string) => void;
  rotatingKey: boolean;
  onOpenRotateConfirm: () => void;
  onRegenPsk: () => void;
  onCopyScript: () => void;
  onDownloadScript: () => void;
  onRetryScript: () => void;
  onChangeScriptProfile: (profileId: string) => void;
  javaGenAvailable: boolean;
  javaGenPackers: JavaPackerCategory[];
  javaGenServers: import('@/types').JavaGenServer[];
  javaGenMode: 'builtin' | 'advanced';
  javaOpts: JavaGenOptions;
  isJavaOptsDirty: boolean;
  hasGeneratedJavaOpts: boolean;
  onChangeJavaMode: (mode: 'builtin' | 'advanced') => void;
  onChangeJavaOpts: React.Dispatch<React.SetStateAction<JavaGenOptions>>;
  onGenerateJavaArtifact: () => void;
  /** Edit mode traffic profile sync state */
  editedProfileDirtyForScript: boolean;
  editedProfileValid: boolean;
  onRegenerateForEditedProfile: () => void;
  onApplyEditedProfileToSite?: () => void;
}

export const ScriptPreviewPanel: React.FC<Props> = ({
  isEdit,
  localSite,
  runtime,
  runtimeFilename,
  script,
  scriptLoading,
  scriptProfile,
  guideTab,
  onGuideTabChange,
  rotatingKey,
  onOpenRotateConfirm,
  onRegenPsk,
  onCopyScript,
  onDownloadScript,
  onRetryScript,
  onChangeScriptProfile,
  javaGenAvailable,
  javaGenPackers,
  javaGenServers,
  javaGenMode,
  javaOpts,
  isJavaOptsDirty,
  hasGeneratedJavaOpts,
  onChangeJavaMode,
  onChangeJavaOpts,
  onGenerateJavaArtifact,
  editedProfileDirtyForScript,
  editedProfileValid,
  onRegenerateForEditedProfile,
  onApplyEditedProfileToSite,
}) => {
  const { t } = useI18n();
  const showRotateSpinner = useDelayedLoading(rotatingKey);

  const primaryBinaryArtifact =
    script?.artifacts?.[0]?.encoding === 'base64' ? script.artifacts[0] : null;
  const primaryBinaryByteSize = primaryBinaryArtifact
    ? decodedBase64ByteLength(primaryBinaryArtifact.content)
    : 0;
  const previewSource = script?.preview_content || script?.content || '';

  const compiledHash = script?.traffic_profile_hash || script?.traffic_profile?.hash || '';
  const compiledProfileName = script?.traffic_profile?.name || '';
  const activeSiteHash = localSite?.traffic_profile_hash || localSite?.traffic_profile?.hash || '';
  const activeSiteProfileName = localSite?.traffic_profile?.name || '';
  const hashMismatchWithSite = Boolean(
    isEdit && activeSiteHash && compiledHash && activeSiteHash !== compiledHash
  );

  return (
    <div
      className="flex flex-col gap-3 lg:col-span-6 lg:min-h-0 lg:overflow-y-auto lg:pr-1"
      data-testid="create-site-script-panel"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="flex items-center gap-1.5 text-xs font-semibold text-foreground">
          <HugeiconsIcon icon={CodeIcon} strokeWidth={2} className="size-3.5 text-muted-foreground" />
          {t('modal.connector_script')}
          {compiledHash && (
            <TooltipLabel
              content={`${t('tp.script_hash_label')}: ${compiledHash}`}
              touchBehavior="tap"
            >
              <span
                tabIndex={0}
                className="rounded-sm bg-primary/10 px-1.5 py-0.5 font-mono text-[10px] font-normal text-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                data-testid="script-contract-hash"
              >
                {t('tp.script_hash_label')} {shortContractHash(compiledHash)}
              </span>
            </TooltipLabel>
          )}
        </span>
        <div className="flex items-center gap-1.5">
          {isEdit ? (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="rotate-key-btn"
              disabled={scriptLoading || rotatingKey || Boolean(localSite?.archived_at)}
              onClick={onOpenRotateConfirm}
            >
              {showRotateSpinner ? (
                <Spinner data-icon="inline-start" />
              ) : (
                <HugeiconsIcon icon={Key01Icon} strokeWidth={2} data-icon="inline-start" />
              )}
              {t('modal.rotate_key')}
            </Button>
          ) : (
            <Button
              type="button"
              size="xs"
              variant="ghost"
              data-testid="create-site-regen-psk"
              disabled={scriptLoading}
              onClick={onRegenPsk}
            >
              <HugeiconsIcon icon={Key01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('modal.new_psk')}
            </Button>
          )}
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="create-site-copy-script"
            disabled={!script || scriptLoading || script.artifacts?.[0]?.encoding === 'base64'}
            onClick={onCopyScript}
          >
            <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('common.copy')}
          </Button>
          <Button
            type="button"
            size="xs"
            variant="outline"
            data-testid="create-site-download-script"
            disabled={!script || scriptLoading}
            onClick={onDownloadScript}
          >
            <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('modal.download')}
          </Button>
        </div>
      </div>

      {/* Edit mode: explicit Online Connection Profile vs. Target Script Profile comparison & two-step sync */}
      {isEdit && localSite && (
        <div
          className="flex flex-col gap-2 rounded-md border border-border/70 bg-muted/20 p-2.5 text-[11px]"
          data-testid="edit-script-profile-status"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="font-medium text-foreground">{t('tp.online_vs_target_title')}</span>
            <Button
              type="button"
              size="xs"
              variant={editedProfileDirtyForScript ? 'default' : 'outline'}
              data-testid="regen-script-for-profile-btn"
              disabled={scriptLoading || !editedProfileValid}
              onClick={onRegenerateForEditedProfile}
            >
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
              {t('tp.regen_script_for_profile')}
            </Button>
          </div>
          <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
            <div className="flex flex-col gap-0.5 rounded-md bg-background/60 px-2 py-1">
              <span className="text-[10px] text-muted-foreground">{t('tp.online_label')}</span>
              <span className="truncate font-medium text-foreground">
                {activeSiteProfileName || '-'}
              </span>
              <span className="font-mono text-[10px] text-muted-foreground">
                {activeSiteHash ? shortContractHash(activeSiteHash) : '-'}
              </span>
            </div>
            <div className="flex flex-col gap-0.5 rounded-md bg-background/60 px-2 py-1">
              <span className="text-[10px] text-muted-foreground">{t('tp.target_label')}</span>
              <span className="truncate font-medium text-foreground">
                {compiledProfileName || '-'}
              </span>
              <span className="font-mono text-[10px] text-muted-foreground">
                {compiledHash ? shortContractHash(compiledHash) : '-'}
              </span>
            </div>
          </div>
          {hashMismatchWithSite && (
            <div
              className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-status-warn/40 bg-status-warn/10 px-2 py-1.5 text-status-warn"
              data-testid="edit-script-two-step-guide"
            >
              <span className="flex min-w-0 flex-1 items-start gap-1.5">
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="mt-0.5 size-3.5 shrink-0" />
                <span>{t('tp.two_step_guide')}</span>
              </span>
              {onApplyEditedProfileToSite && (
                <Button
                  type="button"
                  size="xs"
                  variant="outline"
                  data-testid="two-step-apply-profile-btn"
                  disabled={scriptLoading || !editedProfileValid}
                  onClick={onApplyEditedProfileToSite}
                >
                  {t('tp.apply_to_site')}
                </Button>
              )}
            </div>
          )}
        </div>
      )}

      {scriptLoading ? (
        <div className="flex h-64 items-center justify-center gap-2 rounded-md bg-muted/35 text-xs text-muted-foreground">
          <Spinner />
          {t('modal.generating_script', { filename: script?.filename || runtimeFilename })}
        </div>
      ) : script ? (
        <div className="flex flex-1 flex-col gap-2.5">
          {runtime === 'java' && (
            <JavaGenAdvancedForm
              javaGenAvailable={javaGenAvailable}
              javaGenPackers={javaGenPackers}
              javaGenServers={javaGenServers}
              javaGenMode={javaGenMode}
              javaOpts={javaOpts}
              isDirty={isJavaOptsDirty}
              hasGenerated={hasGeneratedJavaOpts}
              scriptLoading={scriptLoading}
              onChangeMode={onChangeJavaMode}
              onChangeOpts={onChangeJavaOpts}
              onGenerate={onGenerateJavaArtifact}
            />
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-[11px] text-muted-foreground">
            <div className="flex flex-wrap items-center gap-2.5">
              <span className="font-medium text-foreground">{script.filename}</span>
              <span>SHA-256 {script.sha256.slice(0, 16)}</span>
            </div>
            {javaGenMode === 'builtin' &&
              script.available_profiles &&
              script.available_profiles.length > 1 && (
                <NativeSelect
                  aria-label={t('modal.script_profile_aria')}
                  data-testid="script-profile-select"
                  className="h-7 text-[11px]"
                  value={scriptProfile || script.profile || script.available_profiles[0].id}
                  onChange={(e) => onChangeScriptProfile(e.target.value)}
                >
                  {script.available_profiles.map((prof) => (
                    <NativeSelectOption key={prof.id} value={prof.id}>
                      {prof.label}
                    </NativeSelectOption>
                  ))}
                </NativeSelect>
              )}
          </div>

          <Tabs value={guideTab} onValueChange={onGuideTabChange} className="flex flex-1 flex-col">
            <TabsList>
              <TabsTrigger value="script">{t('modal.tab_source')}</TabsTrigger>
              <TabsTrigger value="deploy" data-testid="tab-deploy-guide">
                {t('modal.tab_deploy')}
              </TabsTrigger>
              <TabsTrigger value="rollback" data-testid="tab-rollback-guide">
                {t('modal.tab_rollback')}
              </TabsTrigger>
            </TabsList>

            <TabsContent value="script" className="flex flex-1 flex-col gap-1.5">
              {primaryBinaryArtifact ? (
                <div
                  className="flex flex-col gap-2 rounded-md border border-border/70 bg-muted/35 p-3 text-xs"
                  data-testid="script-binary-manifest"
                >
                  <div className="font-medium text-foreground">
                    {t('modal.binary_artifact', { filename: primaryBinaryArtifact.filename })}
                  </div>
                  <div
                    className="font-mono text-[11px] text-muted-foreground"
                    data-testid="script-binary-size"
                  >
                    {t('modal.binary_size', {
                      bytes: primaryBinaryByteSize,
                      kb: (primaryBinaryByteSize / 1024).toFixed(1),
                    })}
                  </div>
                  <div className="font-mono text-[11px] text-muted-foreground">
                    {t('modal.binary_content_type', {
                      contentType: primaryBinaryArtifact.content_type,
                    })}
                  </div>
                  <div className="font-mono text-[11px] text-muted-foreground">
                    {t('modal.binary_sha256', { sha256: primaryBinaryArtifact.sha256 })}
                  </div>
                  <div>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="script-binary-download-btn"
                      onClick={onDownloadScript}
                    >
                      {t('modal.download_binary')}
                    </Button>
                  </div>
                </div>
              ) : (
                <>
                  <pre
                    className="max-h-72 overflow-auto rounded-md bg-muted/35 p-3 font-mono text-[11px] leading-relaxed text-foreground"
                    data-testid="script-content-box"
                    tabIndex={0}
                    role="region"
                    aria-label={t('modal.script_preview_aria')}
                  >
                    {previewSource.slice(0, 3500)}
                    {previewSource.length > 3500
                      ? `\n${t('modal.preview_chars', { count: previewSource.length })}`
                      : ''}
                  </pre>
                  <p
                    className="text-[11px] text-muted-foreground"
                    data-testid="script-psk-redacted-hint"
                  >
                    {t('modal.preview_psk_redacted')}
                  </p>
                  {previewSource.length > 3500 && (
                    <p
                      className="text-[11px] text-muted-foreground"
                      data-testid="script-truncated-hint"
                    >
                      {t('modal.preview_truncated')}
                    </p>
                  )}
                </>
              )}
            </TabsContent>
            <TabsContent value="deploy" className="flex-1">
              <GuideStepsBox
                text={script.deploy_guide}
                testId="deploy-guide-box"
                maxHeightClass="max-h-72"
              />
            </TabsContent>
            <TabsContent value="rollback" className="flex-1">
              <GuideStepsBox
                text={script.rollback_guide}
                testId="rollback-guide-box"
                maxHeightClass="max-h-72"
              />
            </TabsContent>
          </Tabs>
        </div>
      ) : (
        <div className="flex h-48 items-center justify-center rounded-md bg-muted/35 text-xs text-muted-foreground">
          <Button type="button" size="xs" variant="outline" onClick={onRetryScript}>
            <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            {t('common.retry')}
          </Button>
        </div>
      )}
    </div>
  );
};
