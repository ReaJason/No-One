import assert from 'node:assert/strict';
import test from 'node:test';

import type { TrafficProfile } from '../../types.ts';
import { createBlankTrafficProfile } from './trafficProfile.ts';
import {
  parseTrafficProfileTransferText,
  resolveTrafficProfileImportPlan,
  serializeTrafficProfileForClipboard,
  stripOptionalJsonCodeFence,
  suggestUniqueTrafficProfileName,
} from './trafficProfileTransfer.ts';

function makeSampleProfile(overrides: Partial<TrafficProfile> = {}): TrafficProfile {
  const base = createBlankTrafficProfile('Team JSON Envelope', 'Shared team contract', 'http');
  return {
    ...base,
    id: 'nnep-json-api-v1',
    password: 'team-shared-password',
    psk_hex: '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef',
    builtin: true,
    hash: 'deadbeefcafebabe',
    ...overrides,
  };
}

test('parseTrafficProfileTransferText parses single object, fenced code block, and arrays', () => {
  assert.deepEqual(parseTrafficProfileTransferText('   '), {
    empty: true,
    syntaxError: null,
    items: [],
  });

  const broken = parseTrafficProfileTransferText('{ broken');
  assert.equal(broken.empty, false);
  assert.ok(broken.syntaxError);

  const sample = makeSampleProfile();
  const serialized = serializeTrafficProfileForClipboard(sample);
  const fenced = `\`\`\`json\n${serialized}\n\`\`\``;
  assert.equal(stripOptionalJsonCodeFence(fenced), serialized.trim());

  const singleRes = parseTrafficProfileTransferText(fenced);
  assert.equal(singleRes.syntaxError, null);
  assert.equal(singleRes.items.length, 1);
  assert.equal(singleRes.items[0].valid, true);
  assert.equal(singleRes.items[0].hasPassword, true);
  assert.equal(singleRes.items[0].sourceHash, 'deadbeefcafebabe');
  assert.equal(singleRes.items[0].profile?.id, '');
  assert.equal(singleRes.items[0].profile?.builtin, false);
  assert.equal(singleRes.items[0].profile?.hash, '');
  assert.equal(singleRes.items[0].profile?.password, 'team-shared-password');

  const wsSample = createBlankTrafficProfile('Team WS Channel', '', 'ws');
  const envelopeRes = parseTrafficProfileTransferText(
    JSON.stringify({ traffic_profiles: [sample, wsSample] })
  );
  assert.equal(envelopeRes.items.length, 2);
  assert.equal(envelopeRes.items[0].protocol, 'http');
  assert.equal(envelopeRes.items[1].protocol, 'ws');
  assert.equal(envelopeRes.items[1].hasPassword, false);

  const dubboSample = createBlankTrafficProfile('Team Dubbo Bridge', '', 'dubbo');
  dubboSample.request.method = 'PUT';
  const dubboRes = parseTrafficProfileTransferText(JSON.stringify(dubboSample));
  assert.equal(dubboRes.items[0].valid, true);
  assert.equal(dubboRes.items[0].protocol, 'dubbo');
  assert.equal(dubboRes.items[0].profile?.request.method, 'PUT');
  assert.equal(dubboRes.items[0].profile?.request.match?.[0].location, 'header');

  const dubboRandomOmitted = {
    ...createBlankTrafficProfile('Dubbo Random Omitted', '', 'dubbo'),
    request: {
      ...createBlankTrafficProfile('Dubbo Random Omitted', '', 'dubbo').request,
      random: { enabled: true },
    },
  };
  const dubboRandomOmittedRes = parseTrafficProfileTransferText(JSON.stringify(dubboRandomOmitted));
  assert.equal(dubboRandomOmittedRes.items[0].valid, true);
  assert.deepEqual(dubboRandomOmittedRes.items[0].profile?.request.random, {
    enabled: true,
    query_params: 0,
    headers: 1,
    cookies: 0,
    name_length: 8,
    value_length: 12,
    alphabet: undefined,
  });

  const dubboRandomZeros = {
    ...createBlankTrafficProfile('Dubbo Random Zeros', '', 'dubbo'),
    request: {
      ...createBlankTrafficProfile('Dubbo Random Zeros', '', 'dubbo').request,
      random: { enabled: true, query_params: 0, headers: 0, cookies: 0 },
    },
  };
  const dubboRandomZerosRes = parseTrafficProfileTransferText(JSON.stringify(dubboRandomZeros));
  assert.equal(dubboRandomZerosRes.items[0].valid, true);
  assert.equal(dubboRandomZerosRes.items[0].profile?.request.random?.headers, 1);
  assert.equal(dubboRandomZerosRes.items[0].profile?.request.random?.query_params, 0);
  assert.equal(dubboRandomZerosRes.items[0].profile?.request.random?.cookies, 0);

  const dubboRandomExplicit = {
    ...createBlankTrafficProfile('Dubbo Random Explicit', '', 'dubbo'),
    request: {
      ...createBlankTrafficProfile('Dubbo Random Explicit', '', 'dubbo').request,
      random: { enabled: true, headers: 3 },
    },
  };
  const dubboRandomExplicitRes = parseTrafficProfileTransferText(
    JSON.stringify(dubboRandomExplicit)
  );
  assert.equal(dubboRandomExplicitRes.items[0].profile?.request.random?.headers, 3);
});

test('parseTrafficProfileTransferText reports item structural and JA3 errors without throwing', () => {
  const res = parseTrafficProfileTransferText(
    JSON.stringify([
      'not-an-object',
      { name: 'Missing Carrier' },
      makeSampleProfile({ tls_fingerprint: 'custom', tls_ja3: '771,invalid' }),
    ])
  );
  assert.equal(res.syntaxError, null);
  assert.equal(res.items.length, 3);
  assert.equal(res.items[0].valid, false);
  assert.equal(res.items[0].errorCode, 'not_object');
  assert.equal(res.items[1].valid, false);
  assert.equal(res.items[1].errorCode, 'missing_request_response');
  assert.equal(res.items[2].valid, false);
  assert.equal(res.items[2].errorCode, 'invalid_ja3');
});

test('resolveTrafficProfileImportPlan handles builtin collisions, custom updates, renames, skips, and password modes', () => {
  const builtinExisting = makeSampleProfile({
    id: 'nnep-json-api-v1',
    name: 'JSON REST API Envelope',
    builtin: true,
  });
  const customExisting = makeSampleProfile({
    id: 'traffic_custom_1',
    name: 'Team Custom API',
    builtin: false,
  });

  const importedBuiltinCopy = makeSampleProfile({
    id: '',
    name: 'JSON REST API Envelope',
    builtin: false,
    hash: '',
  });
  const importedCustomMatch = makeSampleProfile({
    id: '',
    name: 'Team Custom API',
    builtin: false,
    hash: '',
  });
  const importedBrandNew = makeSampleProfile({
    id: '',
    name: 'Fresh Blue Team Profile',
    builtin: false,
    hash: '',
  });

  const updatePlan = resolveTrafficProfileImportPlan({
    profiles: [importedBuiltinCopy, importedCustomMatch, importedBrandNew],
    existingProfiles: [builtinExisting, customExisting],
    conflictPolicy: 'update_existing',
    passwordMode: 'keep',
    locale: 'en',
  });

  assert.equal(updatePlan.conflictCount, 2);
  assert.equal(updatePlan.builtinConflictCount, 1);
  assert.equal(updatePlan.customConflictCount, 1);

  assert.equal(updatePlan.items[0].action, 'rename');
  assert.equal(updatePlan.items[0].conflictKind, 'builtin');
  assert.equal(updatePlan.items[0].targetName, 'JSON REST API Envelope Custom');
  assert.equal(updatePlan.items[0].payload.password, 'team-shared-password');

  assert.equal(updatePlan.items[1].action, 'update');
  assert.equal(updatePlan.items[1].existingProfile?.id, 'traffic_custom_1');
  assert.equal(updatePlan.items[1].rotatePasswordAfterUpdate, false);

  assert.equal(updatePlan.items[2].action, 'create');
  assert.equal(updatePlan.items[2].targetName, 'Fresh Blue Team Profile');

  const regenPlan = resolveTrafficProfileImportPlan({
    profiles: [importedCustomMatch],
    existingProfiles: [builtinExisting, customExisting],
    conflictPolicy: 'update_existing',
    passwordMode: 'regenerate',
    locale: 'zh',
  });
  assert.equal(regenPlan.items[0].action, 'update');
  assert.equal(regenPlan.items[0].payload.password, undefined);
  assert.equal(regenPlan.items[0].payload.psk_hex, undefined);
  assert.equal(regenPlan.items[0].rotatePasswordAfterUpdate, true);

  const overrideClearConflictPlan = resolveTrafficProfileImportPlan({
    profiles: [importedBuiltinCopy],
    existingProfiles: [builtinExisting, customExisting],
    conflictPolicy: 'update_existing',
    passwordMode: 'keep',
    singleNameOverride: 'Renamed By Operator',
    locale: 'zh',
  });
  assert.equal(overrideClearConflictPlan.conflictCount, 0);
  assert.equal(overrideClearConflictPlan.items[0].action, 'create');
  assert.equal(overrideClearConflictPlan.items[0].targetName, 'Renamed By Operator');

  const skipPlan = resolveTrafficProfileImportPlan({
    profiles: [importedBuiltinCopy, importedCustomMatch],
    existingProfiles: [builtinExisting, customExisting],
    conflictPolicy: 'skip_existing',
    passwordMode: 'keep',
    locale: 'zh',
  });
  assert.equal(skipPlan.items[0].action, 'skip');
  assert.equal(skipPlan.items[1].action, 'skip');

  const used = new Set(['Alpha', 'Alpha 自定义', 'Alpha 自定义 2']);
  assert.equal(suggestUniqueTrafficProfileName('Alpha', used, 'zh'), 'Alpha 自定义 3');

  const lockedPlan = resolveTrafficProfileImportPlan({
    profiles: [importedCustomMatch],
    existingProfiles: [builtinExisting, customExisting],
    lockedProfileIds: new Set(['traffic_custom_1']),
    conflictPolicy: 'update_existing',
    passwordMode: 'keep',
    locale: 'en',
  });
  assert.equal(lockedPlan.conflictCount, 1);
  assert.equal(lockedPlan.customConflictCount, 0);
  assert.equal(lockedPlan.items[0].action, 'rename');
  assert.equal(lockedPlan.items[0].conflictKind, 'locked');
  assert.equal(lockedPlan.items[0].targetName, 'Team Custom API Custom');

  const lockedSkipPlan = resolveTrafficProfileImportPlan({
    profiles: [importedCustomMatch],
    existingProfiles: [builtinExisting, customExisting],
    lockedProfileIds: new Set(['traffic_custom_1']),
    conflictPolicy: 'skip_existing',
    passwordMode: 'keep',
    locale: 'en',
  });
  assert.equal(lockedSkipPlan.items[0].action, 'skip');
  assert.equal(lockedSkipPlan.items[0].conflictKind, 'locked');
});
