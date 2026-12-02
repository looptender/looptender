import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { fileURLToPath } from "node:url";

test("packaged continuation roster audit preserves every lane through interrupted moves", () => {
  const suite = fileURLToPath(new URL("../../tools/continuation-handoff", import.meta.url));
  const result = spawnSync("python3", ["-B", "-m", "unittest", "discover", "-s", suite, "-p", "test_*.py", "-v"], {
    encoding: "utf8", timeout: 20_000, maxBuffer: 64 * 1024,
    env: { PATH: process.env.PATH, PYTHONDONTWRITEBYTECODE: "1", PYTHONUTF8: "1" },
  });
  assert.ifError(result.error);
  assert.equal(result.status, 0, result.stdout + result.stderr);
});
