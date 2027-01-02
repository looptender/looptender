package sessionpipe

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/winbatch"
)

const (
	WakeNotSent            = "not_sent"
	CodeNoDaemon           = "no_daemon"
	CodeNotListening       = "not_listening"
	CodeListeningUnknown   = "listening_unknown"
	CodeSessionpipeTooOld  = "sessionpipe_too_old"
	copiedHarness          = "claude-code"
	maxControlStatus       = 1 << 20
	controlStatusTimeLimit = 10 * time.Second
)

const (
	ListenWords    = "Run `sessionpipe wait` in the background and keep it running."
	StartListening = "type in the chat: \"" + ListenWords + "\""
)

const nothingSent = "nothing was sent: "

func ListeningCode(ctx context.Context, target config.Sessionpipe) string {
	return New(target, "").listeningCode(ctx)
}

func NotListeningText(code string) string {
	why := "sessionpipe control status could not be read, so it is not known whether the chat is listening"
	switch code {
	case CodeNotListening:
		why = "the chat is not listening"
	case CodeNoDaemon:
		why = "sessionpipe's background service is not answering (no_daemon), so the chat cannot be listening"
	case CodeSessionpipeTooOld:
		why = "this sessionpipe does not say which chats are listening"
	}
	return nothingSent + why + "; " + ListeningStep(code)
}

func ListeningStep(code string) string {
	switch code {
	case CodeNotListening:
		return StartListening
	case CodeSessionpipeTooOld:
		return "update it (sessionpipe update), then " + StartListening
	}
	return "run sessionpipe doctor, then " + StartListening
}

func (a *Adapter) WakeHeldBack(ctx context.Context) (string, bool) {
	if !a.wake {
		return "", false
	}
	if _, pending := PendingWake(a.dir, a.now()); pending {
		return "", false
	}
	code := a.listens(ctx)
	if code == "" {
		return "", false
	}
	mu := askLock(a.dir)
	mu.Lock()
	defer mu.Unlock()
	last, err := a.readAsk()
	if err != nil {
		return NotListeningText(code), true
	}
	_ = a.saveAsk(askRecord{StartedAt: a.now(), Outcome: WakeNotSent, Code: code, LimitAt: last.usedLimit()})
	return NotListeningText(code), true
}

func LastWakeNotSent(dir string, target config.Sessionpipe, now time.Time) (code string, notSent bool) {
	mu := askLock(dir)
	mu.Lock()
	r, ok := (&Adapter{dir: dir}).loadAsk()
	mu.Unlock()
	if !ok || r.Outcome != WakeNotSent || r.StartedAt.After(now) || turnedSince(dir, target, now, r.StartedAt) {
		return "", false
	}
	return r.Code, true
}

func (a *Adapter) listeningCode(ctx context.Context) string {
	if a.harness != copiedHarness {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, controlStatusTimeLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.cli, "control", "status", "--json")
	cmd.Env = append(askEnv(os.Environ()), a.extraEnv...)
	cmd.WaitDelay = time.Second
	var out cappedOutput
	cmd.Stdout = &out
	winbatch.Quote(cmd)
	if err := cmd.Run(); err != nil || out.over {
		return CodeListeningUnknown
	}
	return readListening(out.kept.Bytes(), a.harness+":"+a.id)
}

type cappedOutput struct {
	kept bytes.Buffer
	over bool
}

func (c *cappedOutput) Write(p []byte) (int, error) {
	if c.kept.Len()+len(p) > maxControlStatus {
		c.over = true
		return len(p), nil
	}
	return c.kept.Write(p)
}

func readListening(out []byte, session string) string {
	out = bytes.TrimSpace(out)
	if bytes.Equal(out, []byte("the control daemon isn't running")) {
		return CodeNoDaemon
	}
	var status map[string]json.RawMessage
	if json.Unmarshal(out, &status) != nil || status == nil {
		return CodeListeningUnknown
	}
	raw, found := status["waiting"]
	if !found {
		var version string
		if json.Unmarshal(status["version"], &version) == nil && strings.TrimSpace(version) != "" {
			return CodeSessionpipeTooOld
		}
		return CodeListeningUnknown
	}
	var waiting []*string
	if json.Unmarshal(raw, &waiting) != nil || waiting == nil || slices.Contains(waiting, nil) {
		return CodeListeningUnknown
	}
	if slices.ContainsFunc(waiting, func(s *string) bool { return *s == session }) {
		return ""
	}
	return CodeNotListening
}
