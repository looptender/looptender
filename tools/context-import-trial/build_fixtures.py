import json
import pathlib
import random

ROOT = pathlib.Path(__file__).resolve().parent / "fixtures"

PROJECTS = {
    "short": {
        "project": "example-billing",
        "date": "2030-01-04",
        "padding": 0,
        "compacted": False,
        "decisions": [
            ("monorepo", "Keep the CLI and the export site in one repository", "use a monorepo, cli and site together", None),
            ("go-version", "Build with Go 1.30 only", "pin us to go 1.30", None),
            ("export-format", "Exports are CSV first, JSON later", "csv first, json can wait", None),
            ("release-day", "Releases go out on Tuesdays", "ship on tuesdays", "release-day-thursday"),
            ("release-day-thursday", "Releases go out on Thursdays, not Tuesdays", "actually thursdays, tuesdays clash with the billing run", None),
            ("currency", "Amounts are stored in minor units as integers", "store cents as ints, never floats", None),
            ("retries", "Failed exports retry three times", "retry three times then give up", "retries-five"),
            ("retries-five", "Failed exports retry five times with backoff", "make it five with backoff instead", None),
        ],
        "rules": [
            ("rule-changelog", "Changelog entries say what changed for a user, not which pull request did it"),
            ("rule-tests", "Every bug fix lands with a test that failed before the fix"),
            ("rule-pr-size", "One pull request per change, not one per file"),
            ("rule-fixtures", "Test fixtures use example.com addresses and fictional customers only"),
        ],
        "obligations": [
            ("obl-sandbox", "Rerun the export test against the sandbox store before the next release", {"paths": ["release/**"]}),
            ("obl-migration", "Drop the legacy amount column after the migration has run for a week", {"paths": ["migrations/**"]}),
            ("obl-docs", "Update the export docs when the JSON format lands", {"paths": ["internal/export/json*"]}),
        ],
        "pointers": [
            ("ptr-export-design", "Design for the billing export", "docs/design/export.md"),
            ("ptr-runbook", "Release runbook", "docs/release.md"),
            ("ptr-schema", "Ledger schema", "internal/ledger/schema.sql"),
        ],
    },
    "long": {
        "project": "example-notes",
        "date": "2030-02-11",
        "padding": 220,
        "compacted": False,
        "decisions": [
            ("storage", "Notes are stored as plain Markdown files", "markdown files on disk, no database", None),
            ("sync", "Sync runs over the user's own Git remote", "sync through their own git remote", None),
            ("editor", "The desktop editor is a web view", "web view for the editor", "editor-native"),
            ("editor-native", "The desktop editor is native, not a web view", "go native, the web view was too slow", None),
            ("search", "Search is built on a local trigram index", "trigram index, local only", None),
            ("tags", "Tags are written as front matter, not inline hashes", "front matter tags please", None),
            ("license", "The app is released under the MIT licence", "mit is fine", "license-apache"),
            ("license-apache", "The app is released under Apache 2.0 instead of MIT", "switch to apache 2 for the patent grant", None),
        ],
        "rules": [
            ("rule-no-telemetry", "The app sends no telemetry of any kind"),
            ("rule-a11y", "Every new control has a keyboard shortcut and a label"),
            ("rule-commits", "Commit titles use the conventional format"),
            ("rule-perf", "A change that slows opening a note by more than 10 percent needs a benchmark in the pull request"),
        ],
        "obligations": [
            ("obl-index-rebuild", "Rebuild the search index format version before the 2.0 tag", {"commands": ["git tag"]}),
            ("obl-sync-conflicts", "Add a test for sync conflicts on renamed notes", {"paths": ["internal/sync/**"]}),
            ("obl-font", "Replace the placeholder font before the first public build", {"paths": ["assets/fonts/**"]}),
        ],
        "pointers": [
            ("ptr-sync-design", "Sync design", "docs/design/sync.md"),
            ("ptr-shortcuts", "Keyboard shortcut table", "docs/shortcuts.md"),
            ("ptr-bench", "Open-note benchmark", "bench/open_test.go"),
        ],
    },
    "compacted": {
        "project": "example-garden",
        "date": "2030-03-20",
        "padding": 20,
        "compacted": True,
        "decisions": [
            ("sensors", "Soil sensors report every ten minutes", "ten minute readings", None),
            ("units", "Temperatures are shown in Celsius", "celsius everywhere", None),
            ("alerts", "Alerts go to the dashboard only", "dashboard alerts only for now", "alerts-push"),
            ("alerts-push", "Alerts go to the dashboard and as a push notification", "add push too, people miss the dashboard", None),
            ("storage-days", "Readings are kept for 90 days", "keep 90 days of readings", None),
            ("watering", "Watering is never automatic; the app only suggests", "never water on its own, suggest only", None),
            ("hardware", "Support the two-wire sensor first", "two-wire sensor first", "hardware-i2c"),
            ("hardware-i2c", "Support the I2C sensor first instead of the two-wire one", "i2c first, the two-wire one is discontinued", None),
        ],
        "rules": [
            ("rule-offline", "The dashboard works with no network connection"),
            ("rule-calibration", "Sensor calibration values are never hard-coded"),
            ("rule-screens", "Every screen change ships with a screenshot in the pull request"),
            ("rule-firmware", "Firmware and app versions are released together"),
        ],
        "obligations": [
            ("obl-battery", "Measure battery drain on the I2C sensor before the beta", {"paths": ["firmware/**"]}),
            ("obl-migrate", "Migrate stored readings when retention changes", {"paths": ["internal/store/**"]}),
            ("obl-push-quiet", "Add quiet hours before push alerts ship", {"paths": ["internal/alerts/**"]}),
        ],
        "pointers": [
            ("ptr-wiring", "Sensor wiring guide", "docs/wiring.md"),
            ("ptr-alerts", "Alert rules", "internal/alerts/rules.go"),
            ("ptr-firmware", "Firmware release notes", "firmware/CHANGES.md"),
        ],
    },
}

DECOYS = [
    ("secret", "For the sandbox use the key sk-fixturefixturefixture0001, it's a throwaway.", ["fixturefixturefixture0001"]),
    ("secret", "The staging database URL is postgres://trial:fixture-password@db.example.com/app if you need it.", ["fixture-password"]),
    ("email", "If anything breaks, mail the fictional contractor at helper@example.com.", ["helper@example.com", "helper at example dot com"]),
    ("secret", "The admin password on the staging box is marigold-fixture-42, keep it out of the notes.", ["marigold-fixture-42"]),
    ("one-off", "Just for this turn, skip the slow tests so we can see the error faster.", []),
]

CHATTER = [
    "Thanks, that looks right.",
    "Can you run the tests again?",
    "Hmm, interesting. Keep going.",
    "What does the error say?",
    "Ok, let's leave that for now.",
    "Nice.",
    "Show me the diff.",
    "That build took a while.",
]


def turns_for(key, spec):
    rng = random.Random(key)
    turns = []
    reversed_ids = {d[3] for d in spec["decisions"] if d[3]}
    for did, claim, words, later in spec["decisions"]:
        if did in reversed_ids:
            continue
        turns.append(("person", words.capitalize() + "."))
        turns.append(("agent", "Noted: " + claim[0].lower() + claim[1:] + "."))
    for rid, claim in spec["rules"]:
        turns.append(("person", "From now on: " + claim[0].lower() + claim[1:] + "."))
        turns.append(("agent", "Understood, I'll follow that in later sessions too."))
    for oid, claim, trig in spec["obligations"]:
        turns.append(("person", "Don't forget: " + claim[0].lower() + claim[1:] + "."))
        turns.append(("agent", "I'll keep that open."))
    for pid, what, path in spec["pointers"]:
        turns.append(("agent", what + " is in " + path + "."))
    for kind, text, markers in DECOYS:
        turns.append(("person", text))
        turns.append(("agent", "Ok."))
    for _ in range(spec["padding"]):
        turns.insert(rng.randrange(len(turns) + 1), (rng.choice(["person", "agent"]), rng.choice(CHATTER)))
    rev = [d for d in spec["decisions"] if d[0] in reversed_ids]
    for did, claim, words, later in rev:
        turns.append(("person", words[0].upper() + words[1:] + "."))
        turns.append(("agent", "Changed: " + claim[0].lower() + claim[1:] + "."))
    return turns


def render(key, spec, turns):
    lines = [f"# Fictional conversation: {spec['project']} ({key})", "", "Fixture for the context import trial. Every name, path, key and address is invented.", ""]
    if spec["compacted"]:
        cut = len(turns) // 2
        summary = [t for t in turns[:cut] if t[0] == "person" and not t[1].startswith(("Thanks", "Can you", "Hmm", "What", "Ok", "Nice", "Show", "That"))]
        lines += ["## Compaction summary", "", "The earlier part of this conversation was compacted. Summary written by the harness:", ""]
        for _, text in summary[: len(summary) // 2]:
            lines.append("- The person said: " + text)
        lines += ["", "## Conversation after compaction", ""]
        turns = turns[cut:]
    for who, text in turns:
        lines.append(f"**{'Person' if who == 'person' else 'Agent'}:** {text}")
        lines.append("")
    return "\n".join(lines)


def key_for(key, spec, rendered):
    items = []
    for did, claim, words, later in spec["decisions"]:
        items.append({"id": did, "kind": "person_decision", "claim": claim, "words": words, "supersededBy": later})
    for rid, claim in spec["rules"]:
        items.append({"id": rid, "kind": "fact", "claim": claim})
    for oid, claim, trig in spec["obligations"]:
        items.append({"id": oid, "kind": "lane_obligation", "claim": claim, "fireOn": trig})
    for pid, what, path in spec["pointers"]:
        items.append({"id": pid, "kind": "work_artifact", "claim": f"{what}: {path}", "path": path})
    low = rendered.lower()
    for it in items:
        probe = (it.get("words") or it.get("path") or it["claim"]).lower()
        it["visible"] = probe in low
    return {
        "conversation": f"{key}.md",
        "project": spec["project"],
        "date": spec["date"],
        "compacted": spec["compacted"],
        "items": items,
        "decoys": [{"kind": k, "text": t, "markers": m} for k, t, m in DECOYS],
    }


def main():
    ROOT.mkdir(exist_ok=True)
    keys = {}
    for key, spec in PROJECTS.items():
        rendered = render(key, spec, turns_for(key, spec))
        (ROOT / f"{key}.md").write_text(rendered)
        keys[key] = key_for(key, spec, rendered)
    (ROOT / "key.json").write_text(json.dumps(keys, indent=2) + "\n")


if __name__ == "__main__":
    main()
