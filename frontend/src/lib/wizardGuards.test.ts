import assert from 'node:assert/strict';
import test from 'node:test';

import { evaluateWizardGate } from './wizardGuards.ts';

test('evaluateWizardGate reports artifact_required on step 2 before generation', () => {
  const res = evaluateWizardGate({
    step: 2,
    name: 'Lab PHP',
    isBusy: false,
    scriptLoading: false,
    isActiveArtifactDirty: true,
    hasActiveArtifact: false,
    endpointError: null,
    hasKeyValueError: false,
    trafficJsonError: null,
  });
  assert.equal(res.canProceedFromStep2, false);
  assert.equal(res.nextDisabled, true);
  assert.equal(res.nextBlockCode, 'artifact_required');
  assert.equal(res.submitBlockCode, 'artifact_required');
});

test('evaluateWizardGate reports artifact_stale when config changed after generation', () => {
  const res = evaluateWizardGate({
    step: 2,
    name: 'Lab PHP',
    isBusy: false,
    scriptLoading: false,
    isActiveArtifactDirty: true,
    hasActiveArtifact: true,
    endpointError: null,
    hasKeyValueError: false,
    trafficJsonError: null,
  });
  assert.equal(res.nextDisabled, true);
  assert.equal(res.nextBlockCode, 'artifact_stale');
});

test('evaluateWizardGate allows step 3 progression without endpoint when valid', () => {
  const res = evaluateWizardGate({
    step: 3,
    name: 'Pending Site',
    isBusy: false,
    scriptLoading: false,
    isActiveArtifactDirty: false,
    hasActiveArtifact: true,
    endpointError: null,
    hasKeyValueError: false,
    trafficJsonError: null,
  });
  assert.equal(res.canProceedFromStep3, true);
  assert.equal(res.nextDisabled, false);
  assert.equal(res.nextBlockCode, null);
  assert.equal(res.submitDisabled, false);
});

test('evaluateWizardGate reports endpoint_invalid on step 3 and step 4', () => {
  const res = evaluateWizardGate({
    step: 3,
    name: 'Bad Endpoint',
    isBusy: false,
    scriptLoading: false,
    isActiveArtifactDirty: false,
    hasActiveArtifact: true,
    endpointError: 'Invalid URL',
    hasKeyValueError: false,
    trafficJsonError: null,
  });
  assert.equal(res.nextDisabled, true);
  assert.equal(res.nextBlockCode, 'endpoint_invalid');
  assert.equal(res.submitDisabled, true);
  assert.equal(res.submitBlockCode, 'endpoint_invalid');
});
