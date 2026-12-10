package login

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
		if err != nil || got != acct {
			t.Fatalf("account = %q, %v", got, err)
		}
	})
	t.Run("default directory reads the home file", func(t *testing.T) {
		home := t.TempDir()
		write(t, home, accountJSON)
		got, err := read(t, "", home)
		if err != nil || got != acct {
			t.Fatalf("account = %q, %v", got, err)
		}
	})
	t.Run("large file beyond the credential cap", func(t *testing.T) {
		dir := t.TempDir()
		pad := strings.Repeat("x", maxCredentialBytes*4)
		write(t, dir, fmt.Sprintf(`{"pad":%q,"oauthAccount":{"accountUuid":%q}}`, pad, acct))
		got, err := read(t, dir, "")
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
