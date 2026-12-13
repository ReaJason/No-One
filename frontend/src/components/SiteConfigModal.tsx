import React from 'react';

import { EditSiteModal } from '@/components/site-config/EditSiteModal';
import type { SiteConfigModalProps } from '@/components/site-config/useSiteConfigController';
import { CreateSiteWizardModal } from '@/components/site-wizard/CreateSiteWizardModal';

export const SiteConfigModal: React.FC<SiteConfigModalProps> = (props) => {
  if (props.site) {
    return <EditSiteModal {...props} />;
  }
  return <CreateSiteWizardModal {...props} />;
};
