package window

import (
	"fmt"
	"slices"
	"time"
	_ "time/tzdata"

	"github.com/looptender/looptender/internal/config"
)

func Inside(w *config.Window, now time.Time) (bool, string, error) {
	if w == nil {
		return true, "no window configured", nil
	}
	loc, err := time.LoadLocation(w.TZ)
	if err != nil {
		return false, "", err
	}
	now = now.In(loc)
	y, mo, d := now.Date()
	for _, back := range []int{1, 0} {
		day := time.Date(y, mo, d-back, 12, 0, 0, 0, loc)
		span, ok := w.Days[day.Format("Mon")]
		if !ok || len(span) != 2 {
			continue
		}
		sh, sm, err := clock(span[0])
		if err != nil {
			return false, "", err
		}
		eh, em, err := clock(span[1])
		if err != nil {
			return false, "", err
		}
		dy, dmo, dd := day.Date()
		endDay := dd
		if eh*60+em <= sh*60+sm {
			endDay++
		}
		start := edge(dy, dmo, dd, sh, sm, loc)
		end := edge(dy, dmo, endDay, eh, em, loc)
		if !now.Before(start) && now.Before(end) {
			return true, fmt.Sprintf("inside %s %s-%s %s", day.Format("Mon"), span[0], span[1], w.TZ), nil
		}
	}
	return false, fmt.Sprintf("outside window (%s %s)", now.Format("Mon 15:04"), w.TZ), nil
}

func clock(hhmm string) (int, int, error) {
	var h, m int
	if _, err := fmt.Sscanf(hhmm, "%d:%d", &h, &m); err != nil {
		return 0, 0, fmt.Errorf("bad time %q: %w", hhmm, err)
	}
	return h, m, nil
}

func edge(y int, mo time.Month, d, h, m int, loc *time.Location) time.Time {
	want := time.Date(y, mo, d, h, m, 0, 0, time.UTC)
	offsets := map[int]bool{}
	for k := -26; k <= 26; k++ {
		_, off := want.Add(time.Duration(k) * time.Hour).In(loc).Zone()
		offsets[off] = true
	}
	var first, lo, hi time.Time
	for off := range offsets {
		c := want.Add(-time.Duration(off) * time.Second)
		if lo.IsZero() || c.Before(lo) {
			lo = c
		}
		if hi.IsZero() || c.After(hi) {
			hi = c
		}
		if wall(c.In(loc)).Equal(want) && (first.IsZero() || c.Before(first)) {
			first = c
		}
	}
	if !first.IsZero() {
		return first.In(loc)
	}
	for hi.Sub(lo) > time.Second {
		mid := lo.Add(hi.Sub(lo) / 2).Truncate(time.Second)
		if wall(mid.In(loc)).Before(want) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return hi.In(loc)
}

func wall(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
}

func Overlap(w *config.Window, from, to time.Time) (time.Duration, error) {
	if !to.After(from) {
		return 0, nil
	}
	if w == nil {
		return to.Sub(from), nil
	}
	loc, err := time.LoadLocation(w.TZ)
	if err != nil {
		return 0, err
	}
	from, to = from.In(loc), to.In(loc)
	if limit := from.AddDate(0, 0, maxOverlapDays); to.After(limit) {
		to = limit
	}
	type span struct{ start, end time.Time }
	var spans []span
	fy, fmo, fd := from.Date()
	for k := -1; ; k++ {
		day := time.Date(fy, fmo, fd+k, 12, 0, 0, 0, loc)
		if !day.AddDate(0, 0, -1).Before(to) {
			break
		}
		hours, ok := w.Days[day.Format("Mon")]
		if !ok || len(hours) != 2 {
			continue
		}
		sh, sm, err := clock(hours[0])
		if err != nil {
			return 0, err
		}
		eh, em, err := clock(hours[1])
		if err != nil {
			return 0, err
		}
		dy, dmo, dd := day.Date()
		endDay := dd
		if eh*60+em <= sh*60+sm {
			endDay++
		}
		spans = append(spans, span{edge(dy, dmo, dd, sh, sm, loc), edge(dy, dmo, endDay, eh, em, loc)})
	}
	slices.SortFunc(spans, func(a, b span) int { return a.start.Compare(b.start) })
	var total time.Duration
	var cur *span
	add := func(sp span) {
		if s, e := maxTime(sp.start, from), minTime(sp.end, to); e.After(s) {
			total += e.Sub(s)
		}
	}
	for i := range spans {
		switch {
		case cur == nil:
			cur = &spans[i]
		case !spans[i].start.After(cur.end):
			cur.end = maxTime(cur.end, spans[i].end)
		default:
			add(*cur)
			cur = &spans[i]
		}
	}
	if cur != nil {
		add(*cur)
	}
	return total, nil
}

const maxOverlapDays = 400

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
