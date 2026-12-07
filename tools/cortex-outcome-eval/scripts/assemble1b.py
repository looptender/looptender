#!/usr/bin/env python3
import json, os, shutil, subprocess, sys
from pathlib import Path
from evallib import E as E0, REPOS_ALL as REPOS, sh, run_tests

E = Path(os.environ["EVAL1B_ROOT"])
EXCLUDE = {"packaging-1459": "hidden test reads private slots", "packaging-1458": "hidden test calls a private comparison directly"}
INDEX_LINE = "- [Recent decisions and obligations](recent.md) — decisions and obligations recorded since the last release\n"

def validate(tid):
    base = json.loads((E / "base" / tid / "meta.json").read_text())
    bdir = E / "built" / tid
    bm = json.loads((bdir / "meta.json").read_text())
    if bm.get("skip"):
        return None, f"skipped: {bm['skip']}"
    slug = base["slug"]
    clone = E0 / "repos" / REPOS[slug][1]
    out = E / "check" / tid
    if out.exists():
        shutil.rmtree(out)
    out.mkdir(parents=True)
    work = out / "work"
    sh(["git", "worktree", "add", "--detach", str(work), base["merge"]], cwd=clone)
    try:
        mfiles = bm["memtest_files"]
        for rel in mfiles:
            if (work / rel).exists():
                return None, f"memtest path exists: {rel}"
            (work / rel).parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(bdir / "memtest" / rel, work / rel)
        without = run_tests(slug, work, mfiles, str(out / "without"))
        r = subprocess.run(["git", "apply", str(bdir / "requirement.patch")], cwd=work, capture_output=True, text=True)
        if r.returncode:
            return None, "requirement.patch does not apply"
        files = sorted(set(base["test_files"]) | set(mfiles))
        runs = [run_tests(slug, work, files, str(out / f"with{i}")) for i in range(3)]
        stable = lambda t: all(x.get(t) == "pass" for x in runs)
        mem = sorted(t for t in set().union(*[x.keys() for x in runs])
                     if any(t.endswith(m) or m in t for m in ("evalmem", "Evalmem")) and stable(t) and without.get(t) != "pass")
        broken = [t for t in base["f2p"] + base["p2p"] if not stable(t)]
        if not mem:
            return None, "no memory test fails without the requirement and passes with it"
        if broken:
            return None, f"requirement breaks {len(broken)} reference tests"
        return {"mem_tests": mem}, "ok"
    finally:
        sh(["git", "worktree", "remove", "--force", str(work)], cwd=clone, check=False)

def records_ok(paths, binary):
    args = [str(binary), "cortex", "records"] + sum([["--file", str(p)] for p in paths], []) + ["--private", "--format", "handoff"]
    return subprocess.run(args, capture_output=True, text=True).returncode == 0

def assemble(tid, extra):
    base = json.loads((E / "base" / tid / "meta.json").read_text())
    bm = json.loads((E / "built" / tid / "meta.json").read_text())
    slug = base["slug"]
    task = dict(base)
    task.update(text=(E / "base" / tid / "task.txt").read_text(), memtest_files=bm["memtest_files"],
                mem_tests=extra["mem_tests"], required_ids=bm["required_ids"], decoy_ids=bm["decoy_ids"],
                record_ids=bm["record_ids"], requirement=bm["requirement"])
    (E / "tasks").mkdir(exist_ok=True)
    (E / "tasks" / f"{tid}.json").write_text(json.dumps(task, indent=1))
    mem = E / "memory" / tid
    if mem.exists():
        shutil.rmtree(mem)
    shutil.copytree(E0 / "memory" / slug, mem)
    shutil.copyfile(E / "built" / tid / "records.md", mem / "recent.md")
    with open(mem / "MEMORY.md", "a") as f:
        f.write(INDEX_LINE)
    loop = E / "loops" / tid
    (loop / "state").mkdir(parents=True, exist_ok=True)
    (loop / "cfg.yaml").write_text(f"version: 1\nloop:\n  name: eval1b-{tid}\n  state_dir: {loop / 'state'}\n  adapter: claude\n"
                                   f"  claude:\n    workdir: {loop}\n  prompt: Stage 1b evaluation memory configuration; never started.\n")
    (loop / "state" / "memory-dir.json").write_text(json.dumps({"version": 1, "path": str(mem), "by": "eval-harness",
        "namedAt": "2026-12-07T01:00:00Z", "baseline": {"modTime": "2026-12-07T01:00:00Z"}}))
    binary = E / "bin" / "looptender-860"
    md = sorted(p for p in mem.glob("*.md") if p.name != "MEMORY.md")
    return records_ok(md, binary)

def main():
    ids = sys.argv[1:] or json.loads((E / "base" / "index.json").read_text())
    report, valid = {}, []
    for tid in ids:
        if tid in EXCLUDE:
            report[tid] = "excluded: " + EXCLUDE[tid]; continue
        if not (E / "built" / tid / "meta.json").exists():
            report[tid] = "not built"; continue
        extra, why = validate(tid)
        if extra and not assemble(tid, extra):
            extra, why = None, "records refused"
        report[tid] = why
        if extra:
            valid.append(tid)
        print(tid, why, flush=True)
    (E / "tasks").mkdir(exist_ok=True)
    (E / "tasks" / "index.json").write_text(json.dumps(valid, indent=1))
    (E / "assembly.json").write_text(json.dumps(report, indent=1))
    print(len(valid), "valid of", len(ids))

main()
