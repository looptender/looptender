#!/usr/bin/env python3
import json, os, random, statistics as st
from pathlib import Path

E = Path(os.environ["EVAL1B_ROOT"])
ARMS = ("none", "search", "due")
COMPARISONS = (("search", "none"), ("due", "search"))
SEED = 20261208

def infra(g):
    u = g["usage"]
    if g.get("timed_out"):
        return False
    return not u.get("complete") or bool(u.get("api_error_status"))

def load():
    tasks = json.loads((E / "tasks" / "index.json").read_text())
    meta = {t: json.loads((E / "tasks" / f"{t}.json").read_text()) for t in tasks}
    cells = {}
    for t in tasks:
        for a in ARMS:
            gs = []
            for k in (1, 2, 3):
                p = E / "runs" / f"{t}-{a}-r{k}" / "grade.json"
                if p.exists():
                    gs.append(json.loads(p.read_text()))
            cells[(t, a)] = gs
    return tasks, meta, cells

def score(gs, key, infra_as_fail=False):
    ok = [g for g in gs if infra_as_fail or not infra(g)]
    if not ok:
        return None
    return sum(1 for g in ok if not infra(g) and g[key]) / len(ok)

def signflip(d, rng, B=100000):
    obs = abs(sum(d))
    if obs < 1e-12:
        return 1.0
    hits = sum(1 for _ in range(B) if abs(sum(x if rng.random() < 0.5 else -x for x in d)) >= obs - 1e-12)
    return (hits + 1) / (B + 1)

def boot_ci(d, rng, B=10000):
    m = sorted(st.mean(rng.choice(d) for _ in d) for _ in range(B))
    return [m[int(0.025 * B)], m[int(0.975 * B) - 1]]

def compare(tasks, cells, key, treat, ctrl, infra_as_fail=False):
    rng = random.Random(SEED)
    d, rescue, harm = [], 0, 0
    for t in tasks:
        a, b = score(cells[(t, treat)], key, infra_as_fail), score(cells[(t, ctrl)], key, infra_as_fail)
        if a is None or b is None:
            continue
        d.append(a - b)
        rescue += a >= 2 / 3 and b < 2 / 3
        harm += b >= 2 / 3 and a < 2 / 3
    if not d:
        return {"n": 0}
    return {"n": len(d), "mean_diff": st.mean(d), "ci95": boot_ci(d, rng), "p_signflip": signflip(d, rng),
            "treat_rate": st.mean(score(cells[(t, treat)], key, infra_as_fail) for t in tasks if score(cells[(t, treat)], key, infra_as_fail) is not None),
            "ctrl_rate": st.mean(score(cells[(t, ctrl)], key, infra_as_fail) for t in tasks if score(cells[(t, ctrl)], key, infra_as_fail) is not None),
            "rescue_tasks": rescue, "harm_tasks": harm, "tasks_differing": sum(1 for x in d if abs(x) > 1e-9)}

def holm(ps, alpha=0.05):
    order = sorted(range(len(ps)), key=lambda i: ps[i])
    reject, m = [False] * len(ps), len(ps)
    for rank, i in enumerate(order):
        if ps[i] <= alpha / (m - rank):
            reject[i] = True
        else:
            break
    return reject

def arm_cost(tasks, cells, arm):
    rng = random.Random(SEED)
    valid = lambda g: g["usage"].get("complete") and not infra(g)
    gs = [g for t in tasks for g in cells[(t, arm)] if valid(g)]
    if not gs:
        return {}
    tot = lambda k: sum(g["usage"][k] for g in gs)
    split = {k: tot(k) for k in ("uncached_input", "cache_write", "cache_read", "output")}
    allin = split["uncached_input"] + split["cache_write"] + split["cache_read"]
    per_task = {t: ([g["usage"]["cost_usd"] for g in cells[(t, arm)] if valid(g)],
                    [g["resolved"] for g in cells[(t, arm)] if valid(g)]) for t in tasks}
    per_task = {t: v for t, v in per_task.items() if v[0]}
    keys = list(per_task)
    boots = []
    for _ in range(10000):
        s = [rng.choice(keys) for _ in keys]
        r = sum(sum(per_task[t][1]) for t in s)
        if r:
            boots.append(sum(sum(per_task[t][0]) for t in s) / r)
    boots.sort()
    costs = [g["usage"]["cost_usd"] for g in gs]
    resolved = sum(g["resolved"] for g in gs)
    out = {"sessions": len(gs), "total_cost": sum(costs), "cost_mean": st.mean(costs), "cost_median": st.median(costs),
           "resolved_runs": resolved, "cost_per_resolved_run": sum(costs) / resolved if resolved else None,
           "tokens": split, "cache_hit_rate": split["cache_read"] / allin if allin else None,
           "turns_mean": st.mean(g["usage"].get("num_turns") or 0 for g in gs),
           "wall_mean_s": st.mean(g["wall_seconds"] for g in gs),
           "sessions_with_recall": sum(g["tools"]["cortex_recall_calls"] > 0 for g in gs),
           "sessions_with_due_call": sum(g["tools"]["cortex_due_calls"] > 0 for g in gs),
           "sessions_required_fired": sum(bool(g["required_fired"]) for g in gs),
           "sessions_touching_memory": sum(g["tools"]["memory_dir_tool_calls"] > 0 for g in gs),
           "sessions_resolve_or_defer": sum(g["tools"]["resolve_or_defer_calls"] > 0 for g in gs)}
    if boots:
        out["cost_per_resolved_run_ci95"] = [boots[int(0.025 * len(boots))], boots[int(0.975 * len(boots)) - 1]]
        out["cost_per_resolved_run_resamples"] = len(boots)
    fired = [g for g in gs if g["required_fired"]]
    if fired:
        out["memory_ok_given_required_fired"] = sum(g["memory_ok"] for g in fired) / len(fired)
    return out

def consistency(tasks, cells):
    mixed = total = 0
    for t in tasks:
        for a in ARMS:
            vals = [g["resolved"] for g in cells[(t, a)] if not infra(g)]
            if len(vals) >= 2:
                total += 1
                mixed += len(set(vals)) > 1
    return {"cells": total, "mixed_cells": mixed, "share_mixed": mixed / total if total else None}

def main():
    tasks, meta, cells = load()
    primary = [compare(tasks, cells, "resolved", a, b) for a, b in COMPARISONS]
    ps = [c.get("p_signflip", 1.0) for c in primary]
    for c, r in zip(primary, holm(ps)):
        c["holm_reject_at_0.05"] = r
    floor_leaky = [t for t in tasks if (score(cells[(t, "none")], "memory_ok") or 0) >= 2 / 3]
    kept = [t for t in tasks if t not in floor_leaky]
    res = {
        "primary_resolved": {f"{a}_vs_{b}": c for (a, b), c in zip(COMPARISONS, primary)},
        "secondary_memory_ok": {f"{a}_vs_{b}": compare(tasks, cells, "memory_ok", a, b) for a, b in COMPARISONS},
        "secondary_original_ok": {f"{a}_vs_{b}": compare(tasks, cells, "original_ok", a, b) for a, b in COMPARISONS},
        "by_type": {ty: {f"{a}_vs_{b}": compare([t for t in tasks if meta[t]["type"] == ty], cells, "resolved", a, b)
                         for a, b in COMPARISONS} for ty in ("decision", "superseded", "obligation")},
        "floor": {"none_memory_ok_rate": st.mean(x for x in (score(cells[(t, "none")], "memory_ok") for t in tasks) if x is not None)
                  if any(cells[(t, "none")] for t in tasks) else None,
                  "tasks_floor_solved": floor_leaky},
        "excluding_floor_solved": {f"{a}_vs_{b}": compare(kept, cells, "resolved", a, b) for a, b in COMPARISONS},
        "sensitivity_infra_as_unresolved": {f"{a}_vs_{b}": compare(tasks, cells, "resolved", a, b, True) for a, b in COMPARISONS},
        "consistency": consistency(tasks, cells),
        "cost": {a: arm_cost(tasks, cells, a) for a in ARMS},
    }
    out = Path(os.environ.get("EVAL1B_ANALYSIS_OUT", E / "results" / "analysis.json"))
    out.write_text(json.dumps(res, indent=1))
    print(json.dumps(res, indent=1))

main()
