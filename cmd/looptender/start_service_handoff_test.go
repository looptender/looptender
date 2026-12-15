package main

import (
	"context"
	"testing"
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
