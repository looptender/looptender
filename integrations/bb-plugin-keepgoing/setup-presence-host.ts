import { lstat } from "node:fs/promises";
import { dirname, isAbsolute } from "node:path";

export type SetupDirectory = "present" | "absent" | "unknown";

/**
 * Whether a saved setup's loop directory (the directory holding its
 * configuration file) still exists on this host. "absent" only when lstat
 * says the directory does not exist; any other failure, a relative path or a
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
    return { directory: (err as NodeJS.ErrnoException | undefined)?.code === "ENOENT" ? "absent" : "unknown" };
  }
}
