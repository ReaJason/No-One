import React from 'react';
import { Download01Icon, PlusSignIcon } from '@hugeicons/core-free-icons';

import { EmptyState, type EmptyAction } from '@/components/empty/EmptyState';
import { SitesWireframe } from '@/components/empty/EmptyWireframes';
import { useI18n } from '@/lib/i18n';
import type { RuntimeType } from '@/types';

interface Props {
  onStartWizard: (runtime?: RuntimeType) => void;
  onImportSite?: () => void;
  onOpenTrafficProfilesLibrary?: () => void;
  onOpenMcpAccess?: () => void;
}

export const SitesOnboardingView: React.FC<Props> = ({ onStartWizard, onImportSite }) => {
  const { t } = useI18n();

  const createAction: EmptyAction = {
    label: t('sites.new_site'),
    onClick: () => onStartWizard(),
    variant: 'primary',
    icon: PlusSignIcon,
    testId: 'open-create-site-btn',
  };

  const actions: readonly [EmptyAction] | readonly [EmptyAction, EmptyAction] = onImportSite
    ? [
        createAction,
        {
          label: t('import_site.open_btn'),
          onClick: onImportSite,
          variant: 'secondary',
          icon: Download01Icon,
          testId: 'open-import-site-btn',
        },
      ]
    : [createAction];

  return (
    <EmptyState
      size="page"
      data-testid="empty-sites-hint"
      picture={<SitesWireframe accent locked={false} />}
      title={t('sites.empty')}
      description={t('empty.sites_desc')}
      actions={actions}
    />
  );
};
