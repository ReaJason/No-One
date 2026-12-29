import assert from 'node:assert/strict';
import test from 'node:test';

import {
  SITE_WORKSPACE_TAB_ORDER,
  filterQuickGroups,
  getEligibleSiteTabs,
  matchesSiteToolQuery,
  resolveQuickSwitcherShortcutAction,
} from './quickSwitcherHelpers.ts';
import { BLOCKING_MODAL_SELECTOR, hasBlockingModal } from './keyboard.ts';
import type { Site, SiteGroup } from '../types.ts';

function makeSite(overrides: Partial<Site> = {}): Site {
  return {
    id: 'site-1',
    name: 'prod-java-01',
    runtime: 'java',
    endpoint: 'http://127.0.0.1:8080/api',
    credential_bound: true,
    status: 'connected',
    group_id: 'default',
    group_name: 'Default',
    archived_at: undefined,
    ...overrides,
  } as Site;
}

test('getEligibleSiteTabs indexes all 12 tabs for Java and filters by runtime', () => {
  const javaTabs = getEligibleSiteTabs(makeSite({ runtime: 'java' }));
  assert.equal(javaTabs.includes('dotnet_exec'), false);
  assert.equal(javaTabs.length, 12);
  assert.deepEqual(
    javaTabs,
    SITE_WORKSPACE_TAB_ORDER.filter((tab) => tab !== 'dotnet_exec')
  );

  const dotnetTabs = getEligibleSiteTabs(makeSite({ runtime: 'dotnet' }));
  assert.equal(dotnetTabs.includes('container'), true);
  assert.equal(dotnetTabs.includes('dotnet_exec'), true);
  assert.equal(dotnetTabs.includes('java_exec'), false);
  assert.equal(dotnetTabs.includes('java_inspector'), false);
  assert.equal(dotnetTabs.length, 11);

  const phpTabs = getEligibleSiteTabs(makeSite({ runtime: 'php' }));
  assert.equal(phpTabs.includes('portscan'), true);
  assert.equal(phpTabs.includes('procnet'), true);
  assert.equal(phpTabs.includes('http_repeater'), true);
  assert.equal(phpTabs.includes('container'), false);
  assert.equal(phpTabs.length, 9);

  const aspTabs = getEligibleSiteTabs(makeSite({ runtime: 'asp' }));
  assert.equal(aspTabs.includes('files'), false);
  assert.equal(aspTabs.includes('terminal'), false);
  assert.equal(aspTabs.includes('portscan'), true);
  assert.equal(aspTabs.includes('plugins'), true);
  assert.equal(aspTabs.length, 7);
});

test('getEligibleSiteTabs restricts offline/pending sites to diagnostics unless cachedMode is active', () => {
  const pendingSite = makeSite({ status: 'pending_deploy' });
  assert.deepEqual(getEligibleSiteTabs(pendingSite, false), ['diagnostics']);
  assert.equal(getEligibleSiteTabs(pendingSite, true).length, 12);

  const archivedSite = makeSite({ archived_at: '2026-01-01T00:00:00Z' });
  assert.deepEqual(getEligibleSiteTabs(archivedSite, false), ['diagnostics']);
  assert.equal(getEligibleSiteTabs(archivedSite, true).length, 12);
});

test('matchesSiteToolQuery matches localized labels and canonical tool names', () => {
  assert.equal(
    matchesSiteToolQuery('java_inspector', 'Java Inspector', 'Open Java Inspector', 'ins'),
    true
  );
  assert.equal(matchesSiteToolQuery('java_exec', 'Code Exec', 'Open Java Exec', 'Java Exec'), true);
  assert.equal(
    matchesSiteToolQuery('dotnet_exec', '.NET Code Exec', 'Open .NET Code Exec', 'roslyn'),
    true
  );
  assert.equal(
    matchesSiteToolQuery('dotnet_exec', '.NET Code Exec', 'Open .NET Code Exec', 'dotnet exec'),
    true
  );
  assert.equal(
    matchesSiteToolQuery('portscan', 'Risk Port Scan', 'Open Risk Port Scan', 'Port Scan'),
    true
  );
  assert.equal(
    matchesSiteToolQuery(
      'procnet',
      'Processes & Ports',
      'Open Processes & Ports',
      'Processes & Net'
    ),
    true
  );
  assert.equal(
    matchesSiteToolQuery('http_repeater', 'HTTP Repeater', 'Open HTTP Repeater', 'HTTP Repeater'),
    true
  );
  assert.equal(matchesSiteToolQuery('container', 'Container', 'Open Container', 'Container'), true);
  assert.equal(matchesSiteToolQuery('container', 'Container', 'Open Container', 'component'), true);
  assert.equal(matchesSiteToolQuery('container', 'Container', 'Open Container', 'connector'), true);
  assert.equal(matchesSiteToolQuery('container', 'Container', 'Open Container', 'memshell'), false);
  assert.equal(matchesSiteToolQuery('plugins', 'Plugins', 'Open Plugins', 'Plugins'), true);
  assert.equal(matchesSiteToolQuery('plugins', 'Plugins', 'Open Plugins', 'database'), false);
});

test('filterQuickGroups keeps Default group visible when query is empty and no custom groups exist', () => {
  const onlyDefault: SiteGroup[] = [
    {
      id: 'default',
      name: 'Default',
      parent_id: null,
      sort_order: 0,
      is_default: true,
      created_at: '2026-01-01T00:00:00Z',
      site_count: 0,
    },
  ];
  const emptyQueryResult = filterQuickGroups(onlyDefault, 'Default', '');
  assert.equal(emptyQueryResult.length, 1);
  assert.equal(emptyQueryResult[0]?.id, 'default');
  assert.equal(emptyQueryResult[0]?.pathLabel, 'Default');

  const noGroupsResult = filterQuickGroups([], 'Default', '');
  assert.equal(noGroupsResult.length, 1);
  assert.equal(noGroupsResult[0]?.id, 'default');

  const filteredOut = filterQuickGroups(onlyDefault, 'Default', 'nonexistent');
  assert.equal(filteredOut.length, 0);
});

test('resolveQuickSwitcherShortcutAction enforces platform modifier and prevents macOS Ctrl+K hijack', () => {
  const baseEvent = {
    key: 'k',
    metaKey: false,
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    isComposing: false,
    defaultPrevented: false,
  };
  const baseOptions = {
    isMac: true,
    quickOpen: false,
    isEditableTarget: false,
    hasBlockingModal: false,
  };

  // macOS: Cmd+K opens, Ctrl+K is ignored (preserves native kill-to-end-of-line)
  assert.equal(
    resolveQuickSwitcherShortcutAction({ ...baseEvent, metaKey: true }, baseOptions),
    'open'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction({ ...baseEvent, ctrlKey: true }, baseOptions),
    'ignore'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction({ ...baseEvent, metaKey: true, ctrlKey: true }, baseOptions),
    'ignore'
  );

  // Non-macOS: Ctrl+K opens, Meta+K is ignored
  assert.equal(
    resolveQuickSwitcherShortcutAction(
      { ...baseEvent, ctrlKey: true },
      { ...baseOptions, isMac: false }
    ),
    'open'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction(
      { ...baseEvent, metaKey: true },
      { ...baseOptions, isMac: false }
    ),
    'ignore'
  );

  // Uppercase K (e.g. CapsLock) still matches; Alt/Shift/IME/defaultPrevented are ignored
  assert.equal(
    resolveQuickSwitcherShortcutAction({ ...baseEvent, key: 'K', metaKey: true }, baseOptions),
    'open'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction({ ...baseEvent, metaKey: true, altKey: true }, baseOptions),
    'ignore'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction(
      { ...baseEvent, metaKey: true, shiftKey: true },
      baseOptions
    ),
    'ignore'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction(
      { ...baseEvent, metaKey: true, isComposing: true },
      baseOptions
    ),
    'ignore'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction(
      { ...baseEvent, key: 'Process', metaKey: true },
      baseOptions
    ),
    'ignore'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction(
      { ...baseEvent, metaKey: true, defaultPrevented: true },
      baseOptions
    ),
    'ignore'
  );
});

test('resolveQuickSwitcherShortcutAction blocks editable targets and modals when closed, but allows closing when open', () => {
  const macCmdK = {
    key: 'k',
    metaKey: true,
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
  };
  const nonMacCtrlK = {
    key: 'k',
    metaKey: false,
    ctrlKey: true,
    altKey: false,
    shiftKey: false,
  };

  // Closed + editable input/textarea/editor -> ignore
  assert.equal(
    resolveQuickSwitcherShortcutAction(macCmdK, {
      isMac: true,
      quickOpen: false,
      isEditableTarget: true,
      hasBlockingModal: false,
    }),
    'ignore'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction(nonMacCtrlK, {
      isMac: false,
      quickOpen: false,
      isEditableTarget: true,
      hasBlockingModal: false,
    }),
    'ignore'
  );

  // Closed + blocking modal open -> ignore
  assert.equal(
    resolveQuickSwitcherShortcutAction(macCmdK, {
      isMac: true,
      quickOpen: false,
      isEditableTarget: false,
      hasBlockingModal: true,
    }),
    'ignore'
  );

  // Open + focus inside QuickSwitcher search input & dialog -> close
  assert.equal(
    resolveQuickSwitcherShortcutAction(macCmdK, {
      isMac: true,
      quickOpen: true,
      isEditableTarget: true,
      hasBlockingModal: true,
    }),
    'close'
  );
  assert.equal(
    resolveQuickSwitcherShortcutAction(nonMacCtrlK, {
      isMac: false,
      quickOpen: true,
      isEditableTarget: true,
      hasBlockingModal: true,
    }),
    'close'
  );

  // Open on macOS + Ctrl+K -> still ignored (allows editing search input)
  assert.equal(
    resolveQuickSwitcherShortcutAction(nonMacCtrlK, {
      isMac: true,
      quickOpen: true,
      isEditableTarget: true,
      hasBlockingModal: true,
    }),
    'ignore'
  );
});

test('hasBlockingModal queries dialog, alert-dialog, and sheet slots', () => {
  let queriedSelector = '';
  const fakeDocWithModal = {
    querySelector(selector: string) {
      queriedSelector = selector;
      return {} as Element;
    },
  };
  const fakeDocEmpty = {
    querySelector(selector: string) {
      queriedSelector = selector;
      return null;
    },
  };

  assert.equal(hasBlockingModal(fakeDocWithModal), true);
  assert.equal(queriedSelector, BLOCKING_MODAL_SELECTOR);
  assert.equal(hasBlockingModal(fakeDocEmpty), false);
  assert.equal(hasBlockingModal(null), false);
});
