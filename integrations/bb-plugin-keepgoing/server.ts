import { sharedPathsCLI } from "./shared-paths-controller.ts";
import { sharedPathsDescribeRequest, sharedPathsValidateRequest, sharedPathsCollectRequest } from "./shared-paths-contract.ts";
import { createStatusReads } from "./status-reads.ts";
import { projectFreshnessCommand } from "./freshness-command";
import { registerContinuity } from "./continuity-registration.ts";
import { usageEvents } from "./usage-events.ts";
import { publicationSchema } from "./registry-contract.ts";
import { BUILD_LABEL } from "./build-label.ts";
import { cutAtWord, listingState, recordsUnreadable, isBuildLabel, pluginBuildLine, shortNote, notShownLine, registeredRow, lastLabel, limitWaitListingTag, requestListingTags, requestSchema, checkSchema, movedSchema, runtimeSchema, daemonSchema, detailsSchema, goalDetails, limitWaitSchema, scheduleSchema } from "./status-details.ts";
import { shownNameOf } from "./loop-label.ts";
import { defineRpcContract, type BbPluginApi } from "@get-bb/plugin-sdk";
import { z } from "zod";
import { hostContract } from "./host-contract.ts";
import { SetupProjectRequiredError, servicePathRefusal, targetOf, statusFollowsStandard, recordSchema, setupInput, setupResult, targetSchema, type NamingFacts } from "./setup-contract.ts";
import { folderName, looseKey } from "./coordinator-name.ts";

const PROJECT_NAMES_KEY = "projectNames.v1";
const projectNamesSchema = z.record(z.string().max(200), z.string().min(1).max(120));
import { createTransferController } from "./transfer-controller.ts";
import { transferInput, transferResult, moveIntentSchema } from "./transfer-contract.ts";
import { walkLineage } from "./lineage.ts";
import { createThreadPlacer } from "./thread-section.ts";
import { predecessorSchema } from "./predecessor.ts";
import { createSetupController, MAX_SETUPS, SetupPolicyError } from "./setup-controller.ts";
import { createNewThreadController } from "./new-thread-controller.ts";
import { newThreadInput, newThreadResult, startModeSchema, type Bounds } from "./new-thread-contract.ts";
import { attachInput, attachResult, attachableLoopSchema, recognitionSchema, notAttachableText, blockingLoops, type Recognition } from "./attach-contract.ts";
import { createAttachController } from "./attach-controller.ts";
import { handoffWorkflowInput, handoffWorkflowResult } from "./handoff-workflow-contract.ts";
import { CHILD_LIST_LIMIT, createHandoffWorkflowController } from "./handoff-workflow-controller.ts";
import { randomUUID } from "node:crypto";
import { lstat } from "node:fs/promises";
import { withClientFlag } from "./client-flag.ts";
import { AGENT_ADD_DESCRIPTION, AGENT_ADD_INSTRUCTIONS, AGENT_ADD_TOOL, agentAddParams, createAgentAdd } from "./agent-add.ts";
import { configuredProgram, execProgram } from "./executable.ts";
import { createWakeHintForwarder, type WakeHintTarget } from "./wake-hint-forwarder.ts";
import { wakeHintOnHost } from "./wake-hint-host.ts";
import { threadRequestOnHost } from "./thread-request.ts";
import { AGENT_REQUEST_DESCRIPTION, AGENT_REQUEST_INSTRUCTIONS, AGENT_REQUEST_LOADING, AGENT_REQUEST_TOOL, agentRequestParams, agentRequestResult } from "./agent-request.ts";
import { createLoopThreads } from "./loop-threads.ts";
import { MAX_NOTE_BYTES, REQUEST_CALLER, REQUEST_CHECK, REQUEST_NO_LOOP, REQUEST_NO_THREAD, REQUEST_SEVERAL, REQUEST_THREAD, REQUEST_UNKNOWN, REQUEST_UNREADABLE, REQUEST_USAGE, declarationSchema, parseRequestNote, type Declaration, type RequestVia, type ThreadRequestAnswer } from "./thread-request-contract.ts";

const agentRef = z.object({
  adapter: z.string(),
  bbThread: z.string().optional(),
  provider: z.string().optional(),
  model: z.string().optional(),
  session: z.string().optional(),
  observed: z.boolean().optional(),
  wakes: z.boolean().optional(),
});
const statusSchema = z.object({
  goal: z.unknown().optional(), goalError: z.unknown().optional(),
  loop: z.string(),
  target: z.string(),
  controlState: z.string(),
  control: z.object({ note: z.string().optional(), completed: z.boolean().optional(), supersededBy: z.unknown().optional() }).passthrough().optional(),
  window: z.string(),
  state: z
    .object({
      lastCheck: checkSchema.optional(),
      failedChecks: z.number().int().nonnegative().optional(),
      failedSince: z.string().optional(),
      lastState: z.string().optional(),
      lastWakeAt: z.string().optional(),
      lastSentAt: z.string().optional(),
      lastHeldNudgeAt: z.string().optional(),
      checkedAt: z.string().optional(),
      handoffs: z.number().optional(),
    })
    .passthrough().optional(),
  redundancy: z.object({ healthy: z.array(z.string()), distinct: z.number(), min: z.number(), meets: z.boolean() }).optional(),
  runtime: runtimeSchema.optional(),
  moved: movedSchema.optional(),
  schedule: scheduleSchema.optional(),
  limitWait: limitWaitSchema.optional(),
  daemon: daemonSchema.optional(),
  targetConfigured: z.boolean().optional(),
  primaryAgent: agentRef,
  targetAgent: agentRef.optional(),
  wait: z.unknown().optional(), archived: z.unknown().optional(), archiveLapsed: z.unknown().optional(), naming: z.unknown().optional(), buildFreshness: z.unknown().optional(), noProgress: z.unknown().optional(),
  deadline: z.unknown().optional(), deadlineReached: z.unknown().optional(), sendAllowance: z.unknown().optional(), sendRecord: z.unknown().optional(), diskSpace: z.unknown().optional(), unreadable: z.unknown().optional(), sessionpipeWake: z.unknown().optional(), gitProgress: z.unknown().optional(),
  timing: z.unknown().optional(), timingChanges: z.unknown().optional(),
  awaitRequest: z.unknown().optional(), completionRequest: z.unknown().optional(),
});

const currentThread = (s: z.infer<typeof statusSchema>) => (s.targetAgent ?? s.primaryAgent).bbThread;

const loopSchema = z.object({
  details: detailsSchema.optional(),
  loop: z.string(),
  displayName: z.string().max(120).optional(),
  configPath: z.string(),
  imported: z.boolean().optional(),
  referenceSource: z.enum(["plugin_setting", "plugin_setup", "registry_attachment"]).optional(),
  publication: publicationSchema.optional(),
  managedId: z.string().optional(),
  managedThreadId: z.string().optional(),
  managedHostId: z.string().optional(),
  controlState: z.string(),
  note: z.string().nullable(),
  target: z.string(),
  supervising: z.boolean(),
  lastState: z.string().nullable(),
  lastSendAttemptAt: z.string().nullable(),
  checkedAt: z.string().nullable(),
  handoffs: z.number(),
  fallbacks: z.string().nullable(),
  pluginBuild: z.string().max(64).optional(),
});
export type LoopView = z.infer<typeof loopSchema>;

const sendAllowanceShape = z.object({ max: z.number(), used: z.number().optional(), remaining: z.number().optional(), reached: z.boolean(), error: z.string().optional() });
const unreadableShape = z.object({ file: z.string(), problem: z.string(), offset: z.number().optional(), remedy: z.string() });
const noProgressShape = z.object({ availability: z.string(), text: z.string() });
const continuedInShape = z.object({ loop: z.string().regex(/^[a-z0-9][a-z0-9-]{0,63}$/), thread: z.string().regex(/^thr_[A-Za-z0-9_-]{1,128}$/).optional() }).passthrough();
const archivedShape = z.object({ at: z.string().optional(), hold: z.string().optional(), unreadable: z.boolean().optional() }).passthrough();
const freshnessShape = z.object({ state: z.string(), text: z.string(), detail: z.string().optional(), command: z.unknown().optional(), action: z.string().optional() });
const waitShape = z.object({ until: z.string(), untilTime: z.string().optional(), expiresAt: z.string().optional() });
const diskShape = z.object({ level: z.string(), message: z.string().optional(), measuredAt: z.unknown().optional(), source: z.unknown().optional() });
const sessionpipeWakeShape = z.object({
  since: z.string().optional(),
  forSeconds: z.number().int().nonnegative().optional(),
  text: z.string().max(400),
  held: z.boolean().optional(),
  outcome: z.string().max(32).optional(),
  code: z.string().max(32).optional(),
  until: z.string().optional(),
});
const timingShape = z.object({ reserve: z.number().min(0).max(1), ownerOff: z.boolean().optional() });
const timingChangeShape = z.object({
  setting: z.enum(["switch", "reserve"]), from: z.string().max(16), to: z.string().max(16),
  caller: z.string().max(32), via: z.string().max(16), at: z.string().max(40),
});
const gitProgressShape = z.object({
  code: z.string().trim().min(1).max(64),
  text: z.string().trim().min(1).max(400),
  fix: z.string().max(600).optional(),
});

function lenient(s: { wait?: unknown; archived?: unknown; archiveLapsed?: unknown; buildFreshness?: unknown; noProgress?: unknown; control?: { supersededBy?: unknown }; deadline?: unknown; deadlineReached?: unknown; sendAllowance?: unknown; sendRecord?: unknown; diskSpace?: unknown; unreadable?: unknown; sessionpipeWake?: unknown; gitProgress?: unknown; timing?: unknown; timingChanges?: unknown; awaitRequest?: unknown; completionRequest?: unknown }) {
  const unparsed: string[] = [];
  const pick = <T>(name: string, schema: z.ZodType<T>, raw: unknown): T | undefined => {
    if (raw === undefined) return undefined;
    const r = schema.safeParse(raw);
    if (r.success) return r.data;
    unparsed.push(name);
    return undefined;
  };
  let archived: { at?: string; hold?: string; unreadable?: boolean; continuedIn?: { loop: string; displayName?: string; thread?: string } } | undefined;
  if (s.archived !== undefined && s.archived !== null) {
    const a = archivedShape.safeParse(s.archived);
    const dated = a.success && !a.data.unreadable && !!a.data.at && !Number.isNaN(Date.parse(a.data.at)) && !a.data.at.startsWith("0001-");
    const next = a.success ? continuedInShape.safeParse(a.data.continuedIn) : undefined;
    const successorName = next?.success ? displayName(next.data, next.data.loop) : undefined;
    const continuedIn = next?.success ? { loop: next.data.loop, ...(successorName ? { displayName: successorName } : {}), ...(next.data.thread ? { thread: next.data.thread } : {}) } : undefined;
    if (a.success && dated) archived = { at: a.data.at, ...(a.data.hold ? { hold: a.data.hold } : {}), ...(continuedIn ? { continuedIn } : {}) };
    else { archived = { unreadable: true }; if (!a.success) unparsed.push("archived"); }
  }
  const archiveLapsed = pick("archiveLapsed", z.object({ at: z.string().optional() }).passthrough(), s.archiveLapsed);
  const wait = pick("wait", waitShape, s.wait);
  const freshness = pick("buildFreshness", freshnessShape, s.buildFreshness);
  const noProgress = pick("noProgress", noProgressShape, s.noProgress);
  const supersededBy = pick("supersededBy", z.string(), s.control?.supersededBy);
  const deadline = pick("deadline", z.string(), s.deadline);
  const deadlineReached = pick("deadlineReached", z.boolean(), s.deadlineReached);
  const sends = pick("sendAllowance", sendAllowanceShape, s.sendAllowance);
  const sendRecord = pick("sendRecord", z.string(), s.sendRecord);
  const disk = pick("diskSpace", diskShape, s.diskSpace);
  if (disk && (disk.level === "low" || disk.level === "critical") && !disk.message) unparsed.push("diskSpace");
  const sessionpipeWake = pick("sessionpipeWake", sessionpipeWakeShape, s.sessionpipeWake);
  const timing = pick("timing", timingShape, s.timing ?? undefined);
  const timingChanges = pick("timingChanges", z.array(timingChangeShape).max(20), s.timingChanges);
  const awaitRequest = pick("awaitRequest", requestSchema, s.awaitRequest);
  const completionRequest = pick("completionRequest", requestSchema, s.completionRequest);
  const gp = pick("gitProgress", gitProgressShape, s.gitProgress);
  const gitProgress = gp ? { code: gp.code, text: gp.text, ...(gp.fix ? { fix: gp.fix } : {}) } : undefined;
  let unreadable: z.infer<typeof unreadableShape>[] = [];
  if (s.unreadable !== undefined) {
    if (!Array.isArray(s.unreadable)) unparsed.push("unreadable");
    else {
      unreadable = s.unreadable.flatMap(e => { const r = unreadableShape.safeParse(e); return r.success ? [r.data] : []; });
      if (unreadable.length !== s.unreadable.length) unparsed.push("unreadable");
    }
  }
  return { wait, archived, archiveLapsed, freshness, noProgress, supersededBy, deadline, deadlineReached, sends, sendRecord, disk, sessionpipeWake, gitProgress, timing, timingChanges, awaitRequest, completionRequest, unreadable, unparsed };
}

export function lastSendAttempt(state: { lastWakeAt?: string; lastSentAt?: string; lastHeldNudgeAt?: string }): string | null {
  const set = (t?: string) => t !== undefined && t !== "" && !t.startsWith("0001-");
  if (set(state.lastSentAt)) return state.lastSentAt!;
  if (set(state.lastHeldNudgeAt)) return null;
  return set(state.lastWakeAt) ? state.lastWakeAt! : null;
}

function displayName(naming: unknown, slug: string): string | undefined {
  const n = typeof naming === "object" && naming !== null ? Reflect.get(naming, "displayName") : undefined;
  if (typeof n !== "string") return undefined;
  const clean = n.replace(/\s+/g, " ").trim().slice(0, 120);
  return clean && clean !== slug ? clean : undefined;
}

const actionSchema = z.enum(["pause", "resume", "stop"]);

function hasUnreadable(output: unknown): boolean {
  let data = output;
  if (typeof output === "string") { try { data = JSON.parse(output); } catch { return false; } }
  const u = typeof data === "object" && data !== null ? Reflect.get(data, "unreadable") : undefined;
  return Array.isArray(u) && u.length > 0;
}

export const NOT_THIS_SETUP = "This setup does not belong to this thread (it is neither the thread it was saved for nor the destination of its move), so nothing was changed.";
export const NOT_THIS_THREAD = "This loop does not belong to this thread (it is neither the loop's primary nor its current target), so nothing was changed.";

export const resumeByPerson = (configPath: string) =>
  "looptender does not resume a loop from this plugin, because it cannot tell a person's click from the supervised session. " +
  `From an ordinary terminal, not one BB opened on this loop's thread, run looptender resume -c ${JSON.stringify(configPath)}, or open the looptender panel there with looptender panel and resume it from the loop's page.`;

export const rpcContract = defineRpcContract({
  attachment: { input: attachInput, output: attachResult },
  transfer: { input: transferInput, output: transferResult },
  setup: { input: setupInput, output: setupResult },
  handoffWorkflow: { input: handoffWorkflowInput, output: handoffWorkflowResult },
  newThread: { input: newThreadInput, output: newThreadResult },
  forThread: {
    input: z.object({ threadId: z.string().min(1).max(200) }),
    output: z.object({
      loops: z.array(loopSchema),
      errors: z.array(z.string()),
      warnings: z.array(z.string()).optional(),
      attachable: attachableLoopSchema.optional(),
    }),
  },
  discoverAttachable: {
    input: z.object({ threadId: z.string().min(1).max(200) }),
    output: z.object({ attachable: attachableLoopSchema.optional(), recognition: recognitionSchema.optional() }),
  },
  lineage: {
    input: z.object({ threadId: z.string().min(1).max(200) }),
    output: z.object({ child: z.boolean(), coveredBy: z.object({ threadId: z.string(), loop: z.string() }).optional() }),
  },
  predecessor: {
    input: z.object({ threadId: z.string().min(1).max(200) }),
    output: z.object({ predecessor: predecessorSchema.optional() }),
  },
  control: {
    input: z.object({ configPath: z.string().min(1).max(1000), action: actionSchema, managedId: z.string().optional(), expectedThreadId: z.string().min(1).max(200).optional() }),
    output: z.object({ ok: z.boolean(), message: z.string() }),
  },
  startChecks: {
    input: z.object({ configPath: z.string().min(1).max(1000), managedId: z.string().optional(), expectedThreadId: z.string().min(1).max(200).optional() }),
    output: z.object({ ok: z.boolean(), message: z.string() }),
  },
});

const CHANGED = "changed";

class StaleConfigError extends Error {
  readonly configPath: string;
  constructor(configPath: string) {
    super("Configured loop file does not exist");
    this.name = "StaleConfigError";
    this.configPath = configPath;
  }
}

function isMissingPathError(err: unknown): boolean {
  const code = typeof err === "object" && err !== null ? (err as NodeJS.ErrnoException).code : undefined;
  return code === "ENOENT" || code === "ENOTDIR";
}

function staleConfigsRpcWarning(count: number): string {
  return count === 1
    ? "1 path in the Loop configs setting no longer exists on disk and was skipped. Remove stale entries with: bb plugin config keepgoing get configs"
    : `${count} paths in the Loop configs setting no longer exist on disk and were skipped. Remove stale entries with: bb plugin config keepgoing get configs`;
}

function staleConfigsCliWarning(count: number): string {
  return count === 1
    ? "Warning: skipping 1 missing Loop configs path. Remove stale entries with: bb plugin config keepgoing get configs"
    : `Warning: skipping ${count} missing Loop configs paths. Remove stale entries with: bb plugin config keepgoing get configs`;
}

function run(bin: string, args: string[], signal?: AbortSignal): Promise<{ code: number; stdout: string; stderr: string; timedOut: boolean; spawnFailed: boolean }> {
  return execProgram(bin, args, { timeout: 15_000, maxBuffer: 1 << 20, ...(signal ? { signal } : {}) }).then(({ error, stdout, stderr }) => {
    const timedOut = !!error && error.killed === true;
    const spawnFailed = !!error && typeof error.code !== "number";
    const code = error ? (typeof error.code === "number" ? error.code : 1) : 0;
    return { code, stdout, stderr, timedOut, spawnFailed };
  });
}

export default async function plugin(bb: BbPluginApi) {
  const settings = bb.settings.define({
    looptenderPath: {
      type: "string",
      label: "looptender binary",
      description: "Absolute path to the looptender executable. Empty: looptender on the BB server's PATH. A bare name is looked up on that PATH.",
      default: "",
    },
    keepgoingPath: {
      type: "string",
      label: "looptender binary (earlier setting)",
      description: "Used only while the setting above is empty. Leave it empty.",
      default: "",
    },
    configs: {
      type: "string",
      label: "Loop configs",
      description: "One existing server-local loop configuration file (looptender.yaml or keepgoing.yaml) per line. Host-bound UI-created setups and explicitly attached registry loops are registered separately.",
      experimental_multiline: true,
      default: "",
    },
    newThreadStart: {
      type: "select",
      label: "Add to Looptender from the New thread screen",
      description: "What happens after a thread is created with the New thread screen's Add to Looptender switch on. Start automatically: supervision starts once the thread exists; if anything about the start is uncertain, the setup is left switched off with the reason. Review first: a switched-off setup is created and you start it from the thread. Both create the loop with a loop-wide limit.",
      options: ["automatic", "manual"],
      experimental_optionLabels: { automatic: "Start automatically", manual: "Review first; I start it" },
      default: "automatic",
    },
    agentAdd: {
      type: "boolean",
      label: "Let a thread's agent add its own thread",
      description: "When on, new agent sessions get a tool that, when you ask a thread's agent to \"add Looptender\", sets up a loop for that thread only, shows it on its card and starts it, in one step, with this plugin's send cap and no-progress timeout and the thread's own provider and model. Starting may install the loop's user service, as Add to Looptender does. It never attaches an existing loop, touches another thread, resumes, renews or changes routes. This is your stated preference, which the tool honours; it is not a lock: an agent able to run bb plugin config could turn it on.",
      default: false,
    },
    looptenderSection: {
      type: "boolean",
      label: "Put supervised threads in a sidebar section",
      description: "When you put a thread under supervision here (Add to Looptender, Continue existing, Continue here, the New thread screen, a handoff you approved, or a thread's agent adding its own thread), move that thread into the section chosen below, creating it if needed. Only that thread moves; a child lane and a thread you already put in a section stay where they are, and nothing is moved, archived or renamed when a loop later ends. Sections show when BB's sidebar is organized as Custom.",
      default: true,
    },
    sectionPlacement: {
      type: "select",
      label: "Which sidebar section",
      description: "A section per project: a section named after the thread's project, as in its coordinator's name, so each project's coordinator and lanes sit under their own heading. An existing section with that name is used, also one that differs only in capitals, spaces or hyphens. One Looptender section: every supervised thread goes into one section called \"Looptender\". Used only while the setting above is on.",
      options: ["project", "single"],
      experimental_optionLabels: { project: "A section per project", single: "One Looptender section" },
      default: "project",
    },
  });

  const statusReads = createStatusReads();
  bb.onDispose(() => statusReads.dispose());

  const loopThreads = createLoopThreads();
  const configured = async () => {
    const values = await settings.get();
    const { configs } = values;
    const paths = configs
      .split("\n")
      .map((line) => line.trim())
      .filter((line) => line !== "" && !line.startsWith("#"));
    loopThreads.configure(paths);
    return { bin: configuredProgram(values), paths };
  };

  let mutation: Promise<unknown> = Promise.resolve();
  const serialize = <T>(fn: () => Promise<T>): Promise<T> => {
    const next = mutation.then(fn, fn); mutation = next.catch(() => {}); return next;
  };
  const intents = async () => z.array(moveIntentSchema).max(32).parse(await bb.storage.kv.get("moves.v1") ?? []);
  const host = bb.hosts.experimental_client({ contract: hostContract });
  let agentAddOn = false;
  const LOCAL_LOOP_THREADS_TTL_MS = 30_000;
  const localLoopThreads = new Map<string, { threads: Set<string>; at: number }>();
  void settings.get().then(v => { agentAddOn = v.agentAdd === true; }, () => {});
  settings.onChange(next => { agentAddOn = next.agentAdd === true; localLoopThreads.clear(); void readLoopThreads(); });
  let agentAddCall: ((ctx: { threadId: string; projectId: string }, params: z.infer<typeof agentAddParams>) => Promise<{ outcome: string; text: string }>) | undefined;
  bb.agents.registerTool({
    name: AGENT_ADD_TOOL,
    description: AGENT_ADD_DESCRIPTION,
    instructions: AGENT_ADD_INSTRUCTIONS,
    presentation: { label: { pending: "Adding this thread to Looptender", completed: "Looptender" } },
    parameters: agentAddParams,
    async execute(params, ctx) {
      if (!agentAddCall) return { content: [{ type: "text", text: "Looptender is still loading. Nothing was changed." }], isError: true };
      const r = await agentAddCall({ threadId: ctx.threadId, projectId: ctx.projectId }, params);
      return { content: [{ type: "text", text: r.text }], ...(r.outcome === "refused" || r.outcome === "incomplete" ? { isError: true } : {}) };
    },
  });
  let agentRequestCall: ((ctx: { threadId: string; signal: AbortSignal }, params: z.infer<typeof agentRequestParams>) => Promise<ThreadRequestAnswer>) | undefined;
  bb.agents.registerTool({
    name: AGENT_REQUEST_TOOL,
    description: AGENT_REQUEST_DESCRIPTION,
    instructions: AGENT_REQUEST_INSTRUCTIONS,
    presentation: { label: { pending: "Asking Looptender", completed: "Looptender" } },
    parameters: agentRequestParams,
    async execute(params, ctx) {
      return agentRequestResult(agentRequestCall ? await agentRequestCall(ctx, params) : { outcome: "refused", text: AGENT_REQUEST_LOADING });
    },
  });
  const continuity = registerContinuity(bb, (input, options) => host.call("continuityCheckV2", input, options),
    listener => host.experimental_onWorkerExit(({ hostId }) => listener(hostId)), undefined,
    (request, options) => host.call("continuityAttemptStatus", request, options), threadId => [...(agentAddOn ? [AGENT_ADD_TOOL] : []), ...(loopThreads.has(threadId) ? [AGENT_REQUEST_TOOL] : [])]);
  const records = async () => {
    const saved = z.array(recordSchema).max(32).parse(await bb.storage.kv.get("setups.v1") ?? []);
    loopThreads.save(saved);
    return saved;
  };
  const saveRecords = async (value: z.infer<typeof recordSchema>[]) => { await bb.storage.kv.set("setups.v1", value); loopThreads.save(value); };
  const hostCommand = (bin: string, record: z.infer<typeof recordSchema>, operation: "status" | "doctor" | "start" | "startChecks" | "pause" | "resume" | "stop", json?: true, readSignal?: AbortSignal) =>
    host.call("command", { bin, record, operation, ...(json ? { json } : {}) }, { hostId: record.hostId, signal: readSignal ?? AbortSignal.timeout(30_000) });
  const namingFacts = async (threadId: string, target: z.infer<typeof targetSchema>): Promise<NamingFacts> => {
    const signal = AbortSignal.timeout(10_000);
    const t = await bb.sdk.threads.get({ threadId, signal });
    let bbProject: string | undefined;
    let sameNameProjects: number | undefined;
    try {
      const projects = await bb.sdk.projects.list({ signal });
      const own = projects.find(p => p.id === target.projectId);
      if (own?.name) {
        bbProject = own.name.slice(0, 200);
        const key = looseKey(own.name);
        sameNameProjects = projects.filter(p => p.id !== own.id && looseKey(p.name) === key).length;
      }
    } catch { }
    const remembered = projectNamesSchema.catch({}).parse(await bb.storage.kv.get(PROJECT_NAMES_KEY) ?? {})[target.projectId];
    return {
      lane: (t.parentThreadId ?? null) !== null,
      folder: folderName(target.project).slice(0, 200),
      ...(bbProject ? { bbProject } : {}),
      ...(remembered ? { remembered } : {}),
      ...(sameNameProjects ? { sameNameProjects } : {}),
    };
  };
  const resolveTarget = async (threadId: string, readSignal?: AbortSignal) => {
    const signal = readSignal ?? AbortSignal.timeout(10_000);
    signal.throwIfAborted();
    const t = await bb.sdk.threads.get({ threadId, signal });
    if (t.id !== threadId || t.archivedAt !== null || t.deletedAt !== null || !t.environmentId) throw new Error("Target unavailable");
    signal.throwIfAborted();
    const e = await bb.sdk.environments.get({ environmentId: t.environmentId, signal });
    if (e.id !== t.environmentId || e.projectId !== t.projectId || e.status !== "ready" || e.lifecycle.phase !== "active" || e.hostLifecycle !== "active" || typeof e.path !== "string" || !e.path) throw new Error("Environment unavailable");
    signal.throwIfAborted();
    const h = await bb.sdk.hosts.get({ hostId: e.hostId, signal });
    if (h.id !== e.hostId || h.status !== "connected" || h.lifecycle.phase !== "active") throw new Error("Host unavailable");
    const target = targetSchema.parse({ threadId, environmentId: e.id, projectId: t.projectId, hostId: e.hostId, project: e.path, provider: t.providerId });
    if (e.isGitRepo === false) throw new SetupProjectRequiredError();
    if (e.isGitRepo !== true) throw new Error("Environment unavailable");
    return target;
  };

  const status = async (bin: string, configPath: string, signal?: AbortSignal) => {
    const result = await withClientFlag(bin, (extra) => { signal?.throwIfAborted(); return run(bin, ["status", "--json", ...extra, "-c", configPath], signal); }, (r) => ({ code: r.code, emptyStdout: r.stdout === "", timedOut: r.timedOut }));
    if (result.code !== 0 && !(result.code === 1 && hasUnreadable(result.stdout))) {
      if (!result.spawnFailed && !result.timedOut && !signal?.aborted && result.stdout.trim() === "") {
        try {
          await lstat(configPath);
        } catch (err) {
          if (isMissingPathError(err)) throw new StaleConfigError(configPath);
        }
      }
      throw new Error(`${configPath}: looptender status exited ${result.code}`);
    }
    let raw: unknown;
    try {
      raw = JSON.parse(result.stdout);
    } catch {
      throw new Error(`${configPath}: looptender status did not print JSON`);
    }
    const parsed = statusSchema.safeParse(raw);
    if (!parsed.success) {
      const old = typeof raw === "object" && raw !== null && !("primaryAgent" in raw);
      throw new Error(old ? `${configPath}: this looptender is too old for the plugin; it needs a build with primaryAgent in status --json (after 0.1.0)` : `${configPath}: unexpected looptender status JSON`);
    }
    const threads = new Set<string>();
    if (parsed.data.primaryAgent.bbThread) threads.add(parsed.data.primaryAgent.bbThread);
    if (parsed.data.targetAgent?.bbThread) threads.add(parsed.data.targetAgent.bbThread);
    localLoopThreads.set(configPath, { threads, at: Date.now() });
    loopThreads.seen(configPath, currentThread(parsed.data));
    return parsed.data;
  };

  const view = (s: z.infer<typeof statusSchema>, configPath: string, threadId: string | null): LoopView => {
    const control: NonNullable<typeof s.control> = s.control ?? {}, state = s.state ?? {}, target = s.targetAgent ?? s.primaryAgent;
    const f = lenient(s);
    if (s.control === undefined) f.unparsed.unshift("control");
    else if (s.control.completed === true && s.controlState === "enabled") f.unparsed.unshift("controlState");
    const sa = f.sends;
    return {
    details: {
      ...goalDetails(s.goal, s.goalError),
      readAt: new Date().toISOString(), completed: control.completed ?? false,
      targetThread: target.bbThread ?? null, targetAdapter: target.adapter,
      targetConfigured: s.targetConfigured ?? null, runtime: s.runtime ?? null,
      failedChecks: state.failedChecks ?? 0,
      ...(typeof state.failedSince === "string" && state.failedSince.length <= 40 && !state.failedSince.startsWith("0001-") && Number.isFinite(Date.parse(state.failedSince)) ? { failedSince: state.failedSince } : {}),
      ...(f.gitProgress ? { gitProgress: f.gitProgress } : {}),
      daemon: s.daemon ?? null, lastCheck: state.lastCheck ?? null,
      schedule: s.schedule ?? null,
      ...(target.provider ? { targetProvider: target.provider.slice(0, 128) } : {}),
      ...(target.model ? { targetModel: target.model.slice(0, 128) } : {}),
      ...(s.moved ? { moved: s.moved } : {}),
      ...(f.supersededBy ? { supersededBy: f.supersededBy.slice(0, 128) } : {}),
      limitWait: s.limitWait ?? null,
      ...(f.deadline ? { deadline: { at: f.deadline.slice(0, 64), ...(f.deadlineReached !== undefined ? { reached: f.deadlineReached } : {}) } } : {}),
      ...(sa ? { sends: { max: sa.max, ...(sa.used !== undefined ? { used: sa.used } : {}), ...(sa.remaining !== undefined ? { remaining: sa.remaining } : {}), reached: sa.reached, ...(sa.error ? { unavailable: true } : {}) } } : {}),
      ...(f.awaitRequest ? { awaitRequest: f.awaitRequest } : {}),
      ...(f.completionRequest ? { completionRequest: f.completionRequest } : {}),
      ...(f.sendRecord ? { sendRecord: f.sendRecord.slice(0, 600) } : {}),
      ...((f.disk?.level === "low" || f.disk?.level === "critical" || f.disk?.level === "unknown") && (f.disk.message || f.disk.level === "unknown") ? { disk: { level: f.disk.level, message: (f.disk.message || "The filesystem reading is unavailable.").slice(0, 400),
        ...(typeof f.disk.measuredAt === "string" && f.disk.measuredAt.length <= 40 && Number.isFinite(Date.parse(f.disk.measuredAt)) && !f.disk.measuredAt.startsWith("0001-") ? { measuredAt: f.disk.measuredAt } : {}),
        ...(f.disk.source === "filesystem" ? { source: "filesystem" as const } : {}),
      } } : {}),
      ...(f.unreadable.length ? { unreadable: f.unreadable.slice(0, 8).map(u => ({ file: u.file.slice(0, 64), problem: u.problem.slice(0, 40), ...(u.offset !== undefined ? { offset: u.offset } : {}), remedy: u.remedy.slice(0, 1200) })) } : {}),
      ...(f.unparsed.length ? { unparsed: f.unparsed.slice(0, 8) } : {}),
      ...(f.noProgress?.availability === "flagged" ? { noProgress: { text: f.noProgress.text.slice(0, 400) } } : {}),
      ...(f.wait ? { wait: { until: f.wait.until.slice(0, 60), ...(f.wait.untilTime ? { untilTime: f.wait.untilTime.slice(0, 40) } : {}), ...(f.wait.expiresAt ? { expiresAt: f.wait.expiresAt.slice(0, 40) } : {}) } } : {}),
      ...(f.archived ? { archived: { ...(f.archived.at ? { at: f.archived.at.slice(0, 40) } : {}), ...(f.archived.hold ? { hold: f.archived.hold.slice(0, 40) } : {}), ...(f.archived.unreadable ? { unreadable: true } : {}), ...(f.archived.continuedIn ? { continuedIn: f.archived.continuedIn } : {}) } } : {}),
      ...(f.archiveLapsed ? { archiveLapsed: { ...(f.archiveLapsed.at ? { at: f.archiveLapsed.at.slice(0, 40) } : {}) } } : {}),
      ...(f.freshness ? { buildFreshness: { state: f.freshness.state.slice(0, 24), text: cutAtWord(f.freshness.text, 200), ...(f.freshness.detail ? { detail: cutAtWord(f.freshness.detail, 600) } : {}), ...projectFreshnessCommand(f.freshness.command), ...(f.freshness.action ? { action: cutAtWord(f.freshness.action, 600) } : {}) } } : {}),
      ...(target.observed || target.adapter === "sessionpipe" ? { observed: true, ...(target.wakes ? { observedWakes: true } : {}) } : {}),
      ...(target.session ? { targetSession: target.session.slice(0, 160) } : {}),
      ...(f.timing ? { timing: { state: f.timing.ownerOff ? "device_off" as const : "on" as const, reserve: f.timing.reserve,
        ...(f.timingChanges?.[0] ? { lastChange: f.timingChanges[0] } : {}) } } : {}),
      ...(f.sessionpipeWake ? { sessionpipeWake: { text: cutAtWord(f.sessionpipeWake.text, 400), ...(f.sessionpipeWake.held ? { held: true } : {}), ...(f.sessionpipeWake.outcome ? { outcome: f.sessionpipeWake.outcome.slice(0, 32) } : {}), ...(f.sessionpipeWake.code ? { code: f.sessionpipeWake.code.slice(0, 32) } : {}) } } : {}),
    },
    ...(BUILD_LABEL && isBuildLabel(BUILD_LABEL) ? { pluginBuild: BUILD_LABEL } : {}),
    loop: s.loop,
    ...(displayName(s.naming, s.loop) ? { displayName: displayName(s.naming, s.loop) } : {}),
    configPath,
    controlState: s.controlState,
    note: control.note ?? null,
    target: s.target,
    supervising: threadId !== null && target.bbThread === threadId,
    lastState: state.lastState ?? null,
    lastSendAttemptAt: lastSendAttempt(state),
    checkedAt: state.checkedAt ?? null,
    handoffs: state.handoffs ?? 0,
    fallbacks: s.redundancy ? `${s.redundancy.healthy.length} healthy, need ${s.redundancy.min}` : null,
    };
  };

  const verifyImported = async (bin: string, record: z.infer<typeof recordSchema>, readSignal?: AbortSignal) => {
    if (!record.registryId) return;
    const target = await resolveTarget(record.threadId, readSignal);
    if (JSON.stringify(target) !== JSON.stringify(targetOf(record))) throw new Error("Imported target changed");
    readSignal?.throwIfAborted();
    const result = await host.call("attachment", { bin, target, registryId: record.registryId }, { hostId: record.hostId, signal: readSignal ?? AbortSignal.timeout(30_000) });
    if (result.snapshot?.entry.configPath !== record.configPath || result.snapshot?.entry.stateDir !== record.registryStateDir || result.snapshot?.entry.loop !== record.loop) throw new Error("Imported binding changed");
  };
  const allLoops = async (threadId: string | null) => {
    let configuredPaths: string[] = [];
    const staleSet = new Set<string>();
    const result = await statusReads.read<LoopView>(async signal => {
      const values = await settings.get(); signal.throwIfAborted();
      if (Buffer.byteLength(values.configs, "utf8") > 65_536) throw new Error("Reference inventory exceeds bound");
      const paths = values.configs.split("\n").map(x => x.trim()).filter(x => x && !x.startsWith("#"));
      configuredPaths = paths;
      const bin = configuredProgram(values);
      const moving = await intents(); signal.throwIfAborted();
      const saved = await records(); signal.throwIfAborted();
      const tasks: Array<(signal: AbortSignal) => Promise<LoopView | null>> = paths.map(configPath => async signal => {
        try {
          const s = await status(bin, configPath, signal);
          const matches = threadId === null || s.primaryAgent.bbThread === threadId || s.targetAgent?.bbThread === threadId;
          return matches ? { ...view(s, configPath, threadId), referenceSource: "plugin_setting" } : null;
        } catch (err) {
          if (err instanceof StaleConfigError && !signal.aborted) {
            staleSet.add(err.configPath);
            return null;
          }
          throw err;
        }
      });
      for (const record of saved) {
        const move = moving.find(i => i.record.id === record.id);
        if (threadId !== null && record.threadId !== threadId && move?.destination.threadId !== threadId) continue;
        tasks.push(async signal => {
          await verifyImported(bin, record, signal); signal.throwIfAborted();
          const result = await hostCommand(bin, record, "status", undefined, signal);
          signal.throwIfAborted();
          if (result.code !== 0 && !(result.code === 1 && hasUnreadable(result.data))) throw new Error("status failed");
          const displayed = view(statusSchema.parse(result.data), record.configPath, threadId);
          loopThreads.seen(record.id, displayed.details?.targetThread ?? undefined);
          if (move) { displayed.controlState = "move requires inspection"; displayed.note = `Move requested to ${move.destination.threadId}; check move status there before resuming.`; }
          return { ...displayed, referenceSource: record.registryId ? "registry_attachment" : "plugin_setup", ...(record.publication ? { publication: record.publication } : {}), ...(record.registryId ? { imported: true } : {}), managedId: record.id, managedThreadId: record.threadId, managedHostId: record.hostId };
        });
      }
      return tasks;
    });
    const stalePaths = [...new Set(configuredPaths)].filter(p => staleSet.has(p));
    const errors = result.unavailable ? [`A configured loop reference is unavailable; ${result.unavailable} reference(s) or inventory reads unavailable/incomplete. Omitted references are not known absent. Inspect the private Loop configs setting and registered hosts.`] : [];
    const warnings = stalePaths.length > 0 ? [staleConfigsRpcWarning(stalePaths.length)] : [];
    return { loops: result.values, errors, warnings, stalePaths };
  };

  const ATTACH_SCAN_TTL_MS = 30_000;
  const attachScans = new Map<string, { at: number; pending: Promise<{ matched?: z.infer<typeof attachableLoopSchema>; recognition?: Recognition }> }>();
  const publishChanged = () => {
    attachScans.clear();
    bb.realtime.publish(CHANGED, { at: Date.now() });
  };

  const uncheckedReason = (err: unknown): NonNullable<Recognition["unchecked"]> => {
    if (err instanceof SetupProjectRequiredError) return "not_git";
    const m = err instanceof Error ? err.message : "";
    return m === "Host unavailable" ? "host" : m === "Environment unavailable" ? "environment" : "thread";
  };
  const recognize = async (threadId: string, fresh = false): Promise<{ attachable?: z.infer<typeof attachableLoopSchema>; recognition: Recognition }> => {
    const signal = AbortSignal.timeout(8_000);
    let t: Awaited<ReturnType<typeof bb.sdk.threads.get>>;
    let target: Awaited<ReturnType<typeof resolveTarget>>;
    try {
      t = await bb.sdk.threads.get({ threadId, signal });
      target = await resolveTarget(threadId, signal);
    } catch (err) {
      return { recognition: { recognized: [], complete: false, unchecked: uncheckedReason(err) } };
    }
    try {
      const { bin, paths: configuredPaths } = await configured();
      const savedSameHost = (await records()).filter(r => r.hostId === target.hostId).map(r => r.configPath);
      const excludeConfigPaths = [...new Set([...configuredPaths, ...savedSameHost])].slice(0, 128);
      const key = JSON.stringify([bin, target.hostId, target.threadId, excludeConfigPaths]);
      const now = Date.now();
      let entry = attachScans.get(key);
      if (fresh || !entry || now - entry.at >= ATTACH_SCAN_TTL_MS) {
        const pending = host.call(
          "attachment",
          { bin, target, matchThread: true, ...(excludeConfigPaths.length ? { excludeConfigPaths } : {}) },
          { hostId: target.hostId, signal },
        ).then(res => ({ ...(res.matched ? { matched: res.matched } : {}), ...(res.recognition ? { recognition: res.recognition } : {}) }));
        entry = { at: now, pending };
        attachScans.set(key, entry);
        pending.catch(() => { if (attachScans.get(key) === entry) attachScans.delete(key); });
      }
      const res = await entry.pending;
      const recognition = res.recognition ?? { recognized: [], complete: false };
      const moving = (await intents()).some(i => i.record.threadId === threadId || i.destination.threadId === threadId);
      return { ...(res.matched && t.parentThreadId === null && !moving ? { attachable: res.matched } : {}), recognition };
    } catch {
      return { recognition: { recognized: [], complete: false, unchecked: "host" } };
    }
  };
  const discoverAttachable = async (threadId: string) => (await recognize(threadId)).attachable;

  const supervisionOf = async (threadId: string): Promise<{ state: "none" | "supervised" | "unverified"; message?: string }> => {
    const listed = await allLoops(threadId);
    if (listed.loops.length) return { state: "supervised" };
    if (listed.errors.length) return { state: "unverified" };
    await resolveTarget(threadId);
    const { recognition } = await recognize(threadId, true);
    const first = blockingLoops(recognition)[0];
    if (first) return { state: "supervised", message: `Loop ${first.displayName ?? first.loop}${first.controlState ? ` (${first.controlState})` : ""} is already registered for this thread${first.attachable ? "; attach it from the thread's card instead" : `, but this panel cannot attach it: ${notAttachableText(first.reason)}`}. Nothing was created or started.` };
    return { state: "none" };
  };

  const forThreadLoops = async (threadId: string) => {
    const r = await allLoops(threadId);
    return {
      loops: r.loops,
      errors: r.errors,
      ...(r.warnings.length ? { warnings: r.warnings } : {}),
    };
  };

  const control = async (configPath: string, action: z.infer<typeof actionSchema>, managedId?: string, expectedThreadId?: string) => {
    if (action === "resume") return { ok: false, message: resumeByPerson(configPath) };
    const { bin, paths } = await configured();
    if (managedId) {
      const record = (await records()).find(r => r.id === managedId && r.configPath === configPath);
      if (!record) return { ok: false, message: "That setup is not registered with this plugin." };
      if (expectedThreadId !== undefined && record.threadId !== expectedThreadId && !(await intents()).some(i => i.record.id === record.id && i.destination.threadId === expectedThreadId)) return { ok: false, message: NOT_THIS_SETUP };
      try {
        await verifyImported(bin, record);
        const result = await hostCommand(bin, record, action);
        bb.realtime.publish(CHANGED, { at: Date.now() });
        return { ok: result.code === 0, message: result.code === 0 ? `${action} done` : `looptender ${action} failed; inspect host status` };
      } catch { return { ok: false, message: "Host control unavailable or target changed. No transfer was performed." }; }
    }
    if (!paths.includes(configPath)) return { ok: false, message: "That loop is not in the plugin's configured list." };
    if (expectedThreadId !== undefined) {
      let s: z.infer<typeof statusSchema>;
      try { s = await status(bin, configPath); } catch { return { ok: false, message: "The loop's status could not be read, so it was not changed." }; }
      if (s.primaryAgent.bbThread !== expectedThreadId && s.targetAgent?.bbThread !== expectedThreadId) return { ok: false, message: NOT_THIS_THREAD };
    }
    const result = await run(bin, [action, "-c", configPath]);
    bb.realtime.publish(CHANGED, { at: Date.now() });
    return result.code === 0
      ? { ok: true, message: result.stdout.trim() || `${action} done` }
      : { ok: false, message: `looptender ${action} exited ${result.code}` };
  };

  const unloaded = new AbortController();
  bb.onDispose(() => unloaded.abort());
  const readLoopThreads = async () => {
    try {
      await records();
      const { bin, paths } = await configured();
      for (const path of paths) {
        if (unloaded.signal.aborted) return;
        try { await status(bin, path, AbortSignal.any([unloaded.signal, AbortSignal.timeout(5_000)])); } catch { }
      }
    } catch { }
  };

  const askForThread = async (via: RequestVia, declaration: Declaration, note: string, threadId: string | undefined, signal: AbortSignal | undefined): Promise<ThreadRequestAnswer> => {
    const refused = (text: string): ThreadRequestAnswer => ({ outcome: "refused", text });
    if (threadId === undefined || !REQUEST_THREAD.test(threadId)) return refused(REQUEST_NO_THREAD);
    if (Buffer.byteLength(note, "utf8") > MAX_NOTE_BYTES) return refused(`The note is longer than ${MAX_NOTE_BYTES} bytes, so nothing was requested.`);
    const { loops, errors } = await allLoops(null);
    if (errors.length) return refused(REQUEST_UNREADABLE);
    const mine = loops.filter(l => l.details?.targetThread === threadId);
    if (mine.length > 1) return refused(REQUEST_SEVERAL);
    const loop = mine[0];
    if (!loop) return refused(REQUEST_NO_LOOP);
    const { bin } = await configured();
    const record = loop.managedId ? (await records()).find(r => r.id === loop.managedId && r.configPath === loop.configPath) : undefined;
    if (loop.managedId && !record) return refused(REQUEST_UNREADABLE);
    if (record) {
      try { await verifyImported(bin, record); } catch { return refused(REQUEST_UNREADABLE); }
    }
    if (signal?.aborted) return refused("BB dropped this call before anything was asked, so nothing was requested.");
    const input = { bin, configPath: loop.configPath, declaration, via, threadId, note };
    let answer: ThreadRequestAnswer;
    try {
      answer = record ? await host.call("threadRequest", input, { hostId: record.hostId, signal: AbortSignal.timeout(30_000) }) : await threadRequestOnHost(input);
    } catch { answer = { outcome: "unknown", text: REQUEST_UNKNOWN }; }
    if (answer.outcome !== "refused") bb.realtime.publish(CHANGED, { at: Date.now() });
    return answer;
  };
  agentRequestCall = (ctx, params) => askForThread("bb-plugin-tool", params.request, params.note ?? "", ctx.threadId, ctx.signal);

  const threadRequest = async (declaration: Declaration, args: string[], threadId: string | undefined, signal: AbortSignal | undefined) => {
    const note = parseRequestNote(args);
    if (note === null) return { exitCode: 2, stderr: REQUEST_USAGE };
    const answer = await askForThread("bb-plugin", declaration, note, threadId, signal);
    if (answer.outcome === "requested") return { exitCode: 0, stdout: `${answer.text}\n${REQUEST_CHECK} ${REQUEST_CALLER}\n` };
    return { exitCode: 1, stderr: answer.text };
  };

  const startChecks = async (configPath: string, managedId?: string, expectedThreadId?: string) => {
    const { bin, paths } = await configured();
    const eligible = (s: z.infer<typeof statusSchema>) => {
      if (expectedThreadId !== undefined && s.primaryAgent.bbThread !== expectedThreadId && s.targetAgent?.bbThread !== expectedThreadId) return NOT_THIS_THREAD;
      if (s.controlState !== "enabled" || s.archived !== undefined) return "This action is only available for an enabled, unheld, non-archived loop.";
      if (s.daemon?.state === "responsive") return "A daemon is already running for this loop.";
      return null;
    };
    if (managedId) {
      const record = (await records()).find(r => r.id === managedId && r.configPath === configPath);
      if (!record) return { ok: false, message: "That setup is not registered with this plugin." };
      if (expectedThreadId !== undefined && record.threadId !== expectedThreadId) return { ok: false, message: NOT_THIS_SETUP };
      if (record.registryId) return { ok: false, message: "Imported loops are started from the host CLI." };
      try {
        await verifyImported(bin, record);
        const st = await hostCommand(bin, record, "status");
        const parsed = st.code === 0 ? statusSchema.safeParse(st.data) : undefined;
        if (!parsed?.success) return { ok: false, message: "The loop's status could not be read, so nothing was started." };
        const err = eligible(parsed.data);
        if (err) return { ok: false, message: err };
        const res = await hostCommand(bin, record, "startChecks");
        bb.realtime.publish(CHANGED, { at: Date.now() });
        return res.code === 0
          ? { ok: true, message: res.method === "service" ? "Checks started via user service (survives reboot)." : "Checks started in background." }
          : { ok: false, message: servicePathRefusal(res.data) ?? "Could not start checks; inspect looptender service status on the host." };
      } catch {
        return { ok: false, message: "Host unavailable or target changed; nothing was started." };
      }
    }
    if (!paths.includes(configPath)) return { ok: false, message: "That loop is not in the plugin's configured list." };
    let s: z.infer<typeof statusSchema>;
    try { s = await status(bin, configPath); } catch { return { ok: false, message: "The loop's status could not be read, so nothing was started." }; }
    const err = eligible(s);
    if (err) return { ok: false, message: err };
    let svc = await run(bin, ["service", "install", "--json", "-c", configPath]);
    if (svc.code !== 0 && /already recorded|existing or unknown registration/i.test(svc.stderr)) {
      const rm = await run(bin, ["service", "remove", "--json", "-c", configPath]);
      if (rm.code === 0) {
        svc = await run(bin, ["service", "install", "--json", "-c", configPath]);
      }
    }
    if (svc.code === 0) {
      bb.realtime.publish(CHANGED, { at: Date.now() });
      return { ok: true, message: "Checks started via user service (survives reboot)." };
    }
    if (/user-service management currently supports macOS GUI LaunchAgents and Linux systemd user services|unknown subcommand|expected install, remove, or status/i.test(svc.stderr)) {
      const bg = await run(bin, ["start", "--background", "-c", configPath]);
      bb.realtime.publish(CHANGED, { at: Date.now() });
      return bg.code === 0
        ? { ok: true, message: "Checks started in background." }
        : { ok: false, message: `looptender start exited ${bg.code}` };
    }
    let refusal: unknown = null;
    try { refusal = JSON.parse(svc.stdout); } catch { }
    return { ok: false, message: servicePathRefusal(refusal) ?? "Could not install user service; inspect looptender service status on the host." };
  };

  const attachment = createAttachController({
    target: resolveTarget, binary: async () => (await configured()).bin, records,
    save: saveRecords,
    list: async (bin, target) => (await host.call("attachment", { bin, target }, { hostId: target.hostId, signal: AbortSignal.timeout(30_000) })).candidates ?? [],
    inspect: async (bin, target, registryId) => {
      const r = await host.call("attachment", { bin, target, registryId }, { hostId: target.hostId, signal: AbortSignal.timeout(30_000) });
      if (!r.snapshot) throw new Error("Attachment snapshot unavailable");
      return r.snapshot;
    },
    guard: async (target, snapshot, record) => {
      if ((await configured()).paths.includes(snapshot.entry.configPath)) return "This configuration is already listed in Loop configs. Remove that manual reference before importing; attachment does not edit settings.";
      if ((await intents()).some(i => i.record.id === record?.id || i.record.configPath === snapshot.entry.configPath || i.destination.threadId === target.threadId || i.record.threadId === target.threadId)) return "A saved move requires recovery before attachment. Inspect the move on its host; nothing was attached.";
    },
    changed: publishChanged,
  });
  const continuationPaths = (sameHost: { configPath: string }[], configuredPaths: string[]) => [...new Set([...sameHost.map(r => r.configPath), ...configuredPaths])].slice(0, 128);
  let registerHandoffSession: ((s: { threadId: string; predecessorConfigPath: string; predecessorThreadId?: string }) => string) | undefined;
  const setup = createSetupController({
    target: resolveTarget,
    binary: async () => (await configured()).bin,
    records,
    save: saveRecords,
    guard: async threadId => {
      const result = await supervisionOf(threadId);
      if (result.state !== "none") throw result.message ? new SetupPolicyError(result.message) : new Error("Existing or unverified supervision");
    },
    init: (bin, target, name, task, dryRun, withGoal, o = {}) => host.call("init", { bin, target, name, ...(o.displayName ? { displayName: o.displayName } : {}), task, dryRun, withGoal, ...(o.bounds ? { bounds: o.bounds } : {}), ...(o.followStandard ? { followStandard: true as const } : {}), ...(o.takeover ? { takeover: o.takeover } : {}), ...(o.succeeds ? { succeeds: o.succeeds } : {}), ...(o.noIdleSpacing ? { noIdleSpacing: true as const } : {}), ...(o.decisionsRecord ? { decisionsRecord: o.decisionsRecord } : {}), ...(o.succeeds && o.succeedsVia ? { succeedsVia: o.succeedsVia } : {}), ...(o.repositories?.length ? { repositories: o.repositories } : {}) }, { hostId: target.hostId, signal: AbortSignal.timeout(30_000) }),
    standardRoutes: async (bin, target) => (await host.call("standardRoutes", { bin, target }, { hostId: target.hostId, signal: AbortSignal.timeout(30_000) })).available,
    command: hostCommand,
    conversation: async threadId => {
      const t = await bb.sdk.threads.get({ threadId, signal: AbortSignal.timeout(10_000) });
      return t.status === "pending" || t.runtime?.displayStatus === "pending" || t.runtime?.displayStatus === "provisioning" ? "none" : "unknown";
    },
    threadLinks: async threadId => {
      const t = await bb.sdk.threads.get({ threadId, signal: AbortSignal.timeout(10_000) });
      return { parentThreadId: t.parentThreadId ?? null, sourceThreadId: t.sourceThreadId ?? null };
    },
    threadTitle: async threadId => {
      const t = await bb.sdk.threads.get({ threadId, signal: AbortSignal.timeout(10_000) });
      const raw = (t.title ?? t.titleFallback ?? "").trim();
      return raw ? raw.slice(0, 200) : undefined;
    },
    threadMeta: async threadId => {
      const signal = AbortSignal.timeout(10_000);
      const t = await bb.sdk.threads.get({ threadId, signal });
      const provider = t.providerId.slice(0, 64);
      let model: string | undefined;
      let reasoningLevel: string | undefined;
      try {
        const opts = await bb.sdk.threads.defaultExecutionOptions({ threadId, signal });
        if (opts?.model) model = opts.model.slice(0, 256);
        if (opts?.reasoningLevel) reasoningLevel = opts.reasoningLevel.slice(0, 64);
      } catch { }
      if (!model) {
        try {
          const proj = await bb.sdk.projects.defaultExecutionOptions({ projectId: t.projectId, signal });
          if (proj && proj.providerId === provider && proj.model) {
            model = proj.model.slice(0, 256);
            if (!reasoningLevel && proj.reasoningLevel) reasoningLevel = proj.reasoningLevel.slice(0, 64);
          }
        } catch { }
      }
      let providerLabel: string | undefined;
      try {
        const providers = await bb.sdk.providers.list({ signal });
        const match = providers.find(p => p.id === provider);
        if (match?.displayName) providerLabel = match.displayName.slice(0, 120);
      } catch { }
      let modelLabel: string | undefined;
      if (model && t.environmentId) {
        try {
          const res = await bb.sdk.providers.models({ environmentId: t.environmentId, providerId: provider, signal });
          const match = res.models.find(m => m.id === model || m.model === model);
          if (match?.displayName) modelLabel = match.displayName.slice(0, 120);
        } catch { }
      }
      return {
        provider,
        ...(providerLabel ? { providerLabel } : {}),
        ...(model ? { model } : {}),
        ...(modelLabel ? { modelLabel } : {}),
        ...(reasoningLevel ? { reasoningLevel } : {}),
      };
    },
    naming: (threadId, target) => namingFacts(threadId, target),
    renameThread: async (threadId, title) => { await bb.sdk.threads.update({ threadId, title }); },
    rememberProject: async (projectId, name) => {
      const current = projectNamesSchema.catch({}).parse(await bb.storage.kv.get(PROJECT_NAMES_KEY) ?? {});
      const next = Object.fromEntries([...Object.entries(current).filter(([k]) => k !== projectId), [projectId, name.slice(0, 120)]].slice(-200));
      await bb.storage.kv.set(PROJECT_NAMES_KEY, next);
    },
    predecessorScan: async (bin, target) => {
      const extraPaths = continuationPaths((await records()).filter(r => r.hostId === target.hostId), (await configured()).paths);
      const res = await host.call("continuationCandidates", { bin, target, extraPaths }, { hostId: target.hostId, signal: AbortSignal.timeout(30_000) });
      return { candidates: res.candidates, movedThreads: res.movedThreads ?? [] };
    },
    handoffRequestCreate: (bin, target, name, task, succeeds, o = {}) => host.call(
      "handoffRequest",
      {
        operation: "create",
        bin,
        target,
        name,
        ...(o.displayName ? { displayName: o.displayName } : {}),
        task,
        succeeds,
        ...(o.withGoal ? { withGoal: true } : {}),
        ...(o.followStandard ? { followStandard: true as const } : {}),
        ...(o.noIdleSpacing ? { noIdleSpacing: true as const } : {}),
        ...(o.decisionsRecord ? { decisionsRecord: o.decisionsRecord } : {}),
        ...(o.repositories?.length ? { repositories: o.repositories } : {}),
        ...(o.takeover ? { takeover: o.takeover } : {}),
      },
      { hostId: target.hostId, signal: AbortSignal.timeout(30_000) },
    ),
    handoffRequestStatus: (bin, target, requestId) => host.call(
      "handoffRequest",
      { operation: "status", bin, target, requestId },
      { hostId: target.hostId, signal: AbortSignal.timeout(15_000) },
    ),
    onHandoffLatched: s => registerHandoffSession?.(s),
    continuationCandidates: async (bin, target, configPath) => {
      const recs = await records();
      const sameHostRecs = recs.filter(r => r.hostId === target.hostId);
      const extraPaths = continuationPaths(sameHostRecs, (await configured()).paths);
      const res = await host.call("continuationCandidates", { bin, target, extraPaths, ...(configPath ? { configPath } : {}) }, { hostId: target.hostId, signal: AbortSignal.timeout(30_000) });
      const sameProjectPaths = new Set(sameHostRecs.filter(r => r.projectId === target.projectId || r.project === target.project).map(r => r.configPath));
      const enriched = res.candidates.map(c => sameProjectPaths.has(c.configPath) ? { ...c, sameProject: true } : c);
      enriched.sort((a, b) => {
        const rank = (c: typeof a) => (c.archived ? 2 : 0) + (c.sameProject ? 0 : 1);
        const diff = rank(a) - rank(b);
        return diff !== 0 ? diff : (a.displayName ?? a.loop).localeCompare(b.displayName ?? b.loop);
      });
      return enriched;
    },
    changed: publishChanged,
  });
  const transfer = createTransferController({
    target: resolveTarget,
    binary: async () => (await configured()).bin,
    records, intents,
    save: saveRecords,
    saveIntents: async value => { await bb.storage.kv.set("moves.v1", value); },
    guard: async (threadId, record) => {
      const { paths } = await configured();
      if (paths.includes(record.configPath)) throw new Error("Duplicate manual reference");
      if ((await records()).some(r => r.id !== record.id && r.threadId === threadId) || (await intents()).some(i => i.record.id !== record.id && i.destination.threadId === threadId)) throw new Error("Destination reserved");
      const result = await allLoops(threadId);
      if (result.errors.length || result.loops.some(l => l.managedId !== record.id)) throw new Error("Existing or unverified supervision");
      const { recognition } = await recognize(threadId, true);
      if (blockingLoops(recognition).length) throw new Error("Existing or unverified supervision");
    },
    command: hostCommand,
    shownName: async (bin, record, signal) => shownNameOf((await hostCommand(bin, record, "status", undefined, signal)).data, record.loop),
    transfer: (intent, operation, recoveryId, via) => host.call("transfer", { bin: intent.bin, record: intent.record, destination: intent.destination, operation, ...(recoveryId ? { recoveryId } : {}), ...(via && operation !== "preview" ? { via } : {}) }, { hostId: intent.record.hostId, signal: AbortSignal.timeout(30_000) }),
    changed: publishChanged,
  });
  const placer = createThreadPlacer({
    mode: async () => {
      const values = await settings.get();
      if (values.looptenderSection === false) return "off";
      return values.sectionPlacement === "single" ? "single" : "project";
    },
    facts: async threadId => namingFacts(threadId, await resolveTarget(threadId)),
    thread: async threadId => {
      const t = await bb.sdk.threads.get({ threadId, signal: AbortSignal.timeout(10_000) });
      return { parentThreadId: t.parentThreadId ?? null, sectionId: t.sectionId ?? null, archived: t.archivedAt !== null };
    },
    sections: () => bb.sdk.threadSections.list({ signal: AbortSignal.timeout(10_000) }),
    createSection: name => bb.sdk.threadSections.create({ name }),
    assign: async (threadId, sectionId) => { await bb.sdk.threads.update({ threadId, sectionId }); },
    report: message => bb.log.warn(message),
  });
  const setupCall = (input: z.infer<typeof setupInput>, bounds?: Bounds) => serialize(async () => {
    if (input.action === "start" && (await intents()).some(i => i.record.threadId === input.threadId || i.destination.threadId === input.threadId)) return { ok: false, canStart: false, message: "A saved move requires inspection before starting supervision." };
    const result = await setup.call(input, bounds);
    if (input.action === "create" && result.ok && result.record) void placer.place(result.record.threadId);
    const approved = result.approvalRequest;
    if (input.action === "approvalStatus" && result.ok && approved?.status === "approved" && approved.kind === "continue" && approved.id === input.requestId && approved.targetThread === input.threadId) void placer.place(input.threadId);
    return result;
  });
  let hookAvailable = false;
  const newThread = createNewThreadController({
    now: () => Date.now(),
    id: () => randomUUID(),
    mode: async () => {
      try { return startModeSchema.catch("manual").parse((await settings.get()).newThreadStart); }
      catch { return "manual"; }
    },
    unavailable: async () => {
      if (!hookAvailable) return "This version of BB does not offer the hook Add to Looptender needs on the New thread screen to learn which thread a message created, so it is unavailable here. Add to Looptender still works on an existing thread.";
      const { bin } = await configured();
      const result = await run(bin, ["version"]);
      return result.code === 0 ? null : "The looptender program was not found or did not run. Install it, or set its path in this plugin's settings, then check again.";
    },
    ready: async threadId => {
      try {
        const signal = AbortSignal.timeout(10_000);
        const t = await bb.sdk.threads.get({ threadId, signal });
        if (t.archivedAt !== null || t.deletedAt !== null) return { reason: "This thread was archived or deleted before looptender could set it up. Nothing was created." };
        if (t.status === "pending" || !t.environmentId) return null;
        const e = await bb.sdk.environments.get({ environmentId: t.environmentId, signal });
        if (e.status !== "ready") return null;
        if (!e.isGitRepo || !e.path) return { reason: "This thread does not work in a Git repository, which looptender needs to tell whether work is progressing. Nothing was created." };
        const target = await resolveTarget(threadId);
        return { project: target.project };
      } catch { return null; }
    },
    capacity: async () => ({ used: (await records()).length, max: MAX_SETUPS }),
    supervision: async threadId => (await supervisionOf(threadId)).state,
    setup: (input, bounds) => setupCall(input, bounds),
    changed: publishChanged,
  });
  try {
    bb.experimental_hooks.on("message.dispatch", ctx => {
      try {
        const s = ctx.experimental_submission;
        newThread.dispatched({
          data: s && s.pluginId === bb.pluginId ? s.data : null,
          threadId: ctx.thread.id, projectId: ctx.thread.projectId, threadCreatedAt: ctx.thread.createdAt,
          attempt: ctx.attempt, initiator: ctx.initiator, senderThreadId: ctx.senderThreadId, parentThreadId: ctx.thread.parentThreadId, sourceThreadId: ctx.thread.sourceThreadId,
          queued: ctx.queuedMessages.length, text: s && s.pluginId === bb.pluginId ? ctx.input.text : "",
          threadStatus: ctx.thread.status,
        });
      } catch { }
      return { action: "proceed" };
    });
    hookAvailable = true;
  } catch { hookAvailable = false; }
  const wakeHints = createWakeHintForwarder({
    resolveTargets: async threadId => {
      const seen = new Set<string>();
      const targets: WakeHintTarget[] = [];
      const [saved, moving] = await Promise.all([records(), intents()]);
      for (const record of saved) {
        const move = moving.find(i => i.record.id === record.id);
        if (record.threadId !== threadId && move?.destination.threadId !== threadId) continue;
        if (seen.has(record.configPath)) continue;
        seen.add(record.configPath);
        targets.push({ kind: "host", hostId: record.hostId, configPath: record.configPath });
      }
      const { bin, paths } = await configured();
      if (paths.length > 0) {
        const now = Date.now();
        for (const configPath of paths) {
          if (seen.has(configPath)) continue;
          let entry = localLoopThreads.get(configPath);
          if (!entry || now - entry.at >= LOCAL_LOOP_THREADS_TTL_MS) {
            try {
              await status(bin, configPath, AbortSignal.timeout(5_000));
              entry = localLoopThreads.get(configPath);
            } catch {
              continue;
            }
          }
          if (entry?.threads.has(threadId)) {
            seen.add(configPath);
            targets.push({ kind: "local", configPath });
          }
        }
      }
      return targets;
    },
    sendHost: async (hostId, configPath, eventId, signal) => {
      const { bin } = await configured();
      await host.call("wakeHint", { bin, configPath, eventId }, { hostId, signal });
    },
    sendLocal: async (configPath, eventId, signal) => {
      const { bin } = await configured();
      await wakeHintOnHost({ bin, configPath, eventId }, signal);
    },
  });
  bb.events.on("thread.active", ({ thread }) => { void newThread.advance(thread.id); });
  bb.events.on("thread.idle", ({ thread }) => { void newThread.advance(thread.id); void wakeHints.notify("thread.idle", thread.id); });
  bb.events.on("thread.failed", ({ thread }) => { void newThread.advance(thread.id); void wakeHints.notify("thread.failed", thread.id); });
  bb.events.on("turn.failed", ({ threadId }) => { void wakeHints.notify("turn.failed", threadId); });
  bb.events.on("interaction.pending", ({ thread }) => { void wakeHints.notify("interaction.pending", thread.id); });
  bb.events.on("thread.archived", ({ thread }) => { newThread.forget(thread.id); });
  bb.events.on("thread.deleted", ({ thread }) => { newThread.forget(thread.id); });
  const successionStatusShape = z.object({
    primaryAgent: z.object({ adapter: z.string().optional(), bbThread: z.string().optional() }).passthrough().optional(),
    continuedFrom: z.object({ thread: z.string().optional(), cancelledAt: z.unknown().optional() }).passthrough().optional(),
    successorThread: z.object({ thread: z.string().optional(), superseded: z.unknown().optional(), unavailable: z.unknown().optional() }).passthrough().optional(),
    archived: z.object({ continuedIn: z.object({ thread: z.string().optional() }).passthrough().optional() }).passthrough().optional(),
  }).passthrough();
  const handoffWorkflow = createHandoffWorkflowController({
    isLatched: async threadId => {
      if ((await records()).some(r => r.threadId === threadId)) return true;
      const found = await allLoops(threadId);
      if (found.loops.length > 0) return true;
      attachScans.clear();
      return blockingLoops((await recognize(threadId, true)).recognition).length > 0;
    },
    verifyPredecessor: async (threadId, predecessorThreadId, predecessorConfigPath) => {
      try {
        const cur = await bb.sdk.threads.get({ threadId, signal: AbortSignal.timeout(10_000) });
        if (cur.sourceThreadId === predecessorThreadId) return true;
      } catch { }
      try {
        const target = await resolveTarget(threadId);
        const { bin, paths } = await configured();
        const savedRecs = await records();
        const ownRec = savedRecs.find(r => r.threadId === threadId);
        const ownStatusTarget = ownRec ?? await (async () => {
          attachScans.clear();
          const matched = await discoverAttachable(threadId);
          if (!matched) return undefined;
          const snapRes = await host.call("attachment", { bin, target, registryId: matched.registryId }, { hostId: target.hostId, signal: AbortSignal.timeout(15_000) });
          const cfg = snapRes.snapshot?.entry.configPath;
          return cfg ? { ...target, id: "verify-own", loop: matched.loop, configPath: cfg } : undefined;
        })();
        if (ownStatusTarget) {
          const ownSt = await hostCommand(bin, ownStatusTarget, "status");
          const parsedOwn = ownSt.code === 0 ? successionStatusShape.safeParse(ownSt.data) : undefined;
          if (parsedOwn?.success && parsedOwn.data.continuedFrom?.thread === predecessorThreadId && !parsedOwn.data.continuedFrom.cancelledAt) {
            return true;
          }
        }
        if (predecessorConfigPath) {
          const sameHostRecs = savedRecs.filter(r => r.hostId === target.hostId);
          const extraPaths = continuationPaths(sameHostRecs, paths);
          const res = await host.call("continuationCandidates", { bin, target, extraPaths, configPath: predecessorConfigPath }, { hostId: target.hostId, signal: AbortSignal.timeout(15_000) });
          if (res.candidates.some(c => c.configPath === predecessorConfigPath && c.threadId === predecessorThreadId && c.successorThread === threadId)) {
            return true;
          }
          const knownPred = res.candidates.some(c => c.configPath === predecessorConfigPath)
            || (res.movedThreads ?? []).includes(predecessorThreadId)
            || extraPaths.includes(predecessorConfigPath);
          if (knownPred) {
            const predSt = await hostCommand(bin, { ...target, id: "verify-pred", loop: "predecessor", configPath: predecessorConfigPath }, "status");
            const parsedPred = predSt.code === 0 ? successionStatusShape.safeParse(predSt.data) : undefined;
            if (parsedPred?.success && parsedPred.data.primaryAgent?.bbThread === predecessorThreadId) {
              const stThread = parsedPred.data.successorThread;
              if (stThread?.thread === threadId && !stThread.superseded && !stThread.unavailable) return true;
              if (parsedPred.data.archived?.continuedIn?.thread === threadId) return true;
            }
          }
        }
      } catch { }
      return false;
    },
    threadInfo: async threadId => {
      const t = await bb.sdk.threads.get({ threadId, signal: AbortSignal.timeout(10_000) });
      return {
        id: t.id,
        title: t.title,
        titleFallback: t.titleFallback,
        parentThreadId: t.parentThreadId,
        environmentId: t.environmentId,
        archivedAt: t.archivedAt,
        deletedAt: t.deletedAt,
      };
    },
    renameThread: async (threadId, title) => {
      await bb.sdk.threads.update({ threadId, title });
    },
    archiveThread: async threadId => {
      await bb.sdk.threads.archive({ threadId });
    },
    directChildren: async parentThreadId => {
      const [activeList, archivedList] = await Promise.all([
        bb.sdk.threads.list({ parentThreadId, archived: false, includeHidden: true, limit: CHILD_LIST_LIMIT, signal: AbortSignal.timeout(15_000) }),
        bb.sdk.threads.list({ parentThreadId, archived: true, includeHidden: true, limit: CHILD_LIST_LIMIT, signal: AbortSignal.timeout(15_000) }),
      ]);
      const extract = (list: unknown) => (Array.isArray(list) ? list : (list as { threads?: unknown[] }).threads ?? []) as Array<Record<string, unknown>>;
      const activeRaw = extract(activeList);
      const archivedRaw = extract(archivedList);
      const seen = new Set<string>();
      const mapped = [];
      for (const t of [...activeRaw, ...archivedRaw]) {
        const id = String(t.id ?? "");
        if (!id || seen.has(id)) continue;
        seen.add(id);
        mapped.push({
          id,
          title: typeof t.title === "string" ? t.title : null,
          titleFallback: typeof t.titleFallback === "string" ? t.titleFallback : null,
          parentThreadId: typeof t.parentThreadId === "string" ? t.parentThreadId : null,
          environmentId: typeof t.environmentId === "string" ? t.environmentId : null,
          archivedAt: typeof t.archivedAt === "string" || typeof t.archivedAt === "number" ? t.archivedAt : null,
          deletedAt: typeof t.deletedAt === "string" || typeof t.deletedAt === "number" ? t.deletedAt : null,
        });
      }
      return {
        children: mapped,
        truncated: activeRaw.length >= CHILD_LIST_LIMIT || archivedRaw.length >= CHILD_LIST_LIMIT || mapped.length >= CHILD_LIST_LIMIT,
      };
    },
    environment: async environmentId => {
      const e = await bb.sdk.environments.get({ environmentId, signal: AbortSignal.timeout(10_000) });
      return { id: e.id, hostId: e.hostId, status: e.status, isGitRepo: e.isGitRepo, path: e.path };
    },
    checkWorktrees: async (hostId, paths) => {
      const res = await host.call("checkWorktrees", { paths }, { hostId, signal: AbortSignal.timeout(20_000) });
      return res.results;
    },
  });
  registerHandoffSession = handoffWorkflow.registerLatchedHandoff;
  const agentAdd = createAgentAdd({
    allowed: async () => (await settings.get()).agentAdd === true,
    thread: async threadId => {
      const t = await bb.sdk.threads.get({ threadId, signal: AbortSignal.timeout(10_000) });
      return { projectId: t.projectId, parentThreadId: t.parentThreadId ?? null, archived: t.archivedAt !== null || t.deletedAt !== null };
    },
    listed: async threadId => {
      const r = await allLoops(threadId);
      return { loops: r.loops.map(l => ({ loop: l.loop, ...(l.displayName ? { displayName: l.displayName } : {}), controlState: l.controlState })), errors: r.errors.length };
    },
    recognize: threadId => recognize(threadId, true),
    project: async threadId => (await resolveTarget(threadId)).project,
    setup: (input, bounds) => setupCall(input, bounds),
    verify: async threadId => {
      const { bin } = await configured();
      const record = (await records()).find(r => r.threadId === threadId);
      if (!record) return { daemon: "unavailable", controlState: "unavailable", onCard: false };
      const st = await hostCommand(bin, record, "status");
      const parsed = st.code === 0 ? statusSchema.safeParse(st.data) : undefined;
      const onCard = (await allLoops(threadId)).loops.some(l => l.managedId === record.id);
      return { daemon: parsed?.success ? parsed.data.daemon?.state ?? "unavailable" : "unavailable", controlState: parsed?.success ? parsed.data.controlState : "unavailable", onCard };
    },
    id: () => randomUUID(),
  });
  agentAddCall = (ctx, params) => agentAdd.call(ctx, params);
  bb.onDispose(() => { attachScans.clear(); localLoopThreads.clear(); wakeHints.dispose(); setup.dispose(); transfer.dispose(); attachment.dispose(); newThread.dispose(); handoffWorkflow.dispose(); });
  bb.rpc.register(rpcContract, {
    attachment: input => input.action === "list" ? attachment.call(input) : serialize(() => attachment.call(input)),
    transfer: input => input.action === "list" ? transfer.call(input) : serialize(() => transfer.call(input)),
    setup: input => setupCall(input),
    handoffWorkflow: input => serialize(() => handoffWorkflow.call(input)),
    newThread: input => newThread.call(input),
    forThread: ({ threadId }) => forThreadLoops(threadId),
    discoverAttachable: async ({ threadId }) => {
      const { attachable, recognition } = await recognize(threadId);
      return { ...(attachable ? { attachable } : {}), recognition };
    },
    lineage: ({ threadId }) => walkLineage(
      threadId,
      async id => (await bb.sdk.threads.get({ threadId: id, signal: AbortSignal.timeout(10_000) })).parentThreadId ?? null,
      async id => (await allLoops(id)).loops[0]?.loop,
    ),
    predecessor: ({ threadId }) => setup.predecessor(threadId),
    control: ({ configPath, action, managedId, expectedThreadId }) => action === "resume" ? serialize(() => control(configPath, action, managedId, expectedThreadId)) : control(configPath, action, managedId, expectedThreadId),
    startChecks: ({ configPath, managedId, expectedThreadId }) => serialize(() => startChecks(configPath, managedId, expectedThreadId)),
  });

  const freeSlots = async (name: string | undefined) => {
    const saved = await records();
    const checked = saved.filter(r => name === undefined || r.loop === name);
    if (name !== undefined && checked.length === 0) return { exitCode: 1, stderr: `No saved setup named ${name}` };
    const moving = await intents();
    const results = await Promise.all(checked.map(async record => {
      if (moving.some(i => i.record.id === record.id)) return { record, outcome: "kept: a move is pending" };
      try {
        const { directory } = await host.call("setupDirectory", { record }, { hostId: record.hostId, signal: AbortSignal.timeout(10_000) });
        return { record, outcome: directory === "absent" ? "freed" : directory === "present" ? "kept: its directory exists" : "kept: could not tell whether its directory exists" };
      } catch {
        return { record, outcome: "kept: its host could not be asked" };
      }
    }));
    const gone = new Map(results.filter(r => r.outcome === "freed").map(r => [r.record.id, JSON.stringify(r.record)]));
    let left = saved.length;
    if (gone.size > 0) {
      const now = await records();
      const kept = now.filter(r => gone.get(r.id) !== JSON.stringify(r));
      for (const r of results) if (r.outcome === "freed" && !now.some(n => n.id === r.record.id && gone.get(n.id) === JSON.stringify(n))) r.outcome = "kept: it changed while being checked";
      if (kept.length !== now.length) { await saveRecords(kept); publishChanged(); }
      left = kept.length;
    }
    const freed = results.filter(r => r.outcome === "freed").length;
    const lines = results.map(r => `${r.record.loop}\t${r.outcome}`);
    return { exitCode: 0, stdout: `${lines.join("\n")}${lines.length ? "\n" : ""}Freed ${freed} of ${results.length} checked; ${left} of ${MAX_SETUPS} setup slots in use. Nothing was deleted.\n` };
  };

  bb.cli.register({
    name: "looptender",
    summary: "Show and control the looptender loops this plugin is configured for",
    commands: [
      { name: "shared-paths", summary: "Explicit saved-host bounded tracked-path intersection counts", usage: "bb looptender shared-paths --record <id> --host <id> --json --describe | --describe-token <token> --sources <digest> --base <index:oid> [--identifiers]" },
      { name: "continuity", summary: "Advisory project-work enrollment, checks and exact receipt reconciliation", usage: "bb looptender continuity <attach|status|check|detach|attempt-status|reconcile> …" },
      { name: "usage-events", summary: "Bounded exact-thread structured usage metadata for configured collectors", usage: "bb looptender usage-events <thread> <latest|after-seq>" },
      { name: "status", summary: "List configured loops with their control state and target", usage: "bb looptender status" },
      { name: "pause", summary: "Pause a loop by name", usage: "bb looptender pause <loop>" },
      { name: "resume", summary: "Refused: says where a person resumes the loop", usage: "bb looptender resume <loop>" },
      { name: "stop", summary: "Stop a loop's running session by name", usage: "bb looptender stop <loop>" },
      { name: "complete", summary: "Ask for the loop that runs in this thread to be marked complete; its supervisor decides at its next check", usage: "bb looptender complete [--note TEXT]" },
      { name: "await-user", summary: "Ask for the loop that runs in this thread to be held for a person; its supervisor decides at its next check", usage: "bb looptender await-user [--note TEXT]" },
      { name: "free-slots", summary: "Free the setup slots of saved loops whose directory is gone from their host; deletes nothing", usage: "bb looptender free-slots [<loop>]" },
    ],
    async run(argv, ctx) {
      const [command, name, ...rest] = argv;
      if (command === "shared-paths") return sharedPathsCLI({
        sdk: bb.sdk,
        records: async () => await bb.storage.kv.get("setups.v1") ?? [],
        executable: async () => configuredProgram(await settings.get()),
        call: (mode, request, options) => {
          if (mode === "describe") return host.call("sharedPathsDescribe", sharedPathsDescribeRequest.parse(request), options);
          if (mode === "validate") return host.call("sharedPathsValidate", sharedPathsValidateRequest.parse(request), options);
          return host.call("sharedPathsCollect", sharedPathsCollectRequest.parse(request), options);
        },
      }, argv.slice(1));
      if (command === "continuity") return continuity.cli(argv.slice(1));
      if (command === "usage-events") return usageEvents(bb.sdk, argv.slice(1));
      const declaration = declarationSchema.safeParse(command);
      if (declaration.success) return threadRequest(declaration.data, argv.slice(1), ctx?.threadId, ctx?.signal);
      if (command === "status" && name === undefined) {
        const { loops, errors, stalePaths } = await allLoops(null);
        const lines = loops.map((l) => `${l.loop}\t${recordsUnreadable(l.details) ? "records unreadable" : listingState(l.controlState, l.details, true)}\treference=${l.referenceSource ?? "unavailable"}\ttarget=${l.target}\tlast=${lastLabel(l.lastState, l.details)}${l.details?.schedule?.overdue ? "\tschedule=overdue" : ""}${l.details?.disk ? `\tdisk=${l.details.disk.level}` : ""}${limitWaitListingTag(l.details)}${requestListingTags(l.details)}${l.note ? `\t(${shortNote(l.note)})` : ""}`);
        let notShown = "";
        const extraLines: string[] = [];
        try {
          const { bin } = await configured();
          const listed = await run(bin, ["registry", "list", "--json"]);
          const parsed = z.object({ entries: z.array(z.object({ id: z.string(), loop: z.string() })).max(1024) }).safeParse(JSON.parse(listed.stdout));
          if (listed.code === 0 && parsed.success) {
            const have = new Set(loops.map(l => l.loop));
            const missing = parsed.data.entries.filter(e => !have.has(e.loop)).slice(0, 64);
            const unread: string[] = [];
            const clientShape = z.object({ registrationId: z.string(), snapshot: z.object({ loop: z.string(), controlState: z.string().optional() }).passthrough() }).passthrough();
            let cursor = 0;
            const rows = new Map<string, string>();
            await Promise.all(Array.from({ length: Math.min(4, missing.length) }, async () => {
              for (let e = missing[cursor++]; e; e = missing[cursor++]) {
                const entry = e;
                try {
                  const r = await run(bin, ["client", "status", "--id", entry.id, "--offline", "--json"]);
                  const c = clientShape.safeParse(JSON.parse(r.stdout));
                  if (c.success && c.data.registrationId === entry.id && c.data.snapshot.loop === entry.loop) rows.set(entry.id, registeredRow(entry.loop, c.data.snapshot.controlState));
                  else unread.push(entry.loop);
                } catch { unread.push(entry.loop); }
              }
            }));
            for (const e of missing) { const row = rows.get(e.id); if (row) extraLines.push(row); }
            notShown = notShownLine(unread, []);
          }
        } catch { }
        let running: string | null = null;
        try {
          const { bin } = await configured();
          const v = await run(bin, ["version"]);
          if (v.code === 0 && isBuildLabel(v.stdout.trim())) running = v.stdout.trim();
        } catch { }
        const built = pluginBuildLine(BUILD_LABEL, running);
        const stderrLines = [...errors, ...(stalePaths.length ? [staleConfigsCliWarning(stalePaths.length)] : [])];
        return { exitCode: errors.length > 0 ? 1 : 0, stdout: `${[...lines, ...extraLines].join("\n")}\n${notShown ? `${notShown}\n` : ""}${built}\nReferences: plugin settings, saved host references, and registered loops that are not attached (reference=registry). This is not a complete process inventory.\n`, stderr: stderrLines.join("\n") };
      }
      if (command === "free-slots") {
        if (rest.length > 0) return { exitCode: 2, stderr: "Usage: bb looptender free-slots [<loop>]" };
        return serialize(() => freeSlots(name));
      }
      const parsed = actionSchema.safeParse(command);
      if (!parsed.success || !name || rest.length > 0) return { exitCode: 2, stderr: "Usage: bb looptender status | pause <loop> | resume <loop> | stop <loop> | complete [--note TEXT] | await-user [--note TEXT] | free-slots [<loop>]" };
      const { loops, errors, stalePaths } = await allLoops(null);
      if (errors.length) return { exitCode: 1, stderr: "Loop references are incomplete; cannot resolve a unique loop name. Use the CLI on its host with an explicit configuration." };
      const staleWarning = stalePaths.length ? staleConfigsCliWarning(stalePaths.length) : "";
      const matches = loops.filter((l) => l.loop === name);
      if (matches.length > 1) return { exitCode: 1, stderr: [staleWarning, "That loop name is ambiguous across hosts/configs; use the thread's controls or the CLI on its host."].filter(Boolean).join("\n") };
      const loop = matches[0];
      if (!loop) return { exitCode: 1, stderr: [staleWarning, `No configured loop named ${name}`].filter(Boolean).join("\n") };
      const result = await (parsed.data === "resume" ? serialize(() => control(loop.configPath, parsed.data, loop.managedId, loop.managedThreadId)) : control(loop.configPath, parsed.data, loop.managedId, loop.managedThreadId));
      return { exitCode: result.ok ? 0 : 1, stdout: `${result.message}\n`, ...(staleWarning ? { stderr: `${staleWarning}\n` } : {}) };
    },
  });
  void readLoopThreads();
}
