package main

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/telegram"
)

func TestOnlyALastingOutageReachesStudioAndTheMenuAndItIsNotCalledBroken(t *testing.T) {
	now := time.Now()
	outage := telegram.NoticeState{State: telegram.NoticesUnreachable, Since: now.Add(-time.Minute), At: now}
	if n := telegramHostNotices(outage, now); len(n) != 0 {
		t.Fatalf("an outage that just began = %+v", n)
	}
	outage.Since = now.Add(-time.Hour)
	n := telegramHostNotices(outage, now)
	if len(n) != 1 || n[0].Kind != noticeHost || n[0].Severity != sevNormal || !strings.Contains(n[0].Text, "not refused") {
		t.Fatalf("a lasting outage = %+v", n)
	}
	refused := telegram.NoticeState{State: telegram.NoticesTokenRefused, Since: now, At: now, HTTPStatus: 401, ErrorCode: 401}
	if n := telegramHostNotices(refused, now); len(n) != 1 || n[0].Severity != sevHigh {
		t.Fatalf("a refused token = %+v", n)
	}
}
