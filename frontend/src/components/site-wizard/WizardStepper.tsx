import React from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import { CheckmarkCircle02Icon } from '@hugeicons/core-free-icons';
import { cn } from 'cn';

import { useI18n } from '@/lib/i18n';

export type WizardStep = 1 | 2 | 3 | 4;

interface Props {
  currentStep: WizardStep;
  maxReachedStep: WizardStep;
  canNavigateToStep: (step: WizardStep) => boolean;
  onSelectStep: (step: WizardStep) => void;
}

export const WizardStepper: React.FC<Props> = ({
  currentStep,
  maxReachedStep,
  canNavigateToStep,
  onSelectStep,
}) => {
  const { t } = useI18n();
  const steps: Array<{ id: WizardStep; label: string }> = [
    { id: 1, label: t('wizard.step_runtime') },
    { id: 2, label: t('wizard.step_deploy') },
    { id: 3, label: t('wizard.step_connect') },
    { id: 4, label: t('wizard.step_review') },
  ];

  return (
    <nav
      aria-label={t('wizard.step_progress', { current: currentStep, total: 4 })}
      className="flex items-center gap-1 border-b border-border bg-muted/20 px-4 py-3"
      data-testid="wizard-stepper"
    >
      {steps.map((step, index) => {
        const isCurrent = currentStep === step.id;
        const clickable = step.id !== currentStep && canNavigateToStep(step.id);
        const isReached = step.id <= maxReachedStep && !isCurrent;
        const isCompleted = currentStep > step.id || (isReached && clickable);

        return (
          <React.Fragment key={step.id}>
            <button
              type="button"
              data-testid={`wizard-step-${step.id}`}
              data-active={isCurrent ? 'true' : undefined}
              data-completed={isCompleted ? 'true' : undefined}
              disabled={!clickable}
              aria-current={isCurrent ? 'step' : undefined}
              onClick={() => {
                if (clickable) onSelectStep(step.id);
              }}
              className={cn(
                'flex min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left text-xs transition-colors',
                isCurrent &&
                  'bg-background font-medium text-foreground shadow-xs ring-1 ring-border',
                !isCurrent &&
                  clickable &&
                  'cursor-pointer text-foreground/80 hover:bg-muted hover:text-foreground',
                !isCurrent && !clickable && 'cursor-default text-muted-foreground/55'
              )}
            >
              <span
                className={cn(
                  'flex size-5 shrink-0 items-center justify-center rounded-full font-mono text-[10px] font-semibold',
                  isCurrent && 'bg-primary text-primary-foreground',
                  !isCurrent && isCompleted && 'bg-status-ok/15 text-status-ok',
                  !isCurrent && !isCompleted && 'bg-muted text-muted-foreground'
                )}
              >
                {!isCurrent && isCompleted ? (
                  <HugeiconsIcon
                    icon={CheckmarkCircle02Icon}
                    strokeWidth={2}
                    className="size-3.5"
                  />
                ) : (
                  step.id
                )}
              </span>
              <span className="truncate">{step.label}</span>
            </button>
            {index < steps.length - 1 && (
              <span
                aria-hidden="true"
                className={cn(
                  'h-px min-w-3 flex-1',
                  maxReachedStep > step.id ? 'bg-primary/40' : 'bg-border'
                )}
              />
            )}
          </React.Fragment>
        );
      })}
    </nav>
  );
};
