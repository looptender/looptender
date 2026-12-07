package cortexdedupe

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"
)

const (
	Version          = 1
	DefaultThreshold = 0.5
	DefaultTop       = 10
	MaxItems         = 4096
	MaxProposals     = 500
	ProposalDir      = ".proposals"
	ProposalPrefix   = "dedupe-"
	SourceNote       = "note"
	SourceRecord     = "record"
	RuntimeAuthority = "none"
)

type Item struct {
	ID         string
	Source     string
	Path       string
	Kind       string
	Scope      string
	AppliesTo  []string
	Text       string
	ObservedAt time.Time
	Provenance int
	Pinned     bool
	Superseded bool
	Chain      string
}

type Side struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Kind   string `json:"kind"`
}

type Supersedes struct {
	Survivor   string   `json:"survivor"`
	Supersedes []string `json:"supersedes"`
}

type Pair struct {
	File              string     `json:"file"`
	Kind              string     `json:"kind"`
	Score             float64    `json:"score"`
	First             Side       `json:"first"`
	Second            Side       `json:"second"`
	SuggestedSurvivor string     `json:"suggestedSurvivor"`
	Reason            string     `json:"reason"`
	Suggested         Supersedes `json:"suggestedSupersedes"`
}

type KindCount struct {
	Items int `json:"items"`
	Pairs int `json:"pairs"`
}

type Report struct {
	Version           int                  `json:"version"`
	RuntimeAuthority  string               `json:"runtimeAuthority"`
	Threshold         float64              `json:"threshold"`
	Items             int                  `json:"items"`
	SkippedPinned     int                  `json:"skippedPinned"`
	SkippedSuperseded int                  `json:"skippedSuperseded"`
	SkippedSameChain  int                  `json:"skippedSameChain"`
	SkippedNearMiss   int                  `json:"skippedNearMiss"`
	SkippedScope      int                  `json:"skippedScope"`
	ByKind            map[string]KindCount `json:"byKind"`
	Pairs             []Pair               `json:"pairs"`
}

type candidate struct {
	item Item
	f    features
}

func Find(items []Item, threshold float64) Report {
	r := Report{Version: Version, RuntimeAuthority: RuntimeAuthority, Threshold: threshold, ByKind: map[string]KindCount{}}
	byKind := map[string][]candidate{}
	for _, it := range items {
		r.Items++
		kc := r.ByKind[it.Kind]
		kc.Items++
		r.ByKind[it.Kind] = kc
		f := analyse(it.Text)
		switch {
		case it.Pinned || f.pinned:
			r.SkippedPinned++
		case it.Superseded:
			r.SkippedSuperseded++
		case len(f.tokens) > 0:
			byKind[it.Kind] = append(byKind[it.Kind], candidate{item: it, f: f})
		}
	}
	kinds := make([]string, 0, len(byKind))
	for k := range byKind {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		for _, p := range r.compare(byKind[k], threshold) {
			r.Pairs = append(r.Pairs, p)
			kc := r.ByKind[k]
			kc.Pairs++
			r.ByKind[k] = kc
		}
	}
	sort.SliceStable(r.Pairs, func(i, j int) bool {
		if r.Pairs[i].Score != r.Pairs[j].Score {
			return r.Pairs[i].Score > r.Pairs[j].Score
		}
		return r.Pairs[i].File < r.Pairs[j].File
	})
	return r
}

func (r *Report) compare(cs []candidate, threshold float64) []Pair {
	sort.Slice(cs, func(i, j int) bool { return cs[i].item.ID < cs[j].item.ID })
	postings := map[string][]int{}
	var out []Pair
	for i, c := range cs {
		shared := map[int]int{}
		for _, t := range c.f.tokens {
			for _, j := range postings[t] {
				shared[j]++
			}
		}
		js := make([]int, 0, len(shared))
		for j := range shared {
			js = append(js, j)
		}
		sort.Ints(js)
		for _, j := range js {
			n := shared[j]
			score := float64(n) / float64(len(c.f.tokens)+len(cs[j].f.tokens)-n)
			if score < threshold {
				continue
			}
			a, b := cs[j], c
			switch {
			case a.item.Chain != "" && a.item.Chain == b.item.Chain:
				r.SkippedSameChain++
			case !sameScope(a.item, b.item):
				r.SkippedScope++
			case opposed(a.f, b.f) || substitution(len(a.f.tokens)-n, len(b.f.tokens)-n):
				r.SkippedNearMiss++
			default:
				out = append(out, pairOf(a.item, b.item, score))
			}
		}
		for _, t := range c.f.tokens {
			postings[t] = append(postings[t], i)
		}
	}
	return out
}

func substitution(onlyA, onlyB int) bool {
	return onlyA == 1 && onlyB == 1
}

func sameScope(a, b Item) bool {
	if a.Scope != b.Scope {
		return false
	}
	if len(a.AppliesTo) == 0 || len(b.AppliesTo) == 0 {
		return true
	}
	for _, x := range a.AppliesTo {
		for _, y := range b.AppliesTo {
			if x == y {
				return true
			}
		}
	}
	return false
}

func pairOf(a, b Item, score float64) Pair {
	survivor, other, reason := chooseSurvivor(a, b)
	sum := sha256.Sum256([]byte(a.ID + "\x00" + b.ID))
	return Pair{
		File:              ProposalPrefix + hex.EncodeToString(sum[:8]) + ".json",
		Kind:              a.Kind,
		Score:             float64(int(score*1000+0.5)) / 1000,
		First:             sideOf(a),
		Second:            sideOf(b),
		SuggestedSurvivor: survivor.ID,
		Reason:            reason,
		Suggested:         Supersedes{Survivor: survivor.ID, Supersedes: []string{other.ID}},
	}
}

func chooseSurvivor(a, b Item) (Item, Item, string) {
	switch {
	case a.Provenance > b.Provenance:
		return a, b, "more_provenance"
	case b.Provenance > a.Provenance:
		return b, a, "more_provenance"
	case a.ObservedAt.After(b.ObservedAt):
		return a, b, "newer"
	case b.ObservedAt.After(a.ObservedAt):
		return b, a, "newer"
	case len(a.Text) > len(b.Text):
		return a, b, "longer"
	case len(b.Text) > len(a.Text):
		return b, a, "longer"
	}
	return a, b, "first_by_id"
}

func sideOf(it Item) Side {
	return Side{ID: it.ID, Source: it.Source, Path: it.Path, Kind: it.Kind}
}

type proposal struct {
	V                int     `json:"v"`
	Type             string  `json:"type"`
	RuntimeAuthority string  `json:"runtimeAuthority"`
	Threshold        float64 `json:"threshold"`
	Pair
}

func ProposalJSON(p Pair, threshold float64) []byte {
	b, _ := json.MarshalIndent(proposal{V: Version, Type: "dedupe_proposal", RuntimeAuthority: RuntimeAuthority, Threshold: threshold, Pair: p}, "", "  ")
	return append(b, '\n')
}
