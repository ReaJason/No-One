import { lazy, Suspense, useEffect, useState } from 'react';

import type { ImportSiteModalProps } from '@/components/site-config/ImportSiteModal';

const ImportSiteModal = lazy(() =>
  import('@/components/site-config/ImportSiteModal').then((module) => ({
    default: module.ImportSiteModal,
  }))
);

export function DeferredImportSiteModal(props: ImportSiteModalProps) {
  const [hasOpened, setHasOpened] = useState(props.open);

  useEffect(() => {
    if (props.open) setHasOpened(true);
  }, [props.open]);

  if (!hasOpened) return null;
  return (
    <Suspense fallback={null}>
      <ImportSiteModal {...props} />
    </Suspense>
  );
}
