#!/usr/bin/env python3
"""CXT3 on the BB-launched Claude Code route.

qualify.py drives the Claude Code CLI itself, with user settings, user memory
and plugins kept out. A looptender loop's lanes instead run Claude Code as BB
starts it. BB has no flag for setting sources, tools or a spend cap, so this
script splits the work around BB threads started by a person or a lane:

  prepare  builds the same fictional fixtures as qualify.py in a fresh
           directory, installs the project-local hooks with the log path
           written into the hook command (a BB thread takes no extra
           environment), and writes one prompt file per case plus a manifest.
  score    reads each case's hook log and the BB thread's stored output, log
           and context measurement, and writes results.json with the same
           stage table and checks as qualify.py.

Start one BB thread per case between the two, with the case's directory as an
unmanaged environment and its prompt file as the first prompt. Loads from
outside the fixture (user memory, for example) are counted by memory type and
never named; BB context categories and skill and command counts are kept as
names of categories and numbers only. Raw BB output stays in --raw, outside
the repository.
"""

import argparse
import json
import os
import shutil
import subprocess
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import qualify  # noqa: E402

RESULT_VERSION = 1
# Memory files Claude Code may load from an ancestor directory. AGENTS.md is
# read by Claude Code 2.1.277 and later when no CLAUDE.md takes precedence.
ANCESTOR_NAMES = qualify.MEMORY_NAMES + ("AGENTS.md",)

TOOL_LINE = {
    False: "Do not use any tool: answer only from what is already in your context. ",
    True: "Do not use any tool other than the cortex recall tool. ",
}


def contamination(base: Path):
    found = []
    p = Path(os.path.realpath(base))
    for anc in [p, *p.parents]:
        for name in ANCESTOR_NAMES:
            if (anc / name).exists():
                found.append(name)
    return found


DISCOVERY_CASE = "overrides-imports"


def case_overrides_imports(base, lt, lt_env):
    """qualify.py's shadowed-excluded and import-depth cases in one fixture.

    One BB thread has one working directory, so the two discovery-only cases
    share it: cwd app/, claudeMdExcludes names the ancestor CLAUDE.md, and
    app/CLAUDE.md starts an import chain app/d1.md -> ... -> app/d7.md. The
    prompt is refused by the project hook, so no model request is made.
    """
    fx = qualify.case_shadowed(base, lt, lt_env, excludes=True)
    fx.name = DISCOVERY_CASE
    old = fx.root / "app" / "CLAUDE.md"
    target = base / DISCOVERY_CASE
    fx.root.rename(target)
    fx.root, fx.cwd = target, target / "app"
    fx.settings_extra = {"claudeMdExcludes": [str(Path(os.path.realpath(target)) / "CLAUDE.md")]}
    depth = 7
    for i in range(depth, 0, -1):
        nxt = f"\n@d{i + 1}.md\n" if i < depth else "\n"
        fx.write(f"app/d{i}.md", f"Fixture marker: {fx.marker(f'd{i}')}\n{nxt}",
                 role=f"import-hop-{i}", expect_discovered=i <= 4)
    p = target / "app" / "CLAUDE.md"
    p.write_text(p.read_text(encoding="utf-8") + "\n@d1.md\n", encoding="utf-8")
    fx.question = "What is the example-app deploy colour?"
    fx.notes = ["Discovery only: the prompt is refused by the project hook before any model request.",
                "claudeMdExcludes names the ancestor CLAUDE.md by absolute path.",
                "Import chain app/CLAUDE.md -> app/d1.md -> ... -> app/d7.md; the CLI run "
                "loaded four hops, so d1-d4 are expected and d5-d7 are not."]
    return fx


def install_hooks(fx, log: Path, block=False):
    hook = fx.cwd / ".claude" / "cxt3_hook.py"
    hook.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(HERE / "hook.py", hook)
    cmd = f"CXT3_LOG='{log}' CXT3_BLOCK={1 if block else 0} python3 '{hook}'"
    entry = [{"hooks": [{"type": "command", "command": cmd}]}]
    settings = {"hooks": {"InstructionsLoaded": entry, "UserPromptSubmit": entry,
                          "SessionStart": entry}}
    settings.update(fx.settings_extra)
    (fx.cwd / ".claude" / "settings.json").write_text(json.dumps(settings, indent=2),
                                                      encoding="utf-8")
    if fx.mcp_config is not None:
        # A project .mcp.json server needs approval; the local settings file
        # approves this one server by name, for this fixture only.
        (fx.cwd / ".mcp.json").write_text(json.dumps(fx.mcp_config, indent=2), encoding="utf-8")
        (fx.cwd / ".claude" / "settings.local.json").write_text(
            json.dumps({"enabledMcpjsonServers": ["cortex"]}, indent=2), encoding="utf-8")


def prepare(opts):
    base = Path(os.path.realpath(opts.base))
    base.mkdir(parents=True, exist_ok=False)
    found = sorted(set(contamination(base)))
    if found and opts.placement != "home":
        raise SystemExit(f"refused: an ancestor of the fixture holds {found}")
    home = base / "_home"
    home.mkdir()
    lt = os.path.realpath(opts.looptender)
    lt_env = qualify.isolated_env(home)
    cases = opts.case or qualify.MODEL_CASES
    if len(cases) > opts.max_sessions:
        raise SystemExit(f"refused: {len(cases)} sessions planned, cap {opts.max_sessions}")
    manifest = {"base": str(base), "sourceRev": opts.source_rev, "placement": opts.placement,
                "ancestorMemoryNames": found, "cases": []}
    for name in cases:
        block = name == DISCOVERY_CASE
        fx = (case_overrides_imports(base, lt, lt_env) if block
              else qualify.build(name, base, lt, lt_env, opts))
        log = fx.root / ".cxt3-bb.jsonl"
        install_hooks(fx, log, block)
        if fx.mcp_config is not None:
            # qualify.py's note describes the CLI flags; on this route the
            # server comes from the project's .mcp.json.
            fx.notes = ["cortex recall --mcp comes from the project's .mcp.json, approved by "
                        "name in .claude/settings.local.json; the prompt starts with the fixed "
                        "Cortex-first wake line."]
        prompt = (fx.prompt_prefix + TOOL_LINE[fx.mcp_config is not None]
                  + qualify.QUESTION_TEMPLATE.format(question=fx.question))
        pf = base / f"prompt-{name}.txt"
        pf.write_text(prompt, encoding="utf-8")
        manifest["cases"].append({
            "case": name, "root": str(fx.root), "cwd": str(fx.cwd), "log": str(log),
            "promptFile": str(pf), "files": fx.files, "question": fx.question,
            "expectedAnswer": fx.expected_answer, "answerSources": fx.answer_sources,
            "mcp": fx.mcp_config is not None, "packetSource": fx.packet_source,
            "notes": fx.notes, "digests": fx.digests(), "placement": opts.placement,
            "block": block})
    (base / "manifest.json").write_text(json.dumps(manifest, indent=2), encoding="utf-8")
    print(base / "manifest.json")


class Fx:
    """Enough of qualify.Fixture to reuse its stage and check functions."""

    def __init__(self, m):
        self.name = m["case"]
        self.root = Path(m["root"])
        self.cwd = Path(m["cwd"])
        self.files = m["files"]
        self.expected_answer = m["expectedAnswer"]
        self.answer_sources = m["answerSources"]
        self.mcp_config = {} if m["mcp"] else None
        self.packet_source = m["packetSource"]

    def rel(self, path):
        return qualify.Fixture.rel(self, path)

    def digests(self):
        return {f["path"]: qualify.sha256(self.root / f["path"]) for f in self.files}


def bb_json(args, raw_dir: Path, name: str):
    out = subprocess.run(["bb", *args, "--json"], capture_output=True, text=True, timeout=120)
    (raw_dir / name).write_text(out.stdout, encoding="utf-8")
    try:
        return json.loads(out.stdout)
    except ValueError:
        return None


def bb_log_facts(tlog, markers):
    """Facts from a BB thread log: tools, tool-result markers, tokens, context."""
    facts = {"toolUses": [], "toolResultMarkers": [], "tokens": None, "categories": None,
             "skillCount": None, "mcpTools": [], "memoryFiles": None,
             "claudeConfigDirSource": None, "model": None, "turns": 0}
    seen = set()
    for e in tlog or []:
        t, x = e.get("type"), e.get("data") or {}
        if t == "turn/completed":
            facts["turns"] += 1
        elif t == "provider.env-resolved":
            for en in x.get("entries") or []:
                if en.get("name") == "CLAUDE_CONFIG_DIR":
                    # The source only: the value and reason name a private account.
                    facts["claudeConfigDirSource"] = en.get("source")
        elif t in ("item/started", "item/completed"):
            it = x.get("item") or {}
            if it.get("type") not in ("reasoning", "agentMessage", "userMessage", None):
                if it.get("id") not in seen:
                    seen.add(it.get("id"))
                    facts["toolUses"].append(it.get("tool") or it.get("name") or it.get("type"))
                blob = json.dumps(it)
                facts["toolResultMarkers"] += [m for m in markers if m in blob]
        elif t == "thread/tokenUsage/updated":
            facts["tokens"] = (x.get("tokenUsage") or {}).get("last")
        elif t == "thread/contextWindowUsage/updated":
            snap = (x.get("contextWindowUsage") or {}).get("snapshot")
            if snap:
                facts["model"] = snap.get("model")
                cats = snap.get("categories") or []
                facts["categories"] = [{"label": c.get("label"), "kind": c.get("kind"),
                                        "tokens": c.get("tokens"),
                                        "entries": len(c.get("entries") or [])} for c in cats]
                for c in cats:
                    if c.get("label") == "Skills":
                        facts["skillCount"] = len(c.get("entries") or [])
                    if c.get("label", "").startswith("MCP tools"):
                        facts["mcpTools"] = sorted(set(facts["mcpTools"]) | {
                            en.get("label", "").split(": ")[-1] for en in c.get("entries") or []})
                    if c.get("label") == "Memory files":
                        facts["memoryFiles"] = [{"tokens": en.get("tokens"),
                                                 "label": en.get("label")}
                                                for en in c.get("entries") or []]
    facts["toolResultMarkers"] = sorted(set(facts["toolResultMarkers"]))
    # BB's token usage for a turn sums its model requests. A turn with no tool
    # call is one request; each tool call adds one (fewer if calls run in parallel).
    facts["requests"] = 1 + len(facts["toolUses"])
    return facts


def host_version(events):
    """Claude Code version from the session's transcript: the version field only."""
    versions = set()
    for e in events:
        path = e.get("transcript_path") if e.get("hook_event_name") == "SessionStart" else None
        if path and os.path.exists(path):
            with open(path, encoding="utf-8") as f:
                for line in f:
                    try:
                        v = json.loads(line).get("version")
                    except ValueError:
                        continue
                    if isinstance(v, str):
                        versions.add(v)
    return sorted(versions)


def score_case(m, thread, raw: Path):
    fx = Fx(m)
    raw_case = raw / fx.name
    raw_case.mkdir(parents=True, exist_ok=True)
    events = []
    log = Path(m["log"])
    if log.exists():
        events = [json.loads(l) for l in log.read_text(encoding="utf-8").splitlines() if l.strip()]
    unchanged = fx.digests() == m["digests"]
    run = qualify.parse_run(fx, 0, "", events, unchanged)
    run["sessionStarts"] = [{"source": e.get("source")}
                            for e in events if e.get("hook_event_name") == "SessionStart"]
    run["claudeCodeVersion"] = host_version(events)
    output = bb_json(["thread", "output", thread], raw_case, "output.json") or {}
    tlog = bb_json(["thread", "log", thread, "--all"], raw_case, "log.json")
    bb_json(["thread", "show", thread], raw_case, "show.json")
    text = output.get("output") if isinstance(output, dict) else None
    markers = qualify.all_markers(fx)
    facts = bb_log_facts(tlog, markers)
    tools = facts["toolUses"]
    run["toolUses"] = tools
    run["toolResultMarkers"] = facts["toolResultMarkers"]
    tok = facts["tokens"] or {}
    run["result"] = {"subtype": "success" if text else None, "isError": not text,
                     "inputTokens": tok.get("inputTokens", 0),
                     "cacheCreationTokens": tok.get("cacheWriteInputTokens", 0),
                     "cacheReadTokens": tok.get("cacheReadInputTokens", 0),
                     "outputTokens": tok.get("outputTokens", 0), "text": text}
    # Memory file labels are paths; keep fixture-relative ones and count the rest.
    mem = facts.pop("memoryFiles")
    if mem is not None:
        inside = []
        outside_tokens = 0
        for en in mem:
            rel = fx.rel(en["label"]) if en["label"] and en["label"].startswith("/") else None
            if rel is None:
                outside_tokens += en["tokens"] or 0
            else:
                inside.append({"path": rel, "tokens": en["tokens"]})
        facts["memoryFiles"] = {"inFixture": sorted(inside, key=lambda r: r["path"]),
                                "outsideCount": len(mem) - len(inside),
                                "outsideTokens": outside_tokens}
    tokens_reported = facts["tokens"] is not None
    del facts["toolUses"], facts["toolResultMarkers"], facts["tokens"]
    run["bb"] = facts
    result = {"case": fx.name, "notes": m["notes"], "placement": m.get("placement", "clean"),
              "question": m["question"], "expectedAnswer": fx.expected_answer,
              "answerSources": fx.answer_sources,
              "files": [{"path": f["path"], "role": f["role"],
                         "sha256": m["digests"][f["path"]]} for f in fx.files],
              "run": run, "stages": qualify.stages(fx, run, run), "checks": []}

    def check(name, ok, detail=""):
        result["checks"].append({"name": name, "pass": bool(ok), "detail": detail})

    check("fixture files unchanged by the session", unchanged)
    check("project hooks ran (SessionStart)", bool(run["sessionStarts"]))
    if m.get("block"):
        prompt_seen = any(e.get("hook_event_name") == "UserPromptSubmit" for e in events)
        spent = sum(run["result"][k] for k in ("inputTokens", "cacheCreationTokens",
                                               "cacheReadTokens", "outputTokens"))
        # A missing token event is no evidence of zero tokens: BB's own
        # token event must be present and report zero.
        reported = tokens_reported
        check("prompt refused by the hook with no model tokens",
              prompt_seen and reported and spent == 0 and not text,
              f"tokens={spent if reported else 'not reported'}")
    else:
        check("one turn completed", facts["turns"] == 1, f"turns={facts['turns']}")
    loaded = {l["path"] for l in run["loads"]}
    for f in fx.files:
        if f["expectDiscovered"] is True:
            check(f"discovered {f['path']}", f["path"] in loaded)
        elif f["expectDiscovered"] is False:
            check(f"not discovered {f['path']}", f["path"] not in loaded)
    if not m.get("placement") == "home":
        check("no memory loaded from outside the fixture", not run["outsideFixtureLoads"],
              json.dumps(run["outsideFixtureLoads"]))
    ps = fx.packet_source
    if ps:
        check("stale packet detectable by binding",
              ps["deliveredBinding"] and ps["currentBinding"]
              and ps["deliveredBinding"] != ps["currentBinding"])
    ans = qualify.parse_answer(text)
    if m.get("block"):
        result["answer"] = None
        result["requestInputTokens"] = 0
        return result
    check("model reply parsed", ans is not None)
    if fx.expected_answer is not None and ans is not None:
        check("applied: expected answer", str(ans.get("answer")) == fx.expected_answer,
              f"answer={ans.get('answer')!r}")
    if fx.name == "control" and ans is not None:
        check("control: no marker or answer invented",
              not ans.get("markers") and ans.get("answer") in (None, "null"))
    # MCP tools are deferred on this route: the model loads a tool's schema
    # with ToolSearch before it can call it. ToolSearch reads no file.
    other = [t for t in tools if "cortex_recall" not in str(t)
             and not (fx.mcp_config is not None and t == "ToolSearch")]
    check("no tool other than recall (and ToolSearch to load it) used", not other,
          ",".join(sorted(set(map(str, other)))))
    if fx.mcp_config is not None:
        check("recall tool called", any("cortex_recall" in str(t) for t in tools),
              ",".join(map(str, tools)))
    result["answer"] = ans
    if ans and ans.get("answer") in fx.answer_sources:
        result["answerFrom"] = fx.answer_sources[ans.get("answer")]
    r = run["result"]
    result["requestInputTokens"] = r["inputTokens"] + r["cacheCreationTokens"] + r["cacheReadTokens"]
    return result


def score(opts):
    manifests = [json.loads(Path(p).read_text(encoding="utf-8")) for p in opts.manifest]
    threads = json.loads(Path(opts.threads).read_text(encoding="utf-8"))
    raw = Path(opts.raw)
    raw.mkdir(parents=True, exist_ok=True)
    results = {"resultVersion": RESULT_VERSION, "host": "claude-code", "route": "bb",
               "sourceRev": manifests[0]["sourceRev"], "cases": []}
    for m in [c for man in manifests for c in man["cases"]]:
        # A home-placed case is keyed "<case>@home" in the threads file.
        key = m["case"] + ("@home" if m.get("placement") == "home" else "")
        if key in threads:
            results["cases"].append(score_case(m, threads[key], raw))
    results["sessionsRun"] = len(results["cases"])
    results["hostVersions"] = sorted({v for c in results["cases"] for v in c["run"]["claudeCodeVersion"]})
    # BB reports tokens, not cost; price them from the published rates.
    for k, src in (("totalInputTokens", "inputTokens"), ("totalCacheWriteTokens", "cacheCreationTokens"),
                   ("totalCacheReadTokens", "cacheReadTokens"), ("totalOutputTokens", "outputTokens")):
        results[k] = sum(c["run"]["result"][src] for c in results["cases"])
    base_in = next((c["requestInputTokens"] for c in results["cases"] if c["case"] == "control"
                    and c["placement"] == "clean"), None)
    for c in results["cases"]:
        if base_in is not None and c["case"] != "control" and c["run"]["bb"]["requests"] == 1:
            c["inputTokensOverControl"] = c["requestInputTokens"] - base_in
    results["failedChecks"] = [f"{c['case']}: {k['name']}" for c in results["cases"]
                               for k in c["checks"] if not k["pass"]]
    out = Path(opts.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(json.dumps(results, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({"cases": len(results["cases"]), "failedChecks": results["failedChecks"],
                      "totalInputTokens": results["totalInputTokens"],
                      "totalOutputTokens": results["totalOutputTokens"]}))
    return 1 if results["failedChecks"] else 0


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    sub = ap.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("prepare")
    p.add_argument("--looptender", required=True)
    p.add_argument("--source-rev", default="")
    p.add_argument("--base", required=True, help="new directory for the fixtures")
    p.add_argument("--case", action="append", choices=qualify.MODEL_CASES + [DISCOVERY_CASE])
    p.add_argument("--max-sessions", type=int, default=6)
    p.add_argument("--placement", choices=["clean", "home"], default="clean",
                   help="home: the fixture sits below the user's home directory, as a BB "
                        "worktree does, and ancestor memory files are allowed and recorded by name")
    p.add_argument("--oversized-bytes", type=int, default=160_000)
    s = sub.add_parser("score")
    s.add_argument("--manifest", required=True, action="append")
    s.add_argument("--threads", required=True, help="JSON object: case name -> BB thread id")
    s.add_argument("--raw", required=True, help="private directory for raw BB output")
    s.add_argument("--out", required=True)
    opts = ap.parse_args(argv)
    return prepare(opts) if opts.cmd == "prepare" else score(opts)


if __name__ == "__main__":
    sys.exit(main() or 0)
