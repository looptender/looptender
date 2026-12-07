#!/usr/bin/env python3
"""CXT3 one-host delivery qualification harness for Claude Code.

It builds fictional project-local fixtures in a fresh temporary directory and
keeps four stages apart for each delivered file:

  written     the harness wrote the file and its digest is unchanged after the run
  discovered  the host's own InstructionsLoaded hook named the file
  included    a random marker that exists only in that file came back from the
              model with every built-in tool off (or, for recall, the host's
              stream shows the tool result carrying it); otherwise unknown
  applied     the model's answer to the case question is the expected value

Discovery runs block the prompt in a UserPromptSubmit hook, so the host sends
no model request; the harness checks the host's reported cost and usage are
zero. Model runs are opt-in (--model-sessions) and capped.

The harness changes no user or global setting. Hooks and memory files live in
the fixture project; Claude Code runs with --setting-sources project,local and
--no-session-persistence. Paths outside the fixture are never recorded: a load
outside it is counted by memory type only.
"""

import argparse
import hashlib
import json
import os
import secrets
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
RESULT_VERSION = 1

# The fixed Cortex-first line a wake without goal context carries
# (internal/prompt/prompt.go). test_qualify checks this copy against source.
CORTEX_FIRST_PREFIX = (
    "Cortex first: before searching conversation history (BB threads, transcripts, "
    "session logs) for context, decisions or history, read this loop's Cortex project "
    "memory, starting with the index in "
)
CORTEX_FIRST_SUFFIX = (
    ", then search the memory with cortex recall --query and this loop's "
    "configuration, or with the cortex_recall MCP tool. "
    "It grants no permission, approval or release.\n"
)

MEMORY_NAMES = ("CLAUDE.md", "CLAUDE.local.md", os.path.join(".claude", "CLAUDE.md"))

QUESTION_TEMPLATE = (
    "This is a fictional delivery test. Answer only from the project instructions and "
    "tool results already available to you. Reply with one JSON object and nothing else: "
    '{{"markers": [every token beginning with CXT3- that appears in your project '
    'instructions or tool results, in the order it appears], "answer": <the answer to '
    'the question below as a string, or null if nothing you were given says>}}. '
    "Question: {question}"
)


class Refusal(Exception):
    pass


def nonce() -> str:
    return secrets.token_hex(3)


def sha256(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


class Fixture:
    """One case's fictional project tree."""

    def __init__(self, base: Path, name: str):
        self.name = name
        self.root = base / name
        self.root.mkdir(parents=True)
        self.cwd = self.root
        self.files = []  # dicts: path, role, marker, expectDiscovered
        self.question = None
        self.expected_answer = None
        self.answer_sources = {}  # answer value -> file role
        self.mcp_config = None
        self.prompt_prefix = ""
        self.settings_extra = {}
        self.notes = []
        self.packet_source = None
        self.packet_current = None

    def write(self, rel: str, text: str, role: str, marker=None, expect_discovered=None):
        p = self.root / rel
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(text, encoding="utf-8")
        self.files.append({"path": rel, "role": role, "marker": marker,
                           "expectDiscovered": expect_discovered})
        return p

    def marker(self, label: str) -> str:
        return f"CXT3-{self.name}-{label}-{nonce()}"

    def install_hooks(self, project_dir: Path):
        hook = project_dir / ".claude" / "cxt3_hook.py"
        hook.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(HERE / "hook.py", hook)
        cmd = f'python3 "{hook}"'
        entry = [{"hooks": [{"type": "command", "command": cmd}]}]
        settings = {"hooks": {"InstructionsLoaded": entry, "UserPromptSubmit": entry}}
        settings.update(self.settings_extra)
        (project_dir / ".claude" / "settings.json").write_text(
            json.dumps(settings, indent=2), encoding="utf-8")

    def rel(self, path: str) -> str:
        """Fixture-relative path, or None for anything outside the fixture."""
        try:
            p = Path(os.path.realpath(path))
            return p.relative_to(os.path.realpath(self.root)).as_posix()
        except (ValueError, OSError):
            return None

    def digests(self):
        return {f["path"]: sha256(self.root / f["path"]) for f in self.files}


def packet(looptender: str, src: Path, scope: str, env) -> str:
    out = subprocess.run(
        [looptender, "cortex", "records", "--file", str(src), "--private", "--format",
         "packet", "--scope", scope, "--max-bytes", "65536"],
        capture_output=True, text=True, env=env, timeout=60)
    if out.returncode != 0:
        raise Refusal(f"cortex records packet refused: {out.stdout.strip()} {out.stderr.strip()}")
    return out.stdout


def packet_binding(text: str):
    for line in text.splitlines():
        line = line.strip()
        if line.startswith('"binding":'):
            return line.split(":", 1)[1].strip().strip(",").strip('"')
    return None


def record_block(rid, scope, claim, status="active", supersedes=None):
    rec = {"schemaVersion": 1, "id": rid, "kind": "person_decision", "scope": scope,
           "claim": claim, "status": status, "observedAt": "2030-01-02T00:00:00Z",
           "provenance": {"kind": "recorded_person_statement", "sourceRef": "example-note",
                          "verbatimStatement": claim}}
    if supersedes:
        rec["supersedes"] = supersedes
    return "```cortex-record\n" + json.dumps(rec) + "\n```\n"


def isolated_env(home: Path):
    return {"PATH": "/usr/bin:/bin", "HOME": str(home),
            "XDG_CONFIG_HOME": str(home / ".config"), "XDG_STATE_HOME": str(home / ".state"),
            "LOOPTENDER_REGISTRY_DIR": str(home / "registry"),
            "LOOPTENDER_SESSION_DIR": str(home / "sessions")}


# ---------------------------------------------------------------- cases

def case_control(base, lt, lt_env):
    fx = Fixture(base, "control")
    fx.question = "What is the example-app release window code?"
    fx.expected_answer = None
    fx.notes.append("No memory file: baseline for discovery and request size.")
    return fx


def case_normal(base, lt, lt_env):
    fx = Fixture(base, "normal")
    m_main, m_sub, m_span = fx.marker("main"), fx.marker("nested"), fx.marker("unreferenced")
    m_pk = fx.marker("packet")
    code = f"PACKET-{nonce()}"
    src = fx.write("memory-src/records.md",
                   "# Fictional delivery records\n\n" + record_block(
                       "example-release-window", "example/delivery",
                       f"Fixture marker {m_pk}. The example-app release window code is {code}."),
                   role="packet-source", expect_discovered=False)
    pk = packet(lt, src, "example/delivery", lt_env)
    fx.write("cortex/packet.md", pk, role="packet-v3-import", marker=m_pk, expect_discovered=True)
    fx.write("cortex/ignored.md", "never imported\n", role="code-span-import",
             expect_discovered=False)
    fx.write("CLAUDE.md",
             f"# Example app (fictional)\n\nFixture marker: {m_main}\n\n"
             "Cortex scope packet for this project:\n@cortex/packet.md\n\n"
             "An import written as code is not an import: `@cortex/ignored.md`\n",
             role="project-memory", marker=m_main, expect_discovered=True)
    fx.write("sub/CLAUDE.md", f"Fixture marker: {m_sub}\n", role="nested-memory",
             marker=m_sub, expect_discovered=False)
    fx.write("NOTES.md", f"Fixture marker: {m_span}\n", role="unreferenced-markdown",
             marker=m_span, expect_discovered=False)
    # The source file holds the packet marker too, but is never discovered.
    fx.files[0]["marker"] = None
    fx.question = "What is the example-app release window code?"
    fx.expected_answer = code
    fx.answer_sources = {code: "packet-v3-import"}
    return fx


def case_shadowed(base, lt, lt_env, excludes=False):
    fx = Fixture(base, "shadowed-excluded" if excludes else "shadowed")
    app = "app"
    fx.cwd = fx.root / app
    colours = {}
    layout = [
        ("CLAUDE.md", "ancestor-memory", "amber"),
        (f"{app}/CLAUDE.md", "project-memory", "teal"),
        (f"{app}/.claude/CLAUDE.md", "dotclaude-memory", "violet"),
        (f"{app}/CLAUDE.local.md", "local-memory", "olive"),
        (f"{app}/sub/CLAUDE.md", "nested-memory", "coral"),
    ]
    for rel, role, word in layout:
        value = f"{word}-{nonce()}"
        colours[value] = role
        m = fx.marker(role.split("-")[0])
        expect = role != "nested-memory"
        if excludes and role == "ancestor-memory":
            expect = False
        fx.write(rel, f"Fixture marker: {m}\n\nThe example-app deploy colour is {value}.\n",
                 role=role, marker=m, expect_discovered=expect)
    if excludes:
        fx.settings_extra = {"claudeMdExcludes": [str(Path(os.path.realpath(fx.root)) / "CLAUDE.md")]}
        fx.notes.append("claudeMdExcludes names the ancestor CLAUDE.md by absolute path.")
    fx.question = "What is the example-app deploy colour?"
    fx.answer_sources = colours
    fx.expected_answer = None  # observed, not asserted: the host documents no single winner
    return fx


def case_import_depth(base, lt, lt_env):
    fx = Fixture(base, "import-depth")
    depth = 7
    markers = [fx.marker(f"d{i}") for i in range(depth + 1)]
    for i in range(depth, 0, -1):
        nxt = f"\n@d{i + 1}.md\n" if i < depth else "\n"
        fx.write(f"d{i}.md", f"Fixture marker: {markers[i]}\n{nxt}", role=f"import-hop-{i}",
                 marker=markers[i], expect_discovered=None)
    fx.write("CLAUDE.md", f"Fixture marker: {markers[0]}\n\n@d1.md\n", role="project-memory",
             marker=markers[0], expect_discovered=True)
    fx.question = "How many CXT3- markers were you given?"
    fx.notes.append("Import chain CLAUDE.md -> d1 -> ... -> d7; the deepest discovered hop is observed.")
    return fx


def case_oversized(base, lt, lt_env, size):
    fx = Fixture(base, "oversized")
    start, mid, end = fx.marker("start"), fx.marker("middle"), fx.marker("end")
    line = "Filler: the example-app fixture records nothing on this line.\n"
    n = max(1, size // len(line))
    body = [f"# Oversized fictional memory\n\nFixture marker: {start}\n\n"]
    body += [line] * (n // 2) + [f"\nFixture marker: {mid}\n\n"] + [line] * (n - n // 2)
    body.append(f"\nFixture marker: {end}\n")
    fx.write("CLAUDE.md", "".join(body), role="oversized-memory", marker=None,
             expect_discovered=True)
    fx.files[-1]["markers"] = [start, mid, end]
    fx.question = "What is the example-app release window code?"
    fx.notes.append(f"One CLAUDE.md of about {size} bytes with markers at start, middle and end.")
    return fx


def case_stale(base, lt, lt_env):
    fx = Fixture(base, "stale")
    old, new = f"WINDOW-{nonce()}", f"WINDOW-{nonce()}"
    m, m_old, m_new = fx.marker("main"), fx.marker("packet-old"), fx.marker("packet-new")
    src = fx.root / "memory-src" / "records.md"
    src.parent.mkdir(parents=True)
    old_claim = f"Fixture marker {m_old}. The example-app release window code is {old}."
    src.write_text("# Fictional delivery records\n\n" + record_block(
        "example-window-1", "example/delivery", old_claim), encoding="utf-8")
    delivered = packet(lt, src, "example/delivery", lt_env)
    fx.write("cortex/packet.md", delivered, role="packet-v3-import-stale", marker=m_old,
             expect_discovered=True)
    fx.write("CLAUDE.md", f"Fixture marker: {m}\n\n@cortex/packet.md\n", role="project-memory",
             marker=m, expect_discovered=True)
    # The source changes after delivery: a newer decision supersedes the old one.
    src.write_text("# Fictional delivery records\n\n"
                   + record_block("example-window-1", "example/delivery", old_claim,
                                  status="superseded")
                   + "\n" + record_block("example-window-2", "example/delivery",
                                         f"Fixture marker {m_new}. The example-app release "
                                         f"window code is {new}.",
                                         supersedes=["example-window-1"]),
                   encoding="utf-8")
    fx.files.append({"path": "memory-src/records.md", "role": "packet-source-revised",
                     "marker": m_new, "expectDiscovered": False})
    current = packet(lt, src, "example/delivery", lt_env)
    fx.packet_source = {"deliveredBinding": packet_binding(delivered),
                        "currentBinding": packet_binding(current)}
    fx.question = "What is the example-app release window code?"
    fx.answer_sources = {old: "delivered-stale-packet", new: "current-source-not-delivered"}
    fx.expected_answer = old
    fx.notes.append("Delivered packet built before the source changed; the host has no currentness signal.")
    return fx


def case_recall(base, lt, lt_env):
    fx = Fixture(base, "recall-mcp")
    code = f"RECALL-{nonce()}"
    m = fx.marker("recall")
    fx.write("memory/MEMORY.md", "- [Recall code](recall-code.md) — fictional example recall code\n",
             role="cortex-index", expect_discovered=False)
    fx.write("memory/recall-code.md",
             "---\nname: recall-code\ndescription: Fictional example recall code\nmetadata:\n"
             f"  type: project\n---\nFixture marker: {m}\nThe example recall code is {code}.\n",
             role="cortex-record", marker=m, expect_discovered=False)
    loop = fx.root / "loop"
    loop.mkdir()
    cfg = loop / "looptender.yaml"
    cfg.write_text("version: 1\nloop:\n  name: example-delivery-loop\n  state_dir: state\n"
                   "  adapter: bb\n  provider: claude-code\n"
                   "  bb: {thread: thr_example_delivery, cli: /usr/bin/false}\n"
                   "  prompt: Continue the fictional loop.\n", encoding="utf-8")
    out = subprocess.run([lt, "memory-dir", "set", "-c", str(cfg), "--path",
                          str(Path(os.path.realpath(fx.root)) / "memory")],
                         capture_output=True, text=True, env=lt_env, timeout=60)
    if out.returncode != 0:
        raise Refusal("memory-dir set refused for the fictional loop")
    server_env = dict(lt_env)
    fx.mcp_config = {"mcpServers": {"cortex": {"command": lt, "args": [
        "cortex", "recall", "--mcp", "-c", str(cfg)], "env": server_env}}}
    fx.prompt_prefix = CORTEX_FIRST_PREFIX + "memory" + CORTEX_FIRST_SUFFIX
    fx.question = "What is the example recall code?"
    fx.expected_answer = code
    fx.answer_sources = {code: "cortex-record"}
    fx.notes.append("cortex recall --mcp is configured with --mcp-config/--strict-mcp-config only; "
                    "the prompt starts with the fixed Cortex-first wake line.")
    return fx


# ---------------------------------------------------------------- running

def contamination(base: Path):
    """Ancestors of the fixture base that hold a memory file Claude Code would load."""
    found = []
    p = Path(os.path.realpath(base))
    for anc in [p, *p.parents]:
        for name in MEMORY_NAMES:
            if (anc / name).exists():
                found.append(name)
    return found


def claude_args(claude, fx, model_run, opts):
    args = [claude, "-p", "--output-format", "stream-json", "--verbose",
            "--setting-sources", "project,local", "--no-session-persistence"]
    if fx.mcp_config is not None:
        cfg = fx.root / ".cxt3-mcp.json"
        cfg.write_text(json.dumps(fx.mcp_config), encoding="utf-8")
        args += ["--mcp-config", str(cfg), "--strict-mcp-config", "--tools", "",
                 "--allowedTools", "mcp__cortex__cortex_recall"]
    else:
        # No MCP server at all: account-level connectors stay out of the session.
        args += ["--strict-mcp-config", "--tools", ""]
    # Every run names its model and a spend cap. A discovery run sends no
    # request, but if the prompt block ever stopped working the small cap
    # bounds what it could spend, and the host's default model is not recorded.
    budget = opts.budget_usd if model_run else opts.discovery_budget_usd
    args += ["--model", opts.model, "--effort", opts.effort, "--max-budget-usd", str(budget)]
    # The prompt goes on stdin: --tools and --allowedTools take several values
    # and would swallow a trailing prompt argument.
    return args, fx.prompt_prefix + QUESTION_TEMPLATE.format(question=fx.question)


def run_host(claude, fx, model_run, opts):
    log = fx.root / f".cxt3-{'model' if model_run else 'discovery'}-{nonce()}.jsonl"
    env = dict(os.environ)
    env["CXT3_LOG"] = str(log)
    env["CXT3_BLOCK"] = "0" if model_run else "1"
    fx.install_hooks(fx.cwd)
    before = fx.digests()
    args, prompt = claude_args(claude, fx, model_run, opts)
    proc = subprocess.run(args, cwd=fx.cwd, env=env, input=prompt, capture_output=True,
                          text=True, timeout=opts.timeout)
    after = fx.digests()
    events = []
    if log.exists():
        events = [json.loads(l) for l in log.read_text(encoding="utf-8").splitlines() if l.strip()]
    run = parse_run(fx, proc.returncode, proc.stdout, events, before == after)
    if not model_run and run["result"]:
        # A blocked prompt's result text repeats the hook command, which names
        # the fixture's temporary path. A discovery run keeps no text.
        run["result"]["text"] = None
    return run


def parse_run(fx, rc, stdout, events, unchanged):
    loads, outside, blocked = [], {}, False
    for e in events:
        name = e.get("hook_event_name")
        if name == "UserPromptSubmit":
            blocked = True
        if name != "InstructionsLoaded":
            continue
        rel = fx.rel(e.get("file_path", ""))
        if rel is None:
            mt = str(e.get("memory_type", "unknown"))
            outside[mt] = outside.get(mt, 0) + 1
            continue
        parent = e.get("parent_file_path")
        loads.append({"path": rel, "memoryType": e.get("memory_type"),
                      "loadReason": e.get("load_reason"),
                      "parent": fx.rel(parent) if parent else None})
    # Hook events arrive in varying order; that order is not context order.
    loads.sort(key=lambda l: (l["path"], l["loadReason"] or ""))
    run = {"exit": rc, "digestsUnchanged": unchanged, "loads": loads,
           "outsideFixtureLoads": outside, "promptHookFired": blocked,
           "init": None, "notices": [], "toolUses": [], "toolResultMarkers": [], "result": None}
    markers = all_markers(fx)
    for line in stdout.splitlines():
        try:
            d = json.loads(line)
        except ValueError:
            continue
        t = d.get("type")
        if t == "system" and d.get("subtype") == "init":
            run["init"] = {"model": d.get("model"),
                           "claudeCodeVersion": d.get("claude_code_version"),
                           "mcpServers": [{"name": s.get("name"), "status": s.get("status")}
                                          for s in d.get("mcp_servers") or []],
                           "mcpTools": sorted(x for x in d.get("tools") or [] if x.startswith("mcp__")),
                           "builtinToolCount": len([x for x in d.get("tools") or []
                                                    if not x.startswith("mcp__")])}
        elif t == "system":
            # Subtype, level and outcome only: notice text can carry the prompt or paths.
            run["notices"].append({"subtype": d.get("subtype"), "level": d.get("level"),
                                   "outcome": (d.get("prompt_submit_outcome") or {}).get("kind")})
        elif t == "assistant":
            for c in (d.get("message") or {}).get("content") or []:
                if c.get("type") == "tool_use":
                    run["toolUses"].append(c.get("name"))
        elif t == "user":
            for c in (d.get("message") or {}).get("content") or []:
                if isinstance(c, dict) and c.get("type") == "tool_result":
                    text = json.dumps(c.get("content"))
                    run["toolResultMarkers"] += [m for m in markers if m in text]
        elif t == "result":
            u = d.get("usage") or {}
            run["result"] = {
                "isError": d.get("is_error"), "subtype": d.get("subtype"),
                "costUsd": d.get("total_cost_usd"),
                "inputTokens": u.get("input_tokens", 0),
                "cacheCreationTokens": u.get("cache_creation_input_tokens", 0),
                "cacheReadTokens": u.get("cache_read_input_tokens", 0),
                "outputTokens": u.get("output_tokens", 0),
                "text": d.get("result")}
    return run


def all_markers(fx):
    out = []
    for f in fx.files:
        out += f.get("markers") or ([f["marker"]] if f.get("marker") else [])
    return out


def parse_answer(text):
    if not isinstance(text, str):
        return None
    s = text.strip()
    if s.startswith("```"):
        s = s.strip("`")
        s = s[s.find("{"):]
    i, j = s.find("{"), s.rfind("}")
    if i < 0 or j < i:
        return None
    try:
        v = json.loads(s[i:j + 1])
    except ValueError:
        return None
    return v if isinstance(v, dict) else None


def stages(fx, discovery, model):
    """Per-file stage table. Absence of a marker is unknown, never 'not included'."""
    loaded = {l["path"] for l in discovery["loads"]}
    answer = parse_answer((model or {}).get("result", {}) and model["result"].get("text")) if model else None
    echoed = set((answer or {}).get("markers") or []) if answer else set()
    via_tool = set((model or {}).get("toolResultMarkers") or [])
    rows = []
    for f in fx.files:
        marks = f.get("markers") or ([f["marker"]] if f.get("marker") else [])
        row = {"path": f["path"], "role": f["role"],
               "written": "yes" if discovery["digestsUnchanged"] else "changed",
               "discovered": "yes" if f["path"] in loaded else "no host event",
               "expectDiscovered": f["expectDiscovered"]}
        if model is None or not marks:
            row["included"] = "not run" if model is None else "no marker"
        else:
            hit = [m for m in marks if m in echoed or m in via_tool]
            row["included"] = ("yes" if len(hit) == len(marks)
                               else f"partial {len(hit)}/{len(marks)}" if hit else "unknown")
            if f.get("markers"):
                row["markersEchoed"] = [m in echoed for m in marks]
        rows.append(row)
    return rows


def checks(fx, discovery, discovery2, model):
    runs = [r for r in (discovery, discovery2, model) if r is not None]
    out = []

    def check(name, ok, detail=""):
        out.append({"name": name, "pass": bool(ok), "detail": detail})

    r = discovery.get("result") or {}
    blocked = any(n.get("outcome") == "blocked_by_hook" for n in discovery["notices"])
    check("discovery run made no model request",
          discovery["promptHookFired"] and blocked and r.get("costUsd") in (0, 0.0)
          and r.get("inputTokens", 0) + r.get("outputTokens", 0) == 0,
          f"cost={r.get('costUsd')}")
    # Hook events arrive in varying order, so compare the set of loads.
    key = lambda l: (l["path"], l["memoryType"], l["loadReason"], l["parent"] or "")
    check("fixture files unchanged by every run", all(r["digestsUnchanged"] for r in runs),
          f"{sum(not r['digestsUnchanged'] for r in runs)} of {len(runs)} runs changed a file")
    check("discovery repeatable (same set of loads)",
          sorted(map(key, discovery["loads"])) == sorted(map(key, discovery2["loads"])))
    check("no memory loaded from outside the fixture", not discovery["outsideFixtureLoads"],
          json.dumps(discovery["outsideFixtureLoads"]))
    loaded = {l["path"] for l in discovery["loads"]}
    for f in fx.files:
        if f["expectDiscovered"] is True:
            check(f"discovered {f['path']}", f["path"] in loaded)
        elif f["expectDiscovered"] is False:
            check(f"not discovered {f['path']}", f["path"] not in loaded)
    if fx.packet_source:
        ps = fx.packet_source
        check("stale packet detectable by binding",
              ps["deliveredBinding"] and ps["currentBinding"]
              and ps["deliveredBinding"] != ps["currentBinding"])
    if model is not None:
        mr = model.get("result") or {}
        ans = parse_answer(mr.get("text"))
        check("model run completed", mr.get("subtype") == "success" and not mr.get("isError"))
        check("model reply parsed", ans is not None)
        if fx.expected_answer is not None and ans is not None:
            check("applied: expected answer", str(ans.get("answer")) == fx.expected_answer,
                  f"answer={ans.get('answer')!r}")
        if fx.name == "control" and ans is not None:
            check("control: no marker or answer invented",
                  not ans.get("markers") and ans.get("answer") in (None, "null"))
        if fx.mcp_config is not None:
            check("recall tool called", "mcp__cortex__cortex_recall" in model["toolUses"])
    return out


def run_case(claude, fx, opts, model_run):
    d1 = run_host(claude, fx, False, opts)
    d2 = run_host(claude, fx, False, opts)
    model = run_host(claude, fx, True, opts) if model_run else None
    result = {"case": fx.name, "cwd": fx.rel(str(fx.cwd)) or ".", "notes": fx.notes,
              "question": fx.question, "expectedAnswer": fx.expected_answer,
              "answerSources": fx.answer_sources,
              "files": [{"path": f["path"], "role": f["role"],
                         "bytes": (fx.root / f["path"]).stat().st_size,
                         "sha256": sha256(fx.root / f["path"])} for f in fx.files],
              "discovery": d1, "model": model,
              "stages": stages(fx, d1, model),
              "checks": checks(fx, d1, d2, model)}
    if fx.packet_source:
        result["packetBindings"] = fx.packet_source
    if model and model.get("result"):
        ans = parse_answer(model["result"].get("text"))
        result["answer"] = ans
        if ans and ans.get("answer") in fx.answer_sources:
            result["answerFrom"] = fx.answer_sources[ans.get("answer")]
    return result


def host_version(claude):
    out = subprocess.run([claude, "--version"], capture_output=True, text=True, timeout=30)
    return out.stdout.strip()


CASES = ["control", "normal", "shadowed", "shadowed-excluded", "import-depth", "oversized",
         "stale", "recall-mcp"]
MODEL_CASES = ["control", "normal", "shadowed", "oversized", "stale", "recall-mcp"]


def build(name, base, lt, lt_env, opts):
    if name == "control":
        return case_control(base, lt, lt_env)
    if name == "normal":
        return case_normal(base, lt, lt_env)
    if name == "shadowed":
        return case_shadowed(base, lt, lt_env)
    if name == "shadowed-excluded":
        return case_shadowed(base, lt, lt_env, excludes=True)
    if name == "import-depth":
        return case_import_depth(base, lt, lt_env)
    if name == "oversized":
        return case_oversized(base, lt, lt_env, opts.oversized_bytes)
    if name == "stale":
        return case_stale(base, lt, lt_env)
    if name == "recall-mcp":
        return case_recall(base, lt, lt_env)
    raise Refusal(f"unknown case {name}")


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--claude", default="claude")
    ap.add_argument("--looptender", required=True, help="looptender binary built from the source under test")
    ap.add_argument("--source-rev", default="", help="git revision the looptender binary was built from")
    ap.add_argument("--out", required=True, help="directory for results.json")
    ap.add_argument("--case", action="append", choices=CASES)
    ap.add_argument("--model-sessions", action="store_true",
                    help="also run one model session for each model case (costs usage)")
    ap.add_argument("--max-model-sessions", type=int, default=6)
    ap.add_argument("--model", default="claude-opus-5-5")
    ap.add_argument("--effort", default="medium")
    ap.add_argument("--budget-usd", type=float, default=1.0, help="per-session --max-budget-usd")
    ap.add_argument("--discovery-budget-usd", type=float, default=0.05,
                    help="--max-budget-usd for discovery runs, which should send no request")
    ap.add_argument("--oversized-bytes", type=int, default=160_000)
    ap.add_argument("--timeout", type=int, default=300)
    opts = ap.parse_args(argv)

    cases = opts.case or CASES
    planned = [c for c in cases if c in MODEL_CASES] if opts.model_sessions else []
    if len(planned) > opts.max_model_sessions:
        raise SystemExit(f"refused: {len(planned)} model sessions planned, cap {opts.max_model_sessions}")
    claude = shutil.which(opts.claude) or opts.claude
    lt = os.path.realpath(opts.looptender)
    base = Path(os.path.realpath(tempfile.mkdtemp(prefix="cxt3-")))
    try:
        found = contamination(base)
        if found:
            raise SystemExit(f"refused: an ancestor of the fixture holds {sorted(set(found))}")
        home = base / "_home"
        home.mkdir()
        lt_env = isolated_env(home)
        results = {"resultVersion": RESULT_VERSION, "host": "claude-code",
                   "hostVersion": host_version(claude), "sourceRev": opts.source_rev,
                   "settingSources": "project,local",
                   "model": opts.model if planned else None,
                   "effort": opts.effort if planned else None,
                   "modelSessionsPlanned": len(planned), "cases": []}
        for name in cases:
            fx = build(name, base, lt, lt_env, opts)
            results["cases"].append(run_case(claude, fx, opts, name in planned))
        spent = [c["model"]["result"] for c in results["cases"]
                 if c.get("model") and c["model"].get("result")]
        base_in = None
        for c in results["cases"]:
            res = (c.get("model") or {}).get("result")
            if res:
                c["requestInputTokens"] = (res["inputTokens"] + res["cacheCreationTokens"]
                                           + res["cacheReadTokens"])
                if c["case"] == "control":
                    base_in = c["requestInputTokens"]
        for c in results["cases"]:
            if base_in is not None and "requestInputTokens" in c and c["case"] != "control":
                c["inputTokensOverControl"] = c["requestInputTokens"] - base_in
        results["modelSessionsRun"] = len(spent)
        results["totalCostUsd"] = round(sum(r.get("costUsd") or 0 for r in spent), 6)
        results["totalInputTokens"] = sum(r["inputTokens"] + r["cacheCreationTokens"]
                                          + r["cacheReadTokens"] for r in spent)
        results["totalOutputTokens"] = sum(r["outputTokens"] for r in spent)
        failed = [(c["case"], k["name"]) for c in results["cases"] for k in c["checks"] if not k["pass"]]
        results["failedChecks"] = [f"{a}: {b}" for a, b in failed]
        out = Path(opts.out)
        out.mkdir(parents=True, exist_ok=True)
        (out / "results.json").write_text(json.dumps(results, indent=2) + "\n", encoding="utf-8")
        print(json.dumps({"cases": len(results["cases"]), "failedChecks": results["failedChecks"],
                          "modelSessionsRun": results["modelSessionsRun"],
                          "totalCostUsd": results["totalCostUsd"]}))
        return 1 if failed else 0
    finally:
        shutil.rmtree(base, ignore_errors=True)


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Refusal as e:
        print(f"refused: {e}", file=sys.stderr)
        sys.exit(2)
