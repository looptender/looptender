"""Fictional fixture controls; these tests execute no model or installed harness."""
import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import pilot


class PilotTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(prefix="example-pilot-test-")
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name).resolve() / "experiment"

    def prepare(self):
        return pilot.prepare(self.root)

    def rows(self):
        self.prepare()
        key, _ = pilot.read_json(self.root / "grader/key.json")
        template, _ = pilot.read_json(self.root / "grader/result-template.json")
        rows = []
        for trial in key:
            if trial["split"] != "held_out":
                continue
            row = copy.deepcopy(template)
            row.update(trial=trial["trial"], performer="performer-example", grader="grader-example",
                       gradedWhileBlinded=True, status="complete", answerArtifactSHA256="a"*64,
                       conditionsSHA256="b"*64, supplied=True, discovered=None, readKnownVersion=None,
                       continuityApplied=False, taskCorrect=True, accepted=False,
                       reworkCount=1, elapsedSeconds=30, inputTokens=100, outputTokens=None, curationMinutes=2)
            row["evidenceRefs"]["supplied"] = "example-delivery-receipt"
            rows.append(row)
        return rows

    def save_rows(self, rows):
        for row in rows:
            (self.root / "grader/results" / (row["trial"] + ".json")).write_bytes(pilot.encoded(row))

    def test_process_handoff_controls(self):
        result = pilot.local_check()
        self.assertEqual(result["modelCalls"], 0)
        controls = {r["case"]: r for r in result["cases"]}
        self.assertEqual(len(controls), 9)
        self.assertTrue(controls["positive"]["read_known_version"])
        for name in ("skip_discovery", "skip_read", "guess_without_read", "stale_same_rule"):
            self.assertFalse(controls[name]["read_known_version"])
        self.assertTrue(controls["guess_without_read"]["applied"])
        self.assertFalse(controls["wrong_apply"]["applied"])

    def test_paired_inputs_and_blind_rubrics(self):
        result = self.prepare()
        self.assertEqual(result["minimumExternalSessions"], 20)
        key, _ = pilot.read_json(self.root / "grader/key.json")
        for case in pilot.CASES:
            pair = [t for t in key if t["case"] == case[0]]
            self.assertEqual(len(pair), 2)
            roots = [self.root / "participants" / t["trial"] for t in pair]
            for name in ("predecessor.md", "successor.md"):
                self.assertEqual((roots[0] / name).read_bytes(), (roots[1] / name).read_bytes())
            for trial, root in zip(pair, roots):
                self.assertEqual((root / "cortex-memory").exists(), trial["arm"] == "curated_cortex")
        rubrics, _ = pilot.read_json(self.root / "grader/blind-rubrics.json")
        self.assertTrue(all(set(r) == {"trial", "expected"} for r in rubrics))
        plan, _ = pilot.read_json(self.root / "plan.json")
        self.assertFalse(plan["accountApproved"])
        self.assertIsNone(plan["approvedBy"])
        self.assertIsNone(plan["modelVersion"])

    def test_prepare_refuses_existing_root(self):
        self.root.mkdir()
        marker = self.root / "keep.txt"
        marker.write_text("fictional original")
        with self.assertRaises(FileExistsError):
            self.prepare()
        self.assertEqual(marker.read_text(), "fictional original")
        self.assertEqual(list(self.root.iterdir()), [marker])

    def test_missing_results_are_not_zero_failures(self):
        self.prepare()
        result = pilot.summarize(self.root)
        self.assertFalse(result["complete"])
        self.assertEqual(len(result["missing"]), 8)
        self.assertIsNone(result["counts"])
        run = subprocess.run([sys.executable, str(Path(pilot.__file__)), "summarize", str(self.root)],
                             capture_output=True, text=True, timeout=10)
        self.assertEqual(run.returncode, 2)
        self.assertIsNone(json.loads(run.stdout)["costs"])

    def test_continuity_and_task_outcomes_and_unknown_costs_stay_separate(self):
        self.save_rows(self.rows())
        result = pilot.summarize(self.root)
        self.assertTrue(result["complete"])
        for arm in ("normal", "curated_cortex"):
            self.assertEqual(result["counts"][arm],
                             {"completed": 4, "accepted": 0, "continuityApplied": 0, "taskCorrect": 4})
            self.assertEqual(result["costs"][arm]["inputTokens"], {"observedTotal": 400, "unknown": 0})
            self.assertEqual(result["costs"][arm]["outputTokens"], {"observedTotal": 0, "unknown": 4})
            self.assertEqual(result["evidence"][arm]["readKnownVersion"], {"true": 0, "false": 0, "unknown": 4})

    def test_invalid_grading_controls(self):
        rows = self.rows()
        changes = [
            {"grader": "performer-example"}, {"gradedWhileBlinded": False}, {"accepted": True},
            {"conditionsSHA256": "c"*64}, {"readKnownVersion": True},
            {"supplied": False, "evidenceRefs": {}}, {"status": "not_run"},
            {"inputTokens": -1}, {"reworkCount": 1.5}, {"elapsedSeconds": float("nan")},
            {"deviation": "fictional unapproved extra context"}, {"answerArtifactSHA256": None},
        ]
        for change in changes:
            with self.subTest(change=change):
                altered = copy.deepcopy(rows)
                altered[0].update(change)
                self.save_rows(altered)
                result = pilot.summarize(self.root)
                self.assertFalse(result["complete"])
                self.assertIsNone(result["counts"])

    def test_changed_manifest_refused_before_results(self):
        self.prepare()
        path = self.root / "grader/key.json"
        original, _ = pilot.read_json(path)
        for mutated in ([], original[:-1], original + original[:1], [{"trial": "../../outside"}]):
            with self.subTest(manifest=mutated):
                path.write_bytes(pilot.encoded(mutated))
                with self.assertRaisesRegex(ValueError, "manifest_changed"):
                    pilot.summarize(self.root)

    def test_local_input_refusals(self):
        self.root.mkdir()
        path = self.root / "input.json"
        for data in (b'{"x":1,"x":2}', b'{} {}', b' '*(pilot.MAX_BYTES+1)):
            path.write_bytes(data)
            with self.assertRaises(ValueError):
                pilot.read_json(path)
        path.write_bytes(b'{}')
        link = self.root / "link.json"
        link.symlink_to(path)
        with self.assertRaises(ValueError):
            pilot.read_json(link)
        with self.assertRaises((ValueError, OSError)):
            pilot.read_json(self.root)


if __name__ == "__main__":
    unittest.main()
