import { lstat } from "node:fs/promises";
import { dirname, isAbsolute } from "node:path";

export type SetupDirectory = "present" | "absent" | "unknown";

export async function setupDirectoryOnHost(configPath: string, stat: (path: string) => Promise<{ isDirectory(): boolean }> = lstat): Promise<{ directory: SetupDirectory }> {
  if (!isAbsolute(configPath)) return { directory: "unknown" };
  const dir = dirname(configPath);
  if (dir === configPath || dir === "/") return { directory: "unknown" };
  try {
    await stat(dir);
    return { directory: "present" };
  } catch (err) {
    if ((err as NodeJS.ErrnoException | undefined)?.code !== "ENOENT") return { directory: "unknown" };
  }
  try {
    await stat(dirname(dir));
    return { directory: "absent" };
  } catch {
    return { directory: "unknown" };
  }
}
