package accountuse

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/allowance"
	"github.com/looptender/looptender/internal/router/login"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/usageburn"
)

const (
	ObservedMaxAge     = 24 * time.Hour
	ObservedClockSlack = time.Minute

	FiveHourDurationMinutes = int64(5 * time.Hour / time.Minute)
	WeeklyDurationMinutes   = int64(7 * 24 * time.Hour / time.Minute)

	FiveHourSlopeWindow   = 30 * time.Minute
	FiveHourMinSeparation = 10 * time.Minute

	SharedWarningMinLoops           = 2
	SharedWarningRemainingThreshold = 15.0
	SharedWarningRunOutHorizon      = 2 * time.Hour
)

const (
	BasisStated   = "stated"
	BasisObserved = "observed"
	BasisUnknown  = "unknown"

	SourceBBEnvironment = "bb_environment"
)

const (
	ProjectionProjected         = "projected"
	ProjectionExhausted         = "exhausted"
	ProjectionStable            = "stable"
	ProjectionNotEnoughReadings = "not_enough_readings"
	ProjectionUnavailable       = "unavailable"
)

type QuotaCache struct {
	Views          map[string]accounts.QuotaView
	History        map[string][]WindowSample
	Logins         map[string]accounts.LoginEntry
	PollingGranted map[string]bool
}

type WindowSample struct {
	Window          string
	DurationMinutes int64
	UsedPercent     float64
	At              time.Time
	ResetsAt        *time.Time
}

type LoopObservation struct {
	Loop                string
	ActiveProvider      string
	ActiveIsBB          bool
	StatedAccountID     string
	StatedRouteValid    bool
	Observed            *state.RouteAccount
	ObservedErr         error
	ObservedMatchID     string
	ObservedMatchAt     *time.Time
	ObservedMatchSource string
	Home                string
	EntryLoginSettings  map[string]string
	BBSettings          *BBSettings
}

type BBSettings struct {
	At       time.Time
	Readable bool
	Names    []string
	Folder   string
	Setting  string
	Unread   string
}

func (b *BBSettings) names(names ...string) bool {
	for _, n := range names {
		for _, have := range b.Names {
			if strings.EqualFold(have, n) {
				return true
			}
		}
	}
	return false
}

const (
	ReasonBBSettingsUnverified = "bb_settings_unverified"
	ReasonBBReadPending        = "read_pending"
	ReasonBBUnreachable        = "bb_unreachable"
)

type AccountRef struct {
	Handle string `json:"handle"`
	Label  string `json:"label"`
}

type LoopUse struct {
	Loop           string     `json:"loop"`
	Basis          string     `json:"basis"`
	Reason         string     `json:"reason,omitempty"`
	Provider       string     `json:"provider,omitempty"`
	BBThread       bool       `json:"bbThread,omitempty"`
	ObservedAt     *time.Time `json:"observedAt,omitempty"`
	ObservedSource string     `json:"observedSource,omitempty"`
	StatedDefault  bool       `json:"statedDefaultLogin,omitempty"`
}

type WindowProjection struct {
	State              string     `json:"state"`
	Method             string     `json:"method,omitempty"`
	Text               string     `json:"text"`
	PercentPerHour     *float64   `json:"percentPerHour,omitempty"`
	ExhaustsAt         *time.Time `json:"exhaustsAt,omitempty"`
	TimeToLimitSeconds *int64     `json:"timeToLimitSeconds,omitempty"`
	BeforeReset        bool       `json:"beforeReset,omitempty"`
}

type WindowUse struct {
	Bucket           string           `json:"bucket,omitempty"`
	Name             string           `json:"name"`
	Kind             string           `json:"kind"`
	UsedPercent      float64          `json:"usedPercent"`
	RemainingPercent float64          `json:"remainingPercent"`
	DurationMinutes  *int64           `json:"durationMinutes,omitempty"`
	ResetsAt         *time.Time       `json:"resetsAt,omitempty"`
	Ended            bool             `json:"ended,omitempty"`
	Projection       WindowProjection `json:"projection"`
}

type AlternativeAccount struct {
	Handle           string     `json:"handle"`
	Label            string     `json:"label"`
	RemainingPercent float64    `json:"remainingPercent"`
	ReadAt           *time.Time `json:"readAt,omitempty"`
	AgeSeconds       *int64     `json:"ageSeconds,omitempty"`
	Freshness        string     `json:"freshness"`
}

type SharedWarning struct {
	Code         string               `json:"code"`
	Loops        int                  `json:"loops"`
	Trigger      string               `json:"trigger"`
	Window       string               `json:"window"`
	Text         string               `json:"text"`
	Note         string               `json:"note,omitempty"`
	Alternatives []AlternativeAccount `json:"alternatives,omitempty"`
}

type AccountUse struct {
	Handle            string                    `json:"handle"`
	Label             string                    `json:"label"`
	Provider          string                    `json:"provider"`
	LoginGroup        string                    `json:"loginGroup,omitempty"`
	DefaultLogin      bool                      `json:"defaultLogin,omitempty"`
	Entries           []AccountRef              `json:"entries"`
	Loops             []LoopUse                 `json:"loops"`
	QuotaState        string                    `json:"quotaState"`
	QuotaReason       string                    `json:"quotaReason,omitempty"`
	QuotaText         string                    `json:"quotaText,omitempty"`
	Source            string                    `json:"source,omitempty"`
	ReadAt            *time.Time                `json:"readAt,omitempty"`
	AgeSeconds        *int64                    `json:"ageSeconds,omitempty"`
	Freshness         string                    `json:"freshness"`
	FailedRefreshAt   *time.Time                `json:"failedRefreshAt,omitempty"`
	FailedRefreshText string                    `json:"failedRefreshText,omitempty"`
	Provenance        *accounts.QuotaProvenance `json:"provenance,omitempty"`
	PollingGranted    *bool                     `json:"pollingGranted,omitempty"`
	Windows           []WindowUse               `json:"windows"`
	Warning           *SharedWarning            `json:"warning,omitempty"`
}

type Summary struct {
	Accounts     []AccountUse `json:"accounts"`
	UnknownLoops []LoopUse    `json:"unknownLoops,omitempty"`
}

func Summarize(catalog accounts.File, caches QuotaCache, loops []LoopObservation, now time.Time) []AccountUse {
	return SummarizeAll(catalog, caches, loops, now).Accounts
}

func groupKey(e accounts.Entry, logins map[string]accounts.LoginEntry) (string, string) {
	if le, ok := logins[e.ID]; ok && le.Last.Fingerprint != "" {
		return "login:" + e.Provider + ":" + le.Last.Fingerprint, le.Last.Fingerprint
	}
	return "entry:" + e.ID, ""
}

func RowHandle(catalog accounts.File, logins map[string]accounts.LoginEntry, id string) (string, bool) {
	want := ""
	for _, e := range catalog.Entries {
		if e.ID == id {
			want, _ = groupKey(e, logins)
			break
		}
	}
	if want == "" {
		return "", false
	}
	for _, e := range catalog.Entries {
		if key, _ := groupKey(e, logins); key == want {
			h := catalog.Handle(e.ID)
			return h, h != ""
		}
	}
	return "", false
}

func SummarizeAll(catalog accounts.File, caches QuotaCache, loops []LoopObservation, now time.Time) Summary {
	now = now.UTC()
	type group struct {
		key        string
		provider   string
		loginGroup string
		entries    []accounts.Entry
		entryIDs   map[string]bool
		loops      map[string]LoopUse
	}
	groupsByKey := map[string]*group{}
	groupByEntryID := map[string]*group{}
	var groupOrder []*group

	for _, e := range catalog.Entries {
		key, fp := groupKey(e, caches.Logins)
		g := groupsByKey[key]
		if g == nil {
			g = &group{
				key:        key,
				provider:   e.Provider,
				loginGroup: fp,
				entryIDs:   map[string]bool{},
				loops:      map[string]LoopUse{},
			}
			groupsByKey[key] = g
			groupOrder = append(groupOrder, g)
		}
		g.entries = append(g.entries, e)
		g.entryIDs[e.ID] = true
		groupByEntryID[e.ID] = g
	}

	var unknownLoops []LoopUse
	for _, lo := range loops {
		placed := placeLoop(lo, catalog, groupByEntryID, now)
		if placed.group == nil {
			if lo.Loop != "" {
				unknownLoops = append(unknownLoops, LoopUse{
					Loop:           lo.Loop,
					Basis:          BasisUnknown,
					Reason:         placed.unknownReason,
					Provider:       lo.ActiveProvider,
					BBThread:       lo.ActiveIsBB,
					ObservedAt:     placed.observedAt,
					ObservedSource: placed.observedSource,
				})
			}
			continue
		}
		prev, exists := placed.group.loops[lo.Loop]
		if !exists || (prev.Basis != BasisStated && placed.use.Basis == BasisStated) {
			placed.group.loops[lo.Loop] = placed.use
		}
	}
	sort.Slice(unknownLoops, func(i, j int) bool { return unknownLoops[i].Loop < unknownLoops[j].Loop })

	out := make([]AccountUse, 0, len(groupOrder))
	for _, g := range groupOrder {
		primary := g.entries[0]
		refs := make([]AccountRef, 0, len(g.entries))
		var mergedHistory []WindowSample
		var bestQV accounts.QuotaView
		hasBestQV := false
		var bestReadAt time.Time
		var pollingAny, markedAny bool
		hasPollingInfo := caches.PollingGranted != nil

		for _, e := range g.entries {
			refs = append(refs, AccountRef{Handle: catalog.Handle(e.ID), Label: e.Label})
			markedAny = markedAny || markedDefault(catalog, e.ID)
			if caches.PollingGranted[e.ID] {
				pollingAny = true
			}
			if h := caches.History[e.ID]; len(h) > 0 {
				mergedHistory = append(mergedHistory, h...)
			}
			qv, ok := caches.Views[e.ID]
			if !ok {
				continue
			}
			if !hasBestQV {
				bestQV, hasBestQV = qv, true
				if rt := quotaReadTime(qv); rt != nil {
					bestReadAt = *rt
				}
				continue
			}
			if qv.State == "reported" {
				rt := quotaReadTime(qv)
				if bestQV.State != "reported" || (rt != nil && rt.After(bestReadAt)) {
					bestQV = qv
					if rt != nil {
						bestReadAt = *rt
					}
				}
			}
		}

		if !hasBestQV {
			bestQV = accounts.QuotaView{State: "unavailable", Reason: "not_checked", Freshness: "unavailable", Windows: []accounts.QuotaWindow{}}
		}
		qSum := accounts.SummarizeQuota(bestQV, now)
		readAt := qSum.ObservedAt
		if readAt == nil {
			readAt = qSum.RetrievedAt
		}
		var ageSec *int64
		if readAt != nil {
			age := int64(now.Sub(*readAt) / time.Second)
			if age < 0 {
				age = 0
			}
			ageSec = &age
		}

		loopList := make([]LoopUse, 0, len(g.loops))
		for _, lu := range g.loops {
			loopList = append(loopList, lu)
		}
		sort.Slice(loopList, func(i, j int) bool { return loopList[i].Loop < loopList[j].Loop })

		windows := extractWindows(bestQV, qSum, readAt, mergedHistory, now)
		au := AccountUse{
			DefaultLogin:      markedAny,
			Handle:            catalog.Handle(primary.ID),
			Label:             primary.Label,
			Provider:          g.provider,
			LoginGroup:        g.loginGroup,
			Entries:           refs,
			Loops:             loopList,
			QuotaState:        qSum.State,
			QuotaReason:       bestQV.Reason,
			QuotaText:         qSum.Text,
			Source:            qSum.Source,
			ReadAt:            readAt,
			AgeSeconds:        ageSec,
			Freshness:         qSum.Freshness,
			FailedRefreshAt:   qSum.FailedRefreshAt,
			FailedRefreshText: qSum.FailedRefreshText,
			Provenance:        qSum.Provenance,
			Windows:           windows,
		}
		if qSum.State == "reported" {
			au.QuotaReason = ""
		}
		if hasPollingInfo {
			pg := pollingAny
			au.PollingGranted = &pg
		}
		out = append(out, au)
	}

	for i := range out {
		out[i].Warning = evaluateSharedWarning(i, out, now)
	}

	return Summary{Accounts: out, UnknownLoops: unknownLoops}
}

type loopPlacement[G any] struct {
	group          G
	use            LoopUse
	unknownReason  string
	observedAt     *time.Time
	observedSource string
	entry          string
	inherited      bool
}

func placeLoop[G comparable](lo LoopObservation, catalog accounts.File, groupByEntryID map[string]G, now time.Time) loopPlacement[G] {
	if lo.StatedAccountID != "" || !lo.ActiveIsBB || lo.BBSettings == nil {
		return placeRecorded(lo, catalog, groupByEntryID, now)
	}
	bs := lo.BBSettings
	if !bs.Readable {
		if bs.Unread != "" {
			return loopPlacement[G]{unknownReason: bs.Unread}
		}
		return loopPlacement[G]{unknownReason: ReasonBBSettingsUnverified}
	}
	if accounts.LoginSelector(lo.ActiveProvider, bs.Names) != "" {
		return loopPlacement[G]{unknownReason: "bb_login_variable"}
	}
	if bs.Setting != "" {
		return loopPlacement[G]{unknownReason: "login_setting"}
	}
	pl := placeRecorded(lo, catalog, groupByEntryID, now)
	if pl.unknownReason != "" || pl.use.ObservedSource == SourceBBEnvironment || pl.entry == "" {
		return pl
	}
	onDefault := isDefaultEntry(catalog, pl.entry, lo.ActiveProvider, lo.Home)
	if pl.inherited && markedDefault(catalog, pl.entry) {
		onDefault = true
	}
	if bs.names(accounts.LoginDirectoryVariable(lo.ActiveProvider)) == onDefault {
		return loopPlacement[G]{unknownReason: "bb_settings_differ", observedAt: pl.observedAt, observedSource: pl.observedSource}
	}
	return pl
}

func defaultLogin(provider string) state.RouteAccountObservation {
	return state.RouteAccountObservation{Provider: provider, Selection: state.RouteAccountInherited}
}

func markedDefault(catalog accounts.File, id string) bool {
	m := accounts.DefaultLoginEntry(catalog)
	return m != nil && m.ID == id
}

func isDefaultEntry(catalog accounts.File, id, provider, home string) bool {
	for _, e := range catalog.Entries {
		if e.ID == id {
			e.DefaultLogin = false
			return RecordMatches(e, provider, defaultLogin(provider), "", home)
		}
	}
	return false
}

func placeRecorded[G comparable](lo LoopObservation, catalog accounts.File, groupByEntryID map[string]G, now time.Time) loopPlacement[G] {
	if lo.StatedAccountID != "" {
		if !lo.StatedRouteValid {
			return loopPlacement[G]{unknownReason: "stated_route_invalid"}
		}
		if g, ok := groupByEntryID[lo.StatedAccountID]; ok {
			return loopPlacement[G]{
				group: g,
				use: LoopUse{
					Loop:     lo.Loop,
					Basis:    BasisStated,
					Provider: lo.ActiveProvider,
					BBThread: lo.ActiveIsBB,
				},
			}
		}
		return loopPlacement[G]{unknownReason: "stated_account_missing"}
	}

	if lo.ObservedMatchID != "" && lo.ObservedMatchAt != nil {
		at := lo.ObservedMatchAt.UTC()
		if now.Sub(at) > ObservedMaxAge || at.Sub(now) > ObservedClockSlack {
			return loopPlacement[G]{unknownReason: "stale", observedAt: &at, observedSource: lo.ObservedMatchSource}
		}
		if g, ok := groupByEntryID[lo.ObservedMatchID]; ok {
			return loopPlacement[G]{
				entry: lo.ObservedMatchID,
				group: g,
				use: LoopUse{
					Loop:           lo.Loop,
					Basis:          BasisObserved,
					Provider:       lo.ActiveProvider,
					BBThread:       lo.ActiveIsBB,
					ObservedAt:     &at,
					ObservedSource: lo.ObservedMatchSource,
				},
			}
		}
		return loopPlacement[G]{unknownReason: "no_entry", observedAt: &at, observedSource: lo.ObservedMatchSource}
	}

	if lo.ObservedErr != nil {
		return loopPlacement[G]{unknownReason: "record_unreadable"}
	}
	if lo.ActiveProvider == "" {
		return loopPlacement[G]{unknownReason: "not_observed"}
	}
	obs, ok := lo.Observed.For(lo.ActiveProvider)
	if !ok {
		return placeOnDefaultLogin(lo, catalog, groupByEntryID, now)
	}
	at := obs.ObservedAt.UTC()
	if now.Sub(at) > ObservedMaxAge || at.Sub(now) > ObservedClockSlack {
		return loopPlacement[G]{unknownReason: "stale", observedAt: &at, observedSource: obs.Source}
	}
	var matches []string
	for _, e := range catalog.Entries {
		if RecordMatches(e, lo.ActiveProvider, obs, lo.Observed.Key, lo.Home) {
			matches = append(matches, e.ID)
		}
	}
	if len(matches) == 1 && lo.EntryLoginSettings[matches[0]] != "" {
		return loopPlacement[G]{unknownReason: "login_setting", observedAt: &at, observedSource: obs.Source}
	}
	switch len(matches) {
	case 0:
		return loopPlacement[G]{unknownReason: "no_entry", observedAt: &at, observedSource: obs.Source}
	case 1:
		g, ok := groupByEntryID[matches[0]]
		if !ok {
			return loopPlacement[G]{unknownReason: "no_entry", observedAt: &at, observedSource: obs.Source}
		}
		inherited := obs.Selection == state.RouteAccountInherited
		return loopPlacement[G]{
			entry:     matches[0],
			inherited: inherited,
			group:     g,
			use: LoopUse{
				Loop:           lo.Loop,
				Basis:          BasisObserved,
				Provider:       lo.ActiveProvider,
				BBThread:       lo.ActiveIsBB,
				ObservedAt:     &at,
				ObservedSource: obs.Source,
				StatedDefault:  inherited && markedDefault(catalog, matches[0]),
			},
		}
	default:
		return loopPlacement[G]{unknownReason: "ambiguous", observedAt: &at, observedSource: obs.Source}
	}
}

func placeOnDefaultLogin[G comparable](lo LoopObservation, catalog accounts.File, groupByEntryID map[string]G, now time.Time) loopPlacement[G] {
	bs := lo.BBSettings
	if !lo.ActiveIsBB || bs == nil || !bs.Readable || bs.names(accounts.LoginDirectoryVariable(lo.ActiveProvider)) {
		return loopPlacement[G]{unknownReason: "not_observed"}
	}
	at := bs.At.UTC()
	if now.Sub(at) > ObservedMaxAge || at.Sub(now) > ObservedClockSlack {
		return loopPlacement[G]{unknownReason: "stale", observedAt: &at, observedSource: SourceBBEnvironment}
	}
	var matches []string
	for _, e := range catalog.Entries {
		if RecordMatches(e, lo.ActiveProvider, defaultLogin(lo.ActiveProvider), "", lo.Home) {
			matches = append(matches, e.ID)
		}
	}
	if len(matches) > 1 {
		return loopPlacement[G]{unknownReason: "ambiguous", observedAt: &at, observedSource: SourceBBEnvironment}
	}
	g, found := groupByEntryID[firstOr(matches)]
	if len(matches) == 0 || !found {
		return loopPlacement[G]{unknownReason: "no_entry", observedAt: &at, observedSource: SourceBBEnvironment}
	}
	if lo.EntryLoginSettings[matches[0]] != "" {
		return loopPlacement[G]{unknownReason: "login_setting", observedAt: &at, observedSource: SourceBBEnvironment}
	}
	return loopPlacement[G]{
		group: g,
		use: LoopUse{
			Loop:           lo.Loop,
			Basis:          BasisObserved,
			Provider:       lo.ActiveProvider,
			BBThread:       true,
			ObservedAt:     &at,
			ObservedSource: SourceBBEnvironment,
			StatedDefault:  markedDefault(catalog, matches[0]),
		},
	}
}

func firstOr(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

func quotaReadTime(v accounts.QuotaView) *time.Time {
	if v.ObservedAt != nil {
		return v.ObservedAt
	}
	return v.RetrievedAt
}

func classifyWindowKind(bucket, name string, dur *int64) string {
	if accounts.ClaudeWindowModel(bucket) != "" {
		return "other"
	}
	if dur != nil && *dur == FiveHourDurationMinutes {
		return "five_hour"
	}
	if dur != nil && *dur == WeeklyDurationMinutes && !strings.HasPrefix(bucket, "seven_day_") {
		return "weekly"
	}
	if strings.EqualFold(bucket, "five_hour") || strings.EqualFold(name, "five_hour") {
		return "five_hour"
	}
	if strings.EqualFold(bucket, "seven_day") || strings.EqualFold(name, "seven_day") {
		return "weekly"
	}
	return "other"
}

func clampPercent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v*10) / 10
}

func extractWindows(qv accounts.QuotaView, qSum accounts.QuotaSummary, readAt *time.Time, history []WindowSample, now time.Time) []WindowUse {
	out := []WindowUse{}
	if qSum.State != "reported" {
		return out
	}
	addWindow := func(bucket, name string, used float64, dur *int64, resetsAt *time.Time) {
		used = clampPercent(used)
		rem := clampPercent(100.0 - used)
		ended := resetsAt != nil && !resetsAt.After(now)
		kind := classifyWindowKind(bucket, name, dur)
		if model := accounts.ClaudeWindowModel(bucket); model != "" {
			name = model + " week"
		}
		w := WindowUse{
			Bucket:           bucket,
			Name:             name,
			Kind:             kind,
			UsedPercent:      used,
			RemainingPercent: rem,
			DurationMinutes:  dur,
			ResetsAt:         resetsAt,
			Ended:            ended,
		}
		w.Projection = projectWindow(w, readAt, history, now)
		out = append(out, w)
	}
	if qv.Details != nil {
		for _, b := range qv.Details.Buckets {
			for _, w := range b.Windows {
				addWindow(b.Key, w.Name, w.UsedPercent, w.DurationMinutes, w.ResetsAt)
			}
		}
		return out
	}
	for _, w := range qv.Windows {
		addWindow("", w.Name, float64(w.UsedPercent), w.DurationMinutes, w.ResetsAt)
	}
	return out
}

func projectWindow(w WindowUse, readAt *time.Time, history []WindowSample, now time.Time) WindowProjection {
	if w.Ended {
		return WindowProjection{State: ProjectionUnavailable, Text: "window ended"}
	}
	if w.UsedPercent >= 100 {
		zero := int64(0)
		at := now
		return WindowProjection{
			State:              ProjectionExhausted,
			Text:               "at limit",
			ExhaustsAt:         &at,
			TimeToLimitSeconds: &zero,
			BeforeReset:        w.ResetsAt != nil && now.Before(*w.ResetsAt),
		}
	}
	switch {
	case w.Kind == "weekly" || accounts.ClaudeWindowModel(w.Bucket) != "":
		return projectWeekly(w, now)
	case w.Kind == "five_hour":
		return projectFiveHour(w, readAt, history, now)
	default:
		return WindowProjection{State: ProjectionUnavailable, Text: "projection not supported for this window"}
	}
}

func projectWeekly(w WindowUse, now time.Time) WindowProjection {
	if w.ResetsAt == nil {
		return WindowProjection{State: ProjectionNotEnoughReadings, Method: "weekly_elapsed", Text: "not enough readings"}
	}
	proj, ok := usageburn.Project(usageburn.Reading{
		Bucket:      w.Bucket,
		UsedPercent: w.UsedPercent,
		ResetsAt:    w.ResetsAt.UTC(),
	}, now)
	if !ok {
		return WindowProjection{State: ProjectionNotEnoughReadings, Method: "weekly_elapsed", Text: "not enough readings"}
	}
	rate := math.Round(proj.PercentPerHour*100) / 100
	at := proj.ExhaustsAt.UTC()
	leftSec := int64(at.Sub(now) / time.Second)
	if leftSec < 0 {
		leftSec = 0
	}
	text := fmt.Sprintf("at this rate used up in ~%s", formatShortDuration(time.Duration(leftSec)*time.Second))
	if !proj.BeforeReset {
		text = "on pace to stay within weekly limit before reset"
	}
	return WindowProjection{
		State:              ProjectionProjected,
		Method:             "weekly_elapsed",
		Text:               text,
		PercentPerHour:     &rate,
		ExhaustsAt:         &at,
		TimeToLimitSeconds: &leftSec,
		BeforeReset:        proj.BeforeReset,
	}
}

func projectFiveHour(w WindowUse, readAt *time.Time, history []WindowSample, now time.Time) WindowProjection {
	var samples []WindowSample
	for _, s := range history {
		if !sampleMatchesFiveHour(s, w, now) {
			continue
		}
		samples = append(samples, WindowSample{
			Window:          s.Window,
			DurationMinutes: s.DurationMinutes,
			UsedPercent:     s.UsedPercent,
			At:              s.At.UTC(),
			ResetsAt:        s.ResetsAt,
		})
	}
	if readAt != nil && !readAt.After(now) {
		samples = append(samples, WindowSample{
			Window:          w.Name,
			DurationMinutes: FiveHourDurationMinutes,
			UsedPercent:     w.UsedPercent,
			At:              readAt.UTC(),
			ResetsAt:        w.ResetsAt,
		})
	}
	if len(samples) < 2 {
		return WindowProjection{State: ProjectionNotEnoughReadings, Method: "five_hour_slope", Text: "not enough readings"}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].At.Before(samples[j].At) })
	dedup := samples[:0]
	for _, s := range samples {
		if len(dedup) > 0 && dedup[len(dedup)-1].At.Equal(s.At) {
			dedup[len(dedup)-1] = s
			continue
		}
		dedup = append(dedup, s)
	}
	samples = dedup
	if len(samples) < 2 {
		return WindowProjection{State: ProjectionNotEnoughReadings, Method: "five_hour_slope", Text: "not enough readings"}
	}

	last := samples[len(samples)-1]
	cutoff := last.At.Add(-FiveHourSlopeWindow)
	startIdx := 0
	for i := len(samples) - 1; i >= 0; i-- {
		startIdx = i
		if !samples[i].At.After(cutoff) {
			break
		}
	}
	recent := samples[startIdx:]
	if len(recent) < 2 || last.At.Sub(recent[0].At) < FiveHourMinSeparation {
		return WindowProjection{State: ProjectionNotEnoughReadings, Method: "five_hour_slope", Text: "not enough readings"}
	}

	rate := olsSlopePerHour(recent)
	if rate <= 0 || math.IsNaN(rate) || math.IsInf(rate, 0) {
		return WindowProjection{State: ProjectionStable, Method: "five_hour_slope", Text: "not increasing"}
	}
	remaining := 100.0 - last.UsedPercent
	if remaining < 0 {
		remaining = 0
	}
	const maxProjectHours = 24.0 * 365.0
	hoursLeft := remaining / rate
	if math.IsNaN(hoursLeft) || math.IsInf(hoursLeft, 0) || hoursLeft > maxProjectHours {
		text := "not increasing"
		if w.ResetsAt != nil {
			text = "on pace to stay within 5-hour limit before reset"
		}
		return WindowProjection{
			State:       ProjectionStable,
			Method:      "five_hour_slope",
			Text:        text,
			BeforeReset: false,
		}
	}
	exhaustsAt := last.At.Add(time.Duration(hoursLeft * float64(time.Hour))).UTC().Truncate(time.Minute)
	leftSec := int64(exhaustsAt.Sub(now) / time.Second)
	if leftSec < 0 {
		leftSec = 0
	}
	beforeReset := w.ResetsAt != nil && exhaustsAt.Before(w.ResetsAt.UTC())
	roundedRate := math.Round(rate*100) / 100
	text := fmt.Sprintf("at this rate used up in ~%s", formatShortDuration(time.Duration(leftSec)*time.Second))
	if w.ResetsAt != nil && !beforeReset {
		text = "on pace to stay within 5-hour limit before reset"
	}
	return WindowProjection{
		State:              ProjectionProjected,
		Method:             "five_hour_slope",
		Text:               text,
		PercentPerHour:     &roundedRate,
		ExhaustsAt:         &exhaustsAt,
		TimeToLimitSeconds: &leftSec,
		BeforeReset:        beforeReset,
	}
}

func sampleMatchesFiveHour(s WindowSample, w WindowUse, now time.Time) bool {
	if s.At.IsZero() || s.At.After(now) || math.IsNaN(s.UsedPercent) || math.IsInf(s.UsedPercent, 0) || s.UsedPercent < 0 || s.UsedPercent > 100 {
		return false
	}
	if s.DurationMinutes != 0 && s.DurationMinutes != FiveHourDurationMinutes {
		return false
	}
	isFiveHour := s.DurationMinutes == FiveHourDurationMinutes ||
		strings.EqualFold(s.Window, "five_hour") ||
		(w.Bucket != "" && s.Window == w.Bucket) ||
		(w.Name != "" && s.Window == w.Name)
	switch w.Bucket {
	case "", "codex", "five_hour":
	default:
		isFiveHour = s.Window == w.Bucket
	}
	if !isFiveHour {
		return false
	}
	if w.ResetsAt != nil {
		reset := w.ResetsAt.UTC()
		if s.ResetsAt != nil {
			diff := s.ResetsAt.UTC().Sub(reset)
			if diff < 0 {
				diff = -diff
			}
			if diff > allowance.SameReset {
				return false
			}
		} else {
			start := reset.Add(-5 * time.Hour)
			if s.At.Before(start) || !s.At.Before(reset) {
				return false
			}
		}
	}
	return true
}

func olsSlopePerHour(samples []WindowSample) float64 {
	t0 := samples[0].At
	n := float64(len(samples))
	var sumX, sumY float64
	for _, s := range samples {
		x := s.At.Sub(t0).Hours()
		sumX += x
		sumY += s.UsedPercent
	}
	meanX := sumX / n
	meanY := sumY / n
	var num, den float64
	for _, s := range samples {
		dx := s.At.Sub(t0).Hours() - meanX
		dy := s.UsedPercent - meanY
		num += dx * dy
		den += dx * dx
	}
	if den <= 0 {
		return 0
	}
	return num / den
}

func evaluateSharedWarning(idx int, all []AccountUse, now time.Time) *SharedWarning {
	a := all[idx]
	if len(a.Loops) < SharedWarningMinLoops || a.QuotaState != "reported" {
		return nil
	}
	var triggeredWindow *WindowUse
	lowRem := false
	runOutSoon := false
	for i := range a.Windows {
		w := &a.Windows[i]
		if w.Ended || accounts.ClaudeWindowModel(w.Bucket) != "" {
			continue
		}
		wLow := w.RemainingPercent < SharedWarningRemainingThreshold
		wSoon := (w.Projection.State == ProjectionProjected && w.Projection.BeforeReset && w.Projection.TimeToLimitSeconds != nil && time.Duration(*w.Projection.TimeToLimitSeconds)*time.Second <= SharedWarningRunOutHorizon) ||
			w.Projection.State == ProjectionExhausted
		if !wLow && !wSoon {
			continue
		}
		if wLow {
			lowRem = true
		}
		if wSoon {
			runOutSoon = true
		}
		if triggeredWindow == nil || w.RemainingPercent < triggeredWindow.RemainingPercent {
			triggeredWindow = w
		}
	}
	if triggeredWindow == nil {
		return nil
	}
	trigger := "low_remaining"
	switch {
	case lowRem && runOutSoon:
		trigger = "both"
	case runOutSoon:
		trigger = "run_out_soon"
	}

	var alts []AlternativeAccount
	for j, other := range all {
		if j == idx || other.Provider != a.Provider || other.QuotaState != "reported" {
			continue
		}
		minRem, hasActive, soon := accountHeadroom(other)
		if !hasActive || minRem < SharedWarningRemainingThreshold || soon {
			continue
		}
		alts = append(alts, AlternativeAccount{
			Handle:           other.Handle,
			Label:            other.Label,
			RemainingPercent: minRem,
			ReadAt:           other.ReadAt,
			AgeSeconds:       other.AgeSeconds,
			Freshness:        other.Freshness,
		})
	}
	sort.SliceStable(alts, func(i, j int) bool {
		if alts[i].RemainingPercent != alts[j].RemainingPercent {
			return alts[i].RemainingPercent > alts[j].RemainingPercent
		}
		return alts[i].Label < alts[j].Label
	})

	winName := windowDisplayName(*triggeredWindow)
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %d loops on it, %s %.0f%% used", a.Label, len(a.Loops), winName, triggeredWindow.UsedPercent)
	if triggeredWindow.Projection.State == ProjectionProjected && triggeredWindow.Projection.BeforeReset && triggeredWindow.Projection.TimeToLimitSeconds != nil {
		fmt.Fprintf(&b, ", at this rate used up in ~%s", formatShortDuration(time.Duration(*triggeredWindow.Projection.TimeToLimitSeconds)*time.Second))
	} else {
		fmt.Fprintf(&b, " (%.0f%% left)", triggeredWindow.RemainingPercent)
	}
	if len(alts) > 0 {
		best := alts[0]
		fmt.Fprintf(&b, "; %s has %.0f%% left", best.Label, best.RemainingPercent)
		if best.AgeSeconds != nil {
			fmt.Fprintf(&b, ", read %s ago", formatShortDuration(time.Duration(*best.AgeSeconds)*time.Second))
		}
	} else {
		fmt.Fprintf(&b, "; no other saved %s account has a reading with room", a.Provider)
	}
	b.WriteByte('.')

	note := ""
	for _, lu := range a.Loops {
		if lu.BBThread && a.Provider == "claude-code" {
			note = "BB starts all Claude threads in one CLAUDE_CONFIG_DIR; looptender cannot move a BB thread to another account."
			break
		}
	}
	return &SharedWarning{
		Code:         "shared_near_limit",
		Loops:        len(a.Loops),
		Trigger:      trigger,
		Window:       winName,
		Text:         b.String(),
		Note:         note,
		Alternatives: alts,
	}
}

func accountHeadroom(a AccountUse) (minRem float64, hasActive bool, runOutSoon bool) {
	for _, w := range a.Windows {
		if w.Ended || accounts.ClaudeWindowModel(w.Bucket) != "" {
			continue
		}
		if !hasActive || w.RemainingPercent < minRem {
			minRem = w.RemainingPercent
			hasActive = true
		}
		if w.Projection.State == ProjectionExhausted ||
			(w.Projection.State == ProjectionProjected && w.Projection.BeforeReset && w.Projection.TimeToLimitSeconds != nil && time.Duration(*w.Projection.TimeToLimitSeconds)*time.Second <= SharedWarningRunOutHorizon) {
			runOutSoon = true
		}
	}
	return minRem, hasActive, runOutSoon
}

func windowDisplayName(w WindowUse) string {
	if name := accounts.ClaudeWindowModel(w.Bucket); name != "" {
		return name + " week"
	}
	switch w.Kind {
	case "five_hour":
		return "5-hour window"
	case "weekly":
		return "weekly window"
	default:
		if w.Bucket != "" {
			return w.Bucket + " " + w.Name
		}
		return w.Name
	}
}

func formatShortDuration(d time.Duration) string {
	if d < time.Minute {
		return "<1m"
	}
	mins := int(math.Round(d.Minutes()))
	if mins < 60 {
		return fmt.Sprintf("%d min", mins)
	}
	h := mins / 60
	m := mins % 60
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh %dm", h, m)
}

func RecordMatches(e accounts.Entry, provider string, obs state.RouteAccountObservation, key, home string) bool {
	if e.Provider != provider || obs.Provider != provider {
		return false
	}
	if provider == login.ProviderClaude {
		dir := login.ClaudeSelectedDirectory(e.Mode, e.Directory)
		switch obs.Selection {
		case state.RouteAccountInherited:
			return login.ClaudeSameLogin(dir, "") || (e.DefaultLogin && e.Mode == "explicit_directory")
		case state.RouteAccountExplicit:
			return !login.ClaudeSameLogin(dir, "") && state.RouteDirectoryDigest(key, provider, dir) == obs.DirectoryDigest
		}
		return false
	}
	if obs.Selection == state.RouteAccountInherited {
		def := accounts.DefaultDirectory(provider, home)
		return e.Mode == "inherited" || (e.Mode == "explicit_directory" && def != "" && filepath.Clean(e.Directory) == def)
	}
	dir := accounts.ObservedDirectory(e, home)
	switch obs.Selection {
	case state.RouteAccountExplicit:
		return dir != "" && state.RouteDirectoryDigest(key, provider, dir) == obs.DirectoryDigest
	}
	return false
}
