//go:build !darwin

package sharedpaths

import "context"

func platformOperation(context.Context, Request, map[string]any, budget) (operationResult, string) {
	return nil, "unsupported_platform"
}
