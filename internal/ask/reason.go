package ask

import "runtime"

func programSearch() string {
	if runtime.GOOS == "windows" {
		return `this Studio's PATH, .local\bin and .claude\local in your profile, and npm's folder. A program is used only when no other account can change it or its folder.`
	}
	return "this Studio's PATH, ~/.local/bin, ~/.claude/local, /opt/homebrew/bin and /usr/local/bin. A program is used only when it is owned by you or root and no one else can change it or its folder."
}

const notSent = " Nothing was sent to the provider and the question was not counted."

func Explain(outcome Outcome, errorClass string) (reason, detail string) {
	switch outcome {
	case Answered, "answering":
		return "", ""
	case AtLimit:
		return "At its limit", "Every route in Ask's list was at a usage limit. Ask returns to the first route when its limit resets."
	case Refused:
		return "Refused", "The provider refused this question. A refusal is not tried on another route."
	case TimeCap:
		return "Timed out", "The question took longer than Ask's time cap and was stopped. It is not retried."
	case ToolCap:
		return "Read limit reached", "Ask reached its limit of reads for one question and was stopped."
	case Stopped:
		return "Stopped", "The question was stopped before it finished."
	}
	switch errorClass {
	case "program":
		return "Program not found", "No usable program was found for this account: Ask looked at the account's selected program, " + programSearch() + notSent
	case "start":
		return "Could not start", "The account's program was found but did not start." + notSent
	case "account":
		return "Account not configured", "This route's account is no longer in Accounts. Choose another route in Ask's settings." + notSent
	case "provider":
		return "Provider not supported", "Ask cannot answer on this account's provider yet." + notSent
	case "config", "tools", "workdir":
		return "Could not prepare", "Ask could not set up its tools or working folder on this device." + notSent
	case "tool_restriction":
		return "Stopped: other tools loaded", "The provider loaded tools other than Ask's own read-only tools, so the turn was stopped and its answer discarded. It is not retried."
	case "auth":
		return "Sign-in failed", "The provider reported a sign-in problem for this account. Check the account in Accounts. It is not retried."
	case "restricted":
		return "Account restricted", "The provider reported a restriction on this account. Ask does not move to another route for it."
	case "overloaded":
		return "Provider overloaded", "The provider reported it was overloaded. It is not retried."
	case "network":
		return "Network error", "The provider could not be reached. It is not retried."
	}
	if errorClass != "" {
		return "Unknown error", "The provider's result was not recognised (" + errorClass + "). An unknown error is shown as it is and never retried."
	}
	return "Unknown error", "The provider's result was not recognised. An unknown error is shown as it is and never retried."
}
