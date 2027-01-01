package runner

import (
	"bufio"
	"context"
	"errors"
	"io"
	"strings"
)

type AntigravityACPCheckpoint struct {
	SessionID    string
	BeforePrompt bool
	NeedsUser    bool
}

func ExchangeAntigravityACP(ctx context.Context, r io.Reader, w io.Writer, saved, cwd, prompt string, checkpoint func(context.Context, AntigravityACPCheckpoint) error) (AntigravityACPOutcome, error) {
	return ExchangeAntigravityACPWith(ctx, r, w, saved, cwd, prompt, AntigravityACPSettings{}, checkpoint)
}

func ExchangeAntigravityACPWith(ctx context.Context, r io.Reader, w io.Writer, saved, cwd, prompt string, want AntigravityACPSettings, checkpoint func(context.Context, AntigravityACPCheckpoint) error) (AntigravityACPOutcome, error) {
	g, err := NewAntigravityACPGateWith(saved, want)
	if err != nil {
		return AntigravityACPOutcome{Failed: true}, err
	}
	g.confirmLost = true
	g.questions = true
	return exchangeACPWithGate(ctx, g, r, w, saved, cwd, prompt, checkpoint)
}

func ExchangeGenericACP(ctx context.Context, r io.Reader, w io.Writer, saved, cwd, prompt string, checkpoint func(context.Context, AntigravityACPCheckpoint) error) (AntigravityACPOutcome, error) {
	return ExchangeGenericACPWith(ctx, r, w, saved, cwd, prompt, GenericACPSettings{}, checkpoint)
}

func ExchangeGenericACPWith(ctx context.Context, r io.Reader, w io.Writer, saved, cwd, prompt string, want GenericACPSettings, checkpoint func(context.Context, AntigravityACPCheckpoint) error) (AntigravityACPOutcome, error) {
	g, err := NewGenericACPGateWith(saved, want)
	if err != nil {
		return AntigravityACPOutcome{Failed: true}, errors.New("acp: exchange configuration failed")
	}
	return exchangeACPWithGate(ctx, g, r, w, saved, cwd, prompt, checkpoint)
}

func exchangeACPWithGate(ctx context.Context, g *AntigravityACPGate, r io.Reader, w io.Writer, saved, cwd, prompt string, checkpoint func(context.Context, AntigravityACPCheckpoint) error) (AntigravityACPOutcome, error) {
	fail := func(stage string) (AntigravityACPOutcome, error) {
		_ = g.fail()
		if g.out.ModeFailure == "mode_unavailable" {
			return g.Outcome(), errors.New(AntigravityModeUnavailable)
		}
		if g.out.ModeFailure != "" {
			return g.Outcome(), errors.New(AntigravityModeFailure)
		}
		if stage == "cancelled" {
			return g.Outcome(), errors.New("acp: exchange cancelled")
		}
		return g.Outcome(), errors.New("acp: exchange " + stage + " failed")
	}
	if ctx == nil || r == nil || w == nil || checkpoint == nil {
		return fail("configuration")
	}
	if _, err := acpOpenSessionFrame(saved, cwd, false); err != nil {
		return fail("configuration")
	}
	promptSession := saved
	if promptSession == "" {
		promptSession = strings.Repeat("<", 256)
	}
	if _, err := acpPromptFrame(promptSession, prompt); err != nil {
		return fail("configuration")
	}
	write := func(frame []byte) string {
		if ctx.Err() != nil {
			return "cancelled"
		}
		n, err := w.Write(frame)
		if err != nil || n != len(frame) {
			return "write"
		}
		return ""
	}
	save := func(record AntigravityACPCheckpoint) string {
		if ctx.Err() != nil {
			return "cancelled"
		}
		if err := checkpoint(ctx, record); err != nil {
			return "checkpoint"
		}
		if ctx.Err() != nil {
			return "cancelled"
		}
		return ""
	}
	initial, err := g.Initialize()
	if err != nil {
		return fail("protocol")
	}
	if stage := write(initial); stage != "" {
		return fail(stage)
	}
	reader := bufio.NewReaderSize(r, 4096)
	for {
		if ctx.Err() != nil {
			return fail("cancelled")
		}
		frame, err := readAntigravityACPFrame(ctx, reader, antigravityACPFrameLimit)
		if err != nil {
			return fail("read")
		}
		if ctx.Err() != nil {
			return fail("cancelled")
		}
		outgoing, err := g.Receive(frame)
		if err != nil {
			return fail("protocol")
		}
		if len(outgoing) > 0 {
			if !g.takeCustomReply() {
				if !g.out.NeedsUser {
					return fail("protocol")
				}
				if stage := save(AntigravityACPCheckpoint{SessionID: g.out.SessionID, NeedsUser: true}); stage != "" {
					return fail(stage)
				}
			}
			for _, reply := range outgoing {
				if stage := write(reply); stage != "" {
					return fail(stage)
				}
			}
		}
		switch g.phase {
		case "initialized":
			frame, err := g.OpenSession(cwd)
			if err != nil {
				return fail("configuration")
			}
			if stage := write(frame); stage != "" {
				return fail(stage)
			}
		case "resume-failed":
			frame, err := g.ConfirmLost()
			if err != nil {
				return fail("protocol")
			}
			if stage := write(frame); stage != "" {
				return fail(stage)
			}
		case "configuring":
			frame, err := g.Configure()
			if err != nil {
				return fail("protocol")
			}
			if stage := write(frame); stage != "" {
				return fail(stage)
			}
		case "ready":
			frame, err := g.Prompt(prompt)
			if err != nil {
				return fail("configuration")
			}
			if stage := save(AntigravityACPCheckpoint{SessionID: g.out.SessionID, BeforePrompt: true}); stage != "" {
				return fail(stage)
			}
			if stage := write(frame); stage != "" {
				return fail(stage)
			}
		case "done":
			return g.Outcome(), nil
		}
	}
}

func readAntigravityACPFrame(ctx context.Context, r *bufio.Reader, limit int) ([]byte, error) {
	if limit <= 0 {
		return nil, errors.New("acp: frame limit")
	}
	var frame []byte
	for {
		if ctx.Err() != nil {
			return nil, errors.New("acp: read cancelled")
		}
		part, err := r.ReadSlice('\n')
		if len(part) > limit-len(frame) {
			return nil, errors.New("acp: frame limit")
		}
		frame = append(frame, part...)
		if err == nil {
			return frame, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, errors.New("acp: incomplete frame")
		}
	}
}
