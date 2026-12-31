#!/bin/sh
set -eu

fail() {
  printf 'prepare-desktop: %s\n' "$1" >&2
  exit 1
}

if [ $# -ne 1 ]; then
  echo 'usage: prepare-desktop.sh MACHINE' >&2
  exit 2
fi
name=$1
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
units='desktop-display.service desktop-windows.service desktop-view.service'

for unit in $units; do
  [ -f "$here/$unit" ] || fail "$unit is missing beside prepare-desktop.sh"
done

info=$(smolvm --error-format json machine status --name "$name" --json 2>&1) ||
  fail "smolvm cannot read machine $name; create and start it first"
state=$(printf '%s\n' "$info" | sed -n 's/^  "state": "\([a-z_]*\)".*/\1/p')
[ "$state" = running ] || fail "machine $name is ${state:-in an unknown state}; start it first"

guest() {
  smolvm machine exec --name "$name" -- sh -c "$@"
}

guest_file() {
  smolvm machine exec -i --name "$name" -- sh -c \
    'set -eu; cat > "$1.new"; chmod 644 "$1.new"; mv "$1.new" "$1"' "$1" "$2" <"$3"
}

guest '
  set -eu
  [ -x /usr/local/bin/as-user ] && [ -r /etc/looptender-machine/user ]
' prepared || fail "machine $name was not prepared; run examples/smolvm-inside/prepare.sh first"

guest '
  set -eu
  missing=
  for package in xvfb openbox x11vnc xdotool ffmpeg chromium xterm fonts-dejavu-core; do
    dpkg -s "$package" >/dev/null 2>&1 || missing="$missing $package"
  done
  if [ -n "$missing" ]; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    apt-get install -y -qq --no-install-recommends $missing >/dev/null
  fi
  mkdir -p /etc/systemd/user
' packages || fail 'could not install the desktop packages; the machine must be allowed to reach its package hosts'

for unit in $units; do
  guest_file "$unit" "/etc/systemd/user/$unit" "$here/$unit" || fail "could not copy $unit"
done

guest '
  set -eu
  exec as-user sh -c "
    set -eu
    umask 077
    mkdir -p .config/desktop .config/environment.d
    if [ ! -s .config/desktop/view-password ]; then
      head -c 64 /dev/urandom | base64 | tr -dc a-zA-Z0-9 | cut -c1-8 > .config/desktop/view-password
    fi
    x11vnc -storepasswd \"\$(cat .config/desktop/view-password)\" .config/desktop/view-password.vnc >/dev/null 2>&1
    echo DISPLAY=:1 > .config/environment.d/desktop.conf
    systemctl --user set-environment DISPLAY=:1
  "
' session || fail 'could not write the viewing password or the display setting'

guest '
  set -eu
  exec as-user sh -c "
    set -eu
    systemctl --user daemon-reload
    systemctl --user enable --quiet desktop-display.service desktop-windows.service desktop-view.service
    systemctl --user restart desktop-display.service desktop-windows.service desktop-view.service
    waited=0
    until DISPLAY=:1 xdotool getdisplaygeometry >/dev/null 2>&1 &&
      [ \"\$(systemctl --user is-active desktop-windows.service)\" = active ] &&
      [ \"\$(systemctl --user is-active desktop-view.service)\" = active ]; do
      waited=\$((waited + 1))
      if [ \"\$waited\" -ge 30 ]; then
        echo \"prepare-desktop: the desktop did not start\" >&2
        exit 1
      fi
      sleep 1
    done
  "
' start || fail 'the desktop services did not start'

printf 'Machine %s has a desktop on display :1.\n' "$name"
printf 'Watch it from this computer at vnc://127.0.0.1:5901 if the machine publishes port 5901. Read the viewing password with:\n'
printf '  smolvm machine exec --name %s -- as-user cat .config/desktop/view-password\n' "$name"
