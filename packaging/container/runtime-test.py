#!/usr/bin/env python3
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import uuid

HOME = "/var/lib/looptender"
CONFIG = HOME + "/config/looptender.yaml"
STATE = HOME + "/state"
WORK = HOME + "/work"
STAND_IN = "/opt/stand-in"
USER = "10001"
DEFAULT_STOP_GRACE = 10
SKIPPED = 75
NOTE = "Example input needed"

LOOP = {
    "version": 1,
    "loop": {
        "name": "example-container-loop",
        "state_dir": STATE,
        "adapter": "claude",
        "claude": {"cli": STAND_IN + "/claude", "workdir": WORK},
        "prompt": "Continue the fictional example task.",
        "progress": {"stall_after": "1m", "min_wake_interval": "1m", "max_nudges": 3},
        "errors": {"max_reprompts": 3, "backoff": "1s", "failover_on": []},
        "limits": {"max_sends": 40},
        "daemon": {"interval": "10s", "control_poll": "100ms"},
    },
}

RESULT = json.dumps({"type": "result", "is_error": False, "subtype": "success",
                     "session_id": "session_example", "result": "Fictional turn finished"})

AGENTS = {
    "quick": f"""#!/bin/sh
cat >/dev/null
printf '%s\\n' "$*" >>{WORK}/calls
printf '%s\\n' '{RESULT}'
""",
    "leaves-children": f"""#!/bin/sh
cat >/dev/null
printf '%s\\n' "$*" >>{WORK}/calls
for child in 1 2 3; do
    setsid {STAND_IN}/child "$child" </dev/null >/dev/null 2>&1 &
done
printf '%s\\n' '{RESULT}'
""",
    **{f"turn-{turn}-hangs": f"""#!/bin/sh
cat >/dev/null
printf '%s\\n' "$*" >>{WORK}/calls
if [ "$(wc -l <{WORK}/calls)" -eq {turn} ]; then
    exec sleep 600
fi
printf '%s\\n' '{RESULT}'
""" for turn in (1, 2)},
}

CHILD = f"""#!/bin/sh
sleep 3
while read -r key value; do
    if [ "$key" = PPid: ]; then
        parent=$value
    fi
done </proc/$$/status
printf '%s %s\\n' "$$" "$parent" >>{WORK}/children
"""


class Failure(Exception):
    pass


def require(condition, message):
    if not condition:
        raise Failure(message)


def docker(*args, expected=0, timeout=60):
    result = subprocess.run(["docker", *map(str, args)], capture_output=True, text=True, timeout=timeout)
    if expected is not None and result.returncode != expected:
        raise Failure(f"docker {args[0]}: exit {result.returncode}, expected {expected}: "
                      f"{result.stdout[-2000:]}{result.stderr[-2000:]}")
    return result


def until(description, probe, limit=60):
    deadline = time.monotonic() + limit
    while time.monotonic() < deadline:
        value = probe()
        if value:
            return value
        time.sleep(0.5)
    raise Failure(f"no {description} within {limit}s")


class Loop:
    def __init__(self, image, fixture, agent):
        self.image = image
        self.key = "looptender-runtime-" + uuid.uuid4().hex[:12]
        self.volumes = {STATE: self.key + "-state", WORK: self.key + "-work"}
        self.containers = []
        self.config = fixture / "looptender.yaml"
        self.agent = fixture / agent

    def __enter__(self):
        for volume in self.volumes.values():
            docker("volume", "create", volume)
        return self

    def __exit__(self, kind, _error, _trace):
        for container in self.containers:
            if kind:
                logs = docker("logs", container, expected=None)
                print(f"--- {container}\n{logs.stdout[-3000:]}{logs.stderr[-3000:]}", file=sys.stderr)
            docker("rm", "--force", container, expected=None)
        for volume in self.volumes.values():
            docker("volume", "rm", "--force", volume, expected=None)

    def arguments(self):
        out = ["--network", "none", "--env", "LOOPTENDER_NET_PROBE=exit 0",
               "--volume", f"{self.config}:{CONFIG}:ro", "--volume", f"{self.agent}:{STAND_IN}:ro"]
        for path, volume in self.volumes.items():
            out += ["--volume", f"{volume}:{path}"]
        return out

    def once(self, *command, expected=0):
        return docker("run", "--rm", *self.arguments(), self.image, *command, expected=expected)

    def supervise(self):
        name = f"{self.key}-{len(self.containers) + 1}"
        self.containers.append(name)
        docker("run", "--detach", "--name", name, *self.arguments(), self.image)
        return name

    def shell(self, container, script):
        return docker("exec", container, "sh", "-c", script).stdout

    def cli(self, container, command, *args):
        return docker("exec", container, "looptender", command, "-c", CONFIG, *args).stdout

    def status(self, container):
        return json.loads(self.cli(container, "status", "--json"))

    def record(self, container, name):
        return json.loads(self.shell(container, f"cat {STATE}/{name}"))

    def lines(self, container, name):
        return self.shell(container, f"cat {WORK}/{name} 2>/dev/null || true").splitlines()

    def history(self, container):
        return self.record(container, "incidents.json")["records"]

    def held_checks(self, container):
        return sum(1 + (r.get("collapsed") or {}).get("count", 0) for r in self.history(container)
                   if r["kind"] == "tick" and (r.get("controlBefore") or {}).get("awaitingUser") is True)

    def settled(self, container, calls):
        def probe():
            require(running(container), "supervision ended by itself")
            if len(self.lines(container, "calls")) < calls:
                return None
            return self.status(container)["targetSession"]["turn"] == "not_running"
        until(f"finished turn {calls}", probe)

    def stop(self, container):
        started = time.monotonic()
        docker("stop", container)
        elapsed = time.monotonic() - started
        code = int(docker("inspect", "--format", "{{.State.ExitCode}}", container).stdout)
        require(code == 0, f"docker stop ended with exit {code}, expected 0")
        require(elapsed < DEFAULT_STOP_GRACE, f"docker stop took {elapsed:.1f}s, the grace period is {DEFAULT_STOP_GRACE}s")
        return elapsed


def running(container):
    return docker("inspect", "--format", "{{.State.Running}}", container).stdout.strip() == "true"


def kinds(records, kind):
    return [r for r in records if r["kind"] == kind]


def image_facts(image, fixture, version):
    user = docker("image", "inspect", "--format", "{{.Config.User}}", image).stdout.strip()
    require(user == f"{USER}:{USER}", f"image user is {user!r}")
    reported = docker("run", "--rm", "--network", "none", image, "version").stdout
    require(version in reported.split(), f"image reports {reported!r}, expected {version}")
    missing = docker("run", "--rm", "--network", "none", image, expected=1)
    require("configuration file missing or unreadable" in missing.stderr, "a missing configuration was not reported")
    return f"{reported.strip()}, user {user}, a missing configuration exits 1"


def children_are_reaped(image, fixture, version):
    with Loop(image, fixture, "leaves-children") as loop:
        loop.once("enable", "-c", CONFIG)
        container = loop.supervise()
        rows = until("child that outlived its turn", lambda: (lambda r: r if len(r) >= 3 else None)(
            loop.lines(container, "children")))
        require(all(row.split()[1] == "1" for row in rows), f"children were not left to PID 1: {rows}")
        pids = {row.split()[0] for row in rows}
        time.sleep(2)
        table = loop.shell(container, 'for f in /proc/[0-9]*/stat; do cat "$f" 2>/dev/null; done; true')
        left = [line for line in table.splitlines() if line.split()[0] in pids]
        require(not left, f"ended children were not reaped: {left}")
        return f"{len(pids)} children left to PID 1 ended and were reaped"


def loop_continues(image, fixture, version):
    with Loop(image, fixture, "quick") as loop:
        loop.once("enable", "-c", CONFIG)
        first = loop.supervise()
        loop.settled(first, 2)

        owners = {line for line in loop.shell(first, "grep -h ^Uid: /proc/[0-9]*/status 2>/dev/null; true").splitlines()}
        require(owners and all(set(line.split()[1:]) == {USER} for line in owners), f"processes run as {owners}")
        exposed = loop.shell(first, f"find {STATE} ! -user {USER} -o ! -type l -perm /077")
        require(not exposed, f"state is not private: {exposed}")
        check = loop.status(first)["state"]["lastCheck"]
        require(check["outcome"] == "succeeded", f"last check: {check}")

        loop.cli(first, "await-user", "--note", NOTE)
        until("two held checks", lambda: loop.held_checks(first) >= 2)
        loop.settled(first, 2)

        before = loop.history(first)
        second = loop.once(expected=SKIPPED)
        require("another daemon is running" in second.stderr, f"second container said {second.stderr!r}")
        require(running(first), "the first container ended")
        require(len(kinds(loop.history(first), "daemon_start")) == 1, "a second container started supervising")

        control, sends = loop.record(first, "control.json"), loop.record(first, "sends.json")
        calls, held = loop.lines(first, "calls"), loop.held_checks(first)
        require(control["awaitingUser"] and control["note"] == NOTE, f"control before: {control}")
        require(sends["used"] == len(calls) >= 2, f"{sends} does not match {len(calls)} turns")
        elapsed = loop.stop(first)
        docker("rm", first)

        replacement = loop.supervise()
        until("held checks in the new container", lambda: loop.held_checks(replacement) >= held + 2)
        require(loop.record(replacement, "control.json") == control, "the hold changed")
        require(loop.record(replacement, "sends.json") == sends, "the send count changed")
        require(loop.lines(replacement, "calls") == calls, "a held loop started a turn")
        after = loop.history(replacement)
        enabled = [r for r in kinds(before, "control") if r["controlChange"]["operation"] == "enable"]
        require(enabled and enabled[0] in after, "the history lost the first container's records")
        require(len(kinds(after, "daemon_start")) == 2, "the history does not show both starts")
        stops = [r["runtime"] for r in kinds(after, "daemon_stop")]
        require(stops == [{"reason": "signal", "signal": "SIGTERM"}], f"recorded stops: {stops}")

        loop.cli(replacement, "resume")
        loop.settled(replacement, len(calls) + 1)
        latest = loop.lines(replacement, "calls")
        require("--resume session_example" in latest[len(calls)], f"the session was not continued: {latest[len(calls)]}")
        require(loop.record(replacement, "sends.json")["used"] > sends["used"], "the send count did not continue")
        return (f"second container refused (exit {SKIPPED}), stopped in {elapsed:.1f}s, "
                f"hold, {sends['used']} sends and history kept, session continued after resume")


def interrupt(loop, turn):
    loop.once("enable", "-c", CONFIG)
    first = loop.supervise()
    until("turn in flight", lambda: len(loop.lines(first, "calls")) == turn
          and loop.status(first)["targetSession"]["turn"] == "running")
    elapsed = loop.stop(first)
    docker("rm", first)
    return elapsed, loop.supervise()


def actions(loop, container):
    return [r["action"] for r in kinds(loop.history(container), "tick") if r.get("action") not in (None, "none")]


def stop_during_the_first_turn(image, fixture, version):
    with Loop(image, fixture, "turn-1-hangs") as loop:
        elapsed, replacement = interrupt(loop, 1)
        until("hold for a person", lambda: loop.record(replacement, "control.json")["awaitingUser"])
        until("held check", lambda: loop.held_checks(replacement) >= 1)
        require(actions(loop, replacement) == ["wake", "await_user"], f"actions: {actions(loop, replacement)}")
        require(len(loop.lines(replacement, "calls")) == 1, "a new session was started")
        return f"stopped in {elapsed:.1f}s, no session was saved yet, so the new container held for a person"


def stop_during_a_later_turn(image, fixture, version):
    with Loop(image, fixture, "turn-2-hangs") as loop:
        elapsed, replacement = interrupt(loop, 2)
        loop.settled(replacement, 3)
        require(actions(loop, replacement)[:3] == ["wake", "wake", "reprompt"], f"actions: {actions(loop, replacement)}")
        require("--resume session_example" in loop.lines(replacement, "calls")[2], "the session was not continued")
        require(loop.record(replacement, "sends.json")["used"] >= 3, "the interrupted turn was not counted")
        return f"stopped in {elapsed:.1f}s, the new container counted the interrupted turn and re-prompted its session"


SCENARIOS = {
    "image": image_facts,
    "reaping": children_are_reaped,
    "continuity": loop_continues,
    "interrupted-first-turn": stop_during_the_first_turn,
    "interrupted-later-turn": stop_during_a_later_turn,
}


def write_fixture(root):
    root.chmod(0o755)
    config = root / "looptender.yaml"
    config.write_text(json.dumps(LOOP, indent=2) + "\n")
    config.chmod(0o644)
    for name, script in AGENTS.items():
        folder = root / name
        folder.mkdir()
        folder.chmod(0o755)
        for file, content in (("claude", script), ("child", CHILD)):
            path = folder / file
            path.write_text(content)
            path.chmod(0o755)


def attempt(name, *args):
    started = time.monotonic()
    try:
        detail, failed = SCENARIOS[name](*args), False
    except (Failure, KeyError, ValueError, subprocess.SubprocessError) as error:
        detail, failed = f"{type(error).__name__}: {error}", True
    print(f"{'FAIL' if failed else 'PASS'} {name} ({time.monotonic() - started:.0f}s): {detail}", flush=True)
    return failed


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("image")
    parser.add_argument("--version", required=True)
    parser.add_argument("--expect-failure", choices=SCENARIOS, action="append", default=[])
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="looptender-runtime-") as temporary:
        fixture = Path(temporary).resolve()
        write_fixture(fixture)
        with ThreadPoolExecutor(len(SCENARIOS)) as pool:
            runs = {name: pool.submit(attempt, name, args.image, fixture, args.version) for name in SCENARIOS}
            failed = {name for name, run in runs.items() if run.result()}
    if failed != set(args.expect_failure):
        print(f"FAIL: failed {sorted(failed)}, expected to fail {sorted(args.expect_failure)}")
        return 1
    print("PASS: the container ran as expected" if not failed else f"PASS: only {sorted(failed)} failed, as expected")
    return 0


if __name__ == "__main__":
    sys.exit(main())
