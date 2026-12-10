#!/usr/bin/env python3
import json, os, shutil, subprocess, sys, tempfile, unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
TASKS = [f"fixture-{i}" for i in range(8)]
TYPES = ("decision", "superseded", "obligation")


def grade(resolved, cost):
    return {"usage": {"complete": True, "cost_usd": cost, "uncached_input": 10, "cache_write": 100, "cache_read": 1000,
                      "output": 50, "num_turns": 5, "is_error": False, "subtype": "success", "api_error_status": None},
            "tools": {"cortex_recall_calls": 0, "cortex_due_calls": 0, "memory_dir_tool_calls": 0,
                      "resolve_or_defer_calls": 0},
            "required_fired": [], "resolved": resolved, "memory_ok": resolved, "original_ok": True,
            "timed_out": False, "wall_seconds": 60.0}


class AnalyzeCostBootstrapTest(unittest.TestCase):
    def setUp(self):
        self.root = Path(tempfile.mkdtemp())
        (self.root / "tasks").mkdir()
        (self.root / "tasks" / "index.json").write_text(json.dumps(TASKS))
        for i, t in enumerate(TASKS):
            (self.root / "tasks" / f"{t}.json").write_text(json.dumps({"type": TYPES[i % 3]}))
            for arm in ("none", "search", "due"):
                for k in (1, 2, 3):
                    resolved = (arm != "none") or (i == 0 and k == 1)
                    rd = self.root / "runs" / f"{t}-{arm}-r{k}"
                    rd.mkdir(parents=True)
                    (rd / "grade.json").write_text(json.dumps(grade(resolved, 0.25 + 0.05 * k)))

    def tearDown(self):
        shutil.rmtree(self.root)

    def test_interval_when_some_resamples_have_no_resolved_run(self):
        out = self.root / "analysis.json"
        r = subprocess.run([sys.executable, str(HERE / "analyze1b.py")], capture_output=True, text=True, timeout=600,
                           env=dict(os.environ, EVAL1B_ROOT=str(self.root), EVAL1B_ANALYSIS_OUT=str(out)))
        self.assertEqual(r.returncode, 0, r.stderr[-2000:])
        cost = json.loads(out.read_text())["cost"]
        none = cost["none"]
        self.assertEqual(none["resolved_runs"], 1)
        self.assertLess(none["cost_per_resolved_run_resamples"], 10000)
        self.assertGreater(none["cost_per_resolved_run_resamples"], 0)
        lo, hi = none["cost_per_resolved_run_ci95"]
        self.assertLessEqual(lo, hi)
        self.assertEqual(cost["search"]["cost_per_resolved_run_resamples"], 10000)
        self.assertLessEqual(cost["search"]["cost_per_resolved_run_ci95"][0], cost["search"]["cost_per_resolved_run"])
        self.assertGreaterEqual(cost["search"]["cost_per_resolved_run_ci95"][1], cost["search"]["cost_per_resolved_run"])


if __name__ == "__main__":
    unittest.main()
