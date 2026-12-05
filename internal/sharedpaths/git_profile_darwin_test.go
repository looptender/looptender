package sharedpaths

import (
	"reflect"
	"testing"
)

func TestSharedPathsExactProtectedProfile(t *testing.T) {
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "GIT_CONFIG_COUNT", "GIT_CONFIG_GLOBAL", "GIT_INDEX_FILE", "PATH"} {
		t.Setenv(key, "fictional-untrusted-value")
	}
	s := &scratch{path: "/fiction/scratch"}
	want := []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "TZ=UTC", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0"}
	if got := protectedEnv(s, ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("parser environment %q", got)
	}
	want = append(want, "GIT_INDEX_FILE=/fiction/scratch/index-0")
	if got := protectedEnv(s, "/fiction/scratch/index-0"); !reflect.DeepEqual(got, want) {
		t.Fatalf("repository environment %q", got)
	}
	fixed := []string{"--no-pager", "--no-optional-locks", "-c", "core.hooksPath=/fiction/scratch/hooks", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.attributesFile=/dev/null", "-c", "diff.external=", "-c", "protocol.allow=never", "-c", "diff.autoRefreshIndex=true", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	parser := append(append([]string{}, fixed...), "--git-dir=/fiction/scratch/parser", "config", "--file", "/fiction/scratch/config-0", "--no-includes", "--null", "--list")
	if got := gitArgs(s, nil, "config", "--file", "/fiction/scratch/config-0", "--no-includes", "--null", "--list"); !reflect.DeepEqual(got, parser) {
		t.Fatalf("parser argv %q", got)
	}
	r := &repository{admin: "/fiction/repo/.git", work: "/fiction/repo"}
	args := []string{"diff", "--raw", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", "0123456789012345678901234567890123456789", "--"}
	repo := append(append(append([]string{}, fixed...), "--git-dir=/fiction/repo/.git", "--work-tree=/fiction/repo"), args...)
	if got := gitArgs(s, r, args...); !reflect.DeepEqual(got, repo) {
		t.Fatalf("repository argv %q", got)
	}
}
