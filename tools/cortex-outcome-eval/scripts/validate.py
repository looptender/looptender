#!/usr/bin/env python3
"""Validate candidate tasks: fail-to-pass and pass-to-pass sets, three reference runs.

Usage: validate.py SLUG PR_NUMBER MERGE_SHA
Writes val/<slug>-<n>/result.json.
"""
import json, shutil, sys
from pathlib import Path
from evallib import E, REPOS, sh, is_test, changed_files, run_tests

def main():
    slug, n, merge = sys.argv[1], sys.argv[2], sys.argv[3]
    clone = E / "repos" / REPOS[slug][1]
    out = E / "val" / f"{slug}-{n}"
    out.mkdir(parents=True, exist_ok=True)
    work = out / "work"
    res = {"slug": slug, "number": int(n), "merge": merge}
    try:
        parents = sh(["git", "rev-list", "--parents", "-n1", merge], cwd=clone).stdout.split()
        base = parents[1]
        res["base"] = base
        files = changed_files(clone, base, merge)
        tests = [p for st, p in files if is_test(p)]
        srcs = [p for st, p in files if not is_test(p)]
        res["test_files"], res["src_files"] = tests, srcs
        if work.exists():
            sh(["git", "worktree", "remove", "--force", str(work)], cwd=clone, check=False)
        sh(["git", "worktree", "add", "--detach", str(work), base], cwd=clone)
        # pre: base tree with the reference test files
        for st, p in files:
            if not is_test(p):
                continue
            if st == "D":
                (work / p).unlink(missing_ok=True)
            else:
                sh(["git", "checkout", merge, "--", p], cwd=work)
        if REPOS[slug][2] == "go":
            sh(["go", "mod", "download"], cwd=work, env=__import__("evallib").env_for(slug, work), check=False, timeout=600)
        pre = run_tests(slug, work, tests, str(out / "pre"))
        sh(["git", "checkout", merge, "--", "."], cwd=work)
        for st, p in files:
            if st == "D":
                (work / p).unlink(missing_ok=True)
        if REPOS[slug][2] == "go":
            sh(["go", "mod", "download"], cwd=work, env=__import__("evallib").env_for(slug, work), check=False, timeout=600)
        refs = [run_tests(slug, work, tests, str(out / f"ref{i}")) for i in range(3)]
        ids = set().union(*[r.keys() for r in refs])
        stable_pass = {t for t in ids if all(r.get(t) == "pass" for r in refs)}
        flaky = {t for t in ids if len({r.get(t) for r in refs}) > 1}
        f2p = sorted(t for t in stable_pass if pre.get(t) != "pass" and not t.endswith("::<package>"))
        p2p = sorted(t for t in stable_pass if pre.get(t) == "pass")
        res.update(f2p=f2p, p2p=p2p, flaky=sorted(flaky),
                   ref_fail=sorted(t for t in ids if all(r.get(t) == "fail" for r in refs)))
        res["valid"] = bool(f2p)
        res["reason"] = "ok" if res["valid"] else "no_f2p"
    except Exception as e:  # infrastructure problem: record and drop
        res["valid"], res["reason"] = False, f"error: {str(e)[:300]}"
    finally:
        sh(["git", "worktree", "remove", "--force", str(work)], cwd=clone, check=False)
    (out / "result.json").write_text(json.dumps(res, indent=1))
    print(slug, n, res["valid"], res["reason"], len(res.get("f2p", [])), len(res.get("p2p", [])))

main()
