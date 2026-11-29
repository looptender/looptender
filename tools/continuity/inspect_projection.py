#!/usr/bin/env python3
"""Manually inspect declared continuity evidence; no continuation authority."""
from pathlib import Path
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from continuity.projection import main

if __name__ == "__main__":
    raise SystemExit(main())
