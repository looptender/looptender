#!/bin/sh
here=$(cd "$(dirname "$0")" && pwd) || exit 1
root=${DEMO_DIR:-${TMPDIR:-/tmp}/looptender-demo-run}
marker=$root/created-by-looptender-demo-run
config=$root/loop/looptender.yaml
pidfile=$root/supervisor.pid
loop=example-demo-loop

notice() {
  echo "SIMULATED: the agent is a stand-in script and every event is simulated. No provider, account or key is used."
}

fail() {
  echo "demo: $*" >&2
  exit 1
}

find_looptender() {
  if [ -n "$LOOPTENDER_BIN" ]; then
    [ -x "$LOOPTENDER_BIN" ] || fail "LOOPTENDER_BIN is not an executable file: $LOOPTENDER_BIN"
    bin=$LOOPTENDER_BIN
    return
  fi
  bin=$(command -v looptender || command -v keepgoing) ||
    fail "looptender is not on PATH; set LOOPTENDER_BIN to the executable"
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
  LOOPTENDER_NET_PROBE="test ! -e '$root/cues/network-cut'"
  export HOME XDG_CONFIG_HOME XDG_STATE_HOME LOOPTENDER_NET_PROBE
}

need_demo() {
  [ -f "$marker" ] || fail "no demo run in $root; run: $0 start"
  find_looptender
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
  find_looptender
  if [ -e "$root" ]; then
    fail "$root already exists; run: $0 remove (it removes only a folder this demo created), or set DEMO_DIR"
  fi
  mkdir -p "$root/home" "$root/bin" "$root/cues" "$root/project" || exit 1
  : >"$marker"
  scratch_env
  cp "$here/stand-in-agent.sh" "$root/bin/claude" && chmod 700 "$root/bin/claude" || exit 1
  cp "$here/tasks.txt" "$root/project/tasks.txt" || exit 1
  (
    cd "$root/project" &&
      git init -q &&
      git add tasks.txt &&
      git -c user.name="Example Person" -c user.email=person@example.com commit -q -m "chore: add the fictional task list"
  ) || fail "could not create the scratch project; is git installed?"
  PATH=$root/bin:$PATH "$bin" init --agent claude --non-interactive --name "$loop" \
    --directory "$root/loop" --project "$root/project" \
    --task "Work through tasks.txt, one step each turn. This is the Looptender demo run: the agent is a stand-in." \
    --interval 10s --backoff 10s --no-idle-spacing >"$root/init.log" 2>&1 ||
    fail "init failed; see $root/init.log"
  "$bin" enable -c "$config" >>"$root/init.log" 2>&1 || fail "enable failed; see $root/init.log"
  notice
  echo "Demo folder: $root"
  start_supervisor
  echo "Next: $0 watch | status | timeline --checks | steps | limit | network-cut | network-back | kill-supervisor | restart-supervisor | stop | remove"
}

steps_finished() {
  if [ -f "$root/project/done.txt" ]; then
    grep -c . "$root/project/done.txt"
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

last_step() {
  sleep 0.5
  grep finished "$root/stand-in.log" | tail -n 1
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
  echo "${DEMO_LIMIT_SECONDS:-30}" >"$root/cues/usage-limit"
  wait_until "Looptender records the limit" status_has '"resetsAt"'
  "$bin" status -c "$config" --json >"$root/play/held-status.json"
  show
  before=$(steps_finished)

  stage "Simulated crash: the supervisor is killed while the loop waits, then started again"
  stop_supervisor KILL
  echo "Killed supervisor process $pid without a clean shutdown."
  start_supervisor
  show

  stage "The reset passes and Looptender sends the agent back to work by itself"
  wait_until "a step is finished after the reset" more_steps_than "$before"
  last_step

  stage "Simulated network cut: the demo's connectivity check fails, and nothing is sent"
  : >"$root/cues/network-cut"
  wait_until "a check finds the network down" status_has 'network down'
  "$bin" status -c "$config" --json >"$root/play/cut-status.json"
  show
  before=$(steps_finished)

  stage "The network is back and the work goes on"
  rm -f "$root/cues/network-cut"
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
  echo "Supervisor stopped and the demo loop is stopped. The folder $root is kept; remove it with: $0 remove"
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
    tail -n 6 "$root/stand-in.log" 2>/dev/null
    echo
    echo "$(steps_finished) of $(grep -c . "$root/project/tasks.txt") steps finished. Control-C ends this view; the demo keeps running."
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
  cat "$root/stand-in.log" 2>/dev/null
  echo "$(steps_finished) of $(grep -c . "$root/project/tasks.txt") steps finished"
  ;;
limit)
  need_demo
  echo "${2:-90}" >"$root/cues/usage-limit"
  notice
  echo "Cue set: the stand-in answers its next turn with a simulated usage limit that resets ${2:-90} seconds later."
  ;;
network-cut)
  need_demo
  : >"$root/cues/network-cut"
  notice
  echo "Cue set: the demo's connectivity check now fails. Your real network is untouched."
  ;;
network-back)
  need_demo
  rm -f "$root/cues/network-cut"
  notice
  echo "Cue cleared: the demo's connectivity check passes again."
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
  echo "Supervisor stopped and the demo loop is stopped. The folder $root is kept; remove it with: $0 remove"
  ;;
remove)
  [ -e "$root" ] || exit 0
  [ -f "$marker" ] || fail "$root was not created by this demo; nothing removed"
  if supervisor_pid; then
    stop_supervisor TERM
  fi
  rm -rf "$root"
  echo "Removed $root"
  ;;
*)
  notice
  echo "usage: $0 play|start|watch|status|timeline|steps|limit [SECONDS]|network-cut|network-back|kill-supervisor|restart-supervisor|stop|remove"
  echo "The demo folder is DEMO_DIR, or looptender-demo-run in the temporary folder."
  exit 64
  ;;
esac
