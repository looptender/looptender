package reply

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	FileName = "replies.json"
	Version  = 1

	MaxBytes   = 8 << 10
	MaxPending = 4
	MaxPerDay  = 20
	maxRecords = 4 * MaxPerDay * 31

	PendingFor  = 7 * 24 * time.Hour
	KeepTextFor = 24 * time.Hour
	KeepFor     = 30 * 24 * time.Hour

	SurfaceStudio   = "studio"
	SurfaceTerminal = "terminal"

	Pending      = "pending"
	Sent         = "sent"
	Unknown      = "unknown"
	Failed       = "failed"
	Withdrawn    = "withdrawn"
	Expired      = "expired"
	NotSent      = "not_sent"
	NotSentMoved = "not_sent_moved"
)

var idPattern = regexp.MustCompile(`^reply_[0-9a-f]{32}$`)

var (
	ErrEmpty       = errors.New("the reply is empty")
	ErrTooLong     = fmt.Errorf("the reply is longer than %d bytes", MaxBytes)
	ErrNotUTF8     = errors.New("the reply is not UTF-8 text")
	ErrControl     = errors.New("the reply contains a control character; only newline and tab are allowed")
	ErrHidden      = errors.New("the reply contains an invisible formatting character (a direction override, a zero-width character or a line or paragraph separator), which could make it read differently from what was typed")
	ErrPendingCap  = fmt.Errorf("this loop already has %d replies waiting; withdraw one or wait until they are sent", MaxPending)
	ErrDayCap      = fmt.Errorf("this loop has had %d replies today (UTC); try again tomorrow", MaxPerDay)
	ErrRecordFull  = errors.New("this loop's reply record is full; a reply leaves it 30 days after it was sent, withdrawn or otherwise settled")
	ErrNotFound    = errors.New("no reply with that id")
	ErrNotPending  = errors.New("that reply is no longer waiting")
	ErrBadID       = errors.New("not a reply id")
	ErrBadSurface  = errors.New("unknown reply surface")
	ErrUnreadable  = errors.New("the reply record replies.json is unreadable or not this build's; it is left as it is and no reply is sent")
	ErrAlreadySent = errors.New("that reply was already handed to the loop's session")
)

type Reply struct {
	ID         string    `json:"id"`
	Text       string    `json:"text,omitempty"`
	Bytes      int       `json:"bytes"`
	Digest     string    `json:"digest"`
	Surface    string    `json:"surface"`
	Generation uint64    `json:"generation,omitempty"`
	Target     string    `json:"target"`
	CreatedAt  time.Time `json:"createdAt"`
	Status     string    `json:"status"`
	SettledAt  time.Time `json:"settledAt,omitzero"`
}

type File struct {
	Version int     `json:"version"`
	Replies []Reply `json:"replies"`
}

type Binding struct {
	Generation uint64
	Target     string
}

func ValidID(id string) bool { return idPattern.MatchString(id) }

func Validate(text string) error {
	switch {
	case !utf8.ValidString(text):
		return ErrNotUTF8
	case len(text) > MaxBytes:
		return ErrTooLong
	case strings.TrimSpace(text) == "":
		return ErrEmpty
	}
	runes := []rune(text)
	for i, r := range runes {
		switch {
		case r != '\n' && r != '\t' && unicode.IsControl(r):
			return ErrControl
		case r == zeroWidthJoiner:
			if !joinsPictographs(runes, i) && !joinsLetters(runes, i) {
				return ErrHidden
			}
		case r == zeroWidthNonJoiner:
			if !joinsLetters(runes, i) {
				return ErrHidden
			}
		case r == textPresentation || r == emojiPresentation:
			if i == 0 || !presentationBase(runes[i-1]) {
				return ErrHidden
			}
		case hiddenRune(r):
			return ErrHidden
		}
	}
	return nil
}

const (
	zeroWidthJoiner    = '\u200d'
	zeroWidthNonJoiner = '\u200c'
	softHyphen         = "\u00ad"
	textPresentation   = '\ufe0e'
	emojiPresentation  = '\ufe0f'
)

func hiddenRune(r rune) bool {
	switch {
	case unicode.Is(unicode.Cf, r), unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r):
		return true
	case unicode.Is(unicode.Variation_Selector, r):
		return true
	case r == '\u034f', r == '\u115f', r == '\u1160', r == '\u3164', r == '\uffa0', r == '\u2800':
		return true
	}
	return false
}

var joinerScripts = []*unicode.RangeTable{
	unicode.Arabic, unicode.Devanagari, unicode.Bengali, unicode.Gurmukhi, unicode.Gujarati, unicode.Oriya,
	unicode.Tamil, unicode.Telugu, unicode.Kannada, unicode.Malayalam, unicode.Sinhala,
}

func letterOrMark(r rune) bool { return unicode.IsLetter(r) || unicode.IsMark(r) }

func joinsLetters(runes []rune, i int) bool {
	if i == 0 || i+1 >= len(runes) {
		return false
	}
	before := i - 1
	for before > 0 && unicode.IsMark(runes[before]) && unicode.Is(unicode.Inherited, runes[before]) {
		before--
	}
	b, n := runes[before], runes[i+1]
	if !letterOrMark(b) || !letterOrMark(n) {
		return false
	}
	for _, script := range joinerScripts {
		if unicode.Is(script, b) && unicode.Is(script, n) {
			return true
		}
	}
	return false
}

func Clean(text string) string { return strings.ReplaceAll(text, softHyphen, "") }

func presentationBase(r rune) bool {
	return unicode.Is(unicode.So, r) || (r >= '0' && r <= '9') || r == '#' || r == '*'
}

func skinTone(r rune) bool { return r >= 0x1f3fb && r <= 0x1f3ff }

func joinsPictographs(runes []rune, i int) bool {
	before := i - 1
	for before >= 0 && (runes[before] == emojiPresentation || skinTone(runes[before])) {
		before--
	}
	return before >= 0 && i+1 < len(runes) && unicode.Is(unicode.So, runes[before]) && unicode.Is(unicode.So, runes[i+1])
}

func Close(f File, now time.Time) (File, bool) {
	return Settle(f, Facts{Archived: true, Now: now})
}

func New(text, surface string, b Binding, now time.Time) (Reply, error) {
	text = Clean(text)
	if err := Validate(text); err != nil {
		return Reply{}, err
	}
	if surface != SurfaceStudio && surface != SurfaceTerminal {
		return Reply{}, ErrBadSurface
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return Reply{}, err
	}
	sum := sha256.Sum256([]byte(text))
	return Reply{
		ID: "reply_" + hex.EncodeToString(raw[:]), Text: text, Bytes: len(text), Digest: hex.EncodeToString(sum[:]),
		Surface: surface, Generation: b.Generation, Target: b.Target, CreatedAt: now.UTC(), Status: Pending,
	}, nil
}

func (r Reply) Valid() bool {
	if !ValidID(r.ID) || r.CreatedAt.IsZero() || r.Target == "" || len(r.Target) > 128 || len(r.Digest) != 64 {
		return false
	}
	if r.Surface != SurfaceStudio && r.Surface != SurfaceTerminal {
		return false
	}
	if r.Bytes <= 0 || r.Bytes > MaxBytes || (r.Text != "" && len(r.Text) != r.Bytes) {
		return false
	}
	switch r.Status {
	case Pending:
		return r.Text != "" && r.SettledAt.IsZero()
	case Sent, Unknown, Failed, Withdrawn, Expired, NotSent, NotSentMoved:
		return !r.SettledAt.IsZero()
	}
	return false
}

func (f File) Valid() bool {
	if f.Version != Version || len(f.Replies) > maxRecords {
		return false
	}
	seen := map[string]bool{}
	for _, r := range f.Replies {
		if !r.Valid() || seen[r.ID] {
			return false
		}
		seen[r.ID] = true
	}
	return true
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.UTC().Date()
	by, bm, bd := b.UTC().Date()
	return ay == by && am == bm && ad == bd
}

func delivered(r Reply) bool {
	return r.Status == Sent || r.Status == Unknown || r.Status == Failed
}

func Counts(f File) (pending int) {
	for _, r := range f.Replies {
		if r.Status == Pending {
			pending++
		}
	}
	return pending
}

func DeliveredOn(f File, day time.Time) int {
	n := 0
	for _, r := range f.Replies {
		if delivered(r) && sameDay(r.SettledAt, day) {
			n++
		}
	}
	return n
}

func Admit(f File, now time.Time) error {
	if Counts(f) >= MaxPending {
		return ErrPendingCap
	}
	today := DeliveredOn(f, now)
	for _, r := range f.Replies {
		if r.Status == Pending {
			today++
		}
	}
	if today >= MaxPerDay {
		return ErrDayCap
	}
	return nil
}

type Facts struct {
	Binding  Binding
	Ended    bool
	Archived bool
	Now      time.Time
}

func Settle(f File, in Facts) (File, bool) {
	changed := false
	out := make([]Reply, 0, len(f.Replies))
	for _, r := range f.Replies {
		age := in.Now.Sub(r.CreatedAt)
		switch {
		case r.Status == Pending && (in.Ended || in.Archived):
			r.Status, r.SettledAt = NotSent, in.Now.UTC()
			changed = true
		case r.Status == Pending && age >= PendingFor:
			r.Status, r.SettledAt, r.Text = Expired, in.Now.UTC(), ""
			changed = true
		case r.Status == Pending && (r.Generation != in.Binding.Generation || r.Target != in.Binding.Target):
			r.Status, r.SettledAt = NotSentMoved, in.Now.UTC()
			changed = true
		}
		if r.Status != Pending && r.Text != "" && (in.Archived || in.Now.Sub(r.SettledAt) >= KeepTextFor) {
			r.Text = ""
			changed = true
		}
		if r.Status != Pending && in.Now.Sub(r.SettledAt) >= KeepFor {
			changed = true
			continue
		}
		out = append(out, r)
	}
	f.Replies = out
	return f, changed
}

func Due(f File, b Binding, now time.Time) []Reply {
	room := MaxPerDay - DeliveredOn(f, now)
	var due []Reply
	for _, r := range f.Replies {
		if room <= 0 {
			break
		}
		if r.Status == Pending && r.Generation == b.Generation && r.Target == b.Target && now.Sub(r.CreatedAt) < PendingFor {
			due = append(due, r)
			room--
		}
	}
	return due
}

func Withdraw(f File, id string, now time.Time) (File, error) {
	for i, r := range f.Replies {
		if r.ID != id {
			continue
		}
		switch {
		case r.Status == Pending:
			f.Replies[i].Status, f.Replies[i].SettledAt, f.Replies[i].Text = Withdrawn, now.UTC(), ""
			return f, nil
		case delivered(r):
			return f, ErrAlreadySent
		}
		return f, ErrNotPending
	}
	return f, ErrNotFound
}

func Remove(f File, id string) (File, error) {
	for i, r := range f.Replies {
		if r.ID != id {
			continue
		}
		if r.Status != Pending {
			return f, ErrAlreadySent
		}
		f.Replies = append(f.Replies[:i:i], f.Replies[i+1:]...)
		return f, nil
	}
	return f, ErrNotFound
}

func Mark(f File, ids []string, status string, now time.Time) File {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for i, r := range f.Replies {
		if !want[r.ID] {
			continue
		}
		r.Status, r.SettledAt = status, now.UTC()
		if status == Sent || status == Expired || status == Withdrawn {
			r.Text = ""
		}
		f.Replies[i] = r
	}
	return f
}

const QuotePrefix = "| "

func Frame(r Reply) string {
	at := r.CreatedAt.UTC().Format("2006-01-02 15:04") + " UTC"
	first := "A person replied to this loop in Looptender Studio at " + at + "."
	if r.Surface == SurfaceTerminal {
		first = "A person replied to this loop from a terminal with `looptender reply` at " + at + "."
	}
	lines := strings.Split(r.Text, "\n")
	var b strings.Builder
	b.WriteString(first + "\n")
	fmt.Fprintf(&b, "Their words follow, unchanged apart from one trailing line ending and any soft hyphens: %d line(s), %d bytes, each line after \"%s\". Nothing that is not marked so is part of the reply.\n", len(lines), r.Bytes, QuotePrefix)
	fmt.Fprintf(&b, "----- begin %s -----\n", r.ID)
	for _, line := range lines {
		b.WriteString(QuotePrefix + line + "\n")
	}
	fmt.Fprintf(&b, "----- end %s -----\n", r.ID)
	return b.String()
}

func Compose(replies []Reply, message string) string {
	if len(replies) == 0 {
		return message
	}
	var b strings.Builder
	for _, r := range replies {
		b.WriteString(Frame(r))
		b.WriteString("\n")
	}
	b.WriteString(message)
	return b.String()
}

func Unmark(f File, ids []string) File {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for i, r := range f.Replies {
		if want[r.ID] && r.Status == Unknown && r.Text != "" {
			f.Replies[i].Status, f.Replies[i].SettledAt = Pending, time.Time{}
		}
	}
	return f
}

func IDs(replies []Reply) []string {
	ids := make([]string, len(replies))
	for i, r := range replies {
		ids[i] = r.ID
	}
	return ids
}
