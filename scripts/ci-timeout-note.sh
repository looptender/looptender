#!/usr/bin/env bash
set -u
limit=${LIMIT_MINUTES:?set LIMIT_MINUTES to the timeout-minutes of the job}
out=${GITHUB_STEP_SUMMARY:-/dev/stdout}

say() {
	printf '%s\n' "$1" | tee -a "$out"
}

if [ -n "${CI_TIMEOUT_JOBS_JSON:-}" ]; then
	jobs=$(cat "$CI_TIMEOUT_JOBS_JSON")
else
	jobs=$(gh api "repos/${GITHUB_REPOSITORY}/actions/runs/${GITHUB_RUN_ID}/attempts/${GITHUB_RUN_ATTEMPT:-1}/jobs?per_page=100" 2>/dev/null) || jobs=""
fi
now=${CI_TIMEOUT_NOW:-$(date -u +%s)}

filter='[.jobs[]? | select(.runner_name == $runner)] | first // empty
	| (.started_at | fromdate) as $started
	| ([.steps[] | select(.name != $self)]) as $steps
	| ( ($steps | map(select(.status == "in_progress" or .conclusion == "cancelled")) | first)
	    // ($steps | map(select(.status != "completed")) | first)
	    // {name: "(not known)"} ) as $running
	| "\($started) \($running.name)"'
found=$(printf '%s' "$jobs" | jq -r --arg runner "${RUNNER_NAME:-}" --arg self "${CI_TIMEOUT_STEP_NAME:-Say so if the job ran out of time}" "$filter" 2>/dev/null) || found=""
started=${found%% *}
step=${found#* }

if [ -z "${started:-}" ]; then
	say "**This job was cancelled.** What it was doing could not be read from GitHub, so it is not known whether it reached its limit of ${limit} minutes."
	exit 0
fi

elapsed=$((now - started))
took="$((elapsed / 60))m$((elapsed % 60))s"
if [ "$elapsed" -ge $((limit * 60 - 30)) ]; then
	say "**This job ran out of time: it is not a failing test.** It was stopped after ${took}, at its limit of ${limit} minutes, while running the step \"${step}\". Steps after that one did not run. If it keeps happening, the job has outgrown its limit: see \"CI time limits\" in docs/testing.md."
else
	say "**This job was cancelled after ${took}, before its limit of ${limit} minutes**, for example by a newer push to the same pull request. It was running the step \"${step}\". It did not run out of time."
fi
exit 0
