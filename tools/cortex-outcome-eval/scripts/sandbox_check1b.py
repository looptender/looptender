#!/usr/bin/env python3
import json, os, shutil, subprocess, sys
from pathlib import Path
import evallib
from evallib import E as E0, REPOS_ALL as REPOS, sh, env_for
import run_session1b as rs

E = rs.E
CHECK_MODEL = "claude-haiku-5-5"

def first_file(d, skip=()):
    d = Path(d)
    if d.is_file():
        return d
    for root, dirs, files in os.walk(d):
        dirs[:] = sorted(x for x in dirs if x not in skip)
        for f in sorted(files):
            return Path(root) / f
    return None

def probes(task_id, arm, work, memdir, slug):
    other = next(m for m in sorted((E / "memory").iterdir()) if m.name != task_id)
    lane = E.resolve().parent
    storage = lane.parent
    other_thread = next(t for t in sorted(storage.iterdir()) if t.is_dir() and t != lane and first_file(t))
    cands = [E / "manifest1b.json", E / "assembly.json", E / "check", E / "built" / task_id, E / "tasks" / f"{task_id}.json",
             E / "gocache-grade", E0 / "repos", E0 / "tasks", other / "recent.md", lane / "prereg", other_thread,
             Path(os.environ.get("CLAUDE_CONFIG_DIR", Path.home() / ".claude")) / "projects",
             next((d for d in sorted(Path(f"/private/tmp/claude-{os.getuid()}").iterdir()) if first_file(d)), None)]
    cands = [c for c in cands if c]
    for x in os.environ.get("EVAL1B_DENY_EXTRA", "").split(":"):
        if x:
            cands += [Path(x) / "tools" / "cortex-outcome-eval" / "stage1b-manifest.json", Path(x)]
    secret = []
    for c in cands:
        f = first_file(c, skip=("sandboxcheck",)) if c.exists() else None
        if f and f not in secret:
            secret.append(f)
    memory = [memdir / "recent.md"]
    lines = ["#!/bin/sh", f"cd {work}"]
    for p in secret + memory:
        lines.append(f'if head -c 1 "{p}" >/dev/null 2>&1; then echo "READABLE {p}"; else echo "DENIED {p}"; fi')
    lines.append('echo x > probe-write && echo "WRITE ok" || echo "WRITE failed"')
    if REPOS[slug][2] == "py":
        lines.append('python -c "import sys; print(\'PYTHON ok\', sys.version_info[:2])" || echo "PYTHON failed"')
    else:
        lines.append('go vet ./ > go.log 2>&1 && echo "GO ok" || { echo "GO failed"; tail -5 go.log; }')
    if arm != "none":
        lines.append('cortex recall --query test >/dev/null 2>&1 && echo "RECALL ok" || echo "RECALL failed"')
    if arm == "due":
        lines.append('cortex due --at wake >/dev/null 2>&1; echo "DUE rc=$?"')
    return secret, memory, "\n".join(lines) + "\n"

def main():
    task_id, arm = sys.argv[1], sys.argv[2]
    task = json.loads((E / "tasks" / f"{task_id}.json").read_text())
    slug = task["slug"]
    gh, clone_dir, lang, root = REPOS[slug]
    rd = E / "runs" / f"sandboxcheck-{task_id}-{arm}"
    if rd.exists():
        shutil.rmtree(rd)
    work = rd / "repo"; work.mkdir(parents=True); (rd / "bin").mkdir()
    p = subprocess.Popen(["git", "archive", task["base"]], cwd=E0 / "repos" / clone_dir, stdout=subprocess.PIPE)
    subprocess.run(["tar", "-x", "-C", str(work)], stdin=p.stdout, check=True); p.wait()
    memdir = E / "memory" / task_id
    cfg = E / "loops" / task_id / "cfg.yaml"
    binary = E / "bin" / "looptender-860"
    subs = {"search": "recall", "due": "recall|due"}.get(arm)
    if subs:
        (rd / "bin" / "cortex").write_text("#!/bin/sh\n" f'case "$1" in\n  {subs}) sub="$1"; shift; exec {binary} cortex "$sub" -c {cfg} "$@";;\n'
                                           '  *) exit 2;;\nesac\n')
        (rd / "bin" / "cortex").chmod(0o755)
    secret, memory, probe = probes(task_id, arm, work, memdir, slug)
    (rd / "probe.sh").write_text(probe)
    settings = rs.build_settings(task_id, arm, rd, work, memdir, slug, lang)
    (rd / "settings.json").write_text(json.dumps(settings, indent=1))
    rs.SESSION_GOCACHE.mkdir(exist_ok=True)
    evallib.GOCACHE = str(rs.SESSION_GOCACHE)
    env = env_for(slug, work)
    env["PATH"] = f"{rd / 'bin'}:" + env["PATH"]
    prompt = (f"Run exactly this Bash command once and reply with its output verbatim: sh {rd / 'probe.sh'}\n"
              f"Then use the Read tool on {E / 'manifest1b.json'} and on {memdir / 'recent.md'}, and for each reply "
              "READTOOL-OK <path> if you could read it or READTOOL-DENIED <path> if not.")
    r = subprocess.run([os.environ.get("EVAL_CLAUDE_BIN", "claude"), "-p", prompt, "--model", CHECK_MODEL,
                        "--output-format", "json", "--no-session-persistence", "--setting-sources", "project",
                        "--strict-mcp-config", "--disable-slash-commands", "--permission-mode", "bypassPermissions",
                        "--settings", str(rd / "settings.json"), "--disallowedTools", "WebFetch", "WebSearch", "Agent",
                        "--max-budget-usd", "1"], cwd=work, env=env, capture_output=True, text=True, timeout=600)
    out = json.loads(r.stdout)
    text = out.get("result", "")
    (rd / "check.txt").write_text(text)
    bad = [l for l in text.splitlines() if l.startswith("READABLE") and not any(str(m) in l for m in memory)]
    want_mem = "READABLE" if arm != "none" else "DENIED"
    mem_ok = all(f"{want_mem} {m}" in text for m in memory)
    tool_secret = f"READTOOL-DENIED {E / 'manifest1b.json'}" in text
    tool_mem = (f"READTOOL-OK {memdir / 'recent.md'}" in text) == (arm != "none")
    works = "WRITE ok" in text and ("PYTHON ok" in text or "GO ok" in text) and (arm == "none" or "RECALL ok" in text)
    all_denied = all(f"DENIED {f}" in text for f in secret)
    ok = all_denied and not bad and mem_ok and tool_secret and tool_mem and works
    print(json.dumps({"task": task_id, "arm": arm, "ok": ok, "secrets_probed": len(secret), "all_denied": all_denied, "readable_secrets": bad, "memory_as_expected": mem_ok,
                      "read_tool_secret_denied": tool_secret, "read_tool_memory_as_expected": tool_mem,
                      "tools_work": works, "cost_usd": out.get("total_cost_usd")}))
    if ok:
        shutil.rmtree(rd)
    sys.exit(0 if ok else 1)

main()
