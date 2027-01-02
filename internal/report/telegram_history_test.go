package report

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/telegram"
)

func TestTelegramAcceptedSendIsNotRetriedWhenHistoryFails(t *testing.T) {
	origDir := telegramStateDir
	tgDir := t.TempDir()
	telegramStateDir = func() (string, error) { return tgDir, nil }
	t.Cleanup(func() { telegramStateDir = origDir })
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":9,"date":1795000000}}`))
	}))
	defer srv.Close()
	t.Setenv(telegram.APIURLEnv, srv.URL)
	t.Setenv(telegram.TokenEnv, "123456789:EXAMPLE_REPORT_TOKEN_SECRET")
	t.Setenv(telegram.ChatIDEnv, "7001")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, DeliveryFile), []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep, err := NewRecorded(config.Report{Format: "telegram", Scheme: "telegram-bot", URLEnv: telegram.APIURLEnv, SecretEnv: telegram.TokenEnv, Events: []string{"complete"}, Timeout: config.Duration{Duration: 2 * time.Second}}, dir)
	if err != nil {
		t.Fatal(err)
	}
	err = rep.Report(context.Background(), Event{Type: "complete", Loop: "example-loop"})
	if !errors.Is(err, ErrNoRetry) || !errors.Is(err, ErrDeliveryHistory) || calls != 1 {
		t.Fatalf("accepted send can be replayed: %v calls=%d", err, calls)
	}
}
