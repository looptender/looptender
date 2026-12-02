// Explicit trusted built-core paths are required; this never downloads a package.
// Usage: node scripts/sessionpipe-schema-test.mjs /path/to/core [/path/to/another/core]
import assert from 'node:assert/strict';
import { resolve, join } from 'node:path';
import { pathToFileURL } from 'node:url';
import { schemaChecks } from './sessionpipe-schema.mjs';

const cores = process.argv.slice(2);
if (!cores.length) throw new Error('Pass at least one trusted built Sessionpipe core package; validation is not optional.');
const event = {
  protocol: 1, id: '01ARZ3NDEKTSV4RRFFQ69G5FAV', type: 'session.started',
  time: '2026-01-01T00:00:00.000Z', tier: 0,
  harness: { name: 'looptender' }, session: { id: 'fictional-session', seq: 1 },
  privacy: { rulesets: [], pii: false }, data: { source: 'resume' },
};
const ack = { accepted: 1, duplicates: 0, rejected: [], max_tier: 0 };
for (const core of cores) {
  const checks = schemaChecks(await import(pathToFileURL(join(resolve(core), 'dist/schema.js'))));
  assert.equal(checks.batch({ events: [event] }).events.length, 1);
  checks.data(event);
  checks.ack(ack);
  assert.throws(() => checks.batch({ events: [{ ...event, session: { id: 'fictional-session', seq: -1 } }] }));
  assert.throws(() => checks.batch({ events: [] }));
  assert.throws(() => checks.data({ ...event, data: { source: 'not-a-source' } }));
  assert.throws(() => checks.ack({ ...ack, accepted: 'one' }));
  // Extension data is untyped, but its envelope is still checked above.
  checks.data({ ...event, type: 'looptender.test', data: {} });
  console.log(`PASS: ${checks.api} core schema rejects malformed batches, known data and acknowledgements`);
}

for (const incomplete of [
  {}, { validate() {} }, { Batch: { parse() {} } },
  { Batch: { parse() {} }, BatchResponse: { parse() {} }, EventData: { shape: {} } },
  { validate() {}, dataSchema() {}, problems() {}, SCHEMAS: { batch: {}, 'batch-response': {}, 'event-data': {} } },
]) {
  assert.throws(() => schemaChecks(incomplete), /Unsupported Sessionpipe core schema exports/);
}
// A fixture for the earlier export contract, separate from the real-core runs.
const legacy = schemaChecks({
  Batch: { parse: value => { assert.ok(Array.isArray(value.events)); return value; } },
  BatchResponse: { parse: value => { assert.equal(typeof value.accepted, 'number'); return value; } },
  EventData: { shape: { 'session.started': { parse: value => assert.equal(value.source, 'resume') } } },
});
assert.equal(legacy.api, 'legacy');
legacy.batch({ events: [event] }); legacy.data(event); legacy.ack(ack);
assert.throws(() => legacy.batch({}));
assert.throws(() => legacy.data({ ...event, data: {} }));
assert.throws(() => legacy.ack({ accepted: 'one' }));
console.log('PASS: legacy export-contract fixture and unsupported-export refusal');
