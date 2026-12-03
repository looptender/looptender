Cursor and Headless now share send-time missing-session admission. A private
per-instance Cursor policy preserves its recorded-version retry rule and current
configured allowlist; generic nil-policy reset/abandoned-turn behavior and
data-only observation remain unchanged. No new launch or reset authority is
added, and full Cursor runner adoption remains unfinished.
