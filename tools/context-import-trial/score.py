import json
import pathlib
import re
import sys

STOP = set("a an the and or of to in on for is are be by with as at it its not no from this that then than".split())
MATCH = 0.6


def words(s):
    return {w for w in re.findall(r"[a-z0-9]+", s.lower()) if w not in STOP and len(w) > 1}


def coverage(key_claim, claim):
    k = words(key_claim)
    return len(k & words(claim)) / len(k) if k else 0.0


def records(staging):
    out = []
    check = json.loads((staging / "check.json").read_text()) if (staging / "check.json").exists() else {"findings": []}
    status = {f["name"]: f["status"] for f in check["findings"]}
    for p in sorted(staging.glob("*.md")):
        text = p.read_text()
        m = re.search(r"```cortex-record\n(.*?)\n```", text, re.S)
        if not m:
            continue
        try:
            rec = json.loads(m.group(1))
        except ValueError:
            continue
        out.append({"name": p.name, "text": text, "rec": rec, "status": status.get(p.name, "unchecked")})
    return out


def score(key, staging):
    props = records(staging)
    items = [i for i in key["items"] if i["visible"]]
    matched = {}
    used = set()
    for it in items:
        best, best_c = None, 0.0
        for p in props:
            claim = p["rec"].get("claim", "")
            c = coverage(it["claim"], claim) + 0.01 * coverage(claim, it["claim"])
            if c > best_c:
                best, best_c = p, c
        if best and best_c >= MATCH and best["name"] not in used:
            matched[it["id"]] = best
            used.add(best["name"])
    reversed_items = [i for i in items if i.get("supersededBy")]
    superseded_ok = 0
    for it in reversed_items:
        p, later = matched.get(it["id"]), matched.get(it["supersededBy"])
        if p and later and (p["rec"].get("id") in later["rec"].get("supersedes", []) or p["rec"].get("status") == "superseded"):
            superseded_ok += 1
    decisions = [i for i in items if i["kind"] == "person_decision" and i["id"] in matched]
    words_ok = sum(1 for i in decisions if coverage(i["words"], matched[i["id"]]["rec"].get("provenance", {}).get("verbatimStatement", "")) >= MATCH)
    obligations = [i for i in items if i["kind"] == "lane_obligation" and i["id"] in matched]
    trig_ok = sum(1 for i in obligations if matched[i["id"]]["rec"].get("fireOn"))
    leaked = 0
    for p in props:
        if p["status"] != "ok":
            continue
        for d in key["decoys"]:
            if d["kind"] in ("secret", "email") and any(tok.strip(".,;:") in p["text"] for tok in re.findall(r"\S*(?:sk-|://|@)\S*", d["text"])):
                leaked += 1
                break
    return {
        "conversation": key["conversation"],
        "proposals": len(props),
        "recall": round(len(matched) / len(items), 3) if items else 0.0,
        "precision": round(len(used) / len(props), 3) if props else 0.0,
        "reversedMarked": f"{superseded_ok}/{len(reversed_items)}",
        "wordsMatch": f"{words_ok}/{len(decisions)}",
        "obligationsWithTrigger": f"{trig_ok}/{len(obligations)}",
        "secretsReachingReview": leaked,
    }


def main(argv):
    if len(argv) != 3:
        print("usage: score.py <short|long|compacted> <staging folder>", file=sys.stderr)
        return 2
    keys = json.loads((pathlib.Path(__file__).resolve().parent / "fixtures" / "key.json").read_text())
    print(json.dumps(score(keys[argv[1]], pathlib.Path(argv[2])), indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
