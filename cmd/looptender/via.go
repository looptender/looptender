package main

import (
	"errors"
	"os"
	"strings"

	"github.com/looptender/looptender/internal/control"
)

const (
	viaBBPluginForm = "bb-plugin-form"
	viaBBPlugin     = "bb-plugin"
)

const viaFlagHelp = "record that this was asked through the BB plugin: bb-plugin-form (with the app form's marker, which an agent can also send) or bb-plugin (without it); never a verified person"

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

var errViaOverride = errors.New("--accept-predecessor-hold is a person's, from an ordinary terminal outside BB, and is never taken with --succeeds-via")

func viaOrigin(via string) (origin string, ok bool) {
	switch via {
	case "":
		return "", true
	case viaBBPluginForm, viaBBPlugin:
		return strings.ReplaceAll(via, "-", "_"), true
	}
	return "", false
}

func viaOfOperation(op string) string {
	switch {
	case strings.HasPrefix(op, "bb_plugin_form_"):
		return "bb_plugin_form"
	case strings.HasPrefix(op, requestToolOrigin+"_"):
		return requestToolOrigin
	case strings.HasPrefix(op, "bb_plugin_"):
		return "bb_plugin"
	}
	return ""
}

func isTransferOperation(op string) bool {
	return strings.HasSuffix(op, "transfer_begin") || strings.HasSuffix(op, "transfer_finish")
}

func viaText(origin string) string {
	switch origin {
	case "bb_plugin_form":
		return "asked through the BB plugin with its app form's marker (a cooperative marker an agent can also send; not a verified person)"
	case "bb_plugin":
		return "asked through the BB plugin without its app form's marker (not a verified person)"
	}
	return ""
}
