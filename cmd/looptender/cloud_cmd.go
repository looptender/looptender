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
	"time"

	"github.com/looptender/looptender/internal/cloud"
	"github.com/looptender/looptender/internal/userdir"
)

const cloudUsage = `usage: looptender cloud <command>

  status                 Show whether sending is on, the masking level and the last push
  preview [--masking L]  Print the exact JSON the next push would send; sends nothing
  last-payload           Print the exact bytes of the last push
  connect --url URL [--name NAME] [--masking L]
                         Connect this device to an online Studio service (a person only,
                         with the Touch ID or password check)
  on                     Turn sending back on for a connected device (a person only, with the check)
  off                    Turn sending off; never asks for anything
  masking counts|masked|names
                         Change what loop rows carry; names needs a person and the check
  push                   Send once if due (on change at most every 5 minutes, hourly otherwise)
  run                    Push whenever due until interrupted
  disconnect             Delete this device at the service and its local secrets; never asks
  delete-account --yes   Delete the account, its devices and all state at the service (a person only)`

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
	report := reader.read(rctx, false)
	return json.Marshal(buildStudioSnapshot(report, ""))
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
	case "delete-account":
		return c.deleteAccount(rest)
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
	state := "off"
	if s.Enabled {
		state = "on"
	}
	fmt.Fprintf(c.stdout, "Online Studio sending: %s\nMasking: %s\n", state, s.Masking)
	if s.BaseURL != "" {
		fmt.Fprintf(c.stdout, "Service: %s\n", s.BaseURL)
	}
	if !st.LastAttemptAt.IsZero() {
		fmt.Fprintf(c.stdout, "Last push: %s, %s\n", st.LastAttemptAt.Format(time.RFC3339), st.Result)
	}
	if st.Note != "" {
		fmt.Fprintln(c.stdout, st.Note)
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
	p, err := cloud.Build(snap, cloud.Device{ID: deviceID, Name: s.DeviceName, OS: runtime.GOOS, LoopSecret: secrets.LoopSecret}, m, time.Now())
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

func (c cloudCtx) presenceFor(action string) (func(ctx context.Context, digest string, preview []byte) error, error) {
	p := cloudPresence()
	if err := p.Available(); err != nil {
		return nil, fmt.Errorf("sending data off this machine needs the operating system's Touch ID or password check, and its helper is not installed or not usable here (%v); nothing was changed", err)
	}
	return func(ctx context.Context, digest string, _ []byte) error {
		return confirmPresenceFor(ctx, p, digest, "looptender: "+action+" (payload "+digest[:16]+")", time.Now)
	}, nil
}

func (c cloudCtx) connect(args []string) int {
	fs := c.flags("connect")
	base := fs.String("url", "", "")
	name := fs.String("name", "", "")
	level := fs.String("masking", string(cloud.MaskOrdinal), "")
	if !c.parse(fs, args) || *base == "" {
		c.errf("usage: looptender cloud connect --url URL [--name NAME] [--masking counts|masked|names]")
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
		Sleep: sleepCtx, Out: c.stdout, OS: runtime.GOOS, Build: dockBuildLabel(version), Confirm: confirm}
	if err := conn.Connect(c.ctx, *name, cloud.Masking(*level)); err != nil {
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
	if !c.parse(c.flags("on"), args) {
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
	if s.Enabled {
		fmt.Fprintln(c.stdout, "Sending is already on.")
		return exitOK
	}
	if _, err := c.secrets.Load(); err != nil || s.DeviceID == "" || s.BaseURL == "" {
		c.errf("cloud on: this device is not connected; use `looptender cloud connect`")
		return exitFailed
	}
	if err := c.confirmPreview(s, s.Masking, "turn on sending this device's loop state to "+s.BaseURL); err != nil {
		c.errf("cloud on: %v", err)
		return exitFailed
	}
	s.Enabled = true
	if err := c.dir.SaveSettings(s); err != nil {
		c.errf("cloud on: %v", err)
		return exitFailed
	}
	fmt.Fprintln(c.stdout, "Sending is on.")
	return exitOK
}

func (c cloudCtx) confirmPreview(s cloud.Settings, m cloud.Masking, action string) error {
	confirm, err := c.presenceFor(action)
	if err != nil {
		return err
	}
	body, err := c.buildPreview(c.ctx, s, m)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.stdout, "This is what the next push would send (masking: %s):\n%s\n", m, body)
	sum := sha256.Sum256(body)
	return confirm(c.ctx, hex.EncodeToString(sum[:]), body)
}

func (c cloudCtx) off(args []string) int {
	if !c.parse(c.flags("off"), args) {
		return exitUsage
	}
	s, err := c.dir.LoadSettings()
	if err != nil {
		s = cloud.DefaultSettings()
	}
	s.Enabled = false
	if err := c.dir.SaveSettings(s); err != nil {
		c.errf("cloud off: %v", err)
		return exitFailed
	}
	fmt.Fprintln(c.stdout, "Sending is off. Nothing more leaves this device.")
	return exitOK
}

func (c cloudCtx) masking(args []string) int {
	if len(args) != 1 || !cloud.Masking(args[0]).Valid() {
		c.errf("usage: looptender cloud masking counts|masked|names")
		return exitUsage
	}
	m := cloud.Masking(args[0])
	s, err := c.dir.LoadSettings()
	if err != nil {
		c.errf("cloud masking: %v", err)
		return exitFailed
	}
	if m == cloud.MaskNames && s.Masking != cloud.MaskNames {
		if why := cloudPersonRefusal(); why != "" {
			c.errf("cloud masking: %s", why)
			return exitFailed
		}
		if s.Enabled {
			if err := c.confirmPreview(s, m, "send loop and lane names to "+s.BaseURL); err != nil {
				c.errf("cloud masking: %v", err)
				return exitFailed
			}
		} else if _, err := c.presenceFor("send names"); err != nil {
			c.errf("cloud masking: %v", err)
			return exitFailed
		}
	}
	s.Masking = m
	if err := c.dir.SaveSettings(s); err != nil {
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
		line := string(out.Due) + " " + out.Result + " " + out.Note
		if !repeat || line != last {
			fmt.Fprintf(c.stdout, "%s: %s %s\n", out.Due, out.Result, out.Note)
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
	return exitOK
}

func (c cloudCtx) deleteAccount(args []string) int {
	fs := c.flags("delete-account")
	yes := fs.Bool("yes", false, "")
	if !c.parse(fs, args) || !*yes {
		c.errf("usage: looptender cloud delete-account --yes")
		return exitUsage
	}
	if why := cloudPersonRefusal(); why != "" {
		c.errf("cloud delete-account: %s", why)
		return exitFailed
	}
	s, err := c.dir.LoadSettings()
	if err != nil || s.BaseURL == "" || s.DeviceID == "" {
		c.errf("cloud delete-account: this device is not connected")
		return exitFailed
	}
	secrets, err := c.secrets.Load()
	if err != nil {
		c.errf("cloud delete-account: %v", err)
		return exitFailed
	}
	if err := c.client(s.BaseURL).DeleteAccount(c.ctx, secrets, s.DeviceID, time.Now()); err != nil {
		c.errf("cloud delete-account: %v", err)
		return exitFailed
	}
	s.Enabled, s.DeviceID = false, ""
	if err := errors.Join(c.dir.SaveSettings(s), c.secrets.Delete(), c.dir.Forget()); err != nil {
		c.errf("cloud delete-account: the account is deleted, but local cleanup failed: %v", err)
		return exitFailed
	}
	fmt.Fprintln(c.stdout, "The account, its devices and their state are deleted at the service. Sending is off. Local use is unaffected.")
	return exitOK
}
