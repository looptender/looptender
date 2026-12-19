#!/usr/bin/env python3
import importlib.util
import json
import subprocess
import tempfile
import unittest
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


class ClassificationAndExitCodeTests(unittest.TestCase):
    def test_classify_mutant_run(self):
        self.assertEqual(mod.classify_mutant_run(1, False, None), "killed")
        self.assertEqual(mod.classify_mutant_run(2, False, None), "killed")
        self.assertEqual(mod.classify_mutant_run(0, False, None), "survived")
        self.assertEqual(mod.classify_mutant_run(None, True, None), "timeout")
        self.assertEqual(mod.classify_mutant_run(None, False, "missing"), "apply_error")

    def test_exit_codes_for_fail_on_survivor(self):
        base = {
            "mode": "mutation",
            "mutation": {
                "summary": {
                    "total": 2,
                    "killed": 2,
                    "survived": 0,
                    "timeout": 0,
                    "apply_error": 0,
                    "kill_rate_percent": 100.0,
                }
            },
        }
        self.assertEqual(mod.determine_exit_code(base, fail_on_survivor=True), 0)

        for bad_field in ("survived", "apply_error", "timeout"):
            report = {
                "mode": "mutation",
                "mutation": {
                    "summary": {
                        "total": 2,
                        "killed": 1,
                        "survived": 1 if bad_field == "survived" else 0,
                        "timeout": 1 if bad_field == "timeout" else 0,
                        "apply_error": 1 if bad_field == "apply_error" else 0,
                        "kill_rate_percent": 50.0,
                    }
                },
            }
            self.assertEqual(mod.determine_exit_code(report, fail_on_survivor=True), 1)
            self.assertEqual(mod.determine_exit_code(report, fail_on_survivor=False), 0)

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
                    return FakeCompletedProcess(returncode=1, stdout="--- FAIL: TestStop")
                if "\treturn true\n}\n" in content:
                    return FakeCompletedProcess(returncode=0, stdout="ok")
                raise subprocess.TimeoutExpired(cmd=cmd, timeout=timeout)

            results, worktree_check = mod.run_mutation_suite(
                repo,
                mutants=mutants,
                timeout=5,
                runner=fake_runner,
            )

            self.assertEqual([r.status for r in results], ["killed", "survived", "timeout", "apply_error"])
            self.assertEqual(target.read_text(encoding="utf-8"), original)
            self.assertTrue(worktree_check["files_unchanged"])
            self.assertTrue(worktree_check["git_status_checked"])
            self.assertTrue(worktree_check["git_status_unchanged"])
            self.assertEqual(len(seen_cwds), 3)
            for run_cwd in seen_cwds:
                self.assertNotEqual(run_cwd.resolve(), repo.resolve())
                self.assertFalse(run_cwd.exists())
            self.assertIn("if false && s {", seen_contents[0])
            self.assertNotIn("if false && s {", seen_contents[1])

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
                    return FakeCompletedProcess(returncode=0, stdout="ok")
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
                "summary": {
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
    def test_all_curated_mutants_match_uniquely_in_current_decide_source(self):
        self.assertGreaterEqual(len(mod.CURATED_MUTANTS), 8)
        ids = [m.id for m in mod.CURATED_MUTANTS]
        self.assertEqual(len(ids), len(set(ids)))
        for mutant in mod.CURATED_MUTANTS:
            full_path = REPO_ROOT / mutant.rel_path
            self.assertTrue(full_path.is_file(), f"missing target file {mutant.rel_path}")
            source = full_path.read_text(encoding="utf-8")
            mutated = mod.apply_unique_snippet(source, mutant.target, mutant.replacement)
            self.assertNotEqual(mutated, source)


if __name__ == "__main__":
    unittest.main()
