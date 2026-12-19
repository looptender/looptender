import { createHash, randomUUID } from "node:crypto";
import { WAKE_HINT_EVENT_ID_PATTERN, type WakeHintEvent } from "./wake-hint-contract.ts";
import { WAKE_HINT_TIMEOUT_MS } from "./wake-hint-host.ts";

export type WakeHintTarget =
  | { kind: "host"; hostId: string; configPath: string }
  | { kind: "local"; configPath: string };

export type WakeHintForwarderDeps = {
  resolveTargets: (threadId: string) => Promise<WakeHintTarget[]>;
  sendHost: (hostId: string, configPath: string, eventId: string, signal: AbortSignal) => Promise<void>;
  sendLocal: (configPath: string, eventId: string, signal: AbortSignal) => Promise<void>;
  nonce?: () => string;
  timeoutMs?: number;
};

export function makeWakeHintEventId(event: WakeHintEvent, threadId: string, nonce: string): string {
  const digest = createHash("sha256").update(`${event}\0${threadId}\0${nonce}`).digest("hex").slice(0, 16);
  const id = `bb:${event}:${digest}`;
  if (!WAKE_HINT_EVENT_ID_PATTERN.test(id)) throw new Error("invalid wake hint event id");
  return id;
}

export function createWakeHintForwarder(deps: WakeHintForwarderDeps) {
  const nonce = deps.nonce ?? randomUUID;
  const timeoutMs = deps.timeoutMs ?? WAKE_HINT_TIMEOUT_MS;
  const resolvingThreads = new Set<string>();
  const inFlightConfigs = new Set<string>();
  const activeControllers = new Set<AbortController>();
  let disposed = false;

  const sendOne = async (target: WakeHintTarget, eventId: string) => {
    if (disposed || inFlightConfigs.has(target.configPath)) return;
    inFlightConfigs.add(target.configPath);
    const controller = new AbortController();
    activeControllers.add(controller);
    const timer = setTimeout(() => controller.abort(), timeoutMs);
    try {
      if (target.kind === "host") {
        await deps.sendHost(target.hostId, target.configPath, eventId, controller.signal);
      } else {
        await deps.sendLocal(target.configPath, eventId, controller.signal);
      }
    } catch {
    } finally {
      clearTimeout(timer);
      activeControllers.delete(controller);
      inFlightConfigs.delete(target.configPath);
    }
  };

  return {
    async notify(event: WakeHintEvent, threadId: string): Promise<void> {
      if (disposed || !threadId || threadId.length > 200 || resolvingThreads.has(threadId)) return;
      resolvingThreads.add(threadId);
      let targets: WakeHintTarget[] = [];
      try {
        targets = await deps.resolveTargets(threadId);
      } catch {
        return;
      } finally {
        resolvingThreads.delete(threadId);
      }
      if (disposed || targets.length === 0) return;
      const eventId = makeWakeHintEventId(event, threadId, nonce());
      await Promise.all(targets.map(target => sendOne(target, eventId)));
    },
    dispose() {
      disposed = true;
      for (const controller of activeControllers) controller.abort();
      activeControllers.clear();
      inFlightConfigs.clear();
      resolvingThreads.clear();
    },
  };
}
