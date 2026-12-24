package ciwait

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/textproto"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/netretry"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	unstatedLimitWait = time.Minute
	longestLimitWait  = 24 * time.Hour
)

var errTimedOut = errors.New("ci-wait: timed out")

type GH func(ctx context.Context, args ...string) ([]byte, error)

func ExecGH(path string) GH {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_PAGER=cat", "GH_FORCE_TTY=", "CLICOLOR_FORCE=0")
		winbatch.Quote(cmd)
		return cmd.Output()
	}
}

type response struct {
	status int
	header textproto.MIMEHeader
	body   []byte
}

func parseResponse(out []byte) (response, bool) {
	reader := bufio.NewReader(bytes.NewReader(out))
	text := textproto.NewReader(reader)
	line, err := text.ReadLine()
	if err != nil {
		return response{}, false
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || !strings.HasPrefix(fields[0], "HTTP/") {
		return response{}, false
	}
	status, err := strconv.Atoi(fields[1])
	if err != nil {
		return response{}, false
	}
	header, err := text.ReadMIMEHeader()
	if err != nil {
		return response{}, false
	}
	body, err := io.ReadAll(reader)
	return response{status: status, header: header, body: body}, err == nil
}

func (r response) limitWait(now time.Time) (time.Duration, bool) {
	if r.status != http.StatusForbidden && r.status != http.StatusTooManyRequests {
		return 0, false
	}
	if sent, err := http.ParseTime(r.header.Get("Date")); err == nil {
		now = sent
	}
	wait, limited := retryAfter(r.header.Get("Retry-After"), now)
	if strings.TrimSpace(r.header.Get("X-RateLimit-Remaining")) == "0" {
		limited = true
		reset, err := strconv.ParseInt(strings.TrimSpace(r.header.Get("X-RateLimit-Reset")), 10, 64)
		if err == nil {
			wait = max(wait, time.Unix(reset, 0).Sub(now)+time.Second)
		} else {
			wait = max(wait, unstatedLimitWait)
		}
	}
	if !limited && r.status == http.StatusTooManyRequests {
		wait, limited = unstatedLimitWait, true
	}
	return min(max(wait, 0), longestLimitWait), limited
}

func retryAfter(value string, now time.Time) (time.Duration, bool) {
	if seconds, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && seconds >= 0 {
		return time.Duration(min(seconds, int64(longestLimitWait/time.Second))) * time.Second, true
	}
	if at, err := http.ParseTime(value); err == nil {
		return at.Sub(now), true
	}
	return 0, false
}

type waiter struct {
	gh       GH
	o        Options
	host     string
	deadline time.Time
	rep      *Report
}

func (w *waiter) get(ctx context.Context, path string) ([]byte, error) {
	args := []string{"api", "-i"}
	if w.host != "" {
		args = append(args, "--hostname", w.host)
	}
	args = append(args, path)
	for {
		var body []byte
		var wait time.Duration
		limited := false
		err := netretry.Do(ctx, w.o.Net, func() error {
			out, err := w.gh(ctx, args...)
			resp, ok := parseResponse(out)
			if !ok {
				if err == nil {
					err = errors.New("unexpected gh api output")
				}
				return err
			}
			if wait, limited = resp.limitWait(w.o.Now()); limited {
				return nil
			}
			if resp.status < 200 || resp.status > 299 {
				return fmt.Errorf("HTTP %d", resp.status)
			}
			body = resp.body
			return err
		})
		if err != nil || !limited {
			return body, err
		}
		if err := w.waitForLimit(ctx, wait); err != nil {
			return nil, err
		}
	}
}

func (w *waiter) waitForLimit(ctx context.Context, wait time.Duration) error {
	wait = max(wait, w.o.Interval)
	now := w.o.Now()
	until := now.Add(wait).UTC().Truncate(time.Second)
	remaining := w.deadline.Sub(now)
	w.rep.RateLimitedUntil = &until
	message := "GitHub's API rate limit was reached; waiting until " + until.Format(time.RFC3339)
	if wait >= remaining {
		w.o.Log(message + ", which is past this command's timeout")
		if remaining > 0 {
			w.o.Sleep(ctx, remaining)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errTimedOut
	}
	w.o.Log(message)
	w.o.Sleep(ctx, wait)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	w.rep.RateLimitedUntil = nil
	return nil
}
