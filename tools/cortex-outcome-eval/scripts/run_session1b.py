#!/usr/bin/env python3
import json, os, re, shutil, subprocess, sys, time
from pathlib import Path
import evallib
from evallib import E as E0, REPOS_ALL as REPOS, sh, env_for

E = Path(os.environ["EVAL1B_ROOT"])
MODEL, EFFORT = "claude-opus-5-5", "medium"
WALL_SECONDS = 2400
BUDGET_USD = "15"
SESSION_GOCACHE = E / "gocache-sessions"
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

def deny_roots():
    home = Path.home()
    roots = [home / ".bb", home / ".config" / "looptender", home / ".claude", E0, E]
    roots += [Path(p) for p in os.environ.get("EVAL1B_DENY_EXTRA", "").split(":") if p]
    cfg = os.environ.get("CLAUDE_CONFIG_DIR")
    if cfg:
        roots.append(Path(cfg))
    tmp = Path(f"/private/tmp/claude-{os.getuid()}")
    if tmp.is_dir():
        roots += [d for d in tmp.iterdir() if d.name.startswith("-")]
    return sorted({Path(os.path.realpath(r)) for r in roots})

def build_settings(task_id, arm, rd, work, memdir, slug, lang):
    allow = [rd, E / "bin", SESSION_GOCACHE]
    allow.append(E0 / "venv" / slug if lang == "py" else E0 / "gomod")
    if arm != "none":
        allow += [memdir, E / "loops" / task_id]
    allow = [Path(os.path.realpath(a)) for a in allow]
    keep = re.sub(r"[^A-Za-z0-9]", "-", os.path.realpath(work))
    deny = [d for d in deny_roots() if d.name != keep]
    guard = rd / "read-guard.json"
    guard.write_text(json.dumps({"deny": [str(d) for d in deny], "allow": [str(a) for a in allow],
                                 "work": os.path.realpath(work)}))
    return {
        "sandbox": {
            "enabled": True, "autoAllowBashIfSandboxed": True, "allowUnsandboxedCommands": False,
            "filesystem": {
                "allowWrite": [str(work), str(SESSION_GOCACHE)],
                "denyRead": [str(d) for d in deny],
                "allowRead": [str(a) for a in allow],
            },
            "network": {"allowedDomains": ["localhost"], "deniedDomains": ["*"]},
        },
        "permissions": {"deny": ["WebFetch", "WebSearch"]},
        "hooks": {"PreToolUse": [{"matcher": "Read|Grep|Glob|LS|NotebookRead|Edit|Write|MultiEdit|NotebookEdit",
                                  "hooks": [{"type": "command", "command": f"python3 {E / 'hook' / 'read_guard.py'} {guard}"}]}]},
    }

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
    settings = build_settings(task_id, arm, rd, work, memdir, slug, lang)
    if arm == "due":
        hook = (f"python3 {E / 'hook' / 'due_hook.py'} {binary} {cfg} {work} {rd / 'hookstate'} {rd / 'hooklog.jsonl'}")
        settings["hooks"]["PreToolUse"].append({"matcher": "Read|Edit|Write|MultiEdit|NotebookEdit|Grep|Glob|Bash",
                                                 "hooks": [{"type": "command", "command": hook}]})
    (rd / "settings.json").write_text(json.dumps(settings, indent=1))
    SESSION_GOCACHE.mkdir(exist_ok=True)
    evallib.GOCACHE = str(SESSION_GOCACHE)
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

if __name__ == "__main__":
    main()
