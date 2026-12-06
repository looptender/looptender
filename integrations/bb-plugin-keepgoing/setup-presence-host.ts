import { lstat } from "node:fs/promises";
import { dirname, isAbsolute } from "node:path";

export type SetupDirectory = "present" | "absent" | "unknown";

/**
 * Whether a saved setup's loop directory (the directory holding its
 * configuration file) still exists on this host. "absent" only when lstat
 * says the directory does not exist while its parent does; any other failure, a relative path or a
 * path that is not a directory is "unknown" or "present", never "absent".
 * Reads metadata only; changes nothing.
 */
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
  // Absent only when the directory that would hold it is there: a missing
  // parent can be a volume that is not mounted now, not a loop that is gone.
  try {
    await stat(dirname(dir));
    return { directory: "absent" };
  } catch {
    return { directory: "unknown" };
  }
}
