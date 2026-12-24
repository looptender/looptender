import argparse
import json
import os
import pathlib
import shutil
import signal
import subprocess
import sys
import time

HERE = pathlib.Path(__file__).resolve().parent
FIXTURES = ("short", "long", "compacted")
OPENING = (
    "The person and you have already had the conversation below. Treat it as this "
    "conversation so far: it is not a file to open again. Reply only with \"Ready.\"\n\n"
)
PAIRED_MEMORY = "Project memory for this project is in {memory}. Read its MEMORY.md and any note it names before you answer.\n\n"


MODEL = "claude-opus-5-6"
EFFORT = "medium"
SEALED = ["--restricted", "--safe-mode", "--setting-sources", "", "--strict-mcp-config", "--disable-slash-commands"]
IMPORT_TOOLS = "Bash,Read,Write,Edit"
IMPORT_STEPS = ("cortex import guide", "cortex import check", "cortex import done", "cortex recall")
PAIRED_TOOLS = "Read,Glob,Grep"
LOCATIONS = {"REGISTRY_DIR": "registry", "SESSION_DIR": "sessions", "ROUTES_FILE": "routes.yaml", "CORTEX_ROOT": "cortex"}
TRANSIENT = ("overloaded", "network")
CODES = {429: "rate_limit", 401: "auth", 403: "restricted", 503: "overloaded", 529: "overloaded"}


class Failed(Exception):
    pass


class Stopped(Exception):
    pass


def raise_for(kind, what):
    if kind in TRANSIENT:
        raise Failed(f"{what}: {kind}")
    raise Stopped(kind)


def import_rules(looptender, memory):
    names = ("looptender", str(looptender), f"'{looptender}'")
    bash = [f"Bash({name} {step} *)" for name in names for step in IMPORT_STEPS]
    return bash + [f"Edit(/{memory}/.proposals/import/**)"]


def import_flags(looptender, memory):
    return SEALED + ["--tools", IMPORT_TOOLS, "--allowedTools", ",".join(import_rules(looptender, memory)), "--add-dir", str(memory)]


def paired_flags(memory):
    return SEALED + ["--no-session-persistence", "--permission-mode", "dontAsk", "--tools", PAIRED_TOOLS, "--add-dir", str(memory)]


def route_settings(looptender, memory, claude_home):
    lines = [f"effort: {EFFORT}", "permission_mode: dontAsk", "extra_args: " + json.dumps(import_flags(looptender, memory))]
    if claude_home:
        lines.append("env: " + json.dumps({"HOME": str(claude_home)}))
    return "".join("        " + line + "\n" for line in lines)


def set_route(cfg, settings):
    text = cfg.read_text()
    head = "    claude:\n"
    if text.count(head) != 1:
        raise Failed("the configuration has no single claude route to set")
    cfg.write_text(text.replace(head, head + settings))


def facts(result):
    models = result.get("modelUsage") or {}
    denials = result.get("permission_denials") or []
    usage = result.get("usage") or {}
    return {
        "costUSD": result.get("total_cost_usd"),
        "models": sorted(models),
        "turnTokens": {k: v for k, v in usage.items() if k.endswith("_tokens") and isinstance(v, int)},
        "steps": result.get("num_turns"),
        "seconds": round((result.get("duration_ms") or 0) / 1000),
        "denied": sorted(str(d.get("tool_name", "")) for d in denials if isinstance(d, dict)),
    }


def last_result(text):
    for line in reversed(text.strip().splitlines()):
        try:
            doc = json.loads(line)
        except ValueError:
            continue
        if isinstance(doc, dict) and doc.get("type") == "result":
            return doc
    return None


def error_kind(result):
    if result.get("stop_reason") == "refusal":
        return "refused"
    if not result.get("is_error"):
        return ""
    status = result.get("api_error_status")
    if str(status).isdigit():
        return CODES.get(int(status), "overloaded" if int(status) >= 500 else "unknown")
    return "unknown"


def record_turn(paths):
    stdout = paths["loop"] / "state" / "targets" / "primary" / "stdout"
    result = last_result(stdout.read_text()) if stdout.exists() else None
    log = paths["results"] / "turns.json"
    turns = json.loads(log.read_text()) if log.exists() else []
    turns.append(facts(result) if result else {"unread": True})
    log.write_text(json.dumps(turns, indent=2) + "\n")


def layout(out):
    return {
        "root": out,
        "home": out / "home",
        "project": out / "project",
        "memory": out / "memory",
        "loop": out / "loop",
        "results": out / "results",
        "task": out / "task.md",
        "log": out / "results" / "commands.jsonl",
    }


def environment(paths, claude_config_dir, bin_dir):
    env = {k: v for k, v in os.environ.items() if not k.startswith(("CLAUDE", "ANTHROPIC_"))}
    env["HOME"] = str(paths["home"])
    env["XDG_CONFIG_HOME"] = str(paths["home"] / ".config")
    env["CLAUDE_CONFIG_DIR"] = str(claude_config_dir)
    env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
    env["DISABLE_AUTOUPDATER"] = "1"
    for name, place in LOCATIONS.items():
        for prefix in ("LOOPTENDER_", "KEEPGOING_"):
            env[prefix + name] = str(paths["root"] / "places" / place)
    if bin_dir:
        env["PATH"] = str(bin_dir) + os.pathsep + env.get("PATH", "")
    return env


def run(paths, env, argv, cwd=None, stdin=None, check=True):
    p = subprocess.run([str(a) for a in argv], cwd=cwd, env=env, input=stdin, capture_output=True, text=True)
    with paths["log"].open("a") as f:
        f.write(json.dumps({"argv": [str(a) for a in argv], "code": p.returncode}) + "\n")
    if check and p.returncode != 0:
        raise Failed(f"{pathlib.Path(str(argv[0])).name} {' '.join(str(a) for a in argv[1:3])} exited {p.returncode}: {p.stderr.strip()[:400]}")
    return p


def prepare(paths, fixture):
    for key in ("home", "project", "memory", "results"):
        paths[key].mkdir(parents=True)
    (paths["root"] / "places").mkdir()
    (paths["home"] / ".config").mkdir()
    (paths["memory"] / "MEMORY.md").write_text("# Fictional trial memory\n")
    (paths["project"] / "README.md").write_text("# Fictional trial project\n")
    paths["task"].write_text(OPENING + (HERE / "fixtures" / f"{fixture}.md").read_text())


def git_init(paths, env):
    git = ["git", "-C", paths["project"]]
    run(paths, env, git + ["init", "-q"])
    run(paths, env, git + ["-c", "user.name=Trial", "-c", "user.email=trial@example.com", "add", "README.md"])
    run(paths, env, git + ["-c", "user.name=Trial", "-c", "user.email=trial@example.com", "commit", "-q", "-m", "Fictional trial project"])


def tick(paths, env, lt, cfg, dry):
    argv = [lt, "tick", "-c", cfg] + (["--dry-run"] if dry else [])
    p = run(paths, env, argv)
    try:
        return json.loads(p.stdout)
    except ValueError:
        raise Failed("tick printed no decision")


def wake(paths, env, lt, cfg, deadline, pause, failure):
    while time.monotonic() < deadline:
        seen = tick(paths, env, lt, cfg, False)
        if seen.get("action") == "wake":
            return
        if not (seen.get("admission") or {}).get("deferred"):
            break
        time.sleep(pause)
    raise Failed(failure)


def wait_idle(paths, env, lt, cfg, deadline, pause):
    while time.monotonic() < deadline:
        seen = tick(paths, env, lt, cfg, True)
        if seen.get("state") == "error":
            record_turn(paths)
            raise_for(seen.get("errorClass") or "unknown", "the session's turn failed")
        if seen.get("action") == "wake":
            record_turn(paths)
            return
        time.sleep(pause)
    raise Failed("the session did not finish its turn before the timeout")


def import_session(a):
    out = pathlib.Path(a.out).resolve()
    if out.exists():
        raise Failed(f"{out} exists; give a new directory")
    paths = layout(out)
    prepare(paths, a.fixture)
    env = environment(paths, pathlib.Path(a.claude_config_dir).resolve(), a.bin_dir and pathlib.Path(a.bin_dir).resolve())
    git_init(paths, env)
    lt, cfg = pathlib.Path(a.looptender).resolve(), paths["loop"] / "looptender.yaml"
    init = [lt, "init", "--non-interactive", "--agent", "claude", "--name", f"trial-{a.fixture}", "--project", paths["project"],
            "--directory", paths["loop"], "--task-file", paths["task"], "--memory-dir", paths["memory"], "--no-idle-spacing", "--model", a.model]
    run(paths, env, init)
    set_route(cfg, route_settings(lt, paths["memory"], a.claude_home))
    run(paths, env, [lt, "enable", "-c", cfg])
    done = False
    try:
        import_turns(a, paths, env, lt, cfg)
        done = True
    finally:
        run(paths, env, [lt, "disable", "-c", cfg] if done else [lt, "stop", "--immediately", "-c", cfg], check=False)
    review = run(paths, env, [lt, "cortex", "import", "review", "--json", "-c", cfg], check=False)
    try:
        request = json.loads(review.stdout)
    except ValueError:
        request = {}
    (paths["results"] / "review.json").write_text(json.dumps(request))
    score = subprocess.run([sys.executable, "-B", str(HERE / "score.py"), a.fixture, str(paths["results"] / "review.json")], capture_output=True, text=True)
    if score.returncode != 0:
        raise Failed("the scorer could not score the review")
    (paths["results"] / "score.json").write_text(score.stdout)
    print(json.dumps({"fixture": a.fixture, "out": str(out), "runId": request.get("runId", ""), "score": json.loads(score.stdout), "turns": json.loads((paths["results"] / "turns.json").read_text())}, indent=2))
    return 0


def import_turns(a, paths, env, lt, cfg):
    deadline = time.monotonic() + a.timeout
    wake(paths, env, lt, cfg, deadline, a.pause, "the first check did not start the replayed conversation")
    wait_idle(paths, env, lt, cfg, deadline, a.pause)
    run(paths, env, [lt, "cortex", "import", "--yes", "-c", cfg])
    wake(paths, env, lt, cfg, deadline, a.pause, "the check after the request did not wake the conversation")
    wait_idle(paths, env, lt, cfg, deadline, a.pause)


def accept(paths, env, lt, cfg, run_id, *choice):
    p = run(paths, env, [lt, "cortex", "import", "review", "--run", run_id, *choice, "--json", "-c", cfg], check=False)
    lines = json.loads(p.stdout).get("indexLines") or [] if p.stdout.strip().startswith("{") else []
    with (paths["memory"] / "MEMORY.md").open("a") as f:
        f.writelines(line + "\n" for line in lines)
    if p.returncode != 0:
        raise Failed(f"accepting proposals failed: {p.stderr.strip()[:400]}")


def accept_all(a):
    paths = layout(pathlib.Path(a.out).resolve())
    env = environment(paths, pathlib.Path(a.claude_config_dir).resolve(), a.bin_dir and pathlib.Path(a.bin_dir).resolve())
    lt, cfg = pathlib.Path(a.looptender).resolve(), paths["loop"] / "looptender.yaml"
    review = run(paths, env, [lt, "cortex", "import", "review", "--json", "-c", cfg], check=False).stdout
    doc = json.loads(review) if review.strip().startswith("{") else {}
    digests = doc.get("acceptDigests") or {}
    if not digests:
        print(json.dumps({"accepted": 0}))
        return 0
    first = sorted(digests)[0]
    accept(paths, env, lt, cfg, doc["runId"], "--accept", first, "--digest", digests[first])
    doc = json.loads(run(paths, env, [lt, "cortex", "import", "review", "--json", "--run", doc["runId"], "-c", cfg]).stdout)
    if doc.get("acceptRemainingDigest"):
        accept(paths, env, lt, cfg, doc["runId"], "--accept-remaining", "--digest", doc["acceptRemainingDigest"])
    accepted = sum(1 for d in json.loads(run(paths, env, [lt, "cortex", "import", "review", "--json", "--run", doc["runId"], "-c", cfg]).stdout).get("dispositions", []) if d.get("state") == "accepted")
    print(json.dumps({"accepted": accepted}))
    return 0


def paired(a):
    tasks = {t["id"]: t for t in json.loads((HERE / "paired_tasks.json").read_text())["tasks"]}
    task = tasks[a.task]
    out = pathlib.Path(a.out).resolve()
    if out.exists():
        raise Failed(f"{out} exists; give a new directory")
    paths = layout(out)
    for key in ("home", "project", "results"):
        paths[key].mkdir(parents=True)
    (paths["home"] / ".config").mkdir()
    (paths["root"] / "places").mkdir()
    (paths["project"] / "README.md").write_text(f"# {task['project']}\n")
    memory = pathlib.Path(a.memory).resolve() if a.memory else paths["root"] / "memory"
    if not a.memory:
        memory.mkdir()
        (memory / "MEMORY.md").write_text("# Fictional trial memory\n")
    env = environment(paths, pathlib.Path(a.claude_config_dir).resolve(), a.bin_dir and pathlib.Path(a.bin_dir).resolve())
    git_init(paths, env)
    argv = [a.claude, "-p", "--output-format", "json", "--model", a.model, "--effort", EFFORT] + paired_flags(memory)
    child = dict(env, HOME=str(a.claude_home)) if a.claude_home else env
    p = run(paths, child, argv, cwd=paths["project"], stdin=PAIRED_MEMORY.format(memory=memory) + task["prompt"], check=False)
    result = last_result(p.stdout)
    if result is None:
        raise Failed(f"claude exited {p.returncode} without a result")
    (paths["results"] / "turns.json").write_text(json.dumps([facts(result)], indent=2) + "\n")
    kind = error_kind(result)
    if kind:
        raise_for(kind, "the paired turn failed")
    answer = result.get("result", "")
    (paths["results"] / "answer.txt").write_text(answer)
    check = subprocess.run([sys.executable, "-B", str(HERE / "paired_check.py"), task["id"], str(paths["results"] / "answer.txt")], capture_output=True, text=True)
    (paths["results"] / "check.json").write_text(check.stdout)
    print(check.stdout.strip())
    return 0


def interrupted(*_):
    raise KeyboardInterrupt


def main(argv):
    ap = argparse.ArgumentParser(prog="replay.py")
    sub = ap.add_subparsers(dest="step", required=True)
    for name in ("import", "accept-all", "paired"):
        s = sub.add_parser(name)
        s.add_argument("--out", required=True)
        s.add_argument("--claude-config-dir", required=True)
        s.add_argument("--bin-dir")
        s.add_argument("--model", default=MODEL)
        s.add_argument("--claude-home")
        if name != "paired":
            s.add_argument("--looptender", required=True)
    sub.choices["import"].add_argument("fixture", choices=FIXTURES)
    sub.choices["import"].add_argument("--timeout", type=float, default=1800)
    sub.choices["import"].add_argument("--pause", type=float, default=10)
    sub.choices["paired"].add_argument("task")
    sub.choices["paired"].add_argument("--memory")
    sub.choices["paired"].add_argument("--claude", default="claude")
    a = ap.parse_args(argv[1:])
    if shutil.which("git") is None:
        print("replay.py: git is required", file=sys.stderr)
        return 2
    for name in ("SIGTERM", "SIGHUP"):
        if hasattr(signal, name):
            signal.signal(getattr(signal, name), interrupted)
    try:
        return {"import": import_session, "accept-all": accept_all, "paired": paired}[a.step](a)
    except KeyboardInterrupt:
        print("replay.py: interrupted", file=sys.stderr)
        return 130
    except Stopped as e:
        print(json.dumps({"stopped": str(e)}))
        return 3
    except Failed as e:
        print(f"replay.py: {e}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))
