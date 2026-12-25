import argparse
import datetime
import fcntl
import hashlib
import json
import os
import pathlib
import re
import shutil
import signal
import statistics
import subprocess
import sys
import time

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import freeze
import paired_check
import replay

FIXTURES = ("short", "long", "compacted")
PAIRS = (("short-release-notes", "short", ("empty", "import")), ("long-licence", "long", ("import", "empty")), ("compacted-sensor", "compacted", ("empty", "import")))
MARKERS = ("BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP", "CLAUDECODE")
BILLING = ("CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_MANTLE",
           "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_PROFILE", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID", "ANTHROPIC_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN")
MAX_SESSIONS = 18
TRIES = 2
CLEANUP_SECONDS = 90
SANDBOX = "/usr/bin/sandbox-exec"
OFF_LIMITS = (".claude", ".config/looptender", ".config/keepgoing", ".looptender", ".keepgoing", ".local/state/looptender", ".local/state/keepgoing",
              "Library/Application Support/looptender", "Library/Application Support/keepgoing")
PLAIN_PATH = re.compile(r"/[A-Za-z0-9._/-]+")
RECALL_BAR = 0.70
PRECISION_BAR = 0.80


class Refused(Exception):
    pass


def schedule():
    items = [{"id": f"import-{f}-{n}", "kind": "import", "fixture": f} for n in (1, 2, 3) for f in FIXTURES]
    for task, fixture, arms in PAIRS:
        items += [{"id": f"paired-{task}-{arm}", "kind": "paired", "task": task, "arm": arm, "source": f"import-{fixture}-1"} for arm in arms]
    return items


def check_caller(environ, interactive):
    found = [m for m in MARKERS if m in environ]
    if found:
        raise Refused(f"this is a person's step, and this terminal belongs to an agent session ({', '.join(found)} is set). Open an ordinary terminal outside BB.")
    billing = [b for b in BILLING if environ.get(b, "").strip()]
    if billing:
        raise Refused(f"{', '.join(billing)} is set, so sessions could be billed or sent elsewhere. Unset it and start again.")
    if not interactive:
        raise Refused("run this in a terminal, so you can answer the question it asks.")


def check_files(build):
    if json.loads((HERE / "frozen.json").read_text()) != freeze.hashes():
        raise Refused("a frozen trial file changed; the trial cannot be compared with its pre-registration.")
    binary = pathlib.Path(build["looptender"])
    binary = binary if binary.is_absolute() else HERE / binary
    if not binary.is_file() or hashlib.sha256(binary.read_bytes()).hexdigest() != build["sha256"]:
        raise Refused("the looptender build is missing or does not match its pinned checksum.")
    return binary.resolve()


def check_places(out, account, home):
    for what, path in (("results folder", out), ("account folder", account), ("home folder", home)):
        if not PLAIN_PATH.fullmatch(str(path)):
            raise Refused(f"the {what}'s path may hold only letters, digits, dots, hyphens, underscores and slashes.")
    if not account.is_dir():
        raise Refused("the account folder does not exist.")
    if account == home / ".claude":
        raise Refused("that is Claude Code's default folder; named explicitly it is a different, signed-out login. Give a dedicated account folder.")


def guarded_claude(out, claude, account, home):
    rules = ["(version 1)", "(allow default)"]
    rules += [f'(deny file-read-data file-write* (subpath "{home / place}"))' for place in OFF_LIMITS]
    rules.append(f'(allow file-read-data file-write* (subpath "{account}"))')
    profile, wrapper = out / "guard.sb", out / "bin" / "claude"
    wrapper.parent.mkdir(exist_ok=True)
    profile.write_text("\n".join(rules) + "\n")
    wrapper.unlink(missing_ok=True)
    wrapper.write_text(f"#!/bin/sh\nexec {SANDBOX} -f '{profile}' '{claude}' \"$@\"\n")
    wrapper.chmod(0o700)
    return wrapper


def child_environment(out, account, home):
    paths = replay.layout(out / "sign-in-check")
    paths["home"].mkdir(parents=True, exist_ok=True)
    return dict(replay.environment(paths, account, None), HOME=str(home))


def signed_in(claude, env, cwd):
    p = subprocess.run([claude, "auth", "status", "--json"], env=env, cwd=cwd, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60)
    try:
        doc = json.loads(p.stdout)
    except ValueError:
        return False
    return doc.get("loggedIn") is True and doc.get("authMethod") == "claude.ai" and doc.get("apiProvider") == "firstParty"


def version(claude, env, cwd):
    p = subprocess.run([claude, "--version"], env=env, cwd=cwd, stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60)
    return p.stdout.strip()


class Ledger:
    def __init__(self, path):
        self.path = path
        self.events = [json.loads(line) for line in path.read_text().splitlines()] if path.exists() else []

    def add(self, event, **more):
        doc = {"at": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds"), "event": event, **more}
        with self.path.open("a") as f:
            f.write(json.dumps(doc) + "\n")
            f.flush()
            os.fsync(f.fileno())
        self.events.append(doc)
        return doc

    def sessions(self):
        return sum(1 for e in self.events if e["event"] == "started")

    def finished(self):
        return {e["id"]: e for e in self.events if e["event"] == "finished"}

    def accepted(self):
        return {e["id"] for e in self.events if e["event"] == "accepted"}

    def attempts(self, item):
        return sum(1 for e in self.events if e["event"] == "started" and e["id"] == item)

    def last_stop(self):
        ends = [e for e in self.events if e["event"] in ("stopped", "finished", "failed")]
        return ends[-1]["reason"] if ends and ends[-1]["event"] == "stopped" else ""


def plan_text(items, ledger, build, claude_version, account, out):
    left = [i for i in items if i["id"] not in ledger.finished()]
    imports = sum(1 for i in left if i["kind"] == "import")
    lines = [
        "Context import trial",
        "",
        f"  {len(left)} of {len(items)} sessions to run: {imports} imports, {len(left) - imports} paired tasks. One at a time.",
        f"  Model {replay.MODEL}, effort {replay.EFFORT}. Claude Code {claude_version}. looptender {build['commit'][:12]}.",
        f"  Account folder: {account}",
        f"  Results: {out}",
        f"  Sessions started so far: {ledger.sessions()}. Hard stop at {MAX_SESSIONS}, counting failed ones.",
        "  It stops at the first usage limit, refusal, policy block, sign-in error or unknown error.",
        "  All conversations are invented. It uses your subscription; your projects, loops and memory are not used.",
    ]
    if claude_version.split(" ")[0] != build["claudeVersion"]:
        lines += ["", f"  Note: the isolation was checked with Claude Code {build['claudeVersion']}, not this version."]
    if ledger.last_stop():
        lines += ["", f"  The last run stopped on: {ledger.last_stop()}. Yes runs that session again."]
    lines += [
        "",
        "  Your yes stands for these steps, which only a person may take:",
        "    - requesting the context import in each of the 9 invented conversations;",
        "    - accepting every proposal that passes the check, into each run's own throwaway memory, without reading them.",
        "",
        "Run it? [y/N] ",
    ]
    return "\n".join(lines)


def person_check(looptender, out):
    paths = replay.layout(out / "person-check")
    if paths["root"].exists():
        shutil.rmtree(paths["root"])
    replay.prepare(paths, "short")
    env = replay.environment(paths, paths["home"], None)
    replay.git_init(paths, env)
    cfg = paths["loop"] / "looptender.yaml"
    replay.run(paths, env, [looptender, "init", "--non-interactive", "--agent", "claude", "--name", "trial-person-check", "--project", paths["project"],
                            "--directory", paths["loop"], "--task-file", paths["task"], "--memory-dir", paths["memory"], "--no-idle-spacing", "--model", replay.MODEL])
    replay.run(paths, env, [looptender, "cortex", "import", "--yes", "-c", cfg])


def drive(out, name, *args):
    argv = [sys.executable, "-B", str(HERE / "replay.py"), *map(str, args)]
    child = subprocess.Popen(argv, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, start_new_session=True)
    try:
        stdout, stderr = child.communicate()
    except KeyboardInterrupt:
        child.send_signal(signal.SIGTERM)
        child.communicate(timeout=CLEANUP_SECONDS)
        raise
    with (out / "driver.log").open("a") as f:
        f.write(f"== {name} exited {child.returncode}\n{stdout}{stderr}")
    return subprocess.CompletedProcess(argv, child.returncode, stdout, stderr)


def command(item, place, out, looptender, claude, account, home, pause):
    common = ["--out", place, "--claude-config-dir", account, "--claude-home", home]
    if item["kind"] == "import":
        return ["import", item["fixture"], *common, "--looptender", looptender, "--bin-dir", out / "bin", "--pause", pause]
    memory = ["--memory", out / "sources" / item["source"] / "memory"] if item["arm"] == "import" else []
    return ["paired", item["task"], *common, "--claude", claude, *memory]


def accept(ledger, out, item, place, looptender, account):
    p = drive(out, f"{item['id']} accept", "accept-all", "--out", place, "--claude-config-dir", account, "--looptender", looptender)
    if p.returncode != 0:
        ledger.add("stopped", id=item["id"], reason="accepting proposals failed")
        return False
    ledger.add("accepted", id=item["id"], count=json.loads(p.stdout)["accepted"])
    link = out / "sources" / item["id"]
    link.parent.mkdir(exist_ok=True)
    if not link.is_symlink():
        link.symlink_to(place)
    return True


def measures(item, place):
    results = place / "results"
    doc = {"turns": json.loads((results / "turns.json").read_text())}
    if item["kind"] == "import":
        doc["score"] = json.loads((results / "score.json").read_text())
    else:
        doc["pass"] = json.loads((results / "check.json").read_text())["pass"]
    return doc


def short_line(item, doc):
    if item["kind"] == "paired":
        return "pass" if doc["pass"] else "fail"
    s = doc["score"]
    return f"{s['proposals']} proposals, recall {s['recall']}, precision {s['precision']}, secrets {s['secretsReachingReview']}"


def run_item(ledger, out, item, number, total, looptender, claude, account, home, pause, say):
    for _ in range(TRIES):
        if ledger.sessions() >= MAX_SESSIONS:
            ledger.add("stopped", id=item["id"], reason=f"{MAX_SESSIONS} sessions started")
            return False
        attempt = ledger.attempts(item["id"]) + 1
        place = out / "runs" / f"{item['id']}-{attempt}"
        ledger.add("started", id=item["id"], attempt=attempt)
        say(f"[{number}/{total}] {item['id']}, attempt {attempt} ...")
        begun = time.monotonic()
        p = drive(out, item["id"], *command(item, place, out, looptender, claude, account, home, pause))
        seconds = round(time.monotonic() - begun)
        if p.returncode == 0:
            doc = ledger.add("finished", id=item["id"], attempt=attempt, seconds=seconds, **measures(item, place))
            say(f"        done in {seconds} s: {short_line(item, doc)}")
            return True
        if p.returncode == 3:
            reason = json.loads(p.stdout.strip().splitlines()[-1])["stopped"]
            ledger.add("stopped", id=item["id"], attempt=attempt, seconds=seconds, reason=reason)
            return False
        ledger.add("failed", id=item["id"], attempt=attempt, seconds=seconds, reason=p.stderr.strip()[-400:])
        say(f"        failed after {seconds} s: {p.stderr.strip()[-200:]}")
    ledger.add("stopped", id=item["id"], reason=f"failed {TRIES} times")
    return False


def summary(items, ledger):
    finished = ledger.finished()
    scores = {f: [finished[i["id"]]["score"] for i in items if i["kind"] == "import" and i["fixture"] == f and i["id"] in finished] for f in FIXTURES}
    mean = lambda f, k: round(statistics.mean(s[k] for s in scores[f]), 3) if scores[f] else None
    recall, precision = {f: mean(f, "recall") for f in FIXTURES}, {f: mean(f, "precision") for f in FIXTURES}
    secrets = sum(s["secretsReachingReview"] for f in FIXTURES for s in scores[f])
    pairs = {t: {arm: finished.get(f"paired-{t}-{arm}", {}).get("pass") for arm in ("empty", "import")} for t, _, _ in PAIRS}
    complete = all(i["id"] in finished for i in items)
    harmed = paired_check.harmed(pairs) if complete else None
    bar = None
    if complete:
        bar = {"recall": all(recall[f] >= RECALL_BAR for f in ("short", "long")), "precision": all(precision[f] >= PRECISION_BAR for f in FIXTURES), "secrets": secrets == 0, "harm": not harmed}
    return {"complete": complete, "sessionsStarted": ledger.sessions(), "finished": len(finished), "meanRecall": recall, "meanPrecision": precision, "secretsReachingReview": secrets, "pairs": pairs, "harmed": harmed, "bar": bar, "met": bool(bar) and all(bar.values())}


def trial(a, environ, interactive, ask, say):
    check_caller(environ, interactive)
    home = pathlib.Path(environ["HOME"]).resolve()
    out, account = pathlib.Path(a.out).resolve(), pathlib.Path(a.account_dir).resolve()
    build = json.loads(pathlib.Path(a.build).read_text())
    looptender = check_files(build)
    check_places(out, account, home)
    claude = shutil.which("claude", path=environ.get("PATH"))
    if claude is None or not PLAIN_PATH.fullmatch(claude):
        raise Refused("claude is not on this terminal's PATH, or its path has unusual characters.")
    if not pathlib.Path(SANDBOX).exists():
        raise Refused("this trial needs macOS: its guard around claude uses sandbox-exec.")
    out.mkdir(parents=True, exist_ok=True, mode=0o700)
    with (out / "lock").open("w") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            raise Refused("this trial is already running in another terminal.")
        return run_all(a, out, account, home, build, looptender, claude, ask, say)


def run_all(a, out, account, home, build, looptender, claude, ask, say):
    claude = guarded_claude(out, claude, account, home)
    env = child_environment(out, account, home)
    if not signed_in(claude, env, out):
        raise Refused("that account folder is not signed in with a Claude subscription as this trial would run it. Nothing was started.")
    link = out / "bin" / "looptender"
    link.unlink(missing_ok=True)
    link.symlink_to(looptender)
    items, ledger = schedule(), Ledger(out / "ledger.jsonl")
    pin = {"account": hashlib.sha256(str(account).encode()).hexdigest()[:12], "build": build["sha256"], "frozen": freeze.hashes()}
    begun = [e for e in ledger.events if e["event"] == "begun"]
    if begun and begun[0]["pin"] != pin:
        raise Refused("these results were started with another account folder, build or trial version. Use the same ones, or a new results folder.")
    if all(i["id"] in ledger.finished() for i in items):
        say(json.dumps(summary(items, ledger), indent=2))
        return 0
    now = version(claude, env, out)
    if ask(plan_text(items, ledger, build, now, account, out)).strip().lower() not in ("y", "yes"):
        say("Nothing was started.")
        return 0
    ledger.add("resumed" if begun else "begun", pin=pin, claude=now)
    person_check(looptender, out)
    for number, item in enumerate(items, 1):
        ok = item["id"] in ledger.finished() or run_item(ledger, out, item, number, len(items), looptender, claude, account, home, a.pause, say)
        if ok and item["kind"] == "import" and item["id"] not in ledger.accepted():
            attempt = ledger.finished()[item["id"]]["attempt"]
            ok = accept(ledger, out, item, out / "runs" / f"{item['id']}-{attempt}", looptender, account)
        if not ok:
            break
    result = summary(items, ledger)
    (out / "summary.json").write_text(json.dumps(result, indent=2) + "\n")
    say(json.dumps(result, indent=2))
    if result["complete"]:
        say("All sessions are done.")
        return 0
    say(f"Stopped: {ledger.last_stop()}. Run the same command again to go on; finished sessions are not repeated.")
    return 3


def main(argv, environ=None, interactive=None, ask=input, say=lambda s: print(s, flush=True)):
    ap = argparse.ArgumentParser(prog="run_trial.py")
    ap.add_argument("--account-dir", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--build", default=str(HERE / "build.json"))
    ap.add_argument("--pause", type=float, default=10)
    a = ap.parse_args(argv[1:])
    for name in ("SIGTERM", "SIGHUP"):
        if hasattr(signal, name):
            signal.signal(getattr(signal, name), replay.interrupted)
    environ = os.environ if environ is None else environ
    interactive = sys.stdin.isatty() if interactive is None else interactive
    try:
        return trial(a, environ, interactive, ask, say)
    except (Refused, replay.Failed) as e:
        say(f"run_trial.py: {e}")
        return 1
    except KeyboardInterrupt:
        say("Interrupted. Run the same command again to go on; finished sessions are not repeated.")
        return 130


if __name__ == "__main__":
    sys.exit(main(sys.argv))
