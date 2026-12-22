import assert from 'node:assert/strict';
import test from 'node:test';

import { analyzeArchivePlan, hasBlockingArchiveIssue } from './archivePreflight.ts';

test('archive preflight finds output inside a selected directory and nested source loops', () => {
  const issues = analyzeArchivePlan(['/tmp/a.txt', '/tmp/dir'], '/tmp/dir/out.zip');
  assert.ok(
    issues.some((issue) => issue.code === 'output_inside_source' && issue.paths[0] === '/tmp/dir')
  );
  assert.equal(hasBlockingArchiveIssue(issues), false);
  assert.ok(
    analyzeArchivePlan(['/tmp/dir', '/tmp/dir/sub'], '/tmp/out.zip').some(
      (issue) => issue.code === 'overlapping_sources'
    )
  );
  assert.ok(
    analyzeArchivePlan(['/tmp/a.txt', '/tmp/./a.txt/'], '/tmp/out.zip').some(
      (issue) => issue.code === 'duplicate_sources'
    )
  );
});

test('archive preflight blocks output equal to a source and normalizes Windows case', () => {
  const issues = analyzeArchivePlan(['/tmp/a.txt'], '/tmp/a.txt');
  assert.equal(issues[0]?.code, 'output_same_source');
  assert.equal(hasBlockingArchiveIssue(issues), true);
  const win = analyzeArchivePlan(['C:\\Data\\Archive'], 'c:/data/archive');
  assert.equal(
    win.some((issue) => issue.code === 'output_same_source'),
    true
  );
  assert.equal(analyzeArchivePlan(['/tmp/a.txt', '/tmp/dir'], '/tmp/out.zip').length, 0);
});

test('archive preflight handles Windows UNC paths and relative paths with or without baseDir', () => {
  const uncInside = analyzeArchivePlan(['\\\\Server\\Share\\Dir'], '//server/share/dir/out.zip');
  assert.equal(
    uncInside.some((issue) => issue.code === 'output_inside_source'),
    true
  );
  const uncSame = analyzeArchivePlan(['\\\\Server\\Share\\a.zip'], '//server/share/sub/../A.ZIP');
  assert.equal(
    uncSame.some((issue) => issue.code === 'output_same_source' && issue.blocking),
    true
  );

  const relWithBase = analyzeArchivePlan(['sub'], '/work/sub/out.zip', '/work');
  assert.equal(
    relWithBase.some((issue) => issue.code === 'output_inside_source'),
    true
  );

  const relWithoutBase = analyzeArchivePlan(['sub'], '/sub');
  assert.equal(relWithoutBase.length, 0);
});
