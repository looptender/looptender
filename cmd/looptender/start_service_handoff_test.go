package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestStartHandsOffToServiceOnlyFromABBThreadOrAStudioLaunch(t *testing.T) {
	env := func(vars map[string]string) func(string) string {
		return func(k string) string { return vars[k] }
	}
	plain, asked := context.Background(), withStudioCoordinatorLaunch(context.Background())
	for _, tc := range []struct {
		name string
		ctx  context.Context
		vars map[string]string
		want bool
	}{
		{"terminal", plain, nil, false},
		{"bb thread", plain, map[string]string{"BB_THREAD_ID": "thr_example"}, true},
		{"studio launch", asked, nil, true},
		{"studio launch inside the launched child", asked, map[string]string{backgroundLaunchEnv: "child"}, false},
		{"bb thread inside the launched child", plain, map[string]string{"BB_THREAD_ID": "thr_example", backgroundLaunchEnv: "child"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := startHandsOffToService(tc.ctx, env(tc.vars)); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStartViaServiceFromStudioNeverFallsBackToASecondStart(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("service managers are launchd and systemd")
	}
	bin := t.TempDir()
	refuses := filepath.Join(bin, "manager")
	if err := os.WriteFile(refuses, []byte("#!/bin/sh\necho 'timed out after dispatch' >&2\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	oldLook, oldDetached := launchLookPath, startDetached
	t.Cleanup(func() { launchLookPath, startDetached = oldLook, oldDetached })
	for _, tc := range []struct {
		name     string
		studio   bool
		look     func(string) (string, error)
		fallback int
		code     int
	}{
		{"studio, no service manager", true, func(string) (string, error) { return "", errors.New("not found") }, 0, exitFailed},
		{"studio, ambiguous dispatch", true, func(string) (string, error) { return refuses, nil }, 0, exitFailed},
		{"bb thread, ambiguous dispatch keeps its fallback", false, func(string) (string, error) { return refuses, nil }, 1, exitOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			if tc.studio {
				ctx = withStudioCoordinatorLaunch(ctx)
			} else {
				t.Setenv("BB_THREAD_ID", "thr_example")
			}
			calls := 0
			launchLookPath = tc.look
			startDetached = func(env, string, string, bool) int { calls++; return exitOK }
			cfg := &config.Config{Loop: config.Loop{Name: "example-loop", StateDir: t.TempDir()}}
			var out, errOut bytes.Buffer
			code := startViaService(env{ctx, &out, &errOut}, filepath.Join(bin, "looptender"), filepath.Join(t.TempDir(), "looptender.yaml"), cfg, false)
			if code != tc.code || calls != tc.fallback {
				t.Fatalf("code %d calls %d: %s", code, calls, errOut.String())
			}
		})
	}
}
