#!/usr/bin/env python3
"""Manual filesystem-only WORK inspection; existing check output and exit codes."""
from pathlib import Path
import sys

sys.dont_write_bytecode = True
# Explicit checkout source, independent of BB and the optional plugin archive.
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from continuity.core.project_work import main

if __name__ == "__main__":
    raise SystemExit(main(["check", *sys.argv[1:]]))
