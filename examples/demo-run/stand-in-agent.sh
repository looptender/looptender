#!/bin/sh
root=$(cd "$(dirname "$0")/.." && pwd) || exit 1
cues=$root/cues
session=sess_example_demo_0001

if [ "$1" = --version ]; then
  echo "0.0.0 (stand-in agent of the Looptender demo run; not Claude Code)"
  exit 0
fi

cat >/dev/null
echo "$(date -u +%H:%M:%SZ) turn" >>"$root/stand-in.log"

now=$(date +%s)
if [ -e "$cues/usage-limit" ]; then
  seconds=$(cat "$cues/usage-limit")
  rm -f "$cues/usage-limit"
  case $seconds in
    '' | *[!0-9]*) seconds=90 ;;
  esac
  echo $((now + seconds)) >"$root/limit-until"
fi

if [ -s "$root/limit-until" ]; then
  until=$(cat "$root/limit-until")
  if [ "$now" -lt "$until" ]; then
    echo "$(date -u +%H:%M:%SZ) answered: simulated usage limit" >>"$root/stand-in.log"
    printf '{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%s}}\n' "$until"
    printf '{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"%s","api_error_status":429}\n' "$session"
    exit 1
  fi
  rm -f "$root/limit-until"
fi

cd "$root/project" || exit 1
total=$(grep -c . tasks.txt)
finished=0
if [ -f done.txt ]; then
  finished=$(grep -c . done.txt)
fi
if [ "$finished" -lt "$total" ]; then
  task=$(sed -n "$((finished + 1))p" tasks.txt)
  sleep "${DEMO_STEP_SECONDS:-3}"
  echo "$task" >>done.txt
  git add done.txt
  git -c user.name="Stand-in Agent" -c user.email=stand-in@example.com \
    commit -q -m "chore: finish step $((finished + 1)) of $total" || exit 1
  echo "$(date -u +%H:%M:%SZ) finished step $((finished + 1)) of $total: $task" >>"$root/stand-in.log"
fi

printf '{"type":"result","subtype":"success","is_error":false,"session_id":"%s","api_error_status":null,"stop_reason":"end_turn"}\n' "$session"
