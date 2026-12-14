//go:build !unix

package config

import (
	"os"

	"github.com/looptender/looptender/internal/billing"
)

func routerFrontFor(os.FileInfo, string) billing.RouterFront { return billing.NotRouterFront }
