package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
)

const grokACPModelLimit = 256

type GrokACPProbe struct {
	Ready        bool
	ModelListed  bool
	SignInNeeded bool
}

func ProbeGrokACP(ctx context.Context, r io.Reader, w io.Writer, want GrokACPSettings) (GrokACPProbe, error) {
	var out GrokACPProbe
	g, err := NewGrokACPGate("", GrokACPSettings{Authenticate: want.Authenticate})
	if err != nil || ctx == nil || r == nil || w == nil || (want.Model != "" && !acpIdentifier(want.Model)) {
		return out, errors.New("acp: probe configuration failed")
	}
	fail := func(stage string) (GrokACPProbe, error) {
		if g.auth == "sent" && (stage == "read" || stage == "cancelled") {
			g.out.SignInNeeded = true
		}
		_ = g.fail()
		out.SignInNeeded = g.out.SignInNeeded
		return out, errors.New("acp: probe " + stage + " failed")
	}
	write := func(frame []byte) bool {
		if ctx.Err() != nil {
			return false
		}
		n, err := w.Write(frame)
		return err == nil && n == len(frame)
	}
	initial, err := g.inner.Initialize()
	if err != nil || !write(initial) {
		return fail("write")
	}
	reader := bufio.NewReaderSize(r, 4096)
	var listed map[string]bool
	for {
		if ctx.Err() != nil {
			return fail("cancelled")
		}
		frame, err := readAntigravityACPFrame(ctx, reader, antigravityACPFrameLimit)
		if err != nil {
			return fail("read")
		}
		if g.inner.phase == "initializing" {
			if models, ok := grokListedModels(frame); ok {
				listed = models
			}
		}
		outgoing, err := g.Receive(frame)
		if err != nil || len(outgoing) > 0 {
			return fail("protocol")
		}
		if g.auth == "pending" {
			b, err := g.Authenticate()
			if err != nil || !write(b) {
				return fail("write")
			}
			continue
		}
		if g.readyToOpen() {
			out.Ready = true
			out.ModelListed = want.Model == "" || listed[want.Model]
			return out, nil
		}
	}
}

func grokListedModels(frame []byte) (map[string]bool, bool) {
	var reply struct {
		ID     string `json:"id"`
		Result struct {
			Meta struct {
				ModelState struct {
					AvailableModels []struct {
						ModelID string `json:"modelId"`
					} `json:"availableModels"`
				} `json:"modelState"`
			} `json:"_meta"`
		} `json:"result"`
	}
	if json.Unmarshal(frame, &reply) != nil || reply.ID != "keepgoing-init" {
		return nil, false
	}
	models := reply.Result.Meta.ModelState.AvailableModels
	if len(models) > grokACPModelLimit {
		return nil, false
	}
	out := make(map[string]bool, len(models))
	for _, m := range models {
		if acpIdentifier(m.ModelID) {
			out[m.ModelID] = true
		}
	}
	return out, true
}
