package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/cloud"
	"github.com/looptender/looptender/internal/coordname"
	"github.com/looptender/looptender/internal/userdir"
)

const cloudUsage = `usage: looptender cloud <command>

  status                 Show whether sending is on, the masking level and the last push
  preview [--masking L]  Print the exact JSON the next push would send; sends nothing
  last-payload           Print the exact bytes of the last push
  connect --url URL --github LOGIN [--name NAME] [--masking L] [--show-payload]
                         Connect this device to an online Studio service for the GitHub
                         account LOGIN (a person only, with the Touch ID or password check)
  on [--url URL] [--show-payload]
                         Turn sending back on for a connected device (a person only, with the check); after cloud.json was changed outside these commands, starts from masking counts and needs the service address typed again
  off                    Turn sending off; never asks for anything
  masking counts|masked|names
                         Change what loop rows carry; sending more needs a person and the check
  push                   Send once if due (a person only; on change at most every 5 minutes,
                         hourly otherwise)
  run                    Push whenever due until interrupted (a person only)
  disconnect             Delete this device at the service and its local secrets; never asks

Deleting the account and all its data happens only in a signed-in browser, at
<service>/account/delete.`

var (
	cloudDirFor     = func() (string, error) { return userdir.Config("cloud") }
	cloudSecretsFor = defaultCloudSecrets
	cloudPresence   = func() presenceChecker { return localPresence }
	cloudSnapshotOf = readCloudSnapshot
	cloudHTTP       = cloud.NewHTTPClient
	cloudLookupEnv  = os.LookupEnv
)

func defaultCloudSecrets(dir string) cloud.SecretStore {
	if runtime.GOOS == "darwin" {
		return cloud.KeychainStore{Account: "device", Run: cloud.RunSecurity}
	}
	return cloud.FileStore{Path: filepath.Join(dir, "device-secret")}
}

func readCloudSnapshot(ctx context.Context) ([]byte, error) {
	registryDir, err := registryDirectory("")
	if err != nil {
		return nil, err
	}
	reader := &dockReader{ctx: ctx, directory: registryDir, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon, accountsDir: panelAccountsDir}
	rctx, cancel := context.WithTimeout(ctx, dockReadTimeout)
	defer cancel()
	return cloudSnapshotJSON(reader.read(rctx, false))
}

func cloudSnapshotJSON(r dockReport) ([]byte, error) {
	s := withoutAsLimit(buildStudioSnapshot(r, ""))
	for i := range s.Loops {
		s.Loops[i].Name = cloudLoopName(s.Loops[i].Name, s.Loops[i].InternalName)
	}
	return json.Marshal(s)
}

var cloudCoordinatorMark = strings.ToLower(strings.TrimSpace(coordname.Separator) + " " + coordname.Role)

func cloudLoopName(name, loopID string) string {
	if strings.Contains(strings.Join(strings.Fields(strings.ToLower(name)), " "), cloudCoordinatorMark) {
		return loopID
	}
	return name
}

func cloudPersonRefusal() string {
	for _, k := range completionMarkers {
		if _, ok := cloudLookupEnv(k); ok {
			return "refused: this runs in an agent, a BB thread or a supervised session (" + k + " is set); a person runs it from their own terminal"
		}
	}
	return ""
}

func cloudCommand(e env, args []string) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprintln(e.stdout, cloudUsage)
		return exitOK
	}
	dirPath, err := cloudDirFor()
	if err != nil {
		e.errf("cloud: no user configuration directory")
		return exitFailed
	}
	c := cloudCtx{env: e, dir: cloud.Dir{Path: dirPath}, secrets: cloudSecretsFor(dirPath)}
	sub, rest := args[0], args[1:]
	switch sub {
	case "status":
		return c.status(rest)
	case "preview":
		return c.preview(rest)
	case "last-payload":
		return c.lastPayload(rest)
	case "connect":
		return c.connect(rest)
	case "on":
		return c.on(rest)
	case "off":
		return c.off(rest)
	case "masking":
		return c.masking(rest)
	case "push":
		return c.push(rest, false)
	case "run":
		return c.push(rest, true)
	case "disconnect":
		return c.disconnect(rest)
	}
	e.errf("%s", cloudUsage)
	return exitUsage
}

type cloudCtx struct {
	env
	dir     cloud.Dir
	secrets cloud.SecretStore
}

func (c cloudCtx) flags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("cloud "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func (c cloudCtx) parse(fs *flag.FlagSet, args []string) bool {
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		c.errf("%s", cloudUsage)
		return false
	}
	return true
}

func (c cloudCtx) client(base string) cloud.Client {
	return cloud.Client{BaseURL: base, HTTP: cloudHTTP()}
}

func (c cloudCtx) status(args []string) int {
	fs := c.flags("status")
	asJSON := fs.Bool("json", false, "")
	if !c.parse(fs, args) {
		return exitUsage
	}
	s, err := c.dir.LoadSettings()
	if err != nil {
		c.errf("cloud: %v", err)
		return exitFailed
	}
	st, err := c.dir.LoadStatus()
	if err != nil {
		c.errf("cloud: %v", err)
		return exitFailed
	}
	if *asJSON {
		_ = json.NewEncoder(c.stdout).Encode(map[string]any{"settings": s, "status": st})
		return exitOK
	}
	tampered := false
	secrets, secretsErr := c.secrets.Load()
	if secretsErr == nil {
		_, ok := s.Checked(secrets.LoopSecret)
		tampered = !ok && (s.Enabled || s.Seal != "")
	}
	state := "off"
	if s.Enabled && !tampered {
		state = "on"
	}
	fmt.Fprintf(c.stdout, "Online Studio sending: %s\nMasking: %s\n", state, s.Masking)
	if secretsErr != nil && !errors.Is(secretsErr, cloud.ErrNoSecrets) {
		fmt.Fprintf(c.stdout, "These settings could not be checked: %v\n", secretsErr)
	}
	if s.BaseURL != "" {
		fmt.Fprintf(c.stdout, "Service: %s\n", s.BaseURL)
	}
	if !st.LastAttemptAt.IsZero() {
		fmt.Fprintf(c.stdout, "Last push: %s, %s\n", st.LastAttemptAt.Format(time.RFC3339), st.Result)
	}
	if st.Note != "" {
		fmt.Fprintln(c.stdout, st.Note)
	}
	if tampered {
		fmt.Fprintln(c.stdout, settingsChangedNote)
	}
	if len(st.IgnoredFields) > 0 {
		fmt.Fprintf(c.stdout, "The service's last answer carried fields this client ignores: %v\n", st.IgnoredFields)
	}
	return exitOK
}

func (c cloudCtx) buildPreview(ctx context.Context, s cloud.Settings, m cloud.Masking) ([]byte, error) {
	secrets, err := c.secrets.Load()
	deviceID := s.DeviceID
	if err != nil || deviceID == "" {
		_, loop, kerr := cloud.NewDeviceKeys()
		if kerr != nil {
			return nil, kerr
		}
		secrets = cloud.DeviceSecrets{LoopSecret: loop}
		deviceID = "00000000-0000-4000-8000-000000000000"
	}
	raw, err := cloudSnapshotOf(ctx)
	if err != nil {
		return nil, err
	}
	snap, err := cloud.ParseSnapshot(raw)
	if err != nil {
		return nil, err
	}
	snap.Build = dockBuildLabel(version)
	st, err := c.dir.LoadStatus()
	if err != nil {
		return nil, err
	}
	p, err := cloud.Build(snap, cloud.Device{ID: deviceID, Name: s.DeviceName, OS: runtime.GOOS, LoopSecret: secrets.LoopSecret, Numbers: &st.LoopNumbers}, m, time.Now())
	if err != nil {
		return nil, err
	}
	return cloud.Encode(p)
}

func (c cloudCtx) preview(args []string) int {
	fs := c.flags("preview")
	level := fs.String("masking", "", "")
	if !c.parse(fs, args) {
		return exitUsage
	}
	s, err := c.dir.LoadSettings()
	if err != nil {
		c.errf("cloud: %v", err)
		return exitFailed
	}
	m := s.Masking
	if *level != "" {
		m = cloud.Masking(*level)
	}
	body, err := c.buildPreview(c.ctx, s, m)
	if err != nil {
		c.errf("cloud preview: %v", err)
		return exitFailed
	}
	fmt.Fprintf(c.stdout, "%s\n", body)
	return exitOK
}

func (c cloudCtx) lastPayload(args []string) int {
	if !c.parse(c.flags("last-payload"), args) {
		return exitUsage
	}
	b, err := c.dir.LastPayload()
	if errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(c.stdout, "Nothing has been sent from this device.")
		return exitOK
	}
	if err != nil {
		c.errf("cloud: %v", err)
		return exitFailed
	}
	fmt.Fprintf(c.stdout, "%s\n", b)
	return exitOK
}

func (c cloudCtx) presenceFor(action string) (cloud.Confirm, error) {
	p := cloudPresence()
	if err := p.Available(); err != nil {
		return nil, fmt.Errorf("sending data off this machine needs the operating system's Touch ID or password check, and its helper is not installed or not usable here (%v); nothing was changed", err)
	}
	return func(ctx context.Context, digest string, _ []byte, account string) error {
		reason := "looptender: " + action
		if account != "" {
			reason += " for GitHub account " + account
		}
		fmt.Fprintf(c.stdout, "\nConfirm with Touch ID or your password in the window that opens now, within %s. Nothing is sent until you do.\n", cloudPresenceWait())
		return cloudPresenceError(confirmPresenceFor(ctx, p, digest, reason+" (payload "+digest[:16]+")", time.Now))
	}, nil
}

func cloudPresenceWait() string {
	return fmt.Sprintf("%d minutes", int(presenceTTL/time.Minute))
}

func cloudPresenceError(err error) error {
	var declined presenceDeclined
	switch {
	case err == nil:
		return nil
	case errors.As(err, &declined) && declined.outcome == "cancelled":
		return errors.New("you cancelled the Touch ID or password window, so nothing was changed")
	case errors.As(err, &declined) && declined.outcome == "unavailable":
		return errors.New("Touch ID and the password check are not available on this Mac right now, so nothing was changed")
	case errors.As(err, &declined):
		return errors.New("the Touch ID or password check did not succeed, so nothing was changed")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, errPresenceExpired):
		return fmt.Errorf("the Touch ID or password window was not answered within %s, so nothing was changed; run the command again and answer the window", cloudPresenceWait())
	default:
		return err
	}
}

func (c cloudCtx) connect(args []string) int {
	fs := c.flags("connect")
	base := fs.String("url", "", "")
	name := fs.String("name", "", "")
	login := fs.String("github", "", "")
	level := fs.String("masking", string(cloud.MaskOrdinal), "")
	show := fs.Bool("show-payload", false, "")
	if !c.parse(fs, args) || *base == "" || !cloud.LoginPattern.MatchString(*login) {
		c.errf("usage: looptender cloud connect --url URL --github LOGIN [--name NAME] [--masking counts|masked|names] [--show-payload]")
		return exitUsage
	}
	if why := cloudPersonRefusal(); why != "" {
		c.errf("cloud connect: %s", why)
		return exitFailed
	}
	url, err := cloud.CheckBaseURL(*base)
	if err != nil {
		c.errf("cloud connect: %v", err)
		return exitUsage
	}
	confirm, err := c.presenceFor("send this device's loop state to " + url)
	if err != nil {
		c.errf("cloud connect: %v", err)
		return exitFailed
	}
	conn := cloud.Connector{Dir: c.dir, Secrets: c.secrets, Client: c.client(url), Snapshot: cloudSnapshotOf, Now: time.Now,
		Sleep: sleepCtx, Out: c.stdout, OS: runtime.GOOS, Build: dockBuildLabel(version), Confirm: confirm, ShowPayload: *show}
	if err := conn.Connect(c.ctx, *name, cloud.Masking(*level), *login); err != nil {
		c.errf("cloud connect: %v", err)
		return exitFailed
	}
	fmt.Fprintln(c.stdout, "Connected. Sending is on; `looptender cloud off` stops it and never asks for anything.")
	return exitOK
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c cloudCtx) on(args []string) int {
	fs := c.flags("on")
	typed := fs.String("url", "", "")
	show := fs.Bool("show-payload", false, "")
	if !c.parse(fs, args) {
		return exitUsage
	}
	if why := cloudPersonRefusal(); why != "" {
		c.errf("cloud on: %s", why)
		return exitFailed
	}
	s, err := c.dir.LoadSettings()
	if err != nil {
		c.errf("cloud on: %v", err)
		return exitFailed
	}
	secrets, err := c.secrets.Load()
	if err != nil && !errors.Is(err, cloud.ErrNoSecrets) {
		c.errf("cloud on: %v; nothing was changed", err)
		return exitFailed
	}
	if err != nil || s.DeviceID == "" || s.BaseURL == "" {
		c.errf("cloud on: this device is not connected; use `looptender cloud connect`")
		return exitFailed
	}
	checked, sealed := s.Checked(secrets.LoopSecret)
	if sealed && s.Enabled {
		fmt.Fprintln(c.stdout, "Sending is already on.")
		return exitOK
	}
	if sealed && *typed != "" && *typed != s.BaseURL {
		c.errf("cloud on: the service address changes only with `looptender cloud connect`")
		return exitUsage
	}
	if !sealed {
		if *typed == "" {
			c.errf("cloud on: %s", settingsChangedNote)
			return exitUsage
		}
		url, err := cloud.CheckBaseURL(*typed)
		if err != nil {
			c.errf("cloud on: %v", err)
			return exitUsage
		}
		checked.BaseURL = url
		s = checked
	}
	if err := c.confirmPreview(s, s.Masking, "turn on sending this device's loop state to "+s.BaseURL, *show); err != nil {
		c.errf("cloud on: %v", err)
		return exitFailed
	}
	s.Enabled = true
	if err := c.dir.SaveSealed(s, secrets.LoopSecret); err != nil {
		c.errf("cloud on: %v", err)
		return exitFailed
	}
	fmt.Fprintln(c.stdout, "Sending is on.")
	return exitOK
}

func (c cloudCtx) confirmPreview(s cloud.Settings, m cloud.Masking, action string, show bool) error {
	confirm, err := c.presenceFor(action)
	if err != nil {
		return err
	}
	body, err := c.buildPreview(c.ctx, s, m)
	if err != nil {
		return err
	}
	summary, err := cloud.Describe(body, m)
	if err != nil {
		return err
	}
	fmt.Fprint(c.stdout, summary)
	if show {
		fmt.Fprintf(c.stdout, "The full payload:\n%s\n", body)
	} else {
		fmt.Fprintf(c.stdout, "  The full payload: looptender cloud preview --masking %s\n", m)
	}
	sum := sha256.Sum256(body)
	return confirm(c.ctx, hex.EncodeToString(sum[:]), body, s.Login)
}

const settingsChangedNote = "cloud.json was changed outside the looptender cloud commands, so it is treated as off with masking counts and is not sealed again; `looptender cloud on --url URL`, with the service address typed again, asks before sending anything."

type checkedSettings struct {
	view   cloud.Settings
	key    []byte
	sealed bool
	note   bool
	unread error
}

func (c cloudCtx) loadChecked() (checkedSettings, error) {
	s, err := c.dir.LoadSettings()
	if err != nil {
		return checkedSettings{}, err
	}
	var key []byte
	secrets, err := c.secrets.Load()
	if err == nil {
		key = secrets.LoopSecret
	}
	if errors.Is(err, cloud.ErrNoSecrets) {
		err = nil
	}
	view, sealed := s.Checked(key)
	return checkedSettings{view: view, key: key, sealed: sealed, note: !sealed && key != nil && (s.Enabled || s.Seal != ""), unread: err}, nil
}

func (c cloudCtx) saveChecked(cs checkedSettings) error {
	if cs.sealed {
		return c.dir.SaveSealed(cs.view, cs.key)
	}
	cs.view.Enabled = false
	return c.dir.SaveSettings(cs.view)
}

func maskingRank(m cloud.Masking) int {
	switch m {
	case cloud.MaskCounts:
		return 0
	case cloud.MaskOrdinal:
		return 1
	default:
		return 2
	}
}

func (c cloudCtx) off(args []string) int {
	if !c.parse(c.flags("off"), args) {
		return exitUsage
	}
	cs, err := c.loadChecked()
	if err != nil {
		cs = checkedSettings{view: cloud.DefaultSettings()}
	}
	cs.view.Enabled = false
	if err := c.saveChecked(cs); err != nil {
		c.errf("cloud off: %v", err)
		return exitFailed
	}
	if cs.note {
		fmt.Fprintln(c.stdout, settingsChangedNote)
	}
	told, err := cloud.TellOff(c.ctx, c.dir, c.secrets, func(base string) cloud.OffDoer { return c.client(base) }, time.Now())
	fmt.Fprintln(c.stdout, cloudOffSentence(told, err))
	return exitOK
}

func cloudOffSentence(told cloud.OffTold, err error) string {
	const off = "Sending is off. Nothing more leaves this device"
	why := ""
	if err != nil {
		why = " (" + err.Error() + ")"
	}
	switch told {
	case cloud.OffAccepted:
		return off + "; the online Studio was told, and it no longer keeps this device's loops."
	case cloud.OffRevoked:
		return off + ". The service no longer knew this device, so its online Studio secrets were deleted here."
	case cloud.OffNotAccepted, cloud.OffUnreachable, cloud.OffNotSent:
		return off + ". The online Studio could not be told" + why + ", so it shows the last state it received until that goes stale; run `looptender cloud off` again to tell it."
	case cloud.OffUnsealed:
		return off + ". cloud.json was changed outside the looptender cloud commands, so the online Studio was not told and shows the last state it received until that goes stale; reconnect with `looptender cloud on --url URL` to be able to tell it."
	default:
		return off + "."
	}
}

func (c cloudCtx) masking(args []string) int {
	if len(args) != 1 || !cloud.Masking(args[0]).Valid() {
		c.errf("usage: looptender cloud masking counts|masked|names")
		return exitUsage
	}
	m := cloud.Masking(args[0])
	cs, err := c.loadChecked()
	if err != nil {
		c.errf("cloud masking: %v", err)
		return exitFailed
	}
	if cs.unread != nil {
		c.errf("cloud masking: %v; nothing was changed", cs.unread)
		return exitFailed
	}
	s := cs.view
	if cs.note {
		fmt.Fprintln(c.stdout, settingsChangedNote)
	}
	if maskingRank(m) > maskingRank(s.Masking) {
		if why := cloudPersonRefusal(); why != "" {
			c.errf("cloud masking: %s", why)
			return exitFailed
		}
		to := "this machine's online Studio settings"
		if s.BaseURL != "" {
			to = s.BaseURL
		}
		if err := c.confirmPreview(s, m, "send more about loops ("+string(m)+") to "+to, false); err != nil {
			c.errf("cloud masking: %v", err)
			return exitFailed
		}
	}
	cs.view.Masking = m
	if err := c.saveChecked(cs); err != nil {
		c.errf("cloud masking: %v", err)
		return exitFailed
	}
	fmt.Fprintf(c.stdout, "Masking: %s\n", m)
	return exitOK
}

func (c cloudCtx) push(args []string, repeat bool) int {
	if !c.parse(c.flags("push"), args) {
		return exitUsage
	}
	if why := cloudPersonRefusal(); why != "" {
		c.errf("cloud push: %s", why)
		return exitFailed
	}
	s, err := c.dir.LoadSettings()
	if err != nil {
		c.errf("cloud push: %v", err)
		return exitFailed
	}
	sender := cloud.Sender{Dir: c.dir, Secrets: c.secrets, Snapshot: cloudSnapshotOf, Now: time.Now, OS: runtime.GOOS, Build: dockBuildLabel(version),
		HTTP: func() cloud.ClientDoer { return c.client(s.BaseURL) }}
	last := ""
	for {
		out, err := sender.PushOnce(c.ctx)
		if err != nil {
			c.errf("cloud push: %v", err)
			if !repeat {
				return exitFailed
			}
		}
		line := cloudOutcomeSentence(out)
		if !repeat || line != last {
			fmt.Fprintln(c.stdout, line)
			last = line
		}
		if !repeat || out.Due == cloud.DueOff {
			return exitOK
		}
		if err := sleepCtx(c.ctx, time.Minute); err != nil {
			return exitOK
		}
		if s, err = c.dir.LoadSettings(); err != nil {
			c.errf("cloud push: %v", err)
			return exitFailed
		}
	}
}

func cloudOutcomeSentence(out cloud.Outcome) string {
	note := ""
	if out.Note != "" {
		note = " " + out.Note
	}
	retry := ""
	if !out.RetryAt.IsZero() {
		retry = " Next try after " + out.RetryAt.Local().Format("15:04") + "."
	}
	switch out.Due {
	case cloud.DueOff:
		return "Sending is off, so nothing was sent. `looptender cloud on` turns it back on." + note
	case cloud.DueWaiting:
		return "Nothing sent: waiting after the service's last answer." + retry + note
	case cloud.DueTooSoon:
		return "Nothing sent: the last attempt was under 5 minutes ago."
	case cloud.DueUnchanged:
		return "Nothing sent: nothing changed since the last push, and the hourly heartbeat is not due yet."
	}
	what := "this device's loop state"
	if out.Due == cloud.DueHeartbeat {
		what = "the hourly heartbeat"
	}
	switch out.Result {
	case "accepted":
		return "Sent " + what + "; the service accepted it."
	case "revoked", "paused", "refused":
		return "Not sent:" + note
	case "refused_locally":
		return "Not sent: this client refused to send it." + note
	case "failed":
		return "Not sent:" + note + retry
	default:
		return "Push result " + out.Result + "." + note
	}
}

func (c cloudCtx) disconnect(args []string) int {
	if !c.parse(c.flags("disconnect"), args) {
		return exitUsage
	}
	s, _ := c.dir.LoadSettings()
	ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
	defer cancel()
	note, err := cloud.Disconnect(ctx, c.dir, c.secrets, c.client(s.BaseURL))
	if err != nil {
		c.errf("cloud disconnect: %v", err)
		return exitFailed
	}
	fmt.Fprintln(c.stdout, note)
	if s.BaseURL != "" {
		fmt.Fprintf(c.stdout, "To delete the account and all its data, sign in at %s/account/delete.\n", s.BaseURL)
	}
	return exitOK
}
