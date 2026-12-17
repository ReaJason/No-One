import { api, formatErrorHint } from '@/api';
import { pushToast } from '@/components/ui/toast';
import { copyText } from '@/lib/clipboard';
import type { TranslateFn } from '@/lib/i18n';
import type { ExportResult } from '@/types';

export async function exportWorkspaceDatabase(
  t: TranslateFn,
  onAfterExport?: () => Promise<void> | void
): Promise<ExportResult | null> {
  try {
    const res = await api.exportDatabase();
    pushToast(
      t('local.toast_exported', {
        path: res.path,
        bytes: res.size_bytes,
      }),
      'success',
      6000,
      {
        label: t('common.copy_path'),
        onClick: () => {
          void (async () => {
            if (await copyText(res.path)) {
              pushToast(
                t('common.copied_item', { label: t('local.export_path_label') }),
                'success'
              );
            }
          })();
        },
      }
    );
    if (onAfterExport) {
      await onAfterExport();
    }
    return res;
  } catch (err) {
    pushToast(formatErrorHint(err), 'error');
    return null;
  }
}
