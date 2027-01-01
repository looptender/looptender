package main

import (
	"fmt"
	"regexp"
	"strconv"
)

type acpVersionFloor struct {
	agentName string
	short     string
	floor     [3]int
}

var acpVersionFloors = []acpVersionFloor{
	{agentName: "@agentclientprotocol/claude-agent-acp", short: "claude-agent-acp", floor: [3]int{0, 117, 1}},
	{agentName: "@agentclientprotocol/codex-acp", short: "codex-acp", floor: [3]int{2, 14, 0}},
}

const acpArchivedCodexName = "codex-acp"

var (
	acpReleaseVersion = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
	acpArchivedCodex  = regexp.MustCompile(`^0\.[0-9]`)
)

func acpReleaseParts(version string) ([3]int, bool) {
	var parts [3]int
	m := acpReleaseVersion.FindStringSubmatch(version)
	if m == nil {
		return parts, false
	}
	for i := range parts {
		n, err := strconv.Atoi(m[i+1])
		if err != nil {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}

func acpVersionBelow(got, floor [3]int) bool {
	for i := range got {
		if got[i] != floor[i] {
			return got[i] < floor[i]
		}
	}
	return false
}

func acpFloorText(floor [3]int) string {
	return fmt.Sprintf("%d.%d.%d", floor[0], floor[1], floor[2])
}

func acpVersionFinding(name, version string) (status, message, fix string) {
	if name == "" {
		return "unavailable", "The agent did not name itself in initialize, so its version was not compared with a minimum. Only claude-agent-acp and codex-acp have one.", ""
	}
	if name == acpArchivedCodexName && acpArchivedCodex.MatchString(version) {
		return "error", fmt.Sprintf("The agent reports itself as codex-acp %s, which is the archived codex-acp adapter. It is below the minimum, codex-acp %s from the agentclientprotocol/codex-acp repository, the first release that reports a usage limit through ACP quota.", version, acpFloorText(acpVersionFloors[1].floor)), "Install @agentclientprotocol/codex-acp at or above the minimum yourself; Looptender never installs or updates an agent."
	}
	for _, known := range acpVersionFloors {
		if name != known.agentName {
			continue
		}
		floor := acpFloorText(known.floor)
		if version == "" {
			return "unavailable", fmt.Sprintf("The agent reports itself as %s without a version, so it was not compared with the minimum, %s.", known.short, floor), ""
		}
		got, ok := acpReleaseParts(version)
		if !ok {
			return "unavailable", fmt.Sprintf("The agent reports %s version %s, which is not a plain release version, so it is not comparable with the minimum, %s. A preview or prerelease build is neither accepted nor refused by this check.", known.short, version, floor), ""
		}
		if acpVersionBelow(got, known.floor) {
			return "error", fmt.Sprintf("The agent reports %s %s, below the minimum, %s, the first release that reports a usage limit through ACP quota as Looptender reads it. Below it a limit is unknown, so the loop neither hands off nor switches back.", known.short, version, floor), fmt.Sprintf("Update %s to %s or later yourself; Looptender never installs or updates an agent.", known.agentName, floor)
		}
		return "ok", fmt.Sprintf("The agent reports %s %s, at or above the minimum, %s.", known.short, version, floor), ""
	}
	return "unavailable", "The agent is not one Looptender keeps a minimum version for (claude-agent-acp and codex-acp), so its version was not compared.", ""
}
