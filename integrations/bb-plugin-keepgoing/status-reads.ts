/** Read-only work pool. A report deadline never releases unsettled physical work. */
export function createStatusReads(concurrency = 4, maxWork = 64, deadlineMs = 8_000) {
  let active = 0, disposed = false;
  const batches = new Set<AbortController>();
  return {
    dispose() { disposed = true; for (const c of batches) c.abort(); },
    async read<T>(discover: (signal: AbortSignal) => Promise<Array<(signal: AbortSignal) => Promise<T | null>>>): Promise<{ values: T[]; unavailable: number }> {
      if (disposed || active >= concurrency) return { values: [], unavailable: 1 };
      const controller = new AbortController(); batches.add(controller);
      const signal = controller.signal;
      let finished = false, unavailable = 0, tasks: Array<(signal: AbortSignal) => Promise<T | null>> = [], cursor = 0, settled = 0;
      const values: Array<T | null | undefined> = [];
      let finish!: () => void;
      const done = new Promise<void>(resolve => { finish = resolve; });
      const stop = () => { if (!finished) { finished = true; finish(); } };
      signal.addEventListener("abort", stop, { once: true });
      const timer = setTimeout(() => controller.abort(), deadlineMs);
      const pump = () => {
        while (!finished && !signal.aborted && cursor < tasks.length && active < concurrency) {
          const index = cursor++; const task = tasks[index]!; active++;
          Promise.resolve().then(() => { signal.throwIfAborted(); return task(signal); }).then(value => {
            if (!finished && value !== null) values[index] = value;
          }, () => { if (!finished) unavailable++; }).finally(() => {
            active--; settled++;
            if (!finished) { if (settled === tasks.length) stop(); else pump(); }
          });
        }
        // Other batches own the physical slots. Refuse rather than queue unbounded work.
        if (!finished && cursor === 0 && active >= concurrency) { unavailable += tasks.length; tasks = []; stop(); }
      };
      active++; // Inventory acquisition also retains a physical permit until settlement.
      Promise.resolve().then(() => { signal.throwIfAborted(); return discover(signal); }).then(found => {
        active--;
        if (finished) return;
        unavailable += Math.max(0, found.length - maxWork); tasks = found.slice(0, maxWork);
        if (!tasks.length) stop(); else pump();
      }, () => { active--; if (!finished) { unavailable++; stop(); } });
      await done;
      clearTimeout(timer); signal.removeEventListener("abort", stop); batches.delete(controller);
      // Discovery can itself fail to settle; unknown inventory is not zero.
      if (signal.aborted) unavailable += Math.max(1, tasks.length - settled);
      return { values: values.filter((v): v is T => v !== undefined && v !== null), unavailable };
    },
  };
}
