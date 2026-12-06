package main

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

// The panel's timing controls: the owner's switch (U13) and a loop's
// reserve (U10), each through the same review and apply steps as
// looptender timing off|on and timing set --reserve, and recorded with the
// kind of caller and "panel". Turning the switch off is open to any session,
// as a pause is: it only lessens activity. Turning it on and lowering a
// reserve, which let timing spend more, need a session a person opened on a
// panel a person started. Raising a reserve follows the loop's ownership,
// as a route change does. A panel started with controls only offers off.
const panelTimingPrefix = "api/v1/timing/"

const (
	panelTimingOff     = "timing_off"
	panelTimingOn      = "timing_on"
	panelTimingReserve = "set_timing_reserve"
)

// panelTimingReview is a reviewed timing change, kept with its form.
type panelTimingReview struct {
	entry   registry.Entry
	who     config.TimingChanger
	sw      *timingSwitchReview
	reserve *timingReserveReview
}

// timingWho is who a timing change from this session is recorded as.
func (c *panelChanges) timingWho(session string) config.TimingChanger {
	switch {
	case c.caller != "":
		return config.TimingChanger{By: "thread " + c.caller, Caller: "bb_thread", Via: "panel"}
	case c.supervised:
		return config.TimingChanger{By: "supervised session", Caller: "supervised_session", Via: "panel"}
	case c.personOpened(session):
		return config.TimingChanger{By: "person", Caller: "person", Via: "panel"}
	}
	return config.TimingChanger{By: "panel session", Caller: "unverified_session", Via: "panel"}
}

// panelReadTiming reads a timing request body: exactly the action, and for
// a reserve's prepare a whole percentage from 0 to 99.
func panelReadTiming(body io.Reader, prepare bool) (action string, percent int64, ok bool) {
	d := json.NewDecoder(body)
	d.UseNumber()
	if v, err := d.Token(); err != nil || v != json.Delim('{') {
		return "", 0, false
	}
	seen := map[string]bool{}
	for d.More() {
		token, err := d.Token()
		key, isKey := token.(string)
		if err != nil || !isKey || seen[key] {
			return "", 0, false
		}
		seen[key] = true
		value, err := d.Token()
		if err != nil {
			return "", 0, false
		}
		switch key {
		case "action":
			s, isString := value.(string)
			if !isString || (s != panelTimingOff && s != panelTimingOn && s != panelTimingReserve) {
				return "", 0, false
			}
			action = s
		case "reserve":
			n, isNumber := value.(json.Number)
			if !prepare || !isNumber {
				return "", 0, false
			}
			if percent, err = n.Int64(); err != nil || percent < 0 || percent > 99 {
				return "", 0, false
			}
		default:
			return "", 0, false
		}
	}
	if v, err := d.Token(); err != nil || v != json.Delim('}') {
		return "", 0, false
	}
	if _, err := d.Token(); err != io.EOF {
		return "", 0, false
	}
	if action == "" || seen["reserve"] != (prepare && action == panelTimingReserve) {
		return "", 0, false
	}
	return action, percent, true
}

func (c *panelChanges) serveTiming(w http.ResponseWriter, r *http.Request, rest, session string) {
	key, step, ok := strings.Cut(strings.TrimPrefix(rest, panelTimingPrefix), "/")
	if !ok || !panelKeyPattern.MatchString(key) || (step != "prepare" && step != "confirm") || r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	action, percent, ok := panelReadTiming(http.MaxBytesReader(w, r.Body, panelMaxBody), step == "prepare")
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	// Controls only: pause, stop, resume, and turning timing off.
	if c.controlsOnly && action != panelTimingOff {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	var reply panelChangeReply
	if step == "prepare" {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(panelFormHeader)), []byte(c.prepareValue(session))) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		reply = c.prepareTiming(session, key, action, percent)
	} else {
		reply = c.confirmTiming(session, key, action, r.Header.Get(panelFormHeader))
	}
	reply.SchemaVersion = 1
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

var panelTimingCallerWords = map[string]string{"person": "you", "bb_thread": "the BB thread that started this panel", "supervised_session": "the supervised session that started this panel", "unverified_session": "a panel session not shown to be a person's"}

func panelTimingRefused(text string) panelChangeReply {
	return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: text}}
}

func (c *panelChanges) prepareTiming(session, key, action string, percent int64) panelChangeReply {
	entry, _, _, ok := panelEntry(c.registry, key)
	if !ok {
		return panelTimingRefused("This loop is no longer registered. Nothing was changed.")
	}
	who := c.timingWho(session)
	person := who.Caller == "person"
	review := &panelTimingReview{entry: entry, who: who}
	var title, confirm string
	var lines []dockText
	recorded := txt("Recorded as made by " + panelTimingCallerWords[who.Caller] + ", from the panel, with the time.")
	switch action {
	case panelTimingOff, panelTimingOn:
		off := action == panelTimingOff
		r, ref := reviewTimingSwitch(off, who, person)
		if ref != nil {
			if !off && !person {
				return panelTimingRefused("Only a person can turn timing back on: open the panel from an ordinary terminal outside BB. Turning it off works from any panel. Nothing was changed.")
			}
			return panelTimingRefused("The timing switch cannot be changed here: " + strings.TrimPrefix(ref.text, "timing on: ") + ".")
		}
		if r.out.Outcome == "unchanged" {
			return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: map[bool]string{true: "Timing is already off on this device. Nothing was changed.", false: "Timing is already on on this device. Nothing was changed."}[off]}}
		}
		review.sw = r
		if off {
			title, confirm = "Turn timing off on this device?", "Turn timing off"
			lines = []dockText{
				txt("Timing: " + r.out.Switch + " → off, for every loop on this device."),
				txt("From each loop's next check: no timing probe and no step. A loop on a step returns to its first route at its next turn boundary, never during a turn."),
				txt("Each loop's own timing setting is kept and applies again when timing is turned back on."),
			}
		} else {
			title, confirm = "Turn timing on on this device?", "Turn timing on"
			lines = []dockText{
				txt("Timing: off → on, for every loop on this device."),
				txt("From each loop's next check, loops whose own timing is on probe and step again as configured, within their reserve."),
			}
		}
	case panelTimingReserve:
		cfg, ok := clientConfig(entry)
		if !ok {
			return panelTimingRefused("This loop's configuration cannot be read. Nothing was changed.")
		}
		r, ref := reviewTimingReserve(cfg, float64(percent)/100, person)
		if ref != nil {
			if ref.code == exitSkipped {
				return panelTimingRefused("The configuration changed since it was read. Nothing was changed; read the loop and review again.")
			}
			if strings.Contains(ref.text, "only a person") {
				return panelTimingRefused("Only a person can lower a reserve: open the panel from an ordinary terminal outside BB. Raising it works here. Nothing was changed.")
			}
			if cfg.Loop.Timing == nil {
				return panelTimingRefused("This loop has no timing section, so it has no reserve. Nothing was changed.")
			}
			return panelTimingRefused("This reserve cannot be changed here; edit loop.timing.reserve by hand or use looptender timing set. Nothing was changed.")
		}
		if r.out.Outcome == "unchanged" {
			return panelChangeReply{Result: &panelResult{Outcome: "unchanged", Text: "The reserve is already " + config.ReservePercent(r.out.After) + ". Nothing was changed."}}
		}
		review.reserve = r
		title, confirm = "Change the timing reserve for "+entry.Loop+"?", "Save reserve"
		lines = []dockText{
			txt("Reserve: " + config.ReservePercent(r.out.Before) + " → " + config.ReservePercent(r.out.After) + " of each named window."),
			txt("Timing steps up only while more than this share would remain, and steps back or down as soon as the readings project it reaching into it."),
			txt("Only loop.timing.reserve changes in the configuration file. A running daemon uses it after its next configuration reload."),
		}
	}
	lines = append(lines, recorded)
	value, err := panelRandom(32)
	if err != nil {
		return panelTimingRefused("A review could not be created. Nothing was changed.")
	}
	expires := c.now().Add(panelHoldFormTTL)
	c.keep(value, panelForm{session: session, key: key, action: action, expires: expires, timing: review})
	return panelChangeReply{Preview: &panelPreview{Action: action, Key: key, Title: title, Lines: lines, Confirm: confirm, Form: value, ExpiresAt: expires,
		Lost: "Whether the change was saved is unknown. Read the loop before reviewing again; do not repeat the confirmation.", Refused: "Nothing was changed. Read the loop and review again."}}
}

func (c *panelChanges) confirmTiming(session, key, action, value string) panelChangeReply {
	f, ok := c.take(value)
	if !ok || f.session != session || f.key != key || f.action != action || f.timing == nil || !c.now().Before(f.expires) {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review expired or was already used. Nothing was changed."}}
	}
	review := f.timing
	fresh, _, _, ok := panelEntry(c.registry, key)
	if !ok || fresh.ID != review.entry.ID || fresh.ConfigPath != review.entry.ConfigPath || fresh.StateDir != review.entry.StateDir || fresh.Loop != review.entry.Loop {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The loop's registration changed. Nothing was changed; review again."}}
	}
	now := c.now().UTC()
	if review.sw != nil {
		if _, ref := review.sw.apply(review.who, now, true); ref != nil {
			return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The timing switch changed since the review or could not be saved. Nothing was changed; read and review again."}}
		}
		c.reader.forget()
		if review.sw.off {
			return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Timing is off on this device from each loop's next check. Each loop's own setting is kept."}}
		}
		return panelChangeReply{Result: &panelResult{Outcome: "done", Text: "Timing is on on this device from each loop's next check."}}
	}
	out, recorded, ref := review.reserve.apply(review.who, c.caller, now)
	if ref != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "The loop changed, a check is running, or it is not this panel's to change. Nothing was changed; read and review again."}}
	}
	c.reader.forget()
	text := "Reserve saved: " + config.ReservePercent(out.Before) + " → " + config.ReservePercent(out.After) + ". A running daemon uses it after its next configuration reload."
	if !recorded {
		text += " The change could not be added to its record, so the record is incomplete."
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: text}}
}
