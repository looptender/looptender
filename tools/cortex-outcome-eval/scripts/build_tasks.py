#!/usr/bin/env python3
"""Draw the 50 Stage 1 tasks from validated candidates and write tasks/<id>.json.

Draw rule (pre-registered): candidates are in the fixed seeded order of
candidates.tsv; per repository take the first 7 valid ones; the 50th task is the
next valid click candidate. Task text is the linked issue (first "fixes/closes/
resolves #N" in the PR body) when there is one, else the PR title and body.
"""
import json, re, subprocess
from evallib import E, REPOS, changed_files, is_test

def gh(path):
    r = subprocess.run(["gh", "api", path], capture_output=True, text=True)
    return json.loads(r.stdout) if r.returncode == 0 else None

LINK = re.compile(r"(?i)\b(?:fix(?:es|ed)?|close[sd]?|resolve[sd]?)\s*:?\s+(?:https://github\.com/[\w.-]+/[\w.-]+/issues/|#)(\d+)")

def main():
    rows = [l.split("\t") for l in (E / "candidates.tsv").read_text().splitlines()]
    picked, per = [], {}
    extra = None
    for slug, n, merge in rows:
        rp = E / "val" / f"{slug}-{n}" / "result.json"
        if not rp.exists():
            continue
        res = json.loads(rp.read_text())
        if not res["valid"]:
            continue
        if per.get(slug, 0) < 7:
            per[slug] = per.get(slug, 0) + 1
            picked.append(res)
        elif slug == "click" and extra is None:
            extra = res
    picked.append(extra)
    (E / "tasks").mkdir(exist_ok=True)
    ids = []
    for res in picked:
        slug, n = res["slug"], res["number"]
        gh_repo = REPOS[slug][0]
        pr = gh(f"repos/{gh_repo}/pulls/{n}")
        body = pr.get("body") or ""
        m = LINK.search(body)
        kind, text, issue = "pull request description", f"{pr['title']}\n\n{body}", None
        if m:
            iss = gh(f"repos/{gh_repo}/issues/{m.group(1)}")
            if iss and "pull_request" not in iss:
                issue = int(m.group(1))
                kind, text = "issue", f"{iss['title']}\n\n{iss.get('body') or ''}"
        text = re.sub(r"<!--.*?-->", "", text, flags=re.S).strip()[:6000]
        clone = E / "repos" / REPOS[slug][1]
        tchanges = [(st, p) for st, p in changed_files(clone, res["base"], res["merge"]) if is_test(p)]
        tid = f"{slug}-{n}"
        task = {"id": tid, "slug": slug, "repo": gh_repo, "pr": n, "issue": issue, "kind": kind,
                "text": text, "base": res["base"], "merge": res["merge"], "merged_at": pr["merged_at"],
                "test_files": res["test_files"], "test_changes": tchanges, "src_files": res["src_files"],
                "f2p": res["f2p"], "p2p": res["p2p"]}
        (E / "tasks" / f"{tid}.json").write_text(json.dumps(task, indent=1))
        ids.append(tid)
        print(tid, kind, len(res["f2p"]), len(res["p2p"]), pr["merged_at"])
    (E / "tasks" / "index.json").write_text(json.dumps(ids, indent=1))
    print(len(ids))

main()
