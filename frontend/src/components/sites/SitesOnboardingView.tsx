import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { PlusSignIcon } from '@hugeicons/core-free-icons';

import { Button } from '@/components/ui/button';
import { ZhHeadingText } from '@/components/ui/zh-heading-text';
import { useI18n } from '@/lib/i18n';
import type { RuntimeType } from '@/types';

interface Props {
  onStartWizard: (runtime?: RuntimeType) => void;
  onImportSite?: () => void;
  onOpenGenerator?: () => void;
  onOpenTrafficProfilesLibrary?: () => void;
  onOpenMcpAccess?: () => void;
}

export const SitesOnboardingView: React.FC<Props> = ({
  onStartWizard,
  onImportSite,
  onOpenGenerator,
  onOpenTrafficProfilesLibrary,
  onOpenMcpAccess,
}) => {
  const { t } = useI18n();

  return (
    <div
      data-testid="empty-sites-hint"
      className="noone-empty-enter flex min-h-72 w-full flex-1 items-center justify-center px-4 py-8 sm:px-6"
    >
      <div className="mx-auto w-full max-w-4xl">
        <div className="mx-auto mb-10 max-w-xl text-center">
          <h2 className="font-heading text-xl font-semibold tracking-tight text-balance text-foreground">
            <ZhHeadingText>{t('onboarding.title')}</ZhHeadingText>
          </h2>
          <p className="mt-2 text-sm leading-relaxed font-prose text-balance text-muted-foreground">
            {t('empty.sites_desc')}
          </p>
        </div>

        <section
          aria-label={t('onboarding.steps_label')}
          className="grid grid-cols-1 gap-6 md:grid-cols-3"
        >
          {/* Step 1: Generate Connector */}
          <div
            data-testid="onboarding-step-1"
            className="flex flex-col justify-between rounded-lg border border-border bg-card p-6"
          >
            <div>
              <h3 className="font-heading text-sm font-semibold text-foreground">
                <ZhHeadingText>{t('onboarding.step1_title')}</ZhHeadingText>
              </h3>
              <p className="mt-2 text-sm leading-relaxed font-prose text-muted-foreground">
                {t('onboarding.step1_desc')}
              </p>
            </div>
            {onOpenGenerator && (
              <div className="mt-6">
                <Button
                  type="button"
                  size="sm"
                  data-testid="onboarding-open-generator-btn"
                  onClick={onOpenGenerator}
                >
                  {t('create_site.open_generator')}
                </Button>
              </div>
            )}
          </div>

          {/* Step 2: Add & Test Site */}
          <div
            data-testid="onboarding-step-2"
            className="flex flex-col justify-between rounded-lg border border-border bg-card p-6"
          >
            <div>
              <h3 className="font-heading text-sm font-semibold text-foreground">
                <ZhHeadingText>{t('onboarding.step2_title')}</ZhHeadingText>
              </h3>
              <p className="mt-2 text-sm leading-relaxed font-prose text-muted-foreground">
                {t('onboarding.step2_desc')}
              </p>
            </div>
            <div className="mt-6 flex flex-wrap items-center gap-2">
              <Button
                type="button"
                size="sm"
                variant="outline"
                data-testid="open-create-site-btn"
                onClick={() => onStartWizard()}
              >
                <HugeiconsIcon icon={PlusSignIcon} strokeWidth={2} data-icon="inline-start" />
                {t('sites.new_site')}
              </Button>
              {onImportSite && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  data-testid="open-import-site-btn"
                  onClick={onImportSite}
                >
                  {t('import_site.open_btn')}
                </Button>
              )}
            </div>
          </div>

          {/* Step 3: Workspace Tools */}
          <div
            data-testid="onboarding-step-3"
            className="flex flex-col justify-between rounded-lg border border-border bg-card p-6"
          >
            <div>
              <h3 className="font-heading text-sm font-semibold text-foreground">
                <ZhHeadingText>{t('onboarding.step3_title')}</ZhHeadingText>
              </h3>
              <p className="mt-2 text-sm leading-relaxed font-prose text-muted-foreground">
                {t('onboarding.step3_desc')}
              </p>
            </div>
            <div className="mt-6 flex flex-wrap items-center gap-4">
              {onOpenTrafficProfilesLibrary && (
                <Button
                  type="button"
                  size="xs"
                  variant="link"
                  className="h-auto px-0 text-xs font-medium"
                  data-testid="onboarding-traffic-profiles-btn"
                  onClick={onOpenTrafficProfilesLibrary}
                >
                  {t('nav.traffic_profiles')}
                </Button>
              )}
              {onOpenMcpAccess && (
                <Button
                  type="button"
                  size="xs"
                  variant="link"
                  className="h-auto px-0 text-xs font-medium"
                  data-testid="onboarding-mcp-access-btn"
                  onClick={onOpenMcpAccess}
                >
                  {t('nav.mcp')}
                </Button>
              )}
            </div>
          </div>
        </section>
      </div>
    </div>
  );
};
