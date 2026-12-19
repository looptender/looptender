import { z } from "zod";

export const WAKE_HINT_EVENTS = [
  "turn.failed",
  "thread.failed",
  "thread.idle",
  "interaction.pending",
] as const;

export type WakeHintEvent = (typeof WAKE_HINT_EVENTS)[number];

export const WAKE_HINT_EVENT_ID_PATTERN = /^[A-Za-z0-9._:-]{1,64}$/;

export const wakeHintHostInput = z.object({
  bin: z.string().min(1).max(4096),
  configPath: z.string().min(1).max(4096),
  eventId: z.string().regex(WAKE_HINT_EVENT_ID_PATTERN).optional(),
});

export const wakeHintVerdictSchema = z.enum([
  "run",
  "coalesced",
  "rate_limited",
  "duplicate",
  "expired",
]);

export const wakeHintHostOutput = z.object({
  ok: z.boolean(),
  verdict: wakeHintVerdictSchema.optional(),
  unsupported: z.literal(true).optional(),
});

export type WakeHintHostInput = z.infer<typeof wakeHintHostInput>;
export type WakeHintHostOutput = z.infer<typeof wakeHintHostOutput>;
