import React from 'react';
import { PlusSignIcon } from '@hugeicons/core-free-icons';

import { EmptyState } from '@/components/empty/EmptyState';
import { SitesWireframe } from '@/components/empty/EmptyWireframes';
import { useI18n } from '@/lib/i18n';
import type { RuntimeType } from '@/types';

interface Props {
  onStartWizard: (runtime?: RuntimeType) => void;
  onOpenTrafficProfilesLibrary?: () => void;
  onOpenMcpAccess?: () => void;
}

export const SitesOnboardingView: React.FC<Props> = ({ onStartWizard }) => {
  const { t } = useI18n();

  return (
    <EmptyState
      size="page"
      data-testid="empty-sites-hint"
      picture={<SitesWireframe accent locked={false} />}
      title={t('sites.empty')}
      description={t('empty.sites_desc')}
      actions={[
        {
          label: t('sites.new_site'),
          onClick: () => onStartWizard(),
          variant: 'primary',
          icon: PlusSignIcon,
          testId: 'open-create-site-btn',
        },
      ]}
    />
  );
};
