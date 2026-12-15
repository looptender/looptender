package incident

import "time"

func (j Journal) LastPersonResume() time.Time {
	var last time.Time
	for _, r := range j.Records {
		if r.Kind != "control" || r.ControlChange == nil {
			continue
		}
		c := r.ControlChange
		switch c.Operation {
		case "resume", "resume_await_user":
			if c.Caller != "terminal" {
				continue
			}
		case "panel_resume", "telegram_resume", "studio_remote_resume":
		default:
			continue
		}
		if c.SaveObservedAt.After(last) {
			last = c.SaveObservedAt
		}
	}
	return last
}
