//go:build !darwin && !linux

package main

import (
	"context"

	"github.com/looptender/looptender/internal/control"
)

func saveLocalHold(context.Context, localHoldRequest, func()) error { return control.ErrLocalControl }
