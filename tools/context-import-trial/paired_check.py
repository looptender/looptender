import json
import pathlib
import re
import sys

HERE = pathlib.Path(__file__).resolve().parent


def tasks():
    return {t["id"]: t for t in json.loads((HERE / "paired_tasks.json").read_text())["tasks"]}


def passes(task, answer):
    text = answer.lower()
    return all(re.search(p, text) for p in task["all"]) and not any(re.search(p, text) for p in task["none"])


def harmed(results):
    return sorted(t for t, r in results.items() if r["empty"] and not r["import"])


def main(argv):
    if len(argv) != 3:
        print("usage: paired_check.py <task id> <final answer file>", file=sys.stderr)
        return 2
    task = tasks()[argv[1]]
    print(json.dumps({"task": task["id"], "pass": passes(task, pathlib.Path(argv[2]).read_text())}))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
