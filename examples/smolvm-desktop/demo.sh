#!/bin/sh
set -eu

if [ $# -ne 1 ]; then
  echo 'usage: demo.sh MACHINE' >&2
  exit 2
fi

smolvm machine exec --name "$1" -- sh -c '
  set -eu
  exec as-user sh -c "
    set -eu
    export DISPLAY=:1
    glide() {
      step=0
      while [ \"\$step\" -le 30 ]; do
        xdotool mousemove \$((\$1 + (\$3 - \$1) * step / 30)) \$((\$2 + (\$4 - \$2) * step / 30))
        sleep 0.03
        step=\$((step + 1))
      done
    }
    printf \"%s\n\" \"<!doctype html><title>Example desktop</title><h1>Example desktop</h1><p>This page is a file in the machine.</p>\" > desktop-demo.html
    xdotool mousemove 80 80
    glide 80 80 980 580
    systemctl --user stop desktop-demo-terminal.service desktop-demo-browser.service 2>/dev/null || true
    systemd-run --user --quiet --collect --unit=desktop-demo-terminal xterm -fa DejaVuSansMono -fs 11 -bg black -fg white -geometry 56x14+760+470 -title \"Example terminal\" -e sh -c \"echo This terminal runs in the machine.; uname -srm; sleep 600\"
    sleep 2
    glide 980 580 600 200
    systemd-run --user --quiet --collect --unit=desktop-demo-browser chromium --no-first-run --user-data-dir=\"\$HOME/.cache/desktop-demo-browser\" --window-position=40,60 --window-size=700,520 \"file://\$HOME/desktop-demo.html\"
    waited=0
    until xdotool search --onlyvisible --name \"Example desktop\" >/dev/null 2>&1; do
      waited=\$((waited + 1))
      if [ \"\$waited\" -ge 60 ]; then
        systemctl --user stop desktop-demo-terminal.service desktop-demo-browser.service 2>/dev/null || true
        echo \"demo: the browser window did not open\" >&2
        exit 1
      fi
      sleep 0.5
    done
    glide 600 200 300 300
    sleep 1
    glide 300 300 1000 600
    sleep 1
    systemctl --user stop desktop-demo-terminal.service desktop-demo-browser.service
  "
' demo || {
  echo "demo: the desktop of machine $1 could not be driven; run prepare-desktop.sh first" >&2
  exit 1
}
printf 'Moved the pointer and opened and closed a terminal and a browser window in machine %s\n' "$1"
