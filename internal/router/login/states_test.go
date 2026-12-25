package login

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestKeychainErrorClassification(t *testing.T) {
	cases := []struct {
		code     int
		timedOut bool
		want     error
		state    string
	}{
		{code: 44, want: ErrNotFound, state: StateMissing},
		{code: 36, want: ErrLocked, state: StateLocked},
		{code: 51, want: ErrDenied, state: StateDenied},
		{code: 128, want: ErrDenied, state: StateDenied},
		{code: -1, timedOut: true, want: ErrPrompt, state: StatePrompt},
		{code: 44, timedOut: true, want: ErrPrompt, state: StatePrompt},
		{code: 1, want: ErrUnavailable, state: StateUnavailable},
		{code: -1, want: ErrUnavailable, state: StateUnavailable},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("exit %d timeout %v", c.code, c.timedOut), func(t *testing.T) {
			got := keychainError(c.code, c.timedOut)
			if !errors.Is(got, c.want) {
				t.Fatalf("keychainError(%d, %v) = %v, want %v", c.code, c.timedOut, got, c.want)
			}
			if s := StateOf(got); s != c.state {
				t.Fatalf("StateOf = %q, want %q", s, c.state)
			}
		})
	}
}

func TestClaudeKeychainStates(t *testing.T) {
	now := time.Unix(1_900_000_000, 0)
	const tok = "fictional-state-token"
	valid := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d}}`, tok, now.Add(time.Hour).UnixMilli())
	expired := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d}}`, tok, now.Add(-time.Minute).UnixMilli())
	const acct = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

	cases := []struct {
		name  string
		raw   string
		err   error
		want  error
		state string
	}{
		{name: "readable", raw: valid, state: StateReadable},
		{name: "missing item", err: ErrNotFound, want: ErrNotFound, state: StateMissing},
		{name: "locked keychain", err: ErrLocked, want: ErrLocked, state: StateLocked},
		{name: "prompt not answered", err: ErrPrompt, want: ErrPrompt, state: StatePrompt},
		{name: "access denied", err: ErrDenied, want: ErrDenied, state: StateDenied},
		{name: "expired login", raw: expired, want: ErrExpired, state: StateExpired},
		{name: "unclassified failure", err: errors.New("exit 7"), want: ErrUnavailable, state: StateUnavailable},
		{name: "malformed item", raw: "not json " + tok, want: ErrInvalid, state: StateInvalid},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			r := New(Config{
				OS:  "darwin",
				Now: func() time.Time { return now },
				Keychain: func(context.Context, string) ([]byte, error) {
					calls++
					if c.err != nil {
						return nil, c.err
					}
					return []byte(c.raw), nil
				},
				Subscriptions: []Subscription{{ID: "spare", Provider: ProviderClaude, Account: acct}},
			})
			_, err := r.Login(context.Background(), "spare")
			if c.want == nil && err != nil {
				t.Fatalf("Login() error = %v", err)
			}
			if c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("Login() error = %v, want %v", err, c.want)
			}
			assertNoSecretLeak(t, err, tok, acct)
			st, ok := r.States()["spare"]
			if !ok || st.State != c.state || !st.At.Equal(now) {
				t.Fatalf("States()[spare] = %+v, %v; want %q", st, ok, c.state)
			}
			if calls != 1 {
				t.Fatalf("keychain read %d times, want 1", calls)
			}
		})
	}
}

func TestClaudeAccountRead(t *testing.T) {
	now := time.Unix(1_900_000_000, 0)
	const tok = "fictional-account-token"
	const acct = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	item := []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"expiresAt":%d}}`, tok, now.Add(time.Hour).UnixMilli()))
	keychain := func(context.Context, string) ([]byte, error) { return item, nil }
	accountJSON := fmt.Sprintf(`{"projects":{"/example":{"history":[]}},"oauthAccount":{"accountUuid":%q,"emailAddress":"someone@example.com"}}`, acct)

	write := func(t *testing.T, dir, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, claudeAccountFile), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(t *testing.T, dir, home string) (string, error) {
		t.Helper()
		r := New(Config{OS: "darwin", Now: func() time.Time { return now }, Keychain: keychain, Home: home, ReadAccount: true,
			Subscriptions: []Subscription{{ID: "spare", Provider: ProviderClaude, Dir: dir}}})
		got, err := r.Login(context.Background(), "spare")
		if err != nil {
			if s := r.States()["spare"].State; s != StateNoAccount {
				t.Fatalf("state = %q, want %q", s, StateNoAccount)
			}
		}
		assertNoSecretLeak(t, err, tok, acct, "someone@example.com")
		return got.Account, err
	}

	t.Run("explicit directory", func(t *testing.T) {
		dir := t.TempDir()
		write(t, dir, accountJSON)
		got, err := read(t, dir, "")
		refusedOnWindows(t, err, ErrNoAccount)
		if err != nil || got != acct {
			t.Fatalf("account = %q, %v", got, err)
		}
	})
	t.Run("default directory reads the home file", func(t *testing.T) {
		home := t.TempDir()
		write(t, home, accountJSON)
		got, err := read(t, "", home)
		refusedOnWindows(t, err, ErrNoAccount)
		if err != nil || got != acct {
			t.Fatalf("account = %q, %v", got, err)
		}
	})
	t.Run("large file beyond the credential cap", func(t *testing.T) {
		dir := t.TempDir()
		pad := strings.Repeat("x", maxCredentialBytes*4)
		write(t, dir, fmt.Sprintf(`{"pad":%q,"oauthAccount":{"accountUuid":%q}}`, pad, acct))
		got, err := read(t, dir, "")
		refusedOnWindows(t, err, ErrNoAccount)
		if err != nil || got != acct {
			t.Fatalf("account = %q, %v", got, err)
		}
	})
	for name, body := range map[string]string{
		"no file":          "",
		"no oauth account": `{"projects":{}}`,
		"empty account":    `{"oauthAccount":{"accountUuid":""}}`,
		"not json":         "{" + acct,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if body != "" {
				write(t, dir, body)
			}
			if _, err := read(t, dir, ""); !errors.Is(err, ErrNoAccount) {
				t.Fatalf("error = %v, want ErrNoAccount", err)
			}
		})
	}
	t.Run("no home for the default directory", func(t *testing.T) {
		if _, err := read(t, "", ""); !errors.Is(err, ErrNoAccount) {
			t.Fatalf("error = %v, want ErrNoAccount", err)
		}
	})
}

func TestFailedReadsAreHeld(t *testing.T) {
	start := time.Unix(1_900_000_000, 0)
	cases := []struct {
		name   string
		err    error
		person bool
	}{
		{name: "denied", err: ErrDenied, person: true},
		{name: "prompt", err: ErrPrompt, person: true},
		{name: "locked", err: ErrLocked},
		{name: "missing", err: ErrNotFound},
		{name: "unavailable", err: errors.New("exit 9")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			now := start
			reads := 0
			fail := true
			r := New(Config{OS: "darwin", Now: func() time.Time { return now }, Backoff: time.Minute,
				Keychain: func(context.Context, string) ([]byte, error) {
					reads++
					if fail {
						return nil, c.err
					}
					return []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"fictional","expiresAt":%d}}`, now.Add(time.Hour).UnixMilli())), nil
				},
				Subscriptions: []Subscription{{ID: "spare", Provider: ProviderClaude, Account: "x"}}})
			ctx := context.Background()
			for i := 0; i < 5; i++ {
				if _, err := r.Login(ctx, "spare"); err == nil {
					t.Fatal("a held subscription returned a login")
				}
			}
			if reads != 1 {
				t.Fatalf("reads = %d after five asks, want 1", reads)
			}
			st := r.States()["spare"]
			if st.Person != c.person || (!c.person && !st.Until.Equal(start.Add(time.Minute))) {
				t.Fatalf("state = %+v", st)
			}
			fail = false
			now = start.Add(2 * time.Minute)
			_, err := r.Login(ctx, "spare")
			if c.person {
				if err == nil || reads != 1 {
					t.Fatalf("a hold for a person ended by itself: reads=%d err=%v", reads, err)
				}
				if n := r.Retry("spare"); n != 1 {
					t.Fatalf("Retry cleared %d", n)
				}
				_, err = r.Login(ctx, "spare")
			}
			if err != nil || reads != 2 {
				t.Fatalf("after the hold: reads=%d err=%v", reads, err)
			}
			if st := r.States()["spare"]; st.State != StateReadable || st.Person || !st.Until.IsZero() {
				t.Fatalf("state after success = %+v", st)
			}
		})
	}
}

func TestConcurrentReadsAreSingleFlight(t *testing.T) {
	now := time.Unix(1_900_000_000, 0)
	var reads atomic.Int32
	release := make(chan struct{})
	r := New(Config{OS: "darwin", Now: func() time.Time { return now },
		Keychain: func(context.Context, string) ([]byte, error) {
			reads.Add(1)
			<-release
			return nil, ErrDenied
		},
		Subscriptions: []Subscription{{ID: "spare", Provider: ProviderClaude, Account: "x"}}})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.Login(context.Background(), "spare")
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := reads.Load(); n != 1 {
		t.Fatalf("eight concurrent asks read the keychain %d times", n)
	}
}

func TestSetSubscriptionsForgetsChangedEntries(t *testing.T) {
	now := time.Unix(1_900_000_000, 0)
	reads := 0
	r := New(Config{OS: "darwin", Now: func() time.Time { return now },
		Keychain: func(context.Context, string) ([]byte, error) {
			reads++
			return []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"fictional","expiresAt":%d}}`, now.Add(time.Hour).UnixMilli())), nil
		},
		Subscriptions: []Subscription{{ID: "a", Provider: ProviderClaude, Dir: "/example/a", Account: "x"}}})
	ctx := context.Background()
	if _, err := r.Login(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	r.SetSubscriptions([]Subscription{{ID: "a", Provider: ProviderClaude, Dir: "/example/a", Account: "x"}, {ID: "b", Provider: ProviderClaude, Dir: "/example/b", Account: "y"}})
	if _, err := r.Login(ctx, "a"); err != nil || reads != 1 {
		t.Fatalf("unchanged entry read again: reads=%d err=%v", reads, err)
	}
	if _, err := r.Login(ctx, "b"); err != nil || reads != 2 {
		t.Fatalf("new entry: reads=%d err=%v", reads, err)
	}
	r.SetSubscriptions([]Subscription{{ID: "a", Provider: ProviderClaude, Dir: "/example/moved", Account: "x"}})
	if _, ok := r.States()["b"]; ok {
		t.Fatal("a removed entry kept its state")
	}
	if _, err := r.Login(ctx, "b"); !errors.Is(err, ErrUnknownSubscription) {
		t.Fatalf("removed entry: %v", err)
	}
	if _, err := r.Login(ctx, "a"); err != nil || reads != 3 {
		t.Fatalf("changed entry was not read again: reads=%d err=%v", reads, err)
	}
}

func TestUsableReadsNothing(t *testing.T) {
	now := time.Unix(1_900_000_000, 0)
	const acct = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	valid := fmt.Sprintf(`{"claudeAiOauth":{"accessToken":"fictional-usable-token","expiresAt":%d}}`, now.Add(time.Hour).UnixMilli())
	for _, c := range []struct {
		name      string
		err       error
		wantOK    bool
		wantKnown bool
	}{
		{"readable", nil, true, true},
		{"denied", ErrDenied, false, true},
		{"locked", ErrLocked, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			calls := 0
			r := New(Config{
				OS:  "darwin",
				Now: func() time.Time { return now },
				Keychain: func(context.Context, string) ([]byte, error) {
					calls++
					if c.err != nil {
						return nil, c.err
					}
					return []byte(valid), nil
				},
				Subscriptions: []Subscription{{ID: "spare", Provider: ProviderClaude, Account: acct}},
			})
			if ok, known := r.Usable("spare"); ok || known || calls != 0 {
				t.Fatalf("before any read: ok=%v known=%v calls=%d", ok, known, calls)
			}
			_, _ = r.Login(context.Background(), "spare")
			if ok, known := r.Usable("spare"); ok != c.wantOK || known != c.wantKnown || calls != 1 {
				t.Fatalf("after a read: ok=%v known=%v calls=%d", ok, known, calls)
			}
			if ok, known := r.Usable("other"); ok || !known {
				t.Fatalf("an unknown subscription: ok=%v known=%v", ok, known)
			}
		})
	}
}
