#!/bin/sh
skip_permissions=no
turn=/work/turn

finish() {
  echo "$1" > "$turn/exit.new"
  mv "$turn/exit.new" "$turn/exit"
  exit "$1"
}

cd /work/project || finish 1
if [ -s /work/session ]; then
  set -- --resume "$(cat /work/session)"
else
  set --
fi
if [ "$skip_permissions" = yes ]; then
  export IS_SANDBOX=1
  set -- --dangerously-skip-permissions "$@"
fi
claude -p --output-format json "$@" < "$turn/prompt" > "$turn/result.json" 2> "$turn/error.log"
node -e '
const fs = require("fs");
const result = JSON.parse(fs.readFileSync("/work/turn/result.json", "utf8"));
if (result.session_id) fs.writeFileSync("/work/session", result.session_id);
process.exit(result.is_error === false ? 0 : 1);
' 2>> "$turn/error.log"
finish $?
