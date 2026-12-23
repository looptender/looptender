#!/bin/sh
exec smolvm machine exec -i --name "$1" -- sh -c '
  [ -f /work/turn.sh ] || exit 1
  mkdir -p /work/turn && cd /work/turn || exit 1
  if [ -f boot ] && [ ! -f exit ]; then exit 1; fi
  cat > prompt && [ -s prompt ] || exit 1
  rm -f exit pid
  cat /proc/sys/kernel/random/boot_id > boot || exit 1
  setsid sh /work/turn.sh </dev/null >/dev/null 2>&1 &
  echo $! > pid'
