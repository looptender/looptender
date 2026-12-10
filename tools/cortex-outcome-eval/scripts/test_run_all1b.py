#!/usr/bin/env python3
import json, os, shutil, subprocess, sys, tempfile, unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent

FAKE_SESSION = r'''
import fcntl, json, os, sys
from pathlib import Path
E = Path(os.environ["EVAL1B_ROOT"])
task, arm, k = sys.argv[1], sys.argv[2], sys.argv[3]
sid = f"{task}-{arm}-r{k}"
with open(E / "calls.log", "a+") as f:
    fcntl.flock(f, fcntl.LOCK_EX)
    f.write(sid + "\n"); f.flush(); f.seek(0)
    n = len(f.read().splitlines())
rd = E / "runs" / sid
rd.mkdir(parents=True)
kind = "ok"
prior = n > 1 and sid in open(E / "calls.log").read().splitlines()[:-1]
if sid in os.environ.get("FAKE_OVERLOADED_THEN_LIMIT", "").split(","):
    kind = "limit" if prior else "overloaded"
elif n > int(os.environ.get("FAKE_LIMIT_AFTER", "1000000")):
    kind = "limit"
if sid in os.environ.get("FAKE_OVERLOADED", "").split(",") and not prior:
    kind = "overloaded"
elif sid in os.environ.get("FAKE_OVERLOADED", "").split(","):
    kind = "overloaded"
if kind == "limit":
    ev = {"type": "result", "subtype": "success", "is_error": True, "api_error_status": 429,
          "api_error": "usage_limit_reached",
          "api_error_params": {"rate_limit_info": {"status": "rejected", "rateLimitType": "seven_day", "resetsAt": 1800000000}}}
elif kind == "overloaded":
    ev = {"type": "result", "subtype": "success", "is_error": True, "api_error_status": 529, "api_error": "overloaded"}
else:
    ev = {"type": "result", "subtype": "success", "is_error": False}
(rd / "session.jsonl").write_text(json.dumps({"type": "system"}) + "\n" + json.dumps(ev) + "\n")
(rd / "kind").write_text(kind)
cost = float(os.environ.get("FAKE_COST", "0.10"))
if n > int(os.environ.get("FAKE_COST_LATE_AFTER", "1000000")):
    cost = float(os.environ["FAKE_COST_LATE"])
(rd / "cost").write_text(str(cost))
'''

FAKE_GRADE = r'''
import json, os, sys
from pathlib import Path
E = Path(os.environ["EVAL1B_ROOT"])
rd = E / "runs" / sys.argv[1]
kind = (rd / "kind").read_text()
usage = {"complete": True, "cost_usd": 0.0 if kind == "overloaded" else (0.05 if kind == "limit" else float((rd / "cost").read_text())),
         "is_error": kind != "ok", "subtype": "success",
         "api_error_status": {"limit": 429, "overloaded": 529}.get(kind)}
(rd / "grade.json").write_text(json.dumps({"usage": usage, "resolved": kind == "ok", "memory_ok": kind == "ok",
                                           "timed_out": False}))
'''

FAKE_SANDBOX = 'print("{}")\n'

TASKS = ["fixture-a", "fixture-b"]
CELLS = len(TASKS) * 3 * 3


class RunAllUsageLimitTest(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.scripts = self.tmp / "scripts"
        self.scripts.mkdir()
        shutil.copy(HERE / "run_all1b.py", self.scripts / "run_all1b.py")
        (self.scripts / "run_session1b.py").write_text(FAKE_SESSION)
        (self.scripts / "grade1b.py").write_text(FAKE_GRADE)
        (self.scripts / "sandbox_check1b.py").write_text(FAKE_SANDBOX)
        self.root = self.tmp / "eval1b"
        (self.root / "tasks").mkdir(parents=True)
        (self.root / "runs").mkdir()
        (self.root / "tasks" / "index.json").write_text(json.dumps(TASKS))

    def tearDown(self):
        shutil.rmtree(self.tmp)

    def run_all(self, **extra):
        env = dict(os.environ, EVAL1B_ROOT=str(self.root), EVAL1B_LOAD_LIMIT="1000000", **extra)
        return subprocess.run([sys.executable, str(self.scripts / "run_all1b.py")], env=env,
                              capture_output=True, text=True, timeout=120)

    def progress(self):
        p = self.root / "results" / "progress.jsonl"
        return [json.loads(l) for l in p.read_text().splitlines()] if p.exists() else []

    def failures(self):
        p = self.root / "results" / "failures.jsonl"
        return p.read_text().splitlines() if p.exists() else []

    def graded(self):
        return sorted(p.parent.name for p in (self.root / "runs").glob("*/grade.json") if "." not in p.parent.name)

    def test_usage_limit_holds_without_retry_or_count(self):
        r = self.run_all(FAKE_LIMIT_AFTER="4")
        self.assertEqual(r.returncode, 3, r.stdout + r.stderr)
        stop = json.loads((self.root / "results" / "stop.json").read_text())
        self.assertTrue(stop["stopped"].startswith("usage limit in "), stop)
        held = stop["holds"]
        self.assertGreaterEqual(len(held), 1)
        self.assertEqual({h["limit"] for h in held}, {"seven_day"})
        self.assertEqual({h["resets_at"] for h in held}, {1800000000})
        calls = (self.root / "calls.log").read_text().splitlines()
        self.assertLessEqual(len(calls), 4 + 3)
        self.assertEqual(len(calls), len(set(calls)))
        self.assertEqual(self.failures(), [])
        self.assertEqual(list((self.root / "runs").glob("*.failed1")), [])
        held_sids = {h["sid"] for h in held}
        for sid in held_sids:
            self.assertFalse((self.root / "runs" / sid).exists())
            self.assertTrue((self.root / "held" / f"{sid}.1" / "grade.json").exists())
        self.assertEqual(len(self.graded()), len(calls) - len(held_sids))
        self.assertEqual(stop["valid_sessions"], len(self.graded()))
        self.assertTrue(all(p["attempt"] == 1 for p in self.progress()))
        self.assertAlmostEqual(stop["spend"], 0.10 * len(self.graded()) + 0.05 * len(held_sids), places=6)

        (self.root / "calls.log").unlink()
        r = self.run_all()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(len(self.graded()), CELLS)
        stop2 = json.loads((self.root / "results" / "stop.json").read_text())
        self.assertIsNone(stop2["stopped"])
        self.assertEqual(stop2["remaining"], 0)
        self.assertAlmostEqual(stop2["spend"], 0.10 * CELLS + 0.05 * len(held_sids), places=6)
        rerun = set((self.root / "calls.log").read_text().splitlines())
        self.assertTrue(held_sids <= rerun)

    def test_other_api_errors_still_rerun_once(self):
        r = self.run_all(FAKE_OVERLOADED="fixture-a-none-r1")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(self.failures(), [json.dumps({"sid": "fixture-a-none-r1"})])
        self.assertTrue((self.root / "runs" / "fixture-a-none-r1.failed1").exists())
        self.assertFalse((self.root / "held").exists())
        self.assertEqual(len(self.graded()), CELLS)

    def test_projection_check_after_n_sessions(self):
        r = self.run_all(EVAL1B_CHECK_AFTER="5", EVAL1B_CAP="700")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        check = json.loads((self.root / "results" / "projection-check.json").read_text())["sessions"]
        self.assertTrue(check["passed"])
        self.assertGreaterEqual(check["finished_here"], 5)
        self.assertAlmostEqual(check["projection"], check["spend"] + 0.10 * (CELLS - check["finished_here"]) * 1.10, places=1)

    def test_projection_check_stops_above_cap(self):
        r = self.run_all(EVAL1B_CHECK_AFTER="1", EVAL1B_CAP="60", FAKE_COST="5")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        check = json.loads((self.root / "results" / "projection-check.json").read_text())["sessions"]
        self.assertFalse(check["passed"])
        stop = json.loads((self.root / "results" / "stop.json").read_text())
        self.assertTrue(stop["stopped"].startswith("projection "), stop)
        self.assertLess(len(self.graded()), CELLS)


    def test_spend_check_still_runs_after_session_check_passes(self):
        r = self.run_all(EVAL1B_CHECK_AFTER="2", EVAL1B_CHECK_AT="25", EVAL1B_CAP="100",
                         FAKE_COST_LATE_AFTER="2", FAKE_COST_LATE="10")
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        checks = json.loads((self.root / "results" / "projection-check.json").read_text())
        self.assertTrue(checks["sessions"]["passed"])
        self.assertFalse(checks["spend"]["passed"])
        self.assertGreaterEqual(checks["spend"]["spend"], 25)
        stop = json.loads((self.root / "results" / "stop.json").read_text())
        self.assertTrue(stop["stopped"].startswith("projection "), stop)
        self.assertLess(len(self.graded()), CELLS)

    def test_hold_on_a_rerun_moves_the_first_attempt_aside(self):
        sid = "fixture-a-none-r1"
        r = self.run_all(FAKE_OVERLOADED_THEN_LIMIT=sid)
        self.assertEqual(r.returncode, 3, r.stdout + r.stderr)
        self.assertFalse((self.root / "runs" / f"{sid}.failed1").exists())
        self.assertFalse((self.root / "runs" / sid).exists())
        self.assertTrue((self.root / "held" / f"{sid}.1" / "grade.json").exists())
        self.assertTrue((self.root / "held" / f"{sid}.1-failed1" / "grade.json").exists())
        self.assertEqual(self.failures(), [])
        (self.root / "calls.log").unlink()
        r = self.run_all()
        self.assertEqual(r.returncode, 0, r.stdout + r.stderr)
        self.assertEqual(len(self.graded()), CELLS)
        self.assertEqual(self.failures(), [])
        self.assertEqual((self.root / "calls.log").read_text().splitlines().count(sid), 1)

if __name__ == "__main__":
    unittest.main()
