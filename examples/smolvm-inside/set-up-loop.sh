#!/bin/sh
set -eu

fail() {
  printf 'set-up-loop: %s\n' "$1" >&2
  exit 1
}

if [ $# -lt 2 ]; then
  echo 'usage: set-up-loop LOOP CHECK [init arguments]' >&2
  echo '  CHECK is an https:// address this machine can reach, "off", or "default"' >&2
  exit 2
fi
name=$1
check=$2
shift 2

case $name in
  '' | *[!A-Za-z0-9._-]* | [!A-Za-z0-9]*) fail "LOOP must be a plain loop name, not \"$name\"" ;;
esac
case $check in
  off | default) ;;
  https://*[!A-Za-z0-9:/._~%?=\&-]*) fail 'CHECK has a character an address cannot have here' ;;
  https://?*) ;;
  *) fail 'CHECK must be an https:// address, "off" or "default"' ;;
esac
[ "$(id -u)" != 0 ] || fail 'run it through as-user, not as root'

config=${XDG_CONFIG_HOME:-$HOME/.config}/looptender/loops/$name/looptender.yaml
[ ! -e "$config" ] || fail "loop $name already has a configuration at $config"

looptender init --non-interactive --name "$name" "$@" || fail 'init did not create the loop'
[ -f "$config" ] || fail "init wrote no configuration at $config"

if [ "$check" != default ]; then
  if grep -Eq '^[[:space:]]+network:' "$config"; then
    fail "$config already has a network setting; edit it yourself"
  fi
  if [ "$check" = off ]; then
    setting='check: "off"'
  else
    setting="url: $check"
  fi
  awk -v setting="$setting" '
    { print }
    /^loop:[[:space:]]*$/ && !added {
      if ((getline following) > 0) {
        indent = following
        sub(/[^ ].*/, "", indent)
        if (indent == "") indent = "    "
        print indent "network:"
        print indent indent setting
        print following
        added = 1
      }
    }
    END { if (!added) exit 1 }
  ' "$config" >"$config.new" || {
    rm -f "$config.new"
    fail "found no loop: section in $config"
  }
  mv "$config.new" "$config"
fi

finish="then run enable and service install yourself with -c $config"
looptender doctor -c "$config" || fail "doctor found a problem, so the loop is not enabled; fix it, $finish"
looptender enable -c "$config" || fail "enable failed, so no service was installed; fix it, $finish"
looptender service install -c "$config" || fail "service install failed; fix it, then run service install yourself with -c $config"
looptender service status -c "$config"
printf 'Loop %s is set up. Its configuration is %s\n' "$name" "$config"
