import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { z } from "zod";
import * as c from "./shared-paths-contract.ts";
const load=(name:string)=>JSON.parse(readFileSync(new URL(`../../testdata/fc3-contract/${name}.json`,import.meta.url),"utf8"));
const schemas:Record<string,z.ZodType>={...Object.fromEntries(Object.entries(c.requestSchemas).map(([k,v])=>[k+"Request",v])),...Object.fromEntries(Object.entries(c.responseSchemas).map(([k,v])=>[k+"Response",v])),collectAvailable:c.collectAvailable,record:c.sharedPathsRecord,token:c.sharedPathsToken,membership:c.sharedPathsMembership,publicAvailable:c.sharedPathsPublic,unavailable:c.sharedPathsUnavailable};
test("shared paths frozen nine exact encoding vectors including uint64",()=>{
  const fixture=load("encoding-vectors");
  for(const v of fixture.vectors){const value=c.decodeSharedPaths(Buffer.from(v.rawJson));assert.equal(c.sharedPathsEncoding(value).toString("hex"),v.encodingHex,v.name);assert.equal(c.sharedPathsDigest(value),v.sha256,v.name);}
});
test("shared paths frozen strict raw vectors",()=>{
  for(const v of load("raw-vectors").cases){const run=()=>{const x=c.decodeSharedPaths(Buffer.from(v.utf8Hex,"hex"));if(v.schema)schemas[v.schema].parse(x);return x;};if(v.expected==="reject")assert.throws(run,v.name);else assert.doesNotThrow(run,v.name);}
});
test("shared paths frozen exact schema cases and schemas are available",()=>{
  const definitions=load("schema").$defs;
  for(const v of load("schema-vectors").cases){assert.ok(definitions[v.schema]);assert.ok(schemas[v.schema],v.schema);assert.equal(schemas[v.schema].safeParse(v.value).success,v.expected==="admit",v.name);}
});
test("shared paths frozen membership coverage including 32 total and complete pairs",()=>{
  for(const v of load("membership-vectors").cases){const m=c.sharedPathsMembership.safeParse(v.membership);const response={...load("operations").collectResponse,memberCount:v.membership.members.length,pairs:v.pairs};const ok=m.success&&c.sharedPathsCollectResponse.safeParse(response).success;assert.equal(ok,v.expected.admitted,v.name);}
});
test("shared paths frozen operation binding and swapped-response refusals",()=>{
  const v=load("operations");assert.equal(c.sharedPathsDigest(v.descriptor),v.digests.descriptor);assert.equal(c.sharedPathsDigest(v.collectRequest.membership),v.digests.membership);assert.equal(c.sharedPathsDigest(v.collectRequest),v.digests.collectRequest);
  for(const mode of ["describe","validate","collect"] as const){c.requestSchemas[mode].parse(v[mode+"Request"]);c.sharedPathsResponse(mode,Buffer.from(JSON.stringify(v[mode+"Response"])),v[mode+"Request"]);assert.throws(()=>c.sharedPathsResponse(mode,Buffer.from(JSON.stringify({...v[mode+"Response"],requestDigest:"0".repeat(64)})),v[mode+"Request"]));}
});
test("shared paths strict boundaries resist unknowns, unsafe values and incomplete pairs",()=>{
  const f=load("operations");
  for(const mutate of [(r:any)=>{r.version=1.5;},(r:any)=>{r.record.extra="private";},(r:any)=>{r.record.id="é".repeat(2049);},(r:any)=>{r.selection=[1,1];},(r:any)=>{r.membershipDigest="0".repeat(64);},(r:any)=>{r.host="other";}]){const r=structuredClone(f.collectRequest);mutate(r);assert.equal(c.sharedPathsCollectRequest.safeParse(r).success,false);}
  assert.throws(()=>c.decodeSharedPaths(Buffer.alloc(262145,32)));
  assert.throws(()=>c.sharedPathsEncoding(Number.MAX_SAFE_INTEGER+1));
  assert.throws(()=>c.sharedPathsEncoding("\ud800"));
  const r=structuredClone(f.collectResponse);r.pairs=[];assert.equal(c.sharedPathsCollectResponse.safeParse(r).success,false);
});

test("shared paths response outer frame is one object and at most one LF",()=>{
  const fixture=load("operations");
  for(const mode of ["describe","validate","collect"] as const) {
    const request=fixture[mode+"Request"],value=fixture[mode+"Response"];
    for(const body of [JSON.stringify(value),JSON.stringify(value,null,2)]) {
      for(const suffix of ["","\n"]) assert.doesNotThrow(()=>c.sharedPathsResponse(mode,Buffer.from(body+suffix),request));
      for(const [prefix,suffix] of [[" ",""],["\t",""],["\n",""],["","\r\n"],["","\n\n"],[""," "],["","\t"],["","\n "],[" \t","\n\n"]])
        assert.throws(()=>c.sharedPathsResponse(mode,Buffer.from(prefix+body+suffix),request),`${mode}: ${JSON.stringify([prefix,suffix])}`);
    }
    // Ordinary JSON whitespace remains legal for the generic request decoder.
    assert.doesNotThrow(()=>c.requestSchemas[mode].parse(c.decodeSharedPaths(Buffer.from(" \t"+JSON.stringify(request)+"\r\n\n"))));
  }
});
