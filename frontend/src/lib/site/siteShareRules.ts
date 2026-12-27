import type { I18nKey } from '../i18n.tsx';
import type { Site } from '../../types.ts';

export function canShareSite(site: Pick<Site, 'endpoint' | 'credential_bound'>): boolean {
  return Boolean(site.endpoint?.trim()) && site.credential_bound;
}

export function getShareSiteDisabledReasonKey(
  site: Pick<Site, 'endpoint' | 'credential_bound'>
): I18nKey | undefined {
  if (!site.endpoint?.trim()) {
    return 'share.disabled_missing_endpoint';
  }
  if (!site.credential_bound) {
    return 'share.disabled_unbound_credential';
  }
  return undefined;
}
