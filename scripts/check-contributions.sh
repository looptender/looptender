#!/usr/bin/env bash
set -euo pipefail

max_bytes=1048576
allowlist="$(dirname "$0")/contribution-file-allowlist.txt"

marker_allowlist="$(dirname "$0")/conflict-marker-allowlist.txt"
markers='^(<<<<<<< |>>>>>>> |=======$)'

listed() {
  [ -f "$1" ] && grep -qxF -- "$2" <(grep -vE '^[[:space:]]*(#|$)' "$1")
}

allowed() { listed "$allowlist" "$1"; }

check_markers() {
  local ref=$1 file=$2 lines
  lines=$(git grep -I -h -n -E "$markers" "$ref" -- "$file" 2>/dev/null | cut -d: -f1 | paste -sd, -) || true
  if [ -z "$lines" ] || listed "$marker_allowlist" "$file"; then
    return 0
  fi
  echo "$file has git conflict markers at line $lines; resolve the merge, or list the path in scripts/conflict-marker-allowlist.txt"
  return 1
}

check_file() {
  local ref=$1 file=$2 mode size magic kind=""
  mode=$(git ls-tree "$ref" -- "$file" | awk '{print $1}')
  case "$mode" in ""|120000|160000) return 0 ;; esac
  size=$(git cat-file -s "$ref:$file")
  magic=$( (git cat-file blob "$ref:$file" 2>/dev/null || true) | head -c 4 | od -An -tx1 | tr -d ' \n')
  case "$magic" in
    feedfacf|cffaedfe|feedface|cefaedfe) kind="Mach-O" ;;
    cafebabe|bebafeca|cafebabf|bfbafeca) kind="Mach-O universal" ;;
    7f454c46) kind="ELF" ;;
    4d5a*) kind="PE" ;;
  esac
  if [ -z "$kind" ] && [ "$size" -le "$max_bytes" ]; then
    return 0
  fi
  if allowed "$file"; then
    return 0
  fi
  if [ -n "$kind" ]; then
    echo "$file ($size bytes) begins like a compiled executable ($kind); build it, do not commit it, or list the path in scripts/contribution-file-allowlist.txt"
  else
    echo "$file ($size bytes) is larger than 1 MB ($max_bytes bytes); keep it out of the repository, or list the path in scripts/contribution-file-allowlist.txt"
  fi
  return 1
}

check_unreleased() {
  local base=$1 head=$2 range lines
  if git show "$base:CHANGELOG.md" 2>/dev/null | grep -x '## Unreleased' >/dev/null; then
    if ! git show "$head:CHANGELOG.md" 2>/dev/null | grep -x '## Unreleased' >/dev/null; then
      echo "CHANGELOG.md must keep the exact ## Unreleased heading; put new entries in changelog.d/"
      return 1
    fi
  fi
  git cat-file -e "$head:CHANGELOG.md" 2>/dev/null || return 0
  range=$(git show "$head:CHANGELOG.md" | awk '/^## /{ if (s && !e) e = NR; if ($0 == "## Unreleased") s = NR } END { print s + 0, (e ? e : 999999999) }')
  lines=$(git diff -U0 --no-renames "$base...$head" -- CHANGELOG.md | awk -v r="$range" '
    BEGIN { split(r, b, " ") }
    /^@@/ { split($3, a, ","); n = substr(a[1], 2) + 0; hunk = 1; next }
    /^\+\+\+/ && !hunk { next }
    /^\+/ { if (b[1] && n > b[1] && n < b[2] && substr($0, 2) ~ /[^[:space:]]/) print n; n++ }
  ' | paste -sd, -)
  [ -z "$lines" ] && return 0
  echo "CHANGELOG.md gains an entry under Unreleased at line $lines; put it in a file of its own under changelog.d/ instead. To move an open pull request: (1) merge main into it; (2) move your Unreleased entry into changelog.d/<topic>.md; (3) restore CHANGELOG.md to main's version (git checkout origin/main -- CHANGELOG.md). See changelog.d/README.md."
  return 1
}

check_fragment() {
  local ref=$1 file=$2 text mode
  case "$file" in changelog.d/*) ;; *) return 0 ;; esac
  [ "$file" = changelog.d/README.md ] && return 0
  if ! [[ "${file#changelog.d/}" =~ ^[a-z0-9][a-z0-9.-]*\.md$ ]]; then
    echo "$file: a changelog fragment is one lower-case .md file directly in changelog.d/ (letters, digits, '.', '-')"; return 1
  fi
  mode=$(git ls-tree "$ref" -- "$file" | awk '{print $1}')
  if [ "$mode" != 100644 ]; then
    echo "$file: a changelog fragment must be a regular file with mode 100644"; return 1
  fi
  text=$(git cat-file blob "$ref:$file" 2>/dev/null) || text=""
  if ! grep -q '[^[:space:]]' <<<"$text"; then
    echo "$file: the changelog fragment is empty"; return 1
  fi
  if grep -qE '^#{1,6}([[:space:]]|$)' <<<"$text"; then
    echo "$file: a changelog fragment has no heading; scripts/changelog-release.sh adds the version heading"; return 1
  fi
  return 0
}

require_commit() {
  if ! git cat-file -e "$1^{commit}" 2>/dev/null; then
    echo "revision is not a commit; fetch the base and head before checking contributions" >&2
    return 1
  fi
}

if [ "${1:-}" = "--scan-tree" ]; then
  ref=${2:?a commit}
  require_commit "$ref" || exit 1
  found=0
  while IFS= read -r -d '' file; do
    check_file "$ref" "$file" || found=1
    check_markers "$ref" "$file" || found=1
  done < <(git ls-tree -r -z --name-only "$ref")
  exit $found
fi

base=${1:?base sha}; head=${2:?head sha}
require_commit "$base" || exit 1
require_commit "$head" || exit 1
git merge-base "$base" "$head" >/dev/null || exit 1
credit='^[[:space:]*_>-]*(co-authored-by:[[:space:]]*(codex|claude|chatgpt|cursor|copilot|github copilot)|(generated|written|created|powered)[[:space:]]+(with|by)[[:space:]]+(codex|claude|chatgpt|cursor|copilot|github copilot|anthropic|openai))'
fail=0
for c in $(git rev-list --no-merges "$base..$head"); do
  author=$(git show -s --format='%an <%ae>' "$c")
  msg=$(git show -s --format='%B' "$c")
  if ! grep -qiF "Signed-off-by: $author" <<<"$msg"; then
    echo "${c:0:12} needs a sign-off matching its author ($author)"; fail=1
  fi
  if grep -qiE "$credit" <<<"$msg"; then
    echo "${c:0:12} contains a tool attribution credit"; fail=1
  fi
done
check_unreleased "$base" "$head" || fail=1
while IFS= read -r -d '' file; do
  check_file "$head" "$file" || fail=1
  check_markers "$head" "$file" || fail=1
  check_fragment "$head" "$file" || fail=1
done < <(git diff --name-only --no-renames --diff-filter=AM -z "$base...$head")
if [ -n "${PR_TEXT:-}" ]; then
  text=${PR_TEXT//\\n/$'\n'}
  if grep -qiE "$credit" <<<"$text"; then
    echo "the pull request text contains a tool attribution credit"; fail=1
  fi
  thread='thr_[a-z0-9]{10}([^A-Za-z0-9]|$)'
  home='(^|[^A-Za-z0-9_.~-])/(Users|home)/[A-Za-z0-9_-][A-Za-z0-9._-]*([^A-Za-z0-9._-]|$)'
  lines=$(grep -nE "$thread" <<<"$text" | while IFS=: read -r n line; do
    grep -oE "$thread" <<<"$line" | grep -qv example && echo "$n"
  done | paste -sd, -) || true
  if [ -n "$lines" ]; then
    echo "the pull request title and body name a BB thread ID (thr_ and ten letters or digits) at line $lines; describe the thread instead, or use a fictional ID such as thr_example123"; fail=1
  fi
  lines=$(grep -nE "$home" <<<"$text" | while IFS=: read -r n line; do
    grep -oE "$home" <<<"$line" | grep -qvE '/(Users|home)/(example|runner|linuxbrew|Shared)([^A-Za-z0-9._-])?$' && echo "$n"
  done | paste -sd, -) || true
  if [ -n "$lines" ]; then
    echo "the pull request title and body have an absolute home path (/Users/<name> or /home/<name>) at line $lines; use a relative path, ~, or /Users/example/"; fail=1
  fi
fi
exit $fail
