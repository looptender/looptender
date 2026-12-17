package laneoverhead

import (
	"errors"
	"regexp"
	"strings"
	"time"
)

type Owner struct {
	Lane     string
	Revision uint64
	Since    time.Time
}

type Alias struct {
	ID    string `json:"id"`
	Alias string `json:"alias"`
}

type Bindings struct {
	Version        int              `json:"version"`
	Record         string           `json:"record"`
	RecordRevision int              `json:"recordRevision"`
	CaptureSHA256  string           `json:"captureSHA256"`
	Workload       string           `json:"workload"`
	From           time.Time        `json:"from"`
	To             time.Time        `json:"to"`
	Assignments    []Alias          `json:"assignments"`
	Lanes          []Alias          `json:"lanes"`
	Attempts       []AttemptBinding `json:"attempts"`
}

type AttemptBinding struct {
	ID               string           `json:"attempt"`
	Assignment       string           `json:"assignment"`
	Revision         int              `json:"assignmentRevision"`
	Lane             string           `json:"lane"`
	DeclaredParallel *bool            `json:"declaredParallel"`
	Kind             string           `json:"kind"`
	RetryOf          string           `json:"retryOf"`
	Outcome          *string          `json:"outcome"`
	Started          time.Time        `json:"started"`
	Ended            time.Time        `json:"ended"`
	Tokens           *AttemptCounters `json:"tokens"`
}

type AttemptCounters struct {
	Evidence string `json:"evidence"`
	Input    *int64 `json:"input"`
	Output   *int64 `json:"output"`
}

var threadID = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)
var aliasNumber = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

func alias(s, prefix string) bool {
	return strings.HasPrefix(s, prefix) && aliasNumber.MatchString(s[len(prefix):])
}

func aliases(items []Alias, prefix string) (map[string]string, map[string]string, bool) {
	idByAlias, aliasByID := map[string]string{}, map[string]string{}
	for _, v := range items {
		if v.ID == "" || !alias(v.Alias, prefix) || idByAlias[v.Alias] != "" || aliasByID[v.ID] != "" {
			return nil, nil, false
		}
		idByAlias[v.Alias], aliasByID[v.ID] = v.ID, v.Alias
	}
	return idByAlias, aliasByID, true
}

func (b Bindings) taskOwners(owners map[string]Owner, laneAliases map[string]string) (map[string]Owner, error) {
	tasks, _, ok := aliases(b.Assignments, "task-")
	if !ok {
		return nil, errors.New("invalid or repeated assignment alias")
	}
	byTask := make(map[string]Owner, len(tasks))
	for task, id := range tasks {
		owner, exists := owners[id]
		if !exists || laneAliases[owner.Lane] == "" {
			return nil, errors.New("missing assignment or owner alias")
		}
		owner.Lane = laneAliases[owner.Lane]
		byTask[task] = owner
	}
	return byTask, nil
}

func BuildExport(b Bindings, owners map[string]Owner) (Export, error) {
	if b.Version != 1 || !alias(b.Workload, "workload-") || len(b.Attempts) == 0 || len(b.Attempts) > MaxAttempts {
		return Export{}, errors.New("invalid bindings version, workload or attempt count")
	}
	if b.From.IsZero() || b.To.IsZero() || !b.To.After(b.From) {
		return Export{}, errors.New("missing or invalid workload period")
	}
	lanes, laneAliases, ok := aliases(b.Lanes, "lane-")
	if !ok {
		return Export{}, errors.New("invalid or repeated lane alias")
	}
	for id := range laneAliases {
		if !threadID.MatchString(id) {
			return Export{}, errors.New("invalid lane identity")
		}
	}
	tasks, err := b.taskOwners(owners, laneAliases)
	if err != nil {
		return Export{}, err
	}
	x := Export{Version: 1, Workload: b.Workload, From: b.From, To: b.To}
	seen := map[string]Attempt{}
	retried, measured := map[string]bool{}, map[string]bool{}
	for _, v := range b.Attempts {
		owner, exists := tasks[v.Assignment]
		if !exists || !alias(v.ID, "attempt-") || lanes[v.Lane] == "" || v.Revision < 1 || owner.Revision != uint64(v.Revision) {
			return Export{}, errors.New("unbound attempt, lane or assignment revision")
		}
		if v.Started.IsZero() || v.Ended.IsZero() || !v.Ended.After(v.Started) {
			return Export{}, errors.New("missing or invalid attempt times")
		}
		if owner.Since.IsZero() || v.Started.Before(owner.Since) {
			return Export{}, errors.New("assignment revision not established at attempt start")
		}
		for _, p := range x.Attempts {
			if p.Lane == v.Lane && v.Started.Before(p.Ended) && p.Started.Before(v.Ended) {
				return Export{}, errors.New("overlapping attempts on one lane")
			}
		}
		if v.RetryOf != "" {
			p := seen[v.RetryOf]
			if p.Lane != v.Lane || p.Ended.After(v.Started) || retried[v.RetryOf] {
				return Export{}, errors.New("missing, reused or incompatible retry parent")
			}
			retried[v.RetryOf] = true
		}
		a := Attempt{
			ID: v.ID, Assignment: v.Assignment, Revision: v.Revision,
			Lane: v.Lane, AssignedLane: owner.Lane, Kind: v.Kind, RetryOf: v.RetryOf,
			Started: v.Started, Ended: v.Ended, Outcome: "unknown",
		}
		if v.Outcome != nil {
			a.Outcome = *v.Outcome
		}
		if v.Kind == "work" && v.DeclaredParallel == nil {
			return Export{}, errors.New("work needs an explicit parallel declaration")
		}
		a.DeclaredParallel = v.DeclaredParallel != nil && *v.DeclaredParallel
		if a.DeclaredParallel && v.Kind != "work" {
			return Export{}, errors.New("parallel declaration on non-work attempt")
		}
		if t := v.Tokens; t != nil {
			if !alias(t.Evidence, "usage-") || measured[t.Evidence] || (t.Input == nil && t.Output == nil) {
				return Export{}, errors.New("invalid or repeated attempt counter evidence")
			}
			measured[t.Evidence] = true
			a.Tokens = Tokens{Input: t.Input, Output: t.Output}
		}
		seen[a.ID] = a
		x.Attempts = append(x.Attempts, a)
	}
	if err := validate(x); err != nil {
		return Export{}, err
	}
	return x, nil
}
