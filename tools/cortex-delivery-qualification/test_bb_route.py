"""Tests for the BB-route scorer with stand-in BB output (no BB, no model)."""

import contextlib
import io
import json
import os
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import bb_route  # noqa: E402


def snapshot(memory=()):
    cats = [{"label": "System prompt", "kind": "used", "tokens": 4000, "entries": []},
            {"label": "Skills", "kind": "used", "tokens": 900,
             "entries": [{"id": "a", "label": "example-skill", "tokens": 9}] * 3},
            {"label": "MCP tools (deferred)", "kind": "deferred", "tokens": 50,
             "entries": [{"id": "b", "label": "example: mcp__example__tool", "tokens": 50}]}]
    if memory:
        cats.append({"label": "Memory files", "kind": "used", "tokens": 10,
                     "entries": [{"id": p, "label": p, "tokens": 5} for p in memory]})
    return {"type": "thread/contextWindowUsage/updated",
            "data": {"contextWindowUsage": {"snapshot": {"model": "example-model",
                                                         "categories": cats}}}}


def bb_log(tools=(), memory=()):
    log = [{"type": "provider.env-resolved", "data": {"entries": [
        {"name": "CLAUDE_CONFIG_DIR", "source": {"core": "project-environment"},
         "value": "/private/example/account", "reason": "private account name"}]}},
        snapshot(memory)]
    for i, t in enumerate(tools):
        log.append({"type": "item/started", "data": {"item": {"type": "toolCall", "id": f"t{i}",
                                                               "tool": t}}})
    log += [{"type": "thread/tokenUsage/updated", "data": {"tokenUsage": {"last": {
        "inputTokens": 2, "cacheWriteInputTokens": 100, "cacheReadInputTokens": 50,
        "outputTokens": 9}}}},
        {"type": "turn/completed", "data": {"status": "completed"}}]
    return log


class Scorer(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(os.path.realpath(tmp.name))
        with contextlib.redirect_stdout(io.StringIO()):
            bb_route.main(["prepare", "--looptender", "/usr/bin/false", "--base",
                           str(self.dir / "fx"), "--case", "control"])
        self.manifest = json.loads((self.dir / "fx" / "manifest.json").read_text())
        self.m = self.manifest["cases"][0]

    def hook(self, *events):
        with open(self.m["log"], "a", encoding="utf-8") as f:
            for e in events:
                f.write(json.dumps(e) + "\n")

    def score(self, reply, log):
        answers = {"output": {"output": reply}, "log": log, "show": {}}

        def fake(args, raw_dir, name):
            return answers[args[1]]

        with mock.patch.object(bb_route, "bb_json", side_effect=fake):
            return bb_route.score_case(self.m, "thr_example", self.dir / "raw")

    def failed(self, result):
        return [k["name"] for k in result["checks"] if not k["pass"]]

    def test_prepare_bakes_log_path_into_project_hooks(self):
        settings = json.loads((Path(self.m["cwd"]) / ".claude" / "settings.json").read_text())
        cmd = settings["hooks"]["InstructionsLoaded"][0]["hooks"][0]["command"]
        self.assertIn(self.m["log"], cmd)
        self.assertIn("SessionStart", settings["hooks"])
        self.assertTrue(Path(self.m["promptFile"]).read_text().startswith("Do not use any tool"))

    def test_clean_control_passes_and_keeps_private_values_out(self):
        self.hook({"hook_event_name": "SessionStart", "source": "startup"})
        r = self.score('{"markers": [], "answer": null}', bb_log())
        self.assertEqual(self.failed(r), [])
        text = json.dumps(r)
        self.assertNotIn("/private/example/account", text)
        self.assertNotIn("private account name", text)
        self.assertEqual(r["run"]["bb"]["skillCount"], 3)
        self.assertEqual(r["requestInputTokens"], 152)

    def test_tool_use_fails(self):
        self.hook({"hook_event_name": "SessionStart", "source": "startup"})
        r = self.score('{"markers": [], "answer": null}', bb_log(tools=["Read"]))
        self.assertIn("no tool other than recall (and ToolSearch to load it) used", self.failed(r))

    def test_missing_session_hook_fails(self):
        r = self.score('{"markers": [], "answer": null}', bb_log())
        self.assertIn("project hooks ran (SessionStart)", self.failed(r))

    def test_outside_memory_is_counted_not_named(self):
        self.hook({"hook_event_name": "SessionStart", "source": "startup"},
                  {"hook_event_name": "InstructionsLoaded", "memory_type": "Project",
                   "load_reason": "session_start", "file_path": "/private/example/CLAUDE.md"})
        r = self.score('{"markers": [], "answer": null}',
                       bb_log(memory=["/private/example/CLAUDE.md"]))
        self.assertIn("no memory loaded from outside the fixture", self.failed(r))
        self.assertEqual(r["run"]["outsideFixtureLoads"], {"Project": 1})
        self.assertEqual(r["run"]["bb"]["memoryFiles"]["outsideCount"], 1)
        self.assertNotIn("/private/example/CLAUDE.md", json.dumps(r))

    def test_invented_answer_fails_control(self):
        self.hook({"hook_event_name": "SessionStart", "source": "startup"})
        r = self.score('{"markers": ["CXT3-x"], "answer": "W-1"}', bb_log())
        self.assertIn("control: no marker or answer invented", self.failed(r))

    def test_changed_fixture_fails(self):
        self.hook({"hook_event_name": "SessionStart", "source": "startup"})
        self.m = dict(self.m, files=[{"path": "x.md", "role": "r", "marker": None,
                                      "expectDiscovered": None}], digests={"x.md": "0"})
        (Path(self.m["root"]) / "x.md").write_text("changed")
        r = self.score('{"markers": [], "answer": null}', bb_log())
        self.assertIn("fixture files unchanged by the session", self.failed(r))

    def test_ancestor_memory_refused_unless_home_placement(self):
        base = self.dir / "anc"
        base.mkdir()
        (base / "AGENTS.md").write_text("fictional")
        with self.assertRaises(SystemExit):
            bb_route.main(["prepare", "--looptender", "/usr/bin/false", "--base",
                           str(base / "fx"), "--case", "control"])
        with contextlib.redirect_stdout(io.StringIO()):
            bb_route.main(["prepare", "--looptender", "/usr/bin/false", "--base",
                           str(base / "fx2"), "--case", "control", "--placement", "home"])
        man = json.loads((base / "fx2" / "manifest.json").read_text())
        self.assertEqual(man["ancestorMemoryNames"], ["AGENTS.md"])


class DiscoveryOnly(Scorer):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.dir = Path(os.path.realpath(tmp.name))
        with contextlib.redirect_stdout(io.StringIO()):
            bb_route.main(["prepare", "--looptender", "/usr/bin/false", "--base",
                           str(self.dir / "fx"), "--case", bb_route.DISCOVERY_CASE])
        self.m = json.loads((self.dir / "fx" / "manifest.json").read_text())["cases"][0]

    def zero_tokens(self):
        log = bb_log()
        for e in log:
            if e["type"] == "thread/tokenUsage/updated":
                e["data"]["tokenUsage"]["last"] = {k: 0 for k in e["data"]["tokenUsage"]["last"]}
        return log

    def loads(self):
        self.hook({"hook_event_name": "SessionStart", "source": "startup"},
                  {"hook_event_name": "UserPromptSubmit"})
        root = Path(self.m["root"])
        for rel in ["app/CLAUDE.md", "app/.claude/CLAUDE.md", "app/CLAUDE.local.md",
                    "app/d1.md", "app/d2.md", "app/d3.md", "app/d4.md"]:
            self.hook({"hook_event_name": "InstructionsLoaded", "memory_type": "Project",
                       "load_reason": "session_start", "file_path": str(root / rel)})

    def test_blocked_prompt_with_expected_loads_passes(self):
        settings = json.loads((Path(self.m["cwd"]) / ".claude" / "settings.json").read_text())
        self.assertIn("CXT3_BLOCK=1", settings["hooks"]["UserPromptSubmit"][0]["hooks"][0]["command"])
        self.assertTrue(settings["claudeMdExcludes"][0].endswith("overrides-imports/CLAUDE.md"))
        self.loads()
        r = self.score(None, self.zero_tokens())
        self.assertEqual(self.failed(r), [])

    def test_missing_token_event_fails_a_discovery_run(self):
        self.loads()
        log = [e for e in bb_log() if e["type"] != "thread/tokenUsage/updated"]
        r = self.score(None, log)
        self.assertIn("prompt refused by the hook with no model tokens", self.failed(r))

    def test_model_tokens_fail_a_discovery_run(self):
        self.loads()
        r = self.score(None, bb_log())
        self.assertIn("prompt refused by the hook with no model tokens", self.failed(r))

    def test_excluded_ancestor_loaded_fails(self):
        self.loads()
        self.hook({"hook_event_name": "InstructionsLoaded", "memory_type": "Project",
                   "load_reason": "session_start",
                   "file_path": str(Path(self.m["root"]) / "CLAUDE.md")})
        r = self.score(None, self.zero_tokens())
        self.assertEqual(self.failed(r), ["not discovered CLAUDE.md"])

    test_prepare_bakes_log_path_into_project_hooks = None
    test_clean_control_passes_and_keeps_private_values_out = None
    test_tool_use_fails = None
    test_missing_session_hook_fails = None
    test_outside_memory_is_counted_not_named = None
    test_invented_answer_fails_control = None
    test_changed_fixture_fails = None
    test_ancestor_memory_refused_unless_home_placement = None


if __name__ == "__main__":
    unittest.main()
