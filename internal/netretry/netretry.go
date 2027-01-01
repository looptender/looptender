package netretry

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/winbatch"
)

const ExitNetworkGone = 75

type Options struct {
	MaxWait  time.Duration
	Attempts int
	Online   func(ctx context.Context) bool
	Sleep    func(ctx context.Context, d time.Duration)
	Log      func(msg string)
}

func (o *Options) fill() {
	if o.MaxWait <= 0 {
		o.MaxWait = 2 * time.Hour
	}
	if o.Attempts <= 0 {
		o.Attempts = 6
	}
	if o.Online == nil {
		o.Online = DefaultOnline
	}
	if o.Sleep == nil {
		o.Sleep = func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		}
	}
	if o.Log == nil {
		o.Log = func(string) {}
	}
}

var ErrNetworkGone = errors.New("network did not return in time")

func Do(ctx context.Context, opts Options, fn func() error) error {
	opts.fill()
	deadline := time.Now().Add(opts.MaxWait)
	for run := 1; ; run++ {
		err := fn()
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), err)
		}
		if opts.Online(ctx) {
			return err
		}
		if run >= opts.Attempts {
			opts.Log("giving up after " + itoa(run) + " runs")
			return err
		}
		opts.Log("run " + itoa(run) + " failed and the network is down; waiting to reconnect")
		delay := 5 * time.Second
		for !opts.Online(ctx) {
			if ctx.Err() != nil {
				return errors.Join(ctx.Err(), err)
			}
			if time.Now().After(deadline) {
				return errors.Join(ErrNetworkGone, err)
			}
			opts.Sleep(ctx, delay)
			if delay < time.Minute {
				delay *= 2
			}
		}
		opts.Log("network is back; retrying")
	}
}

func Command(ctx context.Context, opts Options, argv []string) int {
	code := 0
	err := Do(ctx, opts, func() error {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		winbatch.Quote(cmd)
		err := cmd.Run()
		code = exitCode(err)
		if errors.Is(err, winbatch.ErrUnsafe) {
			opts.Log(err.Error())
		}
		return err
	})
	if errors.Is(err, ErrNetworkGone) {
		return ExitNetworkGone
	}
	return code
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return 127
}

func DefaultOnline(ctx context.Context) bool {
	if probe := envvar.NetProbe.Get(); probe != "" {
		return shell(ctx, probe).Run() == nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return defaultOnline(ctx)
}

const DefaultURL = "https://api.github.com/zen"

func defaultOnline(ctx context.Context) bool {
	if probe := envvar.NetProbe.Get(); probe != "" {
		return shell(ctx, probe).Run() == nil
	}
	url := envvar.NetProbeURL.Get()
	if url == "" {
		url = DefaultURL
	}
	return get(ctx, url)
}

type Probe struct {
	URL     string
	Command []string
	Timeout time.Duration
}

func (p Probe) Online(ctx context.Context) bool {
	return p.Check(ctx) == Reached
}

type Finding string

const (
	Reached       Finding = "reached"
	Unreachable   Finding = "unreachable"
	Redirected    Finding = "redirected"
	SignInNeeded  Finding = "sign_in_needed"
	CommandFailed Finding = "command_failed"
	Inconclusive  Finding = "inconclusive"
)

func (p Probe) Check(ctx context.Context) Finding {
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	switch {
	case len(p.Command) > 0:
		cmd := exec.CommandContext(ctx, p.Command[0], p.Command[1:]...)
		cmd.Env = envvar.WithoutSupervisorSession(os.Environ())
		cmd.WaitDelay = 2 * time.Second
		winbatch.Quote(cmd)
		return commandFinding(ctx, cmd.Run())
	case p.URL != "":
		return fetch(ctx, p.URL)
	}
	if probe := envvar.NetProbe.Get(); probe != "" {
		return commandFinding(ctx, shell(ctx, probe).Run())
	}
	url := envvar.NetProbeURL.Get()
	if url == "" {
		url = DefaultURL
	}
	return fetch(ctx, url)
}

const (
	exitNotExecutable = 126
	exitNotFound      = 127
)

func commandFinding(ctx context.Context, err error) Finding {
	if err == nil {
		return Reached
	}
	if ctx.Err() != nil {
		return CommandFailed
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return Inconclusive
	}
	switch exit.ExitCode() {
	case -1, exitNotExecutable, exitNotFound:
		return Inconclusive
	}
	return CommandFailed
}

var client = &http.Client{
	Transport: freshConnections(),
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func freshConnections() http.RoundTripper {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}
	}
	transport := base.Clone()
	transport.DisableKeepAlives = true
	return transport
}

func get(ctx context.Context, url string) bool {
	return fetch(ctx, url) == Reached
}

func fetch(ctx context.Context, url string) Finding {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil || (req.URL.Scheme != "http" && req.URL.Scheme != "https") || req.URL.Host == "" {
		return Inconclusive
	}
	resp, err := client.Do(req)
	if err != nil {
		return Unreachable
	}
	resp.Body.Close()
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return Redirected
	case resp.StatusCode == http.StatusNetworkAuthenticationRequired:
		return SignInNeeded
	}
	return Reached
}

func shell(ctx context.Context, line string) *exec.Cmd {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", line)
	} else {
		cmd = exec.CommandContext(ctx, "/bin/sh", "-c", line)
	}
	cmd.Env = envvar.WithoutSupervisorSession(os.Environ())
	return cmd
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
