#!/usr/bin/env python3
import ast
import base64
import hashlib
import io
import json
from pathlib import Path
import re
import sys
import zipfile

ROOT = Path(__file__).resolve().parent
SOURCE = ROOT.parents[1] / 'tools'
NAMES = ('continuity/__init__.py', 'continuity/core/__init__.py',
         'continuity/core/validation.py', 'continuity/core/files.py',
         'continuity/core/coordinator_coverage.py', 'continuity/core/project_work.py')
SCRIPTS = ROOT / 'skills/keepgoing/scripts'

def generate():
    stream = io.BytesIO()
    hashes, tokens, codes, actions = {}, set(), {"source_drift", "source_unavailable", "dependency_cycle"}, {"reconcile_bound_coverage"}
    with zipfile.ZipFile(stream, 'w', compression=zipfile.ZIP_STORED) as archive:
        for name in NAMES:
            raw = (SOURCE / name).read_bytes()
            hashes[name] = hashlib.sha256(raw).hexdigest()
            tree = ast.parse(raw)
            def strings(expr):
                return {n.value for n in ast.walk(expr) if isinstance(n, ast.Constant) and isinstance(n.value, str) and re.fullmatch('[a-z][a-z0-9_]*', n.value)}
            if Path(name).name in ('project_work.py', 'coordinator_coverage.py'):
                for node in ast.walk(tree):
                    if isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and node.func.id in ('finding', 'unknown'):
                        if node.args: codes.update(strings(node.args[0]))
                        if len(node.args) > 2: actions.update(strings(node.args[2]))
                        for kw in node.keywords:
                            if kw.arg == 'action': actions.update(strings(kw.value))
                    if isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and t.id == 'reason' for t in node.targets):
                        codes.update(strings(node.value))
                    if isinstance(node, ast.Dict):
                        for key, value in zip(node.keys, node.values):
                            if isinstance(key, ast.Constant) and key.value == 'reason':
                                codes.update(strings(value))
            for node in ast.walk(tree):
                if isinstance(node, ast.Constant) and isinstance(node.value, str) and re.fullmatch('[a-z][a-z0-9_]*', node.value):
                    tokens.add(node.value)
            info = zipfile.ZipInfo(name, (1980, 1, 1, 0, 0, 0))
            info.create_system = 3
            info.external_attr = 0o100600 << 16
            archive.writestr(info, raw)
        info = zipfile.ZipInfo('__main__.py', (1980, 1, 1, 0, 0, 0))
        info.create_system = 3
        info.external_attr = 0o100600 << 16
        archive.writestr(info, b'from continuity.core import project_work\nraise SystemExit(project_work.main())\n')
    raw = stream.getvalue()
    asset = ('export const continuityHelperBase64 = ' + json.dumps(base64.b64encode(raw).decode()) + ';\n'
            + 'export const continuityHelperSha256 = ' + json.dumps(hashlib.sha256(raw).hexdigest()) + ';\n'
            + 'export const continuityHelperSources = ' + json.dumps(hashes, sort_keys=True) + ' as const;\n'
            + 'export const continuityHelperTokens: readonly string[] = ' + json.dumps(sorted(tokens)) + ';\n'
            + 'export const continuityHelperCodes: readonly string[] = ' + json.dumps(sorted(codes)) + ';\n'
            + 'export const continuityHelperActions: readonly string[] = ' + json.dumps(sorted(actions)) + ';\n').encode()

    bootstrap = ('''import hashlib
import importlib
import json
from pathlib import Path
import sys
from zipimport import zipimporter

ARCHIVE = Path(__file__).with_name("continuity-core.zip")
SHA256 = "''' + hashlib.sha256(raw).hexdigest() + '''"
SIZE = ''' + str(len(raw)) + '''
MODULES = ''' + repr({name.removesuffix('/__init__.py').removesuffix('.py').replace('/', '.'): name for name in NAMES}) + '''


def unavailable():
    print(json.dumps({"version": 1, "verdict": "cannot_assess", "objectiveComplete": False,
                      "reason": "continuity_core_unavailable", "autoAction": "none"}))
    raise SystemExit(1) from None


def local_module(module, path):
    return (getattr(module, "__file__", None) == str(path)
            and getattr(getattr(module, "__spec__", None), "origin", None) == str(path))


def bind(entry):
    directory = Path(entry).resolve().parent
    if directory != ARCHIVE.resolve().parent:
        unavailable()
    for name in ("_continuity", "project_work", "coordinator_coverage",
                 "coordinator", "coordinator_state", "compact"):
        if name not in sys.modules:
            continue
        module = sys.modules[name]
        if local_module(module, directory / (name + ".py")):
            continue
        if name in {"project_work", "coordinator_coverage"} and from_archive(
                "continuity.core." + name, module, str(ARCHIVE.resolve())):
            continue
        unavailable()
    load("validation")
    if not sys.path or sys.path[0] != str(directory):
        sys.path.insert(0, str(directory))
    return load


def from_archive(name, module, location):
    member = MODULES.get(name)
    if member is None:
        return False
    origin = str(Path(location) / member)
    spec = getattr(module, "__spec__", None)
    loader = getattr(module, "__loader__", None)
    if (getattr(module, "__file__", None) != origin
            or getattr(spec, "origin", None) != origin
            or getattr(spec, "loader", None) is not loader
            or not isinstance(loader, zipimporter)
            or str(Path(loader.archive).resolve()) != location):
        return False
    search = [str(Path(origin).parent)] if member.endswith("/__init__.py") else None
    return (getattr(module, "__path__", None) == search
            and getattr(spec, "submodule_search_locations", None) == search)


def load(name):
    try:
        with open(ARCHIVE, "rb") as stream:
            raw = stream.read(SIZE + 1)
        if len(raw) != SIZE or hashlib.sha256(raw).hexdigest() != SHA256:
            raise ValueError("archive mismatch")
        location = str(ARCHIVE.resolve())
        for loaded, module in tuple(sys.modules.items()):
            if loaded == "continuity" or loaded.startswith("continuity."):
                if not from_archive(loaded, module, location):
                    raise ValueError("foreign continuity module")
    except (OSError, ValueError):
        unavailable()
    if not sys.path or sys.path[0] != location:
        sys.path.insert(0, location)
    return importlib.import_module("continuity.core." + name)
''').encode()
    return {ROOT / 'continuity-host-inspector-asset.ts': asset,
            SCRIPTS / 'continuity-core.zip': raw,
            SCRIPTS / '_continuity.py': bootstrap}


if __name__ == '__main__':
    outputs = generate()
    if sys.argv[1:] == ['--check']:
        if any(not path.exists() or path.read_bytes() != expected for path, expected in outputs.items()):
            raise SystemExit('continuity_helper_source_drift')
    elif not sys.argv[1:]:
        for path, expected in outputs.items():
            path.write_bytes(expected)
    else:
        raise SystemExit('usage: continuity-host-inspector-generate.py [--check]')
