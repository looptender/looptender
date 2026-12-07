#!/bin/sh
keepgoing tick -c "$HOME/.config/agent-loops/example-bb-loop/looptender.yaml" --routine bb-automation/auto_example1
code=$?
[ "$code" -eq 75 ] && exit 0
exit "$code"
