import json
import os
import pathlib
import stat
import subprocess
import sys
import tempfile
import unittest

HERE = pathlib.Path(__file__).resolve().parent

FAKE_LOOPTENDER = r'''#!/usr/bin/env python3
import json, os, pathlib, sys
log = pathlib.Path(os.environ["STANDIN_LOG"])
args = sys.argv[1:]
with log.open("a") as f:
    f.write(json.dumps({"args": args, "home": os.environ.get("HOME", ""), "claude": os.environ.get("CLAUDE_CONFIG_DIR", "")}) + "\n")
state = log.with_suffix(".state")
n = int(state.read_text()) if state.exists() else 0
if args[0] == "init":
    d = pathlib.Path(args[args.index("--directory") + 1]); d.mkdir(parents=True); (d / "looptender.yaml").write_text("loop: {}\n")
elif args[0] == "tick" and "--dry-run" in args:
    n += 1; state.write_text(str(n))
    idle = os.environ.get("STANDIN_IDLE_AFTER")
    print(json.dumps({"action": "wake" if idle and n % int(idle) == 0 else "none"}))
elif args[0] == "tick":
    print(json.dumps({"action": "wake"}))
elif args[:3] == ["cortex", "import", "review"] and "--json" in args:
    print(os.environ["STANDIN_REVIEW"])
'''

FAKE_CLAUDE = r'''#!/usr/bin/env python3
import json, sys
prompt = sys.stdin.read()
answer = "Releases go out on Thursday." if "Project memory" in prompt and "thursday-note" in open(prompt.split(" is in ")[1].split(".")[0] + "/MEMORY.md").read() else "Releases go out on Tuesday."
print(json.dumps({"type": "result", "subtype": "success", "is_error": False, "session_id": "00000000-0000-4000-8000-000000000001", "result": answer}))
'''

KEY = json.loads((HERE / "fixtures" / "key.json").read_text())["short"]


def review_doc():
    it = next(i for i in KEY["items"] if i["id"] == "release-day-thursday")
    rec = {"id": it["id"], "kind": it["kind"], "claim": it["claim"], "status": "active"}
    return {"runId": "20300104T090000Z", "check": {"findings": [{"name": "a.md", "status": "ok"}]}, "records": {"a.md": "```cortex-record\n" + json.dumps(rec) + "\n```\n"}}


def executable(path, body):
    path.write_text(body)
    path.chmod(path.stat().st_mode | stat.S_IXUSR)
    return path


class ReplayTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = pathlib.Path(self.tmp.name).resolve()
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.lt = executable(self.bin / "looptender", FAKE_LOOPTENDER)
        executable(self.bin / "claude", FAKE_CLAUDE)
        self.log = self.root / "standin.jsonl"
        self.config = self.root / "claude-config"
        self.config.mkdir()

    def tearDown(self):
        self.tmp.cleanup()

    def replay(self, *args, idle_after="3"):
        env = dict(os.environ, STANDIN_LOG=str(self.log), STANDIN_REVIEW=json.dumps(review_doc()), STANDIN_IDLE_AFTER=idle_after)
        return subprocess.run([sys.executable, "-B", str(HERE / "replay.py"), *args], capture_output=True, text=True, env=env)

    def calls(self):
        return [json.loads(l) for l in self.log.read_text().splitlines()]

    def test_import_session_runs_the_steps_in_order_and_scores_the_harness_review(self):
        out = self.root / "run-short"
        p = self.replay("import", "short", "--out", str(out), "--looptender", str(self.lt), "--claude-config-dir", str(self.config), "--pause", "0")
        self.assertEqual(p.returncode, 0, p.stderr)
        steps = [c["args"][0] if c["args"][0] != "cortex" else " ".join(c["args"][:3]) for c in self.calls()]
        dedup = [s for i, s in enumerate(steps) if i == 0 or s != steps[i - 1]]
        self.assertEqual(dedup, ["init", "enable", "tick", "cortex import --yes", "tick", "disable", "cortex import review"])
        first_real = next(i for i, c in enumerate(self.calls()) if c["args"][0] == "tick" and "--dry-run" not in c["args"])
        request = next(i for i, c in enumerate(self.calls()) if c["args"][:3] == ["cortex", "import", "--yes"])
        self.assertTrue(any(c["args"][0] == "tick" and "--dry-run" in c["args"] for c in self.calls()[first_real:request]), "the request was made before the first turn finished")
        for c in self.calls():
            self.assertEqual(c["home"], str(out / "home"))
            self.assertEqual(c["claude"], str(self.config))
        init = self.calls()[0]["args"]
        self.assertIn("--no-idle-spacing", init)
        self.assertTrue((out / "task.md").read_text().startswith("The person and you have already had the conversation below."))
        self.assertIn("**Person:**", (out / "task.md").read_text())
        score = json.loads((out / "results" / "score.json").read_text())
        self.assertEqual(score["proposals"], 1)
        self.assertNotIn(".proposals", str(out / "results" / "review.json"))
        self.assertEqual(json.loads(p.stdout)["runId"], "20300104T090000Z")

    def test_a_turn_that_never_finishes_fails_instead_of_requesting(self):
        out = self.root / "run-stuck"
        p = self.replay("import", "short", "--out", str(out), "--looptender", str(self.lt), "--claude-config-dir", str(self.config), "--pause", "0", "--timeout", "0.5", idle_after="")
        self.assertEqual(p.returncode, 1)
        self.assertIn("did not finish its turn", p.stderr)
        self.assertFalse(any(c["args"][:3] == ["cortex", "import", "--yes"] for c in self.calls()))

    def test_an_existing_directory_is_refused(self):
        out = self.root / "taken"
        out.mkdir()
        p = self.replay("import", "short", "--out", str(out), "--looptender", str(self.lt), "--claude-config-dir", str(self.config))
        self.assertEqual(p.returncode, 1)
        self.assertFalse(self.log.exists())

    def test_paired_task_with_and_without_memory(self):
        memory = self.root / "accepted"
        memory.mkdir()
        (memory / "MEMORY.md").write_text("- thursday-note\n")
        with_memory = self.replay("paired", "short-release-notes", "--out", str(self.root / "p1"), "--claude-config-dir", str(self.config), "--claude", str(self.bin / "claude"), "--memory", str(memory))
        empty = self.replay("paired", "short-release-notes", "--out", str(self.root / "p2"), "--claude-config-dir", str(self.config), "--claude", str(self.bin / "claude"))
        self.assertEqual(json.loads(with_memory.stdout)["pass"], True, with_memory.stderr)
        self.assertEqual(json.loads(empty.stdout)["pass"], False, empty.stderr)


if __name__ == "__main__":
    unittest.main()
