import React from 'react';

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { useI18n } from '@/lib/i18n';
import type { HopUpgradeConflict } from '@/lib/siteProxy';

interface Props {
  rotateConfirmOpen: boolean;
  onRotateConfirmOpenChange: (open: boolean) => void;
  onConfirmRotateKey: () => void;
  discardConfirmOpen: boolean;
  onDiscardConfirmOpenChange: (open: boolean) => void;
  onConfirmDiscard: () => void;
  hopUpgradePrompt?: HopUpgradeConflict | null;
  onDismissHopUpgrade?: () => void;
  onConfirmHopUpgrade?: () => void;
}

export const SiteConfigConfirmDialogs: React.FC<Props> = ({
  rotateConfirmOpen,
  onRotateConfirmOpenChange,
  onConfirmRotateKey,
  discardConfirmOpen,
  onDiscardConfirmOpenChange,
  onConfirmDiscard,
  hopUpgradePrompt = null,
  onDismissHopUpgrade,
  onConfirmHopUpgrade,
}) => {
  const { t } = useI18n();

  return (
    <>
      <AlertDialog open={rotateConfirmOpen} onOpenChange={onRotateConfirmOpenChange}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('modal.rotate_key_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('modal.rotate_key_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common.cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={onConfirmRotateKey}>
              {t('modal.rotate_key_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={discardConfirmOpen} onOpenChange={onDiscardConfirmOpenChange}>
        <AlertDialogContent data-testid="site-config-unsaved-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('modal.unsaved_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('modal.unsaved_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="site-config-keep-btn">
              {t('modal.unsaved_keep')}
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              data-testid="site-config-discard-btn"
              onClick={onConfirmDiscard}
            >
              {t('modal.unsaved_discard')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog
        open={Boolean(hopUpgradePrompt)}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) onDismissHopUpgrade?.();
        }}
      >
        <AlertDialogContent data-testid="hop-upgrade-confirm-modal">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('site_proxy.hop_upgrade_title')}</AlertDialogTitle>
            <AlertDialogDescription>{t('site_proxy.hop_upgrade_desc')}</AlertDialogDescription>
          </AlertDialogHeader>
          {hopUpgradePrompt && hopUpgradePrompt.siteNames.length > 0 && (
            <ul
              className="flex flex-col gap-1 rounded-lg border border-border/70 bg-muted/25 px-3 py-2 text-xs text-foreground"
              data-testid="hop-upgrade-site-list"
            >
              {hopUpgradePrompt.siteNames.map((name, idx) => (
                <li key={`${hopUpgradePrompt.siteIds[idx] || name}-${idx}`} className="font-mono">
                  {name}
                </li>
              ))}
            </ul>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel
              data-testid="hop-upgrade-cancel-btn"
              onClick={() => onDismissHopUpgrade?.()}
            >
              {t('common.cancel')}
            </AlertDialogCancel>
            <AlertDialogAction
              data-testid="hop-upgrade-confirm-btn"
              onClick={() => onConfirmHopUpgrade?.()}
            >
              {t('site_proxy.hop_upgrade_confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
};
