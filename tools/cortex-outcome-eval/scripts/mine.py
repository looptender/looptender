#!/usr/bin/env python3
"""Mine candidate fail-to-pass tasks from merged PRs (metadata only).

Usage: mine.py OWNER/REPO SINCE OUT.json
Keeps PRs by non-bot authors that change at least one test file and at least
one non-test source file, with small diffs. Uses the gh CLI.
"""
import json, subprocess, sys

def gh(args):
    out = subprocess.run(["gh", "api"] + args, capture_output=True, text=True)
    if out.returncode != 0:
        raise SystemExit(out.stderr)
    return json.loads(out.stdout)

def is_test(path):
    p = path.lower()
    return ("/tests/" in "/" + p or p.startswith("test") or "/test_" in p
            or p.endswith("_test.go") or "/testing/" in p or "conftest" in p)

def is_src(path, lang):
    if is_test(path):
        return False
    if lang == "go":
        return path.endswith(".go")
    return path.endswith(".py") and not path.startswith(("docs/", "scripts/", "."))

def main():
    repo, since, out = sys.argv[1], sys.argv[2], sys.argv[3]
    lang = sys.argv[4] if len(sys.argv) > 4 else "py"
    q = f"repo:{repo} is:pr is:merged merged:>={since}"
    items = []
    for page in range(1, 4):
        r = gh(["-X", "GET", "search/issues", "-f", f"q={q}", "-f", "per_page=100", "-f", f"page={page}"])
        items += r["items"]
        if len(r["items"]) < 100:
            break
    keep = []
    for it in items:
        user = it["user"]["login"]
        if user.endswith("[bot]") or "bot" in user.lower():
            continue
        n = it["number"]
        pr = gh([f"repos/{repo}/pulls/{n}"])
        files = gh([f"repos/{repo}/pulls/{n}/files", "-X", "GET", "-f", "per_page=100"])
        tests = [f for f in files if is_test(f["filename"])]
        srcs = [f for f in files if is_src(f["filename"], lang)]
        if not tests or not srcs:
            continue
        src_lines = sum(f["additions"] + f["deletions"] for f in srcs)
        all_lines = sum(f["additions"] + f["deletions"] for f in files)
        if src_lines > 200 or all_lines > 600 or len(files) > 15:
            continue
        keep.append({
            "repo": repo, "number": n, "title": it["title"],
            "merged_at": pr["merged_at"], "base_sha": pr["base"]["sha"],
            "merge_sha": pr["merge_commit_sha"], "base_ref": pr["base"]["ref"],
            "body_len": len(pr.get("body") or ""),
            "test_files": [f["filename"] for f in tests],
            "src_files": [f["filename"] for f in srcs],
            "other_files": [f["filename"] for f in files if f not in tests and f not in srcs],
            "src_lines": src_lines,
        })
    json.dump(keep, open(out, "w"), indent=1)
    print(repo, len(items), "merged;", len(keep), "candidates")

main()
