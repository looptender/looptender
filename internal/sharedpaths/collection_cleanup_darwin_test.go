package sharedpaths

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Exercise the actual collector defer, not merely the outer protocol's mapping.
// Close the owned executable handle, then refuse before scratch/process creation.
func TestSharedPathsCollectorCleanupPrecedence(t *testing.T) {
	for _, late := range []string{"none", "cancel", "expiry"} {
		t.Run(late, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			start := time.Now()
			current := start
			acquire := func() (*guardianExecutable, error) {
				p, e := acquireGuardianExecutable()
				if e != nil {
					return nil, e
				}
				if e = p.close(); e != nil {
					t.Fatal(e)
				}
				if late == "cancel" {
					cancel()
				}
				if late == "expiry" {
					current = start.Add(time.Second)
				}
				return p, nil
			}
			out, e := collectWithProgram(ctx, budget{start.Add(time.Second), func() time.Time { return current }}, []repositoryInput{{"relative-refused-before-scratch", strings.Repeat("a", 40)}}, []memberInput{{"relative"}}, acquire)
			if out != nil || !errors.Is(e, errCleanupUnknown) || !errors.Is(e, errUnavailable) {
				t.Fatalf("cleanup uncertainty erased: %v", e)
			}
		})
	}
}

func TestSharedPathsScratchCloseErrorLatch(t *testing.T) {
	b := budget{time.Now().Add(time.Second), time.Now}
	a := newAcquisition(b)
	s, e := newScratch(a, nil)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.mkdir("empty-dir"); e != nil {
		t.Fatal(e)
	}
	fired := false
	s.closeFileFn = func(f *os.File) error {
		e := f.Close()
		if e != nil {
			return e
		}
		if !fired {
			fired = true
			return errors.New("fictional close failure")
		}
		return nil
	}
	if e = s.empty("empty-dir"); e == nil || !s.cleanupFailed {
		t.Fatal("scratch close error erased")
	}
	// Explicit owned cleanup; an earlier error cannot become clean settlement.
	if e = s.cleanup(); e != nil {
		t.Fatal(e)
	}
	if !s.cleanupFailed {
		t.Fatal("later cleanup erased prior close uncertainty")
	}
}

func TestSharedPathsNativeOrdinaryFailureNotCleanup(t *testing.T) {
	for _, kind := range []string{"base", "profile"} {
		t.Run(kind, func(t *testing.T) {
			root, base := fixtureRepo(t)
			if kind == "base" {
				base = strings.Repeat("a", 40)
			} else {
				f, e := os.OpenFile(filepath.Join(root, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = f.WriteString("\n[unknown]\n key = forbidden\n"); e != nil {
					t.Fatal(e)
				}
				if e = f.Close(); e != nil {
					t.Fatal(e)
				}
			}
			before := fixtureInventory(t, root)
			out, e := fixtureCollect(t, root, base, root)
			if out != nil || e == nil || errors.Is(e, errCleanupUnknown) {
				t.Fatalf("ordinary refusal misclassified: %v", e)
			}
			if !reflect.DeepEqual(before, fixtureInventory(t, root)) {
				t.Fatal("ordinary refusal changed source")
			}
		})
	}
}
