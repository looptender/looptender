import { test } from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import { mkdtempSync, mkdirSync, realpathSync, rmSync } from 'node:fs';
import { isAbsolute, join } from 'node:path';
import { tmpdir } from 'node:os';

function runFixture(testCase: string, binary?: string, filename = 'test_workflow.py') {
  const root = mkdtempSync(join(realpathSync(tmpdir()), 'cortex-consumer-'));
  try {
    const home = join(root, 'home'); mkdirSync(home, { mode: 0o700 });
    const env: NodeJS.ProcessEnv = {
      PATH: '/usr/bin:/bin', HOME: home, TMPDIR: root, LANG: 'C', TZ: 'UTC',
      PYTHONDONTWRITEBYTECODE: '1', PYTHONUTF8: '1',
    };
    if (binary) {
      assert.ok(isAbsolute(binary));
      env.KEEPGOING_TEST_BINARY = realpathSync(binary);
    }
    const script = fileURLToPath(new URL(`../../tools/cortex-feedback-workflow/${filename}`, import.meta.url));
    const result = spawnSync('/usr/bin/python3', ['-B', script, testCase, '-v'], {
      env, encoding: 'utf8', timeout: 40_000, maxBuffer: 256 * 1024,
    });
    assert.ifError(result.error);
    process.stdout.write(result.stdout + result.stderr);
    assert.equal(result.status, 0, result.stdout + result.stderr);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
}

test('Cortex feedback skill frontmatter and linked resources', { skip: process.platform === 'win32' }, () => {
  runFixture('SourceContractTests');
});

test('Cortex coordinator procedure uses real CLI with prose and typed WORK', {
  skip: process.platform === 'win32' || !process.env.KEEPGOING_TEST_BINARY,
  timeout: 45_000,
}, () => {
  runFixture('ConsumerTests', process.env.KEEPGOING_TEST_BINARY);
});

test('Selective memory reconciliation fictional file lifecycle', { skip: process.platform === 'win32' }, () => {
  runFixture('MemoryReconciliationTests', undefined, 'test_memory_reconciliation.py');
});

// Real local WORK CLI; finite manual-review declarations, no model invocation.
test('Objective retention saved-file successor and omission controls', { skip: process.platform === 'win32' }, () => {
  runFixture('ObjectiveRetentionTests', undefined, 'test_objective_retention.py');
});

test('Cortex feedback queue read routing', { skip: process.platform === 'win32' }, () => {
  runFixture('QueueRoutingTests', undefined, 'test_feedback_queue.py');
});

test('Cortex feedback queue read uses real CLI on fictional files', {
  skip: process.platform === 'win32' || !process.env.KEEPGOING_TEST_BINARY,
  timeout: 45_000,
}, () => {
  runFixture('QueueReadTests', process.env.KEEPGOING_TEST_BINARY, 'test_feedback_queue.py');
});
