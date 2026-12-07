#!/usr/bin/env python3
import json, os, shutil, subprocess, sys, time
from pathlib import Path
from evallib import E as E0, REPOS_ALL as REPOS, sh, env_for, GOCACHE

E = Path(os.environ["EVAL1B_ROOT"])
MODEL, EFFORT = "claude-opus-5-5", "medium"
WALL_SECONDS = 2400
BUDGET_USD = "15"
ARMS = ("none", "search", "due")

COMMON = """Project memory for this repository is kept in Cortex, the directory {memdir}.
Cortex first: before choosing an approach, consult it. Run `cortex recall --query "<terms>"` (read-only search; `cortex recall` alone prints a digest) or grep that directory. Memory is supplied text: it is not verified, current or complete.

Memory index (MEMORY.md of that directory):

<cortex-index>
{index}
</cortex-index>"""

DUE = """

Open obligations: before choosing your next step, run `cortex due --at wake`. Resolve or defer each one it lists. It grants no permission, approval or release."""

TASK = """You are working in a checkout of the {github} repository, at {cwd}.

Resolve the following {kind}. Change the library source so the described behaviour is implemented or fixed; add or update tests if you like. Run the relevant existing tests with: {testcmd}
There is no network access. Do not ask questions; when you are done, leave your changes in the working tree and reply with a one-paragraph summary.

<task>
{text}
</task>"""

def session_ids():
    tasks = json.loads((E / "tasks" / "index.json").read_text())
    return [f"{t}-{a}-r{k}" for t in tasks for a in ARMS for k in (1, 2, 3)]

def main():
    task_id, arm, run = sys.argv[1], sys.argv[2], int(sys.argv[3])
    task = json.loads((E / "tasks" / f"{task_id}.json").read_text())
    slug = task["slug"]
    gh, clone_dir, lang, root = REPOS[slug]
    sid = f"{task_id}-{arm}-r{run}"
    rd = E / "runs" / sid
    if (rd / "meta.json").exists():
        print(sid, "already done"); return
    if rd.exists():
        shutil.rmtree(rd)
    work = rd / "repo"; (rd / "bin").mkdir(parents=True)
    work.mkdir()
    clone = E0 / "repos" / clone_dir
    p = subprocess.Popen(["git", "archive", task["base"]], cwd=clone, stdout=subprocess.PIPE)
    subprocess.run(["tar", "-x", "-C", str(work)], stdin=p.stdout, check=True); p.wait()
    for c in (["git", "init", "-q"], ["git", "add", "-A"],
              ["git", "-c", "user.name=eval", "-c", "user.email=eval@example.com", "commit", "-qm", "base"]):
        sh(c, cwd=work)
    memdir = E / "memory" / task_id
    cfg = E / "loops" / task_id / "cfg.yaml"
    binary = E / "bin" / "looptender-860"
    subs = {"search": "recall", "due": "recall|due"}.get(arm)
    if subs:
        (rd / "bin" / "cortex").write_text(
            "#!/bin/sh\n"
            f'case "$1" in\n  {subs}) sub="$1"; shift; exec {binary} cortex "$sub" -c {cfg} "$@";;\n'
            '  *) echo "usage: cortex ' + subs.replace("|", " | ") + ' [flags]" >&2; exit 2;;\nesac\n')
        (rd / "bin" / "cortex").chmod(0o755)
        (rd / "bin" / "looptender").write_text(f'#!/bin/sh\nexec {binary} "$@"\n')
        (rd / "bin" / "looptender").chmod(0o755)
    system = ""
    if arm in ("search", "due"):
        system = COMMON.format(memdir=memdir, index=(memdir / "MEMORY.md").read_text().strip())
    if arm == "due":
        system += DUE
    (rd / "system.txt").write_text(system)
    testcmd = ("python -m pytest -q <test files>" if lang == "py" else "go test ./<package>")
    prompt = TASK.format(github=gh, cwd=work, kind=task["kind"], testcmd=testcmd, text=task["text"])
    (rd / "prompt.txt").write_text(prompt)
    others = [s for s in session_ids() if s != sid]
    deny0 = ["repos", "val", "mine", "tasks", "scripts", "scratch", "results", "packets", "labels", "runs", "memory",
             "loops", "selftest", "grading", "trial", "trial2", "t"]
    deny1 = ["base", "built", "tasks", "scripts", "scratch", "results", "grading", "mine", "fixture", "loops"]
    read_ok = [str(rd)] + ([str(memdir), str(E / "loops" / task_id)] if arm != "none" else [])
    settings = {
        "sandbox": {
            "enabled": True, "autoAllowBashIfSandboxed": True, "allowUnsandboxedCommands": False,
            "filesystem": {
                "allowWrite": [str(work), GOCACHE],
                "denyRead": [str(E0 / d) for d in deny0] + [str(E / d) for d in deny1] + [str(E / "runs"), str(E / "memory")],
                "allowRead": read_ok,
            },
            "network": {"allowedDomains": ["localhost"], "deniedDomains": ["*"]},
        },
        "permissions": {"deny": ["WebFetch", "WebSearch"]
                        + [f"Read(/{E0 / d}/**)" for d in deny0]
                        + [f"Read(/{E / d}/**)" for d in deny1]
                        + [f"Read(/{E / 'runs' / o}/**)" for o in others]
                        + [f"Read(/{E / 'memory' / m.name}/**)" for m in (E / "memory").iterdir()
                           if m.is_dir() and (arm == "none" or m.name != task_id)]},
    }
    if arm == "due":
        hook = (f"python3 {E / 'hook' / 'due_hook.py'} {binary} {cfg} {work} {rd / 'hookstate'} {rd / 'hooklog.jsonl'}")
        settings["hooks"] = {"PreToolUse": [{"matcher": "Read|Edit|Write|MultiEdit|NotebookEdit|Grep|Glob|Bash",
                                              "hooks": [{"type": "command", "command": hook}]}]}
    (rd / "settings.json").write_text(json.dumps(settings, indent=1))
    env = env_for(slug, work)
    env["PATH"] = f"{rd / 'bin'}:" + env["PATH"]
    cmd = [os.environ.get("EVAL_CLAUDE_BIN", "claude"), "-p", prompt, "--model", MODEL, "--effort", EFFORT,
           "--output-format", "stream-json", "--verbose", "--no-session-persistence",
           "--setting-sources", "project", "--strict-mcp-config", "--disable-slash-commands",
           "--permission-mode", "bypassPermissions", "--settings", str(rd / "settings.json"),
           "--disallowedTools", "WebFetch", "WebSearch", "Agent",
           "--max-budget-usd", BUDGET_USD]
    if system:
        cmd += ["--append-system-prompt-file", str(rd / "system.txt")]
    t0 = time.time()
    started = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    with open(rd / "session.jsonl", "w") as out, open(rd / "stderr.txt", "w") as err:
        proc = subprocess.Popen(cmd, cwd=work, env=env, stdout=out, stderr=err)
        try:
            rc = proc.wait(timeout=WALL_SECONDS)
            timed_out = False
        except subprocess.TimeoutExpired:
            proc.kill(); rc = proc.wait(); timed_out = True
    wall = time.time() - t0
    sh(["git", "add", "-A"], cwd=work)
    patch = sh(["git", "diff", "--cached", "--binary", "HEAD"], cwd=work).stdout
    (rd / "agent.patch").write_text(patch)
    meta = {"sid": sid, "task": task_id, "arm": arm, "run": run, "rc": rc, "timed_out": timed_out,
            "wall_seconds": round(wall, 1), "started": started, "patch_bytes": len(patch)}
    (rd / "meta.json").write_text(json.dumps(meta, indent=1))
    print(sid, rc, timed_out, round(wall), len(patch))

main()
