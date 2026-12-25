#!/usr/bin/env bash
set -euo pipefail

work=${1:?usage: upgrade-proof.sh <work-directory written by generate.sh> [new executable]}
work=$(cd "$work" && pwd -P)
candidate=${2:-}
[ -z "$candidate" ] || { [ -f "$candidate" ] && [ -x "$candidate" ]; } || { echo "$candidate is not an executable file" >&2; exit 2; }
root=$(git rev-parse --show-toplevel)
[ -x "$work/old/keepgoing" ] && [ -d "$work/loops/bb-active" ] || { echo "run generate.sh into $work first" >&2; exit 2; }
case "$(uname -s)" in
Darwin) accounts="$work/home/Library/Application Support/looptender/accounts" ;;
*) accounts="$work/home/.config/looptender/accounts" ;;
esac
[ -f "$accounts/accounts.json" ] || { echo "no v0.5.0 accounts catalog in $work/home" >&2; exit 2; }
[ ! -e "$work/install" ] || { echo "$work/install exists: use a fresh generate.sh work directory" >&2; exit 2; }

loops="bb-await bb-paused bb-complete bb-active headless-stopped bb-queued headless-lanes"
held="bb-await bb-paused bb-complete headless-stopped headless-lanes"
inst="$work/install"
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
		TMPDIR="$work/tmp" LANG=C SCENARIO_WORLD="$work/world" BB_THREAD_ID="$thread" "${program:-$inst/bin/looptender}" "$@"
}
run() { local out=$1; shift; set +e; lt "" "$@" > "$out.out" 2> "$out.err"; echo $? > "$out.code"; set -e; }
run_build() { local program="$inst/builds/$1/looptender"; shift; run "$@"; }
shut_down() {
	for _ in $(seq 20); do
		run "$1" daemon-shutdown -c "$(c bb-active)"
		[ "$(code "$1")" = 0 ] && return 0
		sleep 0.5
	done
}
refused_shutdowns() {
	local build=$1 out=$2 refusals=0
	for _ in $(seq 40); do
		run_build "$build" "$out" daemon-shutdown -c "$(c bb-active)"
		case "$(code "$out")" in
		1) grep -q '^shutdown refused' "$out.err" "$out.out" -h && refusals=$((refusals + 1)) ;;
		75) ;;
		*) return 0 ;;
		esac
		[ "$refusals" -lt 5 ] || { echo 5 > "$out.refusals"; return 0; }
		sleep 0.5
	done
}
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
running_file() {
	if [ -e "/proc/$1/exe" ]; then
		readlink "/proc/$1/exe"
	else
		lsof -a -p "$1" -d txt -Fn 2>/dev/null | sed -n 's/^n//p'
	fi
}
lanes_version() { json "$(st headless-lanes)/native-lanes/lanes.json" "d['version']"; }
queue_skips() { json "$(st bb-queued)/state.json" "d.get('queueDeferrals', 0)"; }
catalog_schema() { json "$accounts/accounts.json" "d['schemaVersion']"; }
wait_for() {
	local what=$1 limit=$2
	shift 2
	for _ in $(seq "$limit"); do
		"$@" && return 0
		nudge
		sleep 0.5
	done
	return 1
}

mkdir -p "$work/out" "$inst/builds/v0.5.0" "$inst/builds/main" "$inst/bin"
cp "$work/old/keepgoing" "$inst/builds/v0.5.0/looptender"
if [ -n "$candidate" ]; then
	cp "$candidate" "$inst/builds/main/looptender"
else
	(cd "$root" && go build -trimpath -ldflags "-X main.version=main-$(git rev-parse --short=12 HEAD)" -o "$inst/builds/main/looptender" ./cmd/looptender)
fi
ln -s ../current/looptender "$inst/bin/looptender"
install_build v0.5.0
say "old: $(lt "" version) sha256 $(shasum -a 256 "$inst/builds/v0.5.0/looptender" | cut -d' ' -f1)"
say "old probe: $(lt "" __adopt-build --probe)"
say "new: $("$inst/builds/main/looptender" version) sha256 $(shasum -a 256 "$inst/builds/main/looptender" | cut -d' ' -f1) probe: $("$inst/builds/main/looptender" __adopt-build --probe)"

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
expect "v0.5.0 daemon starts from the install layout" [ "$(code "$work/out/start-old")" = 0 ]
expect "v0.5.0 daemon runs a check" wait_for "first check" 60 sh -c "[ \$(grep -c '\"event\":\"tick\"' '$(st bb-active)/runs.jsonl') -gt $checks_before_daemon ]"
sleep 1
shut_down "$work/out/shutdown-old"
expect "v0.5.0 daemon shuts down for the backup" [ "$(code "$work/out/shutdown-old")" = 0 ]
sleep 1
for l in $loops; do
	rm -rf "$work/backup/$l"
	mkdir -p "$work/backup"
	cp -Rp "$(st "$l")" "$work/backup/$l"
done
rm -rf "$work/backup/accounts"
cp -Rp "$accounts" "$work/backup/accounts"
say "backup taken of every state directory and the accounts directory with supervision stopped"

say "--- documented order: stopped with v0.5.0, copied, then installed"
install_build main
checks_before_fresh=$(ticks)
sent_before_fresh=$(sends)
run "$work/out/start-fresh" start --background --json -c "$(c bb-active)"
expect "the new build's daemon starts on the state v0.5.0 left stopped" [ "$(code "$work/out/start-fresh")" = 0 ]
expect "that daemon runs a check" wait_for "check on new build after a stop" 60 sh -c "[ \$(grep -c '\"event\":\"tick\"' '$(st bb-active)/runs.jsonl') -gt $checks_before_fresh ]"
sleep 1
shut_down "$work/out/shutdown-fresh"
expect "the new build shuts down the daemon it started" [ "$(code "$work/out/shutdown-fresh")" = 0 ]
expect "the documented order sends nothing" [ "$(sends)" = "$sent_before_fresh" ]
sleep 1
rm -rf "$(st bb-active)"
cp -Rp "$work/backup/bb-active" "$(st bb-active)"
install_build v0.5.0

say "--- installed first: v0.5.0 is still running"
run "$work/out/start-old-2" start --background --json -c "$(c bb-active)"
expect "v0.5.0 daemon starts again" [ "$(code "$work/out/start-old-2")" = 0 ]
old_pid=$(json "$work/out/start-old-2.out" "d.get('pid') or d.get('PID')")
sleep 1
sent_before_install=$(sends)
say "sends before install: $sent_before_install (before the old daemon: $before_daemon)"

refused_shutdowns main "$work/out/shutdown-crossed"
say "installed first: the new build's daemon-shutdown exit $(code "$work/out/shutdown-crossed"): $(cat "$work/out/shutdown-crossed.out" "$work/out/shutdown-crossed.err" | tr '\n' ' ' | cut -c1-600)"
expect "installed first: the new build's daemon-shutdown is refused five times with exit 1 and v0.5.0 keeps running" sh -c "[ -f '$work/out/shutdown-crossed.refusals' ] && kill -0 $old_pid"
install_build main
expect "the daemon adopts the installed build" wait_for adopted 120 sh -c "[ \"\$(python3 -I -c \"import json;print(json.load(open('$(st bb-active)/build-adoption.json'))['outcome'])\" 2>/dev/null)\" = adopted ]"
cp "$(st bb-active)/build-adoption.json" "$work/out/build-adoption-adopted.json"
say "adoption record: $(cat "$work/out/build-adoption-adopted.json")"
checks_at_adoption=$(ticks)
expect "the adopted build runs a check" wait_for "check on new build" 60 sh -c "[ \$(grep -c '\"event\":\"tick\"' '$(st bb-active)/runs.jsonl') -gt $checks_at_adoption ]"
run "$work/out/new-status-active" status -c "$(c bb-active)" --json
running_file "$old_pid" > "$work/out/daemon-files.txt" || true
expect "the same process supervises after the switch, running the new build" grep -qx "$inst/builds/main/looptender" "$work/out/daemon-files.txt"
refused_shutdowns v0.5.0 "$work/out/shutdown-crossed-2"
say "after the adoption: v0.5.0's daemon-shutdown exit $(code "$work/out/shutdown-crossed-2"): $(cat "$work/out/shutdown-crossed-2.out" "$work/out/shutdown-crossed-2.err" | tr '\n' ' ' | cut -c1-600)"
expect "after the adoption: v0.5.0's daemon-shutdown is refused five times with exit 1 and the daemon keeps running" sh -c "[ -f '$work/out/shutdown-crossed-2.refusals' ] && kill -0 $old_pid"

for l in $loops; do
	run "$work/out/new-validate-$l" validate -c "$(c "$l")" &
	run "$work/out/new-doctor-$l" doctor -c "$(c "$l")" &
	run "$work/out/new-status-$l" status -c "$(c "$l")" --json &
	run "$work/out/new-timeline-$l" timeline -c "$(c "$l")" --json --stale-after 87600h &
	wait
	expect "$l: validate on the new build" [ "$(code "$work/out/new-validate-$l")" = 0 ]
	expect "$l: status on the new build" [ "$(code "$work/out/new-status-$l")" = 0 ]
	expect "$l: timeline on the new build" [ "$(code "$work/out/new-timeline-$l")" = 0 ]
	say "$l: doctor exit $(code "$work/out/new-doctor-$l"): $(grep '^verdict:' "$work/out/new-doctor-$l.out")"
done
for l in $held; do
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
    "headless-lanes": ("paused", "Fictional: paused after the first lane"),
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
expect "headless-lanes: the lanes record stays at version 1 until a new lane starts" cmp -s "$(st headless-lanes)/native-lanes/lanes.json" "$work/backup/headless-lanes/native-lanes/lanes.json"
expect "accounts: the catalog is unchanged by the upgrade" cmp -s "$accounts/accounts.json" "$work/backup/accounts/accounts.json"

say "--- what the new build writes that v0.5.0 does not read"
printf '{"thread":{"id":"thr_example_queued","status":"active","queuedMessageCount":1}}' > "$work/world/thr_example_queued.show"
before=$(sends)
run "$work/out/new-tick-queued" tick -c "$(c bb-queued)"
expect "bb-queued: the new build skips the stall nudge, sends nothing and saves the skip" [ "$(code "$work/out/new-tick-queued") $(queue_skips) $(( $(sends) - before ))" = "0 1 0" ]
run "$work/out/new-tick-queued-2" tick -c "$(c bb-queued)"
expect "bb-queued: the new build keeps the saved skip at its next check" [ "$(code "$work/out/new-tick-queued-2") $(queue_skips)" = "0 1" ]
echo "Fictional brief: check the example docs page." > "$work/brief-2.md"
for _ in $(seq 30); do
	run "$work/out/new-lanes-spawn" lanes spawn -c "$(c headless-lanes)" --id tests --route primary --repo "$work/lanes-project" --base HEAD --branch lt/tests --prompt-file "$work/brief-2.md"
	[ "$(code "$work/out/new-lanes-spawn")" = 75 ] || break
	sleep 1
done
expect "headless-lanes: the first new lane raises the lanes record to version 2" [ "$(code "$work/out/new-lanes-spawn") $(lanes_version)" = "0 2" ]
for _ in $(seq 100); do
	[ -f "$(st headless-lanes)/native-lanes/tests/turn/exit" ] && break
	sleep 0.1
done

install_build v0.5.0
expect "the daemon refuses to move back to v0.5.0" wait_for refused 60 sh -c "[ \"\$(python3 -I -c \"import json;print(json.load(open('$(st bb-active)/build-adoption.json'))['outcome'])\" 2>/dev/null)\" = refused ]"
cp "$(st bb-active)/build-adoption.json" "$work/out/build-adoption-refused.json"
say "refusal record: $(cat "$work/out/build-adoption-refused.json")"
install_build main
sleep 1
shut_down "$work/out/shutdown-new"
expect "the new build's daemon shuts down" [ "$(code "$work/out/shutdown-new")" = 0 ]
sleep 1
old_accounts() {
	install_build v0.5.0
	run "$1" accounts list
	install_build main
}
refused() { [ "$(code "$1")" = 1 ] && grep -q 'catalog unavailable' "$1.err"; }
run "$work/out/new-accounts-list" accounts list
expect "accounts: the new build lists the v0.5.0 catalog and keeps schema 3" [ "$(code "$work/out/new-accounts-list") $(catalog_schema)" = "0 3" ]
python3 -I - "$accounts/accounts.json" <<'PY'
import json, sys
p = sys.argv[1]
d = json.load(open(p))
d["schemaVersion"] = 4
d["entries"][0]["defaultLogin"] = True
open(p, "w").write(json.dumps(d, separators=(",", ":")) + "\n")
PY
run "$work/out/new-default-login" accounts default-login --json
expect "accounts: the new build reads a schema 4 catalog with a marked default login" grep -q '"outcome":"marked"' "$work/out/new-default-login.out"
cp "$accounts/accounts.json" "$work/out/accounts-schema4.json"
old_accounts "$work/out/schema4-old-list"
expect "accounts: v0.5.0 refuses the schema 4 catalog" refused "$work/out/schema4-old-list"
expect "accounts: v0.5.0 leaves the schema 4 catalog as it was" cmp -s "$work/out/accounts-schema4.json" "$accounts/accounts.json"
run "$work/out/new-default-login-clear" accounts default-login --clear
expect "accounts: clearing the mark on the new build returns the catalog to schema 3" [ "$(code "$work/out/new-default-login-clear") $(catalog_schema)" = "0 3" ]
old_accounts "$work/out/schema4-cleared-old-list"
expect "accounts: v0.5.0 lists the catalog once the mark is cleared" [ "$(code "$work/out/schema4-cleared-old-list")" = 0 ]
set_billing() {
	local out=$1
	shift
	run "$out" accounts update --id "$(json "$accounts/accounts.json" "d['entries'][0]['id']")" --expect "$(json "$accounts/accounts.json" "d['entries'][0]['revision']")" \
		--label "Example studio" --provider claude-code --selection explicit_directory --account-dir "$work/accounts/claude-example" --workdir "$work/project" "$@"
}
set_billing "$work/out/new-accounts-metered" --billing metered --key-source tool_store
expect "accounts: a metered account raises the catalog to schema 5" [ "$(code "$work/out/new-accounts-metered") $(catalog_schema)" = "0 5" ]
old_accounts "$work/out/schema5-first-old-list"
expect "accounts: v0.5.0 refuses the schema 5 catalog" refused "$work/out/schema5-first-old-list"
set_billing "$work/out/new-accounts-subscription" --billing subscription
expect "accounts: setting the account back to subscription returns the catalog to schema 3" [ "$(code "$work/out/new-accounts-subscription") $(catalog_schema)" = "0 3" ]
old_accounts "$work/out/schema5-cleared-old-list"
expect "accounts: v0.5.0 lists the catalog once no account is metered" [ "$(code "$work/out/schema5-cleared-old-list")" = 0 ]
set_billing "$work/out/new-accounts-metered-2" --billing metered --key-source tool_store
expect "accounts: the catalog is left at schema 5 for the rollback" [ "$(code "$work/out/new-accounts-metered-2") $(catalog_schema)" = "0 5" ]
cp "$accounts/accounts.json" "$work/out/accounts-schema5.json"

for l in $loops; do
	rm -rf "$work/upgraded/$l"
	mkdir -p "$work/upgraded"
	cp -Rp "$(st "$l")" "$work/upgraded/$l"
done
install_build v0.5.0
say "--- v0.5.0 on directories the new build wrote, without restoring the backup"
first() { cat "$@" 2>/dev/null | tr '\n' ' ' | cut -c1-300; }
for l in $loops; do
	run "$work/out/norestore-status-$l" status -c "$(c "$l")" --json &
	run "$work/out/norestore-validate-$l" validate -c "$(c "$l")" &
	run "$work/out/norestore-timeline-$l" timeline -c "$(c "$l")" &
	wait
	say "$l: status exit $(code "$work/out/norestore-status-$l"), validate exit $(code "$work/out/norestore-validate-$l"), timeline exit $(code "$work/out/norestore-timeline-$l") $(first "$work/out/norestore-status-$l.err" "$work/out/norestore-timeline-$l.err")"
done
for l in bb-await bb-paused bb-active; do
	before=$(sends)
	run "$work/out/norestore-tick-$l" tick -c "$(c "$l")"
	say "$l: tick exit $(code "$work/out/norestore-tick-$l"), sent $(( $(sends) - before )) $(first "$work/out/norestore-tick-$l.err")"
done
before=$(sends)
expect "bb-queued: the saved skip is there before v0.5.0 runs" [ "$(queue_skips)" = 1 ]
run "$work/out/norestore-tick-queued" tick -c "$(c bb-queued)"
expect "bb-queued: v0.5.0 does not refuse the state and drops the saved skip at its next check" [ "$(code "$work/out/norestore-tick-queued") $(queue_skips)" = "0 0" ]
say "bb-queued: v0.5.0 sent $(( $(sends) - before )) with a message still queued: $(first "$work/out/norestore-tick-queued.out")"
cp "$(st headless-lanes)/native-lanes/lanes.json" "$work/out/lanes-version2.json"
run "$work/out/norestore-lanes-list" lanes list -c "$(c headless-lanes)"
expect "headless-lanes: v0.5.0 cannot read the version 2 lanes record" sh -c "[ $(code "$work/out/norestore-lanes-list") = 1 ] && grep -q 'unreadable or from a newer build' '$work/out/norestore-lanes-list.err'"
run "$work/out/norestore-lanes-resume" resume -c "$(c headless-lanes)"
before=$(sends)
run "$work/out/norestore-tick-lanes" tick -c "$(c headless-lanes)"
say "headless-lanes: after resume, tick exit $(code "$work/out/norestore-tick-lanes"): $(first "$work/out/norestore-tick-lanes.out" "$work/out/norestore-tick-lanes.err")"
expect "headless-lanes: v0.5.0 does not wake the resumed loop and leaves the lanes record as it was" sh -c "[ $(sends) = $before ] && cmp -s '$work/out/lanes-version2.json' '$(st headless-lanes)/native-lanes/lanes.json'"
run "$work/out/norestore-accounts-list" accounts list
expect "accounts: v0.5.0 refuses the schema 5 catalog and leaves it as it was" sh -c "[ $(code "$work/out/norestore-accounts-list") = 1 ] && grep -q 'catalog unavailable' '$work/out/norestore-accounts-list.err' && cmp -s '$work/out/accounts-schema5.json' '$accounts/accounts.json'"
run "$work/out/norestore-pause" pause -c "$(c bb-active)"
say "bb-active: pause exit $(code "$work/out/norestore-pause") $(first "$work/out/norestore-pause.err")"

say "--- documented rollback: restore the backup, then v0.5.0"
for l in $loops; do
	rm -rf "$(st "$l")"
	cp -Rp "$work/backup/$l" "$(st "$l")"
done
rm -rf "$accounts"
cp -Rp "$work/backup/accounts" "$accounts"
run "$work/out/rollback-accounts-list" accounts list
expect "accounts: v0.5.0 lists the restored catalog" [ "$(code "$work/out/rollback-accounts-list")" = 0 ]
for l in $loops; do
	run "$work/out/rollback-status-$l" status -c "$(c "$l")" --json &
	run "$work/out/rollback-timeline-$l" timeline -c "$(c "$l")" --json --stale-after 87600h &
	wait
	expect "$l: v0.5.0 status after restore" [ "$(code "$work/out/rollback-status-$l")" = 0 ]
	expect "$l: v0.5.0 timeline after restore" [ "$(code "$work/out/rollback-timeline-$l")" = 0 ]
	expect "$l: holds as before the upgrade" cmp -s "$(st "$l")/control.json" "$work/backup/$l/control.json"
done
for l in $held; do
	before=$(sends)
	run "$work/out/rollback-tick-$l" tick -c "$(c "$l")"
	expect "$l: v0.5.0 check after restore exits 0 and sends nothing" [ "$(code "$work/out/rollback-tick-$l") $(( $(sends) - before ))" = "0 0" ]
done
run "$work/out/rollback-lanes-list" lanes list -c "$(c headless-lanes)"
expect "headless-lanes: v0.5.0 lists the restored version 1 lanes record" [ "$(code "$work/out/rollback-lanes-list") $(lanes_version)" = "0 1" ]
run "$work/out/rollback-lanes-resume" resume -c "$(c headless-lanes)"
before=$(sends)
run "$work/out/rollback-tick-lanes-resumed" tick -c "$(c headless-lanes)"
for _ in $(seq 50); do
	[ "$(sends)" -gt "$before" ] && break
	sleep 0.1
done
expect "headless-lanes: v0.5.0 wakes the resumed loop once its lanes record is restored" [ "$(code "$work/out/rollback-tick-lanes-resumed") $(( $(sends) - before ))" = "0 1" ]
run "$work/out/rollback-tick-queued" tick -c "$(c bb-queued)"
expect "bb-queued: v0.5.0 checks the restored state" [ "$(code "$work/out/rollback-tick-queued") $(queue_skips)" = "0 0" ]
before=$(sends)
run "$work/out/start-rollback" start --background --json -c "$(c bb-active)"
expect "v0.5.0 daemon starts after the rollback" [ "$(code "$work/out/start-rollback")" = 0 ]
checks_at_rollback=$(ticks)
expect "v0.5.0 daemon checks after the rollback" wait_for "rollback check" 60 sh -c "[ \$(grep -c '\"event\":\"tick\"' '$(st bb-active)/runs.jsonl') -gt $checks_at_rollback ]"
shut_down "$work/out/shutdown-rollback"
say "sends during the rolled-back daemon: $(( $(sends) - before ))"

say "--- $failures failure(s); outputs in $work/out"
[ "$failures" = 0 ]
