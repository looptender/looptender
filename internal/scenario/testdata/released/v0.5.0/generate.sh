#!/usr/bin/env bash
set -euo pipefail

case "$(uname -s)-$(uname -m)" in
Darwin-arm64)
	archive=keepgoing_0.5.0_darwin_arm64
	archive_sha=8731ef6ba3db3a1df44db0bbb001731ef3bb208550f63d329f47242c6a5ba881
	binary_sha=7233a0c598f7155a788f6e0225938ca1fbf6242342422a864d9eec772e025cbb
	;;
Linux-x86_64)
	archive=keepgoing_0.5.0_linux_amd64
	archive_sha=959c1618390b23043116f52dcebbe3790ff0e19ba511d422aaac6d3428f3ee5a
	binary_sha=ed16d8ba10ef78a43bd84a12628ba07c4c99a56b36174330ec014fcb4c35051d
	;;
*)
	echo "generate.sh runs on macOS arm64 and Linux amd64 only" >&2
	exit 2
	;;
esac

usage() {
	echo "usage: generate.sh <empty-work-directory> [$archive.tar.gz]" >&2
	exit 2
}

work=${1:-}
[ -n "$work" ] || usage
root=$(git rev-parse --show-toplevel)
out="$root/internal/scenario/testdata/released/v0.5.0"
mkdir -p "$work"
work=$(cd "$work" && pwd -P)
case "$work/" in "$root"/*) echo "the work directory must be outside the checkout" >&2; exit 2 ;; esac
[ -z "$(ls -A "$work")" ] || { echo "the work directory must be empty" >&2; exit 2; }

sum() { shasum -a 256 "$1" | cut -d' ' -f1; }

mkdir "$work/download" "$work/old" "$work/bin" "$work/tmp" "$work/world" "$work/home"
for config in "$work/home/.config" "$work/home/Library/Application Support"; do
	mkdir -p "$config/looptender"
	printf 'load:\n  defer_at: off\n' > "$config/looptender/admission.yaml"
done
if [ -n "${2:-}" ]; then
	cp "$2" "$work/download/$archive.tar.gz"
else
	gh release download v0.5.0 -R looptender/looptender -D "$work/download" -p "$archive.tar.gz"
fi
[ "$(sum "$work/download/$archive.tar.gz")" = "$archive_sha" ] || { echo "archive checksum does not match the published v0.5.0 $archive.tar.gz" >&2; exit 1; }
tar -xzf "$work/download/$archive.tar.gz" -C "$work/old" --strip-components 1 "$archive/keepgoing"
[ "$(sum "$work/old/keepgoing")" = "$binary_sha" ] || { echo "binary checksum does not match the published v0.5.0 executable" >&2; exit 1; }

go build -o "$work/bin/bb" "$root/internal/scenario/standin"
ln "$work/bin/bb" "$work/bin/claude"
ln "$work/bin/bb" "$work/bin/codex"
ln -s "$(command -v git)" "$work/bin/git"
project="$work/project"
lanes_project="$work/lanes-project"
for repo in "$project" "$lanes_project"; do
	mkdir "$repo"
	git -C "$repo" init -q
	git -C "$repo" -c commit.gpgsign=false -c user.name=Example -c user.email=example@example.com commit -q --allow-empty -m "test: initialize fictional project"
done

kg() {
	local thread=$1
	shift
	env -i PATH="$work/bin" HOME="$work/home" XDG_CONFIG_HOME="$work/home/.config" XDG_STATE_HOME="$work/home/.local/state" \
		TMPDIR="$work/tmp" LANG=C SCENARIO_WORLD="$work/world" BB_THREAD_ID="$thread" "$work/old/keepgoing" "$@"
}
show() { printf '{"thread":{"id":"%s","status":"%s"}}' "$1" "$2" > "$work/world/$1.show"; }
events() { printf '%s' "$2" > "$work/world/$1.log"; }
started='[{"seq":1,"type":"turn/started","createdAt":1772442060000,"data":{}}]'
failed='[{"seq":1,"type":"turn/started","createdAt":1772442060000,"data":{}},{"seq":2,"type":"provider/error","createdAt":1772442600000,"data":{"willRetry":false,"errorInfo":{"category":"unknown","httpStatusCode":null,"providerCode":"unknown"}}}]'
task="Finish the fictional example task and report what changed."

setup_bb() {
	local name=$1 thread=$2
	kg "" init --non-interactive --name "$name" --agent bb --thread "$thread" --provider claude-code \
		--project "$project" --directory "$work/loops/$name" --task "$task" --max-sends 20 >/dev/null 2>&1
	show "$thread" idle
	events "$thread" '[]'
}

cat > "$work/goal-1.json" <<'JSON'
{"title":"Fictional release notes","objectiveRefs":["private/objective.md"],"acceptanceRefs":["private/acceptance.md"]}
JSON
cat > "$work/goal-2.json" <<'JSON'
{"title":"Fictional release notes","objectiveRefs":["private/objective.md"],"acceptanceRefs":["private/acceptance.md","private/review.md"],"nextAction":{"summary":"Check the fictional notes","refs":["private/next-action.md"]}}
JSON

c() { echo "$work/loops/$1/looptender.yaml"; }

setup_bb bb-await thr_example_await
kg "" fallbacks add -c "$(c bb-await)" --non-interactive --agent bb --thread thr_example_await_fallback --provider codex --model example-model >/dev/null 2>&1
kg "" goal create -c "$(c bb-await)" --file "$work/goal-1.json" >/dev/null
goal=$(kg "" goal show -c "$(c bb-await)" --json | tr -d " \n" | sed -n 's/.*"id":"\(goal_[0-9a-f]*\)".*/\1/p')
kg "" goal revise -c "$(c bb-await)" --id "$goal" --revision 1 --file "$work/goal-2.json" >/dev/null
kg "" enable -c "$(c bb-await)" >/dev/null 2>&1
kg "" tick -c "$(c bb-await)" --now 2026-12-01T09:01:00Z >/dev/null
show thr_example_await active; events thr_example_await "$started"
kg "" tick -c "$(c bb-await)" --now 2026-12-01T09:06:00Z >/dev/null
show thr_example_await error; events thr_example_await "$failed"
kg "" tick -c "$(c bb-await)" --now 2026-12-01T09:11:00Z >/dev/null
kg "" tick -c "$(c bb-await)" --now 2026-12-01T09:12:00Z >/dev/null
kg "" await-user -c "$(c bb-await)" --note "Fictional: choose the release name" >/dev/null
kg "" tick -c "$(c bb-await)" --now 2026-12-01T09:20:00Z >/dev/null

setup_bb bb-paused thr_example_paused
kg "" enable -c "$(c bb-paused)" >/dev/null 2>&1
kg "" tick -c "$(c bb-paused)" --now 2026-12-01T09:01:00Z >/dev/null
show thr_example_paused active; events thr_example_paused "$started"
kg "" tick -c "$(c bb-paused)" --now 2026-12-01T09:06:00Z >/dev/null
kg "" pause -c "$(c bb-paused)" --note "Fictional: paused for a review" >/dev/null
kg "" tick -c "$(c bb-paused)" --now 2026-12-01T09:11:00Z >/dev/null

setup_bb bb-complete thr_example_complete
kg "" goal create -c "$(c bb-complete)" --file "$work/goal-1.json" >/dev/null
kg "" enable -c "$(c bb-complete)" >/dev/null 2>&1
kg "" tick -c "$(c bb-complete)" --now 2026-12-01T09:01:00Z >/dev/null
show thr_example_complete idle; events thr_example_complete "$started"
kg thr_example_complete complete -c "$(c bb-complete)" --note "Fictional task verified" >/dev/null
kg "" tick -c "$(c bb-complete)" --now 2026-12-01T09:11:00Z >/dev/null

setup_bb bb-active thr_example_active
kg "" enable -c "$(c bb-active)" >/dev/null 2>&1
kg "" tick -c "$(c bb-active)" --now 2026-12-01T09:01:00Z >/dev/null
show thr_example_active active; events thr_example_active "$started"
kg "" tick -c "$(c bb-active)" --now 2026-12-01T09:06:00Z >/dev/null

kg "" init --non-interactive --name headless-stopped --agent claude --project "$project" \
	--directory "$work/loops/headless-stopped" --task "$task" --max-sends 20 >/dev/null 2>&1
kg "" enable -c "$(c headless-stopped)" >/dev/null 2>&1
kg "" tick -c "$(c headless-stopped)" --now 2026-12-01T09:01:00Z >/dev/null
for _ in $(seq 100); do
	grep -q '"phase":"running"' "$work/loops/headless-stopped/state/targets/primary/turn.json" 2>/dev/null || break
	sleep 0.1
done
kg "" tick -c "$(c headless-stopped)" --now 2026-12-01T09:06:00Z >/dev/null
kg "" stop -c "$(c headless-stopped)" --note "Fictional: stopped by a person" >/dev/null
kg "" tick -c "$(c headless-stopped)" --now 2026-12-01T09:11:00Z >/dev/null

setup_bb bb-queued thr_example_queued
kg "" enable -c "$(c bb-queued)" >/dev/null 2>&1
kg "" tick -c "$(c bb-queued)" --now 2026-12-01T09:01:00Z >/dev/null
show thr_example_queued active; events thr_example_queued "$started"
kg "" tick -c "$(c bb-queued)" --now 2026-12-01T09:06:00Z >/dev/null

lanes="$work/loops/headless-lanes/state/native-lanes"
kg "" init --non-interactive --name headless-lanes --agent claude --project "$lanes_project" \
	--directory "$work/loops/headless-lanes" --task "$task" --max-sends 20 >/dev/null 2>&1
kg "" enable -c "$(c headless-lanes)" >/dev/null 2>&1
mkdir -m 700 "$lanes"
printf '%s\n' '{"version":1,"enabled":true,"maxActive":2,"maxPerDay":4,"lanes":[]}' > "$lanes/lanes.json"
chmod 600 "$lanes/lanes.json"
echo "Fictional brief: update the example docs page." > "$work/brief.md"
kg "" lanes spawn -c "$(c headless-lanes)" --id docs --route primary --repo "$lanes_project" --base HEAD --branch lt/docs --prompt-file "$work/brief.md" >/dev/null
for _ in $(seq 100); do
	[ -f "$lanes/docs/turn/exit" ] && break
	sleep 0.1
done
kg "" tick -c "$(c headless-lanes)" >/dev/null
for _ in $(seq 100); do
	[ -f "$work/loops/headless-lanes/state/targets/primary/exit" ] && break
	sleep 0.1
done
kg "" tick -c "$(c headless-lanes)" >/dev/null
kg "" pause -c "$(c headless-lanes)" --note "Fictional: paused after the first lane" >/dev/null
kg "" tick -c "$(c headless-lanes)" >/dev/null

mkdir -p "$work/accounts/claude-example"
kg "" accounts add --label "Example studio" --provider claude-code --selection explicit_directory \
	--account-dir "$work/accounts/claude-example" --workdir "$project" >/dev/null
mkdir -p "$work/accounts/grok-example"
kg "" accounts add --label "Example workshop" --provider cursor --selection explicit_directory \
	--account-dir "$work/accounts/grok-example" >/dev/null
for name in bb-await bb-paused bb-complete bb-active headless-stopped bb-queued headless-lanes; do
	kg "" registry add -c "$(c "$name")" >/dev/null
done

find "$work/loops" -name '*.lock' -delete
case "$(uname -s)" in
Darwin) accounts="$work/home/Library/Application Support/looptender/accounts" ;;
*) accounts="$work/home/.config/looptender/accounts" ;;
esac
rm -rf "${out:?}/loops" "${out:?}/accounts"
mkdir -p "$out/loops" "$out/accounts"
cp "$accounts/accounts.json" "$out/accounts/accounts.json"
for name in bb-await bb-paused bb-complete bb-active headless-stopped bb-queued headless-lanes; do
	cp -R "$work/loops/$name" "$out/loops/$name"
done
rm -rf "$out/loops/headless-lanes/state/native-lanes/docs/worktree"
grep -rl "$work" "$out/loops" "$out/accounts" | while read -r f; do
	LC_ALL=C sed -i.bak "s|$work|/fictional/upgrade|g" "$f" && rm "$f.bak"
done
for policy in "$out"/loops/*/prompt.md.wake-policy.json; do
	digest=$(sum "${policy%.wake-policy.json}")
	LC_ALL=C sed -i.bak "s|\"sha256\":\"[0-9a-f]*\"|\"sha256\":\"$digest\"|" "$policy" && rm "$policy.bak"
done
if grep -rl "$work" "$out/loops" "$out/accounts"; then
	echo "a fixture still names the work directory" >&2
	exit 1
fi
echo "v0.5.0 fixtures written; $(wc -l < "$work/world/sends.jsonl" | tr -d ' ') sends to stand-ins; work directory kept at $work"
