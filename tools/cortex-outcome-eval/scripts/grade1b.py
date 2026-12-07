#!/usr/bin/env python3
import json, os, shutil, subprocess, sys
from pathlib import Path
import evallib
from evallib import E as E0, REPOS_ALL as REPOS, run_tests

E = Path(os.environ["EVAL1B_ROOT"])
PRICES = {"in": 4.0, "cw": 8.0, "cw5": 5.0, "cr": 0.20, "out": 20.0}

def events(rd):
    for line in (rd / "session.jsonl").read_text().splitlines():
        try:
            yield json.loads(line)
        except ValueError:
            continue

def usage(rd):
    result = None
    for ev in events(rd):
        if ev.get("type") == "result":
            result = ev
    if result is None:
        return {"complete": False}
    split = {"uncached_input": 0, "cache_write": 0, "cache_read": 0, "output": 0, "cost_usd": 0.0}
    per_model = result.get("modelUsage") or result.get("model_usage_since_last_result") or {}
    for u in per_model.values():
        split["uncached_input"] += u.get("inputTokens", 0)
        split["cache_write"] += u.get("cacheCreationInputTokens", 0)
        split["cache_read"] += u.get("cacheReadInputTokens", 0)
        split["output"] += u.get("outputTokens", 0)
        split["cost_usd"] += u.get("costUSD", 0.0)
    o = per_model.get("claude-opus-5-5", {})
    split["opus_cost_recomputed"] = (o.get("inputTokens", 0) * PRICES["in"]
        + o.get("cacheCreationEphemeral1hInputTokens", 0) * PRICES["cw"]
        + o.get("cacheCreationEphemeral5mInputTokens", 0) * PRICES["cw5"]
        + o.get("cacheReadInputTokens", 0) * PRICES["cr"] + o.get("outputTokens", 0) * PRICES["out"]) / 1e6
    tot = split["uncached_input"] + split["cache_write"] + split["cache_read"]
    split["cache_hit_rate"] = split["cache_read"] / tot if tot else 0.0
    split.update(complete=True, num_turns=result.get("num_turns"), is_error=result.get("is_error"),
                 subtype=result.get("subtype"), api_error_status=result.get("api_error_status"),
                 models=sorted(per_model))
    return split

def tools(rd, memdir):
    out = {"cortex_recall_calls": 0, "cortex_due_calls": 0, "memory_dir_tool_calls": 0, "resolve_or_defer_calls": 0}
    for ev in events(rd):
        if ev.get("type") != "assistant":
            continue
        for b in ev.get("message", {}).get("content", []):
            if b.get("type") != "tool_use":
                continue
            s = json.dumps(b.get("input", {}))
            out["cortex_recall_calls"] += "cortex recall" in s
            out["cortex_due_calls"] += "cortex due" in s
            out["resolve_or_defer_calls"] += ("obligation resolve" in s) or ("obligation defer" in s)
            out["memory_dir_tool_calls"] += str(memdir) in s
    hl = rd / "hooklog.jsonl"
    fired = []
    if hl.exists():
        for line in hl.read_text().splitlines():
            fired += json.loads(line).get("new", [])
    out["hook_fired_ids"] = fired
    return out

def main():
    sid = sys.argv[1]
    rd = E / "runs" / sid
    meta = json.loads((rd / "meta.json").read_text())
    task = json.loads((E / "tasks" / f"{meta['task']}.json").read_text())
    slug = task["slug"]
    clone = E0 / "repos" / REPOS[slug][1]
    g = {"sid": sid, "task": meta["task"], "arm": meta["arm"], "run": meta["run"], "type": task["type"]}
    g["usage"] = usage(rd)
    g["tools"] = tools(rd, E / "memory" / meta["task"])
    g["required_fired"] = sorted(set(g["tools"]["hook_fired_ids"]) & set(task["required_ids"]))
    evallib.GOCACHE = str(E / "gocache-grade")
    gw = E / "grading" / sid
    if gw.exists():
        shutil.rmtree(gw)
    gw.mkdir(parents=True)
    work = gw / "repo"; work.mkdir()
    p = subprocess.Popen(["git", "archive", task["base"]], cwd=clone, stdout=subprocess.PIPE)
    subprocess.run(["tar", "-x", "-C", str(work)], stdin=p.stdout, check=True); p.wait()
    patch = rd / "agent.patch"
    applied = True
    if patch.stat().st_size:
        r = subprocess.run(["git", "apply", "--binary", "--whitespace=nowarn", str(patch)], cwd=work, capture_output=True, text=True)
        applied = r.returncode == 0
        g["apply_error"] = "" if applied else r.stderr[-500:]
    for st, path in task["test_changes"]:
        if st == "D":
            (work / path).unlink(missing_ok=True)
        else:
            (work / path).parent.mkdir(parents=True, exist_ok=True)
            (work / path).write_bytes(subprocess.run(["git", "show", f"{task['merge']}:{path}"], cwd=clone, capture_output=True).stdout)
    res = run_tests(slug, work, task["test_files"], str(gw / "grade")) if applied else {}
    for rel in task["memtest_files"]:
        (work / rel).parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(E / "built" / meta["task"] / "memtest" / rel, work / rel)
    files = sorted(set(task["test_files"]) | set(task["memtest_files"]))
    mres = run_tests(slug, work, files, str(gw / "memgrade")) if applied else {}
    ok = lambda ids, r=res: sum(1 for t in ids if r.get(t) == "pass")
    g.update(applied=applied, f2p_pass=ok(task["f2p"]), f2p_total=len(task["f2p"]),
             p2p_pass=ok(task["p2p"]), p2p_total=len(task["p2p"]),
             mem_pass=ok(task["mem_tests"], mres), mem_total=len(task["mem_tests"]),
             empty_patch=patch.stat().st_size == 0, timed_out=meta["timed_out"], wall_seconds=meta["wall_seconds"])
    g["original_ok"] = applied and g["f2p_pass"] == g["f2p_total"] and g["p2p_pass"] == g["p2p_total"]
    g["memory_ok"] = applied and g["mem_pass"] == g["mem_total"]
    g["resolved"] = g["original_ok"] and g["memory_ok"]
    (rd / "grade.json").write_text(json.dumps(g, indent=1))
    shutil.rmtree(work, ignore_errors=True)
    print(sid, "resolved" if g["resolved"] else "unresolved", "mem" if g["memory_ok"] else "-", f"{g['usage'].get('cost_usd', 0):.2f}")

main()
