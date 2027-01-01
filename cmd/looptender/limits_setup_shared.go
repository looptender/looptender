package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

func limitsRealPath(path string) string {
	if path == "" {
		return ""
	}
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return filepath.Clean(path)
}

func limitsSameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	one, err := snapshot.Stat(a)
	if err != nil {
		return false
	}
	two, err := snapshot.Stat(b)
	return err == nil && os.SameFile(one, two)
}

func limitsListUsers(entries []registry.Entry, list string, except string) (keys, names, archived []string) {
	for _, e := range entries {
		cfg, ok := clientConfig(e)
		if !ok || dockKey(e.ID) == except || !limitsSameFile(limitsRealPath(cfg.Loop.Fallbacks), list) {
			continue
		}
		name := limitsShortTitle(namingForConfig(cfg).DisplayName)
		if ctl, err := control.Load(e.StateDir); err == nil {
			if old, _ := loopArchive(e.StateDir, ctl); old != nil || ctl.SupersededBy != "" {
				archived = append(archived, name)
				continue
			}
		}
		keys, names = append(keys, dockKey(e.ID)), append(names, name)
	}
	return keys, names, archived
}

func limitsUnread(entries []registry.Entry) []string {
	names := []string{}
	for _, e := range entries {
		if _, ok := clientConfig(e); ok {
			continue
		}
		if _, err := os.Lstat(e.ConfigPath); !errors.Is(err, os.ErrNotExist) {
			names = append(names, e.Loop)
		}
	}
	return names
}

func (r *limitsReview) checkShared(entries []registry.Entry) {
	refused, unread := map[*limitsLoopChange]string{}, limitsUnread(entries)
	for _, c := range r.loops {
		if c.Change == limitsRefused || c.create || c.listYAML == nil {
			continue
		}
		keys, names, archived := limitsListUsers(entries, limitsRealPath(c.listPath), c.Key)
		if len(archived) > 0 {
			c.own = append(c.own, limitsNamesLine(archived)+" is archived or carried on elsewhere and uses the same list, so it changes too.")
		}
		if len(unread) > 0 {
			c.own = append(c.own, limitsNamesLine(unread)+" could not be read and may use the same list, so this may change it too.")
		}
		if len(keys) == 0 {
			continue
		}
		others := limitsNamesLine(names)
		for _, key := range keys {
			at := slices.IndexFunc(r.loops, func(o *limitsLoopChange) bool { return o.Key == key })
			switch {
			case at < 0:
				refused[c] = "It shares its list with " + others + ". Choose all of them together, or give it a list of its own first."
			case r.loops[at].Change == limitsRefused && refused[c] == "":
				refused[c] = "It shares its list with " + others + ", and not all of them can be changed now. Look at the reason for the others, or give it a list of its own first."
			case !bytes.Equal(r.loops[at].listYAML, c.listYAML) && refused[c] == "":
				refused[c] = "It shares its list with " + others + ", and these steps would not come out the same for all of them. Give it a list of its own first."
				if refused[r.loops[at]] == "" {
					refused[r.loops[at]] = "It shares its list with " + limitsShortTitle(c.Title) + ", and these steps would not come out the same for both. Give it a list of its own first."
				}
			}
		}
	}
	for c, text := range refused {
		c.refuse(text)
	}
}

func (r *limitsReview) groups(onDefault bool) [][]*limitsLoopChange {
	var out [][]*limitsLoopChange
	at := map[string]int{}
	for _, c := range r.loops {
		if c.onDefault != onDefault {
			continue
		}
		file := ""
		if c.Change != limitsRefused && c.listYAML != nil && !c.create {
			file = limitsRealPath(c.listPath)
		}
		if i, ok := at[file]; ok && file != "" {
			out[i] = append(out[i], c)
			continue
		}
		at[file] = len(out)
		out = append(out, []*limitsLoopChange{c})
	}
	return out
}

func (c *limitsLoopChange) stillReviewed(again *limitsLoopChange, defaultSaved bool) bool {
	if c.expect != again.expect {
		return false
	}
	if defaultSaved && c.onDefault {
		return again.onDefault && again.Change != limitsRefused
	}
	return c.Change == again.Change && c.says == again.says
}

func (s *limitsSetup) saveTogether(group []*limitsLoopChange, defaultSaved bool) []limitsResult {
	all := func(outcome, text string) []limitsResult {
		out := []limitsResult{}
		for range group {
			out = append(out, limitsResult{Outcome: outcome, Text: text})
		}
		return out
	}
	if len(group) == 1 {
		switch c := group[0]; c.Change {
		case limitsRefused:
			return all(limitsRefused, c.Text)
		case limitsSame:
			return all(limitsUnchanged, map[bool]string{false: "It already had these steps.", true: "It was already set like this."}[s.req.onlyGoBack()])
		}
	}
	dirs := []string{}
	for _, c := range group {
		if !slices.Contains(dirs, c.cfg.Loop.StateDir) {
			dirs = append(dirs, c.cfg.Loop.StateDir)
		}
	}
	slices.Sort(dirs)
	it, its := "it", "Its"
	if len(group) > 1 {
		it, its = "the coordinators that share this list", "The"
	}
	for _, dir := range dirs {
		held, err := fallbackAddTickLock(dir)
		if errors.Is(err, lock.ErrHeld) {
			return all(limitsRefused, "A check of "+it+" is running. Nothing was saved for "+it+"; try again in a moment.")
		}
		if err != nil {
			return all(limitsRefused, "It could not be locked, so nothing was saved for "+it+". Check it with looptender doctor, then try again.")
		}
		defer held.Release()
	}
	entries, err := s.entries()
	for _, c := range group {
		if err != nil || !slices.Contains(entries, c.entry) {
			return all(limitsRefused, its+" registration changed since the review. Nothing was saved for "+it+".")
		}
		if !c.stillReviewed(s.loop(c.entry), defaultSaved) {
			return all(limitsRefused, "Something changed since the review. Nothing was saved for "+it+"; review again.")
		}
	}
	out := []limitsResult{}
	for i, c := range group {
		change := *c
		if i > 0 {
			change.listYAML = nil
		}
		if text, outcome := limitsWrite(&change); outcome != limitsSaved {
			if i == 0 && len(group) > 1 && outcome == limitsRefused {
				return all(limitsRefused, "The shared list could not be written. Nothing was saved for "+it+". Check that its file can be written, then review again.")
			}
			if i > 0 {
				outcome, text = limitsUnknown, "Its steps were saved with the shared list, but its other settings, such as moving at a usage limit or going back, could not be. Look at it before trying again."
			}
			out = append(out, limitsResult{Outcome: outcome, Text: text})
			continue
		}
		out = append(out, s.saved(c))
	}
	return out
}

func (s *limitsSetup) saved(c *limitsLoopChange) limitsResult {
	text := "Saved."
	for _, id := range c.removed {
		if clearFallbackLeftovers(c.cfg, id) != nil {
			text = "Saved, but old check results of a step that was taken out could not be cleared."
		}
	}
	if recordRouteChange(c.cfg.Loop.StateDir, "ladder", "", s.caller) != nil {
		text += " The change could not be added to its history."
	}
	return limitsResult{Outcome: limitsSaved, Text: text}
}

func (r *limitsReview) followersPrint() string {
	if r.standard == nil {
		return ""
	}
	h := sha256.New()
	path, err := config.StandardRoutesPath()
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(path)
	fmt.Fprintf(h, "%x\x00%t\x00", sha256.Sum256(raw), errors.Is(err, os.ErrNotExist))
	for _, c := range slices.Concat(r.defaults.Loops, r.loops) {
		if c.cfg == nil || !slices.Contains(r.defaults.Loops, c) && !c.onDefault {
			continue
		}
		raw, err := os.ReadFile(c.cfg.Path())
		st, stateErr := state.Load(c.cfg.Loop.StateDir)
		fmt.Fprintf(h, "%s\x00%x\x00%t\x00%s\x00%t\x00", c.Key, sha256.Sum256(raw), err == nil, st.Target(), stateErr == nil)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (r *limitsReview) saveDefault(own map[*limitsLoopChange]limitsResult) limitsResult {
	refused := func(text string) limitsResult {
		return limitsResult{Title: "Default list", Outcome: limitsRefused, Text: text}
	}
	kept := []string{}
	for _, c := range r.loops {
		if res, done := own[c]; done && c.cfg != nil && c.cfg.Loop.FollowsStandard() && res.Outcome != limitsSaved && res.Outcome != limitsUnchanged {
			kept = append(kept, limitsShortTitle(c.Title))
		}
	}
	if len(kept) > 0 {
		return refused("It was not saved, because " + limitsNamesLine(kept) + " would get these steps too without a list of its own. Review again.")
	}
	if r.followersPrint() != r.print {
		return refused("It changed since the review, so it was not saved. Review again.")
	}
	req := *r.standard
	req.expect = ""
	next, _ := panelRouteChange(req, false)
	if next.Outcome != "preview" {
		return refused("It could not be saved. Review again.")
	}
	req.expect = next.Expect
	if done, _ := panelRouteChange(req, true); done.Outcome != "changed" {
		return refused("It could not be saved. Review again.")
	}
	return limitsResult{Title: "Default list", Outcome: limitsSaved, Text: "Saved."}
}

func (r *limitsReview) save(source string) ([]limitsResult, bool) {
	if !r.current(source) {
		return nil, false
	}
	results := map[*limitsLoopChange]limitsResult{}
	save := func(onDefault, defaultSaved bool) {
		for _, group := range r.groups(onDefault) {
			for i, res := range r.setup.saveTogether(group, defaultSaved) {
				results[group[i]] = res
			}
		}
	}
	out := []limitsResult{}
	save(false, false)
	defaultSaved := r.setup.req.Default && r.defaults.Change != limitsRefused
	if r.standard != nil {
		res := limitsResult{Title: "Default list", Outcome: limitsUnchanged, Text: "It already had these steps."}
		if r.defaults.Change == limitsChanged {
			res = r.saveDefault(results)
		}
		out = append(out, res)
		defaultSaved = res.Outcome != limitsRefused
	}
	if r.standard == nil || defaultSaved {
		save(true, defaultSaved)
	}
	for _, c := range r.loops {
		res, done := results[c]
		if !done {
			res = limitsResult{Outcome: limitsRefused, Text: "Not saved, because the default list could not be saved. Review again."}
			if c.Change == limitsRefused {
				res.Text = c.Text
			}
		}
		res.Key, res.Title = c.Key, c.Title
		if res.Outcome == limitsSaved || res.Outcome == limitsUnchanged && c.Change == limitsSame {
			r.check = append(r.check, c.Key)
		}
		out = append(out, res)
	}
	return out, true
}

func limitsUsableSteps(l config.Loop, steps []limitsPlanned) ([]limitsPlanned, error) {
	fits := func(p limitsPlanned) bool {
		switch p.step.Kind {
		case "":
			return true
		case limitsKindHeadless:
			return l.BB == nil
		case limitsKindSame:
			return l.BB != nil && p.step.Provider == l.Provider
		}
		return l.BB != nil
	}
	follows := l.FollowsStandard() && l.RouteProfile == ""
	out := slices.DeleteFunc(slices.Clone(steps), func(p limitsPlanned) bool {
		return !fits(p) && (follows || slices.ContainsFunc(steps, func(o limitsPlanned) bool {
			return fits(o) && o.step.Provider == p.step.Provider && strings.EqualFold(o.step.Model, p.step.Model) && o.step.Account == p.step.Account
		}))
	})
	if len(out) == 0 {
		return nil, errors.New("No step of the default list fits it, so it would have no fallbacks. Give it a list of its own.")
	}
	return out, nil
}
