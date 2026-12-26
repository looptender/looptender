import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

SCRIPT = Path(__file__).with_name("release-notes-links.py")
NOTES = "docs/releases/v9.9.9.md"
BLOB = "https://github.com/looptender/looptender/blob/v9.9.9"
TREE = "https://github.com/looptender/looptender/tree/v9.9.9"
FILES = {
    "docs/guide.md": '# Guide\n\n## Set `switch_at` (first)\n\n## Again\n\n## Again\n\n<a id="old-name"></a>\n\n```\n## In a fence\n```\n',
    "docs/a folder/page.md": "# Page\n",
    "tools/example.go": "package example\n",
}


class ReleaseNotesLinksTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        subprocess.run(["git", "init", "-q", str(self.root)], check=True)
        for name, text in FILES.items():
            self.put(name, text)

    def tearDown(self):
        self.temp.cleanup()

    def put(self, name, text, track=True):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(text.encode())
        if track:
            subprocess.run(["git", "-C", str(self.root), "add", "--", name], check=True)

    def run_script(self, *args):
        return subprocess.run([sys.executable, "-I", str(SCRIPT), *args], cwd=self.root, capture_output=True, text=True)

    def notes(self, text, *args):
        self.put(NOTES, text)
        result = self.run_script(*args, NOTES)
        return result, (self.root / NOTES).read_bytes().decode()

    def assert_refused(self, text, reason):
        for args in ((), ("--tag", "v9.9.9", "--write")):
            result, after = self.notes(text, *args)
            self.assertEqual(result.returncode, 1, result.stdout)
            self.assertIn(reason, result.stderr)
            self.assertEqual(after, text)

    def test_relative_links_become_absolute(self):
        text = ("# Notes\r\n\r\n## Upgrade\r\n\r\n"
                "[a](../guide.md) and [b](../guide.md#set-switch_at-first \"title\"), [c](#upgrade)\r\n"
                "![d](<../a folder/page.md>) [e](../../tools) [f](../../tools/example.go#L1)\r\n"
                "[g]: ../guide.md#again-1\r\n<a href=\"../guide.md#old-name\">h</a>\r\n")
        result, after = self.notes(text, "--tag", "v9.9.9", "--write")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("8 relative links made absolute for v9.9.9", result.stdout)
        self.assertEqual(after, "# Notes\r\n\r\n## Upgrade\r\n\r\n"
                         f"[a]({BLOB}/docs/guide.md) and [b]({BLOB}/docs/guide.md#set-switch_at-first \"title\"), [c]({BLOB}/{NOTES}#upgrade)\r\n"
                         f"![d](<{BLOB}/docs/a folder/page.md>) [e]({TREE}/tools) [f]({BLOB}/tools/example.go#L1)\r\n"
                         f"[g]: {BLOB}/docs/guide.md#again-1\r\n<a href=\"{BLOB}/docs/guide.md#old-name\">h</a>\r\n")
        again, unchanged = self.notes(after, "--tag", "v9.9.9", "--write")
        self.assertEqual(again.returncode, 0, again.stderr)
        self.assertEqual(unchanged, after)

    def test_checking_changes_nothing(self):
        text = "[a](../guide.md)\n"
        for args in ((), ("--tag", "v9.9.9")):
            result, after = self.notes(text, *args)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(after, text)

    def test_code_and_other_sites_are_left_alone(self):
        text = "`[a](missing.md)` [b](https://example.com/x) [c](mailto:person@example.com)\n\n```md\n[d](missing.md)\n```\n"
        result, after = self.notes(text, "--tag", "v9.9.9", "--write")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(after, text)

    def test_broken_links_are_refused_and_nothing_is_written(self):
        good = "[good](../guide.md)\n"
        self.assert_refused(good + "[x](../missing.md)\n", f"{NOTES}:2: ../missing.md: docs/missing.md is not a file")
        self.assert_refused(good + "[x](../Guide.md)\n", "docs/Guide.md is not a file")
        self.assert_refused(good + "[x](../guide.md#absent)\n", "has no section #absent")
        self.assert_refused(good + "[x](../guide.md#in-a-fence)\n", "has no section #in-a-fence")
        self.assert_refused(good + "[x](../guide.md#again-2)\n", "has no section #again-2")
        self.assert_refused(good + "[x](#absent)\n", "has no section #absent")
        self.assert_refused(good + "[x](../../../outside.md)\n", "it leaves the repository")
        self.assert_refused(good + "[x](/docs/guide.md)\n", "it starts at the site's root")
        self.assert_refused(good + "[x]()\n", "it is empty")
        self.assert_refused(good + "[x](../a folder/page.md)\n", "a link that cannot be read")
        self.assert_refused(good + "[x]: ../missing.md\n", "docs/missing.md is not a file")
        self.assert_refused(good + '<img src="../missing.png">\n', "docs/missing.png is not a file")

    def test_a_file_git_does_not_track_is_refused(self):
        self.put("docs/local.md", "# Local\n", track=False)
        self.assert_refused("[x](../local.md)\n", "docs/local.md is not a file in the repository")

    def test_absolute_links_to_the_tag_are_checked_too(self):
        result, _ = self.notes(f"[x]({BLOB}/docs/missing.md)\n", "--tag", "v9.9.9")
        self.assertEqual(result.returncode, 1)
        self.assertIn("docs/missing.md is not a file", result.stderr)

    def test_one_broken_file_stops_every_write(self):
        self.put("docs/other.md", "[a](guide.md)\n")
        self.put(NOTES, "[x](../missing.md)\n")
        result = self.run_script("--tag", "v9.9.9", "--write", "docs/other.md", NOTES)
        self.assertEqual(result.returncode, 1)
        self.assertEqual((self.root / "docs/other.md").read_text(), "[a](guide.md)\n")

    def test_changelog_fragments_resolve_from_the_changelog(self):
        self.put("changelog.d/example.md", "- An entry. [Guide](docs/guide.md#again)\n")
        result = self.run_script("changelog.d/example.md")
        self.assertEqual(result.returncode, 0, result.stderr)

    def test_usage_errors(self):
        self.put(NOTES, "[a](../guide.md)\n")
        self.assertEqual(self.run_script("--write", NOTES).returncode, 2)
        self.assertEqual(self.run_script("--tag", "main", NOTES).returncode, 2)
        self.assertEqual(self.run_script("docs/absent.md").returncode, 1)


if __name__ == "__main__":
    unittest.main()
