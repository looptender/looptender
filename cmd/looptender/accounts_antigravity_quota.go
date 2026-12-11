package main

import "github.com/looptender/looptender/internal/accounts"

var (
	errAntigravityQuotaOutputLimit = accounts.ErrAntigravityUsageOutputLimit
	errAntigravityUnverifiedCLI    = accounts.ErrAntigravityUnverifiedCLI
	accountAntigravityQuotaRead    = accounts.ReadAntigravityUsage
	accountAntigravityQuotaParse   = accounts.ParseAntigravityUsage
	accountAntigravityPreflights   = accounts.AntigravityPreflights
)
