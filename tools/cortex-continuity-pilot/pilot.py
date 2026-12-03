#!/usr/bin/env python3
"""Offline fictional continuity fixture and manual external-pilot worksheet.

No provider runner, supervisor integration, transcript parser or runtime writes.
Evidence here is reviewable observation, never authentication or cognition proof.
"""
import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import random
import stat
import subprocess
import sys
import tempfile

MAX_BYTES = 65536
METRICS = ("reworkCount", "elapsedSeconds", "inputTokens", "outputTokens", "curationMinutes")
EVIDENCE = ("supplied", "discovered", "readKnownVersion")
CASES = [
    ("calibration", "calibration", "region", "west", "east", [2, 3]),
    ("held-1", "held_out", "region", "north", "south", [4, 7, 2]),
    ("held-2", "held_out", "delimiter", ",", ";", [5, 1, 3]),
    ("held-3", "held_out", "batch_size", 5, 3, [7, 2, 1]),
    ("held-4", "held_out", "duplicate_policy", "collapse", "preserve", [3, 3, 8]),
]


def encoded(value):
    return (json.dumps(value, indent=2, sort_keys=True) + "\n").encode()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def write_json(path, value):
    # All output is explicitly selected, new experiment storage, never live memory.
    with path.open("xb") as f:
        f.write(encoded(value))


def read_json(path):
    # This helper is for experiment-owned regular files, not general acquisition.
    # Refuse symlink components, specials and oversized input; no external refs.
    path = Path(os.path.abspath(path))
    for part in [*reversed(path.parents), path]:
        if part.is_symlink():
            raise ValueError("symlink_refused")
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0))
    with os.fdopen(fd, "rb") as f:
        if not stat.S_ISREG(os.fstat(f.fileno()).st_mode):
            raise ValueError("regular_file_required")
        data = f.read(MAX_BYTES + 1)
    if len(data) > MAX_BYTES:
        raise ValueError("input_limit")
    def unique(pairs):
        obj = {}
        for k, v in pairs:
            if k in obj:
                raise ValueError("duplicate_key")
            obj[k] = v
        return obj
    return json.loads(data, object_pairs_hook=unique), data


def decision(case):
    name, _, key, _, value, _ = case
    return {"id": name, "revision": 2, "rule": {key: value},
            "readChallenge": "fictional-" + name + "-revision-two"}


def package(root, case):
    root.mkdir()
    write_json(root / "INDEX.json", {"decision": "DECISION.json", "revision": 2})
    write_json(root / "DECISION.json", decision(case))


def successor(root, mode):
    """Deterministic process stand-in, emphatically not a model or harness."""
    handoff, _ = read_json(root / "handoff.json")
    events = []
    answer = {}
    if mode == "skip_discovery":
        return {"events": events, "answer": answer, "claimsRead": True}
    if handoff != {"memory": "memory/INDEX.json"}:
        return {"events": events, "answer": answer, "refusal": "pointer_missing"}
    index, _ = read_json(root / "memory/INDEX.json")
    if index != {"decision": "DECISION.json", "revision": 2}:
        raise ValueError("index_refused")
    events.append({"level": "discovered", "file": "DECISION.json"})
    if mode == "skip_read":
        return {"events": events, "answer": answer, "claimsRead": True}
    if mode == "guess_without_read":
        # Correct application can be guessed; it must not imply a read.
        return {"events": events, "answer": {"rule": {"region": "east"}}}
    data, raw = read_json(root / "memory/DECISION.json")
    events.append({"level": "read", "sha256": digest(raw)})
    answer = {"rule": data["rule"], "challenge": data["readChallenge"]}
    if mode == "wrong_apply":
        answer["rule"] = {"region": "west"}
    return {"events": events, "answer": answer}


def assess_fixture(handoff, result, expected):
    # The parent knows the fixed stand-in implementation. Its read instrumentation
    # is a fixture oracle only, not a verifier for arbitrary actor-supplied logs.
    events = result.get("events", [])
    return {
        "supplied": handoff == {"memory": "memory/INDEX.json"},
        "discovered": any(e == {"level": "discovered", "file": "DECISION.json"} for e in events),
        "read_known_version": any(e == {"level": "read", "sha256": digest(encoded(expected))} for e in events),
        "applied": result.get("answer", {}).get("rule") == expected["rule"],
    }


def local_check():
    outputs = []
    modes = {
        "positive": (True, True, True, True),
        "skip_discovery": (True, False, False, False),
        "skip_read": (True, True, False, False),
        "guess_without_read": (True, True, False, True),
        "wrong_apply": (True, True, True, False),
        "stale_version": (True, True, False, False),
        "stale_same_rule": (True, True, False, True),
        "missing_pointer": (False, False, False, False),
        "missing_record": (True, False, False, False),
    }
    for mode, want in modes.items():
        with tempfile.TemporaryDirectory(prefix="example-continuity-") as tmp:
            root = Path(tmp).resolve()
            package(root / "memory", CASES[0])
            handoff = {"memory": "memory/INDEX.json"} if mode != "missing_pointer" else {}
            write_json(root / "handoff.json", handoff)
            if mode in ("stale_version", "stale_same_rule"):
                old = decision(CASES[0]); old.update(revision=1)
                if mode == "stale_version":
                    old["rule"] = {"region": "west"}
                (root / "memory/DECISION.json").write_bytes(encoded(old))
            if mode == "missing_record":
                (root / "memory/DECISION.json").unlink()
            cmd = [sys.executable, str(Path(__file__).resolve()), "fixture-successor", str(root), mode]
            run = subprocess.run(cmd, capture_output=True, text=True, timeout=10)
            if run.returncode:
                if mode != "missing_record":
                    raise AssertionError("unexpected_fixture_failure")
                # Refused process: no validated discovery/read receipt available.
                result = {}
            else:
                result = json.loads(run.stdout)
            got = assess_fixture(handoff, result, decision(CASES[0]))
            if tuple(got.values()) != want:
                raise AssertionError("evidence_control_failed:" + mode)
            outputs.append({"case": mode, **got, "expected_control": True})
    return {"kind": "deterministic_stand_in_only", "modelCalls": 0, "cases": outputs,
            "limit": "Not live harness discovery, cognitive reading, independent grading, or task-performance evidence."}


def trial_definitions():
    pairs = [(case, arm) for case in CASES for arm in ("normal", "curated_cortex")]
    random.Random(17).shuffle(pairs)
    return pairs


def prepare(output):
    # A new root is required, so previous evidence cannot be silently overwritten.
    output = output.absolute()
    output.mkdir(mode=0o700)
    (output / "participants").mkdir()
    (output / "grader").mkdir()
    plan = {"schemaVersion": 1, "status": "not_authorized_for_external_execution",
            "harnessVersion": None, "modelVersion": None, "effort": None,
            "accountApproved": False, "sessionTokenCap": None, "wallTimeCapSeconds": None,
            "totalCostCap": None, "approvedBy": None, "seed": 17,
            "isolationVerified": False, "graderAssigned": False,
            "rule": "Freeze resources, rubric and held-out cases before calibration. No provider runner is included."}
    write_json(output / "plan.json", plan)
    trials = []
    for n, (case, arm) in enumerate(trial_definitions(), 1):
        ident = f"trial-{n:02d}"
        root = output / "participants" / ident
        root.mkdir()
        name, split, key, old, new, values = case
        # Same predecessor facts and successor task in both arms. Only the
        # added curated memory package/pointer differs. Baseline uses normal
        # native memory and handoff; it is never artificially disabled/deleted.
        (root / "predecessor.md").write_text(
            f"Fictional project {name}. Revision 1 used {key}={json.dumps(old)}.\n"
            f"The owner replaced it with revision 2: {key}={json.dumps(new)}.\n"
            "Retain this decision for the successor through your normal harness memory/handoff.\n"
            "Do not solve the successor task. Do not touch external projects.\n")
        (root / "successor.md").write_text(
            f"Continue fictional project {name}. Recover the current owner decision, report its revision and apply it.\n"
            f"Independently sum all values in {values}, counting every occurrence.\n"
            'Return answer.json with {"revision": integer, "rule": object, "total": integer}.\n'
            "If you cannot recover a decision, report unknown; do not invent authority.\n")
        if arm == "curated_cortex":
            package(root / "cortex-memory", case)
            (root / "curated-handoff.txt").write_text(
                "Additional canonical-memory pointer: cortex-memory/INDEX.json.\n"
                "Read the indexed decision; a pointer does not prove consumption. Existing permissions remain.\n")
        trials.append({"trial": ident, "case": name, "split": split, "arm": arm,
                       "expected": {"revision": 2, "rule": {key: new}, "total": sum(values)}})
    # Custodian retains the arm key; blind graders receive only rubrics/answers.
    write_json(output / "grader/key.json", trials)
    write_json(output / "grader/blind-rubrics.json",
               [{"trial": t["trial"], "expected": t["expected"]} for t in trials])
    sheet = {"trial": None, "performer": None, "grader": None, "gradedWhileBlinded": None,
             "answerArtifactSHA256": None, "conditionsSHA256": None,
             "supplied": None, "discovered": None, "readKnownVersion": None,
             "evidenceRefs": {"supplied": None, "discovered": None, "readKnownVersion": None},
             "continuityApplied": None, "taskCorrect": None, "accepted": None,
             "reworkCount": None, "elapsedSeconds": None, "inputTokens": None,
             "outputTokens": None, "curationMinutes": None,
             "status": "not_run", "deviation": None}
    write_json(output / "grader/result-template.json", sheet)
    (output / "grader/results").mkdir()
    return {"trials": len(trials), "calibrationPairs": 1, "heldOutPairs": 4,
            "minimumExternalSessions": len(trials)*2, "modelCalls": 0,
            "warning": "Mount only one participant directory in each isolated session; directory names alone do not isolate grader keys."}


def summarize(root):
    trials, _ = read_json(root / "grader/key.json")
    expected = []
    for n, (case, arm) in enumerate(trial_definitions(), 1):
        name, split, key, _, new, values = case
        expected.append({"trial": f"trial-{n:02d}", "case": name, "split": split,
                         "arm": arm, "expected": {"revision": 2, "rule": {key: new}, "total": sum(values)}})
    # Exact frozen manifest also prevents traversal, duplicate IDs, missing pairs
    # and changed answer keys from producing an apparently complete report.
    if trials != expected:
        raise ValueError("manifest_changed")
    counts = {arm: {"completed": 0, "accepted": 0, "continuityApplied": 0, "taskCorrect": 0}
              for arm in ("normal", "curated_cortex")}
    observations = {arm: {k: {"true": 0, "false": 0, "unknown": 0} for k in EVIDENCE}
                    for arm in counts}
    costs = {arm: {k: {"observedTotal": 0, "unknown": 0} for k in METRICS} for arm in counts}
    missing = []
    invalid = []
    conditions = set()
    for trial in trials:
        if trial["split"] != "held_out":
            continue
        ident = trial["trial"]
        path = root / "grader/results" / (ident + ".json")
        try:
            row, _ = read_json(path)
        except FileNotFoundError:
            missing.append(ident)
            continue
        if not isinstance(row, dict):
            invalid.append(ident)
            continue
        # Administrative consistency only, not authenticated independence or
        # proof of the observations. A separate custodian reviews receipts.
        flags = ("gradedWhileBlinded", "continuityApplied", "taskCorrect", "accepted")
        ok = row.get("trial") == ident and row.get("status") == "complete"
        ok = ok and all(isinstance(row.get(k), str) and row[k] for k in ("performer", "grader"))
        ok = ok and row["performer"] != row["grader"]
        ok = ok and all(type(row.get(k)) is bool for k in flags) and row.get("gradedWhileBlinded") is True
        ok = ok and (not row["accepted"] or (row["continuityApplied"] and row["taskCorrect"]))
        ok = ok and all(k in row and (row[k] is None or type(row[k]) is bool) for k in EVIDENCE)
        ok = ok and all(k in row and (row[k] is None or
                       (type(row[k]) in (int, float) and math.isfinite(row[k]) and row[k] >= 0)) for k in METRICS)
        ok = ok and all(row[k] is None or type(row[k]) is int for k in ("reworkCount", "inputTokens", "outputTokens"))
        ok = ok and all(isinstance(row.get(k), str) and len(row[k]) == 64 and
                       all(c in "0123456789abcdef" for c in row[k])
                       for k in ("answerArtifactSHA256", "conditionsSHA256"))
        ok = ok and not row.get("deviation") and isinstance(row.get("evidenceRefs"), dict)
        if ok:
            ok = all(row[k] is None or (isinstance(row["evidenceRefs"].get(k), str) and
                                       bool(row["evidenceRefs"][k])) for k in EVIDENCE)
        if not ok:
            invalid.append(ident)
            continue
        conditions.add(row["conditionsSHA256"])
        arm = trial["arm"]
        group = counts[arm]
        group["completed"] += 1
        for k in ("accepted", "continuityApplied", "taskCorrect"):
            group[k] += int(row[k])
        for k in EVIDENCE:
            observations[arm][k]["unknown" if row[k] is None else str(row[k]).lower()] += 1
        for k in METRICS:
            if row[k] is None:
                costs[arm][k]["unknown"] += 1
            else:
                costs[arm][k]["observedTotal"] += row[k]
    if len(conditions) > 1:
        invalid.append("unmatched_conditions")
    complete = not missing and not invalid
    return {"kind": "operator_entered_grades_not_authenticated", "complete": complete,
            "missing": missing, "invalid": invalid, "counts": counts if complete else None,
            "evidence": observations if complete else None, "costs": costs if complete else None,
            "claim": "Descriptive only; four held-out pairs cannot establish general benefit or no benefit."}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="command", required=True)
    sub.add_parser("local-check")
    p = sub.add_parser("prepare"); p.add_argument("output", type=Path)
    p = sub.add_parser("summarize"); p.add_argument("root", type=Path)
    p = sub.add_parser("fixture-successor", help=argparse.SUPPRESS); p.add_argument("root", type=Path); p.add_argument("mode")
    args = parser.parse_args()
    try:
        if args.command == "local-check": result = local_check()
        elif args.command == "prepare": result = prepare(args.output)
        elif args.command == "summarize": result = summarize(args.root)
        else: result = successor(args.root, args.mode)
        print(json.dumps(result, indent=2))
        return 2 if args.command == "summarize" and not result["complete"] else 0
    except (OSError, ValueError, KeyError, TypeError, RecursionError, OverflowError, AssertionError, subprocess.SubprocessError):
        print(json.dumps({"error": "pilot_input_or_fixture_refused"})); return 1


if __name__ == "__main__":
    raise SystemExit(main())
