import { z } from "zod";

export const DEFAULT_BOUNDS = { maxSends: 40, noProgressTimeout: "24h" } as const;
export const TIMEOUT_CHOICES = ["2h", "6h", "12h", "24h", "72h"] as const;
export const boundsSchema = z.object({
  maxSends: z.number().int().min(1).max(1000),
  noProgressTimeout: z.enum(TIMEOUT_CHOICES),
});
export type Bounds = z.infer<typeof boundsSchema>;
export const startModeSchema = z.enum(["manual", "automatic"]);
export type StartMode = z.infer<typeof startModeSchema>;

const id = z.string().min(1).max(200);
export const newThreadInput = z.discriminatedUnion("action", [
  z.object({ action: z.literal("check") }),
  z.object({ action: z.literal("arm"), draftKey: id, projectId: id, bounds: boundsSchema, shownMode: startModeSchema }),
  z.object({ action: z.literal("cancel"), intent: id }),
  z.object({ action: z.literal("outcome"), threadId: id }),
]);
export type NewThreadInput = z.infer<typeof newThreadInput>;

export const outcomeSchema = z.object({
  state: z.enum(["none", "waiting", "ready", "failed"]),
  message: z.string().max(1000),
  loop: z.string().max(100).optional(),
  bounds: boundsSchema.optional(),
  cadence: z.string().max(400).optional(),
  configPath: z.string().max(4096).optional(),
  startedAutomatically: z.boolean().optional(),
});
export type Outcome = z.infer<typeof outcomeSchema>;
export const newThreadResult = z.object({
  ok: z.boolean(), message: z.string().max(1000),
  mode: startModeSchema.optional(),
  intent: z.string().max(200).optional(), expiresAt: z.number().optional(),
  outcome: outcomeSchema.optional(),
  setups: z.object({ used: z.number().int().min(0), max: z.number().int().positive() }).optional(),
});
export type NewThreadResult = z.infer<typeof newThreadResult>;

export const markerSchema = z.object({ v: z.literal(1), intent: id }).strict();
export const marker = (intent: string) => ({ v: 1 as const, intent });

const HOURS: Record<(typeof TIMEOUT_CHOICES)[number], number> = { "2h": 2, "6h": 6, "12h": 12, "24h": 24, "72h": 72 };
export const boundsPhrase = (b: Bounds) => `Stops for you after ${b.maxSends} automatic messages, or ${HOURS[b.noProgressTimeout]} hours without progress (a Git change).`;

export function planBounds(limits: { maxSends?: number; noProgressTimeout?: string }): Bounds | null {
  const ms = durationMs(limits.noProgressTimeout ?? "");
  const choice = TIMEOUT_CHOICES.find(c => durationMs(c) === ms);
  if (ms === null || !choice || !Number.isInteger(limits.maxSends)) return null;
  const parsed = boundsSchema.safeParse({ maxSends: limits.maxSends, noProgressTimeout: choice });
  return parsed.success ? parsed.data : null;
}
export const sameBounds = (a: Bounds, b: Bounds) => a.maxSends === b.maxSends && a.noProgressTimeout === b.noProgressTimeout;

export function durationMs(text: string): number | null {
  const m = /^(?:(\d+)h)?(?:(\d+)m)?(?:(\d+)s)?$/.exec(text.trim());
  if (!m || m[0] === "") return null;
  return ((Number(m[1] ?? 0) * 60 + Number(m[2] ?? 0)) * 60 + Number(m[3] ?? 0)) * 1000;
}

export function slug(text: string | null | undefined): string {
  return (text ?? "").normalize("NFKD").replace(/[\u0300-\u036f]/g, "").toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 48).replace(/-+$/, "");
}
export function loopName(projectPath: string, random: string): string {
  const project = slug(projectPath.split(/[\\/]/).filter(Boolean).pop()) || "loop";
  const suffix = random.toLowerCase().replace(/[^a-z0-9]/g, "").slice(0, 4) || "0000";
  return `${project}-${suffix}`;
}
export const stricter = (a: StartMode, b: StartMode): StartMode => (a === "automatic" && b === "automatic" ? "automatic" : "manual");
