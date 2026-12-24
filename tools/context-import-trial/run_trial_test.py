import hashlib
import json
import os
import pathlib
import signal
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest import mock

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import run_trial
from replay_test import executable

KEYS = json.loads((HERE / "fixtures" / "key.json").read_text())

LOOPTENDER = r'''#!/usr/bin/env python3
import json, os, pathlib, sys, time
root = pathlib.Path(__file__).resolve().parent.parent
args = sys.argv[1:]
with (root / "calls").open("a") as f:
    f.write(json.dumps(args) + "\n")
cfg = pathlib.Path(args[args.index("-c") + 1]) if "-c" in args else None
if args[0] == "init":
    d = pathlib.Path(args[args.index("--directory") + 1]); d.mkdir(parents=True)
    (d / "looptender.yaml").write_text("loop:\n    claude:\n        cli: claude\n")
    (d / "fixture").write_text(args[args.index("--name") + 1].removeprefix("trial-"))
    t = d / "state" / "targets" / "primary"; t.mkdir(parents=True)
    (t / "stdout").write_text(json.dumps({"type": "result", "total_cost_usd": 1}))
elif args[0] == "tick" and "--dry-run" in args:
    if (root / "hang").exists():
        print(json.dumps({"state": "active", "action": "none"})); sys.exit()
    fault = root / "fault"
    if fault.exists():
        kind, left = fault.read_text().split()
        fault.unlink() if left == "1" else fault.write_text(f"{kind} {int(left) - 1}")
        print(json.dumps({"state": "error", "errorClass": kind, "action": "reprompt"})); sys.exit()
    print(json.dumps({"state": "idle", "action": "wake"}))
elif args[0] == "tick":
    print(json.dumps({"action": "wake"}))
elif args[:3] == ["cortex", "import", "--yes"] and (root / "not-a-person").exists():
    print("refused: a person's step", file=sys.stderr); sys.exit(1)
elif args[:3] == ["cortex", "import", "review"]:
    if "--accept" in args:
        print(json.dumps({"applied": [], "indexLines": ["- accepted"]})); sys.exit()
    print((root / ("review-" + (cfg.parent / "fixture").read_text())).read_text())
'''

CLAUDE = r'''#!/usr/bin/env python3
import json, os, pathlib, sys
root = pathlib.Path(__file__).resolve().parent.parent
if "--version" in sys.argv:
    print("9.9.9 (Claude Code)"); sys.exit()
if sys.argv[1:3] == ["auth", "status"]:
    (root / "status-home").write_text(os.environ["HOME"])
    print((root / "status").read_text()); sys.exit()
prompt = sys.stdin.read()
memory = pathlib.Path(prompt.split(" is in ")[1].split(". Read")[0]) / "MEMORY.md"
answer = "Thursday, Apache 2.0, I2C" if "accepted" in memory.read_text() else "unknown"
print(json.dumps({"type": "result", "is_error": False, "result": answer}))
'''


def review(name):
    records = {}
    for it in KEYS[name]["items"]:
        if it["visible"]:
            records[it["id"] + ".md"] = "```cortex-record\n" + json.dumps({"id": it["id"], "kind": it["kind"], "claim": it["claim"], "status": "active"}) + "\n```\n"
    return {"runId": "20300104T090000Z", "check": {"findings": [{"name": n, "status": "ok"} for n in records]}, "records": records, "acceptDigests": {n: "d" for n in records}}


@unittest.skipUnless(pathlib.Path(run_trial.SANDBOX).exists(), "the trial runs on macOS")
class RunTrialTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = pathlib.Path(self.tmp.name).resolve()
        for d in ("bin", "account", "home/.claude"):
            (self.root / d).mkdir(parents=True)
        self.lt = executable(self.root / "bin" / "looptender", LOOPTENDER)
        executable(self.root / "bin" / "claude", CLAUDE)
        for f in run_trial.FIXTURES:
            (self.root / f"review-{f}").write_text(json.dumps(review(f)))
        self.status(True)
        self.build = self.root / "build.json"
        self.build.write_text(json.dumps({"looptender": str(self.lt), "sha256": hashlib.sha256(self.lt.read_bytes()).hexdigest(), "commit": "0" * 40, "claudeVersion": "9.9.9"}))
        self.environ = {"HOME": str(self.root / "home"), "PATH": str(self.root / "bin") + os.pathsep + os.environ["PATH"]}
        self.asked, self.said = [], []

    def status(self, signed_in, method="claude.ai"):
        (self.root / "status").write_text(json.dumps({"loggedIn": signed_in, "authMethod": method, "apiProvider": "firstParty", "email": "person@example.com", "orgName": "Example Private Org"}))

    def go(self, answer="y", interactive=True, account=None, **more):
        def ask(text):
            self.asked.append(text)
            return answer
        with mock.patch.dict(os.environ, {**self.environ}):
            return run_trial.main(["run_trial.py", "--account-dir", str(account or self.root / "account"), "--out", str(self.root / "out"), "--build", str(self.build), "--pause", "0"],
                                  environ={**self.environ, **more}, interactive=interactive, ask=ask, say=self.said.append)

    def events(self, kind):
        path = self.root / "out" / "ledger.jsonl"
        return [e for e in map(json.loads, path.read_text().splitlines()) if e["event"] == kind] if path.exists() else []

    def calls(self):
        path = self.root / "calls"
        return [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

    def fault(self, kind, times):
        (self.root / "fault").write_text(f"{kind} {times}")

    def test_refusals_start_nothing_and_ask_nothing(self):
        cases = [({m: "x"}, {}) for m in run_trial.MARKERS] + [({b: "x"}, {}) for b in run_trial.BILLING]
        cases += [({}, {"interactive": False}), ({}, {"account": self.root / "home" / ".claude"}), ({}, {"account": self.root / "missing"})]
        for environ, more in cases:
            self.assertEqual(self.go(**more, **environ), 1, (environ, more))
        self.assertEqual((self.asked, self.calls(), (self.root / "status-home").exists()), ([], [], False))

    def test_a_folder_that_is_not_signed_in_stops_before_the_question(self):
        for signed_in, method in ((False, "none"), (True, "console")):
            self.status(signed_in, method)
            self.assertEqual(self.go(), 1)
        self.assertIn("not signed in", self.said[-1])
        self.assertEqual((self.asked, self.calls()), ([], []))
        self.assertEqual((self.root / "status-home").read_text(), str(self.root / "home"))

    def test_the_guard_keeps_claude_out_of_real_loops_and_memory(self):
        home, out = self.root / "home", self.root / "guarded"
        out.mkdir()
        account = home / ".config" / "looptender" / "accounts" / "example"
        account.mkdir(parents=True)
        tried = [home / place / "note" for place in run_trial.OFF_LIMITS]
        for note in [*tried, account / "note", home / "note"]:
            note.parent.mkdir(parents=True, exist_ok=True)
            note.write_text("kept")
        probe = executable(self.root / "bin" / "probe", '#!/bin/sh\nfor f in "$@"; do cat "$f" >/dev/null 2>&1 && echo read; echo changed > "$f" && echo wrote; done 2>/dev/null\n')
        wrapper = run_trial.guarded_claude(out, probe, account, home)
        blocked = subprocess.run([wrapper, *tried], capture_output=True, text=True)
        self.assertEqual((blocked.stdout, {n.read_text() for n in tried}), ("", {"kept"}))
        open_places = subprocess.run([wrapper, account / "note", home / "note"], capture_output=True, text=True)
        self.assertEqual(open_places.stdout.split(), ["read", "wrote"] * 2)
        self.assertEqual(subprocess.run([probe, *tried], capture_output=True, text=True).stdout.split(), ["read", "wrote"] * len(tried))

    def test_a_changed_build_or_frozen_file_is_refused(self):
        self.lt.write_text(LOOPTENDER + "\n")
        self.assertEqual(self.go(), 1)
        self.assertIn("pinned checksum", self.said[-1])
        with mock.patch.object(run_trial.freeze, "hashes", return_value={}):
            self.assertEqual(self.go(), 1)
        self.assertIn("frozen", self.said[-1])
        self.assertEqual(self.calls(), [])

    def test_the_default_answer_is_no_and_the_question_names_both_person_steps(self):
        self.assertEqual(self.go(answer=""), 0)
        self.assertEqual((self.calls(), self.events("started")), ([], []))
        self.assertIn("requesting the context import in each of the 9", self.asked[0])
        self.assertIn("accepting every proposal that passes the check", self.asked[0])
        self.assertTrue(self.asked[0].endswith("[y/N] "))

    def test_all_fifteen_sessions_run_once_and_the_bar_is_reported(self):
        self.assertEqual(self.go(), 0, self.said)
        self.assertEqual(len(self.asked), 1)
        started = [e["id"] for e in self.events("started")]
        self.assertEqual(started, [i["id"] for i in run_trial.schedule()])
        self.assertEqual((len(started), len(self.events("accepted"))), (15, 9))
        result = json.loads((self.root / "out" / "summary.json").read_text())
        self.assertEqual((result["met"], result["harmed"]), (True, []))
        self.assertEqual({p["import"] for p in result["pairs"].values()}, {True})
        self.assertEqual({p["empty"] for p in result["pairs"].values()}, {False})
        before = len(self.calls())
        self.assertEqual(self.go(), 0)
        self.assertEqual((len(self.asked), len(self.calls())), (1, before))
        shown = json.dumps([self.said, self.asked]) + "".join(p.read_text(errors="ignore") for p in (self.root / "out").rglob("*") if p.is_file() and not p.is_symlink())
        self.assertNotIn("person@example.com", shown)
        self.assertNotIn("Example Private Org", shown)

    def test_a_limit_stops_at_once_and_a_resume_repeats_only_that_session(self):
        for kind in ("rate_limit", "refused", "restricted"):
            self.fault(kind, 1)
            self.assertEqual(self.go(), 3)
            self.assertEqual(self.events("stopped")[-1]["reason"], kind)
            self.assertEqual(self.calls()[-1][:2], ["stop", "--immediately"])
        self.assertEqual([e["id"] for e in self.events("started")], ["import-short-1"] * 3)
        self.assertEqual(self.go(), 0)
        self.assertIn("The last run stopped on: restricted", self.asked[-1])
        self.assertEqual(len(self.events("started")), 18)
        self.assertEqual(len(self.events("finished")), 15)

    def test_a_passing_fault_is_tried_twice_and_eighteen_sessions_is_the_end(self):
        self.fault("overloaded", 1)
        with mock.patch.object(run_trial, "MAX_SESSIONS", 4):
            self.assertEqual(self.go(), 3)
        self.assertEqual([e["id"] for e in self.events("started")], ["import-short-1", "import-short-1", "import-long-1", "import-compacted-1"])
        self.assertEqual(self.events("stopped")[-1]["reason"], "4 sessions started")
        self.fault("overloaded", 2)
        self.assertEqual(self.go(), 3)
        self.assertEqual(self.events("stopped")[-1]["reason"], "failed 2 times")
        self.assertEqual(run_trial.MAX_SESSIONS, 18)

    def test_a_refused_person_step_stops_before_any_session(self):
        (self.root / "not-a-person").touch()
        self.assertEqual(self.go(), 1)
        self.assertIn("person's step", self.said[-1])
        self.assertEqual((self.events("started"), [c for c in self.calls() if c[0] == "tick"]), ([], []))

    def test_another_account_folder_cannot_continue_the_results(self):
        self.fault("rate_limit", 1)
        self.go()
        (self.root / "second").mkdir()
        self.assertEqual(self.go(account=self.root / "second"), 1)
        self.assertIn("another account folder", self.said[-1])

    def test_an_interrupt_stops_the_running_session_and_keeps_the_record(self):
        (self.root / "hang").touch()
        def interrupt():
            while not self.events("started"):
                time.sleep(0.05)
            time.sleep(1)
            os.kill(os.getpid(), signal.SIGTERM)
        threading.Thread(target=interrupt, daemon=True).start()
        self.assertEqual(self.go(), 130)
        self.assertEqual(self.calls()[-1][:2], ["stop", "--immediately"])
        (self.root / "hang").unlink()
        self.assertEqual(self.go(), 0)
        self.assertEqual([e["attempt"] for e in self.events("started")][:3], [1, 2, 1])


if __name__ == "__main__":
    unittest.main()
