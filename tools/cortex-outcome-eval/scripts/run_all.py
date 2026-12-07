#!/usr/bin/env python3
"""Run all Stage 1 sessions in a seeded random order with spend controls.

- Order: random.Random(20261207) shuffle of (task, arm) pairs.
- Concurrency: 3 sessions at a time.
- Each finished session is graded at once; its list-price cost is added to spend.
- Hard cap $536: no session is started when spend + 12 (the per-session budget cap) would exceed it.
- $300 check: once spend reaches $300, stop starting sessions if the projected
  total (mean cost per finished session x 100 x 1.10) is above $536.
- Infrastructure failure (no result event, provider/API error, or crash before any
  model call) is rerun once; a second failure is recorded in failures.json.
Writes results/progress.jsonl and results/stop.json.
"""
import json, random, subprocess, sys, time
from concurrent.futures import ThreadPoolExecutor, as_completed
from pathlib import Path
from threading import Lock
from evallib import E

CAP, CHECK_AT, EXPECTED_HIGH, PER_SESSION_MAX, N_SESSIONS = 536.0, 300.0, 536.0, 12.0, 100
SCRIPTS = Path(__file__).parent
lock = Lock()
state = {"spend": 0.0, "costs": [], "stopped": None}

def infra_failure(sid):
    g = json.loads((E / "runs" / sid / "grade.json").read_text())
    u = g["usage"]
    if not u.get("complete"):
        return True
    return bool(u.get("api_error_status")) or (u.get("is_error") and u.get("subtype") not in ("success", "error_max_budget_usd", "error_max_turns"))

def run_one(task, arm):
    sid = f"{task}-{arm}"
    for attempt in (1, 2):
        with lock:
            if state["stopped"]:
                return sid, "not_started"
            if state["spend"] + PER_SESSION_MAX > CAP:
                state["stopped"] = "hard_cap"; return sid, "not_started"
        if attempt == 2:
            rd = E / "runs" / sid
            rd.rename(E / "runs" / f"{sid}.failed1") if rd.exists() else None
        subprocess.run([sys.executable, str(SCRIPTS / "run_session.py"), task, arm], cwd=SCRIPTS)
        subprocess.run([sys.executable, str(SCRIPTS / "grade.py"), sid], cwd=SCRIPTS)
        g = json.loads((E / "runs" / sid / "grade.json").read_text())
        cost = g["usage"].get("cost_usd", 0.0)
        with lock:
            state["spend"] += cost
            state["costs"].append(cost)
            n = len(state["costs"])
            proj = sum(state["costs"]) / n * N_SESSIONS * 1.10
            rec = {"t": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "sid": sid, "attempt": attempt,
                   "resolved": g["resolved"], "cost": round(cost, 4), "spend": round(state["spend"], 2),
                   "projection": round(proj, 1)}
            with open(E / "results" / "progress.jsonl", "a") as f:
                f.write(json.dumps(rec) + "\n")
            if state["spend"] >= CHECK_AT and proj > EXPECTED_HIGH and not state["stopped"]:
                state["stopped"] = f"projection {proj:.0f} above {EXPECTED_HIGH} at spend {state['spend']:.0f}"
        if not infra_failure(sid):
            return sid, "done"
    with open(E / "results" / "failures.jsonl", "a") as f:
        f.write(json.dumps({"sid": sid}) + "\n")
    return sid, "infra_failed_twice"

def main():
    (E / "results").mkdir(exist_ok=True)
    tasks = json.loads((E / "tasks" / "index.json").read_text())
    pairs = [(t, a) for t in tasks for a in ("packet", "search")]
    random.Random(20261207).shuffle(pairs)
    (E / "results" / "order.json").write_text(json.dumps(pairs))
    for g in (E / "runs").glob("*/grade.json"):  # resume: count spend already incurred
        c = json.loads(g.read_text())["usage"].get("cost_usd", 0.0)
        state["spend"] += c; state["costs"].append(c)
    pairs = [p for p in pairs if not (E / "runs" / f"{p[0]}-{p[1]}" / "grade.json").exists()]
    with ThreadPoolExecutor(max_workers=3) as ex:
        futs = [ex.submit(run_one, t, a) for t, a in pairs]
        for f in as_completed(futs):
            print(*f.result(), flush=True)
    (E / "results" / "stop.json").write_text(json.dumps({"spend": state["spend"], "stopped": state["stopped"],
                                                         "sessions": len(state["costs"])}))
    print("spend", round(state["spend"], 2), "stopped", state["stopped"])

main()
