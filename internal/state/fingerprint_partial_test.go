package state

import (
	"context"
	"testing"

	"github.com/looptender/looptender/internal/gitexec"
	"github.com/looptender/looptender/internal/gittest"
)

func TestFingerprintInACoordinatorLaunchNeverFetches(t *testing.T) {
	repo := gittest.PartialCloneNeedingABlob(t)
	before := gittest.MissingObjects(t, repo)
	_, err := FingerprintContext(gitexec.WithIsolation(context.Background()), []string{repo})
	if err == nil {
		t.Fatal("a fingerprint that needs a missing object succeeded")
	}
	if ProgressUnavailableOf(err) == nil {
		t.Fatalf("not reported as unreadable Git progress: %v", err)
	}
	if after := gittest.MissingObjects(t, repo); after != before {
		t.Fatalf("missing objects went from %d to %d: Git fetched", before, after)
	}
}

func TestProgressReadOutsideALaunchStillReadsAPartialClone(t *testing.T) {
	repo := gittest.PartialCloneNeedingABlob(t)
	read, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil || len(read.Unread) != 0 {
		t.Fatalf("read %+v err %v", read, err)
	}
}
