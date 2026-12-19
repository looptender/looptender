package supervise

import (
	"fmt"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func (t *tick) claudeCredentialDecision(a adapter.Adapter, agent config.Agent, obs decide.Observation, ctrl decide.Control, d decide.Decision) decide.Decision {
	if ctrl.Stop || ctrl.Paused || !ctrl.Enabled || ctrl.Completed || ctrl.AwaitingUser || d.Action == decide.Stop {
		return d
	}
	if agent.Adapter != "claude" || billing.Of(agent.Billing) != billing.Subscription {
		return d
	}
	credSource := ""
	if reader, ok := a.(adapter.CredentialSourceReader); ok {
		credSource = reader.LastCredentialSource()
	}
	if obs.State != decide.Active && isClaudeMeteredCredentialSource(credSource) {
		if d.Action != decide.AwaitUser && !(obs.State == decide.Error && decide.Declined(obs.ErrorClass)) {
			return decide.Decision{
				Action: decide.AwaitUser,
				Reason: claudeMeteredSourceHoldReason(credSource),
			}
		}
	}
	if d.Action == decide.AwaitUser && obs.State == decide.Error && obs.ErrorClass == decide.ErrAuth {
		d.Reason = claudeSubscriptionAuthHoldReason(credSource)
	}
	return d
}

func isClaudeMeteredCredentialSource(source string) bool {
	switch source {
	case "ANTHROPIC_API_KEY", "apiKeyHelper", "env", "bedrock", "vertex", "foundry":
		return true
	}
	return false
}

func claudeMeteredSourceHoldReason(source string) string {
	return fmt.Sprintf("headless claude -p reported API key credential source %q on a subscription route; holding to avoid unintended metered billing (verify with claude auth status --json and looptender doctor, or configure the route as metered)", source)
}

func claudeSubscriptionAuthHoldReason(source string) string {
	detail := ""
	if source == "none" {
		detail = " (apiKeySource: none)"
	}
	return "headless claude -p failed authentication on a subscription route" + detail + "; -p may have stopped reading the subscription login (for example if --bare became default); verify with claude auth status --json and looptender doctor"
}
