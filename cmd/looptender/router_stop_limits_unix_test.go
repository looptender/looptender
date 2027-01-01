//go:build darwin || linux

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

func serviceStopLimits(t *testing.T, upstream string) (limits map[string]time.Duration, args []string) {
	t.Helper()
	limits = map[string]time.Duration{}
	for platform, pattern := range map[string]string{
		"darwin": `<key>ExitTimeOut</key><integer>(\d+)</integer>`,
		"linux":  `(?m)^TimeoutStopSec=(\d+)s$`,
	} {
		h, dir, _, _, _ := makeFakeRouterServiceHost(t, platform)
		rec, err := newRouterServiceRecord(h, dir, "", 0, upstream, false)
		if err != nil {
			t.Fatal(err)
		}
		_, args = routerServiceArgs(rec)
		_, front, err := routerServiceDefinitions(h, rec)
		if err != nil {
			t.Fatal(err)
		}
		m := regexp.MustCompile(pattern).FindSubmatch(front)
		if m == nil {
			t.Errorf("%s: the front's service names no stop limit", platform)
			continue
		}
		n, _ := strconv.Atoi(string(m[1]))
		limits[platform] = time.Duration(n) * time.Second
	}
	return limits, args
}

func TestTheFrontEndsByItselfBeforeItsServiceManagerKillsIt(t *testing.T) {
	arrived := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "data: first\n\n")
		w.(http.Flusher).Flush()
		close(arrived)
		<-r.Context().Done()
	}))
	defer provider.Close()
	limits, args := serviceStopLimits(t, provider.URL)

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	out, done := &lockedBuffer{}, make(chan int, 1)
	go func() {
		done <- routerFrontCommand(env{ctx: ctx, stdout: out, stderr: out}, args[3:])
	}()
	listening := regexp.MustCompile(`front: listening on (http://127\.0\.0\.1:\d+)`)
	for end := time.Now().Add(10 * time.Second); !listening.MatchString(out.String()); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the front did not start: %s", out.String())
		}
	}
	resp, err := http.Post(listening.FindStringSubmatch(out.String())[1]+"/v1/messages", "application/json", strings.NewReader(`{"model":"model-large"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-arrived

	start := time.Now()
	stop()
	var code int
	select {
	case code = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the front did not end")
	}
	took := time.Since(start)
	for platform, limit := range limits {
		if took >= limit {
			t.Errorf("%s: the front took %v to end, and is killed after %v", platform, took, limit)
		}
	}
	if code != exitOK || !strings.Contains(out.String(), "waited for 0 open requests, cut 1") {
		t.Errorf("exit %d: %s", code, out.String())
	}
}
