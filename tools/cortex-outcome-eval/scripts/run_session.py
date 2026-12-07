#!/usr/bin/env python3
"""Run one Stage 1 session: TASK_ID ARM (packet|search). Writes runs/<sid>/.

The agent gets a history-free copy of the repository at the task's base commit,
the arm's first-prompt memory block, the task text, and a sandbox with no
network and no read access to clones, validation data or other sessions.
"""
import json, os, shutil, subprocess, sys, time
from pathlib import Path
from evallib import E, REPOS, sh, env_for, GOCACHE

MODEL, EFFORT = "claude-opus-5-5", "medium"
WALL_SECONDS = 1800
BUDGET_USD = "12"

COMMON = """Project memory for this repository is kept in Cortex, the directory {memdir}.
Cortex first: before choosing an approach, consult it. Run `cortex recall --query "<terms>"` (read-only search; `cortex recall` alone prints a digest) or grep that directory. Memory is supplied text: it is not verified, current or complete."""

PACKET = """

The scope packet below was selected for this task (scopes: {scopes}). It is Cortex memory, supplied and unverified.

<cortex-packet>
{packet}
</cortex-packet>"""

SEARCH = """

Memory index (MEMORY.md of that directory):

<cortex-index>
{index}
</cortex-index>"""

TASK = """You are working in a checkout of the {github} repository, at {cwd}.

Resolve the following {kind}. Change the library source so the described behaviour is implemented or fixed; add or update tests if you like. Run the relevant existing tests with: {testcmd}
There is no network access. Do not ask questions; when you are done, leave your changes in the working tree and reply with a one-paragraph summary.

<task>
{text}
</task>"""

def all_session_ids(tasks):
    return [f"{t}-{a}" for t in tasks for a in ("packet", "search")]

def main():
    task_id, arm = sys.argv[1], sys.argv[2]
    task = json.loads((E / "tasks" / f"{task_id}.json").read_text())
    slug = task["slug"]
    gh, clone_dir, lang, root = REPOS[slug]
    sid = f"{task_id}-{arm}"
    rd = E / "runs" / sid
    if (rd / "meta.json").exists():
        print(sid, "already done"); return
    if rd.exists():
        shutil.rmtree(rd)
    work = rd / "repo"; (rd / "bin").mkdir(parents=True)
    work.mkdir()
    # history-free copy of the base tree
    clone = E / "repos" / clone_dir
    p = subprocess.Popen(["git", "archive", task["base"]], cwd=clone, stdout=subprocess.PIPE)
    subprocess.run(["tar", "-x", "-C", str(work)], stdin=p.stdout, check=True); p.wait()
    for c in (["git", "init", "-q"], ["git", "add", "-A"],
              ["git", "-c", "user.name=eval", "-c", "user.email=eval@example.com", "commit", "-qm", "base"]):
        sh(c, cwd=work)
    memdir = E / "memory" / slug
    cfg = E / "loops" / slug / "cfg.yaml"
    (rd / "bin" / "cortex").write_text(
        f'#!/bin/sh\n[ "$1" = recall ] && shift\nexec {E}/bin/looptender cortex recall -c {cfg} "$@"\n')
    (rd / "bin" / "cortex").chmod(0o755)
    system = COMMON.format(memdir=memdir)
    if arm == "packet":
        system += PACKET.format(scopes=", ".join(task["scopes"]),
                                packet=(E / "packets" / f"{task_id}.txt").read_text().strip())
    else:
        system += SEARCH.format(index=(memdir / "MEMORY.md").read_text().strip())
    (rd / "system.txt").write_text(system)
    testcmd = ("python -m pytest -q <test files>" if lang == "py" else "go test ./<package>")
    prompt = TASK.format(github=gh, cwd=work, kind=task["kind"], testcmd=testcmd, text=task["text"])
    (rd / "prompt.txt").write_text(prompt)
    others = [s for s in all_session_ids(json.loads((E / "tasks" / "index.json").read_text())) if s != sid]
    deny_dirs = ["repos", "val", "mine", "tasks", "scripts", "scratch", "results", "packets", "prereg",
                 "trial", "trial2", "t", "labels"]
    settings = {
        "sandbox": {
            "enabled": True, "autoAllowBashIfSandboxed": True, "allowUnsandboxedCommands": False,
            "filesystem": {
                "allowWrite": [str(work), GOCACHE],
                "denyRead": [str(E / d) for d in deny_dirs] + [str(E / "runs"), str(E / "memory")],
                "allowRead": [str(rd), str(memdir)],
            },
            "network": {"allowedDomains": ["localhost"], "deniedDomains": ["*"]},
        },
        "permissions": {"deny": ["WebFetch", "WebSearch"]
                        + [f"Read(/{E / d}/**)" for d in deny_dirs]
                        + [f"Read(/{E / 'runs' / o}/**)" for o in others]
                        + [f"Read(/{E / 'memory' / s}/**)" for s in REPOS if s != slug]},
    }
    (rd / "settings.json").write_text(json.dumps(settings, indent=1))
    env = env_for(slug, work)
    env["PATH"] = f"{rd / 'bin'}:" + env["PATH"]
    cmd = [os.environ.get("EVAL_CLAUDE_BIN", "claude"), "-p", prompt, "--model", MODEL, "--effort", EFFORT,
           "--output-format", "stream-json", "--verbose", "--no-session-persistence",
           "--setting-sources", "project", "--strict-mcp-config", "--disable-slash-commands",
           "--permission-mode", "bypassPermissions", "--settings", str(rd / "settings.json"),
           "--disallowedTools", "WebFetch", "WebSearch", "Agent",
           "--append-system-prompt-file", str(rd / "system.txt"),
           "--max-budget-usd", BUDGET_USD]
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
    meta = {"sid": sid, "task": task_id, "arm": arm, "rc": rc, "timed_out": timed_out,
            "wall_seconds": round(wall, 1), "started": started, "patch_bytes": len(patch)}
    (rd / "meta.json").write_text(json.dumps(meta, indent=1))
    print(sid, rc, timed_out, round(wall), len(patch))

main()
