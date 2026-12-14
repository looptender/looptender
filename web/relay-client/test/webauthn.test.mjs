import { test } from "node:test";
import assert from "node:assert/strict";
import { createOptions, credentialJSON, getOptions } from "../webauthn.js";
import { b64url } from "../wire.js";

test("device options become WebAuthn options with byte fields", () => {
  const id = b64url(Uint8Array.of(1, 2, 3));
  const c = createOptions({ challenge: id, user: { id, name: "looptender-device-a", displayName: "Looptender on Example laptop" }, rp: { id: "client.example.test" }, excludeCredentials: [{ type: "public-key", id }] });
  assert.deepEqual([...c.publicKey.user.id], [1, 2, 3]);
  assert.deepEqual([...c.publicKey.excludeCredentials[0].id], [1, 2, 3]);
  const g = getOptions({ challenge: id, rpId: "client.example.test", allowCredentials: [{ type: "public-key", id }], userVerification: "required" });
  assert.deepEqual([...g.publicKey.challenge], [1, 2, 3]);
  assert.equal(g.publicKey.userVerification, "required");
});

test("a credential becomes the JSON the device parses", () => {
  const buf = Uint8Array.of(9, 9).buffer;
  const j = credentialJSON({ id: "AQ", rawId: Uint8Array.of(1).buffer, type: "public-key", response: { clientDataJSON: buf, authenticatorData: buf, signature: buf, userHandle: null } });
  assert.equal(j.rawId, "AQ");
  assert.equal(j.response.signature, "CQk");
  assert.equal(j.response.userHandle, undefined);
});
