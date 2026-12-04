import { createHash } from "node:crypto";
import { z } from "zod";

const bad = (): never => { throw Error("invalid_request"); };
const scalar = (s: string) => Buffer.from(s).toString("utf8") === s;
/** Strict bounded raw admission, before JSON.parse can erase duplicate keys or
 * round integers. Generic uint64 values remain bigint; operation fields are safe. */
export function decodeSharedPaths(raw: Buffer, limit = 262144): unknown {
  if (raw.length > limit) bad();
  const s = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(raw);
  let i = 0;
  const ws = () => { while (/[\x20\t\r\n]/.test(s[i] ?? "x")) i++; };
  const str = (): string => {
    const start = i++;
    while (i < s.length) {
      const c = s[i++];
      if (c === '"') { const v: unknown = JSON.parse(s.slice(start, i)); if (typeof v !== "string" || !scalar(v)) bad(); return v as string; }
      if (c === "\\") i++;
    }
    return bad();
  };
  const value = (depth: number): unknown => {
    if (depth > 16) bad(); ws();
    if (s[i] === '"') return str();
    if (s[i] === "{" || s[i] === "[") {
      const object = s[i++] === "{";
      const result: Record<string, unknown> = Object.create(null), array: unknown[] = [], seen = new Set<string>();
      ws(); if (s[i] === (object ? "}" : "]")) { i++; return object ? result : array; }
      for (;;) {
        ws(); let key = "";
        if (object) { if (s[i] !== '"') bad(); key = str(); if (seen.has(key.toLowerCase())) bad(); seen.add(key.toLowerCase()); ws(); if (s[i++] !== ":") bad(); }
        const v = value(depth + 1); if (object) result[key] = v; else array.push(v);
        ws(); const c = s[i++]; if (c === (object ? "}" : "]")) break; if (c !== ",") bad();
      }
      return object ? result : array;
    }
    for (const [word, v] of [["true", true], ["false", false], ["null", null]] as const) if (s.startsWith(word, i)) { i += word.length; return v; }
    const match = /^(0|[1-9][0-9]*)/.exec(s.slice(i)); if (!match) return bad();
    i += match[0].length; const n = BigInt(match[0]); if (n > 18446744073709551615n) bad();
    return n <= BigInt(Number.MAX_SAFE_INTEGER) ? Number(n) : n;
  };
  const result = value(1); ws(); if (i !== s.length) bad(); return result;
}
export function sharedPathsEncoding(value: unknown): Buffer {
  let size = 0; const chunks: Buffer[] = [];
  const put = (s: string | Buffer) => { const b = Buffer.isBuffer(s) ? s : Buffer.from(s); size += b.length; if (size > 262144) bad(); chunks.push(b); };
  const encode = (v: unknown, depth: number) => {
    if (depth > 16) bad();
    if (v === null) put("n");
    else if (typeof v === "boolean") put(v ? "t" : "f");
    else if (typeof v === "number" || typeof v === "bigint") {
      if (typeof v === "number" && (!Number.isSafeInteger(v) || Object.is(v, -0))) bad();
      const n = BigInt(v); if (n < 0n || n > 18446744073709551615n) bad(); put(`i${n};`);
    } else if (typeof v === "string") { if (!scalar(v)) bad(); put(`s${Buffer.byteLength(v)}:`); put(v); }
    else if (Array.isArray(v)) { put(`a${v.length}:`); for (const x of v) encode(x, depth + 1); }
    else if (v && typeof v === "object") {
      const keys = Object.keys(v).sort((a,b) => Buffer.compare(Buffer.from(a), Buffer.from(b)));
      put(`o${keys.length}:`); for (const key of keys) { encode(key, depth + 1); encode((v as Record<string, unknown>)[key], depth + 1); }
    } else bad();
  }; encode(value, 1); return Buffer.concat(chunks, size);
}
export const sharedPathsDigest = (v: unknown) => createHash("sha256").update("FC3-BINDING-v1\0").update(sharedPathsEncoding(v)).digest("hex");
const text = z.string().min(1).max(4096).refine(s => scalar(s) && Buffer.byteLength(s) <= 4096);
const digest = z.string().regex(/^[0-9a-f]{64}$(?![\s\S])/).length(64);
const integer = (min: number, max: number) => z.number().int().min(min).max(max);
const index = integer(1,16), label = z.string().regex(/^L([1-9]|[12][0-9]|3[0-2])$(?![\s\S])/).max(3);
const publication = z.union([
  z.strictObject({ state: z.literal("registered"), source: z.literal("cli_registry"), id: z.string().regex(/^loop_[0-9a-f]{32}$(?![\s\S])/).length(37) }),
  z.strictObject({ state: z.literal("repair_needed"), source: z.literal("cli_registry") }),
]);
export const sharedPathsRecord = z.strictObject({ id: text, threadId: text, environmentId: text, projectId: text, hostId: text, project: text, provider: text, configPath: text, loop: text,
  publication: publication.optional(), registryId: z.string().regex(/^loop_[0-9a-f]{32}$(?![\s\S])/).length(37).optional(), registryStateDir: text.optional(), startJson: z.literal(true).optional(), startJsonBin: text.optional(), followsStandard: z.literal(true).optional(),
}).refine(v => sharedPathsEncoding(v).length <= 65536);
const selection = z.array(index).min(1).max(16).refine(v => v.every((x,i) => x === i+1));
const bases = z.array(z.strictObject({repo: index, oid: z.string().regex(/^[0-9a-f]{40}$(?![\s\S])/).length(40)})).min(1).max(16).refine(v => v.every((x,i) => x.repo === i+1));
const common = {version: z.literal(1), attempt: z.string().regex(/^[A-Za-z0-9_-]{1,128}$(?![\s\S])/).max(128), record: sharedPathsRecord, executable: text, host: text, budgetMs: integer(1,20000)};
const member = z.strictObject({label, role:z.enum(["primary","child"]), threadId:text,parentThreadId:text.nullable(),projectId:text,environmentId:text,hostId:text,path:text,status:z.literal("open")});
const excluded = z.strictObject({threadId:text,parentThreadId:text,projectId:text,archivedAt:integer(0,Number.MAX_SAFE_INTEGER).nullable(),deletedAt:integer(0,Number.MAX_SAFE_INTEGER).nullable()});
export const sharedPathsMembership = z.strictObject({members:z.array(member).min(1).max(32),excluded:z.array(excluded).max(200)}).refine(m => {
  const p=m.members[0], ids = new Set<string>();
  const ordered = (a: string,b: string) => Buffer.compare(Buffer.from(a),Buffer.from(b)) < 0;
  if(m.members.length-1+m.excluded.length>200) return false;
  for(const [i,x] of m.members.entries()) {
    if(ids.has(x.threadId)||x.label!==`L${i+1}`||x.role!==(i===0?"primary":"child")||x.projectId!==p.projectId||x.hostId!==p.hostId) return false;
    if(i>0 && (x.parentThreadId!==p.threadId || (i>1&&!ordered(m.members[i-1].threadId,x.threadId)))) return false;
    ids.add(x.threadId);
  }
  for(const [i,x] of m.excluded.entries()) {
    if(ids.has(x.threadId)||x.parentThreadId!==p.threadId||x.projectId!==p.projectId||(x.archivedAt===null&&x.deletedAt===null)||(i>0&&!ordered(m.excluded[i-1].threadId,x.threadId))) return false;
    ids.add(x.threadId);
  } return true;
});
const boundRecord = (v: {host:string;record:{hostId:string}}) => v.host===v.record.hostId;
export const sharedPathsDescribeRequest = z.strictObject(common).refine(boundRecord);
export const sharedPathsValidateRequest = z.strictObject({...common,selection}).refine(boundRecord);
export const sharedPathsCollectRequest = z.strictObject({...common,selection,describeToken:digest,sources:digest,bases,membership:sharedPathsMembership,membershipDigest:digest}).refine(v => {
  const p=v.membership.members[0],r=v.record;
  return boundRecord(v)&&v.selection.length===v.bases.length&&v.membershipDigest===sharedPathsDigest(v.membership)&&p.threadId===r.threadId&&p.environmentId===r.environmentId&&p.projectId===r.projectId&&p.hostId===r.hostId;
});
export const sharedPathsUnavailable = z.strictObject({version:z.literal(1),outcome:z.literal("unavailable"),code:z.enum(["invalid_request","unsupported_platform","unsupported_git","unsupported_profile","unavailable_reference","unavailable_membership","unavailable_association","unavailable_sources","unavailable_owner","binding_changed","unavailable_base","unavailable_index","unavailable_attributes","unsafe_path","resource_limit","deadline","cancelled","process_failure","cleanup_unknown","transport_unknown","internal_unknown"])});
export const unavailable = (code: z.infer<typeof sharedPathsUnavailable>["code"]) => ({version:1,outcome:"unavailable",code} as const);
const describeAvailable = z.strictObject({version:z.literal(1),outcome:z.literal("available"),requestDigest:digest,token:digest,sources:digest,repositories:z.array(z.strictObject({index})).min(1).max(16),selection}).refine(v => v.repositories.length===v.selection.length&&v.repositories.every((r,i)=>r.index===i+1));
const validateAvailable = z.strictObject({version:z.literal(1),outcome:z.literal("available"),requestDigest:digest,token:digest});
const pair = z.union([z.strictObject({a:label,b:label,count:integer(0,4096),relationship:z.literal("independent")}),z.strictObject({a:label,b:label,count:z.null(),relationship:z.literal("same_worktree")})]);
const interval = z.strictObject({startedUnixMs:integer(0,Number.MAX_SAFE_INTEGER),finishedUnixMs:integer(0,Number.MAX_SAFE_INTEGER),elapsedMs:integer(0,20000)}).refine(v=>v.finishedUnixMs>=v.startedUnixMs);
const publicFields = {version:z.literal(1),outcome:z.literal("available"),scope:z.literal("tracked_net_from_explicit_common_base"),consistency:z.literal("bracketed_best_effort"),coverage:z.literal("complete"),memberCount:integer(1,32),pairs:z.array(pair).max(496),interval};
function completePairs(v:{memberCount:number;pairs:{a:string;b:string}[]}) {
  let k=0; for(let a=1;a<v.memberCount;a++) for(let b=a+1;b<=v.memberCount;b++) {const p=v.pairs[k++];if(!p||p.a!==`L${a}`||p.b!==`L${b}`)return false;} return k===v.pairs.length;
}
export const collectAvailable=z.strictObject({...publicFields,attempt:common.attempt,requestDigest:digest,describeToken:digest,sources:digest,membershipDigest:digest,bases}).refine(completePairs);
export const sharedPathsPublic = z.strictObject({...publicFields,identifiers:z.array(z.strictObject({label,threadId:text,role:z.enum(["primary","child"])})).min(1).max(32).optional()}).refine(v=>completePairs(v)&&(!v.identifiers||(v.identifiers.length===v.memberCount&&new Set(v.identifiers.map(x=>x.threadId)).size===v.memberCount&&v.identifiers.every((x,i)=>x.label===`L${i+1}`&&x.role===(i===0?"primary":"child")))));
export const sharedPathsDescribeResponse=z.union([describeAvailable,sharedPathsUnavailable]);
export const sharedPathsValidateResponse=z.union([validateAvailable,sharedPathsUnavailable]);
export const sharedPathsCollectResponse=z.union([collectAvailable,sharedPathsUnavailable]);
export type SharedPathsMode="describe"|"validate"|"collect";
export const requestSchemas={describe:sharedPathsDescribeRequest,validate:sharedPathsValidateRequest,collect:sharedPathsCollectRequest};
export const responseSchemas={describe:sharedPathsDescribeResponse,validate:sharedPathsValidateResponse,collect:sharedPathsCollectResponse};
export type SharedPathsRequest=z.infer<typeof sharedPathsDescribeRequest>|z.infer<typeof sharedPathsValidateRequest>|z.infer<typeof sharedPathsCollectRequest>;
export function sharedPathsResponse(mode:SharedPathsMode,raw:Buffer,request:SharedPathsRequest) {
  // Hidden-command stdout has stricter outer framing than generic request JSON.
  const end=raw.length-(raw.at(-1)===10?1:0);
  if(raw[0]!==123||raw[end-1]!==125) bad();
  const r=responseSchemas[mode].parse(decodeSharedPaths(raw,mode==="collect"?131072:1024));
  if(r.outcome==="unavailable") return r;
  if(r.requestDigest!==sharedPathsDigest(request)) bad();
  if(mode==="collect") {
    const c=sharedPathsCollectRequest.parse(request),v=collectAvailable.parse(r);
    if(v.attempt!==c.attempt||v.describeToken!==c.describeToken||v.sources!==c.sources||v.membershipDigest!==c.membershipDigest||sharedPathsDigest(v.bases)!==sharedPathsDigest(c.bases)||v.memberCount!==c.membership.members.length||v.interval.elapsedMs>c.budgetMs) bad();
  } return r;
}
export const sharedPathsToken=z.strictObject({version:z.literal(1),record:sharedPathsRecord,executable:text,host:text,config:text,sources:digest,repositories:z.array(z.strictObject({index,root:text})).min(1).max(16),selection}).refine(v=>boundRecord(v)&&v.config===v.record.configPath&&v.repositories.length===v.selection.length&&v.repositories.every((r,i)=>r.index===i+1));
