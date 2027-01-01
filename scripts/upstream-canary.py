#!/usr/bin/env python3
import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TESTED_VERSIONS_PATH = ROOT / "internal/adapter/capability/tested_versions.go"

CANARY_MARKER = "<!-- looptender-upstream-canary:v1 -->"
FINGERPRINT_PREFIX = "<!-- looptender-upstream-canary-fingerprint:"
FINGERPRINT_SUFFIX = " -->"
ISSUE_TITLE = "Upstream CLI & ACP canary drift detected"
ISSUE_LABEL = "upstream-canary"

NPM_PACKAGES = {
    "claude": "@anthropic-ai/claude-code",
    "codex": "@openai/codex",
}

SESSIONPIPE_ADAPTER = "sessionpipe"
SESSIONPIPE_PACKAGE = "sessionpipe"
SESSIONPIPE_TESTS_PACKAGE = "internal/adapter/sessionpipe"
SESSIONPIPE_TESTS_PATTERN = "^TestRealProgram"
SESSIONPIPE_PROGRAM_ENV = "LOOPTENDER_SESSIONPIPE_PROGRAM"
SESSIONPIPE_REQUIRED_ENV = "LOOPTENDER_SESSIONPIPE_PROGRAM_REQUIRED"
SESSIONPIPE_SERVICE_ENV = "LOOPTENDER_SESSIONPIPE_PROGRAM_SERVICE"

ACP_SCHEMA_URL = (
    "https://raw.githubusercontent.com/agentclientprotocol/registry/main/agent.schema.json"
)

EXPECTED_DISTRIBUTION_KINDS = ("binary", "npx", "uvx")
EXPECTED_BINARY_TARGETS = (
    "darwin-aarch64",
    "darwin-x86_64",
    "linux-x86_64",
    "linux-aarch64",
    "linux-x86_64-musl",
    "linux-aarch64-musl",
    "windows-x86_64",
    "windows-aarch64",
)
EXPECTED_BINARY_FIELDS = ("archive", "cmd", "args", "env", "sha256", "size")
EXPECTED_PACKAGE_FIELDS = ("package", "args", "env")
EXPECTED_ENTRY_REQUIRED = ("id", "name", "version", "distribution")

CLAUDE_HELP_REQUIRED_FLAGS = (
    "-p",
    "--output-format",
    "--resume",
    "--model",
    "--effort",
    "--permission-mode",
    "--max-budget-usd",
    "--no-session-persistence",
    "--strict-mcp-config",
    "--tools",
    "--max-turns",
)
CLAUDE_PARSER_ARGUMENTS = {
    "--output-format": "--output-format=json",
    "--resume": "--resume=00000000-0000-4000-8000-000000000000",
    "--model": "--model=example-model",
    "--effort": "--effort=medium",
    "--permission-mode": "--permission-mode=default",
    "--max-budget-usd": "--max-budget-usd=1",
    "--no-session-persistence": "--no-session-persistence",
    "--strict-mcp-config": "--strict-mcp-config",
    "--tools": "--tools=",
    "--max-turns": "--max-turns=1",
}
CLAUDE_MADE_UP_FLAG = "--looptender-made-up-flag"
CLAUDE_STATUS_ARGS = ("auth", "status", "--json")
CLOSED_LOOPBACK_URL = "http://127.0.0.1:9"
FLAG_ACCEPTED = "accepted"
FLAG_REFUSED = "refused"
FLAG_UNDETERMINED = "undetermined"
CODEX_HELP_REQUIRED_TOKENS = ("exec", "login")
CODEX_EXEC_HELP_REQUIRED_FLAGS = ("resume", "--json")
CODEX_LOGIN_STATUS_REQUIRED_TOKENS = ("status",)

STRIPPED_ENV_KEYS = {
    "ANTHROPIC_API_KEY",
    "ANTHROPIC_AUTH_TOKEN",
    "ANTHROPIC_BASE_URL",
    "CLAUDE_CODE_OAUTH_TOKEN",
    "CLAUDE_CODE_USE_BEDROCK",
    "CLAUDE_CODE_USE_VERTEX",
    "CLAUDE_CODE_USE_FOUNDRY",
    "OPENAI_API_KEY",
    "OPENAI_BASE_URL",
    "OPENAI_ORG_ID",
    "OPENAI_ORGANIZATION",
    "CODEX_API_KEY",
    "GH_TOKEN",
    "GITHUB_TOKEN",
}


def sanitize_env(base_env=None):
    src = os.environ if base_env is None else base_env
    out = {}
    for k, v in src.items():
        if k in STRIPPED_ENV_KEYS:
            continue
        upper = k.upper()
        if upper.endswith("_API_KEY") or upper.endswith("_AUTH_TOKEN") or upper.endswith("_SECRET"):
            continue
        out[k] = v
    return out


def http_get_json(url, timeout=15, headers=None, opener=None):
    req_headers = {
        "Accept": "application/json",
        "User-Agent": "looptender-upstream-canary/1",
    }
    if headers:
        req_headers.update(headers)
    req = urllib.request.Request(url, headers=req_headers, method="GET")
    open_fn = urllib.request.urlopen if opener is None else opener
    with open_fn(req, timeout=timeout) as resp:
        status = getattr(resp, "status", 200)
        raw = resp.read()
    data = json.loads(raw.decode("utf-8"))
    return status, data


def http_request_json(method, url, token, payload=None, timeout=15, opener=None):
    headers = {
        "Accept": "application/vnd.github+json",
        "User-Agent": "looptender-upstream-canary/1",
        "X-GitHub-Api-Version": "2022-11-28",
    }
    if token:
        headers["Authorization"] = f"Bearer {token}"
    body = None
    if payload is not None:
        body = json.dumps(payload).encode("utf-8")
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=body, headers=headers, method=method)
    open_fn = urllib.request.urlopen if opener is None else opener
    with open_fn(req, timeout=timeout) as resp:
        status = getattr(resp, "status", 200)
        raw = resp.read()
    if not raw:
        return status, None
    return status, json.loads(raw.decode("utf-8"))


def parse_tested_versions_go(source_text):
    m = re.search(
        r"var\s+AdapterTestedVersions\s*=\s*\[\]TestedVersions\s*\{",
        source_text,
    )
    if not m:
        raise ValueError("AdapterTestedVersions slice not found")
    pos = m.end()
    depth = 1
    end_pos = -1
    in_str = False
    while pos < len(source_text) and depth > 0:
        ch = source_text[pos]
        if in_str:
            if ch == "\\" and pos + 1 < len(source_text):
                pos += 2
                continue
            if ch == '"':
                in_str = False
        else:
            if ch == '"':
                in_str = True
            elif ch == "{":
                depth += 1
            elif ch == "}":
                depth -= 1
                if depth == 0:
                    end_pos = pos
                    break
        pos += 1
    if end_pos < 0:
        raise ValueError("unterminated AdapterTestedVersions slice")
    block = source_text[m.end():end_pos]

    entry_bodies = []
    i = 0
    while i < len(block):
        if block[i] == "{":
            start = i + 1
            d = 1
            i += 1
            in_q = False
            while i < len(block) and d > 0:
                c = block[i]
                if in_q:
                    if c == "\\" and i + 1 < len(block):
                        i += 2
                        continue
                    if c == '"':
                        in_q = False
                else:
                    if c == '"':
                        in_q = True
                    elif c == "{":
                        d += 1
                    elif c == "}":
                        d -= 1
                i += 1
            if d == 0:
                entry_bodies.append(block[start:i - 1])
        else:
            i += 1

    entries = {}
    for body in entry_bodies:
        adapter_m = re.search(r'Adapter:\s*"([^"]+)"', body)
        if not adapter_m:
            continue
        adapter = adapter_m.group(1)
        exact_m = re.search(r"Exact:\s*\[\]string\{([^}]*)\}", body)
        exact = re.findall(r'"([^"]+)"', exact_m.group(1)) if exact_m else []
        min_m = re.search(r'MinVersion:\s*"([^"]+)"', body)
        min_version = min_m.group(1) if min_m else ""
        inspected_m = re.search(r"Inspected:\s*\[\]string\{([^}]*)\}", body)
        inspected = re.findall(r'"([^"]+)"', inspected_m.group(1)) if inspected_m else []
        unpinned = bool(re.search(r"Unpinned:\s*true\b", body))
        entries[adapter] = {
            "adapter": adapter,
            "exact": exact,
            "minVersion": min_version,
            "inspected": inspected,
            "unpinned": unpinned,
        }
    return entries


def load_tested_versions(path=TESTED_VERSIONS_PATH):
    return parse_tested_versions_go(Path(path).read_text(encoding="utf-8"))


def version_numbers(version):
    if not re.fullmatch(r"\d+\.\d+\.\d+", version):
        return None
    return tuple(int(part) for part in version.split("."))


def newest_recorded(exact):
    return max((v for v in exact if version_numbers(v)), key=version_numbers, default="")


def newer_than_recorded(latest, exact):
    newest = newest_recorded(exact)
    return bool(newest and version_numbers(latest) and version_numbers(latest) > version_numbers(newest))


def evaluate_npm_versions(tested_versions, fetched_versions, errors=None):
    errors = errors or {}
    items = {}
    drift_reasons = []
    unavailable_reasons = []
    newer_notes = []

    for adapter, pkg in sorted(NPM_PACKAGES.items()):
        rec = tested_versions.get(adapter)
        if adapter in errors:
            err_msg = errors[adapter]
            items[adapter] = {
                "package": pkg,
                "status": "unavailable",
                "error": err_msg,
            }
            unavailable_reasons.append(f"{pkg}: {err_msg}")
            continue

        latest = str(fetched_versions.get(adapter, "")).strip()
        if not latest:
            items[adapter] = {
                "package": pkg,
                "status": "unavailable",
                "error": "missing version in npm registry response",
            }
            unavailable_reasons.append(f"{pkg}: missing version in npm registry response")
            continue

        if rec is None:
            items[adapter] = {
                "package": pkg,
                "latest": latest,
                "status": "drift",
                "detail": f"adapter {adapter} missing from tested_versions.go",
            }
            drift_reasons.append(f"{adapter}: missing from tested_versions.go (npm latest {latest})")
            continue

        if rec.get("unpinned"):
            items[adapter] = {
                "package": pkg,
                "latest": latest,
                "unpinned": True,
                "status": "ok",
                "detail": f"unpinned upstream package (informational latest: {latest})",
            }
            continue

        exact = list(rec.get("exact") or [])
        if exact:
            if latest in exact:
                items[adapter] = {
                    "package": pkg,
                    "latest": latest,
                    "recorded": exact,
                    "status": "ok",
                    "detail": f"latest {latest} is in recorded tested versions",
                }
            elif newer_than_recorded(latest, exact):
                detail = f"newer than recorded, not tested (newest recorded: {newest_recorded(exact)})"
                items[adapter] = {
                    "package": pkg,
                    "latest": latest,
                    "recorded": exact,
                    "status": "newer",
                    "detail": f"latest {latest} is {detail}",
                }
                newer_notes.append(f"{pkg} {latest} is {detail}")
            else:
                detail = (
                    f"not a recorded {adapter} tested version ({', '.join(exact)})"
                    " and not newer than all of them"
                )
                items[adapter] = {
                    "package": pkg,
                    "latest": latest,
                    "recorded": exact,
                    "status": "drift",
                    "detail": f"latest {latest} is {detail}",
                }
                drift_reasons.append(f"{pkg} latest is {latest}, {detail}")
        else:
            items[adapter] = {
                "package": pkg,
                "latest": latest,
                "status": "ok",
                "detail": f"no exact pin configured (latest: {latest})",
            }

    if drift_reasons:
        status = "drift"
    elif unavailable_reasons:
        status = "unavailable"
    elif newer_notes:
        status = "newer"
    else:
        status = "ok"

    return {
        "name": "npm_versions",
        "status": status,
        "items": items,
        "newerNotes": newer_notes,
        "driftReasons": drift_reasons,
        "unavailableReasons": unavailable_reasons,
    }


def check_npm_versions(tested_versions_path=TESTED_VERSIONS_PATH, timeout=15, opener=None):
    try:
        tested = load_tested_versions(tested_versions_path)
    except Exception as exc:
        return {
            "name": "npm_versions",
            "status": "unavailable",
            "items": {},
            "driftReasons": [],
            "unavailableReasons": [f"failed to parse tested_versions.go: {exc}"],
        }

    fetched = {}
    errors = {}
    for adapter, pkg in sorted(NPM_PACKAGES.items()):
        url = f"https://registry.npmjs.org/{pkg}/latest"
        try:
            _, data = http_get_json(url, timeout=timeout, opener=opener)
            version = data.get("version") if isinstance(data, dict) else ""
            fetched[adapter] = str(version or "").strip()
        except Exception as exc:
            errors[adapter] = f"fetch failed: {exc}"
    return evaluate_npm_versions(tested, fetched, errors)


def contains_flag_token(help_text, token):
    escaped = re.escape(token)
    pattern = rf"(?<![A-Za-z0-9_-]){escaped}(?![A-Za-z0-9_-])"
    return re.search(pattern, help_text) is not None


def run_bounded_cmd(argv, timeout=15, env=None, cwd=None):
    try:
        proc = subprocess.run(
            argv,
            cwd=None if cwd is None else str(cwd),
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            timeout=timeout,
            env=sanitize_env() if env is None else env,
            stdin=subprocess.DEVNULL,
        )
        return {
            "returncode": proc.returncode,
            "stdout": proc.stdout,
            "stderr": proc.stderr,
        }
    except FileNotFoundError:
        return {"unavailable": f"executable not found: {argv[0]}"}
    except subprocess.TimeoutExpired:
        return {"unavailable": f"command timed out after {timeout}s"}
    except OSError as exc:
        return {"unavailable": str(exc)}


def missing_tokens(entry, required_tokens):
    combined = (entry.get("stdout") or "") + "\n" + (entry.get("stderr") or "")
    return [tok for tok in required_tokens if not contains_flag_token(combined, tok)]


def reports_login_state(entry):
    if entry.get("unavailable"):
        return False
    try:
        answer = json.loads(entry.get("stdout") or "")
    except ValueError:
        return False
    return isinstance(answer, dict) and isinstance(answer.get("loggedIn"), bool)


def stopped_without_output(entry):
    return (
        not entry.get("unavailable")
        and entry.get("returncode", 0) > 0
        and not (entry.get("stdout") or "").strip()
    )


def controls_hold(plain, made_up):
    return reports_login_state(plain) and stopped_without_output(made_up)


def judge_flag(plain, made_up, candidate):
    if reports_login_state(candidate) and candidate.get("returncode") == plain.get("returncode"):
        return FLAG_ACCEPTED
    if stopped_without_output(candidate) and candidate.get("returncode") == made_up.get("returncode"):
        return FLAG_REFUSED
    return FLAG_UNDETERMINED


def check_claude_flags(claude_bin, flags, timeout=15, runner=run_bounded_cmd):
    verdicts = {flag: FLAG_UNDETERMINED for flag in flags}
    checkable = [flag for flag in flags if flag in CLAUDE_PARSER_ARGUMENTS]
    if not checkable:
        return verdicts
    with tempfile.TemporaryDirectory(prefix="upstream-canary-", ignore_cleanup_errors=True) as scratch:
        env = {
            "PATH": os.environ.get("PATH", os.defpath),
            "HOME": scratch,
            "TMPDIR": scratch,
            "CLAUDE_CONFIG_DIR": scratch,
            "ANTHROPIC_BASE_URL": CLOSED_LOOPBACK_URL,
            "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
            "DISABLE_AUTOUPDATER": "1",
        }

        def ask(*argument):
            return runner(
                [claude_bin, *argument, *CLAUDE_STATUS_ARGS], timeout=timeout, env=env, cwd=scratch
            )

        plain = ask()
        for flag in checkable:
            argument = CLAUDE_PARSER_ARGUMENTS[flag]
            made_up = ask(CLAUDE_MADE_UP_FLAG + argument[len(flag):])
            if controls_hold(plain, made_up):
                verdicts[flag] = judge_flag(plain, made_up, ask(argument))
    return verdicts


def evaluate_cli_help(outputs):
    drift_reasons = []
    unavailable_reasons = []
    details = {}

    claude_ver = outputs.get("claude_version")
    claude_help = outputs.get("claude_help")
    claude_auth_help = outputs.get("claude_auth_status_help")
    codex_ver = outputs.get("codex_version")
    codex_help = outputs.get("codex_help")
    codex_exec_help = outputs.get("codex_exec_help")
    codex_login_help = outputs.get("codex_login_status_help")

    def inspect_output(key, entry, binary_label, subcmd_label, required_tokens, binary_ran, flag_checks=None):
        if entry is None:
            unavailable_reasons.append(f"{binary_label} {subcmd_label}: not executed")
            return None
        if entry.get("unavailable"):
            unavailable_reasons.append(f"{binary_label} {subcmd_label}: {entry['unavailable']}")
            return None
        rc = entry.get("returncode", -1)
        combined = (entry.get("stdout") or "") + "\n" + (entry.get("stderr") or "")
        if rc != 0:
            if binary_ran:
                drift_reasons.append(
                    f"{binary_label} {subcmd_label} exited with code {rc}"
                )
            else:
                unavailable_reasons.append(
                    f"{binary_label} {subcmd_label} failed to run (exit {rc})"
                )
            return combined
        missing = missing_tokens(entry, required_tokens)
        details[key] = {
            "returncode": rc,
            "missing": missing,
        }
        if flag_checks is None:
            if missing:
                drift_reasons.append(
                    f"{binary_label} {subcmd_label} missing required flags/tokens: {', '.join(missing)}"
                )
            return combined
        by_verdict = {FLAG_ACCEPTED: [], FLAG_REFUSED: [], FLAG_UNDETERMINED: []}
        for flag in missing:
            by_verdict[flag_checks.get(flag, FLAG_UNDETERMINED)].append(flag)
        details[key]["acceptedButNotListed"] = by_verdict[FLAG_ACCEPTED]
        details[key]["refused"] = by_verdict[FLAG_REFUSED]
        details[key]["undetermined"] = by_verdict[FLAG_UNDETERMINED]
        if by_verdict[FLAG_REFUSED]:
            drift_reasons.append(
                f"{binary_label} refuses required flags: {', '.join(by_verdict[FLAG_REFUSED])}"
            )
        if by_verdict[FLAG_UNDETERMINED]:
            drift_reasons.append(
                f"{binary_label} {subcmd_label} missing required flags, and whether the program"
                f" accepts them could not be determined: {', '.join(by_verdict[FLAG_UNDETERMINED])}"
            )
        return combined

    claude_ran = bool(claude_ver and not claude_ver.get("unavailable") and claude_ver.get("returncode") == 0)
    if claude_ver is None or claude_ver.get("unavailable"):
        reason = claude_ver.get("unavailable") if claude_ver else "not executed"
        unavailable_reasons.append(f"claude --version: {reason}")
    elif claude_ver.get("returncode") != 0:
        unavailable_reasons.append(f"claude --version exited {claude_ver.get('returncode')}")
    else:
        details["claudeVersion"] = (claude_ver.get("stdout") or "").strip().splitlines()[0] if (claude_ver.get("stdout") or "").strip() else ""

    claude_help_text = inspect_output(
        "claudeHelp", claude_help, "claude", "--help", CLAUDE_HELP_REQUIRED_FLAGS, claude_ran,
        flag_checks=outputs.get("claude_flag_checks") or {},
    )
    if claude_help_text is not None:
        details["claudeBareFlagPresent"] = contains_flag_token(claude_help_text, "--bare")
    inspect_output(
        "claudeAuthStatusHelp", claude_auth_help, "claude", "auth status --help", ("status",), claude_ran
    )

    codex_ran = bool(codex_ver and not codex_ver.get("unavailable") and codex_ver.get("returncode") == 0)
    if codex_ver is None or codex_ver.get("unavailable"):
        reason = codex_ver.get("unavailable") if codex_ver else "not executed"
        unavailable_reasons.append(f"codex --version: {reason}")
    elif codex_ver.get("returncode") != 0:
        unavailable_reasons.append(f"codex --version exited {codex_ver.get('returncode')}")
    else:
        details["codexVersion"] = (codex_ver.get("stdout") or "").strip().splitlines()[0] if (codex_ver.get("stdout") or "").strip() else ""

    inspect_output(
        "codexHelp", codex_help, "codex", "--help", CODEX_HELP_REQUIRED_TOKENS, codex_ran
    )
    inspect_output(
        "codexExecHelp", codex_exec_help, "codex", "exec --help", CODEX_EXEC_HELP_REQUIRED_FLAGS, codex_ran
    )
    inspect_output(
        "codexLoginStatusHelp", codex_login_help, "codex", "login status --help", CODEX_LOGIN_STATUS_REQUIRED_TOKENS, codex_ran
    )

    if drift_reasons:
        status = "drift"
    elif unavailable_reasons:
        status = "unavailable"
    else:
        status = "ok"

    return {
        "name": "cli_help_flags",
        "status": status,
        "details": details,
        "driftReasons": drift_reasons,
        "unavailableReasons": unavailable_reasons,
    }


def resolve_cli_binary(explicit_path, cli_prefix, default_name):
    if explicit_path:
        return explicit_path
    if cli_prefix:
        candidate = Path(cli_prefix) / "node_modules" / ".bin" / default_name
        if candidate.exists():
            return str(candidate)
    found = shutil.which(default_name)
    return found or default_name


def check_cli_help(claude_bin="", codex_bin="", cli_prefix="", timeout=15, runner=run_bounded_cmd):
    c_bin = resolve_cli_binary(claude_bin, cli_prefix, "claude")
    if os.path.dirname(c_bin):
        c_bin = os.path.abspath(c_bin)
    x_bin = resolve_cli_binary(codex_bin, cli_prefix, "codex")
    outputs = {
        "claude_version": runner([c_bin, "--version"], timeout=timeout),
        "claude_help": runner([c_bin, "--help"], timeout=timeout),
        "claude_auth_status_help": runner([c_bin, "auth", "status", "--help"], timeout=timeout),
        "codex_version": runner([x_bin, "--version"], timeout=timeout),
        "codex_help": runner([x_bin, "--help"], timeout=timeout),
        "codex_exec_help": runner([x_bin, "exec", "--help"], timeout=timeout),
        "codex_login_status_help": runner([x_bin, "login", "status", "--help"], timeout=timeout),
    }
    claude_help = outputs["claude_help"]
    if claude_help.get("returncode") == 0:
        missing = missing_tokens(claude_help, CLAUDE_HELP_REQUIRED_FLAGS)
        outputs["claude_flag_checks"] = check_claude_flags(c_bin, missing, timeout=timeout, runner=runner)
    return evaluate_cli_help(outputs)


def resolve_schema_ref(root_schema, node, seen=None):
    if seen is None:
        seen = set()
    while isinstance(node, dict) and "$ref" in node:
        ref = node["$ref"]
        if not isinstance(ref, str) or not ref.startswith("#/") or ref in seen:
            break
        seen.add(ref)
        target = root_schema
        for part in ref[2:].split("/"):
            part = part.replace("~1", "/").replace("~0", "~")
            if isinstance(target, dict) and part in target:
                target = target[part]
            else:
                target = None
                break
        if isinstance(target, dict):
            node = target
        else:
            break
    return node if isinstance(node, dict) else {}


def collect_object_properties(root_schema, node):
    resolved = resolve_schema_ref(root_schema, node)
    props = {}
    if isinstance(resolved.get("properties"), dict):
        props.update(resolved["properties"])
    for key in ("allOf", "anyOf", "oneOf"):
        branches = resolved.get(key)
        if isinstance(branches, list):
            for branch in branches:
                b_res = resolve_schema_ref(root_schema, branch)
                if isinstance(b_res.get("properties"), dict):
                    props.update(b_res["properties"])
    return props


def extract_binary_target_keys(root_schema, binary_node):
    resolved = resolve_schema_ref(root_schema, binary_node)
    keys = set()
    if isinstance(resolved.get("properties"), dict):
        keys.update(resolved["properties"].keys())
    prop_names = resolve_schema_ref(root_schema, resolved.get("propertyNames") or {})
    if isinstance(prop_names.get("enum"), list):
        keys.update(str(v) for v in prop_names["enum"])
    return keys


def evaluate_acp_schema(schema):
    if not isinstance(schema, dict):
        return {
            "name": "acp_registry_schema",
            "status": "unavailable",
            "details": {},
            "driftReasons": [],
            "unavailableReasons": ["schema payload is not a JSON object"],
        }

    drift_reasons = []
    top_props = collect_object_properties(schema, schema)
    missing_top = [k for k in EXPECTED_ENTRY_REQUIRED if k not in top_props]
    if missing_top:
        drift_reasons.append(f"agent schema missing expected top-level properties: {', '.join(missing_top)}")

    dist_node = top_props.get("distribution")
    dist_props = collect_object_properties(schema, dist_node) if dist_node else {}
    dist_keys = set(dist_props.keys())
    missing_dist = [k for k in EXPECTED_DISTRIBUTION_KINDS if k not in dist_keys]
    extra_dist = sorted(dist_keys - set(EXPECTED_DISTRIBUTION_KINDS))
    if missing_dist:
        drift_reasons.append(f"distribution missing expected kinds: {', '.join(missing_dist)}")
    if extra_dist:
        drift_reasons.append(f"distribution added unsupported kinds: {', '.join(extra_dist)}")

    binary_targets = set()
    binary_entry_props = set()
    if "binary" in dist_props:
        bin_node = resolve_schema_ref(schema, dist_props["binary"])
        binary_targets = extract_binary_target_keys(schema, bin_node)
        if binary_targets:
            missing_targets = [t for t in EXPECTED_BINARY_TARGETS if t not in binary_targets]
            extra_targets = sorted(binary_targets - set(EXPECTED_BINARY_TARGETS))
            if missing_targets:
                drift_reasons.append(f"binary targets removed expected platforms: {', '.join(missing_targets)}")
            if extra_targets:
                drift_reasons.append(f"binary targets added unsupported platforms: {', '.join(extra_targets)}")
        else:
            drift_reasons.append("binary distribution schema defines no explicit platform target keys")

        sample_target_node = None
        if isinstance(bin_node.get("properties"), dict) and bin_node["properties"]:
            sample_target_node = next(iter(bin_node["properties"].values()))
        elif isinstance(bin_node.get("additionalProperties"), dict):
            sample_target_node = bin_node["additionalProperties"]
        if sample_target_node is not None:
            t_props = collect_object_properties(schema, sample_target_node)
            binary_entry_props = set(t_props.keys())
            if "cmd" not in binary_entry_props:
                drift_reasons.append("binary target schema missing required property: cmd")
            extra_bin_fields = sorted(binary_entry_props - set(EXPECTED_BINARY_FIELDS))
            if extra_bin_fields:
                drift_reasons.append(f"binary target schema added unrecognized fields: {', '.join(extra_bin_fields)}")

    for pkg_kind in ("npx", "uvx"):
        if pkg_kind in dist_props:
            p_props = set(collect_object_properties(schema, dist_props[pkg_kind]).keys())
            if "package" not in p_props:
                drift_reasons.append(f"{pkg_kind} target schema missing required property: package")
            extra_pkg_fields = sorted(p_props - set(EXPECTED_PACKAGE_FIELDS))
            if extra_pkg_fields:
                drift_reasons.append(f"{pkg_kind} target schema added unrecognized fields: {', '.join(extra_pkg_fields)}")

    preview_present = "preview" in top_props
    if preview_present:
        preview_props = set(collect_object_properties(schema, top_props["preview"]).keys())
        missing_preview = [k for k in ("version", "distribution") if k not in preview_props]
        if missing_preview:
            drift_reasons.append(f"preview schema missing expected properties: {', '.join(missing_preview)}")

    status = "drift" if drift_reasons else "ok"
    return {
        "name": "acp_registry_schema",
        "status": status,
        "details": {
            "distributionKinds": sorted(dist_keys),
            "binaryTargets": sorted(binary_targets),
            "binaryFields": sorted(binary_entry_props),
            "previewPresent": preview_present,
        },
        "driftReasons": drift_reasons,
        "unavailableReasons": [],
    }


def check_acp_schema(url=ACP_SCHEMA_URL, timeout=15, opener=None):
    try:
        _, schema = http_get_json(url, timeout=timeout, opener=opener)
    except Exception as exc:
        return {
            "name": "acp_registry_schema",
            "status": "unavailable",
            "details": {"url": url},
            "driftReasons": [],
            "unavailableReasons": [f"failed to fetch ACP schema: {exc}"],
        }
    result = evaluate_acp_schema(schema)
    result["details"]["url"] = url
    return result


OFFLINE_CONTRACTS = (
    ("login_status_contracts", "cmd/looptender", "TestDoctor.*Login"),
    ("acp_handshake_contracts", "internal/adapter/conformance", "TestGenericACPRunnerKeepsTheContract"),
)


def check_offline_contracts(timeout=120, build_timeout=300, runner=run_bounded_cmd, cwd=ROOT):
    details = {}
    drift_reasons = []
    unavailable_reasons = []

    def unavailable(label, reason):
        unavailable_reasons.append(f"{label}: {reason}")
        details[label] = {"status": "unavailable", "error": reason}

    def drift(label, reason, **extra):
        drift_reasons.append(f"{label} {reason}")
        details[label] = {"status": "drift", **extra}

    with tempfile.TemporaryDirectory(prefix="upstream-canary-", ignore_cleanup_errors=True) as scratch:
        for label, package, pattern in OFFLINE_CONTRACTS:
            binary = str(Path(scratch) / f"{label}.test")
            started = time.monotonic()
            built = runner(["go", "test", "-c", "-o", binary, f"./{package}"], timeout=build_timeout, cwd=cwd)
            build_seconds = round(time.monotonic() - started, 1)
            if built.get("unavailable"):
                unavailable(label, f"building the tests: {built['unavailable']}")
                continue
            if built["returncode"] != 0:
                drift(label, f"did not build (exit {built['returncode']})", returncode=built["returncode"])
                continue

            started = time.monotonic()
            res = runner(
                [binary, "-test.v", "-test.count=1", "-test.run", pattern],
                timeout=timeout,
                cwd=Path(cwd) / package,
            )
            run_seconds = round(time.monotonic() - started, 1)
            if res.get("unavailable"):
                unavailable(label, res["unavailable"])
            elif res["returncode"] != 0:
                drift(label, f"failed (exit {res['returncode']})", returncode=res["returncode"])
            elif not re.search(r"^--- PASS:\s+", res.get("stdout") or "", re.M):
                drift(label, "matched no tests", returncode=0, matchedTests=False)
            else:
                details[label] = {"status": "ok", "returncode": 0, "matchedTests": True}
            details[label].update(buildSeconds=build_seconds, runSeconds=run_seconds)

    if drift_reasons:
        status = "drift"
    elif unavailable_reasons:
        status = "unavailable"
    else:
        status = "ok"

    return {
        "name": "offline_contracts",
        "status": status,
        "details": details,
        "driftReasons": drift_reasons,
        "unavailableReasons": unavailable_reasons,
    }


def fetch_npm_latest(package, timeout=15, opener=None):
    _, data = http_get_json(f"https://registry.npmjs.org/{package}/latest", timeout=timeout, opener=opener)
    return str((data.get("version") if isinstance(data, dict) else "") or "").strip()


def check_sessionpipe_program(
    program="",
    cli_prefix="",
    tested_versions_path=TESTED_VERSIONS_PATH,
    timeout=300,
    build_timeout=300,
    http_timeout=15,
    opener=None,
    runner=run_bounded_cmd,
    cwd=ROOT,
):
    details = {"package": SESSIONPIPE_PACKAGE}
    drift_reasons = []
    unavailable_reasons = []
    newer_notes = []

    def result():
        if drift_reasons:
            status = "drift"
        elif unavailable_reasons:
            status = "unavailable"
        elif newer_notes:
            status = "newer"
        else:
            status = "ok"
        return {
            "name": "sessionpipe_program",
            "status": status,
            "details": details,
            "newerNotes": newer_notes,
            "driftReasons": drift_reasons,
            "unavailableReasons": unavailable_reasons,
        }

    try:
        record = load_tested_versions(tested_versions_path).get(SESSIONPIPE_ADAPTER)
    except Exception as exc:
        unavailable_reasons.append(f"failed to parse tested_versions.go: {exc}")
        return result()
    inspected = list((record or {}).get("inspected") or [])
    details["recorded"] = inspected
    newest = newest_recorded(inspected)
    if not newest:
        drift_reasons.append("tested_versions.go records no inspected sessionpipe version")
        return result()

    latest = ""
    try:
        latest = fetch_npm_latest(SESSIONPIPE_PACKAGE, timeout=http_timeout, opener=opener)
        if not latest:
            unavailable_reasons.append(f"{SESSIONPIPE_PACKAGE}: missing version in npm registry response")
    except Exception as exc:
        unavailable_reasons.append(f"{SESSIONPIPE_PACKAGE}: fetch failed: {exc}")
    details["latest"] = latest

    binary = resolve_cli_binary(program, cli_prefix, "sessionpipe")
    if os.path.dirname(binary):
        binary = os.path.abspath(binary)
    passed = False
    with tempfile.TemporaryDirectory(prefix="upstream-canary-", ignore_cleanup_errors=True) as scratch:
        version_env = {
            "PATH": os.environ.get("PATH", ""),
            "HOME": scratch,
            "SESSIONPIPE_NO_UPDATE_CHECK": "1",
        }
        versioned = runner([binary, "--version"], timeout=http_timeout, env=version_env, cwd=scratch)
        if versioned.get("unavailable"):
            unavailable_reasons.append(f"sessionpipe --version: {versioned['unavailable']}")
            return result()
        found = re.search(r"\d+\.\d+\.\d+", versioned.get("stdout") or "")
        if versioned["returncode"] != 0 or not found:
            drift_reasons.append(f"sessionpipe --version printed no version (exit {versioned['returncode']})")
            return result()
        installed = found.group(0)
        details["installed"] = installed

        tests = str(Path(scratch) / "sessionpipe_program.test")
        started = time.monotonic()
        built = runner(["go", "test", "-c", "-o", tests, f"./{SESSIONPIPE_TESTS_PACKAGE}"], timeout=build_timeout, cwd=cwd)
        details["buildSeconds"] = round(time.monotonic() - started, 1)
        if built.get("unavailable"):
            unavailable_reasons.append(f"building the real-program tests: {built['unavailable']}")
        elif built["returncode"] != 0:
            drift_reasons.append(f"the real-program tests did not build (exit {built['returncode']})")
        else:
            env = sanitize_env()
            env[SESSIONPIPE_PROGRAM_ENV] = binary
            env[SESSIONPIPE_REQUIRED_ENV] = "1"
            env[SESSIONPIPE_SERVICE_ENV] = "1"
            started = time.monotonic()
            ran = runner(
                [tests, "-test.v", "-test.count=1", "-test.run", SESSIONPIPE_TESTS_PATTERN],
                timeout=timeout,
                env=env,
                cwd=Path(cwd) / SESSIONPIPE_TESTS_PACKAGE,
            )
            details["runSeconds"] = round(time.monotonic() - started, 1)
            if ran.get("unavailable"):
                unavailable_reasons.append(f"the real-program tests against sessionpipe {installed}: {ran['unavailable']}")
            elif ran["returncode"] != 0:
                failed = re.findall(r"^\s*--- FAIL:\s+(\S+)", ran.get("stdout") or "", re.M)
                details["failedTests"] = failed
                top = [name for name in failed if "/" not in name]
                named = f": {', '.join(top)}" if top else ""
                drift_reasons.append(
                    f"the real-program tests failed against sessionpipe {installed} (exit {ran['returncode']}){named}"
                )
            elif not re.search(r"^--- PASS:\s+", ran.get("stdout") or "", re.M):
                drift_reasons.append(f"the real-program tests matched no test against sessionpipe {installed}")
            else:
                passed = True
    details["testsPassed"] = passed

    if not latest:
        return result()
    if latest in inspected:
        if installed != latest:
            unavailable_reasons.append(f"the real-program tests ran on sessionpipe {installed}, not the published {latest}")
    elif newer_than_recorded(latest, inspected):
        if installed != latest:
            unavailable_reasons.append(f"the real-program tests ran on sessionpipe {installed}, not the published {latest}")
        elif passed:
            newer_notes.append(
                f"sessionpipe {latest} is newer than recorded (newest recorded: {newest});"
                " the real-program tests passed against it; the record is unchanged"
            )
        else:
            newer_notes.append(f"sessionpipe {latest} is newer than recorded (newest recorded: {newest})")
    else:
        drift_reasons.append(
            f"sessionpipe latest is {latest}, not a recorded inspected version ({', '.join(inspected)})"
            " and not newer than all of them"
        )
    return result()


def require_checks_of_newer_version(checks):
    by_name = {c.get("name"): c for c in checks}
    npm = by_name.get("npm_versions") or {}
    claude = (npm.get("items") or {}).get("claude") or {}
    if claude.get("status") != "newer":
        return
    latest = claude["latest"]
    reasons = []
    flags = by_name.get("cli_help_flags")
    if flags is None:
        reasons.append(f"the flags of claude {latest} were not checked")
    elif flags.get("status") == "ok":
        checked = ((flags.get("details") or {}).get("claudeVersion") or "unknown").split(" ")[0]
        if checked != latest:
            reasons.append(f"the flags were checked on claude {checked}, not {latest}")
    if "offline_contracts" not in by_name:
        reasons.append("the offline contracts were not run")
    if reasons:
        npm["unavailableReasons"].extend(reasons)
        if npm["status"] == "newer":
            npm["status"] = "unavailable"


def load_previous_report(path):
    if not path:
        return None
    try:
        report = json.loads(Path(path).read_text(encoding="utf-8"))
    except (OSError, ValueError):
        return None
    if not isinstance(report, dict) or not isinstance(report.get("checks"), list):
        return None
    return report


def mark_unavailable_twice(checks, previous):
    before = {
        c.get("name")
        for c in (previous or {}).get("checks", [])
        if isinstance(c, dict) and c.get("unavailableReasons")
    }
    for c in checks:
        c["unavailableTwice"] = bool(c.get("unavailableReasons")) and c.get("name") in before


def compute_overall_status(checks):
    statuses = [c.get("status") for c in checks]
    if "drift" in statuses or any(c.get("unavailableTwice") for c in checks):
        return "drift"
    if "unavailable" in statuses:
        return "unavailable"
    return "ok"


def compute_drift_fingerprint(checks):
    canonical = []
    for c in sorted(checks, key=lambda x: x.get("name", "")):
        reasons = sorted(c.get("driftReasons") or [])
        if c.get("unavailableTwice"):
            reasons.append("could not run twice in a row")
        if reasons:
            canonical.append({"name": c.get("name"), "driftReasons": reasons})
    encoded = json.dumps(canonical, sort_keys=True, separators=(",", ":")).encode("utf-8")
    return hashlib.sha256(encoded).hexdigest()[:16]


def extract_fingerprint(body):
    if not body:
        return ""
    m = re.search(
        re.escape(FINGERPRINT_PREFIX) + r"([0-9a-f]{16})" + re.escape(FINGERPRINT_SUFFIX),
        body,
    )
    return m.group(1) if m else ""


def render_summary_markdown(report):
    overall = report["status"]
    lines = [
        "## Upstream CLI & ACP Canary",
        "",
        f"- **Overall status**: `{overall}`",
        f"- **Checked at (UTC)**: `{report['checkedAt']}`",
    ]
    if report.get("runUrl"):
        lines.append(f"- **Workflow run**: {report['runUrl']}")
    if overall == "drift":
        lines.append(f"- **Drift fingerprint**: `{report['driftFingerprint']}`")
    if "previousReportRead" in report and not report["previousReportRead"]:
        lines.append("- **Previous run**: no report to compare with")
    lines.append("")
    lines.append("| Check | Status | Notes |")
    lines.append("| --- | --- | --- |")
    for c in report["checks"]:
        notes = []
        if c.get("driftReasons"):
            notes.extend(c["driftReasons"])
        if c.get("unavailableReasons"):
            notes.extend(c["unavailableReasons"])
        if c.get("unavailableTwice"):
            notes.append("could not run twice in a row")
        notes.extend(c.get("newerNotes") or [])
        if not notes:
            if c["name"] == "npm_versions":
                parts = []
                for adapter, item in sorted((c.get("items") or {}).items()):
                    if item.get("latest"):
                        parts.append(f"{adapter}={item['latest']}")
                notes.append(", ".join(parts) if parts else "ok")
            elif c["name"] == "sessionpipe_program":
                d = c.get("details") or {}
                notes.append(f"sessionpipe={d.get('installed')}; the real-program tests passed against it")
            elif c["name"] == "cli_help_flags":
                bare = c.get("details", {}).get("claudeBareFlagPresent")
                notes.append(f"all required flags listed or accepted (claude --bare present: {bare})")
            else:
                notes.append("all checks passed")
        unlisted = ((c.get("details") or {}).get("claudeHelp") or {}).get("acceptedButNotListed")
        if unlisted:
            notes.append(f"claude accepts but --help does not list: {', '.join(unlisted)}")
        safe_notes = "; ".join(notes).replace("|", "\\|").replace("\n", " ")
        lines.append(f"| `{c['name']}` | `{c['status']}` | {safe_notes} |")
    lines.append("")
    return "\n".join(lines)


def render_issue_body(report):
    fingerprint = report["driftFingerprint"]
    parts = [
        CANARY_MARKER,
        f"{FINGERPRINT_PREFIX}{fingerprint}{FINGERPRINT_SUFFIX}",
        "",
        "The nightly zero-spend upstream canary found something to act on: drift in upstream CLI versions, runner flags, the ACP registry schema, the offline contracts or the Sessionpipe program, or a check that could not run twice in a row.",
        "",
        render_summary_markdown(report),
        "This issue is managed automatically by `.github/workflows/upstream-canary.yml` and closes itself when no check needs action. A version that is only newer than the recorded ones does not keep it open.",
    ]
    return "\n".join(parts)


def render_drift_update_comment(report):
    lines = [
        f"Canary drift changed (fingerprint `{report['driftFingerprint']}`).",
        "",
        render_summary_markdown(report),
    ]
    return "\n".join(lines)


def render_recovery_comment(report):
    run_part = f" in {report['runUrl']}" if report.get("runUrl") else ""
    lines = [
        f"No upstream canary check needs action{run_part}. Closing this issue.",
        "",
        render_summary_markdown(report),
    ]
    return "\n".join(lines)


def find_open_canary_issue(api_base, repo, token, timeout=15, opener=None):
    url = f"{api_base}/repos/{repo}/issues?state=open&per_page=100"
    _, issues = http_request_json("GET", url, token, timeout=timeout, opener=opener)
    if not isinstance(issues, list):
        return None
    for issue in issues:
        if not isinstance(issue, dict) or "pull_request" in issue:
            continue
        body = issue.get("body") or ""
        if CANARY_MARKER in body:
            return issue
        labels = [lbl.get("name") for lbl in (issue.get("labels") or []) if isinstance(lbl, dict)]
        if issue.get("title") == ISSUE_TITLE and ISSUE_LABEL in labels:
            return issue
    return None


def ensure_label(api_base, repo, token, timeout=15, opener=None):
    url = f"{api_base}/repos/{repo}/labels"
    payload = {
        "name": ISSUE_LABEL,
        "color": "d93f0b",
        "description": "Automated nightly upstream CLI and ACP canary drift",
    }
    try:
        http_request_json("POST", url, token, payload=payload, timeout=timeout, opener=opener)
        return True
    except urllib.error.HTTPError as exc:
        if exc.code == 422:
            return True
        return False
    except Exception:
        return False


def sync_github_issue(report, repo, token, api_base="https://api.github.com", timeout=15, opener=None):
    if not repo or "/" not in repo:
        return {"action": "skipped", "reason": "missing or invalid repository"}
    if not token:
        return {"action": "skipped", "reason": "missing GitHub token"}

    overall = report["status"]
    if overall == "unavailable":
        return {"action": "deferred_unavailable", "reason": "transient check unavailability; open issue unchanged"}

    existing = find_open_canary_issue(api_base, repo, token, timeout=timeout, opener=opener)

    if overall == "drift":
        body = render_issue_body(report)
        if existing is None:
            has_label = ensure_label(api_base, repo, token, timeout=timeout, opener=opener)
            payload = {"title": ISSUE_TITLE, "body": body}
            if has_label:
                payload["labels"] = [ISSUE_LABEL]
            _, created = http_request_json(
                "POST",
                f"{api_base}/repos/{repo}/issues",
                token,
                payload=payload,
                timeout=timeout,
                opener=opener,
            )
            return {
                "action": "opened",
                "issueNumber": created.get("number") if isinstance(created, dict) else None,
                "fingerprint": report["driftFingerprint"],
            }

        number = existing["number"]
        old_fp = extract_fingerprint(existing.get("body") or "")
        new_fp = report["driftFingerprint"]
        if old_fp == new_fp:
            return {
                "action": "unchanged",
                "issueNumber": number,
                "fingerprint": new_fp,
            }

        http_request_json(
            "PATCH",
            f"{api_base}/repos/{repo}/issues/{number}",
            token,
            payload={"title": ISSUE_TITLE, "body": body},
            timeout=timeout,
            opener=opener,
        )
        http_request_json(
            "POST",
            f"{api_base}/repos/{repo}/issues/{number}/comments",
            token,
            payload={"body": render_drift_update_comment(report)},
            timeout=timeout,
            opener=opener,
        )
        return {
            "action": "updated",
            "issueNumber": number,
            "previousFingerprint": old_fp,
            "fingerprint": new_fp,
        }

    if existing is None:
        return {"action": "no_open_issue"}

    number = existing["number"]
    http_request_json(
        "POST",
        f"{api_base}/repos/{repo}/issues/{number}/comments",
        token,
        payload={"body": render_recovery_comment(report)},
        timeout=timeout,
        opener=opener,
    )
    http_request_json(
        "PATCH",
        f"{api_base}/repos/{repo}/issues/{number}",
        token,
        payload={"state": "closed", "state_reason": "completed"},
        timeout=timeout,
        opener=opener,
    )
    return {"action": "closed", "issueNumber": number}


def run_offline_selftest(tested_versions_path=TESTED_VERSIONS_PATH):
    tested = load_tested_versions(tested_versions_path)
    claude_exact = tested["claude"]["exact"][-1]
    npm_check = evaluate_npm_versions(
        tested,
        {"claude": claude_exact, "codex": "0.100.0"},
    )
    help_check = evaluate_cli_help({
        "claude_version": {"returncode": 0, "stdout": f"{claude_exact} (Claude Code)\n", "stderr": ""},
        "claude_help": {
            "returncode": 0,
            "stdout": "Usage: claude [options]\n"
            + " ".join(CLAUDE_HELP_REQUIRED_FLAGS)
            + " --bare\n",
            "stderr": "",
        },
        "claude_auth_status_help": {"returncode": 0, "stdout": "Usage: claude auth status [options]\n", "stderr": ""},
        "codex_version": {"returncode": 0, "stdout": "codex-cli 0.100.0\n", "stderr": ""},
        "codex_help": {"returncode": 0, "stdout": "Commands: exec login\n", "stderr": ""},
        "codex_exec_help": {"returncode": 0, "stdout": "Usage: codex exec [options]\nCommands: resume\n--json\n", "stderr": ""},
        "codex_login_status_help": {"returncode": 0, "stdout": "Usage: codex login status\n", "stderr": ""},
    })
    sample_schema = {
        "type": "object",
        "properties": {
            "id": {"type": "string"},
            "name": {"type": "string"},
            "version": {"type": "string"},
            "distribution": {
                "type": "object",
                "properties": {
                    "binary": {
                        "type": "object",
                        "properties": {
                            target: {
                                "type": "object",
                                "properties": {f: {"type": "string"} for f in EXPECTED_BINARY_FIELDS},
                            }
                            for target in EXPECTED_BINARY_TARGETS
                        },
                    },
                    "npx": {
                        "type": "object",
                        "properties": {f: {"type": "string"} for f in EXPECTED_PACKAGE_FIELDS},
                    },
                    "uvx": {
                        "type": "object",
                        "properties": {f: {"type": "string"} for f in EXPECTED_PACKAGE_FIELDS},
                    },
                },
            },
            "preview": {
                "type": "object",
                "properties": {
                    "version": {"type": "string"},
                    "distribution": {"type": "object"},
                },
            },
        },
    }
    schema_check = evaluate_acp_schema(sample_schema)
    checks = [npm_check, help_check, schema_check]
    overall = compute_overall_status(checks)
    return {
        "mode": "offline_selftest",
        "status": overall,
        "checkedAt": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "driftFingerprint": compute_drift_fingerprint(checks) if overall == "drift" else "",
        "checks": checks,
    }


def build_arg_parser():
    parser = argparse.ArgumentParser(
        prog="upstream-canary.py",
        description="Zero-spend nightly upstream CLI and ACP registry canary.",
    )
    parser.add_argument("--offline-selftest", action="store_true")
    parser.add_argument("--check-npm", action="store_true", default=True)
    parser.add_argument("--skip-npm", action="store_true")
    parser.add_argument("--check-cli-help", action="store_true")
    parser.add_argument("--claude-bin", default="")
    parser.add_argument("--codex-bin", default="")
    parser.add_argument("--cli-prefix", default="")
    parser.add_argument("--skip-acp-schema", action="store_true")
    parser.add_argument("--acp-schema-url", default=ACP_SCHEMA_URL)
    parser.add_argument("--check-contracts", action="store_true")
    parser.add_argument("--check-sessionpipe", action="store_true")
    parser.add_argument("--sessionpipe-bin", default="")
    parser.add_argument("--sessionpipe-prefix", default="")
    parser.add_argument("--sessionpipe-timeout", type=int, default=300)
    parser.add_argument("--timeout", type=int, default=15)
    parser.add_argument("--contract-timeout", type=int, default=120)
    parser.add_argument("--contract-build-timeout", type=int, default=300)
    parser.add_argument("--previous-report", default="")
    parser.add_argument("--sync-issue", action="store_true")
    parser.add_argument("--repo", default=os.environ.get("GITHUB_REPOSITORY", ""))
    parser.add_argument("--run-url", default="")
    parser.add_argument("--api-base", default=os.environ.get("GITHUB_API_URL", "https://api.github.com"))
    parser.add_argument("--json", action="store_true")
    parser.add_argument("--summary-out", default="")
    parser.add_argument("--fail-on-drift", action="store_true")
    return parser


def main(argv=None):
    args = build_arg_parser().parse_args(argv)
    if args.offline_selftest:
        report = run_offline_selftest()
    else:
        checks = []
        if not args.skip_npm:
            checks.append(check_npm_versions(timeout=args.timeout))
        if args.check_cli_help:
            checks.append(
                check_cli_help(
                    claude_bin=args.claude_bin,
                    codex_bin=args.codex_bin,
                    cli_prefix=args.cli_prefix,
                    timeout=args.timeout,
                )
            )
        if not args.skip_acp_schema:
            checks.append(check_acp_schema(url=args.acp_schema_url, timeout=args.timeout))
        if args.check_contracts:
            checks.append(check_offline_contracts(
                timeout=args.contract_timeout, build_timeout=args.contract_build_timeout
            ))
        if args.check_sessionpipe:
            checks.append(check_sessionpipe_program(
                program=args.sessionpipe_bin,
                cli_prefix=args.sessionpipe_prefix,
                timeout=args.sessionpipe_timeout,
                build_timeout=args.contract_build_timeout,
                http_timeout=args.timeout,
            ))

        require_checks_of_newer_version(checks)
        previous = load_previous_report(args.previous_report)
        mark_unavailable_twice(checks, previous)
        overall = compute_overall_status(checks)
        report = {
            "mode": "canary",
            "status": overall,
            "checkedAt": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
            "runUrl": args.run_url,
            "previousReportRead": previous is not None,
            "driftFingerprint": compute_drift_fingerprint(checks) if overall == "drift" else "",
            "checks": checks,
        }

        if args.sync_issue:
            token = os.environ.get("GH_TOKEN") or os.environ.get("GITHUB_TOKEN") or ""
            report["issueSync"] = sync_github_issue(
                report,
                repo=args.repo,
                token=token,
                api_base=args.api_base.rstrip("/"),
                timeout=args.timeout,
            )

    summary_md = render_summary_markdown(report)
    if args.summary_out:
        Path(args.summary_out).write_text(summary_md, encoding="utf-8")

    if args.json:
        print(json.dumps(report, indent=2, sort_keys=True))
    else:
        print(summary_md)

    if args.offline_selftest and report["status"] != "ok":
        return 1
    if args.fail_on_drift and report["status"] == "drift":
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
