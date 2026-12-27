import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import type { TranslateFn } from '@/lib/i18n';
import { serializeTrafficProfileForClipboard } from '@/lib/traffic/trafficProfileTransfer';
import type { TrafficProfile } from '@/types';

export interface ImportTrafficProfileResultSummary {
  items: Array<{
    action: 'created' | 'updated' | 'skipped';
    profile: TrafficProfile;
  }>;
  created: TrafficProfile[];
  updated: TrafficProfile[];
  skipped: TrafficProfile[];
}

export async function copyTrafficProfileJSON(
  profile: TrafficProfile,
  t: TranslateFn
): Promise<boolean> {
  const text = serializeTrafficProfileForClipboard(profile);
  const ok = await copyText(text);
  if (!ok) {
    pushToast(t('common.copy_failed'), 'error');
    return false;
  }
  pushToast(t('tp.toast_exported', { name: profile.name }), 'success');
  return true;
}

export function showTrafficProfileImportToast(
  result: ImportTrafficProfileResultSummary,
  t: TranslateFn
): void {
  const primary = result.items[0];
  if (result.items.length === 1 && primary) {
    if (primary.action === 'created') {
      pushToast(t('tp.toast_imported', { name: primary.profile.name }), 'success');
    } else if (primary.action === 'updated') {
      pushToast(t('tp.toast_imported_updated', { name: primary.profile.name }), 'success');
    } else {
      pushToast(t('tp.toast_imported_skipped', { name: primary.profile.name }), 'info');
    }
    return;
  }

  pushToast(
    t('tp.toast_imported_summary', {
      created: result.created.length,
      updated: result.updated.length,
      skipped: result.skipped.length,
    }),
    result.created.length > 0 || result.updated.length > 0 ? 'success' : 'info'
  );
}
