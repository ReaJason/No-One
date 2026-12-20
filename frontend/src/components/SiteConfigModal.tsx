import React from 'react';

import { CreateSiteModal } from '@/components/site-config/CreateSiteModal';
import { EditSiteModal } from '@/components/site-config/EditSiteModal';
import type { SiteConfigModalProps } from '@/components/site-config/useSiteConfigController';

export const SiteConfigModal: React.FC<SiteConfigModalProps> = (props) => {
  if (props.site) {
    return <EditSiteModal {...props} />;
  }
  return <CreateSiteModal {...props} />;
};
