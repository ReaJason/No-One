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

import { classifyError, type AppError } from '@/api';
import { formatBytes } from '@/components/diagnostics/formatters';
import { FailedState } from '@/components/empty/FailedState';
import { GuideStepsBox } from '@/components/site-config/GuideStepsBox';
import { DotNetGenAdvancedForm } from '@/components/site-config/DotNetGenAdvancedForm';
import { JavaGenAdvancedForm } from '@/components/site-config/JavaGenAdvancedForm';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { DisabledTooltipWrapper, TooltipLabel } from '@/components/ui/tooltip';
import { useDelayedLoading } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import {
  DOTNET_TARGET_VERSION_ORDER,
  formatCipherSuiteLabel,
  getDotNetTargetVersionConfig,
} from '@/lib/site/siteProxy';
import { shortContractHash } from '@/lib/traffic/trafficProfile';
import type {
  DotNetTargetVersion,
  DotNetGenMode,
  DotNetGenOptions,
  GeneratedScript,
  JavaGenOptions,
  JavaPackerCategory,
  RuntimeType,
  Site,
  TrafficMatchRule,
} from '@/types';

function decodedBase64ByteLength(b64: string): number {
  const clean = b64.replace(/\s+/g, '');
  if (!clean) return 0;
  const padding = clean.endsWith('==') ? 2 : clean.endsWith('=') ? 1 : 0;
  return Math.max(0, Math.floor((clean.length * 3) / 4) - padding);
}

interface Props {
  isEdit: boolean;
  embedded?: boolean;
  localSite: Site | null;
  runtime: RuntimeType;
  runtimeFilename: string;
  script: GeneratedScript | null;
  scriptLoading: boolean;
  scriptError?: AppError | null;
  scriptProfile: string;
  dotnetTargetVersion?: DotNetTargetVersion;
  onChangeDotnetTargetVersion?: (version: DotNetTargetVersion) => void;
  dotnetGenMode: DotNetGenMode;
  dotnetOpts: DotNetGenOptions;
  isDotNetOptsDirty: boolean;
  hasGeneratedDotNetOpts: boolean;
  onChangeDotNetMode: (mode: DotNetGenMode) => void;
  onChangeDotNetOpts: React.Dispatch<React.SetStateAction<DotNetGenOptions>>;
  onGenerateDotNetArtifact: () => void;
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
  javaGenStatusLoading?: boolean;
  javaGenPackers: JavaPackerCategory[];
  javaGenServers: import('@/types').JavaGenServer[];
  javaGenMode: 'builtin' | 'advanced';
  javaOpts: JavaGenOptions;
  isJavaOptsDirty: boolean;
  hasGeneratedJavaOpts: boolean;
  onChangeJavaMode: (mode: 'builtin' | 'advanced') => void;
  onChangeJavaOpts: React.Dispatch<React.SetStateAction<JavaGenOptions>>;
  onGenerateJavaArtifact: () => void;
  activeProfileMatchCount?: number;
  activeProfileMatchRules?: TrafficMatchRule[];
  /** Edit mode traffic profile sync state */
  editedProfileDirtyForScript: boolean;
  editedProfileValid: boolean;
  onRegenerateForEditedProfile: () => void;
  onApplyEditedProfileToSite?: () => void;
}

export const ScriptPreviewPanel: React.FC<Props> = ({
  isEdit,
  embedded = false,
  localSite,
  runtime,
  runtimeFilename,
  script,
  scriptLoading,
  scriptError = null,
  scriptProfile,
  dotnetTargetVersion = 'net35',
  onChangeDotnetTargetVersion,
  dotnetGenMode,
  dotnetOpts,
  isDotNetOptsDirty,
  hasGeneratedDotNetOpts,
  onChangeDotNetMode,
  onChangeDotNetOpts,
  onGenerateDotNetArtifact,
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
  javaGenStatusLoading = false,
  javaGenPackers,
  javaGenServers,
  javaGenMode,
  javaOpts,
  isJavaOptsDirty,
  hasGeneratedJavaOpts,
  onChangeJavaMode,
  onChangeJavaOpts,
  onGenerateJavaArtifact,
  activeProfileMatchCount = 0,
  activeProfileMatchRules,
  editedProfileDirtyForScript,
  editedProfileValid,
  onRegenerateForEditedProfile,
  onApplyEditedProfileToSite,
}) => {
  const { t, locale } = useI18n();
  const showRotateSpinner = useDelayedLoading(rotatingKey);

  const primaryBinaryArtifact =
    script?.artifacts?.[0]?.encoding === 'base64' ? script.artifacts[0] : null;
  const isBinary = Boolean(primaryBinaryArtifact);
  const artifactByteSize = primaryBinaryArtifact
    ? decodedBase64ByteLength(primaryBinaryArtifact.content)
    : script?.content
      ? new TextEncoder().encode(script.content).length
      : 0;

  const compiledHash = script?.traffic_profile_hash || script?.traffic_profile?.hash || '';
  const compiledProfileName = script?.traffic_profile?.name || '';
  const activeSiteHash = localSite?.traffic_profile_hash || localSite?.traffic_profile?.hash || '';
  const activeSiteProfileName = localSite?.traffic_profile?.name || '';
  const hashMismatchWithSite = Boolean(
    isEdit && activeSiteHash && compiledHash && activeSiteHash !== compiledHash
  );

  const panelBody = (
    <>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="flex items-center gap-2 text-xs font-semibold text-foreground">
          <HugeiconsIcon icon={CodeIcon} strokeWidth={2} className="size-4 text-muted-foreground" />
          {t('modal.connector_script')}
          {compiledHash && (
            <TooltipLabel
              content={`${t('tp.script_hash_label')}: ${compiledHash}`}
              touchBehavior="tap"
            >
              <span
                tabIndex={0}
                className="rounded-sm bg-primary/10 px-2 py-1 font-mono text-3xs font-normal text-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                data-testid="script-contract-hash"
              >
                {t('tp.script_hash_label')} {shortContractHash(compiledHash)}
              </span>
            </TooltipLabel>
          )}
        </span>
        <div className="flex items-center gap-2">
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
          <DisabledTooltipWrapper
            reason={isBinary ? t('wizard.copy_binary_disabled_hint') : undefined}
          >
            <Button
              type="button"
              size="xs"
              variant="outline"
              data-testid="create-site-copy-script"
              title={isBinary ? t('wizard.copy_binary_disabled_hint') : undefined}
              disabled={!script || scriptLoading || isBinary}
              onClick={onCopyScript}
            >
              <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
              {t('common.copy')}
            </Button>
          </DisabledTooltipWrapper>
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
          className="flex flex-col gap-2 rounded-2xl border border-border/70 bg-muted/20 p-3 text-2xs"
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
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            <div className="flex flex-col gap-1 rounded-md bg-background/60 px-2 py-1">
              <span className="text-3xs text-muted-foreground">{t('tp.online_label')}</span>
              <span className="truncate font-medium text-foreground">
                {activeSiteProfileName || '-'}
              </span>
              <span className="font-mono text-3xs text-muted-foreground">
                {activeSiteHash ? shortContractHash(activeSiteHash) : '-'}
              </span>
            </div>
            <div className="flex flex-col gap-1 rounded-md bg-background/60 px-2 py-1">
              <span className="text-3xs text-muted-foreground">{t('tp.target_label')}</span>
              <span className="truncate font-medium text-foreground">
                {compiledProfileName || '-'}
              </span>
              <span className="font-mono text-3xs text-muted-foreground">
                {compiledHash ? shortContractHash(compiledHash) : '-'}
              </span>
            </div>
          </div>
          {hashMismatchWithSite && (
            <div
              className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-status-warn/40 bg-status-warn/10 p-2 text-status-warn"
              data-testid="edit-script-two-step-guide"
            >
              <span className="flex min-w-0 flex-1 items-start gap-2">
                <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-4 shrink-0" />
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

      {runtime === 'java' && (
        <div className="flex flex-col gap-2">
          <JavaGenAdvancedForm
            javaGenAvailable={javaGenAvailable}
            javaGenStatusLoading={javaGenStatusLoading}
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
            activeProfileMatchCount={activeProfileMatchCount}
            activeProfileMatchRules={activeProfileMatchRules}
          />
          <div className="flex items-center gap-2">
            <Badge
              variant={
                javaGenMode === 'advanced' && javaOpts.target_jdk >= 8 ? 'default' : 'secondary'
              }
              data-testid="java-tier-badge"
            >
              <span>
                {javaGenMode === 'advanced' && javaOpts.target_jdk >= 8
                  ? t('gen.java_tier_jdk8_modern')
                  : t('gen.java_tier_java5_baseline')}
              </span>
            </Badge>
          </div>
        </div>
      )}

      {runtime === 'dotnet' && (
        <DotNetGenAdvancedForm
          dotnetGenMode={dotnetGenMode}
          dotnetOpts={dotnetOpts}
          isDirty={isDotNetOptsDirty}
          hasGenerated={hasGeneratedDotNetOpts}
          scriptLoading={scriptLoading}
          onChangeMode={onChangeDotNetMode}
          onChangeOpts={onChangeDotNetOpts}
          onGenerate={onGenerateDotNetArtifact}
        />
      )}

      {runtime === 'dotnet' && dotnetGenMode === 'builtin' && onChangeDotnetTargetVersion && (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-border/70 bg-muted/20 px-3 py-2 text-xs">
          <label
            htmlFor="edit-dotnet-target-version-select"
            className="font-medium text-foreground"
          >
            {t('gen.dotnet_target_version')}
          </label>
          <NativeSelect
            id="edit-dotnet-target-version-select"
            size="sm"
            data-testid="dotnet-target-version-select"
            value={dotnetTargetVersion}
            onChange={(e) => onChangeDotnetTargetVersion(e.target.value as DotNetTargetVersion)}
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
        </div>
      )}

      {scriptLoading ? (
        <div className="flex h-64 items-center justify-center gap-2 rounded-md bg-muted/35 text-xs text-muted-foreground">
          <Spinner />
          {runtime === 'dotnet' && dotnetGenMode === 'advanced'
            ? t('modal.javagen_generating_artifact')
            : t('modal.generating_script', { filename: script?.filename || runtimeFilename })}
        </div>
      ) : script ? (
        <div className="flex flex-1 flex-col gap-3">
          <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-2xs text-muted-foreground">
            <div className="flex flex-wrap items-center gap-3">
              <span className="font-medium text-foreground">{script.filename}</span>
              {script.target_tier && (
                <Badge variant="outline" data-testid="script-target-tier-badge">
                  <span className="font-mono">{t(`gen.tier_badge_${script.target_tier}`)}</span>
                </Badge>
              )}
              {formatCipherSuiteLabel(script.preferred_cipher_suite) && (
                <Badge variant="outline" data-testid="script-cipher-suite-badge">
                  <span className="font-mono">
                    {formatCipherSuiteLabel(script.preferred_cipher_suite)}
                  </span>
                </Badge>
              )}
              {artifactByteSize > 0 && (
                <span data-testid="script-artifact-size">{formatBytes(artifactByteSize)}</span>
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
            {!(runtime === 'java' && javaGenMode === 'advanced') &&
              !(runtime === 'dotnet' && dotnetGenMode === 'advanced') &&
              script.available_profiles &&
              script.available_profiles.length > 1 && (
                <div className="flex items-center gap-2 font-sans">
                  <label
                    htmlFor="edit-script-profile-select"
                    className="shrink-0 text-2xs font-medium text-muted-foreground"
                  >
                    {t('modal.script_profile_aria')}
                  </label>
                  <NativeSelect
                    id="edit-script-profile-select"
                    size="sm"
                    aria-label={t('modal.script_profile_aria')}
                    data-testid="script-profile-select"
                    className="text-2xs"
                    value={scriptProfile || script.profile || script.available_profiles[0].id}
                    onChange={(e) => onChangeScriptProfile(e.target.value)}
                  >
                    {script.available_profiles.map((prof) => (
                      <NativeSelectOption key={prof.id} value={prof.id}>
                        {prof.label}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </div>
              )}
          </div>

          <Tabs value={guideTab} onValueChange={onGuideTabChange} className="flex flex-1 flex-col">
            <TabsList aria-label={t('modal.script_tabs_aria')}>
              <TabsTrigger value="deploy" data-testid="tab-deploy-guide">
                {t('modal.tab_deploy')}
              </TabsTrigger>
              <TabsTrigger value="rollback" data-testid="tab-rollback-guide">
                {t('modal.tab_rollback')}
              </TabsTrigger>
            </TabsList>

            <TabsContent value="deploy" className="flex-1">
              <GuideStepsBox
                text={script.deploy_guide}
                testId="deploy-guide-box"
                maxHeightClass={embedded ? 'max-h-none' : 'max-h-72'}
              />
            </TabsContent>
            <TabsContent value="rollback" className="flex-1">
              <GuideStepsBox
                text={script.rollback_guide}
                testId="rollback-guide-box"
                maxHeightClass={embedded ? 'max-h-none' : 'max-h-72'}
              />
            </TabsContent>
          </Tabs>
        </div>
      ) : (
        <FailedState
          size="card"
          className="rounded-md bg-muted/35"
          error={scriptError ?? classifyError('unknown', locale)}
          title={t('empty.script_failed')}
          onRetry={onRetryScript}
          retrying={scriptLoading}
        />
      )}
    </>
  );

  if (embedded) {
    return (
      <div className="flex flex-col gap-3" data-testid="create-site-script-panel">
        {panelBody}
      </div>
    );
  }

  return (
    <ScrollArea
      className="lg:col-span-6 lg:min-h-0"
      viewportClassName="flex flex-col gap-3 lg:pr-4"
      viewportProps={{ 'data-testid': 'create-site-script-panel' }}
      padContent={false}
    >
      {panelBody}
    </ScrollArea>
  );
};
