import assert from 'node:assert/strict';
import test from 'node:test';

import type { DatabaseColumnMeta } from '@/types';
import {
  createEmptyCatalogLoadedState,
  nextLoadedStateOnRefresh,
  planTableCatalogActions,
  shouldFetchIndexesFallbackForDataView,
} from '../tableCatalogPlan.ts';

test('data view initial load only requests columns and skips indexes when a primary key is present', () => {
  const loaded = createEmptyCatalogLoadedState();

  const actions = planTableCatalogActions({
    subView: 'data',
    loaded,
    canExtractDdl: true,
  });
  assert.deepEqual(actions, ['columns']);

  const needIdx = shouldFetchIndexesFallbackForDataView({
    columns: [
      { name: 'id', kind: 'int', primary_key: true },
      { name: 'title', kind: 'text' },
    ],
    objectType: 'table',
    readOnly: false,
    structuredMutateSupported: true,
    indexesAlreadyLoaded: false,
  });
  assert.equal(needIdx, false);
});

test('data view falls back to fetching indexes only for writable tables without primary_key metadata', () => {
  const noPkCols: DatabaseColumnMeta[] = [
    { name: 'email', kind: 'text' },
    { name: 'name', kind: 'text' },
  ];

  assert.equal(
    shouldFetchIndexesFallbackForDataView({
      columns: noPkCols,
      objectType: 'table',
      readOnly: false,
      structuredMutateSupported: true,
      indexesAlreadyLoaded: false,
    }),
    true
  );

  // Read-only connection, views, or backends without structured_mutate do not need index fallback.
  assert.equal(
    shouldFetchIndexesFallbackForDataView({
      columns: noPkCols,
      objectType: 'table',
      readOnly: true,
      structuredMutateSupported: true,
      indexesAlreadyLoaded: false,
    }),
    false
  );
  assert.equal(
    shouldFetchIndexesFallbackForDataView({
      columns: noPkCols,
      objectType: 'view',
      readOnly: false,
      structuredMutateSupported: true,
      indexesAlreadyLoaded: false,
    }),
    false
  );
  assert.equal(
    shouldFetchIndexesFallbackForDataView({
      columns: noPkCols,
      objectType: 'table',
      readOnly: false,
      structuredMutateSupported: false,
      indexesAlreadyLoaded: false,
    }),
    false
  );
});

test('switching to structure and ddl views only loads missing catalog actions and caches loaded ones', () => {
  const loaded = {
    ...createEmptyCatalogLoadedState(),
    columns: true,
  };

  // Switching from data -> structure skips already-loaded columns.
  assert.deepEqual(
    planTableCatalogActions({
      subView: 'structure',
      loaded,
      canExtractDdl: true,
    }),
    ['indexes', 'constraints', 'triggers']
  );

  // If indexes was already fetched as PK fallback, structure skips both columns and indexes.
  assert.deepEqual(
    planTableCatalogActions({
      subView: 'structure',
      loaded: { ...loaded, indexes: true },
      canExtractDdl: true,
    }),
    ['constraints', 'triggers']
  );

  // Switching to ddl fetches only ddl, and skips when ddl_extract is unsupported or already loaded.
  assert.deepEqual(
    planTableCatalogActions({
      subView: 'ddl',
      loaded,
      canExtractDdl: true,
    }),
    ['ddl']
  );
  assert.deepEqual(
    planTableCatalogActions({
      subView: 'ddl',
      loaded: { ...loaded, ddl: true },
      canExtractDdl: true,
    }),
    []
  );
  assert.deepEqual(
    planTableCatalogActions({
      subView: 'ddl',
      loaded,
      canExtractDdl: false,
    }),
    []
  );
});

test('manual refresh invalidates stale subviews without eagerly fetching inactive tabs', () => {
  const allLoaded = {
    columns: true,
    indexes: true,
    constraints: true,
    triggers: true,
    ddl: true,
  };

  const afterDataRefresh = nextLoadedStateOnRefresh(allLoaded, 'data');
  assert.deepEqual(
    planTableCatalogActions({
      subView: 'data',
      loaded: afterDataRefresh,
      refresh: true,
      canExtractDdl: true,
    }),
    ['columns']
  );
  // Inactive structure and ddl tabs are marked stale so switching to them reloads fresh metadata.
  assert.equal(afterDataRefresh.constraints, false);
  assert.equal(afterDataRefresh.ddl, false);

  const afterDdlRefresh = nextLoadedStateOnRefresh(allLoaded, 'ddl');
  assert.equal(afterDdlRefresh.columns, true);
  assert.equal(afterDdlRefresh.ddl, false);
  assert.deepEqual(
    planTableCatalogActions({
      subView: 'ddl',
      loaded: afterDdlRefresh,
      refresh: true,
      canExtractDdl: true,
    }),
    ['ddl']
  );
});
