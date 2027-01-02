package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/telegram"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	studioSettingsPath            = "api/v2/settings"
	studioSettingsPrefix          = "api/v2/settings/"
	studioActionSetNotifyKind     = "set_notification_kind"
	studioActionSetBrowserNotify  = "set_browser_notifications"
	studioActionSetQuietNotify    = "set_quiet_notifications"
	studioMaxNotificationChannels = 64
)

var studioNoticeKindLabels = map[string]string{
	noticeNeedsYou:   "Needs you",
	noticeLimit:      "Usage limits",
	noticeSupervisor: "Supervisor stopped",
	noticeLane:       "Failed lanes",
	noticeHold:       "Holds",
	noticeInstall:    "Build updates",
	noticeDisk:       "Low disk space",
	noticeBound:      "Loop bounds",
	noticeHost:       "Host load and session",
	noticeModelStep:  "Model step-down",
	noticeAppFormat:  "App format changes",
}

var studioReportPresetLabels = map[string]string{
	"standard":    "Webhook",
	"text":        "Webhook (text)",
	"sessionpipe": "Sessionpipe",
	"telegram":    "Telegram",
	"ntfy":        "ntfy",
	"slack":       "Slack",
	"discord":     "Discord",
	"pushover":    "Pushover",
	"bb-push":     "BB push",
}

type studioHostLoad struct {
	Level             string   `json:"level"`
	Load1             *float64 `json:"load1,omitempty"`
	Cores             int      `json:"cores,omitempty"`
	PerCore           *float64 `json:"perCore,omitempty"`
	MemoryFreePercent *int     `json:"memoryFreePercent,omitempty"`
	DeferAt           string   `json:"deferAt,omitempty"`
	Deferred          bool     `json:"deferred,omitempty"`
	Message           string   `json:"message,omitempty"`
}

type studioHostDisk struct {
	Level           string `json:"level"`
	AvailableBytes  uint64 `json:"availableBytes,omitempty"`
	TotalBytes      uint64 `json:"totalBytes,omitempty"`
	LowVolumes      int    `json:"lowVolumes,omitempty"`
	CriticalVolumes int    `json:"criticalVolumes,omitempty"`
	Message         string `json:"message,omitempty"`
}

type studioHostNotice struct {
	Level   string         `json:"level"`
	Message string         `json:"message,omitempty"`
	Session string         `json:"session"`
	Load    studioHostLoad `json:"load"`
	Disk    studioHostDisk `json:"disk"`
	Notices []string       `json:"notices"`
}

type studioNotificationKind struct {
	Kind      string `json:"kind"`
	Label     string `json:"label"`
	Enabled   bool   `json:"enabled"`
	DefaultOn bool   `json:"defaultOn"`
}

type studioNotificationChannel struct {
	Name    string   `json:"name"`
	Preset  string   `json:"preset"`
	Scheme  string   `json:"scheme,omitempty"`
	Scope   string   `json:"scope"`
	Loop    string   `json:"loop,omitempty"`
	Mode    string   `json:"mode,omitempty"`
	Enabled bool     `json:"enabled"`
	Events  []string `json:"events"`
}

type studioNotificationSummary struct {
	Browser  bool                        `json:"browser"`
	Quiet    bool                        `json:"quiet"`
	Menu     notifyMenuState             `json:"menu"`
	Kinds    []studioNotificationKind    `json:"kinds"`
	Channels []studioNotificationChannel `json:"channels"`
	Omitted  int                         `json:"omitted,omitempty"`
	Problem  string                      `json:"problem,omitempty"`
}

type studioIdentifiersSettings struct {
	Shown           bool     `json:"shown"`
	DefaultShown    bool     `json:"defaultShown"`
	CanRequest      bool     `json:"canRequest"`
	QueryParam      string   `json:"queryParam,omitempty"`
	AppliesTo       []string `json:"appliesTo"`
	WithheldSummary string   `json:"withheldSummary"`
}

type studioSettingsDocument struct {
	SchemaVersion int                       `json:"schemaVersion"`
	ReadAt        time.Time                 `json:"readAt"`
	Remote        bool                      `json:"remote,omitempty"`
	CanEdit       bool                      `json:"canEdit"`
	Host          studioHostNotice          `json:"host"`
	Notifications studioNotificationSummary `json:"notifications"`
	MenuLogin     *studioMenuLoginSettings  `json:"menuLogin,omitempty"`
	Identifiers   studioIdentifiersSettings `json:"identifiers"`
}

type studioSettingsActionRequest struct {
	Action  string `json:"action"`
	Kind    string `json:"kind,omitempty"`
	Enabled *bool  `json:"enabled,omitempty"`
}

type panelStudioSettingsReview struct {
	action        string
	kind          string
	enabled       bool
	beforeDigest  string
	beforeEnabled bool
}

func buildStudioHostNotice(h *hostStatus, loops []dockLoop, stateDisk *diskSpaceStatus, now time.Time, extra ...panelNotice) studioHostNotice {
	out := studioHostNotice{
		Level:   "unknown",
		Session: "unknown",
		Load:    studioHostLoad{Level: hostcheck.LoadUnknown},
		Disk:    studioHostDisk{Level: diskspace.Unknown},
		Notices: []string{},
	}
	lines := []string{}
	addLine := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		for _, existing := range lines {
			if existing == s {
				return
			}
		}
		lines = append(lines, s)
	}

	if h != nil {
		if h.Session.Available {
			out.Session = "available"
		} else {
			out.Session = "unavailable"
		}
		l := h.Load
		if l.Level != "" {
			out.Load.Level = l.Level
		}
		if l.Level != hostcheck.LoadUnknown && l.Cores > 0 {
			load1 := l.Load1
			perCore := l.PerCore
			out.Load.Load1 = &load1
			out.Load.Cores = l.Cores
			out.Load.PerCore = &perCore
			out.Load.Message = hostLoadSentence(l)
		}
		if l.MemoryFreePercent >= 0 {
			mem := l.MemoryFreePercent
			out.Load.MemoryFreePercent = &mem
		}
		set, _ := admission.Load()
		out.Load.DeferAt = set.DeferAt
		if h.Fixed == "" {
			if a := decide.Admit(set.DeferAt, decide.LoadReading{Level: l.Level, Load1: l.Load1, Cores: l.Cores, PerCore: l.PerCore, MemoryFreePercent: l.MemoryFreePercent}); a.Defer {
				out.Load.Deferred = true
			}
		}
		for _, n := range hostNotices(h, now) {
			addLine(n.Text)
		}
		if l.Level == hostcheck.LoadHigh && !out.Load.Deferred {
			addLine("The computer running Looptender is busy: " + hostLoadSentence(l) + ".")
		}
	}

	diskRank := map[string]int{diskspace.Unknown: 0, diskspace.OK: 1, diskspace.Low: 2, diskspace.Critical: 3}
	var worstDisk *studioHostDisk
	if stateDisk != nil && stateDisk.Level != "" {
		d := studioHostDisk{
			Level:          stateDisk.Level,
			AvailableBytes: stateDisk.AvailableBytes,
			TotalBytes:     stateDisk.TotalBytes,
		}
		if d.Level == diskspace.Low || d.Level == diskspace.Critical {
			d.Message = safeDiskSentence(d.Level, d.AvailableBytes, d.TotalBytes)
		} else if d.Level == diskspace.OK && d.TotalBytes > 0 {
			d.Message = fmt.Sprintf("%s free of %s.", diskspace.Size(d.AvailableBytes), diskspace.Size(d.TotalBytes))
		}
		worstDisk = &d
	}
	for _, l := range loops {
		if archivedLoop(l) || l.DiskSpace == nil {
			continue
		}
		lvl := l.DiskSpace.Level
		if lvl == diskspace.Critical {
			out.Disk.CriticalVolumes++
		} else if lvl == diskspace.Low {
			out.Disk.LowVolumes++
		}
		if worstDisk == nil || diskRank[lvl] > diskRank[worstDisk.Level] || (lvl == worstDisk.Level && l.DiskSpace.AvailableBytes > 0 && (worstDisk.AvailableBytes == 0 || l.DiskSpace.AvailableBytes < worstDisk.AvailableBytes)) {
			d := studioHostDisk{
				Level:          lvl,
				AvailableBytes: l.DiskSpace.AvailableBytes,
				TotalBytes:     l.DiskSpace.TotalBytes,
				Message:        safeDiskSentence(lvl, l.DiskSpace.AvailableBytes, l.DiskSpace.TotalBytes),
			}
			worstDisk = &d
		}
	}
	if worstDisk != nil {
		out.Disk.Level = worstDisk.Level
		out.Disk.AvailableBytes = worstDisk.AvailableBytes
		out.Disk.TotalBytes = worstDisk.TotalBytes
		out.Disk.Message = worstDisk.Message
	}
	if out.Disk.Level == diskspace.Critical || out.Disk.Level == diskspace.Low {
		if out.Disk.Message != "" {
			addLine(out.Disk.Message)
		}
	}

	for _, n := range extra {
		addLine(n.Text)
	}

	out.Notices = lines
	switch {
	case out.Session == "unavailable" || out.Disk.Level == diskspace.Critical:
		out.Level = "critical"
	case out.Disk.Level == diskspace.Low || out.Load.Level == hostcheck.LoadOverloaded || out.Load.Level == hostcheck.LoadHigh || out.Load.Deferred || len(extra) > 0:
		out.Level = "warning"
	case out.Load.Level == hostcheck.LoadOK || out.Disk.Level == diskspace.OK:
		out.Level = "ok"
	default:
		out.Level = "unknown"
	}
	if len(lines) > 0 {
		out.Message = strings.Join(lines, " ")
	}
	return out
}

func safeDiskSentence(level string, avail, total uint64) string {
	if total > 0 {
		r := diskspace.Reading{Available: avail, Total: total, Known: true}
		if s := r.Sentence(); s != "" {
			return capitalize(s) + "."
		}
	}
	if level == diskspace.Critical {
		return "The volume holding loop state is nearly full."
	}
	if level == diskspace.Low {
		return "The volume holding loop state is filling."
	}
	return ""
}

func studioNotifyIsQuiet(st *notifyState) bool {
	if st == nil {
		return false
	}
	for _, k := range noticeKinds {
		if k == noticeNeedsYou {
			continue
		}
		if st.Kinds[k] {
			return false
		}
	}
	return true
}

func studioNotificationStateDigest(dir string, now time.Time) string {
	st := readNotifyState(dir, now)
	var b strings.Builder
	fmt.Fprintf(&b, "browser=%v\n", st.Browser)
	for _, k := range noticeKinds {
		fmt.Fprintf(&b, "%s=%v\n", k, st.Kinds[k])
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func studioReportPresetName(format, scheme string) string {
	if label, ok := studioReportPresetLabels[format]; ok {
		return label
	}
	if format != "" {
		return format
	}
	if scheme != "" {
		return scheme
	}
	return "Webhook"
}

func readStudioNotificationChannels(registryDir, tgDir string) ([]studioNotificationChannel, int) {
	channels := []studioNotificationChannel{}
	if dir, err := registryDirectory(registryDir); err == nil {
		if f, err := registry.Load(dir); err == nil {
			for _, e := range f.Entries {
				if arch, aerr := control.LoadArchive(e.StateDir); aerr == nil && arch != nil {
					if ctrl, cerr := control.Load(e.StateDir); cerr == nil && control.Archived(arch, ctrl) {
						continue
					}
				}
				cfg, err := config.Load(e.ConfigPath)
				if err != nil || cfg.Loop.Report == nil {
					continue
				}
				r := cfg.Loop.Report
				events := append([]string(nil), r.Events...)
				sort.Strings(events)
				if events == nil {
					events = []string{}
				}
				loopLabel := e.Loop
				if noticeSlugIsThreadID(loopLabel) {
					loopLabel = "A loop"
				}
				channels = append(channels, studioNotificationChannel{
					Name:    studioReportPresetName(r.Format, r.Scheme),
					Preset:  r.Format,
					Scheme:  r.Scheme,
					Scope:   "loop",
					Loop:    loopLabel,
					Enabled: true,
					Events:  events,
				})
			}
		}
	}

	resolvedTG := tgDir
	if resolvedTG == "" {
		if d, err := awayTelegramDir(); err == nil {
			resolvedTG = d
		}
	}
	if resolvedTG != "" {
		if notices := telegram.InspectNotices(resolvedTG); notices.State != telegram.NoticesNotSetUp {
			rec, _, _ := telegram.LoadPairing(resolvedTG)
			mode := rec.Mode
			if mode == "" {
				mode = telegram.ModeAlerts
			}
			channels = append(channels, studioNotificationChannel{
				Name:    "Telegram",
				Preset:  "telegram",
				Scheme:  "telegram-bot",
				Scope:   "device",
				Mode:    mode,
				Enabled: !notices.Broken(),
				Events:  []string{"alerts"},
			})
		}
	}

	sort.Slice(channels, func(i, j int) bool {
		if channels[i].Scope != channels[j].Scope {
			return channels[i].Scope < channels[j].Scope
		}
		if channels[i].Loop != channels[j].Loop {
			return channels[i].Loop < channels[j].Loop
		}
		if channels[i].Preset != channels[j].Preset {
			return channels[i].Preset < channels[j].Preset
		}
		return channels[i].Name < channels[j].Name
	})

	omitted := 0
	if len(channels) > studioMaxNotificationChannels {
		omitted = len(channels) - studioMaxNotificationChannels
		channels = channels[:studioMaxNotificationChannels]
	}
	return channels, omitted
}

func readStudioActiveLoopDisks(registryDir string) []dockLoop {
	dir, err := registryDirectory(registryDir)
	if err != nil {
		return nil
	}
	f, err := registry.Load(dir)
	if err != nil {
		return nil
	}
	var out []dockLoop
	for _, e := range f.Entries {
		if arch, aerr := control.LoadArchive(e.StateDir); aerr == nil && arch != nil {
			if ctrl, cerr := control.Load(e.StateDir); cerr == nil && control.Archived(arch, ctrl) {
				continue
			}
		}
		if d := describeDiskSpace(e.StateDir); d.lowDisk() {
			out = append(out, dockLoop{
				Name:      e.Loop,
				DiskSpace: &dockDiskSpace{Level: d.Level, AvailableBytes: d.AvailableBytes, TotalBytes: d.TotalBytes},
			})
		}
	}
	return out
}

func (s *studioAPI) settingsTelegramDir() (string, error) {
	if s.telegramDir != "" {
		return s.telegramDir, nil
	}
	return awayTelegramDir()
}

func (s *studioAPI) settingsDoc(ctx context.Context, remoteMode, canEdit, identifiersShown bool) studioSettingsDocument {
	now := time.Now().UTC()
	if s.reader != nil {
		now = s.reader.clock().UTC()
	}
	h := readHost(ctx)
	panelDir := ""
	registryDir := ""
	var stateDir string
	if s.reader != nil {
		panelDir = panelClientsDir(s.reader.panelDir)
		registryDir = s.reader.directory
		stateDir = panelDir
		if stateDir == "" {
			stateDir = registryDir
		}
	}
	if stateDir == "" {
		if d, err := userdir.State(); err == nil {
			stateDir = d
		}
	}
	var disk *diskSpaceStatus
	if stateDir != "" {
		d := describeDiskSpace(stateDir)
		disk = &d
	}
	loops := readStudioActiveLoopDisks(registryDir)
	telegramProblem := ""
	if dir, err := s.settingsTelegramDir(); err == nil {
		for _, n := range telegramHostNotices(telegram.InspectNotices(dir), now) {
			telegramProblem = n.Text
		}
	}
	host := buildStudioHostNotice(&h, loops, disk, now)

	nst := readNotifyState(panelDir, now)
	kinds := make([]studioNotificationKind, 0, len(noticeKinds))
	for _, k := range noticeKinds {
		label := studioNoticeKindLabels[k]
		if label == "" {
			label = k
		}
		kinds = append(kinds, studioNotificationKind{
			Kind:      k,
			Label:     label,
			Enabled:   nst.Kinds[k],
			DefaultOn: noticeDefaultOn[k],
		})
	}
	channels, omitted := readStudioNotificationChannels(registryDir, s.telegramDir)

	identifiers := studioIdentifiersSettings{
		Shown:        identifiersShown,
		DefaultShown: false,
		CanRequest:   true,
		QueryParam:   "identifiers=1",
		AppliesTo: []string{
			studioSnapshotPath, studioEventsPath, studioSkillsPath, studioSchedulesPath,
			studioRoutesPath, studioRoutesPreviewPath, studioApprovalsPath, studioAwayPath,
			studioWorkPrefix + "<key>/diagnostics", studioWorkPrefix + "<key>/lanes/<lane>",
		},
		WithheldSummary: "Showing identifiers in this tab lets you request loop activity and saved PR details. It can reveal this device's name, work folders, prompt file paths, route and account IDs, limit labels, handoff details and Away file names. Recent notices and this browser’s notifications then name their loops. Only a person who can start Away can see question text.\n\n" +
			"Local Studio already shows lane titles and hold notes. If you can edit routes, it requests route and account IDs even with identifiers hidden. Checkpoint & handoff requests them too, to list routes by name.\n\n" +
			"Opening a Looptender lane can load its recorded transcript with either setting. In a personal session, it can also load code changes and route and account details before you select Diff & PR.",
	}
	if remoteMode {
		identifiers = studioIdentifiersSettings{
			Shown:           false,
			DefaultShown:    false,
			CanRequest:      false,
			AppliesTo:       []string{},
			WithheldSummary: "You can’t turn on identifiers remotely. Even with identifiers hidden, opening a Looptender lane can load its recorded transcript, code changes and route and account details before you select Diff & PR. BB transcripts stay in BB.",
		}
	}

	return studioSettingsDocument{
		SchemaVersion: studioSchemaVersion,
		ReadAt:        now,
		Remote:        remoteMode,
		CanEdit:       canEdit,
		Host:          host,
		Notifications: studioNotificationSummary{
			Browser:  nst.Browser,
			Quiet:    studioNotifyIsQuiet(nst),
			Menu:     nst.Menu,
			Kinds:    kinds,
			Channels: channels,
			Omitted:  omitted,
			Problem:  telegramProblem,
		},
		Identifiers: identifiers,
	}
}

func (s *studioAPI) serveSettingsGet(w http.ResponseWriter, r *http.Request, h *panelHandler, session string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "refused", http.StatusMethodNotAllowed)
		return
	}
	canEdit := h != nil && h.changes != nil && !h.changes.controlsOnly && h.changes.isPersonStudioSession(session)
	identifiers := r.URL.Query().Get("identifiers") == "1"
	doc := s.settingsDoc(r.Context(), false, canEdit, identifiers)
	if h != nil && h.changes != nil {
		doc.MenuLogin = studioMenuLogin(h.changes.settingsPanelDir(), true, doc.ReadAt)
	} else if s.reader != nil {
		doc.MenuLogin = studioMenuLogin(panelClientsDir(s.reader.panelDir), false, doc.ReadAt)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(doc)
}

func decodeStudioSettingsRequest(body io.Reader, prepare bool) (studioSettingsActionRequest, bool) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return studioSettingsActionRequest{}, false
	}
	var req studioSettingsActionRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || d.Decode(new(any)) != io.EOF {
		return studioSettingsActionRequest{}, false
	}
	switch req.Action {
	case studioActionSetNotifyKind:
		if prepare {
			if !notifyKindKnown(req.Kind) || req.Enabled == nil {
				return studioSettingsActionRequest{}, false
			}
		} else {
			if req.Kind != "" || req.Enabled != nil {
				return studioSettingsActionRequest{}, false
			}
		}
		return req, true
	case studioActionMenuLoginNotNow:
		if req.Kind != "" || req.Enabled != nil {
			return studioSettingsActionRequest{}, false
		}
		return req, true
	case studioActionSetBrowserNotify, studioActionSetQuietNotify, studioActionSetMenuLogin:
		if prepare {
			if req.Kind != "" || req.Enabled == nil {
				return studioSettingsActionRequest{}, false
			}
		} else {
			if req.Kind != "" || req.Enabled != nil {
				return studioSettingsActionRequest{}, false
			}
		}
		return req, true
	default:
		return studioSettingsActionRequest{}, false
	}
}

func setNotifyQuiet(dir string, quiet bool, now time.Time) error {
	var s notifySettings
	notifyRead(dir, notifySettingsFile, &s)
	s.Version, s.UpdatedAt = 1, now.UTC()
	if s.Kinds == nil {
		s.Kinds = map[string]bool{}
	}
	for _, k := range noticeKinds {
		if quiet {
			s.Kinds[k] = k == noticeNeedsYou
		} else {
			s.Kinds[k] = noticeDefaultOn[k]
		}
	}
	return notifyWrite(dir, notifySettingsFile, s)
}

func (c *panelChanges) settingsPanelDir() string {
	if c.reader != nil {
		return panelClientsDir(c.reader.panelDir)
	}
	return panelClientsDir("")
}

func (c *panelChanges) serveStudioSettings(w http.ResponseWriter, r *http.Request, rest, session string) {
	step := strings.TrimPrefix(rest, studioSettingsPrefix)
	if r.Method != http.MethodPost || (step != "prepare" && step != "confirm") {
		http.NotFound(w, r)
		return
	}
	req, ok := decodeStudioSettingsRequest(http.MaxBytesReader(w, r.Body, panelMaxBody), step == "prepare")
	value := r.Header.Get(panelFormHeader)
	menuLoginOff := ok && req.Action == studioActionSetMenuLogin
	if menuLoginOff && step == "prepare" {
		menuLoginOff = !*req.Enabled
	} else if menuLoginOff {
		menuLoginOff = c.pendingMenuLoginOff(session, value)
	}
	if !menuLoginOff {
		if !c.isPersonStudioSession(session) && c.controlsOnly {
			reason := c.nonPersonSessionReason(session)
			if reason == "" {
				reason = "this Studio session does not carry person authority; open Studio from a plain terminal or relaunch LooptenderMenu from Finder"
			}
			http.Error(w, "refused: "+reason, http.StatusForbidden)
			return
		}
		if !c.isPersonStudioSession(session) {
			http.Error(w, c.studioStrictPersonRefusal(session, "Settings changes require a person's own local Studio session."), http.StatusForbidden)
			return
		}
		if c.controlsOnly {
			http.Error(w, "refused: this Studio session only allows loop controls (pause, stop, resume); restart with looptender panel --allow-changes --studio for settings changes", http.StatusForbidden)
			return
		}
	}
	if !ok {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	var reply panelChangeReply
	if step == "prepare" {
		want := c.prepareValue(session)
		if len(value) != len(want) || subtle.ConstantTimeCompare([]byte(value), []byte(want)) != 1 {
			http.Error(w, "refused", http.StatusForbidden)
			return
		}
		reply = c.prepareStudioSettings(session, req)
	} else {
		reply = c.confirmStudioSettings(session, req.Action, value)
	}
	reply.SchemaVersion = studioSchemaVersion
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(reply)
}

func (c *panelChanges) prepareStudioSettings(session string, req studioSettingsActionRequest) panelChangeReply {
	now := c.now()
	dir := c.settingsPanelDir()
	if studioMenuLoginAction(req.Action) {
		return c.prepareStudioMenuLogin(session, req, dir, now)
	}
	st := readNotifyState(dir, now)
	digest := studioNotificationStateDigest(dir, now)
	enabled := *req.Enabled

	var title, confirmLabel string
	var lines []dockText
	var before bool

	switch req.Action {
	case studioActionSetNotifyKind:
		before = st.Kinds[req.Kind]
		label := studioNoticeKindLabels[req.Kind]
		if label == "" {
			label = req.Kind
		}
		if enabled {
			title = "Enable " + label + " notices"
			confirmLabel = "Enable"
			lines = []dockText{txt("Turn on " + label + " notices in local Studio settings.")}
		} else {
			title = "Mute " + label + " notices"
			confirmLabel = "Mute"
			lines = []dockText{txt("Turn off " + label + " notices in local Studio settings.")}
		}
	case studioActionSetBrowserNotify:
		before = st.Browser
		if enabled {
			title = "Enable browser notifications"
			confirmLabel = "Enable"
			lines = []dockText{txt("Allow browser notifications for enabled notice kinds in local Studio settings.")}
		} else {
			title = "Disable browser notifications"
			confirmLabel = "Disable"
			lines = []dockText{txt("Turn off browser notifications in local Studio settings.")}
		}
	case studioActionSetQuietNotify:
		before = studioNotifyIsQuiet(st)
		if enabled {
			title = "Enable quiet notifications"
			confirmLabel = "Enable quiet mode"
			lines = []dockText{txt("Mute non-urgent notice kinds and keep only Needs you notices enabled.")}
		} else {
			title = "Restore default notifications"
			confirmLabel = "Restore defaults"
			lines = []dockText{txt("Restore the default notice kinds (Needs you, Usage limits, Supervisor stopped, Host load and session).")}
		}
	default:
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "Unknown settings action. Nothing was changed."}}
	}

	token, err := panelRandom(32)
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "unavailable", Text: "A review could not be created. Nothing was changed."}}
	}
	expires := now.Add(panelHoldFormTTL)
	c.keep(token, panelForm{
		session: session,
		key:     "studio-settings",
		action:  req.Action,
		digest:  digest,
		expires: expires,
		studioSettings: &panelStudioSettingsReview{
			action:        req.Action,
			kind:          req.Kind,
			enabled:       enabled,
			beforeDigest:  digest,
			beforeEnabled: before,
		},
	})
	return panelChangeReply{
		Preview: &panelPreview{
			Action:    req.Action,
			Key:       "settings",
			Title:     title,
			Lines:     lines,
			Confirm:   confirmLabel,
			Form:      token,
			ExpiresAt: expires,
			Lost:      "Your notification settings could not be updated.",
			Refused:   "The notification settings review expired or changed. Review again.",
		},
	}
}

func (c *panelChanges) confirmStudioSettings(session, action, token string) panelChangeReply {
	f, ok := c.take(token)
	now := c.now()
	if !ok || now.After(f.expires) || f.session != session || f.key != "studio-settings" || f.action != action || f.studioSettings == nil {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "This review has expired or was already used. Review again.", Retry: true}}
	}
	dir := c.settingsPanelDir()
	if studioMenuLoginAction(f.studioSettings.action) {
		return c.confirmStudioMenuLogin(session, f.studioSettings, dir, now)
	}
	if cur := studioNotificationStateDigest(dir, now); cur != f.studioSettings.beforeDigest {
		return panelChangeReply{Result: &panelResult{Outcome: "review_again", Text: "Notification settings changed since this review was prepared. Review again.", Retry: true}}
	}
	rev := f.studioSettings
	var err error
	var text string
	switch rev.action {
	case studioActionSetNotifyKind:
		err = setNotify(dir, rev.kind, nil, rev.enabled, now)
		label := studioNoticeKindLabels[rev.kind]
		if label == "" {
			label = rev.kind
		}
		if rev.enabled {
			text = label + " notices are now enabled."
		} else {
			text = label + " notices are now muted."
		}
	case studioActionSetBrowserNotify:
		b := rev.enabled
		err = setNotify(dir, "", &b, false, now)
		if rev.enabled {
			text = "Browser notifications are now enabled."
		} else {
			text = "Browser notifications are now disabled."
		}
	case studioActionSetQuietNotify:
		err = setNotifyQuiet(dir, rev.enabled, now)
		if rev.enabled {
			text = "Quiet notifications are now enabled (only Needs you notices stay on)."
		} else {
			text = "Default notification kinds have been restored."
		}
	default:
		return panelChangeReply{Result: &panelResult{Outcome: "refused", Text: "Unknown settings action. Nothing was changed."}}
	}
	if err != nil {
		return panelChangeReply{Result: &panelResult{Outcome: "failed", Text: "Notification settings could not be saved."}}
	}
	return panelChangeReply{Result: &panelResult{Outcome: "done", Text: text}}
}
