#!/bin/sh
set -eu

fail() {
  printf 'record: %s\n' "$1" >&2
  exit 1
}

if [ $# -ne 3 ]; then
  echo 'usage: record.sh MACHINE SECONDS OUTPUT.mp4' >&2
  exit 2
fi
name=$1
seconds=$2
output=$3

case $seconds in
  '' | *[!0-9]* | 0*) fail "SECONDS must be a whole number from 1 to 3600, not \"$seconds\"" ;;
esac
[ "$seconds" -le 3600 ] || fail "SECONDS must be a whole number from 1 to 3600, not \"$seconds\""
[ ! -e "$output" ] || fail "$output exists; choose another file"

smolvm machine exec --name "$name" -- sh -c '
  set -eu
  exec as-user sh -c "
    set -eu
    mkdir -p .cache
    exec ffmpeg -loglevel error -y -f x11grab -draw_mouse 1 -framerate 15 -i :1 -t \"\$1\" -pix_fmt yuv420p .cache/desktop-recording.mp4
  " record "$1"
' record "$seconds" || fail "could not record the desktop of machine $name; run prepare-desktop.sh first"

smolvm machine exec --name "$name" -- sh -c 'exec as-user cat .cache/desktop-recording.mp4' copy >"$output" || {
  rm -f "$output"
  fail 'could not copy the recording out of the machine'
}
printf 'Recorded %s seconds of machine %s to %s\n' "$seconds" "$name" "$output"
