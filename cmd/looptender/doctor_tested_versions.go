package main

import (
	"fmt"
	"strings"

	"github.com/looptender/looptender/internal/adapter/capability"
	"github.com/looptender/looptender/internal/config"
)

func doctorAgentTestedVersion(r *doctorReport, id string, a config.Agent, version string) {
	var verdict capability.TestedVersionVerdict
	if a.Cursor != nil && a.Cursor.ACP() {
		verdict = capability.EvaluateTestedVersionRecord(capability.CursorACPTestedVersions(), version)
	} else {
		verdict = capability.EvaluateTestedVersion(a.Adapter, version)
	}
	switch verdict.Status {
	case capability.TestedVersionTested:
		r.add(id, "ok", fmt.Sprintf("CLI version: %s (%s). Compatibility is not inferred from the version alone.", version, verdict.Summary), "")
	case capability.TestedVersionOutside:
		fix := "Review docs/adapters.md before unattended use."
		if verdict.MinVersion != "" {
			fix = fmt.Sprintf("Install or update to version %s or later and review docs/adapters.md before unattended use.", verdict.MinVersion)
		} else if len(verdict.Recorded) > 0 {
			fix = fmt.Sprintf("Use a recorded tested version (%s) or review docs/adapters.md before unattended use.", strings.Join(verdict.Recorded, ", "))
		}
		r.add(id, "warning", fmt.Sprintf("CLI version: %s. %s; no vendor promises compatibility for headless output.", version, capitalizeSentence(verdict.Summary)), fix)
	case capability.TestedVersionUnpinned:
		r.add(id, "ok", fmt.Sprintf("CLI version: %s. No tested version range is recorded; compatibility is not inferred from the version alone.", version), "")
	default:
		r.add(id, "unavailable", fmt.Sprintf("CLI version: %s. %s.", version, capitalizeSentence(verdict.Summary)), "Review docs/adapters.md and check the installed CLI version manually.")
	}
}

func capitalizeSentence(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
