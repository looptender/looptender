package main

import (
	"context"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/contextimport"
	"github.com/looptender/looptender/internal/state"
)

const (
	importCostWidth   = 66
	importSizeTimeout = 5 * time.Second
)

func cortexImportQuestion(cost contextimport.CostEstimate) string {
	return cortexImportQuestionIntro + wrapIndented("Cost: "+cost.Text+" Nothing else reads this conversation.", "  ", importCostWidth) + cortexImportQuestionChoices
}

func wrapIndented(text, indent string, width int) string {
	var b strings.Builder
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && len(line)+1+len(word) > width {
			b.WriteString(indent + line + "\n")
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	return b.String() + indent + line + "\n"
}

func importCostEstimate(l importLoop, now time.Time) contextimport.CostEstimate {
	target := state.Primary
	st, err := state.Load(l.cfg.Loop.StateDir)
	if err == nil {
		target = st.Target()
	}
	f := contextimport.EstimateFacts{Now: now, Reports: activeBB(l.cfg, target) != nil, Metered: importRouteMetered(l.cfg, target)}
	if err == nil {
		if c := st.Context; c != nil && c.Version == state.ContextVersion && c.Target == target {
			f.Reading = &contextimport.SizeReading{UsedTokens: c.Latest.UsedTokens, WindowTokens: c.Latest.WindowTokens, Estimated: c.Latest.Estimated, At: c.Latest.At}
		}
		if target == state.Primary {
			f.UsageWindow = importWeeklyUsage(l.cfg.Loop.StateDir)
		}
	}
	return contextimport.EstimateCost(f)
}

func importRouteMetered(cfg *config.Config, target string) bool {
	if target == state.Primary {
		return cfg.Loop.Agent.BillingBasis() == billing.Metered
	}
	c, ok := currentRoutes(cfg).Find(target)
	return ok && c.Agent.BillingBasis() == billing.Metered
}

func importWeeklyUsage(stateDir string) *contextimport.UsageWindow {
	setting, err := state.LoadUsageWatchSetting(stateDir)
	if err != nil || setting == nil {
		return nil
	}
	rec, err := state.LoadUsageWatch(stateDir)
	if err != nil || rec == nil || rec.Account != setting.Account || rec.ReadAt.IsZero() {
		return nil
	}
	return &contextimport.UsageWindow{UsedPercent: rec.UsedPercent, ReadAt: rec.ReadAt.UTC(), ResetsAt: rec.ResetsAt.UTC()}
}

func initImportCost(ctx context.Context, thread string, lookPath func(string) (string, error)) contextimport.CostEstimate {
	f := contextimport.EstimateFacts{Reports: true}
	if cli, err := lookPath("bb"); err == nil && thread != "" && !strings.HasPrefix(thread, "-") {
		limited, cancel := context.WithTimeout(ctx, importSizeTimeout)
		r, err := bb.New(config.BB{CLI: cli, Thread: thread}).ReadContext(limited)
		cancel()
		if err == nil {
			f.Reading = &contextimport.SizeReading{UsedTokens: r.UsedTokens, WindowTokens: r.WindowTokens, Estimated: r.Estimated, At: cortexImportNow().UTC()}
		}
	}
	f.Now = cortexImportNow().UTC()
	return contextimport.EstimateCost(f)
}

type initImportReport struct {
	Choice       string                      `json:"choice"`
	CostEstimate *contextimport.CostEstimate `json:"costEstimate,omitempty"`
}

func importReportOf(o initOptions) *initImportReport {
	if o.agent != "bb" {
		return nil
	}
	return &initImportReport{Choice: orDefault(o.contextImport, "unset"), CostEstimate: o.importCost}
}
