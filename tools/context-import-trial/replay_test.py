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
    f.write(json.dumps({"args": args, "home": os.environ.get("HOME", ""), "claude": os.environ.get("CLAUDE_CONFIG_DIR", ""), "env": dict(os.environ)}) + "\n")
state = log.with_suffix(".state")
n = int(state.read_text()) if state.exists() else 0
if args[0] == "init":
    d = pathlib.Path(args[args.index("--directory") + 1]); d.mkdir(parents=True); (d / "looptender.yaml").write_text("loop:\n    adapter: claude\n    claude:\n        cli: claude\n    name: x\n")
    turn = d / "state" / "targets" / "primary"; turn.mkdir(parents=True)
    (turn / "stdout").write_text(json.dumps({"type": "result", "is_error": False, "total_cost_usd": 0.5, "modelUsage": {"example-model": {}}, "permission_denials": [{"tool_name": "Bash", "tool_input": {"command": "private words"}}]}) + "\n")
elif args[0] == "tick" and "--dry-run" in args:
    n += 1; state.write_text(str(n))
    idle = os.environ.get("STANDIN_IDLE_AFTER")
    error = os.environ.get("STANDIN_ERROR")
    print(json.dumps({"state": "error", "errorClass": error, "action": "reprompt"} if error else {"state": "idle", "action": "wake" if idle and n % int(idle) == 0 else "none"}))
elif args[0] == "tick":
    busy = log.with_suffix(".busy")
    if os.environ.get("STANDIN_BUSY") and not busy.exists():
        busy.write_text(""); print(json.dumps({"action": "none", "admission": {"deferred": True}}))
    else:
        print(json.dumps({"action": "wake"}))
elif args[:3] == ["cortex", "import", "review"] and ("--accept" in args or "--accept-remaining" in args):
    name = args[args.index("--accept") + 1] if "--accept" in args else "b.md"
    print(json.dumps({"applied": [], "indexLines": [f"- [note]({name})"]}))
elif args[:3] == ["cortex", "import", "review"] and "--json" in args:
    print(os.environ["STANDIN_REVIEW"])
'''

FAKE_CLAUDE = r'''#!/usr/bin/env python3
import json, os, pathlib, sys
prompt = sys.stdin.read()
pathlib.Path(os.environ["STANDIN_LOG"]).with_suffix(".claude").write_text(json.dumps({"argv": sys.argv[1:], "home": os.environ["HOME"]}))
if os.environ.get("STANDIN_RESULT"):
    print(os.environ["STANDIN_RESULT"]); sys.exit(1)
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

    def replay(self, *args, idle_after="3", review=None, **more):
        env = dict(os.environ, STANDIN_LOG=str(self.log), STANDIN_REVIEW=json.dumps(review or review_doc()), STANDIN_IDLE_AFTER=idle_after, **more)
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

    def import_run(self, name, *args, **more):
        out = self.root / name
        return out, self.replay("import", "short", "--out", str(out), "--looptender", str(self.lt), "--claude-config-dir", str(self.config), "--pause", "0", *args, **more)

    def test_the_route_sets_model_effort_and_the_narrow_permissions(self):
        out, p = self.import_run("run-route", "--claude-home", "/example/home")
        self.assertEqual(p.returncode, 0, p.stderr)
        init = self.calls()[0]["args"]
        self.assertEqual(init[init.index("--model") + 1], "claude-opus-5-6")
        lines = [line.strip() for line in (out / "loop" / "looptender.yaml").read_text().splitlines()]
        self.assertIn("effort: medium", lines)
        self.assertIn("permission_mode: dontAsk", lines)
        self.assertIn('env: {"HOME": "/example/home"}', lines)
        extra = json.loads(next(line for line in lines if line.startswith("extra_args: ")).split(": ", 1)[1])
        self.assertEqual(extra[:6], ["--restricted", "--safe-mode", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands"])
        self.assertEqual(extra[extra.index("--tools") + 1], "Bash,Read,Write,Edit")
        self.assertEqual(extra[extra.index("--add-dir") + 1:], [str(out / "memory")])
        rules = extra[extra.index("--allowedTools") + 1].split(",")
        self.assertIn(f"Edit(/{out}/memory/.proposals/import/**)", rules)
        self.assertEqual([r for r in rules if not r.startswith("Bash(")], [f"Edit(/{out}/memory/.proposals/import/**)"])
        self.assertTrue(all(r.endswith(("cortex import guide *)", "cortex import check *)", "cortex import done *)", "cortex recall *)")) for r in rules[:-1]), rules)

    def test_every_state_location_is_inside_the_run_and_person_markers_are_kept(self):
        out, p = self.import_run("run-env", CLAUDE_EFFORT="max", ANTHROPIC_MODEL="other", BB_THREAD_ID="thr_example", LOOPTENDER_REGISTRY_DIR="/example/real")
        self.assertEqual(p.returncode, 0, p.stderr)
        for call in self.calls():
            env = call["env"]
            for name in ("REGISTRY_DIR", "SESSION_DIR", "ROUTES_FILE", "CORTEX_ROOT"):
                for prefix in ("LOOPTENDER_", "KEEPGOING_"):
                    self.assertTrue(env[prefix + name].startswith(str(out / "places")), name)
            self.assertNotIn("CLAUDE_EFFORT", env)
            self.assertNotIn("ANTHROPIC_MODEL", env)
            self.assertEqual(env["BB_THREAD_ID"], "thr_example")
            self.assertEqual(env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"], "1")

    def test_a_limit_refusal_or_block_stops_and_a_passing_fault_fails(self):
        for kind, code in (("rate_limit", 3), ("refused", 3), ("restricted", 3), ("auth", 3), ("unknown", 3), ("overloaded", 1), ("network", 1)):
            out, p = self.import_run("run-" + kind.replace("_", "-"), STANDIN_ERROR=kind)
            self.assertEqual(p.returncode, code, p.stderr)
            if code == 3:
                self.assertEqual(json.loads(p.stdout), {"stopped": kind})
            self.assertEqual(self.calls()[-1]["args"][:2], ["stop", "--immediately"])
        self.assertFalse(any(c["args"][:3] == ["cortex", "import", "--yes"] for c in self.calls()))

    def test_a_check_deferred_by_load_is_tried_again(self):
        _, p = self.import_run("run-busy", STANDIN_BUSY="1")
        self.assertEqual(p.returncode, 0, p.stderr)

    def test_turn_facts_hold_numbers_and_tool_names_only(self):
        out, p = self.import_run("run-facts")
        text = (out / "results" / "turns.json").read_text()
        self.assertEqual([t["denied"] for t in json.loads(text)], [["Bash"], ["Bash"]])
        self.assertNotIn("private words", text)

    def test_accepting_all_adds_the_proposed_index_lines(self):
        out, _ = self.import_run("run-accept")
        review = dict(review_doc(), acceptDigests={"a.md": "d1"}, acceptRemainingDigest="d2")
        p = self.replay("accept-all", "--out", str(out), "--looptender", str(self.lt), "--claude-config-dir", str(self.config), review=review)
        self.assertEqual(p.returncode, 0, p.stderr)
        self.assertEqual((out / "memory" / "MEMORY.md").read_text().splitlines()[1:], ["- [note](a.md)", "- [note](b.md)"])

    def test_a_paired_run_is_sealed_and_read_only_and_stops_on_a_limit(self):
        args = ("paired", "short-release-notes", "--claude-config-dir", str(self.config), "--claude", str(self.bin / "claude"), "--claude-home", "/example/home")
        p = self.replay(*args, "--out", str(self.root / "p3"))
        self.assertEqual(p.returncode, 0, p.stderr)
        seen = json.loads(self.log.with_suffix(".claude").read_text())
        argv = seen["argv"]
        self.assertEqual(seen["home"], "/example/home")
        self.assertEqual(argv[argv.index("--effort") + 1], "medium")
        self.assertEqual(argv[argv.index("--tools") + 1], "Read,Glob,Grep")
        self.assertEqual(argv[argv.index("--permission-mode") + 1], "dontAsk")
        self.assertNotIn("--allowedTools", argv)
        self.assertIn("--restricted", argv)
        cases = ({"is_error": True, "api_error_status": 429}, 3), ({"is_error": True, "api_error_status": 403}, 3), ({"is_error": False, "stop_reason": "refusal"}, 3), ({"is_error": True}, 3), ({"is_error": True, "api_error_status": 529}, 1)
        for i, (result, code) in enumerate(cases):
            p = self.replay(*args, "--out", str(self.root / f"stop-{i}"), STANDIN_RESULT=json.dumps(dict(result, type="result")))
            self.assertEqual(p.returncode, code, result)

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
