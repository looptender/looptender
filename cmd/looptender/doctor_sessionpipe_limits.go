package main

import (
	"errors"
	"os"
	"runtime"
	"strconv"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
)

const sessionpipeLimitsNotice = "Because this loop opted in with sessionpipe.limits_file, looptender also reads a separate tier-1 file and reads event metadata and the turn end reason to match turns. From the payload it uses the usage windows and the error class of a turn. It skips tool names, paths and message text. A known limit gives the wait and the reset time and stops wakes into the limit; the loop still has no fallbacks, and a turn the model or provider declined is held for a person, never treated as a limit."

const sessionpipeLimitsOffMessage = "sessionpipe reports usage limits and error classes only at tier 1, which also carries words and paths, so this target reads neither: an errored turn is of class unknown and no usage is read. A person can opt in for this loop with a second, separate tier-1 file sink and sessionpipe.limits_file."

func sessionpipeLimitsSinkCommand() string {
	return "sessionpipe sink add file:PATH --tier 1 --name looptender-limits"
}

const sessionpipeLimitsCreateFix = "Create the file yourself first, private to your account (install -m 600 /dev/null PATH), then add the sink once at this computer's terminal: "

func doctorSessionpipeLimitsSink(r *doctorReport, id string, sinks []sessionpipeSink, limitsFile string) {
	found := false
	for _, s := range sinks {
		if !s.writes(limitsFile) {
			continue
		}
		found = true
		switch tier := s.tier(); {
		case tier > 1:
			r.add(id, "error", "The file sink writing the limits file sends tier "+strconv.Itoa(tier)+", which carries prompts and replies. This target reads limits only from a tier-1 file and refuses this one.", "Add it again at tier 1: "+sessionpipeLimitsSinkCommand()+", and remove the old file.")
		case tier < 1:
			r.add(id, "error", "The file sink writing the limits file sends tier 0, which carries no usage windows and no error class, so no limit is read.", "Add it again at tier 1: "+sessionpipeLimitsSinkCommand()+", with PATH the absolute path in sessionpipe.limits_file.")
		case s.paused():
			r.add(id, "warning", "The file sink writing the limits file is paused, so no limit is read and every errored turn is of class unknown.", "Resume the sink in sessionpipe; doctor changes nothing there.")
		default:
			r.add(id, "ok", "A tier-1 sessionpipe file sink writes the limits file, separate from the tier-0 events file.", "")
		}
	}
	if !found {
		r.add(id, "error", "No sessionpipe file sink writes the limits file, so no limit is read and every errored turn is of class unknown.", sessionpipeLimitsCreateFix+sessionpipeLimitsSinkCommand()+", with PATH the absolute path in sessionpipe.limits_file.")
	}
}

func doctorSessionpipeLimits(r *doctorReport, prefix, path string) {
	id := prefix + ".limits"
	if path == "" {
		r.add(id, "unavailable", sessionpipeLimitsOffMessage, "")
		return
	}
	sinkReady := false
	for _, c := range r.Checks {
		if c.ID == prefix+".limits_sink" && c.Status == "ok" {
			sinkReady = true
		}
	}
	info, err := sessionpipe.CheckLimitsFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist) && sinkReady:
		r.add(id, "warning", "The tier-1 file sink is set up, but the limits file does not exist yet. sessionpipe would create it readable by other users, and looptender does not read it then unless its folder is open to its owner only.", "Create it yourself, private to your account (install -m 600 /dev/null PATH, with PATH the path in sessionpipe.limits_file), then run doctor again.")
	case errors.Is(err, os.ErrNotExist):
		r.add(id, "error", "The sessionpipe limits file does not exist yet, so no limit is read.", sessionpipeLimitsCreateFix+sessionpipeLimitsSinkCommand()+", with PATH the absolute path in sessionpipe.limits_file.")
	case errors.Is(err, sessionpipe.ErrLimitsNotRegular):
		r.add(id, "error", "The sessionpipe limits file is not a regular file.", "Point sessionpipe.limits_file at the tier-1 file sink's file.")
	case errors.Is(err, sessionpipe.ErrLimitsOpenToOthers):
		r.add(id, "error", "Other users can read or write the sessionpipe limits file. It holds tier-1 events: tool names, changed paths, error text and the words of permission requests. looptender refuses it and reads no limit until it is private.", "Make it private to your account (chmod 600), or remove group and other write access and keep it in a folder open to its owner only. Doctor never changes permissions.")
	case err != nil:
		r.add(id, "error", "The sessionpipe limits file is inaccessible.", "Check its access permissions.")
	case runtime.GOOS == "windows":
		doctorACL(r, id+".acl", path, false, doctorACLMetadata)
		r.add(id, "unavailable", "The limits file exists; Windows mode bits do not establish who can read it, so doctor cannot confirm it is private. See the separate DACL metadata check.", "Keep it in a folder only your account can read. It holds tier-1 events: tool names, changed paths and error text.")
	case info.Mode().Perm()&0o077 != 0:
		r.add(id, "ok", "The sessionpipe limits file exists. The folder mode excludes other accounts. Check access lists and other links to the file. Looptender uses event metadata, the turn end reason, usage windows and error class.", "")
	default:
		r.add(id, "ok", "The sessionpipe limits file exists. The file mode excludes group and other read or write access. Check access lists. Looptender uses event metadata, the turn end reason, usage windows and error class.", "")
	}
}
