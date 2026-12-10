#!/bin/sh
prompt=$(cat)
printf 'would send in %s mode: %s\n' "$LOOPTENDER_MODE" "$prompt" >&2
