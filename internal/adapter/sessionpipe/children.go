package sessionpipe

import (
	"encoding/json"
	"time"
)

const (
	maxChildren       = 16
	childStateVersion = 5
)

type childState struct {
	ID                string    `json:"id"`
	LastSeq           int64     `json:"lastSeq"`
	LastAt            time.Time `json:"lastAt"`
	Phase             string    `json:"phase,omitempty"`
	Background        bool      `json:"background,omitempty"`
	Attention         []string  `json:"attention,omitempty"`
	AttentionOverflow bool      `json:"attentionOverflow,omitempty"`
}

type childSet struct {
	Children      []childState `json:"children,omitempty"`
	ChildOverflow bool         `json:"childOverflow,omitempty"`
}

func (c childState) settled() bool {
	switch c.Phase {
	case "idle", "error", "ended":
		return !c.Background && len(c.Attention) == 0 && !c.AttentionOverflow
	}
	return false
}

func (c childState) valid() bool {
	switch c.Phase {
	case "", "active", "idle", "error", "ended":
	default:
		return false
	}
	return digestWord(c.ID) && c.LastSeq >= 0 && c.LastSeq <= (1<<53)-1 && len(c.Attention) <= maxAttentions
}

func digestWord(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func harnessWord(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' && i > 0:
		default:
			return false
		}
	}
	return true
}

func (a *Adapter) stateVersion() int {
	if a.children {
		return childStateVersion
	}
	return readStateVersion
}

func (a *Adapter) namesObserved(e event) bool {
	var parent, asker string
	if e.Harness.Name == a.harness && json.Unmarshal(e.Session.ParentID, &parent) == nil && parent == a.id {
		return true
	}
	return json.Unmarshal(e.Session.DelegatedBy, &asker) == nil && asker == a.harness+":"+a.id
}

func (a *Adapter) applyChild(e event, s *readState) {
	if !a.namesObserved(e) {
		return
	}
	if !harnessWord(e.Harness.Name) || !idWord(e.Session.ID) ||
		e.Session.Seq == nil || *e.Session.Seq < 0 || *e.Session.Seq > (1<<53)-1 {
		s.Skipped++
		return
	}
	at, err := time.Parse(time.RFC3339Nano, e.Time)
	if err != nil {
		return
	}
	if now := a.now(); at.After(now.Add(5 * time.Minute)) {
		at = now
	}
	tok := idToken(e.Harness.Name + ":" + e.Session.ID)
	at0 := -1
	for i := range s.Children {
		if s.Children[i].ID == tok {
			at0 = i
			break
		}
	}
	c := childState{ID: tok}
	if at0 >= 0 {
		c = s.Children[at0]
		if *e.Session.Seq <= c.LastSeq {
			return
		}
		c.Attention = append([]string(nil), c.Attention...)
	}
	if !applyChildType(e, &c) {
		return
	}
	c.LastSeq = *e.Session.Seq
	if at.After(c.LastAt) {
		c.LastAt = at
	}
	if at0 >= 0 {
		s.Children[at0] = c
		return
	}
	if len(s.Children) >= maxChildren {
		oldest := -1
		for i, known := range s.Children {
			if known.settled() && (oldest < 0 || known.LastAt.Before(s.Children[oldest].LastAt)) {
				oldest = i
			}
		}
		if oldest < 0 {
			s.ChildOverflow = true
			return
		}
		s.Children = append(s.Children[:oldest], s.Children[oldest+1:]...)
	}
	s.Children = append(s.Children, c)
}

func applyChildType(e event, c *childState) bool {
	d := e.Data
	switch e.Type {
	case "session.started":
		c.Phase, c.Background = "idle", false
	case "session.heartbeat":
		if c.Phase != "ended" && c.Phase != "error" {
			c.Phase = "active"
		}
	case "turn.started":
		c.Phase, c.Background, c.Attention, c.AttentionOverflow = "active", false, nil, false
	case "turn.ended":
		switch d.Reason {
		case "stop", "interrupt":
			c.Phase = "idle"
		case "error":
			c.Phase = "error"
		default:
			return false
		}
		c.Attention, c.AttentionOverflow = nil, false
		c.Background = d.Background != nil && *d.Background > 0
	case "attention.needed":
		switch d.Kind {
		case "permission", "question", "elicitation":
			if !idWord(d.AttentionID) {
				return false
			}
			tok := idToken(d.AttentionID)
			for _, id := range c.Attention {
				if id == tok {
					return true
				}
			}
			if len(c.Attention) >= maxAttentions {
				c.AttentionOverflow = true
				c.Attention = c.Attention[1:]
			}
			c.Attention = append(c.Attention, tok)
		case "idle":
			c.Phase = "idle"
		case "error":
			c.Phase = "error"
		default:
			return false
		}
	case "attention.cleared":
		if !idWord(d.AttentionID) {
			return false
		}
		tok := idToken(d.AttentionID)
		var kept []string
		for _, id := range c.Attention {
			if id != tok {
				kept = append(kept, id)
			}
		}
		c.Attention = kept
	case "session.ended", "session.forgotten":
		c.Phase, c.Background, c.Attention, c.AttentionOverflow = "ended", false, nil, false
	default:
		return false
	}
	return true
}

func (a *Adapter) childWork(s readState) (working int, unverified bool) {
	unverified = s.ChildOverflow
	now := a.now()
	for _, c := range s.Children {
		switch {
		case c.settled():
		case now.Sub(c.LastAt) > a.staleAfter:
			unverified = true
		default:
			working++
		}
	}
	return working, unverified
}
