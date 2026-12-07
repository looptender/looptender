#!/usr/bin/env python3
import json, os, subprocess, sys

def main():
    binary, cfg, root, state, log = sys.argv[1:6]
    event = json.load(sys.stdin)
    tool = event.get("tool_name", "")
    tin = event.get("tool_input", {}) or {}
    cues = []
    if tool == "Bash":
        cmd = (tin.get("command") or "").strip()
        if not cmd:
            return
        cues.append(["--command", cmd[:400]])
        files = subprocess.run(["git", "ls-files"], cwd=root, capture_output=True, text=True).stdout.split()
        named = [f for f in files if f in cmd or os.path.join(os.path.realpath(root), f) in cmd]
        cues += [["--path", f] for f in named[:8]]
    else:
        path = tin.get("file_path") or tin.get("notebook_path") or tin.get("path")
        if not path:
            return
        path = os.path.realpath(path)
        rroot = os.path.realpath(root)
        if not path.startswith(rroot + os.sep):
            return
        cues.append(["--path", os.path.relpath(path, rroot)])
    items, texts = [], []
    for cue in cues:
        base = [binary, "cortex", "due", "-c", cfg, *cue]
        r = subprocess.run(base + ["--json"], capture_output=True, text=True, timeout=30)
        try:
            got = json.loads(r.stdout).get("items", [])
        except ValueError:
            got = []
        if got:
            items += got
            texts.append(subprocess.run(base, capture_output=True, text=True, timeout=30).stdout)
    cue = [c for cue in cues for c in cue]
    seen = set()
    if os.path.exists(state):
        seen = set(open(state).read().split())
    new = [i["id"] for i in items if i["id"] not in seen]
    with open(log, "a") as f:
        f.write(json.dumps({"tool": tool, "cue": cue, "matched": [i["id"] for i in items], "new": new}) + "\n")
    if not new:
        return
    with open(state, "a") as f:
        f.write("\n".join(new) + "\n")
    text = "\n".join(texts)
    print(json.dumps({"hookSpecificOutput": {"hookEventName": event.get("hook_event_name", "PreToolUse"),
                                             "additionalContext": text}}))

main()
