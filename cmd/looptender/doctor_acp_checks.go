package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/probe"
)

var doctorACPSupervisorChecks = probe.RunACPSupervisorChecks

const doctorACPChecksRefused = "doctor: --acp-checks starts each generic ACP agent and sends it requests, so a person runs it from an ordinary terminal; this session carries a BB thread or supervisor marker (a cooperative check)"

type doctorACPCheckText struct {
	id, pass, deviates, notAsked string
}

func doctorACPChecks(ctx context.Context, r *doctorReport, id string, a config.Agent, timeout time.Duration) {
	if a.ACP == nil {
		return
	}
	prefix := "agent." + id
	handshake := false
	for _, c := range r.Checks {
		if c.ID == prefix+".handshake" && c.Status == "ok" {
			handshake = true
		}
	}
	resolved, err := exec.LookPath(a.ACP.Command[0])
	if !handshake || err != nil {
		r.add(prefix+".checks", "unavailable", "The ACP supervisor checks were not run because the capability check did not pass.", "")
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout*time.Duration(probe.ACPCheckRequestLimit))
	defer cancel()
	checks, err := doctorACPSupervisorChecks(callCtx, append([]string{resolved}, a.ACP.Command[1:]...), a.ACP.Env, a.ACP.Workdir)
	switch {
	case errors.Is(err, probe.ErrACPTimedOut):
		r.add(prefix+".checks", "unavailable", "The ACP supervisor checks did not finish within the time limit.", "Raise --timeout and run doctor --acp-checks again.")
		return
	case err != nil:
		r.add(prefix+".checks", "unavailable", "The ACP supervisor checks could not be run: the agent did not complete initialize a second time.", "")
		return
	}
	r.add(prefix+".checks", "ok", fmt.Sprintf("Sent the agent %d requests, none of which opens a session or sends a prompt. The findings below say what each answer means for a loop; they say nothing about turns, and they change no route, hold or control.", checks.Requests), "")
	report := "Looptender does not work around this; report it to the agent's maintainers."
	doctorACPCheck(r, prefix, checks.LostSession, report, doctorACPCheckText{
		id:       "check_lost_session",
		pass:     "Asked to reopen a session it does not have, the agent answered -32002, so a session the agent has discarded holds the loop for a person with the lost-session reason.",
		deviates: "Asked to reopen a session it does not have, the agent did not answer -32002 (%s). A saved session the agent has discarded would show as an unknown error and be re-prompted up to errors.max_reprompts before a person is asked, instead of holding at once.",
		notAsked: "The agent advertises no way to reopen a session, so nothing was asked.",
	})
	doctorACPCheck(r, prefix, checks.UnknownExtension, report, doctorACPCheckText{
		id:       "check_unknown_extension",
		pass:     "The agent answered an extension request it does not know with -32601, as ACP asks.",
		deviates: "The agent did not answer an extension request it does not know with -32601 (%s). This does not affect a loop today.",
		notAsked: "Not asked.",
	})
	doctorACPCheck(r, prefix, checks.AuthStatus, report, doctorACPCheckText{
		id:       "check_auth_status",
		pass:     "auth/status answered with a sign-in state, so a probe of this route can tell a needed sign-in from other failures.",
		deviates: "The agent advertises auth.status but auth/status did not answer with a sign-in state (%s), so a probe of this route cannot read the sign-in state.",
		notAsked: "The agent does not advertise auth.status, so auth/status was not asked. A needed sign-in is found only when a turn is refused.",
	})
	doctorACPCheck(r, prefix, checks.QuotaStatus, report, doctorACPCheckText{
		id:       "check_quota_status",
		pass:     "quota/status answered, so a probe of this route can read its headroom.",
		deviates: "The agent advertises quota but quota/status did not answer with a result or -32003 (%s), so a probe of this route reports unknown and the route is never chosen automatically.",
		notAsked: "The agent does not advertise quota, so quota/status was not asked.",
	})
	doctorACPCheck(r, prefix, checks.Framing, "Check that the command prints nothing but ACP messages on standard output.", doctorACPCheckText{
		id:       "check_framing",
		pass:     "Every line the agent wrote during the checks was an ACP message within the size limit.",
		deviates: "The agent wrote something that is not a well-formed ACP message while answering %s, and the checks stopped there. A turn that meets the same output fails as unknown.",
		notAsked: "Not checked.",
	})
}

func doctorACPCheck(r *doctorReport, prefix string, c probe.ACPCheck, fix string, text doctorACPCheckText) {
	id := prefix + "." + text.id
	switch c.Outcome {
	case probe.ACPCheckPass:
		r.add(id, "ok", text.pass, "")
	case probe.ACPCheckDeviates:
		detail := "it answered with a result"
		switch {
		case text.id == "check_framing":
			detail = c.Method
		case c.HasCode:
			detail = fmt.Sprintf("it answered %d", c.Code)
		}
		r.add(id, "warning", fmt.Sprintf(text.deviates, detail), fix)
	case probe.ACPCheckEnded:
		r.add(id, "warning", fmt.Sprintf("The agent ended, or closed its output, before it answered %s, and the checks stopped there.", c.Method), "Run doctor --acp-checks again. If the agent ends at the same request, report it to the agent's maintainers.")
	case probe.ACPCheckUnexpected:
		r.add(id, "warning", fmt.Sprintf("Before it answered %s, the agent sent well-formed ACP output that these checks do not expect, such as a request, a session update, an answer to another request or a result that is not an object, and the checks stopped there. This says nothing about a turn.", c.Method), "Run doctor --acp-checks again. If it happens at the same request, report it to the agent's maintainers.")
	case probe.ACPCheckSignIn:
		r.add(id, "unavailable", "The agent asked for a sign-in before answering, so this could not be checked.", "Sign in with the agent's own tool and run doctor --acp-checks again; Looptender never signs in.")
	case probe.ACPCheckUnanswered:
		r.add(id, "unavailable", "The agent gave no usable answer within the time limit, or the checks stopped before this one.", "")
	default:
		r.add(id, "unavailable", text.notAsked, "")
	}
}
