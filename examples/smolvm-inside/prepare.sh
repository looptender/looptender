#!/bin/sh
set -eu

fail() {
  printf 'prepare: %s\n' "$1" >&2
  exit 1
}

if [ $# -lt 2 ] || [ $# -gt 3 ]; then
  echo 'usage: prepare.sh MACHINE LOOPTENDER_BINARY [USER]' >&2
  exit 2
fi
name=$1
binary=$2
user=${3:-looptender}
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)

case $user in
  root | '' | *[!a-z0-9_-]* | [!a-z_]*) fail "USER must be an unprivileged account name, not \"$user\"" ;;
esac
[ -f "$binary" ] && [ -r "$binary" ] || fail "no readable Looptender binary at $binary"
for helper in machine-init.sh as-user.sh set-up-loop.sh; do
  [ -f "$here/$helper" ] || fail "$helper is missing beside prepare.sh"
done

if command -v sha256sum >/dev/null 2>&1; then
  want=$(sha256sum "$binary" | cut -d' ' -f1)
else
  want=$(shasum -a 256 "$binary" | cut -d' ' -f1)
fi

info=$(smolvm --error-format json machine status --name "$name" --json 2>&1) ||
  fail "smolvm cannot read machine $name; create and start it first"
state=$(printf '%s\n' "$info" | sed -n 's/^  "state": "\([a-z_]*\)".*/\1/p')
[ "$state" = running ] || fail "machine $name is ${state:-in an unknown state}; start it first"

guest() {
  smolvm machine exec --name "$name" -- sh -c "$@"
}

guest_file() {
  smolvm machine exec -i --name "$name" -- sh -c \
    'set -eu; cat > "$1.new"; chmod 755 "$1.new"' "$1" "$2" <"$3"
}

guest '
  set -eu
  command -v apt-get >/dev/null 2>&1 || {
    echo "prepare: this example needs a Debian or Ubuntu image" >&2
    exit 1
  }
  printf "%s\n" "$1" > /etc/hostname
  missing=
  for package in systemd dbus dbus-user-session libpam-systemd procps ca-certificates git; do
    dpkg -s "$package" >/dev/null 2>&1 || missing="$missing $package"
  done
  if [ -n "$missing" ]; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq
    apt-get install -y -qq --no-install-recommends $missing >/dev/null
  fi
  id "$2" >/dev/null 2>&1 || useradd -m -s /bin/sh "$2"
  mkdir -p /etc/looptender-machine
  printf "%s\n" "$2" > /etc/looptender-machine/user
' packages "$name" "$user" || fail 'could not install packages or add the user'

guest_file binary /usr/local/bin/looptender "$binary" || fail 'could not copy the binary'
guest '
  set -eu
  got=$(sha256sum "$1.new" | cut -d" " -f1)
  if [ "$got" != "$2" ]; then
    rm -f "$1.new"
    echo "prepare: the copy in the machine does not match the binary" >&2
    exit 1
  fi
  if ! "$1.new" version; then
    rm -f "$1.new"
    echo "prepare: the binary does not run in this machine; use the Linux build for its architecture" >&2
    exit 1
  fi
  mv "$1.new" "$1"
  ln -sf looptender /usr/local/bin/keepgoing
' verify /usr/local/bin/looptender "$want" || fail 'the binary was not installed'

guest_file as-user /usr/local/bin/as-user "$here/as-user.sh" || fail 'could not copy as-user'
guest_file machine-init /usr/local/sbin/machine-init "$here/machine-init.sh" || fail 'could not copy machine-init'
guest_file set-up-loop /usr/local/bin/set-up-loop "$here/set-up-loop.sh" || fail 'could not copy set-up-loop'
guest '
  set -eu
  mv /usr/local/bin/as-user.new /usr/local/bin/as-user
  mv /usr/local/sbin/machine-init.new /usr/local/sbin/machine-init
  mv /usr/local/bin/set-up-loop.new /usr/local/bin/set-up-loop
' helpers || fail 'could not install the helpers'

guest '
  set -eu
  waited=0
  until manager=$(pgrep -o -x systemd) &&
    nsenter -t "$manager" -m -p systemctl is-system-running 2>/dev/null | grep -Eq "running|degraded"; do
    waited=$((waited + 1))
    if [ "$waited" -ge 60 ]; then
      echo "prepare: systemd did not start; create the machine with the command in docs/smolvm-inside.md, or stop and start it" >&2
      exit 1
    fi
    sleep 1
  done
  hostname "$(cat /etc/hostname)"
  nsenter -t "$manager" -m -p loginctl enable-linger "$1"
  uid=$(id -u "$1")
  waited=0
  until [ "$(nsenter -t "$manager" -m -p systemctl is-active "user@$uid" 2>/dev/null)" = active ]; do
    waited=$((waited + 1))
    if [ "$waited" -ge 30 ]; then
      echo "prepare: the user manager for $1 did not start" >&2
      exit 1
    fi
    sleep 1
  done
' linger "$user" || fail 'systemd or the user manager is not ready'

printf 'Machine %s is ready. Run Looptender in it as %s:\n' "$name" "$user"
printf '  smolvm machine exec --name %s -- as-user looptender version\n' "$name"
