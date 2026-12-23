#!/bin/sh
name=$1

info=$(smolvm --error-format json machine status --name "$name" --json 2>&1) || {
  case $info in
    *'"code":"NOT_FOUND"'*) exit 0 ;;
    *) exit 1 ;;
  esac
}

case $(printf '%s\n' "$info" | sed -n 's/^  "state": "\([a-z_]*\)".*/\1/p') in
  running) ;;
  stopped) exit 0 ;;
  *) exit 1 ;;
esac

exec smolvm machine exec --name "$name" -- sh -c '
  cd /work/turn 2>/dev/null || exit 0
  if [ ! -f boot ] || [ -f exit ]; then exit 0; fi
  now=$(cat /proc/sys/kernel/random/boot_id) || exit 1
  [ "$(cat boot)" = "$now" ] || exit 0
  pid=$(cat pid) && [ -n "$pid" ] || exit 1
  kill -s TERM -- "-$pid" 2>/dev/null
  tries=0
  while kill -s 0 -- "-$pid" 2>/dev/null && [ "$tries" -lt 5 ]; do
    sleep 1
    tries=$((tries + 1))
  done
  kill -s KILL -- "-$pid" 2>/dev/null
  [ -f exit ] || echo 0 > exit'
