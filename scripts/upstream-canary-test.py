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

    def test_npm_version_newer_than_recorded_is_not_drift(self):
        tested = CANARY.load_tested_versions()
        res = CANARY.evaluate_npm_versions(tested, {"claude": "9.9.9", "codex": "0.123.0"})
        self.assertEqual(res["status"], "newer")
        self.assertEqual(res["driftReasons"], [])
        self.assertEqual(len(res["newerNotes"]), 1)
        self.assertIn("9.9.9 is newer than recorded, not tested", res["newerNotes"][0])

    def test_npm_version_order_is_numeric_and_older_or_unreadable_is_drift(self):
        tested = {
            "claude": {"exact": ["2.1.9", "2.1.100"], "unpinned": False},
            "codex": {"exact": [], "unpinned": True},
        }
        for latest, status in (
            ("2.1.101", "newer"),
            ("2.2.0", "newer"),
            ("10.0.0", "newer"),
            ("2.1.100", "ok"),
            ("2.1.9", "ok"),
            ("2.1.50", "drift"),
            ("2.1.8", "drift"),
            ("2.1.101-beta.1", "drift"),
            ("latest", "drift"),
        ):
            with self.subTest(latest=latest):
                res = CANARY.evaluate_npm_versions(tested, {"claude": latest, "codex": "0.100.0"})
                self.assertEqual(res["status"], status)
                self.assertEqual(res["items"]["claude"]["status"], status)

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
    PASSED = {"returncode": 0, "stdout": "=== RUN   TestExample\n--- PASS: TestExample (0.01s)\nPASS\n", "stderr": ""}

    def check(self, build=None, run=None, **kwargs):
        calls = []

        def runner(argv, timeout=None, cwd=None):
            calls.append({"argv": argv, "timeout": timeout, "cwd": cwd})
            if argv[0] == "go":
                return build or {"returncode": 0, "stdout": "", "stderr": ""}
            return run or self.PASSED

        return CANARY.check_offline_contracts(runner=runner, **kwargs), calls

    def test_contracts_build_first_with_their_own_limit(self):
        res, calls = self.check(timeout=7, build_timeout=70)
        self.assertEqual(res["status"], "ok")
        self.assertEqual([c["argv"][:3] == ["go", "test", "-c"] for c in calls], [True, False, True, False])
        self.assertEqual([c["timeout"] for c in calls], [70, 7, 70, 7])
        for build, run in (calls[:2], calls[2:]):
            self.assertEqual(run["argv"][0], build["argv"][4])
            self.assertEqual(run["cwd"], ROOT / build["argv"][5])
            self.assertTrue(run["cwd"].is_dir())
        self.assertIn("buildSeconds", res["details"]["login_status_contracts"])
        self.assertIn("runSeconds", res["details"]["login_status_contracts"])

    def test_contract_patterns_name_tests_that_exist(self):
        for _, package, pattern in CANARY.OFFLINE_CONTRACTS:
            with self.subTest(package=package):
                sources = "\n".join(p.read_text(encoding="utf-8") for p in (ROOT / package).glob("*_test.go"))
                names = re.findall(r"^func (Test\w+)\(", sources, re.M)
                self.assertTrue([n for n in names if re.search(pattern, n)])

    def test_a_slow_build_is_unavailable_and_says_it_was_the_build(self):
        res, calls = self.check(build={"unavailable": "command timed out after 300s"})
        self.assertEqual(res["status"], "unavailable")
        self.assertIn(
            "login_status_contracts: building the tests: command timed out after 300s",
            res["unavailableReasons"],
        )
        self.assertEqual(len(calls), 2)

    def test_a_broken_build_is_drift(self):
        res, _ = self.check(build={"returncode": 1, "stdout": "", "stderr": "example"})
        self.assertEqual(res["status"], "drift")
        self.assertIn("login_status_contracts did not build (exit 1)", res["driftReasons"])

    def test_a_failed_contract_is_drift(self):
        res, _ = self.check(run={"returncode": 1, "stdout": "--- FAIL: TestExample (0.01s)\nFAIL\n", "stderr": ""})
        self.assertEqual(res["status"], "drift")
        self.assertIn("login_status_contracts failed (exit 1)", res["driftReasons"])

    def test_contracts_drift_when_zero_tests_matched(self):
        res, _ = self.check(run={"returncode": 0, "stdout": "testing: warning: no tests to run\nPASS\n", "stderr": ""})
        self.assertEqual(res["status"], "drift")
        self.assertEqual(len(res["driftReasons"]), 2)

    def test_contracts_unavailable_when_go_missing(self):
        res, _ = self.check(build={"unavailable": "executable not found: go"})
        self.assertEqual(res["status"], "unavailable")


class SessionpipeProgramTests(unittest.TestCase):
    RECORDED = "0.20.1"
    NEWER = "0.20.2"
    PASSED = {
        "returncode": 0,
        "stdout": "=== RUN   TestRealProgramExample\n--- PASS: TestRealProgramExample (0.01s)\nPASS\n",
        "stderr": "",
    }
    FAILED = {
        "returncode": 1,
        "stdout": "--- FAIL: TestRealProgramExample (0.01s)\n    --- FAIL: TestRealProgramExample/devin (0.01s)\nFAIL\n",
        "stderr": "",
    }

    def check(self, latest=RECORDED, installed=None, version=None, build=None, run=None, registry_error=None,
              record='{Adapter: "sessionpipe", MinVersion: "0.18.0", Inspected: []string{"0.18.2", "0.20.1"}},'):
        calls = []

        def runner(argv, timeout=None, env=None, cwd=None):
            calls.append({"argv": argv, "timeout": timeout, "env": env, "cwd": cwd})
            if argv[0] == "go":
                return build or {"returncode": 0, "stdout": "", "stderr": ""}
            if argv[1:] == ["--version"]:
                return version or {"returncode": 0, "stdout": f"{installed or latest}\n", "stderr": ""}
            return run or self.PASSED

        def opener(req, timeout=15):
            self.assertEqual(req.full_url, "https://registry.npmjs.org/sessionpipe/latest")
            if registry_error:
                raise registry_error
            return FakeHTTPResponse(200, {"version": latest})

        with tempfile.TemporaryDirectory() as root:
            path = Path(root, "tested_versions.go")
            path.write_text("var AdapterTestedVersions = []TestedVersions{\n" + record + "\n}\n", encoding="utf-8")
            with mock.patch.dict(os.environ, {"GH_TOKEN": "fictional", "EXAMPLE_API_KEY": "fictional"}):
                res = CANARY.check_sessionpipe_program(
                    program="/fictional/bin/sessionpipe", tested_versions_path=path,
                    timeout=9, build_timeout=90, opener=opener, runner=runner,
                )
        return res, calls

    def test_the_recorded_version_with_passing_tests_is_ok(self):
        res, calls = self.check()
        self.assertEqual(res["status"], "ok")
        self.assertEqual(res["details"]["installed"], self.RECORDED)
        self.assertTrue(res["details"]["testsPassed"])
        version, build, run = calls
        self.assertEqual(version["argv"], ["/fictional/bin/sessionpipe", "--version"])
        self.assertEqual(sorted(version["env"]), ["HOME", "PATH", "SESSIONPIPE_NO_UPDATE_CHECK"])
        self.assertEqual(build["argv"][:3], ["go", "test", "-c"])
        self.assertEqual(build["timeout"], 90)
        self.assertEqual(run["argv"][0], build["argv"][4])
        self.assertEqual(run["argv"][-2:], ["-test.run", CANARY.SESSIONPIPE_TESTS_PATTERN])
        self.assertEqual(run["timeout"], 9)
        self.assertEqual(run["cwd"], ROOT / CANARY.SESSIONPIPE_TESTS_PACKAGE)

    def test_the_tests_get_the_program_must_not_skip_and_get_no_token(self):
        _, calls = self.check()
        env = calls[-1]["env"]
        self.assertEqual(env[CANARY.SESSIONPIPE_PROGRAM_ENV], "/fictional/bin/sessionpipe")
        self.assertEqual(env[CANARY.SESSIONPIPE_REQUIRED_ENV], "1")
        self.assertEqual(env["LOOPTENDER_SESSIONPIPE_PROGRAM_SERVICE"], "1")
        self.assertNotIn("GH_TOKEN", env)
        self.assertNotIn("EXAMPLE_API_KEY", env)

    def test_the_pattern_and_the_variables_name_what_exists(self):
        package = ROOT / CANARY.SESSIONPIPE_TESTS_PACKAGE
        sources = "\n".join(p.read_text(encoding="utf-8") for p in package.glob("*_test.go"))
        names = re.findall(r"^func (Test\w+)\(", sources, re.M)
        self.assertGreaterEqual(len([n for n in names if re.search(CANARY.SESSIONPIPE_TESTS_PATTERN, n)]), 3)
        helper = (ROOT / "internal/testsessionpipe/testsessionpipe.go").read_text(encoding="utf-8")
        self.assertIn(f'"{CANARY.SESSIONPIPE_PROGRAM_ENV}"', helper)
        self.assertIn(f'"{CANARY.SESSIONPIPE_REQUIRED_ENV}"', helper)

    def test_the_real_record_names_an_inspected_sessionpipe_version(self):
        record = CANARY.load_tested_versions()[CANARY.SESSIONPIPE_ADAPTER]
        self.assertTrue(CANARY.newest_recorded(record["inspected"]))

    def test_a_newer_version_that_passes_is_a_note_and_not_drift(self):
        res, _ = self.check(latest=self.NEWER)
        self.assertEqual(res["status"], "newer")
        self.assertEqual(res["driftReasons"], [])
        self.assertEqual(res["newerNotes"], [
            "sessionpipe 0.20.2 is newer than recorded (newest recorded: 0.20.1);"
            " the real-program tests passed against it; the record is unchanged"
        ])
        self.assertEqual(CANARY.compute_overall_status([res]), "ok")

    def test_a_newer_version_that_fails_is_drift_and_names_the_tests(self):
        res, _ = self.check(latest=self.NEWER, run=self.FAILED)
        self.assertEqual(res["status"], "drift")
        self.assertEqual(res["driftReasons"], [
            "the real-program tests failed against sessionpipe 0.20.2 (exit 1): TestRealProgramExample"
        ])
        self.assertEqual(res["details"]["failedTests"], ["TestRealProgramExample", "TestRealProgramExample/devin"])
        self.assertFalse(res["details"]["testsPassed"])

    def test_the_recorded_version_that_fails_is_drift(self):
        res, _ = self.check(run=self.FAILED)
        self.assertEqual(res["status"], "drift")

    def test_no_matched_test_is_drift(self):
        res, _ = self.check(run={"returncode": 0, "stdout": "testing: warning: no tests to run\nPASS\n", "stderr": ""})
        self.assertEqual(res["driftReasons"], ["the real-program tests matched no test against sessionpipe 0.20.1"])

    def test_tests_that_ran_on_another_version_than_the_published_one_are_unavailable(self):
        for latest in (self.RECORDED, self.NEWER):
            with self.subTest(latest=latest):
                res, _ = self.check(latest=latest, installed="0.18.2")
                self.assertEqual(res["status"], "unavailable")
                self.assertEqual(res["unavailableReasons"], [
                    f"the real-program tests ran on sessionpipe 0.18.2, not the published {latest}"
                ])

    def test_an_older_unrecorded_version_is_drift(self):
        res, _ = self.check(latest="0.19.0")
        self.assertEqual(res["status"], "drift")
        self.assertIn("not a recorded inspected version (0.18.2, 0.20.1)", res["driftReasons"][0])

    def test_a_missing_program_is_unavailable_and_runs_nothing_else(self):
        res, calls = self.check(version={"unavailable": "executable not found: /fictional/bin/sessionpipe"})
        self.assertEqual(res["status"], "unavailable")
        self.assertEqual(len(calls), 1)

    def test_a_program_that_prints_no_version_is_drift(self):
        res, calls = self.check(version={"returncode": 0, "stdout": "example\n", "stderr": ""})
        self.assertEqual(res["driftReasons"], ["sessionpipe --version printed no version (exit 0)"])
        self.assertEqual(len(calls), 1)

    def test_a_registry_failure_is_unavailable_and_failing_tests_are_still_drift(self):
        error = urllib.error.URLError("fictional outage")
        res, calls = self.check(registry_error=error)
        self.assertEqual(res["status"], "unavailable")
        self.assertEqual(len(calls), 3)
        res, _ = self.check(registry_error=error, run=self.FAILED)
        self.assertEqual(res["status"], "drift")

    def test_a_slow_build_or_run_is_unavailable(self):
        res, _ = self.check(build={"unavailable": "command timed out after 90s"})
        self.assertEqual(res["unavailableReasons"], ["building the real-program tests: command timed out after 90s"])
        res, _ = self.check(run={"unavailable": "command timed out after 9s"})
        self.assertEqual(res["unavailableReasons"], [
            "the real-program tests against sessionpipe 0.20.1: command timed out after 9s"
        ])

    def test_a_broken_build_is_drift(self):
        res, _ = self.check(build={"returncode": 1, "stdout": "", "stderr": "example"})
        self.assertEqual(res["driftReasons"], ["the real-program tests did not build (exit 1)"])

    def test_a_record_without_an_inspected_version_is_drift(self):
        res, calls = self.check(record='{Adapter: "sessionpipe", MinVersion: "0.18.0"},')
        self.assertEqual(res["driftReasons"], ["tested_versions.go records no inspected sessionpipe version"])
        self.assertEqual(calls, [])


class WholeRunTests(unittest.TestCase):
    RECORDED = "2.1.100"
    NEWER = "2.1.101"

    def make_issue(self):
        return {
            "number": 7,
            "title": CANARY.ISSUE_TITLE,
            "body": CANARY.CANARY_MARKER,
            "labels": [{"name": CANARY.ISSUE_LABEL}],
            "state": "open",
        }

    def run_canary(self, latest=NEWER, installed=None, help_text=None, contracts=None, acp=None,
                   previous=None, open_issues=(), flags=("--check-cli-help", "--check-contracts"), sync=True,
                   sessionpipe=None):
        tested = {
            "claude": {"exact": [self.RECORDED], "unpinned": False},
            "codex": {"exact": [], "unpinned": True},
        }
        outputs = make_full_help_outputs()
        outputs["claude_version"]["stdout"] = f"{installed or latest} (Claude Code)\n"
        if help_text is not None:
            outputs["claude_help"]["stdout"] = help_text
        contracts = contracts or {
            "name": "offline_contracts", "status": "ok", "details": {}, "driftReasons": [], "unavailableReasons": [],
        }
        transport = FakeGitHubTransport(open_issues=list(open_issues))
        issue_opener = CANARY.sync_github_issue
        with tempfile.TemporaryDirectory() as root:
            argv = ["--json", "--repo", "example/repo", *flags]
            if sync:
                argv.append("--sync-issue")
            if previous is not None:
                path = Path(root, "previous.json")
                path.write_text(previous if isinstance(previous, str) else json.dumps(previous), encoding="utf-8")
                argv += ["--previous-report", str(path)]
            summary = Path(root, "summary.md")
            out = io.StringIO()
            with (
                mock.patch.object(CANARY, "check_npm_versions", lambda **_: CANARY.evaluate_npm_versions(
                    tested, {"claude": latest, "codex": "0.100.0"})),
                mock.patch.object(CANARY, "check_cli_help", lambda **_: CANARY.evaluate_cli_help(outputs)),
                mock.patch.object(CANARY, "check_acp_schema", lambda **_: acp or CANARY.evaluate_acp_schema(make_valid_acp_schema())),
                mock.patch.object(CANARY, "check_offline_contracts", lambda **_: json.loads(json.dumps(contracts))),
                mock.patch.object(CANARY, "check_sessionpipe_program", lambda **_: json.loads(json.dumps(sessionpipe))),
                mock.patch.object(CANARY, "sync_github_issue", lambda *a, **k: issue_opener(*a, **k, opener=transport)),
                mock.patch.dict(os.environ, {"GH_TOKEN": "fictional"}),
                mock.patch("sys.stdout", out),
            ):
                self.assertEqual(CANARY.main([*argv, "--summary-out", str(summary)]), 0)
            return json.loads(out.getvalue()), summary.read_text(encoding="utf-8"), transport

    def unavailable_contracts(self, reason="login_status_contracts: command timed out after 120s"):
        return {
            "name": "offline_contracts", "status": "unavailable", "details": {},
            "driftReasons": [], "unavailableReasons": [reason],
        }

    def test_newer_version_with_passing_checks_opens_nothing(self):
        report, summary, transport = self.run_canary()
        self.assertEqual(report["status"], "ok")
        self.assertEqual(report["issueSync"]["action"], "no_open_issue")
        self.assertEqual([r["method"] for r in transport.requests], ["GET"])
        self.assertIn(
            "| `npm_versions` | `newer` | @anthropic-ai/claude-code 2.1.101 is newer than recorded,"
            " not tested (newest recorded: 2.1.100) |",
            summary,
        )

    SESSIONPIPE_FLAGS = ("--check-cli-help", "--check-contracts", "--check-sessionpipe")

    def sessionpipe_check(self, status, drift=(), unavailable=(), newer=()):
        return {
            "name": "sessionpipe_program", "status": status, "details": {"installed": "0.20.2"},
            "driftReasons": list(drift), "unavailableReasons": list(unavailable), "newerNotes": list(newer),
        }

    def test_a_newer_sessionpipe_that_passes_opens_nothing_and_holds_nothing_open(self):
        note = "sessionpipe 0.20.2 is newer than recorded (newest recorded: 0.20.1); the real-program tests passed against it; the record is unchanged"
        check = self.sessionpipe_check("newer", newer=[note])
        report, summary, transport = self.run_canary(flags=self.SESSIONPIPE_FLAGS, sessionpipe=check)
        self.assertEqual(report["status"], "ok")
        self.assertEqual([r["method"] for r in transport.requests], ["GET"])
        self.assertIn(f"| `sessionpipe_program` | `newer` | {note} |", summary)
        report, _, _ = self.run_canary(flags=self.SESSIONPIPE_FLAGS, sessionpipe=check, open_issues=[self.make_issue()])
        self.assertEqual(report["issueSync"]["action"], "closed")

    def test_a_passing_sessionpipe_is_named_in_the_summary(self):
        _, summary, _ = self.run_canary(flags=self.SESSIONPIPE_FLAGS, sessionpipe=self.sessionpipe_check("ok"))
        self.assertIn("| `sessionpipe_program` | `ok` | sessionpipe=0.20.2; the real-program tests passed against it |", summary)

    def test_a_failing_sessionpipe_uses_the_one_canary_issue_and_nothing_else(self):
        reason = "the real-program tests failed against sessionpipe 0.20.2 (exit 1): TestRealProgramExample"
        check = self.sessionpipe_check("drift", drift=[reason])
        report, _, transport = self.run_canary(flags=self.SESSIONPIPE_FLAGS, sessionpipe=check)
        self.assertEqual(report["issueSync"]["action"], "opened")
        writes = [r for r in transport.requests if r["method"] != "GET"]
        self.assertEqual(
            [(r["method"], r["url"].split("/repos/example/repo/")[1]) for r in writes],
            [("POST", "labels"), ("POST", "issues")],
        )
        self.assertEqual(writes[1]["body"]["title"], CANARY.ISSUE_TITLE)
        self.assertEqual(writes[1]["body"]["labels"], [CANARY.ISSUE_LABEL])
        self.assertIn(reason, writes[1]["body"]["body"])
        report, _, transport = self.run_canary(
            flags=self.SESSIONPIPE_FLAGS, sessionpipe=check, open_issues=transport.open_issues)
        self.assertEqual(report["issueSync"]["action"], "unchanged")
        self.assertEqual([r["method"] for r in transport.requests], ["GET"])

    def test_a_failing_sessionpipe_on_a_run_that_does_not_sync_sends_nothing(self):
        check = self.sessionpipe_check("drift", drift=["the real-program tests failed against sessionpipe 0.20.2 (exit 1)"])
        report, summary, transport = self.run_canary(flags=self.SESSIONPIPE_FLAGS, sessionpipe=check, sync=False)
        self.assertEqual(report["status"], "drift")
        self.assertNotIn("issueSync", report)
        self.assertEqual(transport.requests, [])
        self.assertIn("| `sessionpipe_program` | `drift` |", summary)

    def test_an_unavailable_sessionpipe_leaves_the_issue_as_it_is(self):
        check = self.sessionpipe_check("unavailable", unavailable=["sessionpipe --version: executable not found: sessionpipe"])
        report, _, transport = self.run_canary(
            flags=self.SESSIONPIPE_FLAGS, sessionpipe=check, open_issues=[self.make_issue()])
        self.assertEqual(report["issueSync"]["action"], "deferred_unavailable")
        self.assertEqual(transport.requests, [])

    def test_newer_version_with_passing_checks_does_not_hold_an_issue_open(self):
        report, _, transport = self.run_canary(open_issues=[self.make_issue()])
        self.assertEqual(report["issueSync"]["action"], "closed")
        comment = [r for r in transport.requests if r["method"] == "POST"][0]["body"]["body"]
        self.assertIn("newer than recorded, not tested", comment)
        self.assertNotIn("All upstream canary checks passed", comment)

    def test_newer_version_with_a_missing_flag_still_opens(self):
        report, _, _ = self.run_canary(help_text="Usage: claude [options]\n")
        self.assertEqual(report["status"], "drift")
        self.assertEqual(report["issueSync"]["action"], "opened")

    def test_newer_version_with_a_failed_contract_still_opens(self):
        failed = {
            "name": "offline_contracts", "status": "drift", "details": {},
            "driftReasons": ["login_status_contracts failed (exit 1)"], "unavailableReasons": [],
        }
        report, _, _ = self.run_canary(contracts=failed)
        self.assertEqual(report["issueSync"]["action"], "opened")

    def test_older_version_still_opens(self):
        report, _, _ = self.run_canary(latest="2.1.99")
        self.assertEqual(report["issueSync"]["action"], "opened")

    def test_newer_version_whose_own_flags_were_not_checked_closes_nothing(self):
        for kwargs, reason in (
            ({"installed": self.RECORDED}, "the flags were checked on claude 2.1.100, not 2.1.101"),
            ({"flags": ("--check-contracts",)}, "the flags of claude 2.1.101 were not checked"),
            ({"flags": ("--check-cli-help",)}, "the offline contracts were not run"),
        ):
            with self.subTest(reason=reason):
                report, summary, transport = self.run_canary(open_issues=[self.make_issue()], **kwargs)
                self.assertEqual(report["status"], "unavailable")
                self.assertEqual(report["issueSync"]["action"], "deferred_unavailable")
                self.assertEqual(transport.requests, [])
                self.assertIn(reason, summary)

    def test_a_check_that_could_not_run_twice_in_a_row_opens_once(self):
        first, summary, transport = self.run_canary(contracts=self.unavailable_contracts())
        self.assertEqual(first["status"], "unavailable")
        self.assertEqual(transport.requests, [])
        self.assertIn("**Previous run**: no report to compare with", summary)

        second, summary, transport = self.run_canary(contracts=self.unavailable_contracts(), previous=first)
        self.assertEqual(second["status"], "drift")
        self.assertEqual(second["issueSync"]["action"], "opened")
        self.assertIn("could not run twice in a row", summary)
        self.assertNotIn("Previous run", summary)

        third, _, _ = self.run_canary(
            contracts=self.unavailable_contracts("another reason"), previous=second, open_issues=transport.open_issues)
        self.assertEqual(third["issueSync"]["action"], "unchanged")

    def test_two_different_checks_that_could_not_run_are_not_twice(self):
        first, _, _ = self.run_canary(contracts=self.unavailable_contracts())
        acp = {"name": "acp_registry_schema", "status": "unavailable", "details": {},
               "driftReasons": [], "unavailableReasons": ["example"]}
        second, _, transport = self.run_canary(acp=acp, previous=first)
        self.assertEqual(second["status"], "unavailable")
        self.assertEqual(transport.requests, [])

    def test_an_unreadable_previous_report_is_no_previous_report(self):
        for previous in ("", "not json", "[]", '{"checks": 1}', '{"checks": ["example"]}'):
            with self.subTest(previous=previous):
                report, _, _ = self.run_canary(contracts=self.unavailable_contracts(), previous=previous)
                self.assertEqual(report["status"], "unavailable")

    def test_without_sync_nothing_is_asked_of_github(self):
        report, _, transport = self.run_canary(latest="2.1.99", open_issues=[self.make_issue()], sync=False)
        self.assertEqual(report["status"], "drift")
        self.assertNotIn("issueSync", report)
        self.assertEqual(transport.requests, [])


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
        self.assertIn("timeout-minutes: 20", wf)
        self.assertIn("actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1", wf)
        self.assertIn("actions/setup-go@b7ad1dad31e06c5925ef5d2fc7ad053ef454303e", wf)
        self.assertIn("actions/setup-node@949feb2413d6458794dcd2491c4babbbce0c15c1", wf)
        self.assertIn("default: false", wf)
        self.assertIn("actions: read", wf)
        self.assertIn("group: upstream-canary-${{ github.ref }}", wf)
        self.assertIn(
            "SYNC_ISSUE: ${{ github.event_name == 'schedule' ||"
            " (inputs.sync_issue == true && github.ref == 'refs/heads/main') }}",
            wf,
        )
        self.assertIn('--previous-report "$RUNNER_TEMP/previous/upstream-canary-report.json"', wf)
        self.assertIn("name: upstream-canary-report\n", wf)
        self.assertIn(
            'npm install --prefix "$RUNNER_TEMP/canary-sessionpipe" --ignore-scripts --no-audit --no-fund --no-save sessionpipe@latest',
            wf,
        )
        self.assertIn('--check-sessionpipe\n            --sessionpipe-prefix "$RUNNER_TEMP/canary-sessionpipe"', wf)


if __name__ == "__main__":
    unittest.main()
