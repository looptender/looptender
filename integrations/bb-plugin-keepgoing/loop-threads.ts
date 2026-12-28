export function createLoopThreads() {
  let saved: { id: string; threadId: string }[] = [], paths: string[] = [];
  const current = new Map<string, string | null>();
  return {
    save(records: readonly { id: string; threadId: string }[]) {
      for (const before of saved) if (records.find(r => r.id === before.id)?.threadId !== before.threadId) current.delete(before.id);
      saved = records.map(({ id, threadId }) => ({ id, threadId }));
    },
    configure(next: readonly string[]) {
      for (const path of paths) if (!next.includes(path)) current.delete(path);
      paths = [...next];
    },
    seen(key: string, threadId: string | undefined) { current.set(key, threadId ?? null); },
    has(threadId: string): boolean {
      return paths.some(path => current.get(path) === threadId)
        || saved.some(r => (current.has(r.id) ? current.get(r.id) : r.threadId) === threadId);
    },
  };
}
