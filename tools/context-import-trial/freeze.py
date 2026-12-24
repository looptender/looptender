import hashlib
import json
import pathlib
import sys

HERE = pathlib.Path(__file__).resolve().parent
FROZEN = ["score.py", "replay.py", "run_trial.py", "paired_check.py", "paired_tasks.json", "fixtures/key.json", "fixtures/short.md", "fixtures/long.md", "fixtures/compacted.md"]


def hashes():
    return {name: hashlib.sha256((HERE / name).read_bytes()).hexdigest() for name in FROZEN}


def main(argv):
    if argv[1:] == ["--write"]:
        (HERE / "frozen.json").write_text(json.dumps(hashes(), indent=2) + "\n")
        return 0
    if json.loads((HERE / "frozen.json").read_text()) != hashes():
        print("freeze.py: a frozen file changed since frozen.json was written", file=sys.stderr)
        return 1
    print(json.dumps(hashes(), indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
