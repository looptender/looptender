package sharedpaths

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strconv"
	"time"
)

func platformOperation(ctx context.Context, r Request, value map[string]any, b budget) (operationResult, string) {
	return runAdmittedOperation(ctx, r, value, b, collectRepositories)
}

type operationCollector func(context.Context, budget, []repositoryInput, []memberInput) ([]memberPaths, error)

func runAdmittedOperation(ctx context.Context, r Request, value map[string]any, b budget, collect operationCollector) (out operationResult, code string) {
	return runObservedOperation(ctx, r, value, b, collect, newAcquisition(b))
}

func runObservedOperation(ctx context.Context, r Request, value map[string]any, b budget, collect operationCollector, a *acquisition) (out operationResult, code string) {
	started := b.now()
	defer func() {
		if a.cleanupFailed {
			out = nil
			code = "cleanup_unknown"
		}
	}()
	first, code := captureDescriptor(r, a)
	if code != "" {
		return nil, code
	}
	token, _, selection, e := descriptorToken(r, value, first.sources, first.roots)
	if e != nil {
		return nil, "internal_unknown"
	}
	if r.Mode != "describe" {
		if len(r.Selection) != len(first.roots) {
			return nil, "binding_changed"
		}
		for i, v := range r.Selection {
			if v != i+1 {
				return nil, "binding_changed"
			}
		}
	}
	if r.Mode == "collect" && (r.DescribeToken != token || r.Sources != first.sources) {
		return nil, "binding_changed"
	}
	defer func() {
		last, c := captureDescriptor(r, a)
		if c == "cleanup_unknown" {
			code = c
		}
		if code == "" && (c != "" || !reflect.DeepEqual(first.roots, last.roots) || first.sources != last.sources || !bytes.Equal(first.control, last.control) || a.closeBracket() != nil) {
			code = "binding_changed"
		}
		if code != "" {
			out = nil
		}
	}()
	if r.Mode == "describe" {
		repos := make([]any, len(first.roots))
		for i := range repos {
			repos[i] = map[string]any{"index": i + 1}
		}
		return operationResult{"version": 1, "outcome": "available", "requestDigest": r.Digest(), "token": token, "sources": first.sources, "repositories": repos, "selection": selection}, ""
	}
	if r.Mode == "validate" {
		return operationResult{"version": 1, "outcome": "available", "requestDigest": r.Digest(), "token": token}, ""
	}
	repos := make([]repositoryInput, len(first.roots))
	for i, root := range first.roots {
		repos[i] = repositoryInput{root, r.Bases[i].OID}
	}
	members := make([]memberInput, len(r.Membership.Members))
	for i, m := range r.Membership.Members {
		members[i] = memberInput{m.Path}
	}
	paths, e := collect(ctx, b, repos, members)
	if e != nil {
		if errors.Is(e, errCleanupUnknown) {
			return nil, "cleanup_unknown"
		}
		return nil, "internal_unknown"
	}
	if len(paths) != len(members) {
		return nil, "internal_unknown"
	}
	pairs := make([]any, 0, len(paths)*(len(paths)-1)/2)
	for i, p := range paths {
		for j := i + 1; j < len(paths); j++ {
			q := paths[j]
			relationship := "independent"
			var count any = 0
			// Native association and its closing bracket authenticated these exact
			// worktree roots; supplied request string equality alone never reaches here.
			if p.repo == q.repo && p.work == q.work {
				relationship = "same_worktree"
				count = nil
			} else if p.repo == q.repo {
				n := 0
				for path := range p.paths {
					if _, ok := q.paths[path]; ok {
						n++
					}
				}
				count = n
			}
			pairs = append(pairs, map[string]any{"a": "L" + strconv.Itoa(i+1), "b": "L" + strconv.Itoa(j+1), "count": count, "relationship": relationship})
		}
	}
	finish := b.now()
	elapsed := finish.Sub(started) / time.Millisecond
	if started.UnixMilli() < 0 || finish.UnixMilli() < started.UnixMilli() || finish.UnixMilli() > 9007199254740991 || elapsed < 0 || uint64(elapsed) > r.BudgetMS {
		return nil, "deadline"
	}
	return operationResult{"version": 1, "outcome": "available", "attempt": r.Attempt, "requestDigest": r.Digest(), "describeToken": token, "sources": first.sources, "membershipDigest": r.MembershipDigest, "bases": value["bases"], "scope": "tracked_net_from_explicit_common_base", "consistency": "bracketed_best_effort", "coverage": "complete", "memberCount": len(members), "pairs": pairs, "interval": map[string]any{"startedUnixMs": started.UnixMilli(), "finishedUnixMs": finish.UnixMilli(), "elapsedMs": elapsed}}, ""
}
