import argparse
import json
import os
import pathlib
import shutil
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


class Failed(Exception):
    pass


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
    env = dict(os.environ)
    env["HOME"] = str(paths["home"])
    env["XDG_CONFIG_HOME"] = str(paths["home"] / ".config")
    env["CLAUDE_CONFIG_DIR"] = str(claude_config_dir)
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


def wait_idle(paths, env, lt, cfg, deadline, pause):
    while time.monotonic() < deadline:
        if tick(paths, env, lt, cfg, True).get("action") == "wake":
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
    lt, cfg = a.looptender, paths["loop"] / "looptender.yaml"
    init = [lt, "init", "--non-interactive", "--agent", "claude", "--name", f"trial-{a.fixture}", "--project", paths["project"],
            "--directory", paths["loop"], "--task-file", paths["task"], "--memory-dir", paths["memory"], "--no-idle-spacing"]
    if a.model:
        init += ["--model", a.model]
    run(paths, env, init)
    run(paths, env, [lt, "enable", "-c", cfg])
    deadline = time.monotonic() + a.timeout
    if tick(paths, env, lt, cfg, False).get("action") != "wake":
        raise Failed("the first check did not start the replayed conversation")
    wait_idle(paths, env, lt, cfg, deadline, a.pause)
    run(paths, env, [lt, "cortex", "import", "--yes", "-c", cfg])
    if tick(paths, env, lt, cfg, False).get("action") != "wake":
        raise Failed("the check after the request did not wake the conversation")
    wait_idle(paths, env, lt, cfg, deadline, a.pause)
    run(paths, env, [lt, "disable", "-c", cfg], check=False)
    review = run(paths, env, [lt, "cortex", "import", "review", "--json", "-c", cfg], check=False)
    (paths["results"] / "review.json").write_text(review.stdout)
    try:
        request = json.loads(review.stdout)
    except ValueError:
        request = {}
    score = subprocess.run([sys.executable, "-B", str(HERE / "score.py"), a.fixture, str(paths["results"] / "review.json")], capture_output=True, text=True)
    (paths["results"] / "score.json").write_text(score.stdout)
    print(json.dumps({"fixture": a.fixture, "out": str(out), "runId": request.get("runId", ""), "score": json.loads(score.stdout or "{}")}, indent=2))
    return 0


def accept_all(a):
    paths = layout(pathlib.Path(a.out).resolve())
    env = environment(paths, pathlib.Path(a.claude_config_dir).resolve(), a.bin_dir and pathlib.Path(a.bin_dir).resolve())
    lt, cfg = a.looptender, paths["loop"] / "looptender.yaml"
    doc = json.loads(run(paths, env, [lt, "cortex", "import", "review", "--json", "-c", cfg]).stdout)
    digests = doc.get("acceptDigests") or {}
    if not digests:
        print(json.dumps({"accepted": 0}))
        return 0
    first = sorted(digests)[0]
    run(paths, env, [lt, "cortex", "import", "review", "--run", doc["runId"], "--accept", first, "--digest", digests[first], "-c", cfg])
    doc = json.loads(run(paths, env, [lt, "cortex", "import", "review", "--json", "--run", doc["runId"], "-c", cfg]).stdout)
    if doc.get("acceptRemainingDigest"):
        run(paths, env, [lt, "cortex", "import", "review", "--run", doc["runId"], "--accept-remaining", "--digest", doc["acceptRemainingDigest"], "-c", cfg])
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
    (paths["project"] / "README.md").write_text(f"# {task['project']}\n")
    memory = pathlib.Path(a.memory).resolve() if a.memory else paths["root"] / "memory"
    if not a.memory:
        memory.mkdir()
        (memory / "MEMORY.md").write_text("# Fictional trial memory\n")
    env = environment(paths, pathlib.Path(a.claude_config_dir).resolve(), a.bin_dir and pathlib.Path(a.bin_dir).resolve())
    git_init(paths, env)
    argv = [a.claude, "-p", "--output-format", "json"] + (["--model", a.model] if a.model else [])
    p = run(paths, env, argv, cwd=paths["project"], stdin=PAIRED_MEMORY.format(memory=memory) + task["prompt"])
    answer = json.loads(p.stdout).get("result", "")
    (paths["results"] / "answer.txt").write_text(answer)
    check = subprocess.run([sys.executable, "-B", str(HERE / "paired_check.py"), task["id"], str(paths["results"] / "answer.txt")], capture_output=True, text=True)
    (paths["results"] / "check.json").write_text(check.stdout)
    print(check.stdout.strip())
    return 0


def main(argv):
    ap = argparse.ArgumentParser(prog="replay.py")
    sub = ap.add_subparsers(dest="step", required=True)
    for name in ("import", "accept-all", "paired"):
        s = sub.add_parser(name)
        s.add_argument("--out", required=True)
        s.add_argument("--claude-config-dir", required=True)
        s.add_argument("--bin-dir")
        s.add_argument("--model")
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
    try:
        return {"import": import_session, "accept-all": accept_all, "paired": paired}[a.step](a)
    except Failed as e:
        print(f"replay.py: {e}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main(sys.argv))
