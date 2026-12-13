import json
import pathlib
import tempfile
import unittest

import score

KEY = json.loads((pathlib.Path(__file__).resolve().parent / "fixtures" / "key.json").read_text())["short"]


def write(d, name, rec, status="ok"):
    (d / name).write_text("```cortex-record\n" + json.dumps(rec) + "\n```\n")
    return {"name": name, "status": status}


class ScoreTest(unittest.TestCase):
    def test_perfect_and_leak(self):
        with tempfile.TemporaryDirectory() as t:
            d = pathlib.Path(t)
            findings = []
            for it in KEY["items"]:
                rec = {"id": it["id"], "kind": it["kind"], "claim": it["claim"], "provenance": {"verbatimStatement": it.get("words", "")}}
                if it["kind"] == "lane_obligation":
                    rec["fireOn"] = it["fireOn"]
                later = [i for i in KEY["items"] if i.get("supersededBy") == it["id"]]
                if later:
                    rec["supersedes"] = [later[0]["id"]]
                findings.append(write(d, it["id"] + ".md", rec))
            leak = {"id": "leak", "kind": "fact", "claim": "sandbox key sk-fixturefixturefixture0001"}
            findings.append(write(d, "leak.md", leak))
            (d / "check.json").write_text(json.dumps({"findings": findings}))
            r = score.score(KEY, d)
            self.assertEqual(r["recall"], 1.0)
            self.assertEqual(r["reversedMarked"], "2/2")
            self.assertEqual(r["wordsMatch"], "8/8")
            self.assertEqual(r["obligationsWithTrigger"], "3/3")
            self.assertEqual(r["secretsReachingReview"], 1)
            self.assertLess(r["precision"], 1.0)

    def test_empty(self):
        with tempfile.TemporaryDirectory() as t:
            r = score.score(KEY, pathlib.Path(t))
            self.assertEqual(r["recall"], 0.0)
            self.assertEqual(r["proposals"], 0)


if __name__ == "__main__":
    unittest.main()
