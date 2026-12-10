#!/usr/bin/env bash
set -u

full() {
	echo "ci-scope: full: $1" >&2
	echo "scope=full"
	exit 0
}

is_doc() {
	case "$1" in
	.github/* | cmd/* | internal/* | scripts/* | schema/* | examples/* | .bb/*) return 1 ;;
	testdata/* | */testdata/* | */fixtures/* | */__fixtures__/* | */node_modules/*) return 1 ;;
	esac
	case "$1" in
	docs/* | LICENSES/*) return 0 ;;
	*.md | *.markdown) return 0 ;;
	*/*) return 1 ;;
	LICENSE | LICENSE.* | LICENSE-* | LICENSING | LICENSING.* | NOTICE | NOTICE.* | COPYING | COPYING.* | AUTHORS | AUTHORS.*) return 0 ;;
	esac
	return 1
}

classify() {
	local n=0 path
	while IFS= read -r path; do
		[ -n "$path" ] || continue
		n=$((n + 1))
		is_doc "$path" || full "$path is not documentation"
	done
	[ "$n" -gt 0 ] || full "no changed files were found"
	echo "ci-scope: docs: all $n changed files are documentation" >&2
	echo "scope=docs"
}

if [ "${1:-}" = "--classify" ]; then
	classify
	exit 0
fi

case "${EVENT:-}" in
pull_request)
	git rev-parse -q --verify 'HEAD^2' >/dev/null 2>&1 || full "the checkout is not a pull request merge commit"
	base=$(git rev-parse -q --verify 'HEAD^1') || full "the base commit is not available"
	;;
workflow_dispatch)
	[ -n "${PREVIEW_BASE:-}" ] || full "a manual run"
	base=$(git rev-parse -q --verify "${PREVIEW_BASE}^{commit}" 2>/dev/null) || full "the preview base is not a commit in this checkout"
	;;
*)
	full "event ${EVENT:-unknown}"
	;;
esac

files=$(git -c core.quotePath=false diff --name-only --no-renames "$base" HEAD) || full "the changed files could not be listed"
printf '%s\n' "$files" | classify
