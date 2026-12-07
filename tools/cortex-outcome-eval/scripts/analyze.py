#!/usr/bin/env python3
"""Pre-registered Stage 1 analysis: Packet vs Search on paired resolve outcomes.

Primary: McNemar exact two-sided test on discordant pairs (alpha 0.05, one
comparison in Stage 1), paired difference Packet - Search with a Newcombe
hybrid-score 95% interval (method 10). Rescue = Packet resolves, Search does not;
Harm = Search resolves, Packet does not. Cost per resolved task per arm with a
percentile bootstrap (10,000 resamples over tasks, seed 20261207). Secondary:
memory-relevant / memory-neutral strata. Sensitivity: infra failures counted
as unresolved. Writes results/analysis.json.
"""
import json, math, random, statistics as st
from evallib import E

def wilson(x, n, z=1.959964):
    if n == 0:
        return (0.0, 1.0)
    p = x / n
    den = 1 + z * z / n
    c = (p + z * z / (2 * n)) / den
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / den
    return (c - h, c + h)

def newcombe_paired(a, b, c, d):
    n = a + b + c + d
    p1, p2 = (a + b) / n, (a + c) / n
    l1, u1 = wilson(a + b, n); l2, u2 = wilson(a + c, n)
    A = (a + b) * (c + d) * (a + c) * (b + d)
    phi = (a * d - b * c) / math.sqrt(A) if A else 0.0
    D = p1 - p2
    lo = D - math.sqrt(max(0.0, (p1 - l1) ** 2 - 2 * phi * (p1 - l1) * (u2 - p2) + (u2 - p2) ** 2))
    hi = D + math.sqrt(max(0.0, (u1 - p1) ** 2 - 2 * phi * (u1 - p1) * (p2 - l2) + (p2 - l2) ** 2))
    return D, lo, hi

def mcnemar_exact(b, c):
    n = b + c
    if n == 0:
        return 1.0
    k = min(b, c)
    p = sum(math.comb(n, i) for i in range(k + 1)) / 2 ** n
    return min(1.0, 2 * p)

def n_needed(delta, pd, alpha=0.05, power=0.80):
    za = {0.05: 1.959964, 0.025: 2.241403}[alpha]; zb = 0.841621
    return math.ceil(((za * math.sqrt(pd) + zb * math.sqrt(pd - delta * delta)) / delta) ** 2)

def load():
    tasks = json.loads((E / "tasks" / "index.json").read_text())
    labels = json.loads((E / "labels" / "labels.json").read_text())
    rows = {}
    for t in tasks:
        for arm in ("packet", "search"):
            p = E / "runs" / f"{t}-{arm}" / "grade.json"
            rows[(t, arm)] = json.loads(p.read_text()) if p.exists() else None
    return tasks, labels, rows

def infra(g):
    if g is None:
        return True
    u = g["usage"]
    return not u.get("complete") or bool(u.get("api_error_status"))

def paired(tasks, rows, count_infra_as_fail):
    pairs = []
    for t in tasks:
        gp, gs = rows[(t, "packet")], rows[(t, "search")]
        if (infra(gp) or infra(gs)) and not count_infra_as_fail:
            continue
        rp = bool(gp and not infra(gp) and gp["resolved"])
        rs = bool(gs and not infra(gs) and gs["resolved"])
        pairs.append((t, rp, rs))
    return pairs

def table(pairs):
    a = sum(1 for _, p, s in pairs if p and s); b = sum(1 for _, p, s in pairs if p and not s)
    c = sum(1 for _, p, s in pairs if s and not p); d = sum(1 for _, p, s in pairs if not p and not s)
    n = len(pairs)
    out = {"n": n, "both": a, "rescue_packet_only": b, "harm_search_only": c, "neither": d}
    if n:
        D, lo, hi = newcombe_paired(a, b, c, d)
        out.update(resolve_packet=(a + b) / n, resolve_search=(a + c) / n, diff=D, diff_ci95=[lo, hi],
                   mcnemar_p=mcnemar_exact(b, c), discordant_share=(b + c) / n,
                   rescue_rate=b / n, harm_rate=c / n)
    return out

def cost_block(tasks, rows, arm, seed=20261207, B=10000):
    ok = [t for t in tasks if rows[(t, arm)] and rows[(t, arm)]["usage"].get("complete")]
    costs = {t: rows[(t, arm)]["usage"]["cost_usd"] for t in ok}
    res = {t: rows[(t, arm)]["resolved"] for t in ok}
    u = [rows[(t, arm)]["usage"] for t in ok]
    tot = lambda k: sum(x[k] for x in u)
    split = {k: tot(k) for k in ("uncached_input", "cache_write", "cache_read", "output")}
    allin = split["uncached_input"] + split["cache_write"] + split["cache_read"]
    out = {"sessions": len(ok), "total_cost": sum(costs.values()), "resolved": sum(res.values()),
           "cost_mean": st.mean(costs.values()) if costs else None,
           "cost_median": st.median(costs.values()) if costs else None,
           "tokens": split, "cache_hit_rate": split["cache_read"] / allin if allin else None,
           "turns_mean": st.mean(x.get("num_turns") or 0 for x in u) if u else None,
           "wall_mean_s": st.mean(rows[(t, arm)]["wall_seconds"] for t in ok) if ok else None,
           "sessions_calling_cortex_recall": sum(1 for t in ok if rows[(t, arm)]["tools"]["cortex_recall_calls"] > 0),
           "sessions_touching_memory_dir": sum(1 for t in ok if rows[(t, arm)]["tools"]["memory_dir_tool_calls"] > 0)}
    out["cost_per_resolved"] = out["total_cost"] / out["resolved"] if out["resolved"] else None
    rng = random.Random(seed); boots = []
    for _ in range(B):
        s = [rng.choice(ok) for _ in ok]
        r = sum(res[t] for t in s)
        if r:
            boots.append(sum(costs[t] for t in s) / r)
    boots.sort()
    if boots:
        out["cost_per_resolved_ci95"] = [boots[int(0.025 * len(boots))], boots[int(0.975 * len(boots)) - 1]]
    return out

def main():
    tasks, labels, rows = load()
    primary = table(paired(tasks, rows, False))
    sens = table(paired(tasks, rows, True))
    strata = {}
    for lab in ("memory-relevant", "memory-neutral"):
        ts = [t for t in tasks if labels.get(t, {}).get("stratum") == lab]
        strata[lab] = table(paired(ts, rows, False))
    pd = primary.get("discordant_share", 0)
    recompute = {"pd": pd}
    if pd:
        for delta in (0.10, 0.15):
            if pd > delta * delta:
                recompute[f"N_delta{int(delta*100)}_alpha05"] = n_needed(delta, pd)
                recompute[f"N_delta{int(delta*100)}_alpha025"] = n_needed(delta, pd, 0.025)
    res = {"primary": primary, "sensitivity_infra_as_unresolved": sens, "strata": strata,
           "cost": {arm: cost_block(tasks, rows, arm) for arm in ("packet", "search")},
           "recompute_N": recompute}
    (E / "results" / "analysis.json").write_text(json.dumps(res, indent=1))
    print(json.dumps(res, indent=1))

main()
