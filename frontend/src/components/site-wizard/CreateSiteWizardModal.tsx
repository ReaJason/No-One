import React, { useEffect, useRef, useState } from 'react';
import { HugeiconsIcon } from '@hugeicons/react';
import {
  AlertCircleIcon,
  ArrowLeft01Icon,
  ArrowRight01Icon,
  ArrowUpRight01Icon,
  Link01Icon,
  Wifi01Icon,
} from '@hugeicons/core-free-icons';

import { SiteConfigConfirmDialogs } from '@/components/site-config/SiteConfigConfirmDialogs';
import {
  useSiteConfigController,
  type SiteConfigModalProps,
} from '@/components/site-config/useSiteConfigController';
import { StepConnectionTest } from '@/components/site-wizard/StepConnectionTest';
import { StepReviewConfirm } from '@/components/site-wizard/StepReviewConfirm';
import { StepRuntimeBasics } from '@/components/site-wizard/StepRuntimeBasics';
import { StepScriptDeploy } from '@/components/site-wizard/StepScriptDeploy';
import { WizardStepper, type WizardStep } from '@/components/site-wizard/WizardStepper';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { ScrollArea } from '@/components/ui/scroll-area';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Spinner } from '@/components/ui/spinner';
import { DisabledTooltipWrapper } from '@/components/ui/tooltip';
import { useDelayedAction } from '@/hooks/useDelayedLoading';
import { useI18n } from '@/lib/i18n';
import { evaluateWizardGate, type WizardBlockCode } from '@/lib/wizardGuards';

export const CreateSiteWizardModal: React.FC<SiteConfigModalProps> = (props) => {
  const { open, onOpenChange, onOpenTrafficProfilesLibrary, onOpenProxyPresetsSettings } = props;
  const { t } = useI18n();
  const c = useSiteConfigController({ ...props, site: null });
  const showSavingSpinner = useDelayedAction(c.savingMode, 'none');

  const [step, setStep] = useState<WizardStep>(1);
  const [maxReachedStep, setMaxReachedStep] = useState<WizardStep>(1);
  const [step1SubmitAttempted, setStep1SubmitAttempted] = useState(false);

  const scrollBodyRef = useRef<HTMLDivElement | null>(null);
  const nameInputRef = useRef<HTMLInputElement | null>(null);
  const endpointInputRef = useRef<HTMLInputElement | null>(null);
  const stepHeadingRef = useRef<HTMLHeadingElement | null>(null);

  useEffect(() => {
    if (!open) {
      setStep(1);
      setMaxReachedStep(1);
      setStep1SubmitAttempted(false);
    }
  }, [open]);

  // Scroll to top and move focus cleanly on step transitions
  useEffect(() => {
    if (!open) return;
    if (scrollBodyRef.current) {
      scrollBodyRef.current.scrollTop = 0;
    }
    let focusRaf = 0;
    const raf = window.requestAnimationFrame(() => {
      // Dialog restores focus one frame after a focused step control is unmounted.
      focusRaf = window.requestAnimationFrame(() => {
        if (step === 1) {
          nameInputRef.current?.focus();
        } else if (step === 3) {
          endpointInputRef.current?.focus();
        } else {
          stepHeadingRef.current?.focus();
        }
      });
    });
    return () => {
      window.cancelAnimationFrame(raf);
      window.cancelAnimationFrame(focusRaf);
    };
  }, [open, step]);

  const isAdvancedJavaMode = c.runtime === 'java' && c.javaGenMode === 'advanced';
  const isActiveArtifactDirty = isAdvancedJavaMode ? c.isJavaOptsDirty : c.isBuiltinDirty;
  const hasActiveArtifact = isAdvancedJavaMode
    ? c.generatedJavaOptsKey !== null
    : c.generatedBuiltinKey !== null;

  const gate = evaluateWizardGate({
    step,
    name: c.name,
    isBusy: c.isBusy,
    scriptLoading: c.scriptLoading,
    isActiveArtifactDirty,
    hasActiveArtifact,
    endpointError: c.endpointError,
    hasKeyValueError: c.hasKeyValueError,
    trafficJsonError: c.trafficJsonError,
  });

  const {
    canProceedFromStep1,
    canProceedFromStep2,
    canProceedFromStep3,
    nextDisabled,
    submitDisabled,
  } = gate;

  function resolveBlockReason(code: WizardBlockCode | null): string | undefined {
    switch (code) {
      case 'name_required':
        return t('modal.name_required_tooltip');
      case 'artifact_stale':
        return t('wizard.script_artifact_stale_desc');
      case 'artifact_required':
        return t('wizard.generate_before_continue');
      case 'endpoint_invalid':
        return c.endpointError || undefined;
      case 'kv_empty_key':
        return t('modal.kv_empty_key_error');
      case 'traffic_json_invalid':
        return t('modal.traffic_json_invalid_tooltip');
      default:
        return undefined;
    }
  }

  const submitDisabledReason = resolveBlockReason(gate.submitBlockCode);
  const nextDisabledReason = resolveBlockReason(gate.nextBlockCode);
  const visibleBlockedReason =
    step < 4
      ? nextDisabled
        ? nextDisabledReason
        : undefined
      : submitDisabled
        ? submitDisabledReason
        : undefined;

  function goToStep(next: WizardStep) {
    if (step === 3 && next !== 3 && c.testState.status === 'testing') {
      c.testAbortRef.current?.abort();
    }
    if (step === 2 && next >= 3) {
      c.syncTrafficGate();
    }
    setStep(next);
    setMaxReachedStep((prev) => Math.max(prev, next) as WizardStep);
  }

  function jumpToStep(target: WizardStep) {
    if (step === 3 && target !== 3 && c.testState.status === 'testing') {
      c.testAbortRef.current?.abort();
    }
    if (step === 2 && target >= 3) {
      c.syncTrafficGate();
    }
    setStep(target);
  }

  function canNavigateToStep(target: WizardStep): boolean {
    if (target < step) return true;
    if (target > maxReachedStep) return false;
    if (target >= 2 && !canProceedFromStep1) return false;
    if (target >= 3 && !canProceedFromStep2) return false;
    if (target >= 4 && !canProceedFromStep3) return false;
    return true;
  }

  function handleNext() {
    if (step === 1) {
      if (!canProceedFromStep1) {
        setStep1SubmitAttempted(true);
        nameInputRef.current?.focus();
        return;
      }
      setStep1SubmitAttempted(false);
      goToStep(2);
    } else if (step === 2 && canProceedFromStep2) {
      goToStep(3);
    } else if (step === 3 && canProceedFromStep3) {
      goToStep(4);
    }
  }

  function handlePrev() {
    if (step > 1) {
      if (step === 3 && c.testState.status === 'testing') {
        c.testAbortRef.current?.abort();
      }
      setStep((step - 1) as WizardStep);
    }
  }

  const canJumpBackToReview = step < 4 && maxReachedStep === 4 && canNavigateToStep(4);

  const step3TestDisabled =
    !c.endpoint.trim() ||
    Boolean(c.endpointError) ||
    c.hasKeyValueError ||
    c.isBusy ||
    c.scriptLoading ||
    Boolean(c.trafficJsonError);

  let nextButtonLabel = t('wizard.next');
  if (step === 3) {
    if (c.testState.status === 'ok') nextButtonLabel = t('wizard.next');
    else if (c.testState.status === 'error') nextButtonLabel = t('wizard.continue_despite_error');
    else nextButtonLabel = t('wizard.skip_test_next');
  }

  const preferEnterAfterSave = c.testState.status === 'ok';
  const submitLabel = c.savingMode === 'save' ? t('modal.adding') : t('modal.add_site');

  function handleFormSubmit() {
    if (step === 3) {
      const canTriggerTest =
        Boolean(c.endpoint.trim()) &&
        !c.endpointError &&
        !c.hasKeyValueError &&
        !c.trafficJsonError &&
        !c.scriptLoading &&
        !c.isBusy &&
        c.testState.status !== 'ok' &&
        c.testState.status !== 'testing';
      if (canTriggerTest) {
        void c.handleTestConnection();
        return;
      }
    }
    if (step < 4) {
      handleNext();
    } else {
      void c.handleSubmit(false);
    }
  }

  function handleFormKeyDown(e: React.KeyboardEvent<HTMLFormElement>) {
    if (e.key !== 'Enter' || e.nativeEvent.isComposing || e.defaultPrevented) return;
    if (!(e.target instanceof HTMLInputElement)) return;
    if (
      e.target.type === 'checkbox' ||
      e.target.type === 'radio' ||
      e.target.type === 'button' ||
      e.target.type === 'submit'
    ) {
      return;
    }
    e.preventDefault();
    handleFormSubmit();
  }

  return (
    <>
      <Dialog
        open={open}
        onOpenChange={(nextOpen) => {
          if (nextOpen) onOpenChange(true);
          else c.requestClose();
        }}
      >
        <DialogContent
          className="flex h-[min(720px,88vh)] flex-col gap-0 overflow-hidden p-0 sm:max-w-2xl"
          data-testid="create-site-modal"
        >
          <DialogHeader className="shrink-0 border-b border-border px-6 py-4">
            <DialogTitle className="flex items-center justify-between gap-2 pr-8">
              <span className="flex items-center gap-2">
                <HugeiconsIcon icon={Link01Icon} strokeWidth={2} className="size-4 text-primary" />
                {t('modal.new_site')}
              </span>
              <span className="font-mono text-[11px] font-normal text-muted-foreground">
                {t('wizard.step_progress', { current: step, total: 4 })}
              </span>
            </DialogTitle>
          </DialogHeader>

          <WizardStepper
            currentStep={step}
            maxReachedStep={maxReachedStep}
            canNavigateToStep={canNavigateToStep}
            onSelectStep={jumpToStep}
          />

          {c.error && (
            <Alert variant="destructive" className="mx-6 mt-3 w-auto shrink-0">
              <HugeiconsIcon icon={AlertCircleIcon} strokeWidth={2} />
              <AlertDescription>{c.error}</AlertDescription>
            </Alert>
          )}

          <form
            noValidate
            onKeyDown={handleFormKeyDown}
            onSubmit={(e) => {
              e.preventDefault();
              handleFormSubmit();
            }}
            className="flex min-h-0 flex-1 flex-col"
          >
            <ScrollArea
              className="min-h-0 flex-1"
              viewportRef={scrollBodyRef}
              viewportClassName="px-6 py-4"
              padContent={false}
            >
              {step === 1 && (
                <StepRuntimeBasics
                  controller={c}
                  showNameError={step1SubmitAttempted}
                  onNameChange={() => {
                    if (step1SubmitAttempted) setStep1SubmitAttempted(false);
                  }}
                  nameInputRef={nameInputRef}
                />
              )}
              {step === 2 && (
                <StepScriptDeploy
                  controller={c}
                  onOpenTrafficProfilesLibrary={
                    onOpenTrafficProfilesLibrary
                      ? () => c.requestClose(onOpenTrafficProfilesLibrary)
                      : undefined
                  }
                  headingRef={stepHeadingRef}
                />
              )}
              {step === 3 && (
                <StepConnectionTest
                  controller={c}
                  endpointInputRef={endpointInputRef}
                  onOpenProxyPresetsSettings={
                    onOpenProxyPresetsSettings
                      ? () => c.requestClose(onOpenProxyPresetsSettings)
                      : undefined
                  }
                />
              )}
              {step === 4 && (
                <StepReviewConfirm
                  controller={c}
                  onJumpToStep={jumpToStep}
                  headingRef={stepHeadingRef}
                />
              )}
            </ScrollArea>

            <DialogFooter className="shrink-0 border-t border-border bg-muted/20 px-6 py-4 sm:items-center sm:justify-between">
              <div className="flex flex-wrap items-center gap-2">
                {step > 1 ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    data-testid="wizard-prev-btn"
                    onClick={handlePrev}
                    disabled={c.isBusy}
                  >
                    <HugeiconsIcon
                      icon={ArrowLeft01Icon}
                      strokeWidth={2}
                      data-icon="inline-start"
                    />
                    {t('wizard.prev')}
                  </Button>
                ) : (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => c.requestClose()}
                    disabled={c.isBusy}
                  >
                    {t('common.cancel')}
                  </Button>
                )}

                {step === 3 &&
                  (c.testState.status === 'testing' ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      data-testid="create-site-test-cancel-btn"
                      onClick={() => c.testAbortRef.current?.abort()}
                    >
                      <Spinner data-icon="inline-start" />
                      {t('modal.cancel_test')}
                    </Button>
                  ) : (
                    <Button
                      type="button"
                      variant="secondary"
                      size="sm"
                      data-testid="create-site-test-btn"
                      disabled={step3TestDisabled}
                      onClick={c.handleTestConnection}
                    >
                      <HugeiconsIcon icon={Wifi01Icon} strokeWidth={2} data-icon="inline-start" />
                      {t('modal.test_connection')}
                    </Button>
                  ))}
              </div>

              <div className="flex flex-wrap items-center justify-end gap-2">
                {visibleBlockedReason && (
                  <p
                    id="wizard-blocked-reason"
                    data-testid="wizard-blocked-reason"
                    className="max-w-xs text-right text-[11px] text-status-warn"
                  >
                    {visibleBlockedReason}
                  </p>
                )}
                {canJumpBackToReview && (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    data-testid="wizard-back-to-review-btn"
                    disabled={c.isBusy}
                    onClick={() => setStep(4)}
                  >
                    {t('wizard.back_to_review')}
                  </Button>
                )}

                {step < 4 ? (
                  <DisabledTooltipWrapper reason={nextDisabledReason}>
                    <Button
                      type="button"
                      size="sm"
                      data-testid="wizard-next-btn"
                      aria-describedby={visibleBlockedReason ? 'wizard-blocked-reason' : undefined}
                      disabled={nextDisabled}
                      onClick={handleNext}
                    >
                      {nextButtonLabel}
                      <HugeiconsIcon
                        icon={ArrowRight01Icon}
                        strokeWidth={2}
                        data-icon="inline-end"
                      />
                    </Button>
                  </DisabledTooltipWrapper>
                ) : (
                  <>
                    <DisabledTooltipWrapper reason={submitDisabledReason}>
                      <Button
                        type="submit"
                        size="sm"
                        variant={preferEnterAfterSave ? 'outline' : 'default'}
                        data-testid="create-site-submit"
                        aria-describedby={
                          visibleBlockedReason ? 'wizard-blocked-reason' : undefined
                        }
                        disabled={submitDisabled}
                      >
                        {showSavingSpinner === 'save' && <Spinner data-icon="inline-start" />}
                        {submitLabel}
                      </Button>
                    </DisabledTooltipWrapper>
                    <DisabledTooltipWrapper reason={submitDisabledReason}>
                      <Button
                        type="button"
                        size="sm"
                        variant={preferEnterAfterSave ? 'default' : 'outline'}
                        data-testid="create-site-submit-enter"
                        aria-describedby={
                          visibleBlockedReason ? 'wizard-blocked-reason' : undefined
                        }
                        disabled={submitDisabled}
                        onClick={() => c.handleSubmit(true)}
                      >
                        {showSavingSpinner === 'enter' && <Spinner data-icon="inline-start" />}
                        {t('modal.save_enter')}
                        <HugeiconsIcon
                          icon={ArrowUpRight01Icon}
                          strokeWidth={2}
                          data-icon="inline-end"
                        />
                      </Button>
                    </DisabledTooltipWrapper>
                  </>
                )}
              </div>
            </DialogFooter>
          </form>
        </DialogContent>

        <SiteConfigConfirmDialogs
          rotateConfirmOpen={c.rotateConfirmOpen}
          onRotateConfirmOpenChange={c.setRotateConfirmOpen}
          onConfirmRotateKey={c.handleRotateKeyConfirm}
          discardConfirmOpen={c.discardConfirmOpen}
          onDiscardConfirmOpenChange={c.setDiscardConfirmOpen}
          onConfirmDiscard={c.confirmDiscard}
        />
      </Dialog>
    </>
  );
};
