package telegram

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const (
	ActionPause         = "pause"
	ActionStop          = "stop"
	ActionPrepareResume = "prepare_resume"
	ActionResume        = "resume"
	ActionRestart       = "restart"

	MaxCallbackDataBytes = 64

	ExpectDigestPrefixLen = 16

	MaxButtonsPerRow = 3

	ConfirmNameRunes = 16
)

type ControlCallback struct {
	Action         string
	RegistrationID string
	ExpectPrefix   string
	TicketID       string
}

func EncodeControlCallback(cb ControlCallback) (string, error) {
	if !validRegistrationID(cb.RegistrationID) {
		return "", fmt.Errorf("%w: invalid registration id", ErrInvalidConfig)
	}
	if cb.Action == ActionResume || cb.Action == ActionRestart {
		if cb.ExpectPrefix != "" {
			return "", fmt.Errorf("%w: resume callback does not carry digest prefix", ErrInvalidConfig)
		}
		if !validTicketID(cb.TicketID) {
			return "", fmt.Errorf("%w: invalid resume ticket id", ErrInvalidConfig)
		}
		loopRaw, err := hex.DecodeString(strings.TrimPrefix(cb.RegistrationID, "loop_"))
		if err != nil || len(loopRaw) != 16 {
			return "", fmt.Errorf("%w: invalid registration id", ErrInvalidConfig)
		}
		ticketRaw, err := hex.DecodeString(strings.TrimPrefix(cb.TicketID, "resume_"))
		if err != nil || len(ticketRaw) != 16 {
			return "", fmt.Errorf("%w: invalid resume ticket id", ErrInvalidConfig)
		}
		code := "r"
		if cb.Action == ActionRestart {
			code = "rs"
		}
		out := code + ":" + base64.RawURLEncoding.EncodeToString(loopRaw) + ":" + base64.RawURLEncoding.EncodeToString(ticketRaw)
		if len(out) > MaxCallbackDataBytes {
			return "", fmt.Errorf("%w: callback payload exceeds %d bytes", ErrInvalidConfig, MaxCallbackDataBytes)
		}
		return out, nil
	}
	if cb.TicketID != "" {
		return "", fmt.Errorf("%w: ticket id is valid only for resume callbacks", ErrInvalidConfig)
	}
	var code string
	switch cb.Action {
	case ActionPause:
		code = "p"
	case ActionStop:
		code = "s"
	case ActionPrepareResume:
		code = "pr"
	default:
		return "", fmt.Errorf("%w: unsupported control action", ErrInvalidConfig)
	}
	if cb.ExpectPrefix != "" && !validHexPrefix(cb.ExpectPrefix) {
		return "", fmt.Errorf("%w: invalid control digest prefix", ErrInvalidConfig)
	}
	out := code + ":" + cb.RegistrationID
	if cb.ExpectPrefix != "" {
		out += ":" + cb.ExpectPrefix
	}
	if len(out) > MaxCallbackDataBytes {
		return "", fmt.Errorf("%w: callback payload exceeds %d bytes", ErrInvalidConfig, MaxCallbackDataBytes)
	}
	return out, nil
}

func DecodeControlCallback(data string) (ControlCallback, bool) {
	if len(data) == 0 || len(data) > MaxCallbackDataBytes {
		return ControlCallback{}, false
	}
	parts := strings.Split(data, ":")
	if parts[0] == "r" || parts[0] == "rs" {
		if len(parts) != 3 || len(parts[1]) != 22 || len(parts[2]) != 22 {
			return ControlCallback{}, false
		}
		loopRaw, err := base64.RawURLEncoding.DecodeString(parts[1])
		if err != nil || len(loopRaw) != 16 || base64.RawURLEncoding.EncodeToString(loopRaw) != parts[1] {
			return ControlCallback{}, false
		}
		ticketRaw, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil || len(ticketRaw) != 16 || base64.RawURLEncoding.EncodeToString(ticketRaw) != parts[2] {
			return ControlCallback{}, false
		}
		action := ActionResume
		if parts[0] == "rs" {
			action = ActionRestart
		}
		return ControlCallback{
			Action:         action,
			RegistrationID: "loop_" + hex.EncodeToString(loopRaw),
			TicketID:       "resume_" + hex.EncodeToString(ticketRaw),
		}, true
	}
	if len(parts) != 2 && len(parts) != 3 {
		return ControlCallback{}, false
	}
	var action string
	switch parts[0] {
	case "p":
		action = ActionPause
	case "s":
		action = ActionStop
	case "pr":
		action = ActionPrepareResume
	default:
		return ControlCallback{}, false
	}
	if !validRegistrationID(parts[1]) {
		return ControlCallback{}, false
	}
	var prefix string
	if len(parts) == 3 {
		if !validHexPrefix(parts[2]) {
			return ControlCallback{}, false
		}
		prefix = parts[2]
	}
	return ControlCallback{
		Action:         action,
		RegistrationID: parts[1],
		ExpectPrefix:   prefix,
	}, true
}

func validRegistrationID(id string) bool {
	if !strings.HasPrefix(id, "loop_") || len(id) != 37 {
		return false
	}
	return isLowerHex(id[5:])
}

func validTicketID(id string) bool {
	if !strings.HasPrefix(id, "resume_") || len(id) != 39 {
		return false
	}
	return isLowerHex(id[7:])
}

func validHexPrefix(p string) bool {
	return len(p) == ExpectDigestPrefixLen && isLowerHex(p)
}

func isLowerHex(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func ParseCommand(text, botUsername string) (cmd, args string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	first := trimmed
	if idx := strings.IndexAny(trimmed, " \t\r\n"); idx >= 0 {
		first = trimmed[:idx]
		args = strings.TrimSpace(trimmed[idx:])
	}
	raw := strings.TrimPrefix(first, "/")
	if raw == "" {
		return "", "", false
	}
	name, target, hasTarget := strings.Cut(raw, "@")
	if hasTarget {
		want := strings.TrimPrefix(strings.TrimSpace(botUsername), "@")
		if want == "" || !strings.EqualFold(target, want) {
			return "", "", false
		}
	}
	name = strings.ToLower(name)
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return "", "", false
		}
	}
	if name == "" {
		return "", "", false
	}
	return name, args, true
}

func CallbackStale(u Update, now time.Time, maxAge time.Duration) bool {
	if maxAge <= 0 {
		return false
	}
	if u.CallbackQuery == nil || u.CallbackQuery.Message == nil || u.CallbackQuery.Message.Date <= 0 {
		return true
	}
	sentAt := time.Unix(u.CallbackQuery.Message.Date, 0).UTC()
	return now.UTC().Sub(sentAt) > maxAge
}

func AuthorizeCallbackAt(rec PairingRecord, u Update, now time.Time, maxAge time.Duration) bool {
	return AuthorizeCallback(rec, u) && !CallbackStale(u, now, maxAge)
}

type LoopStatusItem struct {
	RegistrationID string
	Loop           string
	Outcome        string
	ControlState   string
	Observed       bool
	Paused         bool
	Stop           bool
	AwaitingUser   bool
	Completed      bool
	Overdue        bool
	LimitWait      string
	WaitUntil      string
	DiskLevel      string
	Freshness      string
	LastAction     string
	LastOutcome    string
	ExpectPrefix   string
	CanPause       bool
	CanStop        bool
	CanResume      bool
	Archived       bool
	NoResume       string
}

const (
	NoResumeArchived    = "archived"
	NoResumeSuperseded  = "superseded"
	NoResumeDisabled    = "disabled"
	NoResumeNotHeld     = "not_held"
	NoResumeUnavailable = "unavailable"
	NoResumeSavedHold   = "saved_hold"
	NoResumeNextCheck   = "next_check"
)

var noResumeWords = map[string]string{
	NoResumeArchived:    "No Resume: this loop is archived. To resume it, unarchive it on the computer first.",
	NoResumeSuperseded:  "No Resume: another loop has taken over this loop's work.",
	NoResumeDisabled:    "No Resume: supervision is turned off for this loop. Turn it on at the computer.",
	NoResumeNotHeld:     "No Resume: this loop is not held.",
	NoResumeUnavailable: "No Resume: this loop's status could not be read.",
	NoResumeSavedHold:   "No Resume: a saved stop or pause on the computer cannot be read. Settle that there first.",
	NoResumeNextCheck:   "No Resume yet: the next check moves this hold into the loop's controls, and Resume is offered then. On the computer it can be resumed now.",
}

func NoResumeText(reason string) string { return noResumeWords[reason] }

func onDevice(device string) string {
	if dev := sanitizeInline(device); dev != "" {
		return " on " + dev
	}
	return ""
}

func NoLoopsText(device string) string {
	return "No registered loops" + onDevice(device) + "."
}

func FormatStatusMessage(device string, items []LoopStatusItem, now time.Time) (string, *InlineKeyboardMarkup) {
	dev := sanitizeInline(device)
	var header string
	if dev != "" {
		header = fmt.Sprintf("looptender status (%s) — %d registered loop(s)", dev, len(items))
	} else {
		header = fmt.Sprintf("looptender status — %d registered loop(s)", len(items))
	}
	if !now.IsZero() {
		header += " | " + now.UTC().Format(time.RFC3339)
	}
	if len(items) == 0 {
		return TruncateRunes(header+"\n"+NoLoopsText(dev), MaxMessageRunes), nil
	}

	var lines []string
	lines = append(lines, header)
	for _, item := range items {
		name := RedactLoopName(item.Loop)
		if name == "" {
			name = "loop"
		}
		state := sanitizeInline(item.ControlState)
		if state == "" {
			state = sanitizeInline(item.Outcome)
		}
		if state == "" {
			state = "unknown"
		}
		if item.Archived {
			state = "archived"
			item.Overdue, item.Freshness = false, ""
		}

		var details []string
		if item.Observed {
			details = append(details, "observed")
		}
		var holds []string
		if item.Paused {
			holds = append(holds, "paused")
		}
		if item.Stop {
			holds = append(holds, "stop")
		}
		if item.AwaitingUser {
			holds = append(holds, "awaiting-user")
		}
		if item.Completed {
			holds = append(holds, "completed")
		}
		if len(holds) > 0 {
			details = append(details, "holds: "+strings.Join(holds, ","))
		}
		if w := sanitizeInline(item.WaitUntil); w != "" {
			details = append(details, "wait: "+w)
		}
		if lw := sanitizeInline(item.LimitWait); lw != "" {
			details = append(details, lw)
		}
		if item.Overdue {
			details = append(details, "checks overdue")
		}
		if dl := sanitizeInline(item.DiskLevel); dl != "" {
			details = append(details, "disk: "+dl)
		}
		if f := sanitizeInline(item.Freshness); f != "" {
			details = append(details, "check: "+f)
		}
		if act := sanitizeInline(item.LastAction); act != "" {
			last := act
			if out := sanitizeInline(item.LastOutcome); out != "" {
				last += "/" + out
			}
			details = append(details, "last: "+last)
		}
		line := fmt.Sprintf("- %s: %s", name, state)
		if len(details) > 0 {
			line += " (" + strings.Join(details, "; ") + ")"
		}
		lines = append(lines, line)
	}

	var markup *InlineKeyboardMarkup
	if len(items) == 1 {
		if rows := LoopActionRows(items[0]); len(rows) > 0 {
			markup = &InlineKeyboardMarkup{InlineKeyboard: rows}
		}
	}
	return TruncateRunes(strings.Join(lines, "\n"), MaxMessageRunes), markup
}

func LoopActionRows(item LoopStatusItem) [][]InlineKeyboardButton {
	button := func(on bool, action, label string) []InlineKeyboardButton {
		if !on {
			return nil
		}
		data, err := EncodeControlCallback(ControlCallback{Action: action, RegistrationID: item.RegistrationID, ExpectPrefix: item.ExpectPrefix})
		if err != nil {
			return nil
		}
		return []InlineKeyboardButton{{Text: label, CallbackData: data}}
	}
	var rows [][]InlineKeyboardButton
	if row := append(button(item.CanPause, ActionPause, "Pause"), button(item.CanResume, ActionPrepareResume, "Resume…")...); len(row) > 0 {
		rows = append(rows, row)
	}
	if row := button(item.CanStop, ActionStop, "Stop"); len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

func ButtonRows(buttons []InlineKeyboardButton) [][]InlineKeyboardButton {
	var rows [][]InlineKeyboardButton
	for len(buttons) > 0 {
		n := min(len(buttons), MaxButtonsPerRow)
		rows = append(rows, buttons[:n:n])
		buttons = buttons[n:]
	}
	return rows
}

type ResumeReview struct {
	Device         string
	Loop           string
	RegistrationID string
	TicketID       string
	ExpiresAt      time.Time
	ControlState   string
	Paused         bool
	Stop           bool
	AwaitingUser   bool
	Completed      bool
	Freshness      string
	LastAction     string
	LastOutcome    string
	SetBy          map[string]string
	HasNote        bool

	FreshProgressLimit string
}

const (
	HoldSetterPerson  = "a person"
	HoldSetterAgent   = "the loop's own agent"
	HoldSetterThread  = "another BB thread"
	HoldSetterCheck   = "a check by the supervisor"
	HoldSetterClient  = "a local client (the menu, the panel or Telegram)"
	HoldSetterRequest = "a request file in the loop's folder"
	HoldSetterUnknown = "someone the records do not show"
)

func (r ResumeReview) holdLines() []string {
	var out []string
	add := func(on bool, key, words string) {
		if !on {
			return
		}
		by := r.SetBy[key]
		if by == "" {
			by = HoldSetterUnknown
		}
		out = append(out, "- "+words+", set by "+by)
	}
	add(r.Paused, "paused", "paused")
	add(r.Stop, "stop", "stopped")
	add(r.AwaitingUser, "awaiting-user", "waiting for a person")
	add(r.Completed, "completed", "marked finished")
	return out
}

func (r ResumeReview) Restarts() bool { return r.Stop || r.Completed }

func FormatRestartConfirmMessage(r ResumeReview) (string, *InlineKeyboardMarkup, error) {
	data, err := EncodeControlCallback(ControlCallback{Action: ActionResume, RegistrationID: r.RegistrationID, TicketID: r.TicketID})
	if err != nil {
		return "", nil, err
	}
	name := RedactLoopName(r.Loop)
	if name == "" {
		name = "loop"
	}
	q := "This loop was stopped. Start it again?"
	if !r.Stop {
		q = "This loop was marked finished. Start it again?"
	}
	lines := []string{fmt.Sprintf("[looptender] start again — %s", name), q, "Confirming clears every hold below; the next check decides what to send:"}
	lines = append(lines, r.holdLines()...)
	if r.FreshProgressLimit != "" {
		lines = append(lines, "The time without Git progress starts over: a fresh limit of "+r.FreshProgressLimit+".")
	}
	if !r.ExpiresAt.IsZero() {
		lines = append(lines, "Single-use ticket expires: "+r.ExpiresAt.UTC().Format(time.RFC3339))
	}
	return TruncateRunes(strings.Join(lines, "\n"), MaxMessageRunes), &InlineKeyboardMarkup{InlineKeyboard: [][]InlineKeyboardButton{{{Text: "Yes, start " + TruncateRunes(name, ConfirmNameRunes) + " again", CallbackData: data}}}}, nil
}

func FormatResumeReviewMessage(r ResumeReview) (string, *InlineKeyboardMarkup, error) {
	action := ActionResume
	if r.Restarts() {
		action = ActionRestart
	}
	data, err := EncodeControlCallback(ControlCallback{
		Action:         action,
		RegistrationID: r.RegistrationID,
		TicketID:       r.TicketID,
	})
	if err != nil {
		return "", nil, err
	}
	name := RedactLoopName(r.Loop)
	if name == "" {
		name = "loop"
	}
	header := fmt.Sprintf("[looptender] resume review — %s", name)
	if dev := sanitizeInline(r.Device); dev != "" {
		header += " (" + dev + ")"
	}
	var lines []string
	lines = append(lines, header)
	if st := sanitizeInline(r.ControlState); st != "" {
		lines = append(lines, "State: "+st)
	}
	if holds := r.holdLines(); len(holds) > 0 {
		lines = append(lines, "Holds to clear:")
		lines = append(lines, holds...)
	} else {
		lines = append(lines, "Holds to clear: none")
	}
	if r.HasNote {
		lines = append(lines, "The hold has a note: see it on your computer (looptender status).")
	}
	if f := sanitizeInline(r.Freshness); f != "" {
		lines = append(lines, "Check freshness: "+f)
	}
	if act := sanitizeInline(r.LastAction); act != "" {
		last := act
		if out := sanitizeInline(r.LastOutcome); out != "" {
			last += "/" + out
		}
		lines = append(lines, "Last check: "+last)
	}
	if !r.ExpiresAt.IsZero() {
		lines = append(lines, "Single-use ticket expires: "+r.ExpiresAt.UTC().Format(time.RFC3339))
	}
	text := "Confirm resume " + TruncateRunes(name, ConfirmNameRunes)
	if r.Restarts() {
		lines = append(lines, "It was stopped or marked finished: the next tap asks separately whether to start it again. Nothing is cleared yet.")
		text = "Start again…"
	} else if r.FreshProgressLimit != "" {
		lines = append(lines, "Confirming clears these holds"+onDevice(r.Device)+", and the time without Git progress starts over: a fresh limit of "+r.FreshProgressLimit+". Other loop-wide limits are unchanged; supervision is not enabled or started.")
	} else {
		lines = append(lines, "Confirming clears these holds"+onDevice(r.Device)+". Loop-wide limits are unchanged; supervision is not enabled or started.")
	}
	markup := &InlineKeyboardMarkup{
		InlineKeyboard: [][]InlineKeyboardButton{{{
			Text:         text,
			CallbackData: data,
		}}},
	}
	return TruncateRunes(strings.Join(lines, "\n"), MaxMessageRunes), markup, nil
}

func FormatHelpMessage(mode string) string {
	m := sanitizeInline(mode)
	if m == "" {
		m = ModeAlerts
	}
	return strings.Join([]string{
		fmt.Sprintf("looptender commands (mode: %s)", m),
		"/status: loops and their buttons",
		"/afk: away 12h; /afk --24h, /afk quiet",
		"/back: end away mode",
		"/resume: how to resume a loop",
		"/help: this list",
	}, "\n")
}
