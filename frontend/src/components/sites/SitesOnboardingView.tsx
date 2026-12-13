import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  ArrowRight01Icon,
  McpServerIcon,
  PlusSignIcon,
  SlidersHorizontalIcon,
} from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { useI18n, type I18nKey } from '@/lib/i18n';
import { getRuntimeMeta, RUNTIME_ORDER } from '@/lib/runtimeMeta';
import type { RuntimeType } from '@/types';

const RUNTIME_DESC_KEYS: Record<RuntimeType, I18nKey> = {
  java: 'wizard.runtime_java_desc',
  dotnet: 'wizard.runtime_dotnet_desc',
  nodejs: 'wizard.runtime_nodejs_desc',
  php: 'wizard.runtime_php_desc',
  asp: 'wizard.runtime_asp_desc',
};

interface Props {
  onStartWizard: (runtime?: RuntimeType) => void;
  onOpenTrafficProfilesLibrary?: () => void;
  onOpenMcpAccess?: () => void;
}

export const SitesOnboardingView: React.FC<Props> = ({
  onStartWizard,
  onOpenTrafficProfilesLibrary,
  onOpenMcpAccess,
}) => {
  const { t } = useI18n();

  const steps = [
    {
      num: '01',
      title: t('sites.onboarding_step1_title'),
      desc: t('sites.onboarding_step1_desc'),
    },
    {
      num: '02',
      title: t('sites.onboarding_step2_title'),
      desc: t('sites.onboarding_step2_desc'),
    },
    {
      num: '03',
      title: t('sites.onboarding_step3_title'),
      desc: t('sites.onboarding_step3_desc'),
    },
  ];

  return (
    <div
      className="mx-auto flex w-full max-w-4xl flex-col gap-6 py-4"
      data-testid="empty-sites-hint"
    >
      {/* Header & primary CTA */}
      <div className="flex flex-wrap items-center justify-between gap-4 rounded-md border border-border bg-card p-5">
        <h2 className="font-heading text-sm font-semibold tracking-tight text-foreground">
          {t('sites.onboarding_title')}
        </h2>
        <Button size="sm" data-testid="open-create-site-btn" onClick={() => onStartWizard()}>
          <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
          {t('sites.new_site')}
        </Button>
      </div>

      {/* 3-step workflow summary */}
      <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
        {steps.map((step) => (
          <div
            key={step.num}
            className="flex flex-col gap-1.5 rounded-md border border-border/80 bg-muted/20 p-4"
          >
            <span className="font-mono text-[10px] font-semibold text-primary">{step.num}</span>
            <h3 className="font-heading text-xs font-semibold text-foreground">{step.title}</h3>
            <p className="text-xs leading-relaxed text-muted-foreground">{step.desc}</p>
          </div>
        ))}
      </div>

      {/* Quick start by runtime */}
      <div className="flex flex-col gap-3">
        <h3 className="font-heading text-xs font-semibold text-foreground">
          {t('sites.onboarding_quick_start')}
        </h3>

        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
          {RUNTIME_ORDER.map((rt) => {
            const meta = getRuntimeMeta(rt, t);
            return (
              <button
                key={rt}
                type="button"
                data-testid={`onboarding-runtime-${rt}`}
                onClick={() => onStartWizard(rt)}
                className="group flex cursor-pointer flex-col gap-2 rounded-md border border-border bg-card p-3.5 text-left transition-colors hover:border-primary/50 hover:bg-muted/30"
              >
                <div className="flex items-center justify-between gap-2">
                  <span className="font-heading text-xs font-semibold text-foreground">
                    {meta.fullLabel}
                  </span>
                  <HugeiconsIcon
                    icon={ArrowRight01Icon}
                    strokeWidth={2}
                    className="size-3.5 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-primary"
                  />
                </div>
                <p className="text-[11px] leading-relaxed text-muted-foreground">
                  {t(RUNTIME_DESC_KEYS[rt])}
                </p>
                <span className="mt-auto w-fit rounded-sm bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                  {meta.scriptFilename}
                </span>
              </button>
            );
          })}
        </div>
      </div>

      {/* Secondary workspace links */}
      {(onOpenTrafficProfilesLibrary || onOpenMcpAccess) && (
        <div className="flex flex-wrap items-center gap-2 border-t border-border/70 pt-4">
          {onOpenTrafficProfilesLibrary && (
            <Button
              type="button"
              size="xs"
              variant="outline"
              onClick={onOpenTrafficProfilesLibrary}
            >
              <HugeiconsIcon icon={SlidersHorizontalIcon} strokeWidth={2} data-icon="inline-start" />
              {t('sites.onboarding_manage_profiles')}
            </Button>
          )}
          {onOpenMcpAccess && (
            <Button type="button" size="xs" variant="outline" onClick={onOpenMcpAccess}>
              <HugeiconsIcon icon={McpServerIcon} strokeWidth={2} data-icon="inline-start" />
              {t('sites.onboarding_manage_mcp')}
            </Button>
          )}
        </div>
      )}
    </div>
  );
};
