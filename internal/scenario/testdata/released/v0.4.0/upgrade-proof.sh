#!/usr/bin/env bash
set -euo pipefail

work=${1:?usage: upgrade-proof.sh <work-directory written by generate.sh>}
work=$(cd "$work" && pwd -P)
root=$(git rev-parse --show-toplevel)
[ -x "$work/old/keepgoing" ] && [ -d "$work/loops/bb-active" ] || { echo "run generate.sh into $work first" >&2; exit 2; }
[ -f "$work/home/Library/Application Support/looptender/accounts/accounts.json" ] || { echo "no v0.4.0 accounts catalog in $work/home" >&2; exit 2; }
[ ! -e "$work/install" ] || { echo "$work/install exists: use a fresh generate.sh work directory" >&2; exit 2; }

loops="bb-await bb-paused bb-complete bb-active headless-stopped"
inst="$work/install"
accounts="$work/home/Library/Application Support/looptender/accounts"
report="$work/report.txt"
: > "$report"
failures=0

say() { printf '%s\n' "$*" | tee -a "$report"; }
pass() { say "PASS $*"; }
fail() { say "FAIL $*"; failures=$((failures + 1)); }
expect() { local what=$1; shift; if "$@"; then pass "$what"; else fail "$what"; fi; }
c() { echo "$work/loops/$1/looptender.yaml"; }
st() { echo "$work/loops/$1/state"; }
lt() {
	local thread=$1
	shift
	env -i PATH="$work/bin" HOME="$work/home" XDG_CONFIG_HOME="$work/home/.config" XDG_STATE_HOME="$work/home/.local/state" \
		TMPDIR="$work/tmp" LANG=C SCENARIO_WORLD="$work/world" BB_THREAD_ID="$thread" "$inst/bin/looptender" "$@"
}
run() { local out=$1; shift; set +e; lt "" "$@" > "$out.out" 2> "$out.err"; echo $? > "$out.code"; set -e; }
code() { cat "$1.code"; }
json() { python3 -I -c "import json,sys; d=json.load(open(sys.argv[1])); print(eval(sys.argv[2], {'d': d}))" "$@"; }
sends() { [ -f "$work/world/sends.jsonl" ] && wc -l < "$work/world/sends.jsonl" | tr -d ' ' || echo 0; }
install_build() {
	ln -sfn "builds/$1" "$inst/current.tmp"
	mv -fh "$inst/current.tmp" "$inst/current" 2>/dev/null || mv -Tf "$inst/current.tmp" "$inst/current"
}
adoption() { [ -f "$(st bb-active)/build-adoption.json" ] && json "$(st bb-active)/build-adoption.json" "d['outcome']" || echo none; }
nudge() { touch "$(st bb-active)/control.json"; }
ticks() { grep -c '"event":"tick"' "$(st bb-active)/runs.jsonl" || true; }
wait_for() {
	local what=$1 limit=$2
	shift 2
	for _ in $(seq "$limit"); do
		"$@" && return 0
		nudge
		sleep 1
	done
	return 1
}

mkdir -p "$work/out" "$inst/builds/v0.4.0" "$inst/builds/main" "$inst/bin"
cp "$work/old/keepgoing" "$inst/builds/v0.4.0/looptender"
(cd "$root" && go build -trimpath -ldflags "-X main.version=main-$(git rev-parse --short=12 HEAD)" -o "$inst/builds/main/looptender" ./cmd/looptender)
ln -s ../current/looptender "$inst/bin/looptender"
install_build v0.4.0
say "old: $(lt "" version) sha256 $(shasum -a 256 "$inst/builds/v0.4.0/looptender" | cut -d' ' -f1)"
say "old probe: $(lt "" __adopt-build --probe)"
say "new: $("$inst/builds/main/looptender" version) probe: $("$inst/builds/main/looptender" __adopt-build --probe)"

python3 -I - "$(c bb-active)" <<'PY'
import sys
p = sys.argv[1]
s = open(p).read()
s = s.replace("    daemon:\n        interval: 5m0s\n", "    daemon:\n        interval: 10s\n        control_poll: 200ms\n")
open(p, "w").write(s)
PY

for l in $loops; do
	run "$work/out/old-status-$l" status -c "$(c "$l")" --json
	cp "$(st "$l")/control.json" "$work/out/control-before-$l.json"
done

before_daemon=$(sends)
checks_before_daemon=$(ticks)
run "$work/out/start-old" start --background --json -c "$(c bb-active)"
expect "v0.4.0 daemon starts from the install layout" [ "$(code "$work/out/start-old")" = 0 ]
expect "v0.4.0 daemon runs a check" wait_for "first check" 30 sh -c "[ \$(grep -c '\"event\":\"tick\"' '$(st bb-active)/runs.jsonl') -gt $checks_before_daemon ]"
sleep 3
run "$work/out/shutdown-old" daemon-shutdown -c "$(c bb-active)"
expect "v0.4.0 daemon shuts down for the backup" [ "$(code "$work/out/shutdown-old")" = 0 ]
sleep 2
for l in $loops; do
	rm -rf "$work/backup/$l"
	mkdir -p "$work/backup"
	cp -Rp "$(st "$l")" "$work/backup/$l"
done
rm -rf "$work/backup/accounts"
cp -Rp "$accounts" "$work/backup/accounts"
say "backup taken of every state directory and the accounts directory with supervision stopped"

run "$work/out/start-old-2" start --background --json -c "$(c bb-active)"
expect "v0.4.0 daemon starts again" [ "$(code "$work/out/start-old-2")" = 0 ]
old_pid=$(json "$work/out/start-old-2.out" "d.get('pid') or d.get('PID')")
sleep 3
sent_before_install=$(sends)
say "sends before install: $sent_before_install (before the old daemon: $before_daemon)"

install_build main
expect "the daemon adopts the installed build" wait_for adopted 60 sh -c "[ \"\$(python3 -I -c \"import json;print(json.load(open('$(st bb-active)/build-adoption.json'))['outcome'])\" 2>/dev/null)\" = adopted ]"
cp "$(st bb-active)/build-adoption.json" "$work/out/build-adoption-adopted.json"
say "adoption record: $(cat "$work/out/build-adoption-adopted.json")"
checks_at_adoption=$(ticks)
expect "the adopted build runs a check" wait_for "check on new build" 30 sh -c "[ \$(grep -c '\"event\":\"tick\"' '$(st bb-active)/runs.jsonl') -gt $checks_at_adoption ]"
run "$work/out/new-status-active" status -c "$(c bb-active)" --json
lsof -p "$old_pid" -Fn > "$work/out/daemon-files.txt" 2>/dev/null || true
expect "the same process supervises after the switch, running the new build" grep -q "^n$inst/builds/main/looptender\$" "$work/out/daemon-files.txt"

for l in $loops; do
	run "$work/out/new-validate-$l" validate -c "$(c "$l")"
	run "$work/out/new-doctor-$l" doctor -c "$(c "$l")"
	run "$work/out/new-status-$l" status -c "$(c "$l")" --json
	run "$work/out/new-timeline-$l" timeline -c "$(c "$l")" --json --stale-after 87600h
	expect "$l: validate on the new build" [ "$(code "$work/out/new-validate-$l")" = 0 ]
	expect "$l: status on the new build" [ "$(code "$work/out/new-status-$l")" = 0 ]
	expect "$l: timeline on the new build" [ "$(code "$work/out/new-timeline-$l")" = 0 ]
	say "$l: doctor exit $(code "$work/out/new-doctor-$l"): $(grep -E '^(error|warn)' "$work/out/new-doctor-$l.out" | tr '\n' ';' | cut -c1-400)"
done
for l in bb-await bb-paused bb-complete headless-stopped; do
	run "$work/out/new-tick-$l" tick -c "$(c "$l")"
	expect "$l: a check on the new build exits 0" [ "$(code "$work/out/new-tick-$l")" = 0 ]
done
python3 -I - "$work" <<'PY' | tee -a "$report"
import json, sys
work = sys.argv[1]
want = {
    "bb-await": ("awaitingUser", "Fictional: choose the release name"),
    "bb-paused": ("paused", "Fictional: paused for a review"),
    "bb-complete": ("completed", "Fictional task verified"),
    "headless-stopped": ("stop", "Fictional: stopped by a person"),
}
bad = 0
for loop, (flag, note) in want.items():
    before = json.load(open(f"{work}/out/control-before-{loop}.json"))
    after = json.load(open(f"{work}/loops/{loop}/state/control.json"))
    kept = [k for k in before if k != "updatedAt" and before[k] != after.get(k)]
    ok = after.get(flag) is True and after.get("note") == note and not kept
    bad += not ok
    print(("PASS" if ok else "FAIL"), f"{loop}: {flag} and its note kept after the upgrade and a check; changed fields: {kept}")
    journal = json.load(open(f"{work}/loops/{loop}/state/incidents.json"))
    ok = journal.get("schemaVersion") == 15
    bad += not ok
    print(("PASS" if ok else "FAIL"), f"{loop}: incident journal schema {journal.get('schemaVersion')}, {len(journal.get('records', []))} records")
goal = json.load(open(f"{work}/loops/bb-await/state/goal.json"))
ok = [r["revision"] for r in goal["revisions"]] == [1, 2]
bad += not ok
print(("PASS" if ok else "FAIL"), "bb-await: goal keeps revisions 1 and 2")
complete = json.load(open(f"{work}/loops/bb-complete/state/control.json"))
ok = (complete.get("completion") or {}).get("goal_revision") == 1
bad += not ok
print(("PASS" if ok else "FAIL"), "bb-complete: completion record still names goal revision 1")
sys.exit(1 if bad else 0)
PY
[ "${PIPESTATUS[0]}" = 0 ] || failures=$((failures + 1))
expect "nothing was sent to an agent because of the upgrade" [ "$(sends)" = "$sent_before_install" ]

install_build v0.4.0
expect "the daemon refuses to move back to v0.4.0" wait_for refused 30 sh -c "[ \"\$(python3 -I -c \"import json;print(json.load(open('$(st bb-active)/build-adoption.json'))['outcome'])\" 2>/dev/null)\" = refused ]"
cp "$(st bb-active)/build-adoption.json" "$work/out/build-adoption-refused.json"
say "refusal record: $(cat "$work/out/build-adoption-refused.json")"
install_build main
sleep 2
run "$work/out/shutdown-new" daemon-shutdown -c "$(c bb-active)"
expect "the new build's daemon shuts down" [ "$(code "$work/out/shutdown-new")" = 0 ]
sleep 2
catalog_schema() { json "$accounts/accounts.json" "d['schemaVersion']"; }
run "$work/out/new-accounts-list" accounts list
expect "the new build lists the v0.4.0 catalog and keeps its schema" sh -c "[ $(code "$work/out/new-accounts-list") = 0 ] && [ $(catalog_schema) = $(json "$work/backup/accounts/accounts.json" "d['schemaVersion']") ]"
mkdir -p "$work/accounts/grok-example"
run "$work/out/new-accounts-add-grok" accounts add --label "Example foundry" --provider cursor --selection explicit_directory \
	--account-dir "$work/accounts/grok-example"
expect "the new build adds a Grok Build account with its own login folder" [ "$(code "$work/out/new-accounts-add-grok")" = 0 ]
expect "that account raises the accounts catalog to schema 3" [ "$(catalog_schema)" = 3 ]
cp "$accounts/accounts.json" "$work/out/accounts-schema3.json"

for l in $loops; do
	rm -rf "$work/upgraded/$l"
	mkdir -p "$work/upgraded"
	cp -Rp "$(st "$l")" "$work/upgraded/$l"
done
install_build v0.4.0
say "--- v0.4.0 on directories the new build wrote, without restoring the backup"
first() { cat "$@" 2>/dev/null | tr '\n' ' ' | cut -c1-300; }
for l in $loops; do
	run "$work/out/norestore-status-$l" status -c "$(c "$l")" --json
	run "$work/out/norestore-validate-$l" validate -c "$(c "$l")"
	run "$work/out/norestore-timeline-$l" timeline -c "$(c "$l")"
	say "$l: status exit $(code "$work/out/norestore-status-$l"), validate exit $(code "$work/out/norestore-validate-$l"), timeline exit $(code "$work/out/norestore-timeline-$l") $(first "$work/out/norestore-status-$l.err" "$work/out/norestore-timeline-$l.err")"
done
for l in bb-await bb-paused bb-active; do
	before=$(sends)
	run "$work/out/norestore-tick-$l" tick -c "$(c "$l")"
	say "$l: tick exit $(code "$work/out/norestore-tick-$l"), sent $(( $(sends) - before )) $(first "$work/out/norestore-tick-$l.err")"
done
expect "bb-active: the new build wrote childHashesKeyed" grep -q '"childHashesKeyed"' "$work/upgraded/bb-active/state.json"
if grep -q '"childHashesKeyed"' "$(st bb-active)/state.json"; then
	say "bb-active: v0.4.0 kept childHashesKeyed"
else
	say "bb-active: v0.4.0 dropped childHashesKeyed from state.json at its check"
fi
run "$work/out/norestore-accounts-list" accounts list
say "accounts: v0.4.0 accounts list exit $(code "$work/out/norestore-accounts-list") $(first "$work/out/norestore-accounts-list.err")"
expect "accounts: v0.4.0 refuses the schema-3 catalog and leaves it as it was" sh -c "[ $(code "$work/out/norestore-accounts-list") = 1 ] && grep -q 'catalog unavailable' '$work/out/norestore-accounts-list.err' && cmp -s '$work/out/accounts-schema3.json' '$accounts/accounts.json'"
run "$work/out/norestore-pause" pause -c "$(c bb-active)"
say "bb-active: pause exit $(code "$work/out/norestore-pause") $(first "$work/out/norestore-pause.err")"
claim="$work/local-claim"
rm -rf "$claim"
cp -Rp "$work/loops/bb-paused" "$claim"
LC_ALL=C sed -i.bak "s|$work/loops/bb-paused|$claim|" "$claim/looptender.yaml" && rm "$claim/looptender.yaml.bak"
printf '%s' '["looptender-control-local-v1",{"enabled":true,"paused":true,"stop":false,"awaitingUser":false,"updatedAt":"2026-12-12T00:00:00Z","ownership":{"kind":"local"}}]' > "$claim/state/control.json"
cp "$claim/state/control.json" "$work/out/local-claim-before.json"
before=$(sends)
for cmd in status tick pause resume; do
	run "$work/out/local-claim-$cmd" "$cmd" -c "$claim/looptender.yaml"
	say "local claim: v0.4.0 $cmd exit $(code "$work/out/local-claim-$cmd") $(first "$work/out/local-claim-$cmd.err")"
done
expect "local claim: v0.4.0 refuses every command, leaves control.json as it was and sends nothing" sh -c "[ $(code "$work/out/local-claim-tick") = 1 ] && [ $(code "$work/out/local-claim-pause") = 1 ] && cmp -s '$work/out/local-claim-before.json' '$claim/state/control.json' && [ \$(wc -l < '$work/world/sends.jsonl') = $before ]"

say "--- documented rollback: restore the backup, then v0.4.0"
for l in $loops; do
	rm -rf "$(st "$l")"
	cp -Rp "$work/backup/$l" "$(st "$l")"
done
rm -rf "$accounts"
cp -Rp "$work/backup/accounts" "$accounts"
run "$work/out/rollback-accounts-list" accounts list
expect "accounts: v0.4.0 lists the restored catalog" [ "$(code "$work/out/rollback-accounts-list")" = 0 ]
for l in $loops; do
	run "$work/out/rollback-status-$l" status -c "$(c "$l")" --json
	run "$work/out/rollback-timeline-$l" timeline -c "$(c "$l")" --json --stale-after 87600h
	expect "$l: v0.4.0 status after restore" [ "$(code "$work/out/rollback-status-$l")" = 0 ]
	expect "$l: v0.4.0 timeline after restore" [ "$(code "$work/out/rollback-timeline-$l")" = 0 ]
	expect "$l: holds as before the upgrade" cmp -s "$(st "$l")/control.json" "$work/backup/$l/control.json"
done
for l in bb-await bb-paused bb-complete headless-stopped; do
	before=$(sends)
	run "$work/out/rollback-tick-$l" tick -c "$(c "$l")"
	expect "$l: v0.4.0 check after restore exits 0 and sends nothing" [ "$(code "$work/out/rollback-tick-$l")" = 0 ] && [ "$(sends)" = "$before" ]
done
before=$(sends)
run "$work/out/start-rollback" start --background --json -c "$(c bb-active)"
expect "v0.4.0 daemon starts after the rollback" [ "$(code "$work/out/start-rollback")" = 0 ]
checks_at_rollback=$(ticks)
expect "v0.4.0 daemon checks after the rollback" wait_for "rollback check" 30 sh -c "[ \$(grep -c '\"event\":\"tick\"' '$(st bb-active)/runs.jsonl') -gt $checks_at_rollback ]"
run "$work/out/shutdown-rollback" daemon-shutdown -c "$(c bb-active)"
say "sends during the rolled-back daemon: $(( $(sends) - before ))"

say "--- $failures failure(s); outputs in $work/out"
[ "$failures" = 0 ]
