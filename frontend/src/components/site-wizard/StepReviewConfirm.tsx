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
import { TooltipLabel, TruncatedTooltip } from '@/components/ui/tooltip';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useI18n } from '@/lib/i18n';
import { getRuntimeMeta } from '@/lib/runtimeMeta';
import { shortContractHash } from '@/lib/trafficProfile';

function redactProxyUrl(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  try {
    const parsed = new URL(trimmed);
    if (parsed.username || parsed.password) {
      parsed.username = '***';
      parsed.password = '***';
      return parsed.toString();
    }
    return trimmed;
  } catch {
    return trimmed.includes('@') ? trimmed.replace(/\/\/[^@]+@/, '//***@') : trimmed;
  }
}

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

  const advancedDetails: string[] = [];
  if (c.proxyUrl.trim()) {
    advancedDetails.push(`${t('modal.proxy')}: ${redactProxyUrl(c.proxyUrl)}`);
  }
  if (c.tlsVerify || c.caCertPem.trim()) {
    const tlsParts = [
      c.tlsVerify ? t('wizard.review_tls_strict_on') : '',
      c.caCertPem.trim() ? t('wizard.review_custom_ca_set') : '',
    ].filter(Boolean);
    advancedDetails.push(`${t('modal.tls_ca')}: ${tlsParts.join(', ')}`);
  }
  if (headerKeys.length > 0) {
    advancedDetails.push(`${t('modal.custom_headers')}: ${headerKeys.join(', ')}`);
  }
  if (queryKeys.length > 0) {
    advancedDetails.push(`${t('modal.custom_query_params')}: ${queryKeys.join(', ')}`);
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

      {/* Section 1: Runtime & Identity */}
      <section className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4">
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
        <dl className="grid grid-cols-[120px_1fr] gap-y-2 text-xs">
          <dt className="text-muted-foreground">{t('modal.site_name')}</dt>
          <dd className="font-medium text-foreground">{c.name.trim() || '—'}</dd>
          <dt className="text-muted-foreground">{t('modal.runtime')}</dt>
          <dd className="text-foreground">{runtimeMeta.fullLabel}</dd>
          <dt className="text-muted-foreground">{t('modal.group')}</dt>
          <dd className="text-foreground">{selectedGroup?.pathLabel || c.groupId}</dd>
        </dl>
      </section>

      {/* Section 2: Connector & Traffic Profile */}
      <section className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4">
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
        <dl className="grid grid-cols-[120px_1fr] gap-y-2 text-xs">
          <dt className="text-muted-foreground">{t('modal.connector_script')}</dt>
          <dd className="font-mono text-foreground">
            {c.script?.filename || runtimeMeta.scriptFilename}
          </dd>
          {generatorModeSummary && (
            <>
              <dt className="text-muted-foreground">{t('wizard.review_script_mode')}</dt>
              <dd className="text-foreground">{generatorModeSummary}</dd>
            </>
          )}
          <dt className="text-muted-foreground">{t('tp.section_title')}</dt>
          <dd className="flex flex-wrap items-center gap-2 text-foreground">
            <span>{c.parsedTrafficProfile?.name || t('common.none')}</span>
            {compiledHash && (
              <TooltipLabel
                content={`${t('tp.script_hash_label')}: ${compiledHash}`}
                touchBehavior="tap"
              >
                <span
                  tabIndex={0}
                  className="whitespace-nowrap rounded-sm bg-primary/10 px-2 py-1 font-mono text-[10px] text-primary outline-none focus-visible:ring-1 focus-visible:ring-ring/50"
                >
                  {t('tp.script_hash_label')} {shortContractHash(compiledHash)}
                </span>
              </TooltipLabel>
            )}
          </dd>
        </dl>
      </section>

      {/* Section 3: Connection & Transport */}
      <section className="flex flex-col gap-3 rounded-2xl border border-border bg-card p-4">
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
        <dl className="grid grid-cols-[120px_1fr] gap-y-2 text-xs">
          <dt className="text-muted-foreground">{t('modal.endpoint')}</dt>
          <TruncatedTooltip
            as="dd"
            className="font-mono text-foreground"
            content={c.endpoint || undefined}
          >
            {c.endpoint.trim() || t('wizard.review_endpoint_empty')}
          </TruncatedTooltip>
          <dt className="text-muted-foreground">{t('wizard.advanced_options')}</dt>
          <dd className="text-foreground">
            {advancedDetails.length > 0 ? (
              <ul className="flex flex-col gap-1 font-mono text-[11px] text-foreground">
                {advancedDetails.map((detail, idx) => (
                  <TruncatedTooltip as="li" key={idx} content={detail}>
                    {detail}
                  </TruncatedTooltip>
                ))}
              </ul>
            ) : (
              t('wizard.advanced_none')
            )}
          </dd>
          <dt className="text-muted-foreground">{t('wizard.review_test_status')}</dt>
          <dd className="text-foreground">{renderTestStatus()}</dd>
        </dl>
      </section>
    </div>
  );
};
