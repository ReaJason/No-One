import assert from 'node:assert/strict';
import { describe, it } from 'node:test';

import {
  JSON_TREE_DEFAULT_EXPAND_DEPTH,
  hasJsonTreeDescendantMatch,
  resolveJsonTreeNodeExpanded,
  type JsonTreeExpandCommand,
} from './jsonTreeState.ts';

describe('jsonTreeState', () => {
  const deepPayload = {
    level1: {
      level2: {
        level3: {
          level4: {
            secretKey: 'deep-needle-42',
          },
        },
      },
    },
    sibling: {
      other: 'plain',
    },
  };

  it('distinguishes default depth, explicit expand/collapse all, and deep search expansion', () => {
    const defaultCmd: JsonTreeExpandCommand = { gen: 0, mode: 'default', appliedSearch: '' };

    // Default depth expands levels 0..2 and collapses depth >= 3
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: JSON_TREE_DEFAULT_EXPAND_DEPTH - 1,
        command: defaultCmd,
        searchLower: '',
        hasDescendantMatch: false,
        override: null,
      }),
      true
    );
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: JSON_TREE_DEFAULT_EXPAND_DEPTH,
        command: defaultCmd,
        searchLower: '',
        hasDescendantMatch: false,
        override: null,
      }),
      false
    );

    // Explicit Expand All expands arbitrarily deep nodes
    const expandAllCmd: JsonTreeExpandCommand = { gen: 1, mode: 'expand_all', appliedSearch: '' };
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: 6,
        command: expandAllCmd,
        searchLower: '',
        hasDescendantMatch: false,
        override: null,
      }),
      true
    );

    // Explicit Collapse All collapses even shallow nodes, while honoring manual toggle overrides
    const collapseAllCmd: JsonTreeExpandCommand = {
      gen: 2,
      mode: 'collapse_all',
      appliedSearch: '',
    };
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: 0,
        command: collapseAllCmd,
        searchLower: '',
        hasDescendantMatch: false,
        override: null,
      }),
      false
    );
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: 0,
        command: collapseAllCmd,
        searchLower: '',
        hasDescendantMatch: false,
        override: { gen: 2, searchLower: '', expanded: true },
      }),
      true
    );
  });

  it('expands deep ancestor paths for active search queries even on already-mounted nodes', () => {
    assert.equal(hasJsonTreeDescendantMatch(deepPayload, 'deep-needle-42'), true);
    assert.equal(hasJsonTreeDescendantMatch(deepPayload.sibling, 'deep-needle-42'), false);
    assert.equal(hasJsonTreeDescendantMatch(deepPayload.level1.level2, 'secretkey'), true);

    const defaultCmd: JsonTreeExpandCommand = { gen: 0, mode: 'default', appliedSearch: '' };

    // Deep node previously collapsed by default expands automatically when search matches descendant
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: 4,
        command: defaultCmd,
        searchLower: 'deep-needle-42',
        hasDescendantMatch: true,
        override: { gen: 0, searchLower: '', expanded: false },
      }),
      true
    );

    // Non-matching deep branch stays collapsed during search
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: 4,
        command: defaultCmd,
        searchLower: 'deep-needle-42',
        hasDescendantMatch: false,
        override: null,
      }),
      false
    );

    // User can manually collapse a matching branch during search, and a new query resets the override
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: 4,
        command: defaultCmd,
        searchLower: 'deep-needle-42',
        hasDescendantMatch: true,
        override: { gen: 0, searchLower: 'deep-needle-42', expanded: false },
      }),
      false
    );
    assert.equal(
      resolveJsonTreeNodeExpanded({
        depth: 4,
        command: defaultCmd,
        searchLower: 'secretkey',
        hasDescendantMatch: true,
        override: { gen: 0, searchLower: 'deep-needle-42', expanded: false },
      }),
      true
    );
  });
});
