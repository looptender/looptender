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
	if _, err := FingerprintContext(gitexec.WithIsolation(context.Background()), []string{repo}); err != nil {
		t.Fatal(err)
	}
	if after := gittest.MissingObjects(t, repo); after != before {
		t.Fatalf("missing objects went from %d to %d: Git fetched", before, after)
	}
}

func TestProgressReadOutsideALaunchReadsAPartialCloneWithoutFetching(t *testing.T) {
	repo := gittest.PartialCloneNeedingABlob(t)
	before := gittest.MissingObjects(t, repo)
	read, err := ReadProgress(context.Background(), []string{repo}, ReadPlan{})
	if err != nil || len(read.Unread) != 0 {
		t.Fatalf("read %+v err %v", read, err)
	}
	if after := gittest.MissingObjects(t, repo); after != before {
		t.Fatalf("missing objects went from %d to %d: Git fetched", before, after)
	}
}
