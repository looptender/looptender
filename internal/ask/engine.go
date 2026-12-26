package ask

import (
	"context"
	"time"
)

type Outcome string

const (
	Answered    Outcome = "answered"
	AtLimit     Outcome = "limit"
	Refused     Outcome = "refused"
	Unknown     Outcome = "unknown"
	ToolCap     Outcome = "tool_cap"
	TimeCap     Outcome = "time_cap"
	Stopped     Outcome = "stopped"
	Unavailable Outcome = "unavailable"
)

type ToolServer struct {
	Command string
	Args    []string
	Env     map[string]string
}

type EngineTurn struct {
	Executable   string
	Env          []string
	Workdir      string
	Model        string
	Effort       string
	SystemPrompt string

	SystemPromptFile string

	Prompt       string
	Tools        ToolServer
	ToolNames    []string
	MaxToolCalls int
	Timeout      time.Duration
	OnText       func(string)
}

type Window struct {
	Key      string     `json:"key"`
	Used     float64    `json:"used"`
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	Status   string     `json:"status,omitempty"`
}

type TurnUsage struct {
	InputTokens  int64    `json:"inputTokens"`
	OutputTokens int64    `json:"outputTokens"`
	CachedTokens int64    `json:"cachedTokens,omitempty"`
	ListPriceUSD *float64 `json:"listPriceUSD,omitempty"`
	Windows      []Window `json:"windows,omitempty"`
}

type EngineResult struct {
	Outcome       Outcome
	Text          string
	ToolCalls     int
	LoadedTools   []string
	Usage         TurnUsage
	LimitResetsAt *time.Time
	ErrorClass    string
	NotStarted    bool
}

type Engine interface {
	Provider() string
	Run(ctx context.Context, turn EngineTurn) EngineResult
}

type Engines map[string]Engine

func (e Engines) For(provider string) (Engine, bool) {
	eng, ok := e[provider]
	return eng, ok
}
