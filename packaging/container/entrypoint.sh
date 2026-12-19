#!/bin/sh
set -eu

umask 077

looptender_bin="${LOOPTENDER_BIN:-/usr/local/bin/looptender}"

if [ "$#" -gt 0 ]; then
    exec "$looptender_bin" "$@"
fi

config_path="${LOOPTENDER_CONFIG:-/var/lib/looptender/config/looptender.yaml}"

if [ -z "$config_path" ] || [ ! -f "$config_path" ] || [ ! -r "$config_path" ]; then
    printf 'looptender-entrypoint: configuration file missing or unreadable: %s\n' "$config_path" >&2
    exit 1
fi

exec "$looptender_bin" daemon -c "$config_path"
