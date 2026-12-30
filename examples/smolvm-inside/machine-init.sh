#!/bin/sh
unshare --pid --fork --mount-proc /lib/systemd/systemd &
trap 'kill -s RTMIN+4 "$(pgrep -o -x systemd)" 2>/dev/null' TERM INT
while kill -0 $! 2>/dev/null; do
  wait $! || true
done
