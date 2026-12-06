import { test } from "node:test";
import assert from "node:assert/strict";
import { lastSendAttempt } from "./server.ts";

// The card's "Last send attempt" is the time looptender status prints on its
// "last send attempt:" line, from the same fields.
test("last send attempt follows status: lastSentAt, then legacy lastWakeAt unless a nudge was held back", () => {
  assert.equal(lastSendAttempt({ lastWakeAt: "2030-01-01T11:00:00Z", lastSentAt: "2030-01-01T09:00:00Z", lastHeldNudgeAt: "2030-01-01T11:00:00Z" }), "2030-01-01T09:00:00Z");
  assert.equal(lastSendAttempt({ lastWakeAt: "2030-01-01T11:00:00Z" }), "2030-01-01T11:00:00Z");
  assert.equal(lastSendAttempt({ lastWakeAt: "2030-01-01T11:00:00Z", lastHeldNudgeAt: "2030-01-01T11:00:00Z" }), null);
  assert.equal(lastSendAttempt({}), null);
  // status --json writes unrecorded times as Go's zero time.
  const zero = "0001-01-01T00:00:00Z";
  assert.equal(lastSendAttempt({ lastWakeAt: "2030-01-01T11:00:00Z", lastSentAt: zero, lastHeldNudgeAt: zero }), "2030-01-01T11:00:00Z");
  assert.equal(lastSendAttempt({ lastWakeAt: zero, lastSentAt: zero, lastHeldNudgeAt: zero }), null);
  assert.equal(lastSendAttempt({ lastWakeAt: "2030-01-01T11:00:00Z", lastSentAt: zero, lastHeldNudgeAt: "2030-01-01T11:00:00Z" }), null);
});
