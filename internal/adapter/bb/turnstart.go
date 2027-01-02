package bb

import (
	"context"
	"encoding/json"
	"strconv"
	"time"
)

type TurnStart struct {
	Initiator string
	Source    string
	At        time.Time
}

func (a *Adapter) LatestTurnStart(ctx context.Context) (TurnStart, bool) {
	after := max(0, a.loadCursor().LastSeq-pageSize)
	var last TurnStart
	found := false
	for ctx.Err() == nil {
		out, err := a.run(ctx, "", "thread", "log", a.cfg.Thread, "--json", "--after-seq", strconv.FormatInt(after, 10), "--limit", strconv.Itoa(pageSize))
		var events []event
		if err != nil || ctx.Err() != nil || json.Unmarshal(out, &events) != nil {
			return TurnStart{}, false
		}
		before := after
		for _, e := range events {
			after = max(after, e.Seq)
			if e.Type != "client/turn/requested" {
				continue
			}
			var d struct {
				Initiator string `json:"initiator"`
				Source    string `json:"source"`
			}
			if json.Unmarshal(e.Data, &d) != nil {
				return TurnStart{}, false
			}
			last, found = TurnStart{Initiator: d.Initiator, Source: d.Source, At: e.time()}, true
		}
		if len(events) < pageSize {
			return last, found
		}
		if after == before {
			return TurnStart{}, false
		}
	}
	return TurnStart{}, false
}
