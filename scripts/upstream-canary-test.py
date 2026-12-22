#!/usr/bin/env python3
import importlib.util
import io
import json
import os
import re
import shlex
import sys
import tempfile
import unittest
import urllib.error
from pathlib import Path
from unittest import mock

ROOT = Path(__file__).resolve().parents[1]
SCRIPT_PATH = ROOT / "scripts/upstream-canary.py"
WORKFLOW_PATH = ROOT / ".github/workflows/upstream-canary.yml"

_spec = importlib.util.spec_from_file_location("upstream_canary", SCRIPT_PATH)
CANARY = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(CANARY)

AI_ATTRIBUTION_RE = re.compile(
    r"(co-authored-by:\s*(codex|claude|chatgpt|cursor|copilot|github copilot)"
    r"|(generated|written|created|powered)\s+(with|by)\s+(codex|claude|chatgpt|cursor|copilot|github copilot|anthropic|openai))",
    re.I,
)


class FakeHTTPResponse:
    def __init__(self, status, payload):
        self.status = status
        if isinstance(payload, (dict, list)):
            self._data = json.dumps(payload).encode("utf-8")
        elif isinstance(payload, str):
            self._data = payload.encode("utf-8")
        else:
            self._data = payload or b""

    def read(self):
        return self._data

    def __enter__(self):
        return self

    def __exit__(self, exc_type, exc, tb):
        return False


class FakeGitHubTransport:
    def __init__(self, open_issues=None, label_exists=True):
        self.open_issues = list(open_issues or [])
        self.label_exists = label_exists
        self.requests = []
        self.next_number = 42

    def __call__(self, req, timeout=15):
        method = req.get_method()
        url = req.full_url
        body = json.loads(req.data.decode("utf-8")) if req.data else None
        self.requests.append({"method": method, "url": url, "body": body})

        if method == "GET" and "/issues?state=open" in url:
            return FakeHTTPResponse(200, self.open_issues)

        if method == "POST" and url.endswith("/labels"):
            if self.label_exists:
                raise urllib.error.HTTPError(
                    url, 422, "Unprocessable Entity", {}, io.BytesIO(b'{"message":"already_exists"}')
                )
            self.label_exists = True
            return FakeHTTPResponse(201, {"name": body["name"]})

        if method == "POST" and url.endswith("/issues"):
            created = {
                "number": self.next_number,
                "title": body["title"],
                "body": body["body"],
                "labels": [{"name": n} for n in body.get("labels", [])],
                "state": "open",
            }
            self.next_number += 1
            self.open_issues.append(created)
            return FakeHTTPResponse(201, created)

        if method == "PATCH" and "/issues/" in url:
            num = int(url.rsplit("/", 1)[1])
            for issue in self.open_issues:
                if issue["number"] == num:
                    issue.update(body)
                    if body.get("state") == "closed":
                        self.open_issues = [i for i in self.open_issues if i["number"] != num]
                    return FakeHTTPResponse(200, issue)
            raise urllib.error.HTTPError(url, 404, "Not Found", {}, io.BytesIO(b"{}"))

        if method == "POST" and url.endswith("/comments"):
            return FakeHTTPResponse(201, {"id": 9001, "body": body["body"]})

        raise AssertionError(f"unexpected GitHub API request: {method} {url}")


def make_valid_acp_schema(use_defs=False):
    bin_target_schema = {
        "type": "object",
        "properties": {f: {"type": "string"} for f in CANARY.EXPECTED_BINARY_FIELDS},
        "required": ["cmd"],
    }
    pkg_schema = {
        "type": "object",
        "properties": {f: {"type": "string"} for f in CANARY.EXPECTED_PACKAGE_FIELDS},
        "required": ["package"],
    }
    if use_defs:
        return {
            "$defs": {
                "BinaryTarget": bin_target_schema,
                "PackageTarget": pkg_schema,
                "Distribution": {
                    "type": "object",
                    "properties": {
                        "binary": {
                            "type": "object",
                            "propertyNames": {"enum": list(CANARY.EXPECTED_BINARY_TARGETS)},
                            "additionalProperties": {"$ref": "#/$defs/BinaryTarget"},
                        },
                        "npx": {"$ref": "#/$defs/PackageTarget"},
                        "uvx": {"$ref": "#/$defs/PackageTarget"},
                    },
                },
                "PreviewChannel": {
                    "type": "object",
                    "properties": {
                        "version": {"type": "string"},
                        "distribution": {"$ref": "#/$defs/Distribution"},
                    },
                },
            },
            "type": "object",
            "properties": {
                "id": {"type": "string"},
                "name": {"type": "string"},
                "version": {"type": "string"},
                "distribution": {"$ref": "#/$defs/Distribution"},
                "preview": {"$ref": "#/$defs/PreviewChannel"},
            },
        }
    return {
        "type": "object",
        "properties": {
            "id": {"type": "string"},
            "name": {"type": "string"},
            "version": {"type": "string"},
            "distribution": {
                "type": "object",
                "properties": {
                    "binary": {
                        "type": "object",
                        "properties": {
                            target: dict(bin_target_schema)
                            for target in CANARY.EXPECTED_BINARY_TARGETS
                        },
                    },
                    "npx": dict(pkg_schema),
                    "uvx": dict(pkg_schema),
                },
            },
            "preview": {
                "type": "object",
                "properties": {
                    "version": {"type": "string"},
                    "distribution": {"type": "object"},
                },
            },
        },
    }


def make_full_help_outputs(claude_extra=" --bare"):
    return {
        "claude_version": {"returncode": 0, "stdout": "2.1.346 (Claude Code)\n", "stderr": ""},
        "claude_help": {
            "returncode": 0,
            "stdout": "Usage: claude [options]\n"
            + " ".join(CANARY.CLAUDE_HELP_REQUIRED_FLAGS)
            + claude_extra
            + "\n",
            "stderr": "",
        },
        "claude_auth_status_help": {
            "returncode": 0,
            "stdout": "Usage: claude auth status [options]\n",
            "stderr": "",
        },
        "codex_version": {"returncode": 0, "stdout": "codex-cli 0.100.0\n", "stderr": ""},
        "codex_help": {"returncode": 0, "stdout": "Commands:\n  exec\n  login\n", "stderr": ""},
        "codex_exec_help": {
            "returncode": 0,
            "stdout": "Usage: codex exec [options]\nCommands:\n  resume\nOptions:\n  --json\n",
            "stderr": "",
        },
        "codex_login_status_help": {
            "returncode": 0,
            "stdout": "Usage: codex login status [options]\n",
            "stderr": "",
        },
    }


class TestedVersionsTests(unittest.TestCase):
    def test_extracts_real_repo_tested_versions(self):
        parsed = CANARY.load_tested_versions()
        self.assertIn("claude", parsed)
        self.assertIn("codex", parsed)
        self.assertIn("bb", parsed)
        self.assertIn("cursor", parsed)
        self.assertTrue(len(parsed["claude"]["exact"]) >= 1)
        self.assertFalse(parsed["claude"]["unpinned"])
        self.assertTrue(parsed["codex"]["unpinned"])
        self.assertEqual(parsed["bb"]["minVersion"], "0.48.0")

    def test_npm_version_match_and_unpinned_codex(self):
        tested = CANARY.load_tested_versions()
        pinned = tested["claude"]["exact"][-1]
        res = CANARY.evaluate_npm_versions(tested, {"claude": pinned, "codex": "0.123.0"})
        self.assertEqual(res["status"], "ok")
        self.assertEqual(res["driftReasons"], [])
        self.assertTrue(res["items"]["codex"]["unpinned"])

    def test_npm_version_drift_detected_when_claude_outside_exact(self):
        tested = CANARY.load_tested_versions()
        res = CANARY.evaluate_npm_versions(tested, {"claude": "9.9.9", "codex": "0.123.0"})
        self.assertEqual(res["status"], "drift")
        self.assertEqual(len(res["driftReasons"]), 1)
        self.assertIn("9.9.9", res["driftReasons"][0])

    def test_npm_version_transient_outage_is_unavailable(self):
        tested = CANARY.load_tested_versions()
        res = CANARY.evaluate_npm_versions(
            tested,
            {"codex": "0.123.0"},
            errors={"claude": "fetch failed: timed out"},
        )
        self.assertEqual(res["status"], "unavailable")
        self.assertEqual(res["driftReasons"], [])
        self.assertEqual(len(res["unavailableReasons"]), 1)


class CliHelpFlagsTests(unittest.TestCase):
    def test_all_required_flags_present_and_bare_detected(self):
        res = CANARY.evaluate_cli_help(make_full_help_outputs(claude_extra=" --bare"))
        self.assertEqual(res["status"], "ok")
        self.assertTrue(res["details"]["claudeBareFlagPresent"])

    def test_bare_absent_still_ok_and_reported(self):
        res = CANARY.evaluate_cli_help(make_full_help_outputs(claude_extra=""))
        self.assertEqual(res["status"], "ok")
        self.assertFalse(res["details"]["claudeBareFlagPresent"])

    def test_missing_claude_flag_triggers_drift(self):
        outputs = make_full_help_outputs()
        outputs["claude_help"]["stdout"] = outputs["claude_help"]["stdout"].replace("--strict-mcp-config", "")
        res = CANARY.evaluate_cli_help(outputs)
        self.assertEqual(res["status"], "drift")
        self.assertTrue(any("--strict-mcp-config" in r for r in res["driftReasons"]))

    def test_missing_codex_exec_flag_triggers_drift(self):
        outputs = make_full_help_outputs()
        outputs["codex_exec_help"]["stdout"] = "Usage: codex exec [options]\nCommands:\n  resume\n"
        res = CANARY.evaluate_cli_help(outputs)
        self.assertEqual(res["status"], "drift")
        self.assertTrue(any("--json" in r for r in res["driftReasons"]))

    def test_subcommand_nonzero_after_version_ok_triggers_drift(self):
        outputs = make_full_help_outputs()
        outputs["codex_login_status_help"] = {"returncode": 2, "stdout": "", "stderr": "unknown subcommand"}
        res = CANARY.evaluate_cli_help(outputs)
        self.assertEqual(res["status"], "drift")
        self.assertTrue(any("login status --help" in r for r in res["driftReasons"]))

    def test_missing_binary_is_unavailable(self):
        outputs = make_full_help_outputs()
        outputs["claude_version"] = {"unavailable": "executable not found: claude"}
        outputs["claude_help"] = {"unavailable": "executable not found: claude"}
        outputs["claude_auth_status_help"] = {"unavailable": "executable not found: claude"}
        res = CANARY.evaluate_cli_help(outputs)
        self.assertEqual(res["status"], "unavailable")
        self.assertEqual(res["driftReasons"], [])

    def test_sanitize_env_strips_credentials(self):
        cleaned = CANARY.sanitize_env({
            "PATH": "/usr/bin:/bin",
            "ANTHROPIC_API_KEY": "sk-ant-example",
            "OPENAI_API_KEY": "sk-openai-example",
            "CLAUDE_CODE_OAUTH_TOKEN": "tok-example",
            "GH_TOKEN": "ghp_example",
            "CUSTOM_API_KEY": "secret-example",
            "SAFE_VAR": "keep-me",
        })
        self.assertEqual(cleaned, {"PATH": "/usr/bin:/bin", "SAFE_VAR": "keep-me"})


STANDIN_CLAUDE = """
import json, os, sys
settings = SETTINGS
args = sys.argv[1:]
with open(settings["log"], "a") as log:
    log.write(json.dumps({"args": args, "env": dict(os.environ)}) + "\\n")
if args == ["--version"]:
    print("2.1.346 (Claude Code)")
    sys.exit(0)
if args == ["--help"]:
    print("Usage: claude [options] " + " ".join(settings["listed"]))
    sys.exit(0)
if args == ["auth", "status", "--help"]:
    print("Usage: claude auth status [options]")
    sys.exit(0)
while args and args[0].startswith("-"):
    name = args.pop(0).split("=", 1)[0]
    if name not in settings["accepted"] and not settings["tolerant"]:
        print(settings["refusal"], file=sys.stderr)
        sys.exit(1)
if args == ["auth", "status", "--json"]:
    print(json.dumps({"loggedIn": False}) if settings["json"] else "Signed out")
    sys.exit(1)
sys.exit(3)
"""


class ClaudeFlagParserTests(unittest.TestCase):
    def check(self, unlisted=("--max-turns",), removed=(), tolerant=False, answers_json=True, refusal="no"):
        flags = CANARY.CLAUDE_HELP_REQUIRED_FLAGS
        with tempfile.TemporaryDirectory() as root:
            log = Path(root, "calls.jsonl")
            settings = {
                "log": str(log),
                "listed": [f for f in flags if f not in unlisted and f not in removed],
                "accepted": [f for f in flags if f not in removed],
                "tolerant": tolerant,
                "json": answers_json,
                "refusal": refusal,
            }
            program = Path(root, "claude.py")
            program.write_text(f"SETTINGS = {settings!r}\n{STANDIN_CLAUDE}", encoding="utf-8")
            claude = Path(root, "claude")
            claude.write_text(
                f'#!/bin/sh\nexec {shlex.quote(sys.executable)} {shlex.quote(str(program))} "$@"\n',
                encoding="utf-8",
            )
            claude.chmod(0o700)
            codex = make_full_help_outputs()

            def runner(argv, **kwargs):
                if argv[0] == str(claude):
                    return CANARY.run_bounded_cmd(argv, **kwargs)
                key = {
                    ("--version",): "codex_version",
                    ("--help",): "codex_help",
                    ("exec", "--help"): "codex_exec_help",
                    ("login", "status", "--help"): "codex_login_status_help",
                }[tuple(argv[1:])]
                return codex[key]

            res = CANARY.check_cli_help(claude_bin=str(claude), codex_bin="codex", runner=runner)
            calls = [json.loads(line) for line in log.read_text(encoding="utf-8").splitlines()]
        return res, calls

    def test_flag_only_missing_from_help_is_not_drift(self):
        res, _ = self.check()
        self.assertEqual(res["status"], "ok", res["driftReasons"])
        self.assertEqual(res["details"]["claudeHelp"]["acceptedButNotListed"], ["--max-turns"])
        summary = CANARY.render_summary_markdown({"status": "ok", "checkedAt": "example", "checks": [res]})
        self.assertIn("claude accepts but --help does not list: --max-turns", summary)

    def test_removed_flag_is_drift_whatever_the_refusal_says(self):
        for refusal in ("", "error: unknown option", "everything is fine", '{"loggedIn": false}'):
            with self.subTest(refusal=refusal):
                res, _ = self.check(unlisted=(), removed=("--max-turns",), refusal=refusal)
                self.assertEqual(res["status"], "drift")
                self.assertEqual(res["driftReasons"], ["claude refuses required flags: --max-turns"])

    def test_every_checkable_flag_tells_hidden_from_removed(self):
        flags = tuple(CANARY.CLAUDE_PARSER_ARGUMENTS)
        self.assertEqual(set(flags), set(CANARY.CLAUDE_HELP_REQUIRED_FLAGS) - {"-p"})
        hidden, _ = self.check(unlisted=flags)
        self.assertEqual(hidden["status"], "ok", hidden["driftReasons"])
        self.assertEqual(hidden["details"]["claudeHelp"]["acceptedButNotListed"], list(flags))
        removed, _ = self.check(unlisted=(), removed=flags)
        self.assertEqual(removed["status"], "drift")
        self.assertEqual(removed["details"]["claudeHelp"]["refused"], list(flags))

    def test_hidden_and_removed_together_reports_only_the_removed_flag(self):
        res, _ = self.check(unlisted=("--max-turns",), removed=("--effort",))
        self.assertEqual(res["driftReasons"], ["claude refuses required flags: --effort"])

    def test_program_that_tolerates_a_made_up_flag_stays_drift(self):
        res, _ = self.check(unlisted=(), removed=("--max-turns",), tolerant=True)
        self.assertEqual(res["status"], "drift")
        self.assertEqual(res["details"]["claudeHelp"]["undetermined"], ["--max-turns"])

    def test_program_without_a_structured_answer_stays_drift(self):
        res, _ = self.check(answers_json=False)
        self.assertEqual(res["status"], "drift")
        self.assertEqual(res["details"]["claudeHelp"]["undetermined"], ["--max-turns"])

    def test_print_flag_is_never_passed_and_stays_drift(self):
        res, calls = self.check(unlisted=("-p",))
        self.assertEqual(res["status"], "drift")
        self.assertEqual(res["details"]["claudeHelp"]["undetermined"], ["-p"])
        self.assertFalse(any("-p" in call["args"] for call in calls))

    def test_a_check_that_times_out_stays_drift(self):
        def runner(argv, **kwargs):
            return {"unavailable": "command timed out"}

        self.assertEqual(
            CANARY.check_claude_flags("claude", ["--max-turns"], runner=runner),
            {"--max-turns": CANARY.FLAG_UNDETERMINED},
        )

    def test_no_parser_check_when_help_lists_every_flag(self):
        _, calls = self.check(unlisted=())
        self.assertFalse(any("--json" in call["args"] for call in calls))

    def test_parser_checks_only_ask_for_login_state_without_credentials(self):
        with mock.patch.dict(os.environ, {"ANTHROPIC_API_KEY": "fictional", "EXAMPLE_VALUE": "fictional"}):
            _, calls = self.check()
        checks = [call for call in calls if "--json" in call["args"]]
        self.assertEqual(
            [call["args"][:-3] for call in checks],
            [[], [CANARY.CLAUDE_MADE_UP_FLAG + "=1"], ["--max-turns=1"]],
        )
        for call in checks:
            self.assertEqual(call["args"][-3:], ["auth", "status", "--json"])
            self.assertEqual(call["env"]["ANTHROPIC_BASE_URL"], CANARY.CLOSED_LOOPBACK_URL)
            self.assertEqual(call["env"]["HOME"], call["env"]["CLAUDE_CONFIG_DIR"])
            self.assertNotEqual(call["env"]["HOME"], os.environ.get("HOME"))
            self.assertNotIn("ANTHROPIC_API_KEY", call["env"])
            self.assertNotIn("EXAMPLE_VALUE", call["env"])


class AcpRegistrySchemaTests(unittest.TestCase):
    def test_compatible_inline_and_defs_schemas_pass(self):
        for use_defs in (False, True):
            with self.subTest(use_defs=use_defs):
                res = CANARY.evaluate_acp_schema(make_valid_acp_schema(use_defs=use_defs))
                self.assertEqual(res["status"], "ok")
                self.assertEqual(res["driftReasons"], [])

    def test_new_distribution_kind_triggers_drift(self):
        schema = make_valid_acp_schema()
        schema["properties"]["distribution"]["properties"]["docker"] = {"type": "object"}
        res = CANARY.evaluate_acp_schema(schema)
        self.assertEqual(res["status"], "drift")
        self.assertTrue(any("docker" in r for r in res["driftReasons"]))

    def test_new_binary_platform_target_triggers_drift(self):
        schema = make_valid_acp_schema(use_defs=True)
        schema["$defs"]["Distribution"]["properties"]["binary"]["propertyNames"]["enum"].append("freebsd-x86_64")
        res = CANARY.evaluate_acp_schema(schema)
        self.assertEqual(res["status"], "drift")
        self.assertTrue(any("freebsd-x86_64" in r for r in res["driftReasons"]))

    def test_removed_required_binary_field_triggers_drift(self):
        schema = make_valid_acp_schema()
        for target in schema["properties"]["distribution"]["properties"]["binary"]["properties"].values():
            target["properties"].pop("cmd", None)
        res = CANARY.evaluate_acp_schema(schema)
        self.assertEqual(res["status"], "drift")
        self.assertTrue(any("cmd" in r for r in res["driftReasons"]))

    def test_fetch_error_returns_unavailable(self):
        def failing_opener(req, timeout=15):
            raise urllib.error.URLError("offline")

        res = CANARY.check_acp_schema(opener=failing_opener)
        self.assertEqual(res["status"], "unavailable")
        self.assertEqual(res["driftReasons"], [])


class OfflineContractsTests(unittest.TestCase):
    def test_contracts_pass_when_tests_run_and_pass(self):
        def fake_runner(argv, timeout=120, cwd=None):
            return {"returncode": 0, "stdout": "=== RUN   TestExample\n--- PASS: TestExample (0.01s)\nPASS\n", "stderr": ""}

        res = CANARY.check_offline_contracts(runner=fake_runner)
        self.assertEqual(res["status"], "ok")

    def test_contracts_drift_when_zero_tests_matched(self):
        def fake_runner(argv, timeout=120, cwd=None):
            return {"returncode": 0, "stdout": "testing: warning: no tests to run\nPASS\n", "stderr": ""}

        res = CANARY.check_offline_contracts(runner=fake_runner)
        self.assertEqual(res["status"], "drift")
        self.assertEqual(len(res["driftReasons"]), 2)

    def test_contracts_unavailable_when_go_missing(self):
        def fake_runner(argv, timeout=120, cwd=None):
            return {"unavailable": "executable not found: go"}

        res = CANARY.check_offline_contracts(runner=fake_runner)
        self.assertEqual(res["status"], "unavailable")


class IssueLifecycleTests(unittest.TestCase):
    def _make_report(self, status, drift_reasons=None, unavailable_reasons=None, run_url="https://github.com/example/repo/actions/runs/100"):
        checks = [{
            "name": "npm_versions",
            "status": status,
            "driftReasons": list(drift_reasons or []),
            "unavailableReasons": list(unavailable_reasons or []),
        }]
        return {
            "mode": "canary",
            "status": status,
            "checkedAt": "2026-12-19T06:17:00Z",
            "runUrl": run_url,
            "driftFingerprint": CANARY.compute_drift_fingerprint(checks) if status == "drift" else "",
            "checks": checks,
        }

    def test_opens_issue_on_new_drift_and_noops_on_same_fingerprint(self):
        transport = FakeGitHubTransport(open_issues=[], label_exists=False)
        report = self._make_report("drift", drift_reasons=["@anthropic-ai/claude-code latest is 2.2.0"])
        res1 = CANARY.sync_github_issue(report, "example/repo", "tok-fake", opener=transport)
        self.assertEqual(res1["action"], "opened")
        self.assertEqual(res1["issueNumber"], 42)
        self.assertEqual(len(transport.open_issues), 1)
        self.assertIn(CANARY.CANARY_MARKER, transport.open_issues[0]["body"])

        req_count = len(transport.requests)
        res2 = CANARY.sync_github_issue(report, "example/repo", "tok-fake", opener=transport)
        self.assertEqual(res2["action"], "unchanged")
        self.assertEqual(res2["issueNumber"], 42)
        self.assertEqual(len(transport.requests), req_count + 1)
        self.assertEqual(transport.requests[-1]["method"], "GET")

    def test_updates_issue_and_comments_once_when_fingerprint_changes(self):
        report1 = self._make_report("drift", drift_reasons=["@anthropic-ai/claude-code latest is 2.2.0"])
        transport = FakeGitHubTransport(open_issues=[{
            "number": 7,
            "title": CANARY.ISSUE_TITLE,
            "body": CANARY.render_issue_body(report1),
            "labels": [{"name": CANARY.ISSUE_LABEL}],
            "state": "open",
        }])
        report2 = self._make_report("drift", drift_reasons=["@anthropic-ai/claude-code latest is 2.3.0"])
        res = CANARY.sync_github_issue(report2, "example/repo", "tok-fake", opener=transport)
        self.assertEqual(res["action"], "updated")
        self.assertEqual(res["issueNumber"], 7)
        methods = [r["method"] for r in transport.requests]
        self.assertEqual(methods, ["GET", "PATCH", "POST"])
        self.assertIn(report2["driftFingerprint"], transport.open_issues[0]["body"])

    def test_closes_open_issue_on_recovery_and_noops_when_none_open(self):
        drift_report = self._make_report("drift", drift_reasons=["@anthropic-ai/claude-code latest is 2.2.0"])
        transport = FakeGitHubTransport(open_issues=[{
            "number": 9,
            "title": CANARY.ISSUE_TITLE,
            "body": CANARY.render_issue_body(drift_report),
            "labels": [{"name": CANARY.ISSUE_LABEL}],
            "state": "open",
        }])
        ok_report = self._make_report("ok", run_url="https://github.com/example/repo/actions/runs/101")
        res = CANARY.sync_github_issue(ok_report, "example/repo", "tok-fake", opener=transport)
        self.assertEqual(res["action"], "closed")
        self.assertEqual(res["issueNumber"], 9)
        self.assertEqual(transport.open_issues, [])
        comment_req = [r for r in transport.requests if r["method"] == "POST"][0]
        self.assertIn("https://github.com/example/repo/actions/runs/101", comment_req["body"]["body"])

        res2 = CANARY.sync_github_issue(ok_report, "example/repo", "tok-fake", opener=transport)
        self.assertEqual(res2["action"], "no_open_issue")

    def test_unavailable_never_opens_or_closes_issues(self):
        drift_report = self._make_report("drift", drift_reasons=["@anthropic-ai/claude-code latest is 2.2.0"])
        transport = FakeGitHubTransport(open_issues=[{
            "number": 11,
            "title": CANARY.ISSUE_TITLE,
            "body": CANARY.render_issue_body(drift_report),
            "labels": [{"name": CANARY.ISSUE_LABEL}],
            "state": "open",
        }])
        unavail_report = self._make_report("unavailable", unavailable_reasons=["npm registry 503"])
        res = CANARY.sync_github_issue(unavail_report, "example/repo", "tok-fake", opener=transport)
        self.assertEqual(res["action"], "deferred_unavailable")
        self.assertEqual(transport.requests, [])
        self.assertEqual(len(transport.open_issues), 1)

    def test_outputs_have_no_ai_attribution_or_secrets(self):
        drift_report = self._make_report("drift", drift_reasons=["@anthropic-ai/claude-code latest is 2.2.0"])
        ok_report = self._make_report("ok")
        texts = [
            CANARY.render_summary_markdown(drift_report),
            CANARY.render_issue_body(drift_report),
            CANARY.render_drift_update_comment(drift_report),
            CANARY.render_recovery_comment(ok_report),
        ]
        for text in texts:
            self.assertIsNone(AI_ATTRIBUTION_RE.search(text))
            self.assertNotIn("ANTHROPIC_API_KEY", text)
            self.assertNotIn("OPENAI_API_KEY", text)


class OfflineSelftestAndWorkflowTests(unittest.TestCase):
    def test_offline_selftest_succeeds(self):
        report = CANARY.run_offline_selftest()
        self.assertEqual(report["status"], "ok")
        self.assertEqual([c["name"] for c in report["checks"]], ["npm_versions", "cli_help_flags", "acp_registry_schema"])

    def test_workflow_hardening_invariants(self):
        self.assertTrue(WORKFLOW_PATH.exists(), "upstream-canary.yml must exist")
        wf = WORKFLOW_PATH.read_text(encoding="utf-8")
        self.assertIn('cron: "17 6 * * *"', wf)
        self.assertIn("workflow_dispatch:", wf)
        self.assertIn("permissions: {}", wf)
        self.assertIn("contents: read", wf)
        self.assertIn("issues: write", wf)
        self.assertIn("github.repository == 'looptender/looptender'", wf)
        self.assertIn("persist-credentials: false", wf)
        self.assertIn("timeout-minutes: 15", wf)
        self.assertIn("actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1", wf)
        self.assertIn("actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e", wf)
        self.assertIn("actions/setup-node@949feb2413d6458794dcd2491c4babbbce0c15c1", wf)
        self.assertIn("default: false", wf)


if __name__ == "__main__":
    unittest.main()
