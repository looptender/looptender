#!/bin/sh
here=$(cd "$(dirname "$0")" && pwd) || exit 1
root=${DEMO_DIR:-${TMPDIR:-/tmp}/looptender-demo-run}
marker=$root/created-by-looptender-demo-run
config=$root/loop/looptender.yaml
pidfile=$root/supervisor.pid
world=$root/world
loop=example-demo-loop

notice() {
  echo "REHEARSAL: the agent is a stand-in program and every event is simulated. No provider, account or key is used."
}

fail() {
  echo "demo: $*" >&2
  exit 1
}

build() {
  command -v go >/dev/null || fail "go is not on PATH; the rehearsal builds $2 from this checkout, or set $3 to a built one"
  (cd "$here/../.." && go build -o "$1" "$2") || fail "could not build $2"
}

scratch_env() {
  unset XDG_CACHE_HOME XDG_DATA_HOME CLAUDE_CONFIG_DIR
  for name in SESSION_DIR REGISTRY_DIR ROUTES_FILE CORTEX_ROOT NET_PROBE_URL WEBHOOK_URL WEBHOOK_SECRET; do
    unset "LOOPTENDER_$name" "KEEPGOING_$name"
  done
  unset KEEPGOING_NET_PROBE
  HOME=$root/home
  XDG_CONFIG_HOME=$root/home/.config
  XDG_STATE_HOME=$root/home/.local/state
  LOOPTENDER_NET_PROBE="test ! -e '$world/network-cut'"
  SCENARIO_WORLD=$world
  export HOME XDG_CONFIG_HOME XDG_STATE_HOME LOOPTENDER_NET_PROBE SCENARIO_WORLD
}

ignore_host_load() {
  case $(uname -s) in
  Darwin) settings="$HOME/Library/Application Support/looptender" ;;
  *) settings=$XDG_CONFIG_HOME/looptender ;;
  esac
  mkdir -p "$settings" && printf 'load:\n  defer_at: off\n' >"$settings/admission.yaml"
}

need_demo() {
  [ -f "$marker" ] || fail "no rehearsal in $root; run: $0 start"
  bin=$root/bin/looptender
  scratch_env
}

supervisor_pid() {
  [ -s "$pidfile" ] || return 1
  pid=$(cat "$pidfile")
  kill -0 "$pid" 2>/dev/null || return 1
  ps -p "$pid" -o args= | grep -qF "daemon -c $config"
}

start_supervisor() {
  if supervisor_pid; then
    fail "the supervisor is already running as process $pid"
  fi
  nohup "$bin" daemon -c "$config" >>"$root/supervisor.log" 2>&1 &
  echo $! >"$pidfile"
  echo "Supervisor started as process $(cat "$pidfile"); it checks every 10 seconds. Its output is in $root/supervisor.log"
}

stop_supervisor() {
  if ! supervisor_pid; then
    rm -f "$pidfile"
    return 0
  fi
  kill "-$1" "$pid" 2>/dev/null
  wait "$pid" 2>/dev/null
  tries=0
  while kill -0 "$pid" 2>/dev/null && [ "$tries" -lt 50 ]; do
    sleep 0.2
    tries=$((tries + 1))
  done
  if kill -0 "$pid" 2>/dev/null; then
    fail "process $pid did not end"
  fi
  rm -f "$pidfile"
}

start() {
  if [ -e "$root" ]; then
    fail "$root already exists; run: $0 remove (it removes only a folder this rehearsal created), or set DEMO_DIR"
  fi
  mkdir -p "$root/home" "$root/bin" "$world" "$root/project" || exit 1
  : >"$marker"
  bin=$root/bin/looptender
  if [ -n "$LOOPTENDER_BIN" ]; then
    cp "$LOOPTENDER_BIN" "$bin" || fail "LOOPTENDER_BIN cannot be copied: $LOOPTENDER_BIN"
  else
    build "$bin" ./cmd/looptender LOOPTENDER_BIN
  fi
  if [ -n "$DEMO_STAND_IN" ]; then
    cp "$DEMO_STAND_IN" "$root/bin/claude" || fail "DEMO_STAND_IN cannot be copied: $DEMO_STAND_IN"
  else
    build "$root/bin/claude" ./internal/scenario/standin DEMO_STAND_IN
  fi
  chmod 700 "$bin" "$root/bin/claude" || exit 1
  scratch_env
  ignore_host_load || fail "could not write the rehearsal's own load setting"
  cp "$here/tasks.txt" "$world/tasks.txt" || exit 1
  echo "${DEMO_STEP_SECONDS:-3}s" >"$world/turn.lasts"
  (
    cd "$root/project" &&
      git init -q &&
      git -c user.name="Example Person" -c user.email=person@example.com commit -q --allow-empty -m "chore: start the fictional project"
  ) || fail "could not create the scratch project; is git installed?"
  PATH=$root/bin:$PATH "$bin" init --agent claude --non-interactive --name "$loop" \
    --directory "$root/loop" --project "$root/project" \
    --task "Work through the fictional task list, one step each turn. This is a Looptender rehearsal: the agent is a stand-in." \
    --interval 10s --backoff 10s --no-idle-spacing >"$root/init.log" 2>&1 ||
    fail "init failed; see $root/init.log"
  "$bin" enable -c "$config" >>"$root/init.log" 2>&1 || fail "enable failed; see $root/init.log"
  notice
  echo "Rehearsal folder: $root"
  start_supervisor
  echo "Next: $0 watch | status | timeline --checks | steps | limit | network-cut | network-back | kill-supervisor | restart-supervisor | stop | remove"
}

set_limit() {
  echo "${1}s" >"$world/limit.lasts.new"
  mv "$world/limit.lasts.new" "$world/limit.lasts"
  rm -f "$world/limit.resets"
  echo limit >"$world/headless.mode"
}

steps_finished() {
  if [ -f "$world/done.txt" ]; then
    grep -c . "$world/done.txt"
  else
    echo 0
  fi
}

wait_until() {
  what=$1
  shift
  tries=0
  until "$@"; do
    tries=$((tries + 1))
    [ "$tries" -lt 240 ] || fail "gave up after a minute waiting until $what"
    sleep 0.25
  done
}

more_steps_than() {
  [ "$(steps_finished)" -gt "$1" ]
}

status_has() {
  "$bin" status -c "$config" --json 2>/dev/null | grep -q "$1"
}

limit_on_record() {
  "$bin" timeline -c "$config" --json --kind check 2>/dev/null | grep -q '"errorClass": "rate_limit"'
}

last_step() {
  tail -n 1 "$world/done.txt"
}

stage() {
  echo
  echo "== $1"
}

show() {
  "$bin" status -c "$config" | grep -E "^(summary|usage limit|daemon):"
}

play() {
  start
  mkdir -p "$root/play"
  stage "The stand-in agent works through its list, one step each turn"
  wait_until "the first step is finished" more_steps_than 0
  last_step

  stage "Simulated usage limit: the stand-in answers its next turn with a limit that resets in ${DEMO_LIMIT_SECONDS:-30} seconds"
  set_limit "${DEMO_LIMIT_SECONDS:-30}"
  wait_until "the check that saw the limit is on record" limit_on_record
  "$bin" status -c "$config" --json >"$root/play/held-status.json"
  show
  before=$(steps_finished)

  stage "Simulated crash: the supervisor is killed while the loop waits for the reset, then started again"
  stop_supervisor KILL
  echo "Killed supervisor process $pid without a clean shutdown."
  start_supervisor
  show

  stage "The reset passes and Looptender sends the stand-in back to work by itself"
  wait_until "a step is finished after the reset" more_steps_than "$before"
  last_step

  stage "Simulated network cut: the rehearsal's connectivity check fails, and nothing is sent"
  : >"$world/network-cut"
  wait_until "a check finds the network down" status_has 'network down'
  "$bin" status -c "$config" --json >"$root/play/cut-status.json"
  show
  before=$(steps_finished)

  stage "The network is back and the work goes on"
  rm -f "$world/network-cut"
  wait_until "a check sends a turn again" status_has '"reason": "idle"'
  wait_until "a step is finished after the cut" more_steps_than "$before"
  last_step

  stage "Stop"
  stop_supervisor TERM
  "$bin" stop -c "$config" >/dev/null 2>&1
  "$bin" status -c "$config" --json >"$root/play/final-status.json"
  "$bin" timeline -c "$config" --json --limit 320 >"$root/play/timeline.json"
  "$bin" timeline -c "$config" --checks
  echo
  notice
  echo "Supervisor stopped and the rehearsal loop is stopped. The folder $root is kept; remove it with: $0 remove"
}

case $root in
/*) ;;
*) fail "DEMO_DIR must be an absolute path: $root" ;;
esac

case ${1:-} in
start)
  start
  ;;
play)
  play
  ;;
status)
  need_demo
  notice
  shift
  "$bin" status -c "$config" "$@"
  ;;
watch)
  need_demo
  while :; do
    clear
    notice
    echo
    "$bin" status -c "$config" | grep -E "^(summary|usage limit|turn now|daemon):"
    echo
    tail -n 6 "$world/done.txt" 2>/dev/null
    echo
    echo "$(steps_finished) of $(grep -c . "$world/tasks.txt") steps finished. Control-C ends this view; the rehearsal keeps running."
    sleep 2
  done
  ;;
timeline)
  need_demo
  notice
  shift
  "$bin" timeline -c "$config" "$@"
  ;;
steps)
  need_demo
  notice
  cat "$world/done.txt" 2>/dev/null
  echo "$(steps_finished) of $(grep -c . "$world/tasks.txt") steps finished"
  ;;
limit)
  need_demo
  case ${2:-90} in
  *[!0-9]*) fail "limit takes a number of seconds" ;;
  esac
  set_limit "${2:-90}"
  notice
  echo "Cue set: the stand-in answers its next turn with a simulated usage limit that resets ${2:-90} seconds after that answer."
  ;;
network-cut)
  need_demo
  : >"$world/network-cut"
  notice
  echo "Cue set: the rehearsal's connectivity check now fails. Your real network is untouched."
  ;;
network-back)
  need_demo
  rm -f "$world/network-cut"
  notice
  echo "Cue cleared: the rehearsal's connectivity check passes again."
  ;;
kill-supervisor)
  need_demo
  supervisor_pid || fail "the supervisor is not running"
  stop_supervisor KILL
  notice
  echo "Killed supervisor process $pid without a clean shutdown. Bring it back with: $0 restart-supervisor"
  ;;
restart-supervisor)
  need_demo
  notice
  start_supervisor
  ;;
stop)
  need_demo
  stop_supervisor TERM
  "$bin" stop -c "$config" >/dev/null 2>&1
  echo "Supervisor stopped and the rehearsal loop is stopped. The folder $root is kept; remove it with: $0 remove"
  ;;
remove)
  [ -e "$root" ] || exit 0
  [ -f "$marker" ] || fail "$root was not created by this rehearsal; nothing removed"
  if supervisor_pid; then
    stop_supervisor TERM
  fi
  rm -rf "$root"
  echo "Removed $root"
  ;;
*)
  notice
  echo "usage: $0 play|start|watch|status|timeline|steps|limit [SECONDS]|network-cut|network-back|kill-supervisor|restart-supervisor|stop|remove"
  echo "The rehearsal folder is DEMO_DIR, or looptender-demo-run in the temporary folder."
  exit 64
  ;;
esac
