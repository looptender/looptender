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
        target='\tif c.Stop {\n\t\tif o.State == Active || o.State == Pending {\n\t\t\treturn Decision{Action: Stop, Reason: "stop requested"}\n\t\t}\n\t\treturn none("stop requested; session not running")\n\t}',
        replacement='\tif false && c.Stop {\n\t\tif o.State == Active || o.State == Pending {\n\t\t\treturn Decision{Action: Stop, Reason: "stop requested"}\n\t\t}\n\t\treturn none("stop requested; session not running")\n\t}',
    ),
    MutantSpec(
        id="pause_precedence",
        invariant="Control.Paused prevents wakes, nudges, and failover",
        rel_path="internal/decide/decide.go",
        target='\tif c.Paused {\n\t\treturn none("paused")\n\t}',
        replacement='\tif false && c.Paused {\n\t\treturn none("paused")\n\t}',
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
        target="\tif in.SendLimitReached {\n\t\treturn Decision{Action: AwaitUser, Reason: SendLimitReason}\n\t}",
        replacement="\tif false && in.SendLimitReached {\n\t\treturn Decision{Action: AwaitUser, Reason: SendLimitReason}\n\t}",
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
        target='\tif in.DeadlineReached {\n\t\treturn Decision{Action: AwaitUser, Reason: "loop deadline reached; revise loop.limits.deadline before resuming"}\n\t}',
        replacement='\tif false && in.DeadlineReached {\n\t\treturn Decision{Action: AwaitUser, Reason: "loop deadline reached; revise loop.limits.deadline before resuming"}\n\t}',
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


def classify_mutant_run(returncode: int | None, timed_out: bool, apply_error: str | None) -> str:
    if apply_error:
        return "apply_error"
    if timed_out:
        return "timeout"
    if returncode == 0:
        return "survived"
    return "killed"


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


def run_mutation_suite(
    repo_root: Path,
    mutants: tuple[MutantSpec, ...] | list[MutantSpec] = CURATED_MUTANTS,
    timeout: int = 60,
    test_target: str = DEFAULT_MUTATION_TARGET,
    runner=subprocess.run,
) -> tuple[list[MutantResult], dict]:
    rel_paths = [m.rel_path for m in mutants]
    before = capture_worktree_snapshot(repo_root, rel_paths, runner=runner)
    results: list[MutantResult] = []
    with tempfile.TemporaryDirectory(prefix="t6-mutate-") as tmp_str:
        tmp_dir = Path(tmp_str)
        stage_isolated_workspace(repo_root, tmp_dir)
        for mutant in mutants:
            start = time.monotonic()
            target_file = tmp_dir / mutant.rel_path
            try:
                original_text = target_file.read_text(encoding="utf-8")
                mutated_text = apply_unique_snippet(original_text, mutant.target, mutant.replacement)
            except (OSError, SnippetError) as err:
                status = classify_mutant_run(None, False, str(err))
                results.append(
                    MutantResult(
                        id=mutant.id,
                        invariant=mutant.invariant,
                        rel_path=mutant.rel_path,
                        status=status,
                        exit_code=None,
                        duration_seconds=round(time.monotonic() - start, 3),
                        detail=str(err),
                    )
                )
                continue
            try:
                target_file.write_text(mutated_text, encoding="utf-8")
                try:
                    proc = runner(
                        ["go", "test", "-count=1", test_target],
                        cwd=str(tmp_dir),
                        capture_output=True,
                        text=True,
                        timeout=timeout,
                    )
                    status = classify_mutant_run(proc.returncode, False, None)
                    detail = ""
                    if status == "survived":
                        detail = "go test exited 0 with safety mutant applied"
                    elif status == "killed":
                        detail = tail_text((proc.stdout or "") + "\n" + (proc.stderr or ""), max_lines=4)
                    results.append(
                        MutantResult(
                            id=mutant.id,
                            invariant=mutant.invariant,
                            rel_path=mutant.rel_path,
                            status=status,
                            exit_code=proc.returncode,
                            duration_seconds=round(time.monotonic() - start, 3),
                            detail=detail,
                        )
                    )
                except subprocess.TimeoutExpired:
                    status = classify_mutant_run(None, True, None)
                    results.append(
                        MutantResult(
                            id=mutant.id,
                            invariant=mutant.invariant,
                            rel_path=mutant.rel_path,
                            status=status,
                            exit_code=None,
                            duration_seconds=round(time.monotonic() - start, 3),
                            detail=f"go test timed out after {timeout}s",
                        )
                    )
            finally:
                target_file.write_text(original_text, encoding="utf-8")
    after = capture_worktree_snapshot(repo_root, rel_paths, runner=runner)
    worktree_check = verify_worktree_unchanged(before, after)
    return results, worktree_check


def summarize_mutations(results: list[MutantResult]) -> dict:
    total = len(results)
    killed = sum(1 for r in results if r.status == "killed")
    survived = sum(1 for r in results if r.status == "survived")
    timed_out = sum(1 for r in results if r.status == "timeout")
    apply_errors = sum(1 for r in results if r.status == "apply_error")
    kill_rate = round((killed / total) * 100.0, 1) if total > 0 else 0.0
    return {
        "total": total,
        "killed": killed,
        "survived": survived,
        "timeout": timed_out,
        "apply_error": apply_errors,
        "kill_rate_percent": kill_rate,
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
        summary = mutation["summary"]
        lines.extend(
            [
                "## Safety-Invariant Mutation Evidence (`internal/decide`)",
                "",
                f"- Kill score: **{summary['killed']}/{summary['total']} ({summary['kill_rate_percent']:.1f}%)**",
                f"- Survived: `{summary['survived']}` | Timeout: `{summary['timeout']}` | Apply error: `{summary['apply_error']}`",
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
    if fail_on_survivor and mutation is not None:
        summary = mutation["summary"]
        if summary["survived"] > 0 or summary["apply_error"] > 0 or summary["timeout"] > 0:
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


def select_mutants(mutant_ids: list[str] | None) -> list[MutantSpec]:
    if not mutant_ids:
        return list(CURATED_MUTANTS)
    by_id = {m.id: m for m in CURATED_MUTANTS}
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
        "--mutants",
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
        default=60,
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
    return parser.parse_args(argv)


def main(argv: list[str] | None = None) -> int:
    args = parse_args(sys.argv[1:] if argv is None else argv)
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
        try:
            mutants = select_mutants(args.mutants)
        except ValueError as err:
            print(f"t6-coverage-mutation: {err}", file=sys.stderr)
            return 2
        mut_results, worktree_check = run_mutation_suite(
            repo_root,
            mutants=mutants,
            timeout=args.timeout,
        )
        report["mutation"] = {
            "target": DEFAULT_MUTATION_TARGET,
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
