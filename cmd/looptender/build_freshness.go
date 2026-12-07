package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	freshCurrent   = "current"
	freshUpdated   = "updated"
	freshPending   = "pending"
	freshDifferent = "different"
	freshOlder     = "older"
	freshRefused   = "refused"
)

const freshRecent = 24 * time.Hour

const freshShutdownCommand = "looptender daemon-shutdown -c CONFIG"

var freshPanelBehind = realFreshPanelBehind

func realFreshPanelBehind() bool {
	own := processExecutableImage.Digest()
	if own == "" {
		return false
	}
	p, err := launchExecutable()
	if err != nil {
		return false
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	info, err := os.Stat(p)
	if err != nil {
		return false
	}
	freshDigestCache.mu.Lock()
	defer freshDigestCache.mu.Unlock()
	c := &freshDigestCache
	if c.path != p || c.size != info.Size() || !c.mod.Equal(info.ModTime()) {
		sum, state := serviceBinaryDigest(context.Background(), p)
		if state != "available" {
			return false
		}
		c.path, c.size, c.mod, c.sum = p, info.Size(), info.ModTime(), hex.EncodeToString(sum[:])
	}
	return c.sum != own
}

var freshDigestCache struct {
	mu   sync.Mutex
	path string
	size int64
	mod  time.Time
	sum  string
}

const freshPanelBehindText = "This panel started before the latest install, so it cannot say which supervisors are on the installed build. Restart it: looptender panel stop, then looptender panel."

type buildFreshness struct {
	State      string     `json:"state"`
	Text       string     `json:"text"`
	Detail     string     `json:"detail,omitempty"`
	Command    string     `json:"command,omitempty"`
	Action     string     `json:"action,omitempty"`
	Running    string     `json:"running,omitempty"`
	Installed  string     `json:"installed,omitempty"`
	Was        string     `json:"was,omitempty"`
	Now        string     `json:"now,omitempty"`
	SwitchedAt *time.Time `json:"switchedAt,omitempty"`

	commandPublic string
}

func (f *buildFreshness) public() *buildFreshness {
	if f == nil {
		return nil
	}
	c := *f
	if f.commandPublic != "" {
		c.Command = f.commandPublic
	}
	return &c
}

type buildFreshnessSummary struct {
	Text    string `json:"text"`
	OnIt    int    `json:"onIt"`
	NotOnIt int    `json:"notOnIt"`
}

type freshContext struct {
	Held    bool
	Retired bool
	Service *freshService
}

type freshService struct {
	Backend string
	UID     int
	Label   string
}

func freshServiceOf(stateDir string) *freshService {
	p, exists, err := readServicePlan(localServiceHost(), stateDir)
	if err != nil || !exists || p.Label == "" {
		return nil
	}
	return &freshService{Backend: p.Backend, UID: p.UID, Label: p.Label}
}

func freshServiceRestart(s *freshService, public bool) string {
	if s.Backend == "systemd" {
		if public {
			return "systemctl --user restart <service unit>"
		}
		return "systemctl --user restart " + s.Label
	}
	if public {
		return "launchctl kickstart -k gui/<uid>/<service label>"
	}
	return fmt.Sprintf("launchctl kickstart -k gui/%d/%s", s.UID, s.Label)
}

var freshIsServiceProcess = func(pid int) (is, known bool) {
	if pid <= 0 {
		return false, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/bin/ps", "-o", "command=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return false, false
	}
	return strings.Contains(string(out), "__service-daemon"), true
}

func freshContextOf(enabled, paused, stop, awaiting, completed, retired bool, service *freshService) freshContext {
	return freshContext{Held: !enabled || paused || stop || awaiting || completed, Retired: retired, Service: service}
}

func freshContextOfSnapshot(snap *clientSnapshot, service *freshService) freshContext {
	if snap == nil || snap.Controls == nil {
		return freshContext{Held: true, Retired: snap != nil && snap.ControlState == "superseded", Service: service}
	}
	c := snap.Controls
	return freshContextOf(c.Enabled, c.Paused, c.Stop, c.AwaitingUser, c.Completed, snap.ControlState == "superseded", service)
}

func freshDaemonFollows(mode string) (follows, known bool) {
	switch {
	case mode == "":
		return false, false
	case mode == "moved_link" || mode == "any_install":
		return true, true
	}
	return false, true
}

func freshSwitchLabel(b adoptBuildID) string {
	if l := shortBuildLabel(b.Label); l != "" {
		return l
	}
	if b.SHA256 != "" {
		return shortDigest(b.SHA256)
	}
	return "unknown build"
}

func freshInstalledIsNewer(label, installed string) bool {
	return dockBuildOf(label, installed).Order == "older"
}

func freshRestartWords(d daemonStatus, c freshContext) (command, action, public string) {
	const held = " The loop stays held; this does not resume it."
	switch {
	case c.Retired:
		return "", "This loop was replaced, so there is nothing to restart for it.", ""
	case c.Service != nil:
		if is, known := freshIsServiceProcess(d.processID); !known || !is {
			return "", "A service is recorded for this loop, but this supervisor does not look like its process, so the service's restart would restart the wrong thing. Run looptender service status -c CONFIG to see which supervisor the service runs.", ""
		}
		if !c.Held {
			return "", "Its service's restart cancels a check in progress and kills its commands, so it is offered only while the loop is held. Wait until the loop is held, then restart the service; looptender service status -c CONFIG names it.", ""
		}
		command = freshServiceRestart(c.Service, false)
		public = freshServiceRestart(c.Service, true)
		return command, "This restarts it under its service, on the installed build, and keeps its holds and controls. looptender service status -c CONFIG names the service." + held, public
	}
	again := "looptender start --background -c CONFIG"
	if c.Held {
		again = "looptender daemon -c CONFIG in a terminal you leave open (it starts supervision with the loop's controls as they are, and ends with the terminal; start would enable the loop, and looptender service install keeps it running)"
	}
	if d.Adoption != "" {
		command = freshShutdownCommand
		action = "This ends the supervisor and starts nothing, so until you start it again the loop has no supervisor. Start it again with " + again + "."
	} else {
		action = "This supervisor was built before it could be asked to exit, so no command ends it: end its process yourself. Until you start it again with " + again + " the loop has no supervisor."
	}
	if c.Held {
		action += held
	}
	return command, action, command
}

type refusalCause int

const (
	causeUnknown refusalCause = iota
	causeRestartOK
	causeStateFormat
	causeWontStart
	causeWaiting
)

var adoptRefusalCauses = map[string]refusalCause{
	adoptTakeOverReason:    causeRestartOK,
	adoptInPlaceReason:     causeRestartOK,
	adoptStateFormatReason: causeStateFormat,
	adoptValidateReason:    causeWontStart,
	adoptStartReason:       causeWontStart,
	adoptDiskReason:        causeWaiting,
	adoptChangedReason:     causeWaiting,
	adoptStateDirReason:    causeWaiting,
}

func adoptRefusalCause(reason string) refusalCause { return adoptRefusalCauses[reason] }

func freshReasonText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	return clip(strings.TrimSpace(s), 320)
}

func freshRefusal(d daemonStatus, record *adoptRecord, installed string) *adoptRecord {
	if record == nil || record.Outcome != adoptRefused || record.At.IsZero() {
		return nil
	}
	started := d.StartedAt
	if d.BuildStartedAt != nil {
		started = d.BuildStartedAt
	}
	if started != nil && record.At.Before(*started) {
		return nil
	}
	if to := dockBuildLabel(record.To.Label); to != "" && to != dockBuildLabel(installed) {
		return nil
	}
	return record
}

func deriveBuildFreshness(d daemonStatus, record *adoptRecord, installed string, now time.Time, c freshContext) *buildFreshness {
	label := dockBuildLabel(d.version)
	if d.State != "responsive" || label == "" || !dockBuildKnown(label) || !dockBuildKnown(dockBuildLabel(installed)) || freshPanelBehind() {
		return nil
	}
	short, inst := shortBuildLabel(label), shortBuildLabel(installed)
	if short == "" || inst == "" {
		return nil
	}
	f := &buildFreshness{Running: short, Installed: inst}
	if dockBuildOf(label, installed).Availability == "different" {
		follows, known := freshDaemonFollows(d.Adoption)
		if follows {
			if r := freshRefusal(d, record, installed); r != nil {
				reason := freshReasonText(r.Reason)
				f.Detail = "Runs " + short + "; installed " + inst + ". Its switch was refused at " + r.At.Local().Format("2 Jan 15:04") + ": " + reason + "."
				switch adoptRefusalCause(r.Reason) {
				case causeWaiting:
					f.State, f.Text = freshPending, "Update pending · waiting"
				case causeRestartOK:
					f.State, f.Text = freshRefused, "Not switching to the installed build"
					f.Command, f.Action, f.commandPublic = freshRestartWords(d, c)
				case causeStateFormat:
					f.State, f.Text = freshRefused, "Not switching to the installed build"
					f.Action = "Going back to an older build than this loop's state needs the documented stop, restore and start (see the operations guide); nothing here restarts it."
				case causeWontStart:
					f.State, f.Text = freshRefused, "Not switching to the installed build"
					f.Action = "The installed build would not start for this loop, so a restart would leave it with no supervisor. Fix the reason above first; nothing here restarts it."
				default:
					f.State, f.Text = freshRefused, "Not switching to the installed build"
					f.Action = "This reason is not one this build knows how to act on, so no restart is offered."
				}
				return f
			}
			f.State, f.Text = freshPending, "Update pending · switches at next check"
			f.Detail = "Runs " + short + "; installed " + inst + "."
			return f
		}
		f.Command, f.Action, f.commandPublic = freshRestartWords(d, c)
		why := "It does not report following installs."
		if known {
			why = "It does not follow installs."
		}
		f.Detail = "Runs " + short + "; installed " + inst + ". " + why
		switch {
		case c.Retired:
			f.State, f.Text = freshDifferent, "Different build from the installed one"
		case freshInstalledIsNewer(label, installed):
			f.State, f.Text = freshOlder, "Older build · restart the supervisor to update"
		default:
			f.State, f.Text = freshDifferent, "Different build from the installed one"
		}
		return f
	}
	if record != nil && record.Outcome == adoptAdopted && !record.At.IsZero() {
		if age := now.Sub(record.At); age >= 0 && age < freshRecent {
			at := record.At
			f.State, f.Text = freshUpdated, "Updated "+dockAgo(now, at)
			f.Was, f.Now, f.SwitchedAt = freshSwitchLabel(record.From), freshSwitchLabel(record.To), &at
			f.Detail = "Installed " + at.Local().Format("2 Jan 15:04") + " · was " + f.Was + " · now " + f.Now
			return f
		}
	}
	f.State, f.Text = freshCurrent, short
	return f
}

var installedBuildTime = func() time.Time {
	p, err := os.Executable()
	if err != nil {
		return time.Time{}
	}
	info, err := os.Stat(p)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func summarizeBuildFreshness(fs []*buildFreshness, installed string, now time.Time) *buildFreshnessSummary {
	if len(fs) > 0 && freshPanelBehind() {
		return &buildFreshnessSummary{Text: freshPanelBehindText}
	}
	s := &buildFreshnessSummary{}
	for _, f := range fs {
		switch {
		case f == nil:
		case f.State == freshCurrent || f.State == freshUpdated:
			s.OnIt++
		default:
			s.NotOnIt++
		}
	}
	short := shortBuildLabel(installed)
	if short == "" || s.OnIt+s.NotOnIt == 0 {
		return nil
	}
	text := "Build " + short
	if t := installedBuildTime(); !t.IsZero() && !t.After(now) {
		text += " installed " + dockAgo(now, t)
	}
	text += " · " + freshCount(s.OnIt, "supervisor") + " on it"
	if s.NotOnIt > 0 {
		text += fmt.Sprintf(" · %d not on it", s.NotOnIt)
	}
	s.Text = strings.TrimSpace(text)
	return s
}

func freshCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
