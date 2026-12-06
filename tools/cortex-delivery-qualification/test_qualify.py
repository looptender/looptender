"""Tests for the CXT3 harness against stand-in hosts (no model, no network)."""

import contextlib
import io
import json
import os
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import qualify  # noqa: E402

REPO = HERE.parent.parent


class Harness(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.dir = Path(os.path.realpath(self.tmp.name))
        for tool in ("claude", "looptender"):
            w = self.dir / tool
            w.write_text(f'#!/bin/sh\nexec "{sys.executable}" "{HERE / "fake_host.py"}" {tool} "$@"\n')
            w.chmod(0o755)
        self.addCleanup(self.tmp.cleanup)
        self.addCleanup(os.environ.pop, "FAKE_HOST_MODE", None)

    def run_harness(self, *extra, mode=""):
        os.environ["FAKE_HOST_MODE"] = mode
        out = self.dir / "out"
        with contextlib.redirect_stdout(io.StringIO()):
            rc = qualify.main(["--claude", str(self.dir / "claude"), "--looptender",
                               str(self.dir / "looptender"), "--out", str(out), *extra])
        text = (out / "results.json").read_text()
        return rc, json.loads(text), text

    def case(self, results, name):
        return next(c for c in results["cases"] if c["case"] == name)

    def test_discovery_passes_and_records_no_fixture_path(self):
        rc, r, text = self.run_harness()
        self.assertEqual(r["failedChecks"], [])
        self.assertEqual(rc, 0)
        self.assertEqual(r["modelSessionsRun"], 0)
        normal = self.case(r, "normal")
        self.assertIn({"path": "cortex/packet.md", "memoryType": "Project",
                       "loadReason": "include", "parent": "CLAUDE.md"}, normal["discovery"]["loads"])
        stages = {s["path"]: s for s in normal["stages"]}
        self.assertEqual(stages["sub/CLAUDE.md"]["discovered"], "no host event")
        self.assertEqual(stages["CLAUDE.md"]["included"], "not run")
        for leak in (str(self.dir), tempfile.gettempdir(), "/private/"):
            self.assertNotIn(leak, text)

    def test_model_sessions_separate_included_and_applied(self):
        rc, r, _ = self.run_harness("--model-sessions")
        self.assertEqual(r["failedChecks"], [])
        self.assertEqual(r["modelSessionsRun"], len(qualify.MODEL_CASES))
        normal = {s["path"]: s for s in self.case(r, "normal")["stages"]}
        self.assertEqual(normal["CLAUDE.md"]["included"], "yes")
        self.assertEqual(normal["sub/CLAUDE.md"]["included"], "unknown")
        stale = self.case(r, "stale")
        self.assertEqual(stale["answerFrom"], "delivered-stale-packet")
        self.assertNotEqual(stale["packetBindings"]["deliveredBinding"],
                            stale["packetBindings"]["currentBinding"])
        recall = self.case(r, "recall-mcp")
        self.assertEqual(recall["model"]["toolUses"], ["mcp__cortex__cortex_recall"])
        self.assertEqual({s["path"]: s["included"] for s in recall["stages"]}["memory/recall-code.md"], "yes")

    def test_missing_markers_are_unknown_not_absent(self):
        rc, r, _ = self.run_harness("--model-sessions", "--case", "normal", mode="no-markers")
        rows = self.case(r, "normal")["stages"]
        self.assertTrue(all(s["included"] in ("unknown", "no marker") for s in rows))
        self.assertEqual(rc, 0)

    def test_control_no_imports_fails_discovery(self):
        rc, r, _ = self.run_harness("--case", "normal", mode="no-imports")
        self.assertEqual(rc, 1)
        self.assertIn("normal: discovered cortex/packet.md", r["failedChecks"])

    def test_control_outside_load_is_counted_not_named(self):
        rc, r, text = self.run_harness("--case", "control", mode="outside-load")
        self.assertEqual(rc, 1)
        self.assertEqual(self.case(r, "control")["discovery"]["outsideFixtureLoads"], {"User": 1})
        self.assertNotIn("example-home", text)

    def test_control_unblocked_prompt_fails_no_request_check(self):
        rc, r, _ = self.run_harness("--case", "control", mode="ignore-block")
        self.assertEqual(rc, 1)
        self.assertIn("control: discovery run made no model request", r["failedChecks"])

    def test_control_file_changed_during_run_fails(self):
        rc, r, _ = self.run_harness("--case", "normal", mode="mutate")
        self.assertEqual(rc, 1)
        self.assertIn("normal: fixture files unchanged by every run", r["failedChecks"])

    def test_every_run_names_model_and_budget(self):
        rc, r, _ = self.run_harness("--case", "control")
        self.assertEqual(rc, 0)
        fx = qualify.Fixture(self.dir / "args", "control")
        opts = qualify.argparse.Namespace(model="example-model", effort="low", budget_usd=1.0,
                                          discovery_budget_usd=0.05)
        args, _ = qualify.claude_args("claude", fx, False, opts)
        self.assertEqual(args[args.index("--model") + 1], "example-model")
        self.assertEqual(args[args.index("--max-budget-usd") + 1], "0.05")

    def test_model_session_cap_refuses(self):
        os.environ["FAKE_HOST_MODE"] = ""
        with self.assertRaises(SystemExit) as e:
            qualify.main(["--claude", str(self.dir / "claude"), "--looptender",
                          str(self.dir / "looptender"), "--out", str(self.dir / "o"),
                          "--model-sessions", "--max-model-sessions", "2"])
        self.assertIn("cap 2", str(e.exception))

    def test_cortex_first_line_matches_source(self):
        src = (REPO / "internal" / "prompt" / "prompt.go").read_text()
        line = (qualify.CORTEX_FIRST_PREFIX + '" + memoryDir + "'
                + qualify.CORTEX_FIRST_SUFFIX.replace("\n", "\\n"))
        self.assertIn(line, src)


if __name__ == "__main__":
    unittest.main()
