#!/bin/sh
name=$1

cannot_read() {
  exit 1
}

gone() {
  echo '{"state":"idle","gone":true}'
  exit 0
}

info=$(smolvm --error-format json machine status --name "$name" --json 2>&1) || {
  case $info in
    *'"code":"NOT_FOUND"'*) gone ;;
    *) cannot_read ;;
  esac
}

case $(printf '%s\n' "$info" | sed -n 's/^  "state": "\([a-z_]*\)".*/\1/p') in
  running) ;;
  paused) echo '{"state":"pending"}'; exit 0 ;;
  stopped) gone ;;
  *) cannot_read ;;
esac

answer=$(smolvm machine exec --name "$name" -- sh -c '
  [ -f /work/turn.sh ] || exit 1
  if ! cd /work/turn 2>/dev/null || [ ! -f boot ]; then
    echo "{\"state\":\"idle\"}"
    exit 0
  fi
  now=$(cat /proc/sys/kernel/random/boot_id) || exit 1
  alive=no
  if [ "$(cat boot)" = "$now" ] && kill -0 "$(cat pid)" 2>/dev/null; then alive=yes; fi
  if [ -f exit ]; then
    ended=$(stat -c %Y exit) || exit 1
    ago=$(( $(date +%s) - ended ))
    if [ -e /work/project/FINISHED ]; then
      echo "{\"state\":\"idle\",\"awaitingInput\":true,\"endedSecondsAgo\":$ago}"
    elif [ "$(cat exit)" = 0 ]; then
      echo "{\"state\":\"idle\",\"endedSecondsAgo\":$ago}"
    else
      echo "{\"state\":\"error\",\"errorClass\":\"unknown\",\"endedSecondsAgo\":$ago}"
    fi
  elif [ "$alive" = yes ]; then
    echo "{\"state\":\"active\"}"
  else
    echo "{\"state\":\"idle\",\"gone\":true}"
  fi' 2>/dev/null) || cannot_read

printf '%s\n' "$answer"
