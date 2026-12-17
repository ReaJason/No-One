import { lazy, Suspense, useEffect, useState } from 'react';

import type { SiteConfigModalProps } from '@/components/site-config/useSiteConfigController';

const SiteConfigModal = lazy(() =>
  import('@/components/SiteConfigModal').then((module) => ({ default: module.SiteConfigModal }))
);

export function DeferredSiteConfigModal(props: SiteConfigModalProps) {
  const [hasOpened, setHasOpened] = useState(props.open);

  useEffect(() => {
    if (props.open) setHasOpened(true);
  }, [props.open]);

  if (!hasOpened) return null;
  return (
    <Suspense fallback={null}>
      <SiteConfigModal {...props} />
    </Suspense>
  );
}
