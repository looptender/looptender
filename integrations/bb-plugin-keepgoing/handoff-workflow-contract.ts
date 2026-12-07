import { z } from "zod";
import { appFormSchema } from "./app-form.ts";
import { cleanDisplayName, type ContinuationCandidate, type SetupPlan } from "./setup-contract.ts";

const threadIdSchema = z.string().regex(/^thr_[A-Za-z0-9_-]{1,128}$/);
const shortText = z.string().min(1).max(200);
const configPathText = z.string().min(1).max(4096);

export const handoffStepIdSchema = z.enum([
  "rename_new",
  "latch_looptender",
  "continuity_summary",
  "rename_old",
  "archive_old",
]);
export type HandoffStepId = z.infer<typeof handoffStepIdSchema>;

export const handoffStepStatusSchema = z.enum([
  "pending",
  "running",
  "awaiting_approval",
  "done",
  "blocked",
  "skipped",
]);
export type HandoffStepStatus = z.infer<typeof handoffStepStatusSchema>;

export const dirtyChildWorktreeSchema = z.object({
  threadId: threadIdSchema,
  title: z.string().max(120).optional(),
  changedFiles: z.number().int().positive().max(10_000),
});
export type DirtyChildWorktree = z.infer<typeof dirtyChildWorktreeSchema>;

export const worktreeCheckResultSchema = z.object({
  verdict: z.enum(["clean", "dirty", "unverified"]),
  checkedWorktrees: z.number().int().nonnegative().max(64),
  dirtyChildren: z.array(dirtyChildWorktreeSchema).max(32),
  reason: z.string().max(240).optional(),
});
export type WorktreeCheckResult = z.infer<typeof worktreeCheckResultSchema>;

export const worktreeHostInput = z.object({
  paths: z.array(configPathText).min(1).max(64),
});
export const worktreeHostResult = z.object({
  results: z.array(z.object({
    path: configPathText,
    status: z.enum(["clean", "dirty", "unverified"]),
    changedFiles: z.number().int().nonnegative().max(10_000),
  })).max(64),
});

export const handoffWorkflowInput = z.discriminatedUnion("action", [
  z.object({
    action: z.literal("renameNew"),
    threadId: threadIdSchema,
    title: shortText,
    appForm: appFormSchema.optional(),
  }),
  z.object({
    action: z.literal("checkPredecessorWorktrees"),
    threadId: threadIdSchema,
    predecessorThreadId: threadIdSchema,
    predecessorConfigPath: configPathText.optional(),
    appForm: appFormSchema.optional(),
  }),
  z.object({
    action: z.literal("renameOldRetired"),
    threadId: threadIdSchema,
    predecessorThreadId: threadIdSchema,
    predecessorConfigPath: configPathText.optional(),
    fallbackTitle: z.string().max(160).optional(),
    appForm: appFormSchema.optional(),
  }),
  z.object({
    action: z.literal("archiveOld"),
    threadId: threadIdSchema,
    predecessorThreadId: threadIdSchema,
    predecessorConfigPath: configPathText.optional(),
    appForm: appFormSchema.optional(),
  }),
]);
export type HandoffWorkflowInput = z.infer<typeof handoffWorkflowInput>;

export const handoffWorkflowResult = z.object({
  ok: z.boolean(),
  message: z.string().max(600),
  renamedTitle: z.string().max(200).optional(),
  alreadyRetired: z.boolean().optional(),
  archived: z.boolean().optional(),
  worktreeCheck: worktreeCheckResultSchema.optional(),
});
export type HandoffWorkflowResult = z.infer<typeof handoffWorkflowResult>;

const GENERIC_OR_CONTINUE_TITLE = /^(?:continue from\b|new thread$|untitled$)/i;
const RETIRED_SUFFIX = /\s*\(retired\)\s*$/i;

export function shouldDefaultRenameNew(currentTitle: string | null | undefined, targetTitle: string | null | undefined): boolean {
  const target = cleanDisplayName(targetTitle);
  if (!target) return false;
  const current = cleanDisplayName(currentTitle);
  if (!current) return true;
  return GENERIC_OR_CONTINUE_TITLE.test(current);
}

export function retiredThreadTitle(
  currentTitle: string | null | undefined,
  fallbackName: string,
): { title: string; alreadyRetired: boolean } {
  const base = cleanDisplayName(currentTitle) || cleanDisplayName(fallbackName) || "Previous thread";
  if (RETIRED_SUFFIX.test(base)) {
    return { title: base, alreadyRetired: true };
  }
  const suffix = " (retired)";
  const trimmed = [...base].slice(0, 200 - suffix.length).join("").trim();
  return { title: `${trimmed || "Previous thread"}${suffix}`, alreadyRetired: false };
}

export interface ContinuityPointerItem {
  label: string;
  detail: string;
}

export function continuityPointersSummary(
  plan: SetupPlan | undefined,
  candidate: ContinuationCandidate | undefined,
  options: { decisionsOn: boolean; carryOver: boolean },
): ContinuityPointerItem[] {
  const items: ContinuityPointerItem[] = [];
  if (plan?.decisionsRecord) {
    const dr = plan.decisionsRecord;
    items.push({
      label: "Decisions record",
      detail: dr.source === "inherited"
        ? `Carried over from ${dr.from ?? candidate?.displayName ?? candidate?.loop ?? "earlier loop"} (pointer only; looptender never opens it).`
        : dr.source === "created"
          ? "New empty decisions record selected in Options (pointer only; looptender never opens it)."
          : "Named decisions record selected in Options (pointer only; looptender never opens it).",
    });
  } else if (options.decisionsOn) {
    items.push({
      label: "Decisions record",
      detail: "Custom decisions record selected in Options (verified at preview; looptender never opens it).",
    });
  } else if (!options.carryOver) {
    items.push({
      label: "Decisions record",
      detail: "Declined carry-over in Options.",
    });
  } else if (candidate?.hasDecisionsRecord) {
    items.push({
      label: "Decisions record",
      detail: "Present on earlier loop — will be carried over automatically (pointer only; looptender never opens it).",
    });
  } else {
    items.push({
      label: "Decisions record",
      detail: "None recorded on earlier loop (you can name or create one in Options).",
    });
  }

  if (plan?.memoryBinding === "declared" || candidate?.hasMemoryBinding) {
    items.push({
      label: "Project work register (loop.memory)",
      detail: plan?.memoryBinding === "declared"
        ? "Declared on this loop (pointer only; looptender never reads prose)."
        : "Declared on earlier loop — carried over automatically on succession (pointer only; looptender never reads prose).",
    });
  }

  if (plan?.hasMemoryDir || candidate?.hasMemoryDir) {
    items.push({
      label: "Project memory directory",
      detail: "Bound on earlier loop — carried over as a stat-only pointer (looptender never opens files inside it).",
    });
  }

  return items;
}
