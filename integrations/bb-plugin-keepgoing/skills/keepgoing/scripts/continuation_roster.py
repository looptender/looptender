#!/usr/bin/env python3
"""Read-only audit of explicitly captured BB direct-lane listings.

No BB invocation, runtime writes, authority checks or completion declaration.
All captures and output belong outside the checkout and remain private.
"""
import argparse
import json
import re
import sys

LIMIT = 1024 * 1024
MAX_LANES = 2000  # Resource bound only, never a completeness test.
ID = re.compile(r"thr_[A-Za-z0-9_-]{1,190}\Z")


def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("duplicate_key")
        result[key] = value
    return result


def load(path):
    with open(path, "rb") as source:
        data = source.read(LIMIT + 1)
    if len(data) > LIMIT:
        raise ValueError("capture_too_large")
    return json.loads(data.decode("utf-8"), object_pairs_hook=unique_object)


def thread(value):
    if not isinstance(value, str) or not ID.fullmatch(value):
        raise ValueError("invalid_thread")
    return value


def roster(rows, parent):
    if not isinstance(rows, list) or len(rows) > MAX_LANES:
        raise ValueError("incomplete_listing")
    ids = set()
    for row in rows:
        if not isinstance(row, dict):
            raise ValueError("invalid_listing")
        lane = thread(row.get("id"))
        if lane == parent or lane in ids:
            raise ValueError("duplicate_or_self_lane")
        if row.get("parentThreadId") != parent:
            raise ValueError("wrong_parent")
        # Archived/deleted rows are deliberately retained. Disappearance is
        # neither completion nor permission to discard an obligation.
        ids.add(lane)
    return ids


def snapshot(value, parent):
    # Coverage must come from a separately established complete snapshot, not
    # array length. This is a supplied declaration, not authenticated evidence.
    if not isinstance(value, dict) or value.get("parentThreadId") != parent:
        raise ValueError("unbound_snapshot")
    coverage = value.get("coverage")
    if (not isinstance(coverage, dict)
            or any(coverage.get(key) is not True for key in ("complete", "includeHidden", "includeArchived"))
            or type(coverage.get("expectedCount")) is not int
            or not isinstance(coverage.get("evidenceRef"), str)
            or not 1 <= len(coverage["evidenceRef"].strip()) <= 1000):
        raise ValueError("unverified_coverage")
    ids = roster(value.get("threads"), parent)
    if len(ids) != coverage["expectedCount"]:
        raise ValueError("coverage_count_mismatch")
    return ids


def capture(source, destination, before_source, before_destination):
    thread(source)
    thread(destination)
    if source == destination:
        raise ValueError("same_thread")
    old = snapshot(before_source, source)
    current = snapshot(before_destination, destination)
    if old & current or destination in old or source in current:
        raise ValueError("conflicting_rosters")
    return {"schemaVersion": 1, "source": source, "destination": destination,
            "sourceLanes": sorted(old), "destinationLanes": sorted(current)}


def verify(baseline, source_now, destination_now):
    if (not isinstance(baseline, dict) or set(baseline) != {
            "schemaVersion", "source", "destination", "sourceLanes", "destinationLanes"}
            or type(baseline["schemaVersion"]) is not int or baseline["schemaVersion"] != 1):
        raise ValueError("invalid_baseline")
    source, target = thread(baseline["source"]), thread(baseline["destination"])
    if source == target:
        raise ValueError("same_thread")
    def baseline_ids(key, parent):
        value = baseline[key]
        if not isinstance(value, list):
            raise ValueError("invalid_baseline")
        return roster([{"id": item, "parentThreadId": parent} for item in value], parent)
    old = baseline_ids("sourceLanes", source)
    current = baseline_ids("destinationLanes", target)
    if old & current or target in old or source in current:
        raise ValueError("conflicting_baseline")
    checked = baseline
    remaining = snapshot(source_now, source)
    destination = snapshot(destination_now, target)
    if checked["source"] in destination or checked["destination"] in remaining or remaining & destination:
        raise ValueError("conflicting_rosters")
    # A deleted row is still an obligation, not evidence of a moved lane.
    deleted = {row["id"] for row in destination_now["threads"] if row.get("deletedAt") is not None}
    missing = (set(checked["sourceLanes"]) | set(checked["destinationLanes"])) - (destination - deleted)
    return {"outcome": "verified" if not remaining and not missing else "incomplete",
            "remainingSourceLanes": len(remaining), "missingDestinationLanes": len(missing),
            "scope": "declared_complete_snapshots_direct_lane_ids_only",
            "coverageAuthority": "untrusted_declarations_not_archival_authority"}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    sub = parser.add_subparsers(dest="action", required=True)
    before = sub.add_parser("capture")
    before.add_argument("--source", required=True)
    before.add_argument("--destination", required=True)
    after = sub.add_parser("verify")
    after.add_argument("--baseline", required=True)
    for command in (before, after):
        command.add_argument("--source-list", required=True)
        command.add_argument("--destination-list", required=True)
    args = parser.parse_args()
    try:
        source, destination = load(args.source_list), load(args.destination_list)
        if args.action == "capture":
            result = capture(args.source, args.destination, source, destination)
        else:
            result = verify(load(args.baseline), source, destination)
        print(json.dumps(result, sort_keys=True))
        return 1 if result.get("outcome") == "incomplete" else 0
    except (OSError, ValueError, TypeError, RecursionError):
        print('{"outcome":"unavailable","reason":"invalid_or_unreadable_capture"}')
        return 1


if __name__ == "__main__":
    sys.exit(main())
