#!/usr/bin/env python3
import json, os, random, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path
from threading import Lock

E = Path(os.environ["EVAL1B_ROOT"])
CAP = float(os.environ.get("EVAL1B_CAP", "700"))
CHECK_AT = float(os.environ.get("EVAL1B_CHECK_AT", "350"))
CHECK_AFTER = int(os.environ.get("EVAL1B_CHECK_AFTER", "0"))
LOAD_LIMIT = float(os.environ.get("EVAL1B_LOAD_LIMIT", "20"))
PER_SESSION_MAX = 15.0
SCRIPTS = Path(__file__).parent
ARMS = ("none", "search", "due")
lock = Lock()
state = {"spend": 0.0, "costs": [], "stopped": None, "total": 0, "inflight": 0, "remaining": 0,
         "finished_here": 0, "checks": {}, "holds": []}

def charged(g):
    u = g["usage"]
    return u.get("cost_usd", 0.0) if u.get("complete") else PER_SESSION_MAX

def infra_failure(sid):
    g = json.loads((E / "runs" / sid / "grade.json").read_text())
    if g.get("timed_out"):
        return False
    u = g["usage"]
    if not u.get("complete"):
        return True
    return bool(u.get("api_error_status")) or (u.get("is_error") and u.get("subtype") not in ("success", "error_max_budget_usd", "error_max_turns"))

def usage_limit(rd):
    p = rd / "session.jsonl"
    if not p.exists():
        return None
    for line in p.read_text().splitlines():
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        if ev.get("api_error") == "usage_limit_reached":
            info = (ev.get("api_error_params") or {}).get("rate_limit_info") or {}
            return {"status": ev.get("api_error_status"), "limit": info.get("rateLimitType"), "resets_at": info.get("resetsAt")}
    return None

def hold_dir(sid):
    d = E / "held"
    d.mkdir(exist_ok=True)
    n = 1
    while (d / f"{sid}.{n}").exists():
        n += 1
    return d / f"{sid}.{n}"

def wait_for_load():
    while os.getloadavg()[0] > LOAD_LIMIT:
        time.sleep(60)

def projection():
    if not state["costs"]:
        return None
    return state["spend"] + st_mean(state["costs"]) * state["remaining"] * 1.10

def st_mean(xs):
    return sum(xs) / len(xs)

def run_one(task, arm, k):
    sid = f"{task}-{arm}-r{k}"
    for attempt in (1, 2):
        wait_for_load()
        with lock:
            if state["stopped"]:
                return sid, "not_started"
            if state["spend"] + (state["inflight"] + 1) * PER_SESSION_MAX > CAP:
                state["stopped"] = "hard_cap"; return sid, "not_started"
            state["inflight"] += 1
        if attempt == 2:
            rd = E / "runs" / sid
            if rd.exists():
                rd.rename(E / "runs" / f"{sid}.failed1")
        try:
            subprocess.run([sys.executable, str(SCRIPTS / "run_session1b.py"), task, arm, str(k)], cwd=SCRIPTS)
            subprocess.run([sys.executable, str(SCRIPTS / "grade1b.py"), sid], cwd=SCRIPTS)
            g = json.loads((E / "runs" / sid / "grade.json").read_text())
            cost = charged(g)
        except Exception:
            with lock:
                state["inflight"] -= 1; state["spend"] += PER_SESSION_MAX; state["stopped"] = state["stopped"] or f"harness error in {sid}"
            raise
        limit = usage_limit(E / "runs" / sid)
        with lock:
            state["inflight"] -= 1
            state["spend"] += cost
            rec = {"t": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "sid": sid, "attempt": attempt,
                   "resolved": g["resolved"], "memory_ok": g["memory_ok"], "cost": round(cost, 4),
                   "estimated": not g["usage"].get("complete"), "timed_out": g["timed_out"]}
            if limit:
                dest = hold_dir(sid)
                (E / "runs" / sid).rename(dest)
                hold = {"sid": sid, "moved_to": str(dest), **limit}
                first = E / "runs" / f"{sid}.failed1"
                if first.exists():
                    first.rename(dest.parent / f"{dest.name}-failed1")
                    hold["failed1_moved_to"] = str(dest.parent / f"{dest.name}-failed1")
                state["holds"].append(hold)
                state["stopped"] = state["stopped"] or f"usage limit in {sid}"
                rec.update(held=True, usage_limit=limit)
            elif not infra_failure(sid):
                state["costs"].append(cost)
                state["remaining"] -= 1
                state["finished_here"] += 1
            proj = projection()
            rec.update(spend=round(state["spend"], 2), projection=None if proj is None else round(proj, 1))
            with open(E / "results" / "progress.jsonl", "a") as f:
                f.write(json.dumps(rec) + "\n")
            triggers = {"spend": state["spend"] >= CHECK_AT,
                        "sessions": bool(CHECK_AFTER) and state["finished_here"] >= CHECK_AFTER}
            for name, hit in triggers.items():
                if hit and name not in state["checks"] and proj is not None:
                    state["checks"][name] = {"t": rec["t"], "spend": round(state["spend"], 2), "projection": round(proj, 1),
                                             "finished_here": state["finished_here"], "passed": proj <= CAP}
                    (E / "results" / "projection-check.json").write_text(json.dumps(state["checks"]))
                    if proj > CAP and not state["stopped"]:
                        state["stopped"] = f"projection {proj:.0f} above {CAP:.0f} at spend {state['spend']:.0f}"
        if limit:
            return sid, "held_usage_limit"
        if not infra_failure(sid):
            return sid, "done"
    with lock:
        state["remaining"] -= 1
        with open(E / "results" / "failures.jsonl", "a") as f:
            f.write(json.dumps({"sid": sid}) + "\n")
    return sid, "infra_failed_twice"

def restore(items):
    for g in list((E / "runs").glob("*/grade.json")) + list((E / "held").glob("*/grade.json")):
        state["spend"] += charged(json.loads(g.read_text()))
    done = 0
    for t, a, k in items:
        sid = f"{t}-{a}-r{k}"
        p = E / "runs" / sid / "grade.json"
        if p.exists():
            done += 1
            if not infra_failure(sid):
                state["costs"].append(charged(json.loads(p.read_text())))
    state["remaining"] = len(items) - done

def main():
    (E / "results").mkdir(exist_ok=True)
    arms = sys.argv[1].split(",") if len(sys.argv) > 1 else list(ARMS)
    tasks = json.loads((E / "tasks" / "index.json").read_text())
    items = [(t, a, k) for t in tasks for a in ARMS for k in (1, 2, 3)]
    random.Random(20261208).shuffle(items)
    (E / "results" / "order.json").write_text(json.dumps(items))
    state["total"] = len(items)
    for arm in ARMS:
        r = subprocess.run([sys.executable, str(SCRIPTS / "sandbox_check1b.py"), items[0][0], arm], cwd=SCRIPTS,
                           capture_output=True, text=True)
        (E / "results" / f"sandbox-check-{arm}.json").write_text(r.stdout)
        if r.returncode:
            print("sandbox check failed for", arm, r.stdout, r.stderr[-2000:]); sys.exit(1)
    restore(items)
    items = [i for i in items if i[1] in arms and not (E / "runs" / f"{i[0]}-{i[1]}-r{i[2]}" / "grade.json").exists()]
    with ThreadPoolExecutor(max_workers=3) as ex:
        futs = [ex.submit(run_one, *i) for i in items]
        for f in as_completed(futs):
            print(*f.result(), flush=True)
    out = {"spend": state["spend"], "stopped": state["stopped"], "valid_sessions": len(state["costs"]),
           "remaining": state["remaining"], "projection_checks": state["checks"], "holds": state["holds"]}
    (E / "results" / "stop.json").write_text(json.dumps(out))
    print(json.dumps(out))
    sys.exit(3 if state["holds"] else 0)

if __name__ == "__main__":
    main()
