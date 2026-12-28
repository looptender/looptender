export const NAME_READS_MS = 4_000;
export const NAME_READS_AT_ONCE = 4;

export async function readWithin<T, R>(
  items: readonly T[],
  read: (item: T, signal: AbortSignal) => Promise<R | undefined>,
  options: { deadlineMs?: number; atOnce?: number; signal?: AbortSignal } = {},
): Promise<(R | undefined)[]> {
  const results: (R | undefined)[] = items.map(() => undefined);
  if (!items.length || options.signal?.aborted) return results;
  const stop = new AbortController();
  const onAbort = () => stop.abort();
  options.signal?.addEventListener("abort", onAbort, { once: true });
  let next = 0;
  const worker = async () => {
    while (!stop.signal.aborted) {
      const at = next++;
      if (at >= items.length) return;
      try {
        const value = await read(items[at]!, stop.signal);
        if (!stop.signal.aborted) results[at] = value;
      } catch { }
    }
  };
  let timer: ReturnType<typeof setTimeout> | undefined;
  const deadline = new Promise<void>(resolve => { timer = setTimeout(resolve, options.deadlineMs ?? NAME_READS_MS); });
  const stopped = new Promise<void>(resolve => stop.signal.addEventListener("abort", () => resolve(), { once: true }));
  const pool = Promise.all(Array.from({ length: Math.min(options.atOnce ?? NAME_READS_AT_ONCE, items.length) }, worker));
  await Promise.race([pool, deadline, stopped]);
  const settled = [...results];
  clearTimeout(timer);
  stop.abort();
  options.signal?.removeEventListener("abort", onAbort);
  return settled;
}
