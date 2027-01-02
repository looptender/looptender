package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"time"

	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	goalOffersFile       = "goal-offers.json"
	goalOffersLock       = "goal-offers.lock"
	goalOffersVersion    = 1
	goalOffersKeepClosed = 200
	goalOffersKeepRefuse = 50
	goalOffersWaitingMax = 20
	goalOffersMax        = 4 << 20
	goalOffersHardMax    = 2 * goalOffersMax
	goalReferenceMax     = 1024
	goalOfferNameMax     = 1024

	goalVoidRecordChanged goalinbox.VoidReason = "record_changed"
)

var (
	errGoalOffersBusy    = errors.New("another command is using the record of offered goals on this device; try again")
	errGoalOffersFull    = errors.New("too many offered goals are waiting for a review on this device")
	errGoalOfferNotFound = errors.New("no such offered goal")
	errGoalOfferStep     = errors.New("the offered goal is not in a state that allows this")
	errGoalReference     = errors.New("the source's reference is too long")
	errGoalOfferNames    = errors.New("the offered goal's source, identity, device or project is too long")
)

var goalOffersDir = func() (string, error) { return userdir.State("goal-offers") }

var goalReviewID = func() (string, error) {
	b := make([]byte, goalinbox.IDBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

type goalOfferEntry struct {
	Source         string               `json:"source"`
	Identity       string               `json:"identity"`
	Device         string               `json:"device"`
	Project        string               `json:"project"`
	Reference      string               `json:"reference,omitempty"`
	State          goalinbox.State      `json:"state"`
	Readiness      goalinbox.Readiness  `json:"readiness"`
	Goal           string               `json:"goal,omitempty"`
	GoalDigest     string               `json:"goalDigest"`
	GoalBytes      int                  `json:"goalBytes"`
	Removed        int                  `json:"removed,omitempty"`
	NeedsPerson    bool                 `json:"needsPerson,omitempty"`
	EarlierUnknown bool                 `json:"earlierUnknown,omitempty"`
	OfferedAt      time.Time            `json:"offeredAt"`
	Reviews        int                  `json:"reviews,omitempty"`
	ReviewID       string               `json:"reviewId,omitempty"`
	ReviewDigest   string               `json:"reviewDigest,omitempty"`
	OpenedAt       time.Time            `json:"reviewOpenedAt,omitzero"`
	ExpiresAt      time.Time            `json:"reviewExpiresAt,omitzero"`
	ClosedAt       time.Time            `json:"closedAt,omitzero"`
	VoidReason     goalinbox.VoidReason `json:"voidReason,omitempty"`
	Loop           string               `json:"loop,omitempty"`
	StateDir       string               `json:"stateDir,omitempty"`
}

func (e goalOfferEntry) key() goalinbox.GoalKey {
	return goalinbox.GoalKey{Source: e.Source, Identity: e.Identity}
}

type goalOfferRefusal struct {
	At       time.Time         `json:"at"`
	Source   string            `json:"source"`
	Identity string            `json:"identity"`
	Refusal  goalinbox.Refusal `json:"refusal"`
	Wait     goalinbox.Wait    `json:"wait,omitempty"`
}

type goalReviewCount struct {
	Source        string `json:"source"`
	Identity      string `json:"identity"`
	WithPhrase    int    `json:"withPhrase,omitempty"`
	WithoutPhrase int    `json:"withoutPhrase,omitempty"`
}

type goalOffersRecord struct {
	Version      int                `json:"version"`
	Entries      []goalOfferEntry   `json:"entries"`
	ReviewTimes  []time.Time        `json:"reviewTimes,omitempty"`
	Refused      []goalOfferRefusal `json:"refused,omitempty"`
	ReviewCounts []goalReviewCount  `json:"reviewCounts,omitempty"`
}

type goalOfferSettings struct {
	SourceOn       bool
	Paused         bool
	ProjectEnabled bool
	ProjectStopped bool
}

type goalOffersHold struct {
	folder  agreementFolder
	release func()
	rec     goalOffersRecord
	now     time.Time
}

func acquireGoalOffers(dir string, now time.Time) (*goalOffersHold, error) {
	f, err := openPinnedFolder(pinnedBase(dir), dir, true, goalOffersHardMax)
	if err != nil {
		return nil, err
	}
	release, err := f.lock(goalOffersLock)
	if err != nil {
		f.close()
		if errors.Is(err, errAgreementBusy) {
			return nil, errGoalOffersBusy
		}
		return nil, err
	}
	h := &goalOffersHold{folder: f, release: release, now: now}
	if err := h.load(); err != nil {
		h.Release()
		return nil, err
	}
	return h, nil
}

func (h *goalOffersHold) Release() {
	h.release()
	h.folder.close()
}

func decodeGoalOffers(b []byte) (goalOffersRecord, error) {
	var rec goalOffersRecord
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return rec, fmt.Errorf("the record of offered goals cannot be read: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return rec, errors.New("the record of offered goals cannot be read: something follows the record")
	}
	if rec.Version != goalOffersVersion {
		return rec, fmt.Errorf("the record of offered goals has version %d; this build reads version %d", rec.Version, goalOffersVersion)
	}
	for _, e := range rec.Entries {
		if !e.key().Valid() || e.OfferedAt.IsZero() || e.GoalDigest == "" {
			return rec, errors.New("the record of offered goals has an entry without a source, a time or a digest")
		}
		if len(e.Source) > goalOfferNameMax || len(e.Identity) > goalOfferNameMax || len(e.Device) > goalOfferNameMax || len(e.Project) > goalOfferNameMax || len(e.Reference) > goalReferenceMax {
			return rec, errors.New("the record of offered goals has an entry with a name that is too long")
		}
		if !goalOfferStateKnown(e.State) {
			return rec, errors.New("the record of offered goals has an entry in a state this build does not know")
		}
		if e.ReviewID != "" && !goalinbox.ValidID(e.ReviewID) {
			return rec, errors.New("the record of offered goals has a review id that is not in the expected form")
		}
	}
	for _, c := range rec.ReviewCounts {
		if !(goalinbox.GoalKey{Source: c.Source, Identity: c.Identity}).Valid() || c.WithPhrase < 0 || c.WithoutPhrase < 0 || len(c.Source) > goalOfferNameMax || len(c.Identity) > goalOfferNameMax {
			return rec, errors.New("the record of offered goals has a review count without a source or below zero")
		}
	}
	return rec, nil
}

func goalOfferStateKnown(s goalinbox.State) bool {
	switch s {
	case goalinbox.Offered, goalinbox.Reviewing, goalinbox.Confirmed:
		return true
	}
	return goalinbox.Closed(s)
}

func (h *goalOffersHold) load() error {
	b, err := h.folder.read(goalOffersFile)
	if errors.Is(err, fs.ErrNotExist) {
		h.rec = goalOffersRecord{Version: goalOffersVersion}
		return nil
	}
	if err != nil {
		return err
	}
	rec, err := decodeGoalOffers(b)
	if err != nil {
		return err
	}
	h.rec = rec
	changed := false
	for i := range h.rec.Entries {
		e := &h.rec.Entries[i]
		if next := goalinbox.OnLoad(e.State); next != e.State {
			h.move(e, next)
			changed = true
		}
		if goalinbox.Closed(e.State) && e.Goal != "" {
			e.Goal = ""
			changed = true
		}
		if !goalinbox.Closed(e.State) && (e.Goal == "" || goalinbox.GoalDigest(e.Goal) != e.GoalDigest || len(e.Goal) != e.GoalBytes) {
			h.move(e, goalinbox.Void)
			e.VoidReason = goalVoidRecordChanged
			changed = true
		}
		if goalinbox.ReviewExpired(e.State, h.now, e.OpenedAt, e.ExpiresAt) {
			if next, ok := goalinbox.Step(e.State, goalinbox.Expire); ok {
				h.move(e, next)
				changed = true
			}
		}
	}
	if changed {
		return h.save(false)
	}
	return nil
}

func (h *goalOffersHold) move(e *goalOfferEntry, next goalinbox.State) {
	e.State = next
	if next != goalinbox.Reviewing && next != goalinbox.Confirmed && !goalinbox.Closed(next) {
		e.ReviewID, e.ReviewDigest, e.OpenedAt, e.ExpiresAt = "", "", time.Time{}, time.Time{}
	}
	if goalinbox.Closed(next) {
		e.ClosedAt = h.now
		e.Reference = ""
	}
	if !goalinbox.KeepsGoal(next) {
		e.Goal = ""
	}
}

func goalOfferPrunable(s goalinbox.State) bool {
	return goalinbox.Closed(s) && !goalinbox.HoldsForPerson(s)
}

func (h *goalOffersHold) reviewCount(key goalinbox.GoalKey) *goalReviewCount {
	for i := range h.rec.ReviewCounts {
		if h.rec.ReviewCounts[i].Source == key.Source && h.rec.ReviewCounts[i].Identity == key.Identity {
			return &h.rec.ReviewCounts[i]
		}
	}
	h.rec.ReviewCounts = append(h.rec.ReviewCounts, goalReviewCount{Source: key.Source, Identity: key.Identity})
	return &h.rec.ReviewCounts[len(h.rec.ReviewCounts)-1]
}

func (h *goalOffersHold) save(adding bool) error {
	drop := -goalOffersKeepClosed
	for _, e := range h.rec.Entries {
		if goalOfferPrunable(e.State) {
			drop++
		}
	}
	if drop > 0 {
		kept := make([]goalOfferEntry, 0, len(h.rec.Entries)-drop)
		for _, e := range h.rec.Entries {
			if goalOfferPrunable(e.State) && drop > 0 {
				drop--
				if e.Reviews > 0 {
					c := h.reviewCount(e.key())
					if e.Readiness == goalinbox.ReadyPhrase {
						c.WithPhrase += e.Reviews
					} else {
						c.WithoutPhrase += e.Reviews
					}
				}
				continue
			}
			kept = append(kept, e)
		}
		h.rec.Entries = kept
	}
	var times []time.Time
	for _, at := range h.rec.ReviewTimes {
		if goalinbox.ReviewsSince([]time.Time{at}, h.now) == 1 {
			times = append(times, at)
		}
	}
	h.rec.ReviewTimes = times
	if len(h.rec.Refused) > goalOffersKeepRefuse {
		h.rec.Refused = append([]goalOfferRefusal(nil), h.rec.Refused[len(h.rec.Refused)-goalOffersKeepRefuse:]...)
	}
	h.rec.Version = goalOffersVersion
	out, err := json.MarshalIndent(h.rec, "", "  ")
	if err != nil {
		return err
	}
	if adding && len(out)+1 > goalOffersMax {
		return errGoalOffersFull
	}
	return h.folder.replace(goalOffersFile, append(out, '\n'))
}

func (h *goalOffersHold) reviewsToday() int {
	return goalinbox.ReviewsSince(h.rec.ReviewTimes, h.now)
}

func (h *goalOffersHold) latest(key goalinbox.GoalKey) *goalOfferEntry {
	for i := len(h.rec.Entries) - 1; i >= 0; i-- {
		if h.rec.Entries[i].key() == key {
			return &h.rec.Entries[i]
		}
	}
	return nil
}

func (h *goalOffersHold) byReview(id string) *goalOfferEntry {
	if !goalinbox.ValidID(id) {
		return nil
	}
	for i := range h.rec.Entries {
		if h.rec.Entries[i].ReviewID == id {
			return &h.rec.Entries[i]
		}
	}
	return nil
}

func (h *goalOffersHold) count(states ...goalinbox.State) int {
	n := 0
	for _, e := range h.rec.Entries {
		for _, s := range states {
			if e.State == s {
				n++
			}
		}
	}
	return n
}

func (h *goalOffersHold) refuse(o goalinbox.Offer, a goalinbox.Admission) error {
	h.rec.Refused = append(h.rec.Refused, goalOfferRefusal{At: h.now, Source: o.Goal.Source, Identity: o.Goal.Identity, Refusal: a.Refusal, Wait: a.Wait})
	return h.save(false)
}

func (h *goalOffersHold) offer(o goalinbox.Offer, reference string, set goalOfferSettings) (goalOfferEntry, goalinbox.Admission, error) {
	if len(reference) > goalReferenceMax {
		return goalOfferEntry{}, goalinbox.Admission{}, errGoalReference
	}
	if len(o.Goal.Source) > goalOfferNameMax || len(o.Goal.Identity) > goalOfferNameMax || len(o.Device) > goalOfferNameMax || len(o.Project) > goalOfferNameMax {
		return goalOfferEntry{}, goalinbox.Admission{}, errGoalOfferNames
	}
	o.Now = h.now
	o.ReviewsWithPhrase, o.ReviewsWithoutPhrase, o.LastEnd, o.ChangedSinceLast = 0, 0, "", false
	goal, _ := goalinbox.SplitGoal(string(o.Content), o.Phrase)
	digest := goalinbox.GoalDigest(goal)
	for _, e := range h.rec.Entries {
		if e.key() != o.Goal {
			continue
		}
		if e.Readiness == goalinbox.ReadyPhrase {
			o.ReviewsWithPhrase += e.Reviews
		} else {
			o.ReviewsWithoutPhrase += e.Reviews
		}
	}
	for _, c := range h.rec.ReviewCounts {
		if c.Source == o.Goal.Source && c.Identity == o.Goal.Identity {
			o.ReviewsWithPhrase += c.WithPhrase
			o.ReviewsWithoutPhrase += c.WithoutPhrase
		}
	}
	last := h.latest(o.Goal)
	replaced, waiting := goalinbox.State(""), h.count(goalinbox.Offered)
	if last != nil {
		o.LastEnd, o.ChangedSinceLast = last.State, last.GoalDigest != digest
		if !goalinbox.Closed(last.State) {
			if last.GoalDigest == digest || last.State == goalinbox.Confirmed {
				return *last, goalinbox.Admission{Refusal: goalinbox.RefusedNotReady, Wait: goalinbox.WaitUnfinished}, nil
			}
			next, ok := goalinbox.Step(last.State, goalinbox.Voided)
			if !ok {
				return goalOfferEntry{}, goalinbox.Admission{}, errGoalOfferStep
			}
			if last.State == goalinbox.Offered {
				waiting--
			}
			replaced, o.LastEnd = next, next
		}
	}
	replace := func() {
		if replaced != "" {
			h.move(last, replaced)
			last.VoidReason = goalinbox.VoidChanged
		}
	}
	a := goalinbox.Admit(o, goalinbox.Settings{SourceOn: set.SourceOn, Paused: set.Paused, ProjectEnabled: set.ProjectEnabled, ProjectStopped: set.ProjectStopped, ReviewsToday: h.reviewsToday()})
	if a.Refusal != goalinbox.Accepted {
		replace()
		return goalOfferEntry{}, a, h.refuse(o, a)
	}
	if waiting >= goalOffersWaitingMax {
		return goalOfferEntry{}, a, errGoalOffersFull
	}
	replace()
	e := goalOfferEntry{Source: o.Goal.Source, Identity: o.Goal.Identity, Device: o.Device, Project: o.Project, Reference: reference,
		State: goalinbox.Offered, Readiness: a.Readiness, Goal: a.Goal, GoalDigest: goalinbox.GoalDigest(a.Goal), GoalBytes: len(a.Goal),
		Removed: a.Removed, NeedsPerson: a.NeedsPerson, EarlierUnknown: a.EarlierUnknown, OfferedAt: h.now}
	h.rec.Entries = append(h.rec.Entries, e)
	return e, a, h.save(true)
}

func (h *goalOffersHold) openReview(paused bool, digest func(goalOfferEntry) (string, error)) (goalOfferEntry, goalinbox.Opening, error) {
	for i := range h.rec.Entries {
		if h.rec.Entries[i].State == goalinbox.Reviewing {
			return h.rec.Entries[i], goalinbox.OpenWaits, nil
		}
	}
	waiting := h.count(goalinbox.Offered)
	opening := goalinbox.DecideOpen(waiting, h.count(goalinbox.Reviewing, goalinbox.Confirmed), h.reviewsToday(), paused)
	if opening != goalinbox.OpenNow {
		return goalOfferEntry{}, opening, nil
	}
	for i := range h.rec.Entries {
		e := &h.rec.Entries[i]
		if e.State != goalinbox.Offered || goalOfferWaits(*e) != "" {
			continue
		}
		d, err := digest(*e)
		if err != nil {
			return goalOfferEntry{}, opening, err
		}
		id, err := goalReviewID()
		if err != nil || !goalinbox.ValidID(id) || h.byReview(id) != nil {
			return goalOfferEntry{}, opening, errors.New("no review id could be made")
		}
		next, ok := goalinbox.Step(e.State, goalinbox.ReviewOpened)
		if !ok {
			return goalOfferEntry{}, opening, errGoalOfferStep
		}
		h.move(e, next)
		e.ReviewID, e.ReviewDigest, e.OpenedAt, e.ExpiresAt = id, d, h.now, h.now.Add(goalinbox.ReviewLifetime)
		e.Reviews++
		h.rec.ReviewTimes = append(h.rec.ReviewTimes, h.now)
		return *e, opening, h.save(false)
	}
	return goalOfferEntry{}, goalinbox.OpenNothing, nil
}

type goalConfirmFacts struct {
	Surface            goalinbox.Surface
	StartWithoutAsking bool
	FromAgentSession   bool
	Paused             bool
	SourceOn           bool
	ProjectEnabled     bool
	ProjectStopped     bool
	Standing           goalinbox.Standing
	ReviewDigest       string
	UnknownShown       bool
}

func (h *goalOffersHold) confirm(id string, f goalConfirmFacts) (goalOfferEntry, goalinbox.Verdict, error) {
	c := goalinbox.Confirmation{Surface: f.Surface, StartWithoutAsking: f.StartWithoutAsking, IDPresented: id != "", FromAgentSession: f.FromAgentSession,
		Now: h.now, Paused: f.Paused, SourceOn: f.SourceOn, ProjectEnabled: f.ProjectEnabled, ProjectStopped: f.ProjectStopped, Standing: f.Standing}
	e := h.byReview(id)
	if e != nil {
		c.IDMatches, c.State, c.Opened, c.Expires = true, e.State, e.OpenedAt, e.ExpiresAt
		c.DigestMatches = f.ReviewDigest != "" && f.ReviewDigest == e.ReviewDigest
		c.NeedsPerson, c.EarlierUnknown, c.UnknownShown = e.NeedsPerson, e.EarlierUnknown, f.UnknownShown
	}
	v := goalinbox.DecideConfirm(c)
	if e == nil || v.Event == "" {
		if e == nil {
			return goalOfferEntry{}, v, nil
		}
		return *e, v, nil
	}
	next, ok := goalinbox.Step(e.State, v.Event)
	if !ok {
		return *e, v, errGoalOfferStep
	}
	h.move(e, next)
	if v.Event == goalinbox.Voided {
		e.VoidReason = v.Reason
	}
	return *e, v, h.save(false)
}

func (h *goalOffersHold) step(id string, event goalinbox.Event, reason goalinbox.VoidReason, loop, stateDir string) (goalOfferEntry, error) {
	e := h.byReview(id)
	if e == nil {
		return goalOfferEntry{}, errGoalOfferNotFound
	}
	if event == goalinbox.Confirm {
		return *e, errGoalOfferStep
	}
	if event == goalinbox.Voided && !goalinbox.ValidVoidReason(reason) {
		return *e, errGoalOfferStep
	}
	next, ok := goalinbox.Step(e.State, event)
	if !ok {
		return *e, errGoalOfferStep
	}
	h.move(e, next)
	if event == goalinbox.Voided {
		e.VoidReason = reason
	}
	if event == goalinbox.LaunchStarted || event == goalinbox.LaunchUnknown {
		e.Loop, e.StateDir = loop, stateDir
	}
	return *e, h.save(false)
}

func (h *goalOffersHold) void(key goalinbox.GoalKey, reason goalinbox.VoidReason) (goalOfferEntry, error) {
	if !goalinbox.ValidVoidReason(reason) {
		return goalOfferEntry{}, errGoalOfferStep
	}
	e := h.latest(key)
	if e == nil {
		return goalOfferEntry{}, errGoalOfferNotFound
	}
	next, ok := goalinbox.Step(e.State, goalinbox.Voided)
	if !ok {
		return *e, errGoalOfferStep
	}
	h.move(e, next)
	e.VoidReason = reason
	return *e, h.save(false)
}
