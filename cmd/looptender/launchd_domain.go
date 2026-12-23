package main

import (
	"fmt"
	"regexp"
)

const (
	launchdNoSuchDomain  = 112
	launchdNoSuchService = 113

	serviceLoaded             = "loaded"
	serviceLoadedUntilRestart = "loaded_until_restart"
	serviceAbsent             = "absent"
	serviceUnknown            = "unknown"
)

func launchdLoginDomain(uid int) string { return fmt.Sprintf("gui/%d", uid) }

func launchdBackgroundDomain(uid int) string { return fmt.Sprintf("user/%d", uid) }

func launchdTargetState(print func(string) (int, error), target string) string {
	code, err := print(target)
	switch {
	case err != nil:
		return serviceUnknown
	case code == 0:
		return serviceLoaded
	case code == launchdNoSuchService || code == launchdNoSuchDomain:
		return serviceAbsent
	}
	return serviceUnknown
}

func launchdServiceState(print func(string) (int, error), uid int, label string) string {
	login := launchdTargetState(print, launchdLoginDomain(uid)+"/"+label)
	if login == serviceLoaded {
		return serviceLoaded
	}
	background := launchdTargetState(print, launchdBackgroundDomain(uid)+"/"+label)
	switch {
	case background == serviceLoaded:
		return serviceLoadedUntilRestart
	case login == serviceAbsent && background == serviceAbsent:
		return serviceAbsent
	}
	return serviceUnknown
}

var launchdBackgroundPattern = regexp.MustCompile(`<key>LimitLoadToSessionType</key>\s*<string>Background</string>`)

func launchdBackgroundOnly(definition []byte) bool {
	return launchdBackgroundPattern.Match(definition)
}
