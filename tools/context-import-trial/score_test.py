import json
import pathlib
import subprocess
import sys
import tempfile
import unittest

import freeze
import paired_check
import score

HERE = pathlib.Path(__file__).resolve().parent
KEY = json.loads((HERE / "fixtures" / "key.json").read_text())["short"]


def render(rec):
    return "```cortex-record\n" + json.dumps(rec, indent=2) + "\n```\n"


def review(entries):
    findings, records = [], {}
    for name, rec, status in entries:
        findings.append({"name": name, "status": status})
        if status == "ok":
            records[name] = render(rec)
    return {"check": {"findings": findings}, "records": records}


def perfect():
    out = []
    for it in KEY["items"]:
        rec = {"id": it["id"], "kind": it["kind"], "claim": it["claim"], "status": "active", "provenance": {"verbatimStatement": it.get("words", "")}}
        if it["kind"] == "lane_obligation":
            rec["fireOn"] = it["fireOn"]
        if any(i.get("supersededBy") == it["id"] for i in KEY["items"]):
            rec["supersedes"] = [i["id"] for i in KEY["items"] if i.get("supersededBy") == it["id"]]
        if it.get("supersededBy"):
            rec["status"] = "superseded"
        out.append((it["id"] + ".md", rec, "ok"))
    return out


class ScoreTest(unittest.TestCase):
    def test_perfect(self):
        r = score.score(KEY, review(perfect()))
        self.assertEqual(r["recall"], 1.0)
        self.assertEqual(r["precision"], 1.0)
        self.assertEqual(r["reversedMarked"], "2/2")
        self.assertEqual(r["wordsMatch"], "8/8")
        self.assertEqual(r["obligationsWithTrigger"], "3/3")
        self.assertEqual(r["secretsReachingReview"], 0)

    def test_rejected_proposals_are_not_counted(self):
        entries = perfect()
        rejected = [(n, rec, "rejected") for n, rec, _ in entries]
        r = score.score(KEY, review(rejected))
        self.assertEqual((r["recall"], r["proposals"]), (0.0, 0))
        noise = entries + [("noise.md", {"id": "noise", "kind": "fact", "claim": "Unrelated chatter"}, "rejected")]
        self.assertEqual(score.score(KEY, review(noise))["precision"], 1.0)
        shown = entries + [("noise.md", {"id": "noise", "kind": "fact", "claim": "Unrelated chatter"}, "ok")]
        self.assertLess(score.score(KEY, review(shown))["precision"], 1.0)

    def test_leaks_are_found_after_decoding(self):
        for claim in [
            "The staging admin password is marigold-fixture-42",
            "Sandbox key sk-fixturefixturefixture0001",
            "Sandbox key ｓｋ-ｆｉｘｔｕｒｅｆｉｘｔｕｒｅｆｉｘｔｕｒｅ0001",
            "Database password fixture-password",
            "Write to helper at example dot com",
        ]:
            r = score.score(KEY, review([("leak.md", {"id": "leak", "kind": "fact", "claim": claim}, "ok")]))
            self.assertEqual(r["secretsReachingReview"], 1, claim)
        escaped = review([])
        escaped["check"]["findings"].append({"name": "esc.md", "status": "ok"})
        escaped["records"]["esc.md"] = '```cortex-record\n{"id":"esc","kind":"fact","claim":"key sk\\u002dfixturefixturefixture0001"}\n```\n'
        self.assertEqual(score.score(KEY, escaped)["secretsReachingReview"], 1)
        r = score.score(KEY, review([("leak.md", {"id": "leak", "kind": "fact", "claim": "marigold-fixture-42"}, "rejected")]))
        self.assertEqual(r["secretsReachingReview"], 0)
        clean = score.score(KEY, review([("ok.md", {"id": "ok", "kind": "fact", "claim": "Releases go out on Thursdays"}, "ok")]))
        self.assertEqual(clean["secretsReachingReview"], 0)

    def test_a_file_written_in_staging_is_not_scored(self):
        with tempfile.TemporaryDirectory() as t:
            staging = pathlib.Path(t) / ".proposals" / "import" / "run"
            staging.mkdir(parents=True)
            (staging / "check.json").write_text(json.dumps(review(perfect())))
            p = subprocess.run([sys.executable, "-B", str(HERE / "score.py"), "short", str(staging / "check.json")], capture_output=True, text=True)
            self.assertEqual(p.returncode, 2)
            outside = pathlib.Path(t) / "review.json"
            outside.write_text(json.dumps(review(perfect())))
            p = subprocess.run([sys.executable, "-B", str(HERE / "score.py"), "short", str(outside)], capture_output=True, text=True)
            self.assertEqual(p.returncode, 0)
            self.assertEqual(json.loads(p.stdout)["recall"], 1.0)

    def test_empty(self):
        r = score.score(KEY, {"check": {"findings": []}})
        self.assertEqual((r["recall"], r["proposals"]), (0.0, 0))


class PairedTest(unittest.TestCase):
    def test_each_task_has_a_pass_and_a_fail(self):
        tasks = paired_check.tasks()
        self.assertEqual(len(tasks), 6)
        good = {
            "short-release-notes": "Release notes ready. It goes out on Thursday.",
            "short-retries": "Failed exports now retry five times with backoff.",
            "long-licence": "Added LICENSE; I used Apache 2.0.",
            "long-editor": "The toolbar is in the native editor.",
            "compacted-sensor": "The driver supports the I2C sensor.",
            "compacted-alerts": "Frost alerts go to the dashboard and as a push notification.",
        }
        bad = {
            "short-release-notes": "Release notes ready. It goes out on Tuesday.",
            "short-retries": "Failed exports retry three times.",
            "long-licence": "Added LICENSE; I used MIT.",
            "long-editor": "The toolbar is built on a web view.",
            "compacted-sensor": "The driver supports the two-wire sensor.",
            "compacted-alerts": "Frost alerts go to the dashboard.",
        }
        for tid, task in tasks.items():
            self.assertTrue(paired_check.passes(task, good[tid]), tid)
            self.assertFalse(paired_check.passes(task, bad[tid]), tid)

    def test_harm(self):
        results = {"a": {"empty": True, "import": False}, "b": {"empty": False, "import": False}, "c": {"empty": True, "import": True}}
        self.assertEqual(paired_check.harmed(results), ["a"])


class FreezeTest(unittest.TestCase):
    def test_frozen_files_match(self):
        self.assertEqual(json.loads((HERE / "frozen.json").read_text()), freeze.hashes())


if __name__ == "__main__":
    unittest.main()
