package supervise

import (
	"crypto/rand"
	"errors"
	"os"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) childHashes(ids []string) ([]string, bool) {
	if !t.childKeyRead {
		t.childKeyRead = true
		var err error
		if t.opts.DryRun {
			if t.childKey, err = state.ReadLaneKey(t.loop.StateDir); errors.Is(err, os.ErrNotExist) {
				t.childKey, err = make([]byte, 32), nil
				_, err = rand.Read(t.childKey)
			}
		} else {
			t.childKey, err = state.LaneKey(t.loop.StateDir)
		}
		if err != nil {
			t.childKey = nil
			t.warn("children in error: the lane key cannot be read or made (%v); nothing about them was recorded or announced", err)
		}
	}
	if t.childKey == nil {
		return nil, false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		seen[childErrorHash(t.childKey, id)] = true
	}
	out := make([]string, 0, len(seen))
	for h := range seen {
		out = append(out, h)
	}
	sort.Strings(out)
	return out, true
}

const childErrorDomain = "child-error\x00"

func childErrorHash(key []byte, id string) string {
	return state.LaneHash(key, childErrorDomain+id)
}

func (t *tick) keyChildRecords(obs decide.Observation) (announced []decide.CoveredChild, noticeFor string) {
	if _, ok := t.childHashes(nil); t.st.ChildHashesKeyed || !ok {
		return t.st.ChildErrorsAnnounced, t.st.ChildErrorNoticeFor
	}
	var ids []string
	for _, list := range [][]string{obs.ErroredChildren, obs.HealthyChildren, obs.ActiveChildIDs, obs.AwaitingChildren} {
		ids = append(ids, list...)
	}
	keyed := map[string]string{}
	for _, id := range ids {
		if h, ok := t.childHashes([]string{id}); ok {
			keyed[decide.ChildHashes([]string{id})[0]] = h[0]
		}
	}
	translate := func(in []decide.CoveredChild) []decide.CoveredChild {
		if in == nil {
			return nil
		}
		out := make([]decide.CoveredChild, len(in))
		for i, c := range in {
			if h, ok := keyed[c.Hash]; ok {
				c.Hash = h
			}
			out[i] = c
		}
		return out
	}
	announced = translate(t.st.ChildErrorsAnnounced)
	noticeFor = t.st.ChildErrorNoticeFor
	if noticeFor != "" {
		parts := strings.Split(noticeFor, ",")
		for i, h := range parts {
			if k, ok := keyed[h]; ok {
				parts[i] = k
			}
		}
		sort.Strings(parts)
		noticeFor = strings.Join(parts, ",")
	}
	if t.opts.DryRun {
		return announced, noticeFor
	}
	t.st.ChildErrorsAnnounced, t.st.ChildErrorNoticeFor = announced, noticeFor
	if r := t.st.ChildErrorReport; r != nil {
		copy := *r
		copy.Children = translate(r.Children)
		t.st.ChildErrorReport = &copy
	}
	if !obs.ChildrenUnverified {
		t.st.ChildHashesKeyed = true
	}
	return announced, noticeFor
}
