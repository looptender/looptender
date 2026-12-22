package runner

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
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

const deviceKeychainQuery = `ObjC.import("Security");
const query = $.NSMutableDictionary.dictionary;
query.setObjectForKey($("genp"), $("class"));
query.setObjectForKey($("looptender-example-missing"), $("svce"));
query.setObjectForKey($(DATA_PROTECTION), $("nleg"));
String($.SecItemCopyMatching(query, null));`

func keychainCase(t *testing.T, b *deviceBench) {
	t.Helper()
	without := func(rules, part string) string {
		out := strings.Replace(rules, part, "", 1)
		if out == rules {
			t.Fatalf("the profile has no %s", part)
		}
		return out
	}
	blocked := without(b.profile(), ` (literal "/usr/bin/osascript")`)
	open := without(blocked, keychainDenied)
	const notFound = "-25300"
	for _, dataProtection := range []string{"false", "true"} {
		ask := func(rules string) string {
			script := strings.Replace(deviceKeychainQuery, "DATA_PROTECTION", dataProtection, 1)
			out, err := exec.Command("/usr/bin/sandbox-exec", "-p", rules, "/usr/bin/osascript", "-l", "JavaScript", "-e", script).CombinedOutput()
			if err != nil {
				t.Fatalf("the keychain question did not run: %v %s", err, out)
			}
			return strings.TrimSpace(string(out))
		}
		if got := ask(open); got != notFound {
			t.Fatalf("data protection %s: without the rule the keychain answered %s", dataProtection, got)
		}
		if got := ask(blocked); got != "-50" && got != "-25291" {
			t.Errorf("data protection %s: with the rule the keychain answered %s", dataProtection, got)
		}
	}
}

func outsideTheCheckCase(t *testing.T, b *deviceBench, d deviceClaude, total float64) {
	t.Helper()
	version, err := d.version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	path := recordedVersions(t)
	before := claudeSpec.SessionTotalVersions
	t.Cleanup(func() { claudeSpec.SessionTotalVersions = before })
	claudeSpec.SessionTotalVersions = slices.DeleteFunc(slices.Clone(before), func(v string) bool { return v == version })
	turn := func(name string, want float64, basis, counted string) {
		t.Helper()
		h := d.headless(deviceModel)
		if err := runDeviceTurn(context.Background(), h, 0.30); err != nil {
			t.Fatal(err)
		}
		if why := (deviceTurn{Headless: h}).costs(want, basis, counted); why != "" {
			t.Errorf("%s: %s", name, why)
		}
	}
	turn("a version not on the list", total, decide.PriceGuessed, decide.CountedVersionNotChecked)
	sum, err := fileSHA256(b.program)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.RecordClaudeVersion(path, config.ClaudeVersion{Version: version, SHA256: sum, At: time.Now(), Looptender: "example", Revision: config.ClaudeCheckRevision, Passed: true}); err != nil {
		t.Fatal(err)
	}
	h := d.headless(deviceModel)
	h.set.CLI = b.program
	if got := h.deviceRecord(version); got != devicePassed {
		t.Errorf("a recorded pass of this program reads %q", got)
	}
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
	keychainCase(t, b)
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
	b, d := deviceSetup(t)
	if err := b.unpricedModel(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	outsideTheCheckCase(t, b, d, 0.84)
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
