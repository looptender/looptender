package testaccess

import "testing"

func Private(t testing.TB, path string) {
	t.Helper()
	if problem := privateProblem(path); problem != "" {
		t.Fatalf("%s is not private: %s", path, problem)
	}
}

func ReadOnlyFolder(t testing.TB, dir string) (writable func()) {
	t.Helper()
	restore, err := denyWrites(dir)
	if err != nil {
		t.Fatalf("make %s read-only: %v", dir, err)
	}
	done := false
	writable = func() {
		t.Helper()
		if done {
			return
		}
		done = true
		if err := restore(); err != nil {
			t.Fatalf("make %s writable again: %v", dir, err)
		}
	}
	t.Cleanup(writable)
	return writable
}
