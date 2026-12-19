import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  CheckmarkCircle02Icon,
  PencilEdit01Icon,
} from '@hugeicons/core-free-icons';

import { keyValueRowsToRecord } from '@/components/site-config/KeyValueListEditor';
import type { SiteConfigController } from '@/components/site-config/useSiteConfigController';
import type { WizardStep } from '@/components/site-wizard/WizardStepper';
import { Button } from '@/components/ui/button';
import { PropertyItem, PropertyList } from '@/components/ui/property-list';
import { TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { shortContractHash } from '@/lib/trafficProfile';

interface Props {
  controller: SiteConfigController;
  onJumpToStep: (step: WizardStep) => void;
  headingRef?: React.RefObject<HTMLHeadingElement | null>;
}

export const StepReviewConfirm: React.FC<Props> = ({ controller: c, onJumpToStep, headingRef }) => {
  const { t } = useI18n();
  const runtimeMeta = getRuntimeMeta(c.runtime, t);
  const selectedGroup = c.groupOptions.find((g) => g.id === c.groupId);
  const compiledHash = c.script?.traffic_profile_hash || c.script?.traffic_profile?.hash || '';

  const headerKeys = Object.keys(keyValueRowsToRecord(c.headerRows));
  const queryKeys = Object.keys(keyValueRowsToRecord(c.queryParamRows));
  const activeProfileOption = c.script?.available_profiles?.find(
    (p) => p.id === (c.scriptProfile || c.script?.profile)
  );

  let generatorModeSummary: string | null = null;
  if (c.runtime === 'java') {
    const classNameSuffix = c.javaOpts.class_name ? ` · ${c.javaOpts.class_name}` : '';
    generatorModeSummary =
      c.javaGenMode === 'advanced'
        ? `${t('modal.javagen_advanced')} (${c.javaOpts.container} · ${c.javaOpts.component} · JDK ${c.javaOpts.target_jdk} · ${c.javaOpts.packer}${classNameSuffix})`
        : t('modal.javagen_builtin');
  } else if (activeProfileOption) {
    generatorModeSummary = activeProfileOption.label;
  }

  const advancedDetails: Array<{ label: string; value: string }> = [];
  if (c.proxyUrl.trim()) {
    advancedDetails.push({ label: t('modal.proxy'), value: c.proxyUrl.trim() });
  }
  if (c.tlsVerify || c.caCertPem.trim()) {
    const tlsParts = [
      c.tlsVerify ? t('wizard.review_tls_strict_on') : '',
      c.caCertPem.trim() ? t('wizard.review_custom_ca_set') : '',
    ].filter(Boolean);
    advancedDetails.push({ label: t('modal.tls_ca'), value: tlsParts.join(', ') });
  }
  if (headerKeys.length > 0) {
    advancedDetails.push({ label: t('modal.custom_headers'), value: headerKeys.join(', ') });
  }
  if (queryKeys.length > 0) {
    advancedDetails.push({ label: t('modal.custom_query_params'), value: queryKeys.join(', ') });
  }

  function renderTestStatus() {
    if (c.testState.status === 'ok') {
      return (
        <span className="inline-flex items-center gap-2 text-status-ok">
          <HugeiconsIcon icon={CheckmarkCircle02Icon} strokeWidth={2} className="size-3.5" />
          {t('wizard.review_test_passed', {
            rtt: c.testState.rttMs ?? 0,
            runtime: c.testState.runtimeReported || runtimeMeta.label,
          })}
        </span>
      );
    }
    if (c.testState.status === 'error') {
      return (
        <span className="inline-flex items-center gap-2 text-destructive">
          <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} className="size-3.5" />
          {t('wizard.review_test_failed')}
        </span>
      );
    }
    return <span className="text-muted-foreground">{t('wizard.review_test_skipped')}</span>;
  }

  return (
    <div className="flex flex-col gap-6" data-testid="wizard-panel-review">
      <h3
        ref={headingRef}
        tabIndex={-1}
        className="font-heading text-sm font-semibold text-foreground outline-none"
      >
        <ZhHeadingText>{t('wizard.review_heading')}</ZhHeadingText>
      </h3>

      <section className="flex flex-col gap-3 border-t border-border/60 pt-4">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs font-semibold text-foreground">{t('wizard.review_basics')}</span>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="review-edit-step-1"
            onClick={() => onJumpToStep(1)}
          >
            <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('wizard.review_edit_step')}
          </Button>
        </div>
        <PropertyList className="sm:grid-cols-2">
          <PropertyItem label={t('modal.site_name')} valueClassName="font-medium">
            {c.name.trim() || '—'}
          </PropertyItem>
          <PropertyItem label={t('modal.runtime')}>{runtimeMeta.fullLabel}</PropertyItem>
          <PropertyItem label={t('modal.group')} wide valueClassName="wrap-anywhere">
            {selectedGroup?.pathLabel || c.groupId}
          </PropertyItem>
        </PropertyList>
      </section>

      <section className="flex flex-col gap-3 border-t border-border/60 pt-4">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs font-semibold text-foreground">{t('wizard.review_script')}</span>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="review-edit-step-2"
            onClick={() => onJumpToStep(2)}
          >
            <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('wizard.review_edit_step')}
          </Button>
        </div>
        <PropertyList className="sm:grid-cols-2">
          <PropertyItem label={t('modal.connector_script')} valueClassName="font-mono">
            {c.script?.filename || runtimeMeta.scriptFilename}
          </PropertyItem>
          {generatorModeSummary && (
            <PropertyItem label={t('wizard.review_script_mode')} valueClassName="wrap-anywhere">
              {generatorModeSummary}
            </PropertyItem>
          )}
          <PropertyItem label={t('tp.section_title')}>
            {c.parsedTrafficProfile?.name || t('common.none')}
          </PropertyItem>
          {compiledHash && (
            <PropertyItem label={t('tp.script_hash_label')} valueClassName="font-mono">
              <TooltipLabel content={compiledHash} touchBehavior="tap">
                <span
                  tabIndex={0}
                  className="inline-block rounded-sm text-[11px] text-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                >
                  {shortContractHash(compiledHash)}
                </span>
              </TooltipLabel>
            </PropertyItem>
          )}
        </PropertyList>
      </section>

      <section className="flex flex-col gap-3 border-t border-border/60 pt-4">
        <div className="flex items-center justify-between gap-2">
          <span className="text-xs font-semibold text-foreground">
            {t('wizard.review_connection')}
          </span>
          <Button
            type="button"
            size="xs"
            variant="ghost"
            data-testid="review-edit-step-3"
            onClick={() => onJumpToStep(3)}
          >
            <HugeiconsIcon icon={PencilEdit01Icon} strokeWidth={2} data-icon="inline-start" />
            {t('wizard.review_edit_step')}
          </Button>
        </div>
        <PropertyList className="sm:grid-cols-2">
          <PropertyItem label={t('modal.endpoint')} wide stacked>
            <TruncatedTooltip
              className="block font-mono text-foreground"
              content={c.endpoint || undefined}
            >
              {c.endpoint.trim() || t('wizard.review_endpoint_empty')}
            </TruncatedTooltip>
          </PropertyItem>
          {advancedDetails.length > 0 ? (
            advancedDetails.map((detail) => (
              <PropertyItem
                key={detail.label}
                label={detail.label}
                wide
                valueClassName="font-mono text-[11px]"
              >
                <TruncatedTooltip className="block" content={detail.value}>
                  {detail.value}
                </TruncatedTooltip>
              </PropertyItem>
            ))
          ) : (
            <PropertyItem label={t('wizard.advanced_options')} wide>
              {t('wizard.advanced_none')}
            </PropertyItem>
          )}
          <PropertyItem label={t('wizard.review_test_status')} wide>
            {renderTestStatus()}
          </PropertyItem>
        </PropertyList>
      </section>
    </div>
  );
};
