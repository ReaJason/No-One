import React, { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { Toaster as Sonner, toast } from 'sonner';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  Alert02Icon,
  AlertCircleIcon,
  CheckmarkCircle02Icon,
  InformationCircleIcon,
} from '@hugeicons/core-free-icons';

export type ToastTone = 'info' | 'success' | 'error';

export interface ToastAction {
  label: string;
  onClick: () => void;
  testId?: string;
}

export { toast };

export function pushToast(
  message: string,
  tone: ToastTone = 'info',
  durationMs?: number,
  action?: ToastAction
): string | number {
  const duration =
    durationMs !== undefined
      ? durationMs
      : tone === 'error'
      ? 4500
      : action
      ? 5500
      : tone === 'success'
      ? 2600
      : 3000;

  let toastId: string | number = '';
  const options = {
    duration,
    ...(action
      ? {
          action: action.testId ? (
            <button
              type="button"
              data-testid={action.testId}
              className="ml-auto inline-flex h-6 shrink-0 items-center rounded-md border border-border bg-background px-2 text-[11px] font-medium text-foreground transition-colors hover:bg-muted"
              onClick={(e) => {
                e.stopPropagation();
                toast.dismiss(toastId);
                action.onClick();
              }}
            >
              {action.label}
            </button>
          ) : {
            label: action.label,
            onClick: () => action.onClick(),
          },
        }
      : {}),
  };

  if (tone === 'success') {
    toastId = toast.success(message, options);
  } else if (tone === 'error') {
    toastId = toast.error(message, options);
  } else {
    toastId = toast.info(message, options);
  }
  return toastId;
}

export function dismissToast(id?: string | number): void {
  toast.dismiss(id);
}

function readDomTheme(): 'light' | 'dark' {
  if (typeof document === 'undefined') return 'light';
  return document.documentElement.classList.contains('dark') ? 'dark' : 'light';
}

export const Toaster: React.FC = () => {
  const [theme, setTheme] = useState<'light' | 'dark'>(readDomTheme);

  useEffect(() => {
    if (typeof document === 'undefined') return;
    const root = document.documentElement;
    const sync = () => setTheme(root.classList.contains('dark') ? 'dark' : 'light');
    sync();
    const obs = new MutationObserver(sync);
    obs.observe(root, { attributes: true, attributeFilter: ['class'] });
    return () => obs.disconnect();
  }, []);

  if (typeof document === 'undefined') return null;

  return createPortal(
    <div
      data-testid="toast-container"
      onPointerDown={(e) => e.stopPropagation()}
      onMouseDown={(e) => e.stopPropagation()}
    >
      <Sonner
        theme={theme}
        position="bottom-right"
        visibleToasts={4}
        gap={8}
        offset={16}
        className="toaster group"
        style={
          {
            '--normal-bg': 'var(--popover)',
            '--normal-text': 'var(--popover-foreground)',
            '--normal-border': 'var(--border)',
            '--border-radius': 'var(--radius)',
          } as React.CSSProperties
        }
        icons={{
          success: (
            <HugeiconsIcon
              icon={CheckmarkCircle02Icon}
              strokeWidth={2}
              className="size-4 text-status-ok"
            />
          ),
          info: (
            <HugeiconsIcon
              icon={InformationCircleIcon}
              strokeWidth={2}
              className="size-4 text-primary"
            />
          ),
          warning: (
            <HugeiconsIcon
              icon={Alert02Icon}
              strokeWidth={2}
              className="size-4 text-status-warn"
            />
          ),
          error: (
            <HugeiconsIcon
              icon={AlertCircleIcon}
              strokeWidth={2}
              className="size-4 text-destructive"
            />
          ),
        }}
        toastOptions={{
          classNames: {
            toast:
              'pointer-events-auto !rounded-md !border !bg-popover !text-popover-foreground !shadow-lg !font-sans !text-xs',
            title: '!font-medium !text-xs !leading-snug !break-words',
            description: '!text-muted-foreground !text-xs',
            success: '!border-status-ok/50',
            error: '!border-destructive/50',
            actionButton:
              '!rounded-md !border !border-border !bg-background !text-foreground hover:!bg-muted !text-[11px] !font-medium !h-6 !px-2',
            cancelButton: '!rounded-md !bg-muted !text-muted-foreground !text-[11px]',
          },
        }}
      />
    </div>,
    document.body
  );
};
