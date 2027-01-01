package main

import (
	"fmt"
	"github.com/looptender/looptender/internal/state"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	noticeNeedsYou   = "needs_you"
	noticeLimit      = "limit"
	noticeSupervisor = "supervisor_gone"
	noticeLane       = "lane_failed"
	noticeHold       = "hold"
	noticeInstall    = "install"
	noticeDisk       = "disk"
	noticeBound      = "bound"
	noticeModelStep  = "model_step"
)

var noticeKinds = []string{noticeNeedsYou, noticeLimit, noticeSupervisor, noticeLane, noticeHold, noticeInstall, noticeDisk, noticeBound, noticeHost, noticeModelStep, noticeAppFormat}
var noticeDefaultOn = map[string]bool{noticeNeedsYou: true, noticeLimit: true, noticeSupervisor: true, noticeHost: true}

const (
	sevUrgent = "urgent"
	sevHigh   = "high"
	sevNormal = "normal"
	sevInfo   = "info"
)

type panelNotice struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Severity  string    `json:"severity"`
	Loop      string    `json:"loop"`
	Name      string    `json:"name"`
	Text      string    `json:"text"`
	Since     time.Time `json:"since"`
	Group     string    `json:"group"`
	GroupText string    `json:"groupText"`
	EndText   string    `json:"endText,omitempty"`

	unnamedText    string
	unnamedEndText string
}

func noticeID(kind, key string, since time.Time, what string) string {
	id := kind + "." + key
	if !since.IsZero() {
		id += "." + strconv.FormatInt(since.Unix(), 10)
	}
	if what != "" {
		id += "." + what
	}
	return id
}

func noticeTime(t time.Time) string { return t.Format("Mon 15:04") }

const noticeResetBucket = 12 * time.Hour

var noticeActionWords = map[string]string{
	"login_bb_directory": "Another configured account may have quota; see the panel.",
	"arm_takeover":       "Another provider can take over; see the panel.",
}

const noticeUnnamed = "A loop"

func noticeName(l dockLoop) string {
	if l.Naming != nil && l.Naming.DisplayName != "" {
		return l.Naming.DisplayName
	}
	if noticeSlugIsThreadID(l.Name) {
		return noticeUnnamed
	}
	return l.Name
}

var noticeThreadSlug = regexp.MustCompile(`^(bb-thr-|thr_)[0-9A-Za-z_-]+$`)

func noticeSlugIsThreadID(name string) bool { return noticeThreadSlug.MatchString(name) }

func noticeMid(name string) string {
	if name == noticeUnnamed {
		return "a loop"
	}
	return name
}

func archivedLoop(l dockLoop) bool { return l.Archived != nil || l.State == "archived" }

func noticesOf(l dockLoop, needs bool, now time.Time) []panelNotice {
	out := noticesNaming(l, noticeName(l), needs, now)
	for i, n := range noticesNaming(l, noticeUnnamed, needs, now) {
		out[i].unnamedText, out[i].unnamedEndText = n.Text, n.EndText
	}
	return out
}

func stepNoticeOnAnotherRoute(n panelNotice, s *state.ModelStep, name string) panelNotice {
	n.Group += ".other_route"
	switch {
	case s.Failed:
		n.Text = name + " could not step down a model at a usage limit and is on another route now."
	case s.SetBack != nil:
		n.Text = name + " is on another route. After a failed change of model its first conversation " + s.SetBack.LeftOn() + ". Looptender sets it back to " + state.ModelAt(s.SetBack.Model, s.SetBack.Effort) + " when the loop returns to it."
		n.GroupText = "{n} loops are on another route, and their first conversation was left on another model."
	default:
		n.Text = name + " is on another route. Its first conversation was left on a weaker model and goes back to its stronger one when the loop has returned to it, after " + noticeTime(s.ResetsAt) + "."
		n.GroupText = "{n} loops are on another route, and their first conversation was left on a weaker model."
	}
	return n
}

func noticesNaming(l dockLoop, name string, needs bool, now time.Time) []panelNotice {
	var out []panelNotice
	mid := noticeMid(name)
	add := func(n panelNotice) {
		n.Loop, n.Name = l.Key, name
		if n.Since.IsZero() {
			n.Since = now
		}
		out = append(out, n)
	}
	if archivedLoop(l) {
		return nil
	}
	checked := time.Time{}
	if l.LastCheck.At != nil {
		checked = *l.LastCheck.At
	}
	if v := l.ModelStep; v != nil && v.InForce != nil && !(v.InForce.StoodDown && now.Sub(v.InForce.StoodDownAt) > state.StoodDownShown) {
		s := v.InForce
		n := panelNotice{Kind: noticeModelStep, Severity: sevInfo, Since: s.At, ID: noticeID(noticeModelStep, l.Key, s.At, ""), Group: noticeModelStep + ".down",
			Text: name + " runs on a weaker model until a usage limit resets " + noticeTime(s.ResetsAt) + ".", GroupText: "{n} loops run on a weaker model until a usage limit resets."}
		if s.NoReset {
			n.Text, n.Group = name+" runs on a weaker model after a usage limit that reported no reset. Its stronger model is tried again "+noticeTime(s.ResetsAt)+".", noticeModelStep+".down_no_reset"
			n.GroupText = "{n} loops run on a weaker model after a usage limit that reported no reset."
		}
		switch {
		case s.SetBack != nil:
			n.Severity, n.Group, n.ID = sevNormal, noticeModelStep+".set_back_due", noticeID(noticeModelStep, l.Key, s.At, "set_back_due")
			n.Text = name + ": a change of model at a usage limit failed; " + s.SetBack.RunsOn() + ". Looptender tries again to set it back to " + state.ModelAt(s.SetBack.Model, s.SetBack.Effort) + "."
			n.GroupText = "{n} loops could not be set back after a failed change of model."
		case s.SetBackError != "" && !s.StoodDown && !s.Failed:
			n.Severity, n.Group, n.ID = sevNormal, noticeModelStep+".not_set_back", noticeID(noticeModelStep, l.Key, s.At, "not_set_back")
			n.Text = name + " stays on a weaker model for now: a person stepped in while it was changed, and it could not be set back. It returns to its stronger model after " + noticeTime(s.ResetsAt) + "."
			n.GroupText = "{n} loops stay on a weaker model that could not be set back."
		case s.StoodDown:
			n.Severity, n.Group, n.ID = sevNormal, noticeModelStep+".stayed", noticeID(noticeModelStep, l.Key, s.At, "stayed")
			n.Text, n.GroupText = name+" stays on the model it is on: it was not moved back to its stronger model after the limit reset, because it was no longer on the weaker one or step-down is off.", "{n} loops were not moved back to their stronger model after a limit reset."
			if s.StoodDownWhy != "" {
				n.Text = name + " stays on the model it is on: it was not moved back to its stronger model after the limit reset, because " + s.StoodDownWhy + "."
			}
		case s.Failed:
			n.Severity, n.Group, n.ID = sevNormal, noticeModelStep+".failed", noticeID(noticeModelStep, l.Key, s.At, "failed")
			n.Text, n.GroupText = name+" could not step down a model at a usage limit; it waits for the reset "+noticeTime(s.ResetsAt)+".", "{n} loops could not step down a model at a usage limit."
			if s.NoReset {
				n.Text = name + " could not step down a model at a usage limit that reported no reset; it is not tried again before " + noticeTime(s.ResetsAt) + "."
			}
		}
		if v.OtherRoute && !s.StoodDown {
			n = stepNoticeOnAnotherRoute(n, s, name)
		}
		add(n)
	}
	if q := l.QuietLoop; q != nil && !needs {
		add(panelNotice{Kind: noticeNeedsYou, Severity: sevHigh, Since: q.Since, ID: noticeID(noticeNeedsYou, l.Key, q.Since, "quiet"),
			Text: name + " has finished no turn since " + noticeTime(q.Since.In(now.Location())) + ": " + q.words + ". " + q.action, Group: noticeNeedsYou + ".quiet",
			GroupText: "{n} loops have finished no turn for hours.", EndText: name + " is finishing turns again."})
	}
	if n, ok := modelSwitchNotice(l, name, now); ok {
		add(n)
	}
	if w := l.Waiting; w != nil && needs {
		since := time.Time{}
		if w.Since != nil {
			since = *w.Since
		}
		n := panelNotice{Kind: noticeNeedsYou, Severity: sevHigh, Since: since, ID: noticeID(noticeNeedsYou, l.Key, since, w.Kind),
			Group: noticeNeedsYou + "." + w.Kind}
		switch w.Kind {
		case "asked":
			n.Severity, n.Text, n.GroupText = sevUrgent, name+" is asking you a question.", "{n} loops are asking you a question."
		case "checks":
			n.Text, n.GroupText = name+"'s checks have stopped.", "{n} loops' checks have stopped."
		default:
			n.Text, n.GroupText = name+" is held for you.", "{n} loops are held for you."
		}
		add(n)
	}
	if w := l.Waiting; w != nil && w.Kind == "limit" || l.State == "waiting_on_limit" || l.UsageLimit != nil {
		var reset time.Time
		window, words := "", "usage limit"
		if u := l.UsageLimit; u != nil {
			window = u.WindowKey
			if window == "" {
				window = u.Window
			}
			if w := strings.TrimSpace(u.Words); w != "" && len(w) <= 60 {
				words = w
			}
			if !u.ResetPassed && !u.ResetsAt.IsZero() {
				reset = u.ResetsAt
			}
		} else if lw := l.LimitWait; lw != nil && lw.ResetsAt != nil && !lw.Passed {
			reset = *lw.ResetsAt
		}
		bucket := time.Time{}
		cause := words
		groupCause := words
		if !reset.IsZero() {
			bucket = time.Unix(reset.Unix()/int64(noticeResetBucket/time.Second)*int64(noticeResetBucket/time.Second), 0)
			cause += " until " + noticeTime(reset.In(now.Location()))
		}
		text := name + " stopped: " + cause + "."
		moved := l.Away != nil
		group := noticeLimit + "." + window + "." + strconv.FormatInt(bucket.Unix(), 10)
		if moved {
			text = name + " reached a usage limit and moved to its next route."
			groupCause = "usage limit, moved on"
			group = noticeLimit + ".moved"
		} else if u := l.UsageLimit; u != nil && len(u.Actions) > 0 {
			if w, ok := noticeActionWords[u.Actions[0].Kind]; ok && (u.Actions[0].Kind != "login_bb_directory" || u.OtherAccounts > 0) {
				text += " " + w
			}
		}
		what := window
		if moved {
			what += "moved"
		}
		add(panelNotice{Kind: noticeLimit, Severity: sevHigh, Since: checked, ID: noticeID(noticeLimit, l.Key, bucket, what),
			Text: text, Group: group, GroupText: "{n} loops stopped: " + groupCause + "."})
	}
	if l.Supervisor == "not_answering" && l.State != "stopped" && l.State != "finished" && l.State != "off" && l.State != "paused" {
		add(panelNotice{Kind: noticeSupervisor, Severity: sevHigh, Since: checked, ID: noticeID(noticeSupervisor, l.Key, time.Time{}, ""),
			Text: "Nothing is supervising " + mid + ".", Group: noticeSupervisor, GroupText: "{n} loops have no supervisor."})
	} else if l.CheckedBy.Kind == "stopped" && l.State != "stopped" && l.State != "off" {
		add(panelNotice{Kind: noticeSupervisor, Severity: sevHigh, Since: checked, ID: noticeID(noticeSupervisor, l.Key, time.Time{}, "owner"),
			Text: "Nothing is supervising " + mid + ": its daemon stopped when the loop's owner changed.", Group: noticeSupervisor, GroupText: "{n} loops have no supervisor."})
	} else if l.CheckedBy.Kind == "service_stopped" && l.State != "stopped" && l.State != "off" {
		add(panelNotice{Kind: noticeSupervisor, Severity: sevHigh, Since: checked, ID: noticeID(noticeSupervisor, l.Key, time.Time{}, "service"),
			Text: "Nothing is supervising " + mid + ": its service was refused and stopped. Status says what to do.", Group: noticeSupervisor, GroupText: "{n} loops have no supervisor."})
	}
	if l.LanesFailed != "" {
		add(panelNotice{Kind: noticeLane, Severity: sevNormal, Since: checked, ID: noticeID(noticeLane, l.Key, time.Time{}, ""),
			Text: name + " has a failed lane.", Group: noticeLane, GroupText: "{n} loops have a failed lane."})
	}
	if h := l.Hold; h.State == "held" && !needs && h.Since != nil {
		add(panelNotice{Kind: noticeHold, Severity: sevInfo, Since: *h.Since, ID: noticeID(noticeHold, l.Key, *h.Since, ""),
			Text: name + " was held.", Group: noticeHold, GroupText: "{n} loops were held.", EndText: name + " is no longer held."})
	}
	if f := l.BuildFreshness; f != nil {
		switch {
		case f.State == freshRefused:
			add(panelNotice{Kind: noticeInstall, Severity: sevNormal, ID: noticeID(noticeInstall, l.Key, time.Time{}, "refused"),
				Text: "The installed build was not adopted by " + mid + ".", Group: noticeInstall + ".refused", GroupText: "{n} supervisors did not adopt the installed build."})
		case f.State == freshUpdated && f.SwitchedAt != nil:
			add(panelNotice{Kind: noticeInstall, Severity: sevInfo, Since: *f.SwitchedAt, ID: noticeID(noticeInstall, l.Key, *f.SwitchedAt, "adopted"),
				Text: name + " switched to the installed build.", Group: noticeInstall + ".adopted", GroupText: "{n} supervisors switched to the installed build."})
		}
	}
	if d := l.DiskSpace; d != nil {
		sev := sevNormal
		if d.Level == "critical" {
			sev = sevHigh
		}
		add(panelNotice{Kind: noticeDisk, Severity: sev, ID: noticeID(noticeDisk, l.Key, time.Time{}, d.Level),
			Text: "The disk holding " + mid + "'s state is " + map[bool]string{true: "nearly full", false: "filling"}[d.Level == "critical"] + ".", Group: noticeDisk + "." + d.Level,
			GroupText: "{n} loops are on a disk that is " + map[bool]string{true: "nearly full", false: "filling"}[d.Level == "critical"] + "."})
	}
	for _, lim := range l.Limits {
		if !lim.Reached || (lim.Label != "Deadline" && lim.Label != "Messages sent") {
			continue
		}
		what := map[string]string{"Deadline": "its deadline", "Messages sent": "its send limit"}[lim.Label]
		add(panelNotice{Kind: noticeBound, Severity: sevNormal, ID: noticeID(noticeBound, l.Key, time.Time{}, strings.ToLower(strings.ReplaceAll(lim.Label, " ", "_"))),
			Text: name + " reached " + what + ".", Group: noticeBound + "." + lim.Label, GroupText: "{n} loops reached " + what + "."})
	}
	return out
}

func sortNotices(ns []panelNotice) {
	rank := map[string]int{sevUrgent: 0, sevHigh: 1, sevNormal: 2, sevInfo: 3}
	sort.SliceStable(ns, func(i, j int) bool {
		if rank[ns[i].Severity] != rank[ns[j].Severity] {
			return rank[ns[i].Severity] < rank[ns[j].Severity]
		}
		return ns[i].Since.After(ns[j].Since)
	})
}

func reportNotices(loops []dockLoop, needs []dockNeed, now time.Time) []panelNotice {
	n := map[string]bool{}
	for _, x := range needs {
		n[x.Key] = true
	}
	out := []panelNotice{}
	for _, l := range loops {
		out = append(out, noticesOf(l, n[l.Key], now)...)
	}
	out = append(out, appFormatNotices(loops)...)
	sortNotices(out)
	if len(out) > maxNotices {
		out = out[:maxNotices]
	}
	return out
}

const maxNotices = 40

const maxNoticesBytes = 64 << 10

func noticeGroupSentence(groupText string, n int) string {
	return strings.ReplaceAll(groupText, "{n}", fmt.Sprint(n))
}

const dockResponseMargin = dockMaxResponse * 3 / 4
