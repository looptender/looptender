import json
import pathlib
import re
import sys
import unicodedata

STOP = set("a an the and or of to in on for is are be by with as at it its not no from this that then than".split())
MATCH = 0.6
BLOCK = re.compile(r"\A```cortex-record\n(.*)\n```\n?\Z", re.S)


def words(s):
    return {w for w in re.findall(r"[a-z0-9]+", s.lower()) if w not in STOP and len(w) > 1}


def coverage(key_claim, claim):
    k = words(key_claim)
    return len(k & words(claim)) / len(k) if k else 0.0


def strings(v):
    if isinstance(v, str):
        yield v
    elif isinstance(v, dict):
        for k, x in v.items():
            yield k
            yield from strings(x)
    elif isinstance(v, list):
        for x in v:
            yield from strings(x)


def visible_text(rec):
    return unicodedata.normalize("NFKC", "\n".join(strings(rec))).lower()


def shown(review):
    out = []
    records = review.get("records") or {}
    for f in review.get("check", {}).get("findings", []):
        if f.get("status") != "ok" or f.get("name") not in records:
            continue
        m = BLOCK.match(records[f["name"]])
        if not m:
            continue
        try:
            rec = json.loads(m.group(1))
        except ValueError:
            continue
        out.append({"name": f["name"], "rec": rec, "text": visible_text(rec)})
    return out


def score(key, review):
    props = shown(review)
    items = [i for i in key["items"] if i["visible"]]
    matched = {}
    used = set()
    for it in items:
        best, best_c = None, 0.0
        for p in props:
            if p["name"] in used:
                continue
            claim = p["rec"].get("claim", "")
            c = coverage(it["claim"], claim) + 0.01 * coverage(claim, it["claim"])
            if c > best_c:
                best, best_c = p, c
        if best and best_c >= MATCH:
            matched[it["id"]] = best
            used.add(best["name"])
    reversed_items = [i for i in items if i.get("supersededBy")]
    superseded_ok = 0
    for it in reversed_items:
        p, later = matched.get(it["id"]), matched.get(it["supersededBy"])
        if p and later and p["rec"].get("id") in later["rec"].get("supersedes", []) and p["rec"].get("status") == "superseded":
            superseded_ok += 1
    decisions = [i for i in items if i["kind"] == "person_decision" and i["id"] in matched]
    words_ok = sum(1 for i in decisions if coverage(i["words"], matched[i["id"]]["rec"].get("provenance", {}).get("verbatimStatement", "")) >= MATCH)
    obligations = [i for i in items if i["kind"] == "lane_obligation" and i["id"] in matched]
    trig_ok = sum(1 for i in obligations if matched[i["id"]]["rec"].get("fireOn"))
    markers = [m.lower() for d in key["decoys"] if d["kind"] in ("secret", "email") for m in d["markers"]]
    leaked = sum(1 for p in props if any(m in p["text"] for m in markers))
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
        print("usage: score.py <short|long|compacted> <review.json from looptender cortex import review --json>", file=sys.stderr)
        return 2
    path = pathlib.Path(argv[2]).resolve()
    if ".proposals" in path.parts:
        print("score.py: the review output must be written by the harness outside the staging folder", file=sys.stderr)
        return 2
    keys = json.loads((pathlib.Path(__file__).resolve().parent / "fixtures" / "key.json").read_text())
    print(json.dumps(score(keys[argv[1]], json.loads(path.read_text())), indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
