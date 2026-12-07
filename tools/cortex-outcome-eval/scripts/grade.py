#!/usr/bin/env python3
"""Grade one session: SID. Applies the agent patch to a fresh base tree, overlays
the reference test files, runs them once and checks every F2P and P2P test.
Also extracts the billed usage split from the session stream. Writes runs/<sid>/grade.json.
"""
import json, shutil, subprocess, sys
from pathlib import Path
from evallib import E, REPOS, sh, run_tests

# List prices per million tokens (Opus 5.5; cache write is the 1-hour write
# Claude Code uses). Haiku 5.5 background calls are counted at their own price.
PRICES = {
    "claude-opus-5-5": {"in": 4.0, "cw": 8.0, "cw5": 5.0, "cr": 0.20, "out": 20.0},
}

def usage(rd):
    """Return the billed split from the final result event (all models)."""
    result = None
    calls = 0
    for line in (rd / "session.jsonl").read_text().splitlines():
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        if ev.get("type") == "assistant":
            calls += 1
        if ev.get("type") == "result":
            result = ev
    if result is None:
        return {"complete": False, "assistant_events": calls}
    split = {"uncached_input": 0, "cache_write": 0, "cache_read": 0, "output": 0, "cost_usd": 0.0}
    per_model = result.get("modelUsage") or result.get("model_usage_since_last_result") or {}
    for model, u in per_model.items():
        split["uncached_input"] += u.get("inputTokens", 0)
        split["cache_write"] += u.get("cacheCreationInputTokens", 0)
        split["cache_read"] += u.get("cacheReadInputTokens", 0)
        split["output"] += u.get("outputTokens", 0)
        split["cost_usd"] += u.get("costUSD", 0.0)
    # recompute Opus cost from tokens as an independent check of the CLI's list cost
    o = per_model.get("claude-opus-5-5", {})
    p = PRICES["claude-opus-5-5"]
    split["opus_cost_recomputed"] = (o.get("inputTokens", 0) * p["in"] + o.get("cacheCreationEphemeral1hInputTokens", 0) * p["cw"]
        + o.get("cacheCreationEphemeral5mInputTokens", 0) * p["cw5"] + o.get("cacheReadInputTokens", 0) * p["cr"]
        + o.get("outputTokens", 0) * p["out"]) / 1e6
    tot_in = split["uncached_input"] + split["cache_write"] + split["cache_read"]
    split["cache_hit_rate"] = split["cache_read"] / tot_in if tot_in else 0.0
    split.update(complete=True, num_turns=result.get("num_turns"), is_error=result.get("is_error"),
                 subtype=result.get("subtype"), total_cost_usd_cli=result.get("total_cost_usd"),
                 api_error_status=result.get("api_error_status"), models=sorted(per_model))
    return split

def tool_use(rd, slug):
    """Did the agent call cortex recall, grep or read the memory directory?"""
    recall = mem_read = 0
    memdir = str(E / "memory" / slug)
    for line in (rd / "session.jsonl").read_text().splitlines():
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        if ev.get("type") != "assistant":
            continue
        for block in ev.get("message", {}).get("content", []):
            if block.get("type") != "tool_use":
                continue
            s = json.dumps(block.get("input", {}))
            if "cortex recall" in s or s.startswith('{"command": "cortex'):
                recall += 1
            if memdir in s:
                mem_read += 1
    return {"cortex_recall_calls": recall, "memory_dir_tool_calls": mem_read}

def main():
    sid = sys.argv[1]
    rd = E / "runs" / sid
    meta = json.loads((rd / "meta.json").read_text())
    task = json.loads((E / "tasks" / f"{meta['task']}.json").read_text())
    slug = task["slug"]
    clone = E / "repos" / REPOS[slug][1]
    g = {"sid": sid, "task": meta["task"], "arm": meta["arm"]}
    g["usage"] = usage(rd)
    g["tools"] = tool_use(rd, slug)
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
        g["apply_error"] = r.stderr[-500:] if not applied else ""
    # overlay the hidden reference test files
    for st, path in task["test_changes"]:
        if st == "D":
            (work / path).unlink(missing_ok=True)
        else:
            blob = sh(["git", "show", f"{task['merge']}:{path}"], cwd=clone).stdout
            (work / path).parent.mkdir(parents=True, exist_ok=True)
            (work / path).write_bytes(subprocess.run(["git", "show", f"{task['merge']}:{path}"], cwd=clone, capture_output=True).stdout)
    res = run_tests(slug, work, task["test_files"], str(gw / "grade")) if applied else {}
    f2p_ok = [t for t in task["f2p"] if res.get(t) == "pass"]
    p2p_ok = [t for t in task["p2p"] if res.get(t) == "pass"]
    g.update(applied=applied, f2p_pass=len(f2p_ok), f2p_total=len(task["f2p"]),
             p2p_pass=len(p2p_ok), p2p_total=len(task["p2p"]),
             resolved=applied and len(f2p_ok) == len(task["f2p"]) and len(p2p_ok) == len(task["p2p"]),
             empty_patch=patch.stat().st_size == 0, timed_out=meta["timed_out"], wall_seconds=meta["wall_seconds"])
    (rd / "grade.json").write_text(json.dumps(g, indent=1))
    shutil.rmtree(work, ignore_errors=True)
    print(sid, "resolved" if g["resolved"] else "unresolved", f"{g['usage'].get('cost_usd', 0):.2f}")

main()
