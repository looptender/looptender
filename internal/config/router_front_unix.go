//go:build unix

package config

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/pointer"
)

type routerPointerState struct {
	Entries map[string]struct {
		Path   string `json:"path"`
		Record struct {
			Kind      string `json:"kind"`
			BaseURL   string `json:"baseUrl"`
			Unpointed bool   `json:"unpointed"`
		} `json:"record"`
	} `json:"entries"`
}

func routerFrontFor(settings os.FileInfo, baseURL string) billing.RouterFront {
	dir, err := RouterStateDir()
	if err != nil {
		return billing.RouterStateUnread
	}
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return billing.NotRouterFront
	}
	if _, err := channel.CheckDirectory(dir); err != nil {
		return billing.RouterStateUnread
	}
	f, err := os.Open(filepath.Join(dir, routerPointerStateName))
	if errors.Is(err, os.ErrNotExist) {
		return billing.NotRouterFront
	}
	if err != nil {
		return billing.RouterStateUnread
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, routerPointerStateLimit+1))
	if err != nil || len(raw) > routerPointerStateLimit {
		return billing.RouterStateUnread
	}
	var st routerPointerState
	if json.Unmarshal(raw, &st) != nil {
		return billing.RouterStateUnread
	}
	for _, e := range st.Entries {
		if e.Record.Unpointed || e.Record.Kind == pointer.KindCodex || !sameURL(e.Record.BaseURL, baseURL) {
			continue
		}
		if info, err := os.Stat(e.Path); err == nil && os.SameFile(info, settings) {
			return billing.IsRouterFront
		}
	}
	return billing.NotRouterFront
}

func sameURL(a, b string) bool {
	norm := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }
	return norm(a) != "" && norm(a) == norm(b)
}
