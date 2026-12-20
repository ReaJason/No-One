import React, { useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { ArrowDown01Icon } from '@hugeicons/core-free-icons';

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { TooltipLabel } from '@/components/ui/tooltip';
import { useI18n } from '@/lib/i18n';
import type { CommandIdentity, PrivilegeView } from '@/types';

interface Props {
  username: string;
  identity: CommandIdentity;
  view?: PrivilegeView | null;
  onIdentityChange: (identity: CommandIdentity) => void;
}

export const TerminalIdentitySelector: React.FC<Props> = ({
  username,
  identity,
  view,
  onIdentityChange,
}) => {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const elevatedAvailable = view?.status === 'elevated';
  const originalLabel = username.trim() || t('priv.command_original');
  const elevatedLabel = view?.identity?.trim() || t('priv.command_elevated');
  const selectedLabel =
    identity === 'elevated' && elevatedAvailable ? elevatedLabel : originalLabel;
  const elevatedStatus = elevatedAvailable
    ? elevatedLabel
    : view?.status === 'expired'
      ? t('priv.badge_expired')
      : view?.status === 'elevating'
        ? t('priv.badge_elevating')
        : t('priv.badge_none');

  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <TooltipLabel content={t('priv.identity_route')} side="bottom">
        <DropdownMenuTrigger
          render={
            <button
              type="button"
              aria-label={`${t('priv.identity_route')}: ${selectedLabel}`}
              data-testid="privilege-identity-route"
              className="inline-flex h-6 max-w-64 shrink-0 cursor-pointer items-center gap-1 rounded-sm px-1 font-mono text-[11px] font-semibold transition-colors hover:bg-muted/60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/50 data-popup-open:bg-muted/60"
            />
          }
        >
          <span className="truncate">{selectedLabel}</span>
          <HugeiconsIcon icon={ArrowDown01Icon} strokeWidth={2} className="size-3 shrink-0" />
        </DropdownMenuTrigger>
      </TooltipLabel>
      <DropdownMenuContent align="start" className="min-w-64">
        <DropdownMenuGroup>
          <DropdownMenuLabel className="px-2 py-1 text-[11px]">
            {t('priv.identity_route')}
          </DropdownMenuLabel>
          <DropdownMenuRadioGroup
            value={identity}
            onValueChange={(value) => {
              if (value === 'elevated') {
                if (elevatedAvailable) {
                  onIdentityChange('elevated');
                  setOpen(false);
                }
                return;
              }
              onIdentityChange('original');
              setOpen(false);
            }}
          >
            <DropdownMenuRadioItem
              value="original"
              data-testid="privilege-identity-original"
              className="items-start"
            >
              <span className="flex min-w-0 flex-col gap-1">
                <span className="font-medium text-foreground">{t('priv.command_original')}</span>
                <span className="max-w-52 truncate font-mono text-[10px] text-muted-foreground">
                  {originalLabel}
                </span>
              </span>
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem
              value="elevated"
              disabled={!elevatedAvailable}
              data-testid="privilege-identity-elevated"
              className="items-start"
            >
              <span className="flex min-w-0 flex-col gap-1">
                <span className="font-medium text-foreground">{t('priv.command_elevated')}</span>
                <span className="max-w-52 truncate font-mono text-[10px] text-muted-foreground">
                  {elevatedStatus}
                </span>
              </span>
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
};
