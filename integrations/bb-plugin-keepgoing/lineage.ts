export const MAX_ANCESTORS = 32;
export interface Lineage { child: boolean; coveredBy?: { threadId: string; loop: string } }
export async function walkLineage(
  threadId: string,
  parentOf: (id: string) => Promise<string | null>,
  loopOf: (id: string) => Promise<string | undefined>,
): Promise<Lineage> {
  const seen = new Set([threadId]);
  let child = false;
  let id = await parentOf(threadId);
  for (let hops = 0; id && !seen.has(id) && hops < MAX_ANCESTORS; hops++) {
    child = true; seen.add(id);
    const loop = await loopOf(id);
    if (loop) return { child, coveredBy: { threadId: id, loop } };
    id = await parentOf(id);
  }
  return { child };
}

export const LINEAGE_TTL_MS = 3 * 60_000;
export const lineageRetryMs = (failures: number) => Math.min(120_000, 5_000 * 2 ** Math.max(0, failures - 1));
export interface LineageEntry { value?: Lineage & { coveredName?: string }; at: number; failures: number; inflight: boolean; key?: string }
export function lineageDue(e: Pick<LineageEntry, "at" | "failures" | "inflight"> | undefined, now: number): boolean {
  if (!e) return true;
  if (e.inflight) return false;
  return now - e.at >= (e.failures > 0 ? lineageRetryMs(e.failures) : LINEAGE_TTL_MS);
}
