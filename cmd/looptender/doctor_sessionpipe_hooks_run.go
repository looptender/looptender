package main

import (
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
)

const codexTrustFix = "Run codex in a terminal, type /hooks and trust sessionpipe's hooks (the Codex desktop app has Settings > Hooks). Then start the session again, in the editor too, send it two messages and run doctor again."

func doctorSessionpipeHooksRun(r *doctorReport, id string, s *config.Sessionpipe) {
	if harness, _, _ := config.SplitSessionpipeRef(s.Session); harness != "codex" {
		return
	}
	evidence, err := sessionpipe.ReadHookEvidence(s.EventsFile, s.Session)
	switch {
	case err != nil:
		r.add(id, "unavailable", "Whether Codex runs sessionpipe's hooks is unknown: the events file could not be read.", "See the events_file check.")
	case evidence == sessionpipe.HooksSilent:
		r.add(id, "warning", "Only turn ends arrive from this Codex session, which is what sessionpipe's fallback reports when Codex does not run its hooks. The loop then reads between turns even while Codex works or waits on a person.", codexTrustFix)
	case evidence == sessionpipe.HooksRun:
		r.add(id, "ok", "Codex runs sessionpipe's hooks for this session: more than turn ends arrive.", "")
	default:
		r.add(id, "unavailable", "Whether Codex runs sessionpipe's hooks is not known yet: it runs them only once a person has trusted them, and sessionpipe cannot tell.", codexTrustFix)
	}
}
