package telegram

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func sendTo(t *testing.T, url string, hc *http.Client, timeout time.Duration) error {
	t.Helper()
	c, err := NewClient(ClientConfig{Token: "123456:example-token", BaseURL: url, HTTPClient: hc})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	_, err = c.SendMessage(ctx, SendMessageRequest{ChatID: 42, Text: "example"})
	if err == nil {
		t.Fatal("the send succeeded")
	}
	if strings.Contains(err.Error(), "example-token") {
		t.Fatalf("the error carries the token: %v", err)
	}
	return err
}

func TestOnlyACertainFailureCountsAsNotDelivered(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	for name, tc := range map[string]struct {
		h    http.HandlerFunc
		want bool
	}{
		"rejected":            {answer(400, `{"ok":false,"error_code":400}`), true},
		"blocked":             {answer(403, `{"ok":false,"error_code":403}`), true},
		"too many requests":   {answer(429, `{"ok":false,"error_code":429,"parameters":{"retry_after":5}}`), true},
		"rejected with a 200": {answer(200, `{"ok":false,"error_code":400}`), true},
		"request timeout":     {answer(408, ``), false},
		"server error":        {answer(502, `bad gateway`), false},
		"unreadable success":  {answer(200, `{`), false},
		"dropped connection":  {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(tc.h)
			defer srv.Close()
			if err := sendTo(t, srv.URL, nil, 5*time.Second); NotDelivered(err) != tc.want {
				t.Fatalf("NotDelivered(%v) = %t", err, !tc.want)
			}
		})
	}
}

func TestAConnectionThatWasNeverMadeCountsAsNotDelivered(t *testing.T) {
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	if err := sendTo(t, closed.URL, nil, 5*time.Second); !NotDelivered(err) || !errors.Is(err, ErrTransport) {
		t.Fatalf("refused = %v", err)
	}
	untrusted := httptest.NewTLSServer(http.NotFoundHandler())
	defer untrusted.Close()
	if err := sendTo(t, untrusted.URL, nil, 5*time.Second); !NotDelivered(err) {
		t.Fatalf("an untrusted certificate = %v", err)
	}
}

func TestARequestWithNoAnswerIsNotACertainFailure(t *testing.T) {
	for name, h2 := range map[string]bool{"HTTP/1.1": false, "HTTP/2": true} {
		t.Run(name, func(t *testing.T) {
			got := make(chan string, 1)
			release := make(chan struct{})
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got <- r.Proto
				<-release
			}))
			srv.EnableHTTP2 = h2
			srv.StartTLS()
			defer srv.Close()
			defer close(release)
			err := sendTo(t, srv.URL, srv.Client(), 500*time.Millisecond)
			if proto := <-got; h2 != (proto == "HTTP/2.0") {
				t.Fatalf("protocol = %s", proto)
			}
			if NotDelivered(err) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("timeout = %v", err)
			}
		})
	}
}

type silentTransport struct{}

func (silentTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("example")
}

func TestATransportThatReportsNoConnectionIsNotACertainFailure(t *testing.T) {
	if err := sendTo(t, "https://api.example.com", &http.Client{Transport: silentTransport{}}, time.Second); NotDelivered(err) {
		t.Fatalf("got %v", err)
	}
}
