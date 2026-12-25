package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestPanelAccountUsageUpdatesReviewedOptInAndRevocation(t *testing.T) {
	dir, e := accountFixture(t, "codex")
	reader := &dockReader{accountsDir: dir}
	c, err := newPanelChanges(context.Background(), "", reader, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	c.personSession = func(string) bool { return true }
	c.quotaRun = func(context.Context, string, string, []string, string) ([]byte, error) {
		t.Fatal("settings queried provider")
		return nil, nil
	}
	review := c.prepareAccountUsageUpdates("page", e.ID, panelAccountUsageEnable)
	if review.Preview == nil || review.Preview.Confirm != "Poll usage" {
		t.Fatal(review)
	}
	settings, _ := accounts.LoadUsagePolling(dir)
	if len(settings.Entries) != 0 {
		t.Fatal("prepare authorized polling")
	}
	result := c.confirmAccountUsageUpdates("page", e.ID, panelAccountUsageEnable, review.Preview.Form)
	if result.Result == nil || result.Result.Outcome != "done" {
		t.Fatal(result)
	}
	settings, _ = accounts.LoadUsagePolling(dir)
	if len(settings.Entries) != 1 || settings.Entries[0].AttemptAt != nil {
		t.Fatal("enable acquired or failed", settings)
	}
	replay := c.confirmAccountUsageUpdates("page", e.ID, panelAccountUsageEnable, review.Preview.Form)
	if replay.Result == nil || replay.Result.Outcome != "review_again" {
		t.Fatal("review replay accepted")
	}
	disable := c.prepareAccountUsageUpdates("page", e.ID, panelAccountUsageDisable)
	if disable.Preview == nil {
		t.Fatal(disable)
	}
	result = c.confirmAccountUsageUpdates("page", e.ID, panelAccountUsageDisable, disable.Preview.Form)
	settings, _ = accounts.LoadUsagePolling(dir)
	if result.Result.Outcome != "done" || len(settings.Entries) != 0 {
		t.Fatal("revoke failed")
	}
	review = c.prepareAccountUsageUpdates("page", e.ID, panelAccountUsageEnable)
	err = accounts.Update(dir, func(f *accounts.File) error { f.Entries[0].Revision = strings.Repeat("c", 32); return nil })
	if err != nil {
		t.Fatal(err)
	}
	result = c.confirmAccountUsageUpdates("page", e.ID, panelAccountUsageEnable, review.Preview.Form)
	if result.Result.Outcome != "refused" {
		t.Fatal("changed selection enabled")
	}
	settings, _ = accounts.LoadUsagePolling(dir)
	if len(settings.Entries) != 0 {
		t.Fatal("changed selection authorized")
	}
}
