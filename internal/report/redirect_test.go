package report

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestNoReportFollowsARedirect(t *testing.T) {
	for _, format := range []string{"standard", "text"} {
		for _, event := range []string{"handoff", "await_user", "error", "stop"} {
			for _, status := range []int{301, 302, 303, 307, 308} {
				var calls, redirected atomic.Int32
				target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.Header().Set("Location", target.URL)
					w.WriteHeader(status)
				}))
				t.Setenv("KG_TEST_URL", srv.URL)
				t.Setenv("KG_TEST_SECRET", secret)
				c := cfg("")
				c.Events = []string{"all"}
				c.Format = format
				if format == "text" {
					c.Scheme = "bearer"
				}
				w, err := New(c)
				if err != nil {
					t.Fatal(err)
				}
				var last Delivery
				err = w.report(context.Background(), Event{Type: event, Loop: "example-loop", Text: "example"}, func(d Delivery) { last = d })
				srv.Close()
				target.Close()
				if err == nil || calls.Load() != 1 || redirected.Load() != 0 {
					t.Fatalf("%s %s %d: err=%v calls=%d redirected=%d", format, event, status, err, calls.Load(), redirected.Load())
				}
				if last.Outcome != "http_rejected" || len(last.Attempts) != 1 || last.Attempts[0].HTTPStatus != status {
					t.Fatalf("%s %s %d: delivery %+v", format, event, status, last)
				}
			}
		}
	}
}
