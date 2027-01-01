//go:build unix

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/pointer"
)

const maxManagedSettings = 1 << 20

func routerManagedRefusal() string {
	for _, main := range accounts.ClaudeManagedSettings() {
		extra, _ := filepath.Glob(filepath.Join(filepath.Dir(main), "managed-settings.d", "*.json"))
		for _, path := range append([]string{main}, extra...) {
			if name := managedPointerName(path); name != "" {
				return "this computer's managed Claude Code settings in " + path + " set " + name + ", which wins over the settings looptender writes, so sessions could not use the router. Whoever manages those settings has to remove it first"
			}
		}
	}
	return ""
}

func managedPointerName(path string) string {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxManagedSettings))
	var settings struct {
		Env map[string]json.RawMessage `json:"env"`
	}
	if err != nil || json.Unmarshal(raw, &settings) != nil {
		return ""
	}
	for _, name := range []string{pointer.KeyTrust, pointer.KeyBaseURL, pointer.KeyHeaders} {
		if _, ok := settings.Env[name]; ok {
			return name
		}
	}
	return ""
}

func routerTrustReplaced(where, settings string) string {
	if !slices.Contains(accounts.EnvironmentNames(routerSwitchingEnviron()), pointer.KeyTrust) {
		return ""
	}
	return pointer.KeyTrust + " is set " + where + ". For Claude Code sessions that read " + settings + ", the router's certificate takes its place while switching is on, so they do not trust the certificates it names."
}
