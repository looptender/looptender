package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
)

var selfResumeHoldText = map[string]string{
	control.HoldOriginTransfer:     "the hold its transfer left",
	control.HoldOriginOwnerRequest: "its own await-user request",
}

func selfResumeText(r control.SelfResume) string {
	what := selfResumeHoldText[r.Hold]
	if what == "" {
		what = r.Hold
	}
	return fmt.Sprintf("%s, the owning thread at owner generation %d, cleared %s at %s; no person resumed it", r.Thread, r.Generation, what, r.At.UTC().Format(time.RFC3339))
}

func transferOperation(op, step string) bool {
	if op == step {
		return true
	}
	origin, ok := strings.CutSuffix(op, "_"+step)
	return ok && controlOrigins[origin]
}

func earlierTransferHold(dir string, f control.File) bool {
	o := f.Ownership
	if !f.AwaitingUser || f.AwaitingOrigin != nil || f.Note != "" || o == nil || o.Followed != nil || f.BBTarget == "" || f.BBTarget != o.ThreadID {
		return false
	}
	j, err := incident.Load(dir)
	if err != nil {
		return false
	}
	var changes []incident.Record
	for i := len(j.Records) - 1; i >= 0 && len(changes) < 2; i-- {
		if r := j.Records[i]; r.Kind == "control" && r.ControlChange != nil {
			changes = append(changes, r)
		}
	}
	if len(changes) != 2 {
		return false
	}
	finish, begin := changes[0], changes[1]
	if !transferOperation(finish.ControlChange.Operation, "transfer_finish") || !transferOperation(begin.ControlChange.Operation, "transfer_begin") {
		return false
	}
	if begin.ControlBefore == nil || begin.ControlBefore.AwaitingUser || finish.ControlAfter == nil {
		return false
	}
	return *finish.ControlAfter == *incident.Gate(f.Gate())
}

type selfResumeView struct {
	By         string    `json:"by"`
	Thread     string    `json:"thread,omitempty"`
	Hold       string    `json:"hold"`
	Generation uint64    `json:"generation"`
	At         time.Time `json:"at"`
	Text       string    `json:"text"`
}

func selfResumeViewOf(r *control.SelfResume, identifiers bool) *selfResumeView {
	if r == nil {
		return nil
	}
	v := &selfResumeView{By: "owner_thread", Thread: r.Thread, Hold: r.Hold, Generation: r.Generation, At: r.At.UTC()}
	v.Text = "The owning thread cleared " + selfResumeHoldText[r.Hold] + " itself; no person resumed it."
	if !identifiers {
		v.Thread = ""
	}
	return v
}

func studioSelfResumeOf(v *selfResumeView, identifiers bool) *selfResumeView {
	if v == nil {
		return nil
	}
	out := *v
	if !identifiers {
		out.Thread = ""
	}
	return &out
}
