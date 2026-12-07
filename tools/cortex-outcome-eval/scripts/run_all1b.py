#!/usr/bin/env python3
import json, os, random, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path
from threading import Lock

E = Path(os.environ["EVAL1B_ROOT"])
CAP = float(os.environ.get("EVAL1B_CAP", "700"))
CHECK_AT = float(os.environ.get("EVAL1B_CHECK_AT", "350"))
PER_SESSION_MAX = 15.0
SCRIPTS = Path(__file__).parent
ARMS = ("none", "search", "due")
lock = Lock()
state = {"spend": 0.0, "costs": [], "stopped": None, "total": 0}

def infra_failure(sid):
    u = json.loads((E / "runs" / sid / "grade.json").read_text())["usage"]
    if not u.get("complete"):
        return True
    return bool(u.get("api_error_status")) or (u.get("is_error") and u.get("subtype") not in ("success", "error_max_budget_usd", "error_max_turns"))

def run_one(task, arm, k):
    sid = f"{task}-{arm}-r{k}"
    for attempt in (1, 2):
        with lock:
            if state["stopped"]:
                return sid, "not_started"
            if state["spend"] + PER_SESSION_MAX > CAP:
                state["stopped"] = "hard_cap"; return sid, "not_started"
        if attempt == 2:
            rd = E / "runs" / sid
            if rd.exists():
                rd.rename(E / "runs" / f"{sid}.failed1")
        subprocess.run([sys.executable, str(SCRIPTS / "run_session1b.py"), task, arm, str(k)], cwd=SCRIPTS)
        subprocess.run([sys.executable, str(SCRIPTS / "grade1b.py"), sid], cwd=SCRIPTS)
        g = json.loads((E / "runs" / sid / "grade.json").read_text())
        cost = g["usage"].get("cost_usd", 0.0)
        with lock:
            state["spend"] += cost
            state["costs"].append(cost)
            proj = sum(state["costs"]) / len(state["costs"]) * state["total"] * 1.10
            rec = {"t": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "sid": sid, "attempt": attempt,
                   "resolved": g["resolved"], "memory_ok": g["memory_ok"], "cost": round(cost, 4),
                   "spend": round(state["spend"], 2), "projection": round(proj, 1)}
            with open(E / "results" / "progress.jsonl", "a") as f:
                f.write(json.dumps(rec) + "\n")
            if state["spend"] >= CHECK_AT and proj > CAP and not state["stopped"]:
                state["stopped"] = f"projection {proj:.0f} above {CAP:.0f} at spend {state['spend']:.0f}"
        if not infra_failure(sid):
            return sid, "done"
    with open(E / "results" / "failures.jsonl", "a") as f:
        f.write(json.dumps({"sid": sid}) + "\n")
    return sid, "infra_failed_twice"

def main():
    (E / "results").mkdir(exist_ok=True)
    arms = sys.argv[1].split(",") if len(sys.argv) > 1 else list(ARMS)
    tasks = json.loads((E / "tasks" / "index.json").read_text())
    items = [(t, a, k) for t in tasks for a in ARMS for k in (1, 2, 3)]
    random.Random(20261208).shuffle(items)
    (E / "results" / "order.json").write_text(json.dumps(items))
    state["total"] = len(items)
    for g in (E / "runs").glob("*/grade.json"):
        c = json.loads(g.read_text())["usage"].get("cost_usd", 0.0)
        state["spend"] += c; state["costs"].append(c)
    items = [i for i in items if i[1] in arms and not (E / "runs" / f"{i[0]}-{i[1]}-r{i[2]}" / "grade.json").exists()]
    with ThreadPoolExecutor(max_workers=3) as ex:
        futs = [ex.submit(run_one, *i) for i in items]
        for f in as_completed(futs):
            print(*f.result(), flush=True)
    (E / "results" / "stop.json").write_text(json.dumps({"spend": state["spend"], "stopped": state["stopped"],
                                                         "sessions": len(state["costs"])}))
    print("spend", round(state["spend"], 2), "stopped", state["stopped"])

main()
