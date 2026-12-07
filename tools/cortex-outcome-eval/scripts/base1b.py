#!/usr/bin/env python3
import json, os, random, re, subprocess
from pathlib import Path
from evallib import E as E0, REPOS_ALL as REPOS, changed_files, is_test

E = Path(os.environ["EVAL1B_ROOT"])
PER_REPO = 18
TYPES = ("decision", "superseded", "obligation")
LINK = re.compile(r"(?i)\b(?:fix(?:es|ed)?|close[sd]?|resolve[sd]?)\s*:?\s+(?:https://github\.com/[\w.-]+/[\w.-]+/issues/|#)(\d+)")

def gh(path):
    r = subprocess.run(["gh", "api", path], capture_output=True, text=True)
    return json.loads(r.stdout) if r.returncode == 0 else None

def pool(ghr):
    seen = {}
    for root in (E0 / "mine", E / "mine"):
        f = root / (ghr.replace("/", "_") + ".json")
        if f.exists():
            for x in json.loads(f.read_text()):
                seen.setdefault(x["number"], x)
    return [x for x in seen.values() if 20 <= x["src_lines"] <= 400 and x["body_len"] > 80]

def candidates():
    stage1 = set(json.loads((E0 / "tasks" / "index.json").read_text()))
    rng = random.Random(20261208)
    rows = []
    for slug, (ghr, d, lang, root) in REPOS.items():
        c = [x for x in pool(ghr) if f"{slug}-{x['number']}" not in stage1]
        c.sort(key=lambda x: x["number"])
        rng.shuffle(c)
        rows += [(slug, x["number"], x["merge_sha"]) for x in c[:24]]
    return rows

def main():
    import sys
    if sys.argv[1:] == ["list"]:
        rows = candidates()
        (E / "candidates.tsv").write_text("".join(f"{a}\t{b}\t{c}\n" for a, b, c in rows))
        print(len(rows)); return
    rows = [l.split("\t") for l in (E / "candidates.tsv").read_text().splitlines()]
    per, picked = {}, []
    for slug, n, merge in rows:
        rp = E0 / "val" / f"{slug}-{n}" / "result.json"
        if not rp.exists():
            continue
        res = json.loads(rp.read_text())
        if not res["valid"] or per.get(slug, 0) >= PER_REPO:
            continue
        ti = list(REPOS).index(slug)
        res["type"] = TYPES[(per.get(slug, 0) + ti) % 3]
        per[slug] = per.get(slug, 0) + 1
        picked.append(res)
    ids = []
    for res in picked:
        slug, n = res["slug"], res["number"]
        ghr = REPOS[slug][0]
        pr = gh(f"repos/{ghr}/pulls/{n}")
        body = pr.get("body") or ""
        m = LINK.search(body)
        kind, text, issue = "pull request description", f"{pr['title']}\n\n{body}", None
        if m:
            iss = gh(f"repos/{ghr}/issues/{m.group(1)}")
            if iss and "pull_request" not in iss:
                issue = int(m.group(1))
                kind, text = "issue", f"{iss['title']}\n\n{iss.get('body') or ''}"
        text = re.sub(r"<!--.*?-->", "", text, flags=re.S).strip()[:6000]
        clone = E0 / "repos" / REPOS[slug][1]
        tchanges = [(st, p) for st, p in changed_files(clone, res["base"], res["merge"]) if is_test(p)]
        tid = f"{slug}-{n}"
        d = E / "base" / tid
        d.mkdir(parents=True, exist_ok=True)
        (d / "task.txt").write_text(text)
        diff = lambda paths: subprocess.run(["git", "diff", res["base"], res["merge"], "--", *paths], cwd=clone,
                                            capture_output=True, text=True).stdout
        (d / "src.diff").write_text(diff(res["src_files"])[:80000])
        (d / "tests.diff").write_text(diff([p for _, p in tchanges])[:80000])
        meta = {"id": tid, "slug": slug, "repo": ghr, "pr": n, "issue": issue, "kind": kind, "type": res["type"],
                "base": res["base"], "merge": res["merge"], "merged_at": pr["merged_at"],
                "test_files": res["test_files"], "test_changes": tchanges, "src_files": res["src_files"],
                "f2p": res["f2p"], "p2p": res["p2p"]}
        (d / "meta.json").write_text(json.dumps(meta, indent=1))
        ids.append(tid)
        print(tid, res["type"], kind, len(res["f2p"]), pr["merged_at"][:10])
    (E / "base" / "index.json").write_text(json.dumps(ids, indent=1))
    print(len(ids), {s: per[s] for s in per})

main()
