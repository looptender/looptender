package control

import "time"

type Completion struct {
	GoalID             string    `json:"goal_id,omitempty"`
	GoalRevision       uint64    `json:"goal_revision,omitempty"`
	DeclaredAt         time.Time `json:"declared_at"`
	Assignments        string    `json:"assignments,omitempty"`
	AssignmentRevision uint64    `json:"assignment_revision,omitempty"`
}

func RecordCompletion(dir, loop string, at time.Time) (*Completion, error) {
	g, err := LoadGoal(dir)
	if err != nil {
		return nil, err
	}
	c := &Completion{DeclaredAt: at}
	if g != nil {
		if g.OwningLoop != loop {
			return nil, ErrGoal
		}
		c.GoalID, c.GoalRevision = g.ID, g.Summary().Revision
	}
	return c, nil
}

func (c *Completion) CompareGoal(g *GoalSummary) string {
	if c == nil || c.GoalID == "" || c.GoalRevision == 0 {
		return "unbound"
	}
	if g == nil {
		return "unavailable"
	}
	if c.GoalID != g.ID {
		return "different_goal"
	}
	if c.GoalRevision != g.Revision {
		return "different_revision"
	}
	return "same_revision"
}
