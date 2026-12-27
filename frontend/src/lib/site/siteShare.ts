import { api, formatErrorHint } from '@/api';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import type { TranslateFn } from '@/lib/i18n';
import { canShareSite, getShareSiteDisabledReasonKey } from '@/lib/site/siteShareRules';
import { postSyncMessage } from '@/lib/windowSync';
import type { ImportSiteShareResponse, Site } from '@/types';

export { canShareSite };

export function getShareSiteDisabledReason(
  site: Pick<Site, 'endpoint' | 'credential_bound'>,
  t: TranslateFn
): string | undefined {
  const key = getShareSiteDisabledReasonKey(site);
  return key ? t(key) : undefined;
}

export async function copySiteShareLinks(
  sites: Site[],
  t: TranslateFn,
  options?: { includeProxy?: boolean }
): Promise<boolean> {
  const includeProxy = options?.includeProxy ?? true;
  const shareable = sites.filter((site) => canShareSite(site));
  const skippedCount = sites.length - shareable.length;

  if (shareable.length === 0) {
    pushToast(t('share.toast_no_shareable'), 'info');
    return false;
  }

  try {
    const res = await api.createSiteShareLinks({
      site_ids: shareable.map((site) => site.id),
      include_proxy: includeProxy,
    });
    const copied = await copyText(res.text);
    if (!copied) {
      pushToast(t('share.toast_copy_failed'), 'error');
      return false;
    }

    const anyHasSiteProxy = res.items.some((item) => item.has_site_proxy);
    const anyHasProxy = includeProxy && res.items.some((item) => item.has_proxy);
    const stripProxyAction = anyHasProxy
      ? {
          label: t('share.action_copy_without_proxy'),
          testId: 'toast-copy-share-without-proxy-btn',
          onClick: () => {
            void copySiteShareLinks(shareable, t, { includeProxy: false });
          },
        }
      : undefined;

    if (shareable.length === 1 && skippedCount === 0) {
      const targetName = shareable[0].name;
      pushToast(
        includeProxy
          ? t('share.toast_copied_single', { name: targetName })
          : t('share.toast_copied_single_no_proxy', { name: targetName }),
        'success',
        anyHasProxy ? 5500 : 3500,
        stripProxyAction
      );
    } else if (skippedCount > 0) {
      pushToast(
        t('share.toast_copied_partial', { ok: shareable.length, skipped: skippedCount }),
        'info',
        anyHasProxy ? 5500 : 4000,
        stripProxyAction
      );
    } else {
      pushToast(
        includeProxy
          ? t('share.toast_copied_many', { count: shareable.length })
          : t('share.toast_copied_many_no_proxy', { count: shareable.length }),
        'success',
        anyHasProxy ? 5500 : 3500,
        stripProxyAction
      );
    }
    if (anyHasSiteProxy) {
      pushToast(t('share.toast_site_proxy_omitted'), 'info', 5500);
    }
    return true;
  } catch (err) {
    pushToast(formatErrorHint(err), 'error');
    return false;
  }
}

export async function finalizeSiteShareImport(
  result: ImportSiteShareResponse,
  options: {
    enterSite?: Site;
    t: TranslateFn;
    onRefresh: (broadcastSiteId?: string) => Promise<void>;
    onEnterSite: (site: Site) => Promise<void> | void;
  }
): Promise<void> {
  const { enterSite, t, onRefresh, onEnterSite } = options;
  const primaryItem = result.items[0];
  postSyncMessage({ type: 'sites-changed' });

  if (enterSite) {
    await Promise.all([onEnterSite(enterSite), onRefresh(primaryItem?.site.id || '')]);
    return;
  }

  await onRefresh(primaryItem?.site.id || '');
  const siteProxyCleared =
    Boolean(result.site_proxy_cleared) ||
    result.items.some((item) => Boolean(item.site_proxy_cleared));
  if (siteProxyCleared) {
    pushToast(t('import_site.toast_site_proxy_cleared'), 'info', 5500);
  }

  if (result.items.length === 1 && primaryItem) {
    const target = primaryItem.site;
    const enterAction =
      primaryItem.action !== 'skipped'
        ? {
            label: t('sites.enter_site'),
            testId: 'enter-imported-site-btn',
            onClick: () => void onEnterSite(target),
          }
        : undefined;
    if (primaryItem.action === 'created') {
      pushToast(
        t('import_site.toast_imported_single', { name: target.name }),
        'success',
        5500,
        enterAction
      );
    } else if (primaryItem.action === 'updated') {
      pushToast(
        t('import_site.toast_updated_single', { name: target.name }),
        'success',
        5500,
        enterAction
      );
    } else {
      pushToast(t('import_site.toast_skipped_single', { name: target.name }), 'info');
    }
    return;
  }

  pushToast(
    t('import_site.toast_imported_summary', {
      created: result.created.length,
      updated: result.updated.length,
      skipped: result.skipped.length,
    }),
    result.created.length > 0 || result.updated.length > 0 ? 'success' : 'info'
  );
}
