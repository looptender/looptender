import { sharedPathsDescribeRequest, sharedPathsValidateRequest, sharedPathsCollectRequest, sharedPathsDescribeResponse, sharedPathsValidateResponse, sharedPathsCollectResponse } from "./shared-paths-contract.ts";
import { continuityHostInput, continuityHostOutput, continuityHostV2Input, continuityHostV2Output, continuityRequestSchema, continuityAttemptStatusOutput } from "./continuity-registration-contract.ts";
import { taskTextSchema } from "./task-text.ts";
import { publicationSchema } from "./registry-contract.ts";
import { defineRpcContract } from "@get-bb/plugin-sdk";
import { z } from "zod";
import { targetSchema, recordSchema, planSchema, refusalSchema, failureSchema, continuationCandidateSchema, decisionsChoiceSchema, handoffRequestSummarySchema } from "./setup-contract.ts";
import { transferHostInput } from "./transfer-contract.ts";
import { attachHostInput, attachHostResult } from "./attach-contract.ts";
import { worktreeHostInput, worktreeHostResult } from "./handoff-workflow-contract.ts";
import { boundsSchema } from "./new-thread-contract.ts";
import { threadRequestInput, threadRequestAnswer } from "./thread-request-contract.ts";
import { wakeHintHostInput, wakeHintHostOutput } from "./wake-hint-contract.ts";
const text = z.string().min(1).max(4096);
export const hostContract = defineRpcContract({
  sharedPathsDescribe: { input: sharedPathsDescribeRequest, output: sharedPathsDescribeResponse },
  sharedPathsValidate: { input: sharedPathsValidateRequest, output: sharedPathsValidateResponse },
  sharedPathsCollect: { input: sharedPathsCollectRequest, output: sharedPathsCollectResponse },
  continuityCheckV2: { input: continuityHostV2Input, output: continuityHostV2Output },
  continuityAttemptStatus: { input: continuityRequestSchema, output: continuityAttemptStatusOutput },
  continuityCheck: { input: continuityHostInput, output: continuityHostOutput },
  attachment: { input: attachHostInput, output: attachHostResult },
  transfer: { input: transferHostInput, output: z.object({ code: z.number().int(), data: z.unknown(), registration: publicationSchema.optional(), tooOld: z.literal(true).optional() }) },
  init: {
    input: z.object({ bin: text, target: targetSchema, name: text, displayName: z.string().min(1).max(160).optional(), task: taskTextSchema, dryRun: z.boolean(), withGoal: z.boolean().optional(), bounds: boundsSchema.optional(), followStandard: z.literal(true).optional(),
      succeeds: text.optional(),
      succeedsVia: z.literal("bb-plugin-form").optional(),
      noIdleSpacing: z.literal(true).optional(),
      decisionsRecord: decisionsChoiceSchema.optional(),
      repositories: z.array(text).min(1).max(32).optional(),
      takeover: z.union([z.literal("none"), z.literal("detect"), z.object({ provider: z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,63}$/), model: z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$/) })]).optional() }),
    output: z.union([z.object({ plan: planSchema, registration: publicationSchema.optional(), warnings: z.array(z.string()).optional() }), z.object({ refused: refusalSchema }), z.object({ noRoutes: z.literal(true) }), z.object({ failed: failureSchema })]),
  },
  handoffRequest: {
    input: z.union([
      z.object({
        operation: z.literal("create"),
        bin: text,
        target: targetSchema,
        name: text,
        displayName: z.string().min(1).max(160).optional(),
        task: taskTextSchema,
        succeeds: text,
        withGoal: z.boolean().optional(),
        followStandard: z.literal(true).optional(),
        noIdleSpacing: z.literal(true).optional(),
        decisionsRecord: decisionsChoiceSchema.optional(),
        repositories: z.array(text).min(1).max(32).optional(),
        takeover: z.object({ provider: z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,63}$/), model: z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,255}$/) }).optional(),
      }),
      z.object({
        operation: z.literal("status"),
        bin: text,
        target: targetSchema,
        requestId: z.string().regex(/^hreq_[0-9a-f]{32}$/),
      }),
    ]),
    output: z.union([
      z.object({ request: handoffRequestSummarySchema }),
      z.object({ failed: failureSchema }),
    ]),
  },
  continuationCandidates: {
    input: z.object({ bin: text, target: targetSchema, extraPaths: z.array(text).max(128).optional(), configPath: text.optional() }),
    output: z.object({ candidates: z.array(continuationCandidateSchema).max(128), movedThreads: z.array(z.string().max(200)).max(128).optional() }),
  },
  standardRoutes: {
    input: z.object({ bin: text, target: targetSchema }),
    output: z.object({ available: z.boolean() }),
  },
  checkWorktrees: { input: worktreeHostInput, output: worktreeHostResult },
  setupDirectory: {
    input: z.object({ record: recordSchema }),
    output: z.object({ directory: z.enum(["present", "absent", "unknown"]) }),
  },
  command: {
    input: z.object({ bin: text, record: recordSchema, operation: z.enum(["status", "doctor", "start", "startChecks", "pause", "resume", "stop"]), json: z.literal(true).optional() }),
    output: z.object({ code: z.number().int(), data: z.unknown(), registration: publicationSchema.optional(), method: z.enum(["service", "background"]).optional() }),
  },
  threadRequest: { input: threadRequestInput, output: threadRequestAnswer },
  wakeHint: { input: wakeHintHostInput, output: wakeHintHostOutput },
});
