package away

import (
	"slices"
	"testing"
	"time"
)

func TestProgressBarOrdersDatedItemsAroundAnUndatedOne(t *testing.T) {
	early := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	late := early.Add(24 * time.Hour)
	bar := BuildProgressBar(ProgressInput{Items: []ProgressItem{
		{ID: "late", Label: "late", Stage: StageMerged, MergedAt: &late},
		{ID: "undated", Label: "undated", Stage: StageMerged},
		{ID: "early", Label: "early", Stage: StageMerged, MergedAt: &early},
	}})
	var got []string
	for _, item := range bar.Items {
		got = append(got, item.ID)
	}
	if want := []string{"early", "late", "undated"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}
