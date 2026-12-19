package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/state"
)

type unrecognizedShapesStatus struct {
	Version       int                            `json:"version"`
	Since         time.Time                      `json:"since"`
	LastAt        time.Time                      `json:"lastAt,omitzero"`
	TotalCount    int64                          `json:"totalCount"`
	OverflowCount int64                          `json:"overflowCount,omitempty"`
	Shapes        []state.UnrecognizedShapeEntry `json:"shapes"`
	Text          string                         `json:"text"`
}

func describeUnrecognizedShapes(u *state.UnrecognizedShapes) *unrecognizedShapesStatus {
	if u == nil || u.TotalCount <= 0 {
		return nil
	}
	shapes := make([]state.UnrecognizedShapeEntry, len(u.Shapes))
	copy(shapes, u.Shapes)
	out := &unrecognizedShapesStatus{
		Version:       u.Version,
		Since:         u.Since,
		LastAt:        u.LastAt,
		TotalCount:    u.TotalCount,
		OverflowCount: u.OverflowCount,
		Shapes:        shapes,
	}
	out.Text = unrecognizedShapesSummary(u)
	return out
}

func unrecognizedShapesSummary(u *state.UnrecognizedShapes) string {
	ranked := make([]state.UnrecognizedShapeEntry, len(u.Shapes))
	copy(ranked, u.Shapes)
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].Count != ranked[j].Count {
			return ranked[i].Count > ranked[j].Count
		}
		if !ranked[i].LastAt.Equal(ranked[j].LastAt) {
			return ranked[i].LastAt.After(ranked[j].LastAt)
		}
		if ranked[i].Source != ranked[j].Source {
			return ranked[i].Source < ranked[j].Source
		}
		if ranked[i].Kind != ranked[j].Kind {
			return ranked[i].Kind < ranked[j].Kind
		}
		return ranked[i].Key < ranked[j].Key
	})
	const maxListed = 3
	limit := min(len(ranked), maxListed)
	parts := make([]string, 0, limit+2)
	for i := 0; i < limit; i++ {
		e := ranked[i]
		parts = append(parts, fmt.Sprintf("%s/%s:%s x%d", e.Source, e.Kind, e.Key, e.Count))
	}
	if extra := len(ranked) - limit; extra > 0 {
		parts = append(parts, fmt.Sprintf("+%d more", extra))
	}
	if u.OverflowCount > 0 {
		parts = append(parts, fmt.Sprintf("%d overflow", u.OverflowCount))
	}
	header := fmt.Sprintf("%s across %s", groupDigits(u.TotalCount), dockPlural(len(u.Shapes), "shape", "shapes"))
	if len(parts) == 0 {
		return header
	}
	return fmt.Sprintf("%s (%s)", header, strings.Join(parts, ", "))
}

func printUnrecognizedShapes(w io.Writer, u *unrecognizedShapesStatus) {
	if u == nil || u.TotalCount <= 0 {
		return
	}
	fmt.Fprintf(w, "unrecognized: %s (since %s); classification stays unknown\n", u.Text, u.Since.UTC().Format(time.DateOnly))
}
