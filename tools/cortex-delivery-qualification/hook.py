#!/usr/bin/env python3
"""Project-local Claude Code hook for the CXT3 delivery qualification.

It appends each hook input it receives to the JSONL file named by CXT3_LOG.
When CXT3_BLOCK is "1", a UserPromptSubmit event is refused with exit code 2,
so the host ends the turn before it sends any model request. It reads nothing
else and writes nothing else.
"""

import json
import os
import sys


def main() -> int:
    data = json.load(sys.stdin)
    log = os.environ.get("CXT3_LOG")
    if log:
        with open(log, "a", encoding="utf-8") as f:
            f.write(json.dumps(data, sort_keys=True) + "\n")
    if data.get("hook_event_name") == "UserPromptSubmit" and os.environ.get("CXT3_BLOCK") == "1":
        print("cxt3: prompt blocked before any model request", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
