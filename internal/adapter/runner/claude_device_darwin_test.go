package runner

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const deviceClaudeEnv = "LOOPTENDER_DEVICE_CLAUDE"

func deviceSetup(t *testing.T) (*deviceBench, deviceClaude) {
	t.Helper()
	if os.Getenv(deviceClaudeEnv) == "" {
		t.Skip("set " + deviceClaudeEnv + " to the path of a real claude to run this check")
	}
	return benchFor(t, os.Getenv(deviceClaudeEnv))
}

func benchFor(t *testing.T, program string) (*deviceBench, deviceClaude) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := newDeviceBench(context.Background(), program, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.close)
	d, err := b.claude(b.helperSettings())
	if err != nil {
		t.Fatal(err)
	}
	return b, d
}

func sandboxCase(t *testing.T, b *deviceBench, d deviceClaude) {
	t.Helper()
	if err := b.sandboxRefuses(context.Background(), d.profile); err != nil {
		t.Fatal(err)
	}
	other, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	for _, addr := range []string{"192.0.2.1:443", "192.0.2.1:" + b.port(), other.Addr().String()} {
		if got := deviceConnect(context.Background(), d.profile, addr); got != sandboxRefusal {
			t.Errorf("%s: %q", addr, got)
		}
	}
}

func TestDeviceSandboxRefusesEverythingButTheEndpoint(t *testing.T) {
	b, d := deviceSetup(t)
	sandboxCase(t, b, d)
}

func TestDeviceEachTurnOfAResumedSessionHasItsOwnCostAndCap(t *testing.T) {
	b, d := deviceSetup(t)
	version, err := d.version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(b.resumedSession(context.Background(), d), b.capStopsATurn(context.Background(), d)); err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(d.state, func(p string, f os.DirEntry, err error) error {
		if err != nil || f.IsDir() {
			return err
		}
		body, err := os.ReadFile(p)
		if strings.Contains(string(body), deviceKey) {
			t.Errorf("the key is in %s", filepath.Base(p))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if !t.Failed() && !slices.Contains(claudeSpec.SessionTotalVersions, version) {
		t.Logf("claude %s reports a running total; it may be added to claudeSessionTotalVersions", version)
	}
}

func TestDeviceAModelWithoutAKnownPriceStillReportsAnAmount(t *testing.T) {
	b, _ := deviceSetup(t)
	if err := b.unpricedModel(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceWhatClaudeReportsForEachFailure(t *testing.T) {
	for _, c := range []struct {
		name   string
		answer deviceAnswer
		status int
		class  decide.ErrorClass
	}{
		{"402", deviceError(402, "billing_error"), 402, decide.ErrUnknown},
		{"401", deviceError(401, "authentication_error"), 401, decide.ErrAuth},
		{"403", deviceError(403, "permission_error"), 403, decide.ErrRestricted},
		{"429", deviceError(429, "rate_limit_error"), 429, decide.ErrRateLimit},
		{"529", deviceError(529, "overloaded_error"), 529, decide.ErrOverloaded},
		{"refusal", deviceAnswer{stop: "refusal", input: 100000, output: 10}, 0, decide.ErrRefused},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b, d := deviceSetup(t)
			b.set(c.answer)
			start := time.Now()
			h, err := d.send(context.Background(), deviceModel, 0)
			if err != nil {
				t.Fatal(err)
			}
			obs, err := h.Observe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			status := 0
			if obs.Evidence.HTTPStatus != nil {
				status = *obs.Evidence.HTTPStatus
			}
			if obs.State != decide.Error || obs.ErrorClass != c.class || status != c.status {
				t.Errorf("state %s class %s status %d", obs.State, obs.ErrorClass, status)
			}
			cost, ok := deviceTurn{Headless: h}.ownCost()
			if !ok {
				t.Error("no cost")
			}
			t.Logf("%d requests in %v, cost %v", len(b.seen()), time.Since(start).Round(time.Second), cost)
		})
	}
}
