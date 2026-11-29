#!/usr/bin/env python3
"""Compatibility entrypoint for the canonical Looptender continuity package."""
import sys
sys.dont_write_bytecode = True
from _continuity import load

_impl = load("coordinator_coverage")
if __name__ == "__main__":
    raise SystemExit(_impl.main())
# Preserve module identity, including callers that patch helpers in tests.
sys.modules[__name__] = _impl
