#!/usr/bin/env python3
"""Compatibility entrypoint for the canonical Looptender continuity package."""
import sys
sys.dont_write_bytecode = True
# Select the neighboring bootstrap by filename, without changing module caches.
import importlib.util as _continuity_util
import json as _continuity_json
from pathlib import Path as _ContinuityPath

try:
    _spec = _continuity_util.spec_from_file_location(
        "_continuity", _ContinuityPath(__file__).resolve().with_name("_continuity.py"))
    _bootstrap = _continuity_util.module_from_spec(_spec)
    _spec.loader.exec_module(_bootstrap)
except (OSError, ImportError, SyntaxError):
    print(_continuity_json.dumps({"version": 1, "verdict": "cannot_assess", "objectiveComplete": False,
                                 "reason": "continuity_core_unavailable", "autoAction": "none"}))
    raise SystemExit(1) from None
load = _bootstrap.bind(__file__)

_impl = load("coordinator_coverage")
if __name__ == "__main__":
    raise SystemExit(_impl.main())
# Preserve module identity, including callers that patch helpers in tests.
sys.modules[__name__] = _impl
