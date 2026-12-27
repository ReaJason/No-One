import assert from 'node:assert/strict';
import test from 'node:test';

import {
  hasAnySitePreferencesPatch,
  hasPersistedPortScanPreferences,
  mergeSiteWorkspacePreferences,
  revertSiteWorkspacePreferences,
} from './sitePreferences.ts';

test('merges partial tool sections without losing untouched fields', () => {
  const initial = mergeSiteWorkspacePreferences(
    {},
    {
      site_id: 'site-1',
      terminal: { shell: 'bash', encoding: 'gbk', timeout_ms: 25000, wrap_lines: true },
      files: { tree_open: false, sort_by: 'size', order: 'desc', page_size: 100 },
    }
  );

  const updated = mergeSiteWorkspacePreferences(initial, {
    terminal: { shell: 'powershell' },
    diagnostics: { active_tab: 'env' },
  });

  assert.deepEqual(updated, {
    site_id: 'site-1',
    diagnostics: { active_tab: 'env' },
    files: { tree_open: false, sort_by: 'size', order: 'desc', page_size: 100 },
    terminal: { shell: 'powershell', encoding: 'gbk', timeout_ms: 25000, wrap_lines: true },
    portscan: undefined,
    procnet: undefined,
    http_repeater: undefined,
    updated_at: undefined,
  });
});

test('ignores undefined keys in partial patches and detects non-empty patches', () => {
  assert.equal(hasAnySitePreferencesPatch({}), false);
  assert.equal(hasAnySitePreferencesPatch({ terminal: { shell: undefined } }), false);
  assert.equal(hasAnySitePreferencesPatch({ terminal: { cwd: '' } }), true);

  const merged = mergeSiteWorkspacePreferences(
    { terminal: { shell: 'bash', cwd: '/var/www' } },
    { terminal: { shell: undefined, cwd: '' } }
  );
  assert.deepEqual(merged.terminal, { shell: 'bash', cwd: '' });
});

test('detects whether portscan preferences have been persisted', () => {
  assert.equal(hasPersistedPortScanPreferences(undefined), false);
  assert.equal(hasPersistedPortScanPreferences({}), false);
  assert.equal(hasPersistedPortScanPreferences({ timeout_ms: 1200 }), true);
  assert.equal(hasPersistedPortScanPreferences({ include_common: false }), true);
});

test('reverts failed partial patches while preserving concurrent untouched sections', () => {
  const previous = {
    site_id: 'site-1',
    terminal: { shell: 'bash' as const, wrap_lines: true },
    files: { tree_open: true },
  };
  const failedPatch = {
    terminal: { shell: 'powershell' as const, cwd: '/tmp' },
    diagnostics: { active_tab: 'env' as const },
  };
  const afterOptimisticAndConcurrent = {
    site_id: 'site-1',
    terminal: { shell: 'powershell' as const, wrap_lines: true, cwd: '/tmp' },
    diagnostics: { active_tab: 'env' as const },
    files: { tree_open: false },
  };

  const reverted = revertSiteWorkspacePreferences(
    afterOptimisticAndConcurrent,
    previous,
    failedPatch
  );
  assert.deepEqual(reverted, {
    site_id: 'site-1',
    diagnostics: undefined,
    files: { tree_open: false },
    terminal: { shell: 'bash', wrap_lines: true },
    portscan: undefined,
    procnet: undefined,
    http_repeater: undefined,
    updated_at: undefined,
  });
});

test('merges per-connection database.connection_contexts without losing other connections', () => {
  const initial = mergeSiteWorkspacePreferences(
    {},
    {
      database: {
        active_connection_id: 'conn-pg',
        connection_contexts: {
          'conn-pg': { database: 'appdb', schema: 'public' },
        },
      },
    }
  );
  const updated = mergeSiteWorkspacePreferences(initial, {
    database: {
      active_connection_id: 'conn-mysql',
      connection_contexts: {
        'conn-mysql': { database: 'shop', schema: '' },
      },
    },
  });
  assert.deepEqual(updated.database?.connection_contexts, {
    'conn-pg': { database: 'appdb', schema: 'public' },
    'conn-mysql': { database: 'shop', schema: '' },
  });
});
