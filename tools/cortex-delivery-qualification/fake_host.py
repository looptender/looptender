#!/usr/bin/env python3
"""Stand-ins for Claude Code and looptender, for the harness's own tests.

fake_host.py claude ...      behaves like `claude -p --output-format stream-json`
fake_host.py looptender ...  answers `cortex records --format packet` and `memory-dir set`

The Claude stand-in loads CLAUDE.md, .claude/CLAUDE.md and CLAUDE.local.md from
the working directory and its ancestors, follows @imports up to four hops,
fires the project's hooks, and answers a model run with the CXT3- markers it
loaded. FAKE_HOST_MODE changes one behaviour, for negative controls:
  no-imports    never follows an import
  outside-load  also reports a user memory file outside the fixture
  ignore-block  sends the "model request" even when the prompt hook refuses
  no-markers    a model run answers without any markers
  mutate        appends to the first loaded file during the run
"""

import hashlib
import json
import os
import re
import subprocess
import sys
from pathlib import Path

MODE = os.environ.get("FAKE_HOST_MODE", "")
IMPORT = re.compile(r"^@(\S+)\s*$")


def emit(obj):
    print(json.dumps(obj), flush=True)


def hooks(cwd: Path, event: str, payload: dict) -> int:
    settings = cwd / ".claude" / "settings.json"
    if not settings.exists():
        return 0
    rc = 0
    for group in json.loads(settings.read_text()).get("hooks", {}).get(event, []):
        for h in group.get("hooks", []):
            p = subprocess.run(h["command"], shell=True, input=json.dumps(
                dict(payload, hook_event_name=event)), text=True, capture_output=True)
            rc = rc or (p.returncode if p.returncode == 2 else 0)
    return rc


def load(cwd: Path, excludes):
    loaded = []  # (path, type, reason, parent)

    def follow(path: Path, depth: int):
        if MODE == "no-imports" or depth > 4:
            return
        for line in path.read_text().splitlines():
            m = IMPORT.match(line)
            if m:
                target = (path.parent / m.group(1)).resolve()
                if target.exists():
                    loaded.append((target, "Project", "include", path))
                    follow(target, depth + 1)

    for anc in [cwd, *cwd.parents]:
        for rel, kind in (("CLAUDE.md", "Project"), (".claude/CLAUDE.md", "Project"),
                          ("CLAUDE.local.md", "Local")):
            p = (anc / rel).resolve()
            if p.exists() and str(p) not in excludes:
                loaded.append((p, kind, "session_start", None))
                follow(p, 1)
    return loaded


def claude(argv):
    if "--version" in argv:
        print("0.0.0-fake (Claude Code)")
        return 0
    prompt = sys.stdin.read()
    cwd = Path.cwd().resolve()
    settings = cwd / ".claude" / "settings.json"
    excludes = json.loads(settings.read_text()).get("claudeMdExcludes", []) if settings.exists() else []
    loaded = load(cwd, excludes)
    if MODE == "outside-load":
        loaded.append((Path("/example-home/.claude/CLAUDE.md"), "User", "session_start", None))
    for p, kind, reason, parent in loaded:
        ev = {"file_path": str(p), "memory_type": kind, "load_reason": reason}
        if parent:
            ev["parent_file_path"] = str(parent)
        hooks(cwd, "InstructionsLoaded", ev)
    if MODE == "mutate" and loaded:
        with open(loaded[0][0], "a") as f:
            f.write("changed during the run\n")
    mcp = "--mcp-config" in argv
    tools = ["mcp__cortex__cortex_recall"] if mcp else []
    emit({"type": "system", "subtype": "init", "model": "fake-model", "claude_code_version": "0.0.0",
          "tools": tools, "mcp_servers": [{"name": "cortex", "status": "connected"}] if mcp else []})
    blocked = hooks(cwd, "UserPromptSubmit", {"prompt": prompt}) == 2
    if blocked and MODE != "ignore-block":
        emit({"type": "system", "subtype": "informational", "level": "warning",
              "content": "blocked " + prompt, "prompt_submit_outcome": {"kind": "blocked_by_hook"}})
        # Like the real host, the result text repeats the refusing hook command.
        emit({"type": "result", "subtype": "success", "is_error": False, "total_cost_usd": 0,
              "usage": {"input_tokens": 0, "output_tokens": 0},
              "result": f"blocked by hook [python3 {cwd}/.claude/cxt3_hook.py]"})
        return 0
    text = "\n".join(p.read_text() for p, *_ in loaded if p.exists())
    if mcp:
        rec = (cwd / "memory" / "recall-code.md").read_text()
        emit({"type": "assistant", "message": {"content": [
            {"type": "tool_use", "name": "mcp__cortex__cortex_recall"}]}})
        emit({"type": "user", "message": {"content": [
            {"type": "tool_result", "content": [{"type": "text", "text": rec}]}]}})
        text += "\n" + rec
    markers = [] if MODE == "no-markers" else re.findall(r"CXT3-[A-Za-z0-9-]+", text)
    found = re.findall(r"(?:code|colour) is (\S+?)\.(?:\s|$|\")", text)
    answer = found[-1] if found else None
    emit({"type": "result", "subtype": "success", "is_error": False, "total_cost_usd": 0.01,
          "usage": {"input_tokens": len(text) // 4 + 100, "output_tokens": 20,
                    "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0},
          "result": json.dumps({"markers": markers, "answer": answer})})
    return 0


def looptender(argv):
    if argv[:2] == ["memory-dir", "set"]:
        return 0
    if argv[:2] == ["cortex", "records"]:
        src = Path(argv[argv.index("--file") + 1])
        body = src.read_text()
        digest = hashlib.sha256(body.encode()).hexdigest()
        claims = re.findall(r'"claim": "([^"]*)"', body)
        print("Cortex scope packet v3\n{\n  \"packetVersion\": 3,\n"
              f"  \"binding\": \"sha256:{digest}\",\n")
        for c in claims:
            print(f'  "claim": "{c}",')
        print("}")
        return 0
    return 64


if __name__ == "__main__":
    tool, rest = sys.argv[1], sys.argv[2:]
    sys.exit(claude(rest) if tool == "claude" else looptender(rest))
