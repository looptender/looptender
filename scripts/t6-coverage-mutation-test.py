#!/usr/bin/env python3
import contextlib
import importlib.util
import io
import json
import subprocess
import tempfile
import unittest
from unittest import mock
from pathlib import Path

SCRIPT = Path(__file__).with_name("t6-coverage-mutation.py")
REPO_ROOT = SCRIPT.resolve().parent.parent

spec = importlib.util.spec_from_file_location("t6_coverage_mutation", SCRIPT)
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)


class FakeCompletedProcess:
    def __init__(self, returncode=0, stdout="", stderr=""):
        self.returncode = returncode
        self.stdout = stdout
        self.stderr = stderr


class CoverFuncParserTests(unittest.TestCase):
    def test_valid_output(self):
        sample = "\n".join(
            [
                "github.com/looptender/looptender/internal/decide/decide.go:10:\tDecide\t\t100.0%",
                "github.com/looptender/looptender/internal/decide/decide.go:42:\tHelper\t\t0.0%",
                "github.com/looptender/looptender/internal/decide/hold_at.go:20:\tdecideQuotaHold\t87.5%",
                "total:\t\t\t\t\t\t(statements)\t\t\t95.7%",
            ]
        )
        total, funcs = mod.parse_cover_func_output(sample)
        self.assertEqual(total, 95.7)
        self.assertEqual(len(funcs), 3)
        self.assertEqual(funcs[0].function, "Decide")
        self.assertEqual(funcs[0].percent, 100.0)
        self.assertEqual(funcs[1].percent, 0.0)
        self.assertEqual(funcs[2].function, "decideQuotaHold")
        self.assertEqual(funcs[2].percent, 87.5)

    def test_missing_total_raises(self):
        sample = "github.com/looptender/looptender/internal/decide/decide.go:10:\tDecide\t100.0%\n"
        with self.assertRaises(ValueError):
            mod.parse_cover_func_output(sample)

    def test_duplicate_total_raises(self):
        sample = "total:\t(statements)\t90.0%\ntotal:\t(statements)\t91.0%\n"
        with self.assertRaises(ValueError):
            mod.parse_cover_func_output(sample)

    def test_malformed_line_raises(self):
        sample = "not a valid cover line\ntotal:\t(statements)\t90.0%\n"
        with self.assertRaises(ValueError):
            mod.parse_cover_func_output(sample)

    def test_empty_output_raises(self):
        with self.assertRaises(ValueError):
            mod.parse_cover_func_output("   \n\n")


class SnippetMatcherTests(unittest.TestCase):
    def test_unique_match_applies_cleanly(self):
        src = "func a() {\n\tif c.Stop {\n\t\treturn true\n\t}\n}\n"
        out = mod.apply_unique_snippet(src, "if c.Stop {", "if false && c.Stop {")
        self.assertIn("if false && c.Stop {", out)
        self.assertNotIn("\tif c.Stop {", out)

    def test_missing_snippet_refused(self):
        with self.assertRaises(mod.SnippetError):
            mod.apply_unique_snippet("func a() {}\n", "if c.Stop {", "if false {")

    def test_ambiguous_snippet_refused(self):
        src = "if c.Stop {}\nif c.Stop {}\n"
        with self.assertRaises(mod.SnippetError):
            mod.apply_unique_snippet(src, "if c.Stop {", "if false {")

    def test_empty_or_noop_snippet_refused(self):
        with self.assertRaises(mod.SnippetError):
            mod.apply_unique_snippet("abc", "", "def")
        with self.assertRaises(mod.SnippetError):
            mod.apply_unique_snippet("abc", "abc", "abc")


def events(*actions, package="example.com/fake/internal/decide"):
    lines = []
    for action in actions:
        event = {"Action": action, "Package": package}
        if action.startswith("test_"):
            event.update(Action=action[5:], Test="TestPrivate")
        if action == "output":
            event["Output"] = "private diagnostic"
        lines.append(json.dumps(event))
    return "\n".join(lines) + "\n"


PASS = events("start", "test_run", "test_pass", "pass")
FAIL = events("start", "test_run", "output", "test_fail", "fail")
BUILD = (
    '{"Action":"build-output","ImportPath":"example.com/fake","Output":"private diagnostic"}\n'
    '{"Action":"build-fail","ImportPath":"example.com/fake"}\n'
    + events("start", "fail")
)


class ClassificationAndExitCodeTests(unittest.TestCase):
    def run_cli(self, baseline, mutant=None, strict=False, *, adapter=None, select=True, timeout=None):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            spec = mod.ADAPTER_PROBES[adapter] if adapter else mod.CURATED_MUTANTS[0]
            package = f"internal/adapter/{adapter}" if adapter else "internal/decide"
            test_target = f"./{package}" if adapter else "./internal/decide/..."
            target = root / spec.rel_path
            target.parent.mkdir(parents=True)
            target.write_text(spec.target)
            report = root / "report.md"
            args = ["--mode", "mutation", "--repo-root", tmp,
                    "--json", "--markdown-out", str(report)]
            if adapter:
                args.extend(["--mutation-target", adapter])
            if select:
                args.extend(["--mutants", spec.id])
            if timeout is not None:
                args.extend(["--timeout", str(timeout)])
            if strict:
                args.append("--fail-on-survivor")
            calls = []

            def runner(cmd, cwd, **kwargs):
                if cmd[0] == "git":
                    return FakeCompletedProcess()
                self.assertEqual(cmd, ["go", "test", "-json", "-count=1", test_target])
                self.assertEqual(kwargs["timeout"], timeout or (300 if adapter == "runner" else 60))
                self.assertNotEqual(Path(cwd).resolve(), root.resolve())
                self.assertEqual(target.read_text(), spec.target)
                calls.append((Path(cwd) / spec.rel_path).read_text())
                result = baseline if len(calls) == 1 else mutant
                if isinstance(result, Exception):
                    raise result
                status, stdout = result
                return FakeCompletedProcess(status, stdout.replace("internal/decide", package), "private diagnostic")

            output = io.StringIO()
            with mock.patch.object(subprocess, "run", runner), contextlib.redirect_stdout(output):
                code = mod.main(args)
            self.assertEqual(calls, [spec.target] + ([spec.replacement] if mutant else []))
            self.assertEqual(target.read_text(), spec.target)
            md = report.read_text()
            for token in ("private diagnostic", "TestPrivate", tmp):
                self.assertNotIn(token, output.getvalue() + md)
            mutation = json.loads(output.getvalue())["mutation"]
            self.assertEqual(mutation["target"], test_target)
            self.assertTrue(mutation["worktree_check"]["files_unchanged"])
            self.assertIn(f"Mutation Evidence (`{package}`)", md)
            self.assertIn(mutation["baseline"], md)
            return code, mutation, md

    def test_adapter_campaigns(self):
        for adapter, expected_id in [
            ("process", "process_unknown_exit"),
            ("sessionpipe", "sessionpipe_future_start"),
            ("bb", "bb_unique_connected_host"),
            ("runner", "runner_checked_version"),
        ]:
            for select in (False, True):
                with self.subTest(adapter=adapter, select=select):
                    code, mutation, md = self.run_cli(
                        (0, PASS), (1, FAIL), adapter=adapter, select=select, timeout=7 if select else None
                    )
                    self.assertEqual(code, 0)
                    self.assertEqual([r["id"] for r in mutation["results"]], [expected_id])
                    self.assertEqual(mutation["summary"]["kill_rate_percent"], 100.0)
                    self.assertIn("**1/1 (100.0%)**", md)

    def test_adapter_incomplete_evidence(self):
        for baseline, mutant, status in [
            ((1, FAIL), None, "failed"),
            ((0, PASS), (1, BUILD), "build_error"),
            ((0, PASS), (1, FAIL.replace("TestPrivate", "TestOther")), "evidence_error"),
            ((0, PASS), subprocess.TimeoutExpired("go", 7), "timeout"),
        ]:
            with self.subTest(status=status):
                code, mutation, md = self.run_cli(baseline, mutant, True, adapter="runner")
                self.assertEqual(code, 1)
                self.assertEqual(mutation["baseline"], "passed" if mutant else "failed")
                self.assertEqual([r["status"] for r in mutation["results"]], [status] if mutant else [])
                self.assertIsNone(mutation["summary"]["kill_rate_percent"])
                self.assertIn("unavailable", md)

    def test_invalid_selection_before_any_command(self):
        for args in [
            ["--mutation-target", "../process"],
            ["--mutation-target", "bb,runner"],
            ["--mutation-target=-exec=example"],
            ["--mutation-target", "process", "--mutation-target", "bb"],
            ["--mutation-target", "process", "--mutants", "runner_checked_version"],
            ["--mutation-target", "bb", "--mutants", "bb_unique_connected_host", "stop_precedence"],
            ["--mutants", "process_unknown_exit"],
            ["--mutation-target", "bb", "--mutants", "stop_precedence", "--mutants", "bb_unique_connected_host"],
            ["--mutation-target", "runner", "--mutants", "runner_checked_version", "runner_checked_version"],
            ["--mode", "coverage", "--mutation-target", "bb"],
            ["--mutation-target", "runner", "--timeout", "0"],
            ["--packages=./internal/decide,-exec=example"],
        ]:
            with self.subTest(args=args), mock.patch.object(subprocess, "run") as run:
                with contextlib.redirect_stderr(io.StringIO()):
                    try:
                        code = mod.main(args)
                    except SystemExit as err:
                        code = err.code
                self.assertEqual(code, 2)
                run.assert_not_called()

    def test_default_selection_and_order(self):
        args = mod.parse_args(["--mutants", "stop_precedence", "--mutants", "pause_precedence"])
        self.assertEqual(args.mutants, ["pause_precedence"])
        self.assertEqual(mod.select_mutants(None, args.campaign), list(mod.CURATED_MUTANTS))
        self.assertEqual(mod.select_mutants(["pause_precedence", "stop_precedence"]),
                         [mod.CURATED_MUTANTS[1], mod.CURATED_MUTANTS[0]])

    def test_cli_outcomes(self):
        for result, status, default, strict in [
            ((1, FAIL), "killed", 0, 0),
            ((1, BUILD), "build_error", 1, 1),
            ((0, PASS), "survived", 0, 1),
            (subprocess.TimeoutExpired("go", 5), "timeout", 0, 1),
            (OSError("private diagnostic"), "evidence_error", 1, 1),
        ]:
            for flag, expected in [(False, default), (True, strict)]:
                with self.subTest(status=status, strict=flag):
                    code, mutation, md = self.run_cli((0, PASS), result, flag)
                    self.assertEqual(code, expected)
                    self.assertEqual(mutation["baseline"], "passed")
                    self.assertEqual(mutation["results"][0]["status"], status)
                    self.assertEqual(mutation["summary"][status], 1)
                    self.assertEqual(mutation["summary"]["killed"], int(status == "killed"))
                    self.assertIn(status, md)
                    if default:
                        self.assertIsNone(mutation["summary"]["kill_rate_percent"])
                        self.assertIn("unavailable", md)

    def test_no_mutants_after_bad_baseline(self):
        for result in [(1, FAIL), (1, BUILD), (0, ""), (0, "invalid"), (0, FAIL),
                       (0, events("start", "pass")), subprocess.TimeoutExpired("go", 5)]:
            with self.subTest(result=result):
                code, mutation, md = self.run_cli(result)
                self.assertEqual(code, 1)
                self.assertNotEqual(mutation["baseline"], "passed")
                self.assertEqual(mutation["results"], [])
                self.assertIn("unavailable", md)

    def test_inconsistent_or_missing_mutant_evidence(self):
        for result in [(1, ""), (0, ""), (1, FAIL + "bad"), (1, FAIL + BUILD),
                       (1, events("start", "fail")), (1, events("start", "test_fail", "fail")),
                       (1, events("start", "test_run", "test_fail")), (2, FAIL),
                       (0, FAIL), (1, PASS), (0, events("start", "test_run", "test_skip", "pass")),
                       (1, FAIL + events("start", "fail", package="other")),
                       (0, PASS.replace("fake", "other")), (1, FAIL.replace("TestPrivate", "TestOther")),
                       (1, FAIL.replace('"Action": "fail"', '"Action": "pass", "Action": "fail"')),
                       (1, FAIL.replace('"Action": "fail"', '"FailedBuild": "other", "Action": "fail"')),
                       (1, FAIL.replace('"Action": "fail"', '"Elapsed": NaN, "Action": "fail"')),
                       (1, FAIL.replace("TestPrivate", " ")), (0, PASS + "[]")]:
            with self.subTest(result=result):
                code, mutation, md = self.run_cli((0, PASS), result)
                self.assertEqual(code, 1)
                self.assertEqual(mutation["summary"]["killed"], 0)
                self.assertIn("unavailable", md)

    def test_empty_or_missing_mutation_report_fails(self):
        for mutation in [None, {}, {"baseline": "passed", "results": []}]:
            report = {"mode": "mutation", "mutation": mutation}
            self.assertEqual(mod.determine_exit_code(report, False), 1)

    def test_coverage_error_exits_nonzero(self):
        report = {
            "mode": "coverage",
            "coverage": [
                {"package": "./internal/decide", "status": "error"},
            ],
        }
        self.assertEqual(mod.determine_exit_code(report, fail_on_survivor=False), 1)


class IsolatedMutationRunnerTests(unittest.TestCase):
    def test_mutation_runs_in_isolated_temp_copy_and_leaves_repo_untouched(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)
            (repo / "go.mod").write_text("module example.com/fake\n\ngo 1.24\n", encoding="utf-8")
            target = repo / "internal" / "decide" / "decide.go"
            target.parent.mkdir(parents=True)
            original = "package decide\nfunc stopCheck(s bool) bool {\n\tif s {\n\t\treturn true\n\t}\n\treturn false\n}\n"
            target.write_text(original, encoding="utf-8")

            mutants = (
                mod.MutantSpec("m_killed", "stop invariant", "internal/decide/decide.go", "if s {", "if false && s {"),
                mod.MutantSpec("m_survived", "return invariant", "internal/decide/decide.go", "return false", "return true"),
                mod.MutantSpec("m_timeout", "true invariant", "internal/decide/decide.go", "return true", "return false"),
                mod.MutantSpec("m_missing", "missing invariant", "internal/decide/decide.go", "if missing {", "if false {"),
            )
            seen_cwds: list[Path] = []
            seen_contents: list[str] = []

            def fake_runner(cmd, cwd, capture_output, text, timeout):
                if cmd[:2] == ["git", "status"]:
                    return FakeCompletedProcess(returncode=0, stdout="")
                cwd_path = Path(cwd)
                seen_cwds.append(cwd_path)
                content = (cwd_path / "internal" / "decide" / "decide.go").read_text(encoding="utf-8")
                seen_contents.append(content)
                if "if false && s {" in content:
                    return FakeCompletedProcess(returncode=1, stdout=FAIL)
                if content == original or "\treturn true\n}\n" in content:
                    return FakeCompletedProcess(returncode=0, stdout=PASS)
                raise subprocess.TimeoutExpired(cmd=cmd, timeout=timeout)

            baseline, results, worktree_check = mod.run_mutation_suite(
                repo,
                mutants=mutants,
                timeout=5,
                runner=fake_runner,
            )

            self.assertEqual(baseline, "passed")
            self.assertEqual(seen_contents[0], original)
            self.assertEqual([r.status for r in results], ["killed", "survived", "timeout", "apply_error"])
            summary = mod.summarize_mutations(results)
            self.assertEqual(summary["killed"], 1)
            self.assertIsNone(summary["kill_rate_percent"])
            self.assertEqual(target.read_text(encoding="utf-8"), original)
            self.assertTrue(worktree_check["files_unchanged"])
            self.assertTrue(worktree_check["git_status_checked"])
            self.assertTrue(worktree_check["git_status_unchanged"])
            self.assertEqual(len(seen_cwds), 4)
            for run_cwd in seen_cwds:
                self.assertNotEqual(run_cwd.resolve(), repo.resolve())
                self.assertFalse(run_cwd.exists())
            self.assertIn("if false && s {", seen_contents[1])
            self.assertNotIn("if false && s {", seen_contents[2])

    def test_verify_worktree_unchanged_detects_drift(self):
        before = {"file_hashes": {"a.go": "111"}, "git_available": True, "git_porcelain": ""}
        after_file = {"file_hashes": {"a.go": "222"}, "git_available": True, "git_porcelain": ""}
        after_git = {"file_hashes": {"a.go": "111"}, "git_available": True, "git_porcelain": " M a.go\n"}
        with self.assertRaises(RuntimeError):
            mod.verify_worktree_unchanged(before, after_file)
        with self.assertRaises(RuntimeError):
            mod.verify_worktree_unchanged(before, after_git)


class CoverageRunnerAndReportTests(unittest.TestCase):
    def test_measure_package_coverage_success_and_error(self):
        with tempfile.TemporaryDirectory() as tmp:
            repo = Path(tmp)

            def ok_runner(cmd, cwd, capture_output, text, timeout):
                if cmd[:2] == ["go", "test"]:
                    return FakeCompletedProcess(returncode=0, stdout=PASS)
                return FakeCompletedProcess(
                    returncode=0,
                    stdout="example.com/p/a.go:10:\tFoo\t100.0%\nexample.com/p/a.go:20:\tBar\t0.0%\ntotal:\t(statements)\t75.5%\n",
                )

            cov = mod.measure_package_coverage(repo, "./internal/decide", runner=ok_runner)
            self.assertEqual(cov.status, "ok")
            self.assertEqual(cov.total_percent, 75.5)
            self.assertEqual(cov.functions_total, 2)
            self.assertEqual(cov.functions_zero, 1)

            def fail_runner(cmd, cwd, capture_output, text, timeout):
                return FakeCompletedProcess(returncode=1, stderr="compile failed")

            err_cov = mod.measure_package_coverage(repo, "./internal/decide", runner=fail_runner)
            self.assertEqual(err_cov.status, "error")
            self.assertIsNone(err_cov.total_percent)
            self.assertIn("compile failed", err_cov.error)

    def test_markdown_and_json_rendering(self):
        report = {
            "mode": "all",
            "git_head": "cafe7216",
            "coverage": [
                {
                    "package": "./internal/decide",
                    "status": "ok",
                    "total_percent": 95.7,
                    "functions_total": 50,
                    "functions_zero": 3,
                    "duration_seconds": 1.25,
                    "error": "",
                }
            ],
            "mutation": {
                "target": "./internal/decide/...",
                "baseline": "passed",
                "summary": {
                    "build_error": 0,
                    "evidence_error": 0,
                    "total": 1,
                    "killed": 1,
                    "survived": 0,
                    "timeout": 0,
                    "apply_error": 0,
                    "kill_rate_percent": 100.0,
                },
                "worktree_check": {
                    "files_unchanged": True,
                    "git_status_checked": True,
                    "git_status_unchanged": True,
                },
                "results": [
                    {
                        "id": "stop_precedence",
                        "invariant": "Control.Stop takes precedence",
                        "rel_path": "internal/decide/decide.go",
                        "status": "killed",
                        "exit_code": 1,
                        "duration_seconds": 1.1,
                        "detail": "FAIL",
                    }
                ],
            },
        }
        md = mod.render_markdown(report)
        self.assertIn("# T6 Coverage and Mutation Evidence", md)
        self.assertIn("`./internal/decide`", md)
        self.assertIn("95.7%", md)
        self.assertIn("**1/1 (100.0%)**", md)
        self.assertIn("`stop_precedence`", md)
        encoded = json.dumps(report)
        self.assertEqual(json.loads(encoded)["git_head"], "cafe7216")


class LiveCuratedMutantsDryCheckTests(unittest.TestCase):
    def test_all_curated_mutants_match_uniquely_in_current_source(self):
        self.assertGreaterEqual(len(mod.CURATED_MUTANTS), 8)
        mutants = [m for campaign in mod.CAMPAIGNS.values() for m in campaign.mutants]
        ids = [m.id for m in mutants]
        self.assertEqual(len(ids), len(set(ids)))
        for mutant in mutants:
            full_path = REPO_ROOT / mutant.rel_path
            self.assertTrue(full_path.is_file(), f"missing target file {mutant.rel_path}")
            source = full_path.read_text(encoding="utf-8")
            mutated = mod.apply_unique_snippet(source, mutant.target, mutant.replacement)
            self.assertNotEqual(mutated, source)


if __name__ == "__main__":
    unittest.main()
