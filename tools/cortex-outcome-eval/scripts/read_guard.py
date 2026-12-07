#!/usr/bin/env python3
import json, os, sys
from pathlib import Path

def under(p, roots):
    return any(p == r or r in p.parents for r in roots)

def main():
    conf = json.loads(Path(sys.argv[1]).read_text())
    deny = [Path(p) for p in conf["deny"]]
    allow = [Path(p) for p in conf["allow"]]
    work = Path(conf["work"])
    ev = json.load(sys.stdin)
    tool, inp = ev.get("tool_name", ""), ev.get("tool_input", {}) or {}
    raw = inp.get("file_path") or inp.get("notebook_path") or inp.get("path")
    if not raw:
        return
    p = Path(os.path.realpath(os.path.join(ev.get("cwd") or str(work), os.path.expanduser(raw))))
    if tool in ("Edit", "Write", "MultiEdit", "NotebookEdit"):
        bad = not under(p, [work])
    else:
        bad = under(p, deny) and not under(p, allow)
    if bad:
        print(json.dumps({"hookSpecificOutput": {"hookEventName": "PreToolUse", "permissionDecision": "deny",
                                                 "permissionDecisionReason": f"{p} is outside this evaluation session's readable files"}}))

main()
