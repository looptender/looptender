package main

import (
	"errors"
	"os"
	"strings"

	"github.com/looptender/looptender/internal/control"
)

// A succession or move made through the BB plugin is recorded as made
// through the plugin (--via), never as a person's. The plugin runs looptender
// without a BB thread identity, and BB tells a plugin nothing about who
// called it: a click in BB's app and an agent's `bb plugin rpc call` arrive
// the same way. "bb-plugin-form" says the call carried the marker the app's
// own form sends; that marker is cooperative, an agent can send it too, and
// it is not a verified person. "bb-plugin" says the call did not carry it.
const (
	viaBBPluginForm = "bb-plugin-form"
	viaBBPlugin     = "bb-plugin"
)

const viaFlagHelp = "record that this was asked through the BB plugin: bb-plugin-form (with the app form's marker, which an agent can also send) or bb-plugin (without it); never a verified person"

// viaCallerProblem says why this process may not pass --succeeds-via or
// --via, "" when it may. The BB plugin runs `init --succeeds` with neither
// BB_THREAD_ID nor a supervisor marker, and a move as its destination
// thread; destination is that thread ("" for init). Any other caller would
// use the flag to hide its own identity behind the plugin's attribution, so
// it is refused, and the flag never stands in for an identity. A variable
// that is present counts, even empty.
func viaCallerProblem(destination string) string {
	for _, name := range []string{control.SupervisedLoopVar, "KEEPGOING_SUPERVISED_LOOP"} {
		if _, ok := os.LookupEnv(name); ok {
			return "this process was started by a loop's supervisor (" + name + " is set); only the BB plugin's own call records that it was asked through the plugin"
		}
	}
	if thread, ok := os.LookupEnv("BB_THREAD_ID"); ok && (destination == "" || thread != destination) {
		return "BB_THREAD_ID is set; this records only how the BB plugin was asked, never in place of a BB thread's identity"
	}
	return ""
}

// errViaOverride refuses a person's override through the BB plugin: the
// plugin cannot tell a person from an agent, so a declaration it asks for
// never carries --accept-predecessor-hold.
var errViaOverride = errors.New("--accept-predecessor-hold is a person's, from an ordinary terminal outside BB, and is never taken with --succeeds-via")

// viaOrigin is the control-history origin for a --via value: "" for none.
// ok is false for a value that is not one of the two.
func viaOrigin(via string) (origin string, ok bool) {
	switch via {
	case "":
		return "", true
	case viaBBPluginForm, viaBBPlugin:
		return strings.ReplaceAll(via, "-", "_"), true
	}
	return "", false
}

// viaOfOperation is the BB plugin origin a recorded control operation
// carries ("bb_plugin_form_transfer_begin"), "" for none.
func viaOfOperation(op string) string {
	switch {
	case strings.HasPrefix(op, "bb_plugin_form_"):
		return "bb_plugin_form"
	case strings.HasPrefix(op, "bb_plugin_"):
		return "bb_plugin"
	}
	return ""
}

// isTransferOperation reports a move's two control saves, from any origin.
func isTransferOperation(op string) bool {
	return strings.HasSuffix(op, "transfer_begin") || strings.HasSuffix(op, "transfer_finish")
}

// viaText says, for a person, how a change recorded with origin was asked
// for; "" for an origin that is not the BB plugin's.
func viaText(origin string) string {
	switch origin {
	case "bb_plugin_form":
		return "asked through the BB plugin with its app form's marker (a cooperative marker an agent can also send; not a verified person)"
	case "bb_plugin":
		return "asked through the BB plugin without its app form's marker (not a verified person)"
	}
	return ""
}
