#!/bin/sh
set -eu

fail() {
  printf 'as-user: %s\n' "$1" >&2
  exit 1
}

user=$(cat /etc/looptender-machine/user 2>/dev/null) || fail 'this machine was not prepared; run prepare.sh first'
manager=$(pgrep -o -x systemd) || fail 'systemd is not running in this machine'
uid=$(id -u "$user")
gid=$(id -g "$user")
home=$(getent passwd "$user" | cut -d: -f6)
[ $# -gt 0 ] || set -- sh

exec nsenter -t "$manager" -m -p \
  setpriv --reuid "$uid" --regid "$gid" --init-groups \
  env -i HOME="$home" USER="$user" LOGNAME="$user" TERM="${TERM:-dumb}" \
  PATH=/usr/local/bin:/usr/bin:/bin \
  XDG_RUNTIME_DIR="/run/user/$uid" \
  DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$uid/bus" \
  sh -c 'cd "$HOME" && exec "$@"' as-user "$@"
