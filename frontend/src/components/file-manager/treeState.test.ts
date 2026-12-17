import assert from 'node:assert/strict';
import test from 'node:test';

import { getPathAncestors } from './pathUtils.ts';
import { findNode, mergeFileRoots, resetTreeRoots, upsertPathChain } from './treeState.ts';

test('seeds all Windows drive roots in sorted order and preserves loaded subtrees', () => {
  let tree = mergeFileRoots([], ['E:/', 'c:\\', 'D:\\']);
  assert.deepEqual(
    tree.map((n) => n.path),
    ['C:\\', 'D:\\', 'E:\\']
  );
  assert.deepEqual(
    tree.map((n) => n.title),
    ['C:\\', 'D:\\', 'E:\\']
  );

  tree = upsertPathChain(tree, getPathAncestors('D:\\Flowportal\\bin'));
  tree = mergeFileRoots(tree, ['C:\\', 'D:\\', 'E:\\', 'F:\\']);
  assert.deepEqual(
    tree.map((n) => n.path),
    ['C:\\', 'D:\\', 'E:\\', 'F:\\']
  );
  assert.ok(findNode(tree, 'D:\\Flowportal\\bin'));
});

test('keeps Windows root nodes sorted regardless of navigation order', () => {
  let tree = upsertPathChain([], getPathAncestors('D:\\Flowportal'));
  tree = upsertPathChain(tree, getPathAncestors('C:\\Windows\\System32\\inetsrv'));
  assert.deepEqual(
    tree.map((n) => n.path),
    ['C:\\', 'D:\\']
  );
  assert.ok(findNode(tree, 'C:\\Windows\\System32\\inetsrv'));
  assert.ok(findNode(tree, 'D:\\Flowportal'));
});

test('resetTreeRoots preserves all known file roots alongside active root', () => {
  const reset = resetTreeRoots('D:\\Flowportal', ['C:\\', 'D:\\', 'E:\\']);
  assert.deepEqual(
    reset.map((n) => n.path),
    ['C:\\', 'D:\\', 'E:\\']
  );
  for (const node of reset) {
    assert.equal(node.loaded, false);
    assert.equal(node.children, undefined);
  }
});
