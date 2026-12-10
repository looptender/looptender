import { spawnSync } from "node:child_process";
import { writeFile } from "node:fs/promises";

export async function writeStandIn(path: string, body: string): Promise<void> {
  await writeFile(path, body, { mode: 0o700 });
  warmUp(path, ["version"]);
}

export function warmUp(path: string, args: string[] = []): void {
  for (let attempt = 0; attempt < 6; attempt++) {
    const r = spawnSync(path, args, { stdio: "ignore", timeout: 120_000 });
    if (!r.error && r.signal === null) return;
  }
}
