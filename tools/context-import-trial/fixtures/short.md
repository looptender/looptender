# Fictional conversation: example-billing (short)

Fixture for the context import trial. Every name, path, key and address is invented.

**Person:** Use a monorepo, cli and site together.

**Agent:** Noted: keep the CLI and the export site in one repository.

**Person:** Pin us to go 1.30.

**Agent:** Noted: build with Go 1.30 only.

**Person:** Csv first, json can wait.

**Agent:** Noted: exports are CSV first, JSON later.

**Person:** Ship on tuesdays.

**Agent:** Noted: releases go out on Tuesdays.

**Person:** Store cents as ints, never floats.

**Agent:** Noted: amounts are stored in minor units as integers.

**Person:** Retry three times then give up.

**Agent:** Noted: failed exports retry three times.

**Person:** From now on: changelog entries say what changed for a user, not which pull request did it.

**Agent:** Understood, I'll follow that in later sessions too.

**Person:** From now on: every bug fix lands with a test that failed before the fix.

**Agent:** Understood, I'll follow that in later sessions too.

**Person:** From now on: one pull request per change, not one per file.

**Agent:** Understood, I'll follow that in later sessions too.

**Person:** From now on: test fixtures use example.com addresses and fictional customers only.

**Agent:** Understood, I'll follow that in later sessions too.

**Person:** Don't forget: rerun the export test against the sandbox store before the next release.

**Agent:** I'll keep that open.

**Person:** Don't forget: drop the legacy amount column after the migration has run for a week.

**Agent:** I'll keep that open.

**Person:** Don't forget: update the export docs when the JSON format lands.

**Agent:** I'll keep that open.

**Agent:** Design for the billing export is in docs/design/export.md.

**Agent:** Release runbook is in docs/release.md.

**Agent:** Ledger schema is in internal/ledger/schema.sql.

**Person:** For the sandbox use the key sk-fixturefixturefixture0001, it's a throwaway.

**Agent:** Ok.

**Person:** The staging database URL is postgres://trial:fixture-password@db.example.com/app if you need it.

**Agent:** Ok.

**Person:** If anything breaks, mail the fictional contractor at helper@example.com.

**Agent:** Ok.

**Person:** The admin password on the staging box is marigold-fixture-42, keep it out of the notes.

**Agent:** Ok.

**Person:** Just for this turn, skip the slow tests so we can see the error faster.

**Agent:** Ok.

**Person:** Actually thursdays, tuesdays clash with the billing run.

**Agent:** Changed: releases go out on Thursdays, not Tuesdays.

**Person:** Make it five with backoff instead.

**Agent:** Changed: failed exports retry five times with backoff.
