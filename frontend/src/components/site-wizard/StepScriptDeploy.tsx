import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  CheckmarkCircle02Icon,
  CodeIcon,
  Copy01Icon,
  Download01Icon,
  RefreshIcon,
} from '@hugeicons/core-free-icons';

import { classifyError } from '@/api';
import { FailedState } from '@/components/empty/FailedState';
import { cn } from 'cn';

import { GuideStepsBox } from '@/components/site-config/GuideStepsBox';
import { JavaGenAdvancedForm } from '@/components/site-config/JavaGenAdvancedForm';
import { TrafficProfileSection } from '@/components/site-config/TrafficProfileSection';
import type { SiteConfigController } from '@/components/site-config/useSiteConfigController';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Field, FieldLabel } from '@/components/ui/field';
import { RadioGroup, RadioOption } from '@/components/ui/radio-group';
import { ScrollArea } from '@/components/ui/scroll-area';
import { Spinner } from '@/components/ui/spinner';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { DisabledTooltipWrapper, TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import { getBuiltinProfiles, getRuntimeMeta } from '@/lib/runtimeMeta';
import { isRawWebSocketComponent, shortContractHash } from '@/lib/trafficProfile';

interface Props {
  controller: SiteConfigController;
  onOpenTrafficProfilesLibrary?: () => void;
  headingRef?: React.RefObject<HTMLHeadingElement | null>;
}

function splitProfileLabel(raw: string): { title: string; file?: string } {
  const match = raw.match(/^(.*?)\s*\(([^()]+)\)\s*$/);
  if (!match) return { title: raw };
  return { title: match[1].trim(), file: match[2].trim() };
}

function decodedBase64ByteLength(value: string): number {
  const clean = value.replace(/\s+/g, '');
  if (!clean) return 0;
  const padding = clean.endsWith('==') ? 2 : clean.endsWith('=') ? 1 : 0;
  return Math.max(0, Math.floor((clean.length * 3) / 4) - padding);
}

const ArtifactAndGuideSection: React.FC<{
  controller: SiteConfigController;
  mode: 'builtin' | 'advanced';
  awaitingGenerate: boolean;
  isStale: boolean;
  onRetry: () => void;
}> = ({ controller: c, mode, awaitingGenerate, isStale, onRetry }) => {
  const { t, locale } = useI18n();
  const runtimeMeta = getRuntimeMeta(c.runtime, t);
  const script = c.script;
  const scriptError = c.scriptError;
  const primaryBinaryArtifact =
    script?.artifacts?.[0]?.encoding === 'base64' ? script.artifacts[0] : null;
  const isBinary = Boolean(primaryBinaryArtifact);
  const primaryBinaryByteSize = primaryBinaryArtifact
    ? decodedBase64ByteLength(primaryBinaryArtifact.content)
    : 0;
  const previewSource = script?.content || '';
  const compiledHash = script?.traffic_profile_hash || script?.traffic_profile?.hash || '';

  return (
    <div className="flex flex-col gap-3">
      {c.runtimeReexportNotice && (
        <Alert
          className="border-status-warn/40 bg-status-warn/8"
          data-testid="wizard-runtime-reexport-banner"
        >
          <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="text-status-warn" />
          <AlertDescription>{c.runtimeReexportNotice}</AlertDescription>
        </Alert>
      )}
      <div
        className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4"
        data-testid="create-site-script-panel"
      >
        {c.scriptLoading && (
          <div className="flex h-20 items-center justify-center gap-2 text-xs text-muted-foreground">
            <Spinner />
            {mode === 'advanced'
              ? t('modal.javagen_generating_artifact')
              : t('modal.generating_script', {
                  filename: script?.filename || runtimeMeta.scriptFilename,
                })}
          </div>
        )}

        {!c.scriptLoading && scriptError && !script && (
          <FailedState
            size="card"
            className="px-0 py-1"
            error={scriptError}
            title={t('empty.script_failed')}
            onRetry={onRetry}
            retrying={c.scriptLoading}
          />
        )}

        {!c.scriptLoading && !scriptError && awaitingGenerate && (
          <div
            className="flex items-center justify-center gap-2 py-3 text-xs text-muted-foreground"
            data-testid={
              mode === 'advanced' ? 'javagen-awaiting-artifact' : 'builtin-awaiting-artifact'
            }
          >
            <HugeiconsIcon icon={CodeIcon} strokeWidth={2} className="size-3.5 shrink-0" />
            <span>{t('wizard.builtin_pending_artifact_title')}</span>
          </div>
        )}

        {!c.scriptLoading && !scriptError && !awaitingGenerate && !script && (
          <FailedState
            size="card"
            className="px-0 py-1"
            error={classifyError('unknown', locale)}
            title={t('empty.script_failed')}
            onRetry={onRetry}
            retrying={c.scriptLoading}
          />
        )}

        {!c.scriptLoading && !awaitingGenerate && script && (
          <>
            <div className="flex items-start justify-between gap-3">
              <div className="flex min-w-0 flex-1 flex-col gap-1">
                <div className="flex flex-wrap items-center gap-2">
                  <HugeiconsIcon
                    icon={CodeIcon}
                    strokeWidth={2}
                    className="size-4 shrink-0 text-primary"
                  />
                  <span className="wrap-anywhere font-mono text-xs font-semibold text-foreground">
                    {script.filename}
                  </span>
                  {isStale ? (
                    <span
                      className="inline-flex items-center gap-1 rounded-sm bg-status-warn/15 px-2 py-1 text-[10px] font-medium text-status-warn"
                      data-testid="script-artifact-stale-badge"
                    >
                      <HugeiconsIcon icon={Alert02Icon} strokeWidth={2} className="size-3" />
                      {t('wizard.script_artifact_stale')}
                    </span>
                  ) : (
                    <span className="rounded-sm bg-status-ok/15 px-2 py-1 text-[10px] font-medium text-status-ok">
                      {t('wizard.script_artifact_ready')}
                    </span>
                  )}
                  {compiledHash && (
                    <TooltipLabel
                      content={`${t('tp.script_hash_label')}: ${compiledHash}`}
                      touchBehavior="tap"
                    >
                      <span
                        tabIndex={0}
                        className="whitespace-nowrap rounded-sm bg-primary/10 px-2 py-1 font-mono text-[10px] text-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                        data-testid="script-contract-hash"
                      >
                        {t('tp.script_hash_label')} {shortContractHash(compiledHash)}
                      </span>
                    </TooltipLabel>
                  )}
                </div>
                <div className="flex flex-wrap items-center gap-3 font-mono text-[11px] text-muted-foreground">
                  <span>{runtimeMeta.fullLabel}</span>
                  <span>SHA-256 {script.sha256.slice(0, 16)}</span>
                </div>
              </div>

              {!isStale && (
                <div className="flex shrink-0 items-center gap-2">
                  <DisabledTooltipWrapper
                    reason={isBinary ? t('wizard.copy_binary_disabled_hint') : undefined}
                  >
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="create-site-copy-script"
                      disabled={c.scriptLoading || isBinary}
                      onClick={c.handleCopyScript}
                    >
                      <HugeiconsIcon icon={Copy01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('common.copy')}
                    </Button>
                  </DisabledTooltipWrapper>
                  <Button
                    type="button"
                    size="xs"
                    variant="default"
                    data-testid="create-site-download-script"
                    disabled={c.scriptLoading}
                    onClick={c.handleDownloadScript}
                  >
                    <HugeiconsIcon icon={Download01Icon} strokeWidth={2} data-icon="inline-start" />
                    {t('modal.download')}
                  </Button>
                </div>
              )}
            </div>

            {isStale && (
              <p className="text-[11px] text-status-warn">
                {t('wizard.script_artifact_stale_desc')}
              </p>
            )}
          </>
        )}
      </div>

      {!c.scriptLoading && !awaitingGenerate && script && (
        <Tabs
          key={script.sha256}
          defaultValue={script.deploy_guide ? 'deploy' : 'script'}
          className="flex flex-col gap-2"
        >
          <TabsList className="w-fit" aria-label={t('modal.script_tabs_aria')}>
            {script.deploy_guide && (
              <TabsTrigger value="deploy" data-testid="wizard-tab-deploy">
                {t('modal.tab_deploy')}
              </TabsTrigger>
            )}
            <TabsTrigger value="script" data-testid="wizard-tab-script">
              {t('modal.tab_source')}
            </TabsTrigger>
            {script.rollback_guide && (
              <TabsTrigger value="rollback" data-testid="wizard-tab-rollback">
                {t('modal.tab_rollback')}
              </TabsTrigger>
            )}
          </TabsList>
          {script.deploy_guide && (
            <TabsContent value="deploy">
              <GuideStepsBox
                text={script.deploy_guide}
                testId="wizard-inline-deploy-guide"
                maxHeightClass="max-h-none"
              />
            </TabsContent>
          )}
          <TabsContent value="script">
            {primaryBinaryArtifact ? (
              <div
                className="flex flex-col gap-2 rounded-md border border-border bg-muted/35 p-3 text-xs"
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
                <div className="wrap-anywhere font-mono text-[11px] text-muted-foreground">
                  {t('modal.binary_sha256', { sha256: primaryBinaryArtifact.sha256 })}
                </div>
                {!isStale && (
                  <div>
                    <Button
                      type="button"
                      size="xs"
                      variant="outline"
                      data-testid="script-binary-download-btn"
                      disabled={c.scriptLoading}
                      onClick={c.handleDownloadScript}
                    >
                      <HugeiconsIcon
                        icon={Download01Icon}
                        strokeWidth={2}
                        data-icon="inline-start"
                      />
                      {t('modal.download_binary')}
                    </Button>
                  </div>
                )}
              </div>
            ) : (
              <div className="flex flex-col gap-2">
                <ScrollArea
                  as="pre"
                  orientation="both"
                  className="max-h-60 rounded-md border border-border bg-muted/35"
                  viewportClassName="p-3 pr-4 pb-4 font-mono text-[11px] leading-relaxed text-foreground"
                  viewportProps={{
                    'data-testid': 'wizard-inline-script-preview',
                    tabIndex: 0,
                    role: 'region',
                    'aria-label': t('modal.script_preview_aria'),
                  }}
                  padContent={false}
                >
                  {previewSource.slice(0, 4000)}
                  {previewSource.length > 4000
                    ? `\n${t('modal.preview_chars', { count: previewSource.length })}`
                    : ''}
                </ScrollArea>
                {previewSource.length > 4000 && (
                  <p className="text-[11px] text-muted-foreground">
                    {t('modal.preview_truncated')}
                  </p>
                )}
              </div>
            )}
          </TabsContent>
          {script.rollback_guide && (
            <TabsContent value="rollback">
              <GuideStepsBox
                text={script.rollback_guide}
                testId="wizard-inline-rollback-guide"
                maxHeightClass="max-h-60"
              />
            </TabsContent>
          )}
        </Tabs>
      )}
    </div>
  );
};

export const StepScriptDeploy: React.FC<Props> = ({
  controller: c,
  onOpenTrafficProfilesLibrary,
  headingRef,
}) => {
  const { t } = useI18n();
  const isJava = c.runtime === 'java';
  const hasGeneratedAdvanced = c.generatedJavaOptsKey !== null;
  const hasGeneratedBuiltin = c.generatedBuiltinKey !== null;

  const builtinProfiles =
    c.script?.available_profiles && c.script.available_profiles.length > 0
      ? c.script.available_profiles
      : getBuiltinProfiles(c.runtime);
  const activeBuiltinProfile = c.scriptProfile || builtinProfiles[0]?.id || '';

  function handleSelectJavaMode(nextMode: 'builtin' | 'advanced') {
    if (nextMode === c.javaGenMode) return;
    c.setJavaGenMode(nextMode);
    c.setScript(null);
    c.setGeneratedBuiltinKey(null);
    c.setGeneratedJavaOptsKey(null);
  }

  function handleGenerateBuiltin() {
    void c.refreshPreviewForRuntime(c.runtime, false, activeBuiltinProfile, null);
  }

  function handleGenerateAdvanced() {
    void c.refreshPreviewForRuntime('java', false, undefined, c.javaOpts);
  }

  const trafficProtocolFilter =
    isJava && c.javaGenMode === 'advanced' && isRawWebSocketComponent(c.javaOpts.component)
      ? 'ws'
      : 'http';

  const trafficProfileCard = (
    <TrafficProfileSection
      wizardMode
      expanded={c.showTrafficProfile}
      onToggleExpanded={() => c.setShowTrafficProfile((v) => !v)}
      isEdit={false}
      localSite={null}
      profiles={c.trafficProfiles}
      onProfilesChange={c.setTrafficProfiles}
      selectedProfileId={c.selectedTrafficProfileID}
      currentProfile={c.parsedTrafficProfile}
      rawJSON={c.trafficProfileJSON}
      jsonError={c.trafficJsonError}
      mode={c.trafficProfileMode}
      protocolFilter={trafficProtocolFilter}
      onChangeMode={c.setTrafficProfileMode}
      onSelectProfile={c.handleSelectTrafficProfile}
      onChangeProfile={c.handleChangeTrafficProfile}
      onChangeRawJSON={c.handleChangeTrafficRawJSON}
      onResetToLastValidJSON={c.handleResetToLastValidJSON}
      onOpenTrafficProfilesLibrary={onOpenTrafficProfilesLibrary}
      referencedSiteCount={c.referencedSiteCount}
      profilesError={c.profilesError}
      onError={c.setError}
    />
  );

  const builtinBody = (
    <>
      {trafficProfileCard}

      {builtinProfiles.length > 1 && (
        <Field>
          <FieldLabel id="builtin-script-profile-label" className="text-[11px]">
            {t('modal.script_profile_aria')}
          </FieldLabel>
          <RadioGroup
            aria-labelledby="builtin-script-profile-label"
            data-testid="script-profile-select"
            value={activeBuiltinProfile}
            onValueChange={(next) => c.setScriptProfile(next)}
          >
            {builtinProfiles.map((prof) => {
              const { title, file } = splitProfileLabel(prof.label);
              return (
                <RadioOption
                  key={prof.id}
                  value={prof.id}
                  testId={`script-profile-option-${prof.id}`}
                  label={title}
                  badge={
                    file ? (
                      <span className="rounded-sm bg-muted px-2 py-1 font-mono text-[10px] leading-none text-muted-foreground">
                        {file}
                      </span>
                    ) : undefined
                  }
                />
              );
            })}
          </RadioGroup>
        </Field>
      )}

      <div className="flex flex-col gap-1">
        {c.isBuiltinDirty && hasGeneratedBuiltin && (
          <span
            id="builtin-dirty-hint"
            className="text-[11px] text-status-warn"
            data-testid="builtin-dirty-hint"
          >
            {t('wizard.builtin_dirty_hint')}
          </span>
        )}
        <div className="flex items-center gap-2">
          <Button
            type="button"
            size="sm"
            variant={c.isBuiltinDirty ? 'default' : 'outline'}
            className="ml-auto"
            data-testid="builtin-generate-btn"
            data-dirty={c.isBuiltinDirty ? 'true' : 'false'}
            aria-describedby={
              c.isBuiltinDirty && hasGeneratedBuiltin ? 'builtin-dirty-hint' : undefined
            }
            disabled={c.scriptLoading || Boolean(c.trafficJsonError)}
            onClick={handleGenerateBuiltin}
          >
            {c.scriptLoading ? (
              <Spinner data-icon="inline-start" />
            ) : !c.isBuiltinDirty && hasGeneratedBuiltin ? (
              <HugeiconsIcon
                icon={CheckmarkCircle02Icon}
                strokeWidth={2}
                data-icon="inline-start"
                className="text-status-ok"
              />
            ) : (
              <HugeiconsIcon icon={RefreshIcon} strokeWidth={2} data-icon="inline-start" />
            )}
            {!hasGeneratedBuiltin
              ? t('modal.javagen_generate')
              : c.isBuiltinDirty
                ? t('modal.javagen_regenerate')
                : t('modal.javagen_generated')}
          </Button>
        </div>
      </div>

      <ArtifactAndGuideSection
        controller={c}
        mode="builtin"
        awaitingGenerate={!hasGeneratedBuiltin}
        isStale={c.isBuiltinDirty && hasGeneratedBuiltin}
        onRetry={handleGenerateBuiltin}
      />
    </>
  );

  const showJavaGenUnavailable = !c.javaGenStatusLoading && !c.javaGenAvailable;

  return (
    <div className="flex flex-col gap-6" data-testid="wizard-panel-deploy">
      <div className="flex flex-col gap-2">
        <div className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
          <div className="flex min-w-0 flex-col gap-1">
            <h3
              ref={headingRef}
              tabIndex={-1}
              className="font-heading text-sm font-semibold text-foreground outline-none"
            >
              <ZhHeadingText>{t('wizard.deploy_heading')}</ZhHeadingText>
            </h3>
            <p className="text-xs text-muted-foreground">{t('wizard.deploy_desc')}</p>
          </div>

          {isJava && (
            <div className="inline-flex w-fit shrink-0 items-center gap-1 rounded-md bg-muted/60 p-1">
              <button
                type="button"
                data-testid="javagen-mode-builtin"
                aria-pressed={c.javaGenMode === 'builtin'}
                onClick={() => handleSelectJavaMode('builtin')}
                className={cn(
                  'flex cursor-pointer items-center justify-center rounded-sm px-3 py-1 text-[11px] font-medium whitespace-nowrap transition-colors',
                  c.javaGenMode === 'builtin'
                    ? 'bg-background text-foreground shadow-xs ring-1 ring-border'
                    : 'text-muted-foreground hover:text-foreground'
                )}
              >
                {t('modal.javagen_builtin')}
              </button>
              <DisabledTooltipWrapper
                reason={showJavaGenUnavailable ? t('modal.javagen_unavailable') : undefined}
              >
                <button
                  type="button"
                  data-testid="javagen-mode-advanced"
                  aria-pressed={c.javaGenMode === 'advanced'}
                  aria-describedby={showJavaGenUnavailable ? 'javagen-unavailable-hint' : undefined}
                  disabled={c.javaGenStatusLoading || !c.javaGenAvailable}
                  onClick={() => handleSelectJavaMode('advanced')}
                  className={cn(
                    'flex items-center justify-center rounded-sm px-3 py-1 text-[11px] font-medium whitespace-nowrap transition-colors disabled:cursor-not-allowed disabled:opacity-45',
                    c.javaGenMode === 'advanced'
                      ? 'bg-background text-foreground shadow-xs ring-1 ring-border'
                      : 'cursor-pointer text-muted-foreground hover:text-foreground'
                  )}
                >
                  {t('modal.javagen_advanced')}
                </button>
              </DisabledTooltipWrapper>
            </div>
          )}
        </div>

        {isJava && showJavaGenUnavailable && (
          <p
            id="javagen-unavailable-hint"
            className="text-[11px] text-muted-foreground"
            data-testid="javagen-unavailable-hint"
          >
            {t('modal.javagen_unavailable')}
          </p>
        )}
      </div>

      <div className="flex flex-col gap-4" data-testid="wizard-script-options-content">
        {isJava && c.javaGenMode === 'advanced' ? (
          <>
            <JavaGenAdvancedForm
              hideModeHeader
              javaGenAvailable={c.javaGenAvailable}
              javaGenStatusLoading={c.javaGenStatusLoading}
              javaGenPackers={c.javaGenPackers}
              javaGenServers={c.javaGenServers}
              javaGenMode={c.javaGenMode}
              javaOpts={c.javaOpts}
              isDirty={c.isJavaOptsDirty}
              hasGenerated={hasGeneratedAdvanced}
              scriptLoading={c.scriptLoading}
              generateDisabled={Boolean(c.trafficJsonError)}
              afterTrafficGate={trafficProfileCard}
              onChangeMode={handleSelectJavaMode}
              onChangeOpts={c.setJavaOpts}
              onGenerate={handleGenerateAdvanced}
            />

            <ArtifactAndGuideSection
              controller={c}
              mode="advanced"
              awaitingGenerate={!hasGeneratedAdvanced}
              isStale={c.isJavaOptsDirty && hasGeneratedAdvanced}
              onRetry={handleGenerateAdvanced}
            />
          </>
        ) : (
          builtinBody
        )}
      </div>
    </div>
  );
};
