import assert from 'node:assert/strict';
import test from 'node:test';

import type {
  DatabaseConnection,
  DatabaseConnectionInput,
  DiscoveredDatabaseCandidate,
} from '@/types';
import {
  buildCandidateConnectionInput,
  createScanRequestTracker,
  groupDiscoveredCandidates,
  importUnsavedCandidates,
  isCandidateSaved,
  resolveCandidateSavedConnectionId,
  resolveUniqueConnectionName,
} from '../siteInspectorLogic.ts';

function makeCandidate(
  overrides: Partial<DiscoveredDatabaseCandidate> & { id: string }
): DiscoveredDatabaseCandidate {
  const engine = overrides.engine ?? 'mysql';
  const nameHint = overrides.name_hint ?? `db-${overrides.id}`;
  return {
    source_type: 'config_file',
    source_detail: '/app/application.yml',
    confidence: 'high',
    engine,
    name_hint: nameHint,
    host: '127.0.0.1',
    port: 3306,
    database: 'appdb',
    username: 'root',
    password: 'plainPassword!',
    already_saved: false,
    suggested_config: {
      name: nameHint,
      engine,
      host: '127.0.0.1',
      port: 3306,
      database: 'appdb',
      username: 'root',
      password: 'plainPassword!',
    },
    ...overrides,
  };
}

function makeConnection(id: string, name: string): DatabaseConnection {
  return {
    id,
    site_id: 'site-1',
    name,
    engine: 'mysql',
    host: '127.0.0.1',
    port: 3306,
    database: 'appdb',
  };
}

test('groupDiscoveredCandidates groups by source_type in canonical order and preserves custom types', () => {
  const candidates: DiscoveredDatabaseCandidate[] = [
    makeCandidate({ id: 'local-1', source_type: 'local_db_file', engine: 'sqlite' }),
    makeCandidate({ id: 'cfg-1', source_type: 'framework_config' }),
    makeCandidate({ id: 'pool-1', source_type: 'memory_pool', pool_type: 'HikariCP' }),
    makeCandidate({ id: 'env-1', source_type: 'env_var' }),
    makeCandidate({ id: 'jndi-1', source_type: 'jndi' }),
    makeCandidate({ id: 'cfg-2', source_type: 'config_file' }),
    makeCandidate({ id: 'custom-1', source_type: 'custom_probe' }),
  ];

  const groups = groupDiscoveredCandidates(candidates);
  assert.deepEqual(
    groups.map((g) => g.key),
    ['runtime_pool', 'env_var', 'config_file', 'local_db_file', 'other']
  );
  assert.deepEqual(
    groups[0]?.candidates.map((c) => c.id),
    ['pool-1', 'jndi-1']
  );
  assert.deepEqual(
    groups[2]?.candidates.map((c) => c.id),
    ['cfg-1', 'cfg-2']
  );
});

test('resolveUniqueConnectionName and buildCandidateConnectionInput handle duplicate names and plaintext fields', () => {
  const existing = new Set(['Prod MySQL', 'prod mysql (2)']);
  assert.equal(resolveUniqueConnectionName('Prod MySQL', existing), 'Prod MySQL (3)');
  assert.equal(resolveUniqueConnectionName('Analytics PG', existing), 'Analytics PG');

  const cand = makeCandidate({
    id: 'h2-1',
    engine: 'generic',
    name_hint: 'Prod MySQL',
    url: 'jdbc:h2:mem:demo;USER=sa;PASSWORD=rawSecret99',
    password: 'rawSecret99',
    driver_class: 'org.h2.Driver',
    driver_libs: ['/opt/lib/h2.jar'],
    suggested_config: {
      name: 'Prod MySQL',
      engine: 'generic',
      username: 'sa',
      password: 'rawSecret99',
      url_override: 'jdbc:h2:mem:demo;USER=sa;PASSWORD=rawSecret99',
    },
  });

  const built = buildCandidateConnectionInput(cand, existing);
  assert.equal(built.name, 'Prod MySQL (3)');
  assert.equal(built.password, 'rawSecret99');
  assert.equal(built.url_override, 'jdbc:h2:mem:demo;USER=sa;PASSWORD=rawSecret99');
  assert.equal(built.java?.driver_class, 'org.h2.Driver');
  assert.deepEqual(built.java?.driver_libs, ['/opt/lib/h2.jar']);
});

test('importUnsavedCandidates skips already-saved, suffixes duplicate names, retries conflict, and connects to first imported', async () => {
  const existing = [makeConnection('conn-existing', 'Primary DB')];
  const candidates = [
    makeCandidate({
      id: 'c-saved',
      name_hint: 'Primary DB',
      already_saved: true,
      matched_connection_id: 'conn-existing',
    }),
    makeCandidate({
      id: 'c-dup-1',
      name_hint: 'Primary DB',
      suggested_config: { name: 'Primary DB', engine: 'mysql', host: '10.0.0.1', port: 3306 },
    }),
    makeCandidate({
      id: 'c-dup-2',
      name_hint: 'Primary DB',
      suggested_config: { name: 'Primary DB', engine: 'mysql', host: '10.0.0.2', port: 3306 },
    }),
    makeCandidate({
      id: 'c-conflict-retry',
      name_hint: 'Orders',
      suggested_config: { name: 'Orders', engine: 'postgresql', host: '10.0.0.3', port: 5432 },
    }),
  ];

  const createdPayloads: DatabaseConnectionInput[] = [];
  let conflictTriggered = false;
  let idCounter = 1;

  const result = await importUnsavedCandidates({
    candidates,
    existingConnections: existing,
    sessionSavedByCandidateId: new Map(),
    createConnection: async (input) => {
      createdPayloads.push(input);
      if (input.name === 'Orders' && !conflictTriggered) {
        conflictTriggered = true;
        throw Object.assign(new Error('Connection name already exists'), { code: 'conflict' });
      }
      const conn: DatabaseConnection = {
        ...input,
        id: `conn-new-${idCounter++}`,
        site_id: 'site-1',
      };
      return conn;
    },
  });

  assert.equal(result.failed.length, 0);
  assert.equal(result.imported.length, 3);
  assert.deepEqual(
    result.imported.map((c) => c.name),
    ['Primary DB (2)', 'Primary DB (3)', 'Orders (2)']
  );
  assert.equal(result.firstImported?.id, 'conn-new-1');
  assert.equal(result.savedMap.get('c-dup-1'), 'conn-new-1');
  assert.equal(result.savedMap.get('c-conflict-retry'), 'conn-new-3');

  // Verify dedup state helpers recognize both server-matched and session-saved candidates
  assert.equal(isCandidateSaved(candidates[0], result.savedMap, existing), true);
  assert.equal(
    resolveCandidateSavedConnectionId(candidates[0], result.savedMap, existing),
    'conn-existing'
  );
  assert.equal(isCandidateSaved(candidates[1], result.savedMap, existing), true);
  assert.equal(
    resolveCandidateSavedConnectionId(candidates[1], result.savedMap, existing),
    'conn-new-1'
  );
});

test('createScanRequestTracker aborts superseded scans and rejects stale responses after rapid re-scan or close', () => {
  const tracker = createScanRequestTracker();

  const scan1 = tracker.begin();
  assert.equal(scan1.signal.aborted, false);
  assert.equal(tracker.isCurrent(scan1.seq, scan1.signal), true);

  // Rapid re-scan aborts scan1 and invalidates scan1.seq
  const scan2 = tracker.begin();
  assert.equal(scan1.signal.aborted, true);
  assert.equal(tracker.isCurrent(scan1.seq, scan1.signal), false);
  assert.equal(scan2.signal.aborted, false);
  assert.equal(tracker.isCurrent(scan2.seq, scan2.signal), true);

  // Closing the dialog cancels scan2
  tracker.cancel();
  assert.equal(scan2.signal.aborted, true);
  assert.equal(tracker.isCurrent(scan2.seq, scan2.signal), false);
});

test('importUnsavedCandidates stops immediately when dialog closes mid-batch', async () => {
  let dialogOpen = true;
  const candidates = [
    makeCandidate({ id: 'c1', name_hint: 'First' }),
    makeCandidate({ id: 'c2', name_hint: 'Second' }),
  ];

  const createdNames: string[] = [];
  const res = await importUnsavedCandidates({
    candidates,
    existingConnections: [],
    sessionSavedByCandidateId: new Map(),
    shouldContinue: () => dialogOpen,
    createConnection: async (input) => {
      createdNames.push(input.name);
      dialogOpen = false;
      return { ...input, id: 'conn-1', site_id: 'site-1' };
    },
  });

  assert.deepEqual(createdNames, ['First']);
  assert.equal(res.imported.length, 0);
  assert.equal(res.firstImported, null);
});

test('isCandidateSaved and resolveCandidateSavedConnectionId reconcile deleted matched_connection_id against live connections', () => {
  const staleCandidate = makeCandidate({
    id: 'c-deleted',
    already_saved: true,
    matched_connection_id: 'conn-deleted',
  });
  const liveConnections = [makeConnection('conn-other', 'Other DB')];

  assert.equal(isCandidateSaved(staleCandidate, new Map(), liveConnections), false);
  assert.equal(resolveCandidateSavedConnectionId(staleCandidate, new Map(), liveConnections), null);

  const presentConnections = [makeConnection('conn-deleted', 'Deleted DB')];
  assert.equal(isCandidateSaved(staleCandidate, new Map(), presentConnections), true);
  assert.equal(
    resolveCandidateSavedConnectionId(staleCandidate, new Map(), presentConnections),
    'conn-deleted'
  );
});
