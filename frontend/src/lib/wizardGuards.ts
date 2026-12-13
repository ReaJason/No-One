export type WizardStepNumber = 1 | 2 | 3 | 4;

export interface WizardGateInput {
  step: WizardStepNumber;
  name: string;
  isBusy: boolean;
  scriptLoading: boolean;
  isActiveArtifactDirty: boolean;
  hasActiveArtifact: boolean;
  endpointError: string | null | undefined;
  hasKeyValueError: boolean;
  trafficJsonError: string | null | undefined;
}

export type WizardBlockCode =
  | 'name_required'
  | 'artifact_stale'
  | 'artifact_required'
  | 'endpoint_invalid'
  | 'kv_empty_key'
  | 'traffic_json_invalid';

export interface WizardGateState {
  canProceedFromStep1: boolean;
  canProceedFromStep2: boolean;
  canProceedFromStep3: boolean;
  nextDisabled: boolean;
  submitDisabled: boolean;
  nextBlockCode: WizardBlockCode | null;
  submitBlockCode: WizardBlockCode | null;
}

export function evaluateWizardGate(input: WizardGateInput): WizardGateState {
  const hasName = Boolean(input.name.trim());
  const hasEndpointErr = Boolean(input.endpointError);
  const hasTrafficErr = Boolean(input.trafficJsonError);

  const canProceedFromStep1 = hasName;
  const canProceedFromStep2 =
    !hasTrafficErr && !input.scriptLoading && !input.isActiveArtifactDirty;
  const canProceedFromStep3 = !hasTrafficErr && !hasEndpointErr && !input.hasKeyValueError;

  const nextDisabled =
    input.isBusy ||
    (input.step === 2 && !canProceedFromStep2) ||
    (input.step === 3 && !canProceedFromStep3);

  const submitDisabled =
    input.isBusy ||
    !hasName ||
    hasEndpointErr ||
    input.hasKeyValueError ||
    hasTrafficErr ||
    input.isActiveArtifactDirty;

  let nextBlockCode: WizardBlockCode | null = null;
  if (input.step === 2 && !canProceedFromStep2) {
    if (input.isActiveArtifactDirty) {
      nextBlockCode = input.hasActiveArtifact ? 'artifact_stale' : 'artifact_required';
    } else if (hasTrafficErr) {
      nextBlockCode = 'traffic_json_invalid';
    }
  } else if (input.step === 3 && !canProceedFromStep3) {
    if (hasEndpointErr) nextBlockCode = 'endpoint_invalid';
    else if (input.hasKeyValueError) nextBlockCode = 'kv_empty_key';
    else if (hasTrafficErr) nextBlockCode = 'traffic_json_invalid';
  }

  let submitBlockCode: WizardBlockCode | null = null;
  if (!hasName) submitBlockCode = 'name_required';
  else if (input.isActiveArtifactDirty) {
    submitBlockCode = input.hasActiveArtifact ? 'artifact_stale' : 'artifact_required';
  } else if (hasEndpointErr) submitBlockCode = 'endpoint_invalid';
  else if (input.hasKeyValueError) submitBlockCode = 'kv_empty_key';
  else if (hasTrafficErr) submitBlockCode = 'traffic_json_invalid';

  return {
    canProceedFromStep1,
    canProceedFromStep2,
    canProceedFromStep3,
    nextDisabled,
    submitDisabled,
    nextBlockCode,
    submitBlockCode,
  };
}
