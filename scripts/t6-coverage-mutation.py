#!/usr/bin/env python3
import argparse
import dataclasses
import hashlib
import json
import re
import shutil
import subprocess
import sys
import tempfile
import time
from pathlib import Path

DEFAULT_PACKAGES = (
    "./internal/decide",
    "./internal/adapter/bb",
    "./internal/adapter/runner",
    "./internal/adapter/process",
    "./internal/adapter/sessionpipe",
)

DEFAULT_MUTATION_TARGET = "./internal/decide/..."

TOTAL_LINE_RE = re.compile(r"^total:\s+\(statements\)\s+(\d+(?:\.\d+)?)%$")
FUNC_LINE_RE = re.compile(r"^(.+?:\d+:)\s+(\S+)\s+(\d+(?:\.\d+)?)%$")


class SnippetError(ValueError):
    pass


@dataclasses.dataclass(frozen=True)
class MutantSpec:
    id: str
    invariant: str
    rel_path: str
    target: str
    replacement: str


@dataclasses.dataclass(frozen=True)
class CoverageFunc:
    location: str
    function: str
    percent: float


@dataclasses.dataclass(frozen=True)
class PackageCoverage:
    package: str
    status: str
    total_percent: float | None
    functions_total: int
    functions_zero: int
    duration_seconds: float
    error: str = ""


@dataclasses.dataclass(frozen=True)
class MutantResult:
    id: str
    invariant: str
    rel_path: str
    status: str
    exit_code: int | None
    duration_seconds: float
    detail: str = ""


CURATED_MUTANTS = (
    MutantSpec(
        id="stop_precedence",
        invariant="Control.Stop takes precedence over active/idle rules",
        rel_path="internal/decide/decide.go",
        target='\tif c.Stop {\n\t\tif o.State == Active || o.State == Pending {\n\t\t\treturn Decision{Action: Stop, Reason: "stop requested"}, true\n\t\t}\n\t\treturn none("stop requested; session not running"), true\n\t}',
        replacement='\tif false && c.Stop {\n\t\tif o.State == Active || o.State == Pending {\n\t\t\treturn Decision{Action: Stop, Reason: "stop requested"}, true\n\t\t}\n\t\treturn none("stop requested; session not running"), true\n\t}',
    ),
    MutantSpec(
        id="pause_precedence",
        invariant="Control.Paused prevents wakes, nudges, and failover",
        rel_path="internal/decide/decide.go",
        target='\tif c.Paused {\n\t\treturn none("paused"), true\n\t}',
        replacement='\tif false && c.Paused {\n\t\treturn none("paused"), true\n\t}',
    ),
    MutantSpec(
        id="p8_declined_never_failover",
        invariant="P8 Declined(ErrRestricted|ErrRefused) guard stays active",
        rel_path="internal/decide/decide.go",
        target="func Declined(c ErrorClass) bool { return c == ErrRestricted || c == ErrRefused }",
        replacement="func Declined(c ErrorClass) bool { return false }",
    ),
    MutantSpec(
        id="restricted_error_hold",
        invariant="P8 ErrRestricted holds for a person instead of failing over",
        rel_path="internal/decide/decide.go",
        target="\tif o.ErrorClass == ErrRestricted {\n\t\tif in.DeclineAcknowledged {\n\t\t\treturn Decision{Action: Reprompt, Reason: DeclineAcknowledgedReason}\n\t\t}\n\t\treturn Decision{Action: AwaitUser, Reason: RestrictedReason}\n\t}",
        replacement="\tif false && o.ErrorClass == ErrRestricted {\n\t\tif in.DeclineAcknowledged {\n\t\t\treturn Decision{Action: Reprompt, Reason: DeclineAcknowledgedReason}\n\t\t}\n\t\treturn Decision{Action: AwaitUser, Reason: RestrictedReason}\n\t}",
    ),
    MutantSpec(
        id="unknown_never_failover",
        invariant="ErrUnknown never triggers failover",
        rel_path="internal/decide/decide.go",
        target='\tif f.Eligible && o.ErrorClass != ErrUnknown && o.ErrorClass != ErrNone && o.ErrorClass != "" {',
        replacement='\tif f.Eligible && o.ErrorClass != ErrNone && o.ErrorClass != "" {',
    ),
    MutantSpec(
        id="max_sends_exhausted_hold",
        invariant="SendLimitReached (max_sends) holds for a person",
        rel_path="internal/decide/decide.go",
        target="\tif in.SendLimitReached {\n\t\treturn Decision{Action: AwaitUser, Reason: SendLimitReason}, true\n\t}",
        replacement="\tif false && in.SendLimitReached {\n\t\treturn Decision{Action: AwaitUser, Reason: SendLimitReason}, true\n\t}",
    ),
    MutantSpec(
        id="budget_tokens_hold",
        invariant="MaxTokens budget limit holds for a person",
        rel_path="internal/decide/decide.go",
        target="\t\tif in.MaxTokens > 0 && in.LedgerTokens >= in.MaxTokens {\n\t\t\treturn Decision{Action: AwaitUser, Reason: TokenLimitReason, BudgetLimitHold: true}\n\t\t}",
        replacement="\t\tif false && in.MaxTokens > 0 && in.LedgerTokens >= in.MaxTokens {\n\t\t\treturn Decision{Action: AwaitUser, Reason: TokenLimitReason, BudgetLimitHold: true}\n\t\t}",
    ),
    MutantSpec(
        id="budget_cost_hold",
        invariant="MaxCostEstimate budget limit holds for a person",
        rel_path="internal/decide/decide.go",
        target="\t\tif in.MaxCostEstimate > 0 && in.LedgerCostUSD >= in.MaxCostEstimate {\n\t\t\treturn Decision{Action: AwaitUser, Reason: CostLimitReason, BudgetLimitHold: true}\n\t\t}",
        replacement="\t\tif false && in.MaxCostEstimate > 0 && in.LedgerCostUSD >= in.MaxCostEstimate {\n\t\t\treturn Decision{Action: AwaitUser, Reason: CostLimitReason, BudgetLimitHold: true}\n\t\t}",
    ),
    MutantSpec(
        id="deadline_reached_hold",
        invariant="DeadlineReached holds for a person",
        rel_path="internal/decide/decide.go",
        target='\tif in.DeadlineReached {\n\t\treturn Decision{Action: AwaitUser, Reason: "loop deadline reached; revise loop.limits.deadline before resuming"}, true\n\t}',
        replacement='\tif false && in.DeadlineReached {\n\t\treturn Decision{Action: AwaitUser, Reason: "loop deadline reached; revise loop.limits.deadline before resuming"}, true\n\t}',
    ),
    MutantSpec(
        id="hold_at_threshold",
        invariant="decideQuotaHold enforces h.Used >= h.Threshold",
        rel_path="internal/decide/hold_at.go",
        target="\tif h.Used < h.Threshold {\n\t\treturn Decision{}, false\n\t}",
        replacement="\tif h.Used > h.Threshold {\n\t\treturn Decision{}, false\n\t}",
    ),
    MutantSpec(
        id="quota_switch_threshold",
        invariant="decideQuotaSwitch enforces q.HighestUsed >= q.Threshold",
        rel_path="internal/decide/quota_switch.go",
        target="\tif q.HighestUsed < q.Threshold {\n\t\treturn Decision{}, false\n\t}",
        replacement="\tif q.HighestUsed > q.Threshold {\n\t\treturn Decision{}, false\n\t}",
    ),
)


ADAPTER_PROBES = {
    "process": MutantSpec(
        id="process_unknown_exit",
        invariant="Unmapped nonzero status exits default to ErrUnknown",
        rel_path="internal/adapter/process/process.go",
        target="class := decide.ErrUnknown",
        replacement="class := decide.ErrNone",
    ),
    "sessionpipe": MutantSpec(
        id="sessionpipe_future_start",
        invariant="A future start time cannot hold a wake",
        rel_path="internal/adapter/sessionpipe/send.go",
        target="if r.StartedAt.After(now) || !now.Before(until) {",
        replacement="if !now.Before(until) {",
    ),
    "bb": MutantSpec(
        id="bb_unique_connected_host",
        invariant="Choosing by connection requires exactly one connected host",
        rel_path="internal/adapter/bb/concurrency.go",
        target="if connected == 1 {",
        replacement="if connected >= 1 {",
    ),
    "runner": MutantSpec(
        id="runner_checked_version",
        invariant="Session cost differences require a checked version",
        rel_path="internal/adapter/runner/session_cost.go",
        target="!slices.Contains(checked, c.Version) && c.Device != devicePassed:",
        replacement="false && !slices.Contains(checked, c.Version) && c.Device != devicePassed:",
    ),
}


@dataclasses.dataclass(frozen=True)
class Campaign:
    target: str
    mutants: tuple[MutantSpec, ...]
    timeout: int = 60


CAMPAIGNS = {
    "decide": Campaign(DEFAULT_MUTATION_TARGET, CURATED_MUTANTS),
    **{
        name: Campaign(f"./internal/adapter/{name}", (probe,), 300 if name == "runner" else 60)
        for name, probe in ADAPTER_PROBES.items()
    },
}


def parse_cover_func_output(output: str) -> tuple[float, list[CoverageFunc]]:
    funcs: list[CoverageFunc] = []
    total_percent: float | None = None
    for raw_line in output.splitlines():
        line = raw_line.strip()
        if not line:
            continue
        total_match = TOTAL_LINE_RE.match(line)
        if total_match:
            if total_percent is not None:
                raise ValueError("duplicate total coverage line in go tool cover -func output")
            total_percent = float(total_match.group(1))
            continue
        func_match = FUNC_LINE_RE.match(line)
        if func_match:
            funcs.append(
                CoverageFunc(
                    location=func_match.group(1),
                    function=func_match.group(2),
                    percent=float(func_match.group(3)),
                )
            )
            continue
        raise ValueError(f"malformed go tool cover -func line: {line!r}")
    if total_percent is None:
        raise ValueError("missing total: (statements) line in go tool cover -func output")
    return total_percent, funcs


def apply_unique_snippet(source: str, target: str, replacement: str) -> str:
    if not target:
        raise SnippetError("empty mutant target snippet")
    if target == replacement:
        raise SnippetError("mutant replacement is identical to target snippet")
    matches = source.count(target)
    if matches == 0:
        raise SnippetError("target snippet not found")
    if matches > 1:
        raise SnippetError(f"target snippet is ambiguous ({matches} matches)")
    return source.replace(target, replacement, 1)


@dataclasses.dataclass(frozen=True)
class TestRun:
    status: str
    exit_code: int | None
    tests: frozenset[tuple[str, str]] = frozenset()


def reject_nonfinite_number(value: str):
    raise ValueError("invalid JSON number")


def unique_fields(pairs: list[tuple]) -> dict:
    fields = dict(pairs)
    if len(fields) != len(pairs):
        raise ValueError("duplicate event field")
    return fields


def classify_test_run(returncode: int, stdout: str) -> TestRun:
    invalid = TestRun("evidence_error", returncode)
    packages = {}
    running = set()
    finished = {}
    failed_packages = set()
    for line in stdout.split("\n"):
        if not line:
            continue
        event = json.loads(line, object_pairs_hook=unique_fields, parse_constant=reject_nonfinite_number)
        if not isinstance(event, dict):
            return invalid
        action = event.get("Action")
        if action == "build-fail" or "FailedBuild" in event:
            return TestRun("build_error", returncode)
        if action == "build-output" and isinstance(event.get("Output"), str):
            continue
        package = event.get("Package")
        test = event.get("Test", "")
        if not isinstance(package, str) or not package.strip() or not isinstance(test, str):
            return invalid
        if "Test" in event and not test.strip():
            return invalid
        if action == "start" and not test and package not in packages:
            packages[package] = "running"
            continue
        if packages.get(package) != "running":
            return invalid
        key = (package, test)
        if action == "output" and isinstance(event.get("Output"), str):
            continue
        if action == "run" and test:
            if key in running or key in finished:
                return invalid
            running.add(key)
        elif action in ("pause", "cont") and key in running:
            continue
        elif action in ("pass", "fail", "skip") and key in running:
            running.remove(key)
            finished[key] = action
            if action == "fail":
                failed_packages.add(package)
        elif action in ("pass", "fail") and not test:
            if (action == "fail") != (package in failed_packages):
                return invalid
            packages[package] = action
        else:
            return invalid
    if running or "running" in packages.values() or returncode != int(bool(failed_packages)):
        return invalid
    tests = frozenset(key for key, outcome in finished.items() if outcome != "skip" and "/" not in key[1])
    if {pkg for pkg, _ in tests} != set(packages):
        return invalid
    for (pkg, name), outcome in finished.items():
        parent = finished.get((pkg, name.split("/", 1)[0]))
        if not parent or (outcome == "fail" and parent != "fail"):
            return invalid
    if not tests:
        return invalid
    return TestRun("failed" if failed_packages else "passed", returncode, tests)


def run_go_tests(directory: Path, target: str, timeout: int, runner) -> TestRun:
    try:
        proc = runner(
            ["go", "test", "-json", "-count=1", target],
            cwd=str(directory),
            capture_output=True,
            text=True,
            timeout=timeout,
        )
    except subprocess.TimeoutExpired:
        return TestRun("timeout", None)
    except (OSError, subprocess.SubprocessError, UnicodeError):
        return TestRun("evidence_error", None)
    try:
        return classify_test_run(proc.returncode, proc.stdout or "")
    except (ValueError, RecursionError):
        return TestRun("evidence_error", proc.returncode)


def tail_text(text: str, max_lines: int = 8) -> str:
    lines = [line.rstrip() for line in text.splitlines() if line.strip()]
    return "\n".join(lines[-max_lines:])


def measure_package_coverage(
    repo_root: Path,
    package: str,
    timeout: int = 300,
    runner=subprocess.run,
) -> PackageCoverage:
    start = time.monotonic()
    with tempfile.TemporaryDirectory(prefix="t6-cover-") as tmp_dir:
        profile_path = Path(tmp_dir) / "cover.out"
        try:
            test_proc = runner(
                ["go", "test", "-count=1", f"-coverprofile={profile_path}", package],
                cwd=str(repo_root),
                capture_output=True,
                text=True,
                timeout=timeout,
            )
        except subprocess.TimeoutExpired:
            return PackageCoverage(
                package=package,
                status="timeout",
                total_percent=None,
                functions_total=0,
                functions_zero=0,
                duration_seconds=round(time.monotonic() - start, 3),
                error=f"go test timed out after {timeout}s",
            )
        if test_proc.returncode != 0:
            detail = tail_text((test_proc.stdout or "") + "\n" + (test_proc.stderr or ""))
            return PackageCoverage(
                package=package,
                status="error",
                total_percent=None,
                functions_total=0,
                functions_zero=0,
                duration_seconds=round(time.monotonic() - start, 3),
                error=detail or f"go test exited with code {test_proc.returncode}",
            )
        try:
            cover_proc = runner(
                ["go", "tool", "cover", f"-func={profile_path}"],
                cwd=str(repo_root),
                capture_output=True,
                text=True,
                timeout=timeout,
            )
        except subprocess.TimeoutExpired:
            return PackageCoverage(
                package=package,
                status="timeout",
                total_percent=None,
                functions_total=0,
                functions_zero=0,
                duration_seconds=round(time.monotonic() - start, 3),
                error=f"go tool cover timed out after {timeout}s",
            )
        if cover_proc.returncode != 0:
            detail = tail_text((cover_proc.stdout or "") + "\n" + (cover_proc.stderr or ""))
            return PackageCoverage(
                package=package,
                status="error",
                total_percent=None,
                functions_total=0,
                functions_zero=0,
                duration_seconds=round(time.monotonic() - start, 3),
                error=detail or f"go tool cover exited with code {cover_proc.returncode}",
            )
        try:
            total_percent, funcs = parse_cover_func_output(cover_proc.stdout or "")
        except ValueError as err:
            return PackageCoverage(
                package=package,
                status="error",
                total_percent=None,
                functions_total=0,
                functions_zero=0,
                duration_seconds=round(time.monotonic() - start, 3),
                error=str(err),
            )
        zero_funcs = sum(1 for item in funcs if item.percent == 0.0)
        return PackageCoverage(
            package=package,
            status="ok",
            total_percent=total_percent,
            functions_total=len(funcs),
            functions_zero=zero_funcs,
            duration_seconds=round(time.monotonic() - start, 3),
        )


def capture_worktree_snapshot(repo_root: Path, rel_paths: list[str], runner=subprocess.run) -> dict:
    file_hashes: dict[str, str | None] = {}
    for rel_path in sorted(set(rel_paths)):
        full_path = repo_root / rel_path
        if full_path.is_file():
            file_hashes[rel_path] = hashlib.sha256(full_path.read_bytes()).hexdigest()
        else:
            file_hashes[rel_path] = None
    git_available = False
    git_porcelain: str | None = None
    try:
        proc = runner(
            ["git", "status", "--porcelain"],
            cwd=str(repo_root),
            capture_output=True,
            text=True,
            timeout=15,
        )
        if proc.returncode == 0:
            git_available = True
            git_porcelain = proc.stdout
    except (OSError, subprocess.SubprocessError):
        pass
    return {
        "file_hashes": file_hashes,
        "git_available": git_available,
        "git_porcelain": git_porcelain,
    }


def verify_worktree_unchanged(before: dict, after: dict) -> dict:
    if before["file_hashes"] != after["file_hashes"]:
        raise RuntimeError("working tree target files changed during mutation run")
    git_checked = bool(before["git_available"] and after["git_available"])
    git_unchanged: bool | None = None
    if git_checked:
        git_unchanged = before["git_porcelain"] == after["git_porcelain"]
        if not git_unchanged:
            raise RuntimeError("git status changed during mutation run")
    return {
        "files_unchanged": True,
        "git_status_checked": git_checked,
        "git_status_unchanged": git_unchanged,
    }


def stage_isolated_workspace(repo_root: Path, dest_dir: Path) -> None:
    for name in ("go.mod", "go.sum"):
        src_file = repo_root / name
        if src_file.is_file():
            shutil.copy2(src_file, dest_dir / name)
    src_internal = repo_root / "internal"
    if not src_internal.is_dir():
        raise FileNotFoundError(f"missing internal directory under {repo_root}")
    shutil.copytree(src_internal, dest_dir / "internal", symlinks=False)


def run_mutant(
    directory: Path, mutant: MutantSpec, baseline: TestRun, target: str, timeout: int, runner
) -> MutantResult:
    start = time.monotonic()
    path = directory / mutant.rel_path
    try:
        original = path.read_text(encoding="utf-8")
        mutated = apply_unique_snippet(original, mutant.target, mutant.replacement)
    except SnippetError:
        status, exit_code = "apply_error", None
    except (OSError, UnicodeError):
        status, exit_code = "evidence_error", None
    else:
        try:
            path.write_text(mutated, encoding="utf-8")
            run = run_go_tests(directory, target, timeout, runner)
        finally:
            path.write_text(original, encoding="utf-8")
        status, exit_code = run.status, run.exit_code
        if status in ("passed", "failed"):
            if run.tests != baseline.tests:
                status = "evidence_error"
            else:
                status = "killed" if status == "failed" else "survived"
    return MutantResult(
        mutant.id, mutant.invariant, mutant.rel_path, status, exit_code, round(time.monotonic() - start, 3)
    )


def run_mutation_suite(
    repo_root: Path,
    mutants: tuple[MutantSpec, ...] | list[MutantSpec] = CURATED_MUTANTS,
    timeout: int = 60,
    test_target: str = DEFAULT_MUTATION_TARGET,
    runner=None,
) -> tuple[str, list[MutantResult], dict]:
    if runner is None:
        runner = subprocess.run
    rel_paths = [m.rel_path for m in mutants]
    before = capture_worktree_snapshot(repo_root, rel_paths, runner=runner)
    results = []
    try:
        with tempfile.TemporaryDirectory(prefix="t6-mutate-") as tmp_str:
            directory = Path(tmp_str)
            stage_isolated_workspace(repo_root, directory)
            baseline = run_go_tests(directory, test_target, timeout, runner)
            if baseline.status == "passed":
                results = [
                    run_mutant(directory, mutant, baseline, test_target, timeout, runner)
                    for mutant in mutants
                ]
    except OSError:
        baseline = TestRun("evidence_error", None)
        results = []
    after = capture_worktree_snapshot(repo_root, rel_paths, runner=runner)
    return baseline.status, results, verify_worktree_unchanged(before, after)


def summarize_mutations(results: list[MutantResult]) -> dict:
    counts = {
        status: sum(r.status == status for r in results)
        for status in ("killed", "survived", "timeout", "apply_error", "build_error", "evidence_error")
    }
    total = len(results)
    complete = total and counts["killed"] + counts["survived"] == total
    return {
        "total": total,
        **counts,
        "kill_rate_percent": round(counts["killed"] / total * 100, 1) if complete else None,
    }


def read_git_head(repo_root: Path) -> str | None:
    try:
        proc = subprocess.run(
            ["git", "rev-parse", "--short", "HEAD"],
            cwd=str(repo_root),
            capture_output=True,
            text=True,
            timeout=10,
        )
        if proc.returncode == 0:
            return proc.stdout.strip() or None
    except (OSError, subprocess.SubprocessError):
        pass
    return None


def render_markdown(report: dict) -> str:
    lines = ["# T6 Coverage and Mutation Evidence", ""]
    head = report.get("git_head")
    if head:
        lines.append(f"- Commit: `{head}`")
    lines.append(f"- Mode: `{report['mode']}`")
    lines.append("")

    coverage = report.get("coverage")
    if coverage is not None:
        lines.extend(
            [
                "## Statement Coverage",
                "",
                "| Package | Status | Statement Coverage | Functions | 0%-Covered Functions | Duration (s) |",
                "| --- | --- | ---: | ---: | ---: | ---: |",
            ]
        )
        for item in coverage:
            pct = f"{item['total_percent']:.1f}%" if item["total_percent"] is not None else "n/a"
            lines.append(
                f"| `{item['package']}` | {item['status']} | {pct} | "
                f"{item['functions_total']} | {item['functions_zero']} | {item['duration_seconds']:.2f} |"
            )
        lines.append("")

    mutation = report.get("mutation")
    if mutation is not None:
        package = mutation["target"].removeprefix("./").removesuffix("/...")
        summary = mutation["summary"]
        rate = summary["kill_rate_percent"]
        score = "unavailable" if rate is None else f"{summary['killed']}/{summary['total']} ({rate:.1f}%)"
        lines.extend(
            [
                f"## Safety-Invariant Mutation Evidence (`{package}`)",
                "",
                f"- Baseline: `{mutation['baseline']}`",
                f"- Kill score: **{score}**",
                f"- Killed: `{summary['killed']}` | Survived: `{summary['survived']}` | Timeout: `{summary['timeout']}`",
                f"- Apply error: `{summary['apply_error']}` | Build error: `{summary['build_error']}` | Evidence error: `{summary['evidence_error']}`",
                "",
                "| Mutant | Invariant | Target File | Status | Duration (s) |",
                "| --- | --- | --- | --- | ---: |",
            ]
        )
        for item in mutation["results"]:
            lines.append(
                f"| `{item['id']}` | {item['invariant']} | `{item['rel_path']}` | "
                f"{item['status']} | {item['duration_seconds']:.2f} |"
            )
        lines.append("")
    return "\n".join(lines)


def determine_exit_code(report: dict, fail_on_survivor: bool) -> int:
    coverage = report.get("coverage")
    if coverage is not None:
        if any(item["status"] != "ok" for item in coverage):
            return 1
    mutation = report.get("mutation")
    if report["mode"] in ("mutation", "all"):
        if not mutation or mutation.get("baseline") != "passed" or not mutation.get("results"):
            return 1
        allowed = ("killed",) if fail_on_survivor else ("killed", "survived", "timeout", "apply_error")
        if any(item["status"] not in allowed for item in mutation["results"]):
            return 1
    return 0


def expand_packages(raw_packages: list[str] | None) -> list[str]:
    if not raw_packages:
        return list(DEFAULT_PACKAGES)
    out: list[str] = []
    for entry in raw_packages:
        for part in entry.split(","):
            token = part.strip()
            if token:
                out.append(token)
    return out or list(DEFAULT_PACKAGES)


def select_mutants(mutant_ids: list[str] | None, campaign: Campaign = CAMPAIGNS["decide"]) -> list[MutantSpec]:
    if not mutant_ids:
        return list(campaign.mutants)
    by_id = {m.id: m for m in campaign.mutants}
    selected: list[MutantSpec] = []
    unknown: list[str] = []
    for mutant_id in mutant_ids:
        if mutant_id in by_id:
            selected.append(by_id[mutant_id])
        else:
            unknown.append(mutant_id)
    if unknown:
        raise ValueError(f"unknown mutant id(s): {', '.join(unknown)}")
    return selected


def parse_args(argv: list[str]) -> argparse.Namespace:
    parser = argparse.ArgumentParser(
        prog="t6-coverage-mutation.py",
        description="Measure decision-engine and adapter coverage and run isolated safety-invariant mutation tests.",
    )
    parser.add_argument(
        "--mode",
        choices=("coverage", "mutation", "all"),
        default="all",
    )
    parser.add_argument(
        "--packages",
        nargs="+",
        default=None,
    )
    parser.add_argument(
        "--mutation-target",
        action="append",
        choices=CAMPAIGNS,
        help="Choose one mutation campaign (default: decide). Does not select coverage packages.",
    )
    parser.add_argument(
        "--mutants",
        action="append",
        help="Select IDs from the chosen campaign only (default: all in that campaign).",
        nargs="+",
        default=None,
    )
    parser.add_argument(
        "--repo-root",
        default=str(Path(__file__).resolve().parent.parent),
    )
    parser.add_argument(
        "--timeout",
        type=int,
        help="Seconds per mutation test command including baseline (default: 60, runner: 300).",
    )
    parser.add_argument(
        "--coverage-timeout",
        type=int,
        default=300,
    )
    parser.add_argument(
        "--json",
        action="store_true",
        dest="as_json",
    )
    parser.add_argument(
        "--markdown-out",
        default=None,
    )
    parser.add_argument(
        "--fail-on-survivor",
        action="store_true",
    )
    args = parser.parse_args(argv)
    if args.mode == "coverage" and (args.mutation_target or args.mutants):
        parser.error("--mutation-target and --mutants require mutation or all mode")
    if args.mutation_target and len(args.mutation_target) != 1:
        parser.error("choose only one --mutation-target")
    args.campaign = CAMPAIGNS[args.mutation_target[0] if args.mutation_target else "decide"]
    if args.mutants:
        selected = args.mutants[-1]
        if args.campaign.target != DEFAULT_MUTATION_TARGET:
            if len(args.mutants) > 1 or len(set(selected)) != len(selected):
                parser.error("select adapter probes once in a single --mutants list")
        args.mutants = selected
    if args.timeout is None:
        args.timeout = args.campaign.timeout
    if args.timeout <= 0 or args.coverage_timeout <= 0:
        parser.error("timeouts must be positive")
    if any(pkg.startswith("-") for pkg in expand_packages(args.packages)):
        parser.error("--packages cannot include Go flags")
    return args


def main(argv: list[str] | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
    if args.mode in ("mutation", "all"):
        try:
            mutants = select_mutants(args.mutants, args.campaign)
        except ValueError as err:
            print(f"t6-coverage-mutation: {err}", file=sys.stderr)
            return 2
    repo_root = Path(args.repo_root).resolve()
    report: dict = {
        "mode": args.mode,
        "git_head": read_git_head(repo_root),
    }
    if args.mode in ("coverage", "all"):
        packages = expand_packages(args.packages)
        cov_results = [
            dataclasses.asdict(measure_package_coverage(repo_root, pkg, timeout=args.coverage_timeout))
            for pkg in packages
        ]
        report["coverage"] = cov_results
    if args.mode in ("mutation", "all"):
        baseline, mut_results, worktree_check = run_mutation_suite(
            repo_root,
            mutants=mutants,
            test_target=args.campaign.target,
            timeout=args.timeout,
        )
        report["mutation"] = {
            "target": args.campaign.target,
            "baseline": baseline,
            "summary": summarize_mutations(mut_results),
            "worktree_check": worktree_check,
            "results": [dataclasses.asdict(item) for item in mut_results],
        }
    markdown = render_markdown(report)
    if args.markdown_out:
        out_path = Path(args.markdown_out)
        out_path.parent.mkdir(parents=True, exist_ok=True)
        out_path.write_text(markdown, encoding="utf-8")
    if args.as_json:
        print(json.dumps(report, indent=2))
    else:
        print(markdown)
    return determine_exit_code(report, fail_on_survivor=args.fail_on_survivor)


if __name__ == "__main__":
    sys.exit(main())
