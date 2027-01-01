//go:build !unix

package main

import "context"

const routerSwitchingBuilt = false

func routerCommand(e env, _ []string) int {
	e.errf("router: not supported on this system yet")
	return exitFailed
}

func readRouterSummary(_ context.Context, _ string, _ bool) (routerSummary, bool) {
	return routerSummary{}, false
}

func routerServiceAdvice(_, _ string) (string, string) { return "", "" }

func checkRouterPointers(_ context.Context, _ string) pointerCheckResult { return pointerCheckResult{} }

func observeRouterPointers(_ context.Context, _ string) pointerCheckResult {
	return pointerCheckResult{}
}

func plainServiceFront(_ string) (foreignFront, bool) { return foreignFront{}, false }

func superviseRouterPointers(_ env) {}

type pointerCheckResult struct {
	Direct   int
	Silent   []string
	Problems []string
	Foreign  []foreignFront
}

type routerPointerWatch struct{}

func newRouterPointerWatch() *routerPointerWatch { return nil }

func (w *routerPointerWatch) check(_ env) {}

func routerJoinAfterConnect(_, _ string) string { return "" }

func routerSwitchingSummary(_ context.Context, _, _ string) *studioSwitching { return nil }

func routerSwitchingRecorded(_, _ string) *studioSwitching { return nil }

func routerSwitchingPrepare(_ context.Context, _, _ string, _ bool) ([]string, string, string, string) {
	return nil, "refused", "Subscription switching is not supported on this system yet. Nothing was changed.", ""
}

func routerSwitchingApply(_ context.Context, _, _ string, _ bool, _ string) (string, string) {
	return "Subscription switching is not supported on this system yet. Nothing was changed.", "refused"
}

func routerSwitchingAddPrepare(_ context.Context, _, _, _, _, _ string) ([]dockText, string, string, string) {
	return nil, "refused", "Subscription switching is not supported on this system yet. Nothing was changed.", ""
}

func routerSwitchingAddApply(_ context.Context, _, _, _, _, _, _ string) (string, string) {
	return "Subscription switching is not supported on this system yet. Nothing was changed.", "refused"
}

type routerDefaultLoginChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func routerDefaultLoginChoices(_, _ string) []routerDefaultLoginChoice { return nil }

func routerDefaultLoginMarkPrepare(_, _, _ string, _ bool) ([]dockText, *panelResult, string) {
	return nil, &panelResult{Outcome: "refused", Text: "Subscription switching is not supported on this system yet. Nothing was changed."}, ""
}

func routerDefaultLoginMarkApply(_, _, _, _ string, _ bool) (string, string) {
	return "Subscription switching is not supported on this system yet. Nothing was changed.", "refused"
}
