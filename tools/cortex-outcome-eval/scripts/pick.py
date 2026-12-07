import json, random
from evallib import E, REPOS
random.seed(20261207)
rows = []
for slug, (gh, d, lang, root) in REPOS.items():
    c = [x for x in json.load(open(E / "mine" / (gh.replace("/", "_") + ".json"))) if x["body_len"] > 80]
    c.sort(key=lambda x: x["number"])
    random.shuffle(c)
    for x in c[:16]:
        rows.append((slug, x["number"], x["merge_sha"]))
open(E / "candidates.tsv", "w").write("".join(f"{a}\t{b}\t{c}\n" for a, b, c in rows))
print(len(rows))
