import hashlib
import importlib
import json
from pathlib import Path
import sys
from zipimport import zipimporter

ARCHIVE = Path(__file__).with_name("continuity-core.zip")
SHA256 = "378c0d7959ce9f905b748540f789b50ac374a0c98f07a4f0c29e40b0e34b80fc"
SIZE = 60096
MODULES = {'continuity': 'continuity/__init__.py', 'continuity.core': 'continuity/core/__init__.py', 'continuity.core.validation': 'continuity/core/validation.py', 'continuity.core.files': 'continuity/core/files.py', 'continuity.core.coordinator_coverage': 'continuity/core/coordinator_coverage.py', 'continuity.core.project_work': 'continuity/core/project_work.py'}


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
