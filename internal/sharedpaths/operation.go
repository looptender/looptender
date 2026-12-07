package sharedpaths

import (
	"context"
	"encoding/json"
	"time"
)

func PrepareOperation(ctx context.Context, mode string, raw []byte, started time.Time) []byte {
	return prepareOperation(ctx, mode, raw, started, time.Now, platformOperation)
}

type operationResult map[string]any
type operationRunner func(context.Context, Request, map[string]any, budget) (operationResult, string)

func refusal(code string) []byte {
	raw, _ := json.Marshal(operationResult{"version": 1, "outcome": "unavailable", "code": code})
	return raw
}

func prepareOperation(ctx context.Context, mode string, raw []byte, started time.Time, now func() time.Time, run operationRunner) []byte {
	r, err := ParseRequest(mode, raw)
	if err != nil {
		return refusal("invalid_request")
	}
	b := budget{end: started.Add(time.Duration(r.BudgetMS) * time.Millisecond), now: now}
	if ctx.Err() != nil {
		return refusal("cancelled")
	}
	if b.check() != nil {
		return refusal("deadline")
	}
	value, _ := parseBindingValue(raw)
	result, code := run(ctx, r, value.(map[string]any), b)
	if code == "cleanup_unknown" {
		return refusal(code)
	}
	if ctx.Err() != nil {
		return refusal("cancelled")
	}
	if b.check() != nil {
		return refusal("deadline")
	}
	if code != "" {
		return refusal(code)
	}
	if result == nil {
		return refusal("internal_unknown")
	}
	if mode == "collect" {
		finish := now()
		if started.UnixMilli() < 0 || finish.UnixMilli() < started.UnixMilli() || finish.UnixMilli() > 9007199254740991 || finish.Sub(started) < 0 || finish.Sub(started) > time.Duration(r.BudgetMS)*time.Millisecond {
			return refusal("deadline")
		}
		result["interval"] = map[string]any{"startedUnixMs": started.UnixMilli(), "finishedUnixMs": finish.UnixMilli(), "elapsedMs": finish.Sub(started) / time.Millisecond}
	}
	out, err := json.Marshal(result)
	cap := 1024
	if mode == "collect" {
		cap = 128 << 10
	}
	if err != nil {
		return refusal("internal_unknown")
	}
	if len(out) > cap {
		return refusal("resource_limit")
	}
	if ctx.Err() != nil {
		return refusal("cancelled")
	}
	if b.check() != nil {
		return refusal("deadline")
	}
	return out
}

func descriptorToken(r Request, value map[string]any, sources string, roots []string) (string, []any, []any, error) {
	repositories := make([]any, len(roots))
	selection := make([]any, len(roots))
	for i, root := range roots {
		repositories[i] = map[string]any{"index": uint64(i + 1), "root": root}
		selection[i] = uint64(i + 1)
	}
	token, err := bindingDigest(map[string]any{"version": uint64(1), "record": value["record"], "executable": r.Executable, "host": r.Host, "config": r.Record.ConfigPath, "sources": sources, "repositories": repositories, "selection": selection})
	return token, repositories, selection, err
}
