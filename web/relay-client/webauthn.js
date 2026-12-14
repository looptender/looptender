import { b64url, fromB64url } from "./wire.js";

const bytes = (v) => fromB64url(v);

export function createOptions(json) {
  const o = json.publicKey ?? json;
  return {
    publicKey: {
      ...o,
      challenge: bytes(o.challenge),
      user: { ...o.user, id: bytes(o.user.id) },
      excludeCredentials: (o.excludeCredentials ?? []).map((c) => ({ ...c, id: bytes(c.id) })),
    },
  };
}

export function getOptions(json) {
  const o = json.publicKey ?? json;
  return {
    publicKey: {
      ...o,
      challenge: bytes(o.challenge),
      allowCredentials: (o.allowCredentials ?? []).map((c) => ({ ...c, id: bytes(c.id) })),
    },
  };
}

const enc = (buf) => (buf ? b64url(new Uint8Array(buf)) : undefined);

export function credentialJSON(cred) {
  const r = cred.response;
  const response = { clientDataJSON: enc(r.clientDataJSON) };
  if (r.attestationObject) response.attestationObject = enc(r.attestationObject);
  if (r.authenticatorData) response.authenticatorData = enc(r.authenticatorData);
  if (r.signature) response.signature = enc(r.signature);
  if (r.userHandle) response.userHandle = enc(r.userHandle);
  return { id: cred.id, rawId: enc(cred.rawId), type: cred.type, response };
}
