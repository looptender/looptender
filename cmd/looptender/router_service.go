//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/heldport"
)

const routerServiceRecordName = "service-router.json"

type routerServiceHost struct {
	platform   string
	home       string
	executable string
	searchPath string
	uid        int
	configHome string
	linger     func() bool
	query      func(context.Context, ...string) ([]byte, int, error)
	run        func(context.Context, ...string) (int, error)
	portFree   func(int) bool
	program    func(int) string
}

func localRouterServiceHost() routerServiceHost {
	home, _ := os.UserHomeDir()
	exe, _ := launchExecutable()
	h := routerServiceHost{
		platform:   runtime.GOOS,
		home:       home,
		executable: exe,
		searchPath: os.Getenv("PATH"),
		uid:        os.Getuid(),
		configHome: os.Getenv("XDG_CONFIG_HOME"),
		linger:     lingerOn,
		query:      systemctlQuery,
		run:        launchctlRun,
		portFree:   loopbackPortFree,
	}
	if h.platform == "linux" {
		h.program = linuxProcessProgram
		h.run = func(ctx context.Context, args ...string) (int, error) {
			_, code, err := systemctlWithin(ctx, routerSystemctlLimit(args), args...)
			return code, err
		}
	}
	return h
}

func routerDefaultPort(uid int) int {
	if uid < 0 {
		uid = 0
	}
	return 28000 + uid%1000
}

func (h routerServiceHost) backend() string {
	if h.platform == "linux" {
		return "systemd"
	}
	return "launchd"
}

func (h routerServiceHost) definitionDir() string {
	if h.platform == "linux" {
		base := h.configHome
		if base == "" {
			base = filepath.Join(h.home, ".config")
		}
		return filepath.Join(base, "systemd", "user")
	}
	return filepath.Join(h.home, "Library", "LaunchAgents")
}

type routerServiceRecord struct {
	SchemaVersion   int    `json:"schemaVersion"`
	Backend         string `json:"backend"`
	UID             int    `json:"uid"`
	Dir             string `json:"dir"`
	Executable      string `json:"executable"`
	AccountsDir     string `json:"accountsDir,omitempty"`
	Port            int    `json:"port,omitempty"`
	Upstream        string `json:"upstream,omitempty"`
	TLS             bool   `json:"tls,omitempty"`
	HeldPort        bool   `json:"heldPort,omitempty"`
	CoreLabel       string `json:"coreLabel"`
	CoreDefinition  string `json:"coreDefinition"`
	FrontLabel      string `json:"frontLabel"`
	FrontDefinition string `json:"frontDefinition"`
	ExecutableStamp string `json:"executableStamp,omitempty"`
}

type routerServiceUnitStatus struct {
	Label             string `json:"label"`
	Definition        string `json:"definition"`
	DefinitionPresent bool   `json:"definitionPresent"`
	Registration      string `json:"registration"`
}

type routerServiceReport struct {
	Backend   string                  `json:"backend"`
	Operation string                  `json:"operation"`
	DryRun    bool                    `json:"dryRun"`
	Recorded  bool                    `json:"recorded"`
	Dir       string                  `json:"dir"`
	Answering bool                    `json:"answering"`
	FrontPort string                  `json:"frontPort,omitempty"`
	PortHeld  string                  `json:"portHeldBy,omitempty"`
	Lingering *bool                   `json:"lingering,omitempty"`
	Core      routerServiceUnitStatus `json:"core"`
	Front     routerServiceUnitStatus `json:"front"`
	TLS       bool                    `json:"tls"`
	Message   string                  `json:"message"`
}

func routerServiceIdentities(backend, dir string) (coreLabel, frontLabel string) {
	sum := sha256.Sum256([]byte(dir))
	id := fmt.Sprintf("%x", sum[:8])
	if backend == "systemd" {
		return "looptender-router-core-" + id + ".service", "looptender-router-front-" + id + ".service"
	}
	return "dev.looptender.router.core." + id, "dev.looptender.router.front." + id
}

func newRouterServiceRecord(h routerServiceHost, dir, accountsDir string, port int, upstream string, useTLS bool) (routerServiceRecord, error) {
	backend := h.backend()
	coreLabel, frontLabel := routerServiceIdentities(backend, dir)
	suffix := ""
	if backend == "launchd" {
		suffix = ".plist"
	}
	defDir := h.definitionDir()
	rec := routerServiceRecord{
		SchemaVersion:   1,
		Backend:         backend,
		UID:             h.uid,
		Dir:             dir,
		Executable:      h.executable,
		AccountsDir:     accountsDir,
		Port:            port,
		Upstream:        upstream,
		TLS:             useTLS,
		HeldPort:        port > 0,
		CoreLabel:       coreLabel,
		CoreDefinition:  filepath.Join(defDir, coreLabel+suffix),
		FrontLabel:      frontLabel,
		FrontDefinition: filepath.Join(defDir, frontLabel+suffix),
		ExecutableStamp: routerExecutableStamp(h.executable),
	}
	return rec, validateRouterServiceRecord(h, dir, rec)
}

func validateRouterServiceRecord(h routerServiceHost, dir string, rec routerServiceRecord) error {
	coreLabel, frontLabel := routerServiceIdentities(h.backend(), dir)
	suffix := ""
	if h.backend() == "launchd" {
		suffix = ".plist"
	}
	defDir := h.definitionDir()
	if rec.SchemaVersion != 1 || rec.Backend != h.backend() || rec.UID != h.uid || rec.Dir != dir ||
		rec.CoreLabel != coreLabel || rec.FrontLabel != frontLabel ||
		rec.CoreDefinition != filepath.Join(defDir, coreLabel+suffix) ||
		rec.FrontDefinition != filepath.Join(defDir, frontLabel+suffix) {
		return errors.New("router service record does not match this user and state directory")
	}
	paths := []string{h.home, defDir, rec.Dir, rec.CoreDefinition, rec.FrontDefinition}
	if rec.Executable != "" {
		paths = append(paths, rec.Executable)
	}
	if rec.AccountsDir != "" {
		paths = append(paths, rec.AccountsDir)
	}
	for _, s := range paths {
		if !filepath.IsAbs(s) || filepath.Clean(s) != s || !utf8.ValidString(s) || containsServiceControl(s) {
			return errors.New("router service paths must be clean absolute paths without control characters")
		}
	}
	if !utf8.ValidString(h.searchPath) || containsServiceControl(h.searchPath) {
		return errors.New("PATH must not contain control characters")
	}
	if rec.Backend == "systemd" && strings.ContainsAny(rec.Executable, "\"'\\") {
		return errors.New("systemd executable path must not contain quotes or backslashes")
	}
	if err := validateUpstreamURL(rec.Upstream); err != nil {
		return err
	}
	return nil
}

func validateUpstreamURL(raw string) error {
	if raw == "" {
		return nil
	}
	if !utf8.ValidString(raw) || containsServiceControl(raw) {
		return errors.New("upstream URL must not contain control characters")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("invalid upstream URL")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "127.0.0.1" || host == "localhost" || host == "::1" {
			return nil
		}
		return errors.New("cleartext http upstream URL is only allowed for loopback")
	default:
		return errors.New("upstream URL scheme must be https (or http for loopback)")
	}
}

func routerServiceCommand(e env, args []string, h routerServiceHost) int {
	if len(args) == 0 {
		e.errf("usage: looptender router service install|status|remove [--dir DIR] [--dry-run] [--json]")
		return exitUsage
	}
	op, rest := args[0], args[1:]
	if op != "install" && op != "status" && op != "remove" {
		e.errf("router service: expected install, status, or remove")
		return exitUsage
	}
	fs := flag.NewFlagSet("router service "+op, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "the router's private directory")
	accountsFlag := fs.String("accounts", "", "install: optional accounts catalog directory")
	portFlag := fs.Int("port", routerDefaultPort(h.uid), "install: loopback port for the front (0 lets the front pick one, which a pointer cannot follow)")
	upstreamFlag := fs.String("upstream", "", "install: upstream provider URL")
	tlsFlag := fs.Bool("tls", true, "install: serve the front with this router folder's own loopback certificate, which `looptender router on` needs")
	dryRun := fs.Bool("dry-run", false, "install/remove: preview changes without writing files or calling the service manager")
	asJSON := fs.Bool("json", false, "print structured output")
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("router service: unexpected positional arguments")
		return exitUsage
	}
	portSet, tlsSet := false, false
	fs.Visit(func(f *flag.Flag) { portSet, tlsSet = portSet || f.Name == "port", tlsSet || f.Name == "tls" })
	if op != "install" && (*accountsFlag != "" || portSet || *upstreamFlag != "" || tlsSet) {
		e.errf("router service: --accounts, --port, --upstream, and --tls are only valid for install")
		return exitUsage
	}
	if op == "status" && *dryRun {
		e.errf("router service: --dry-run is only valid for install or remove")
		return exitUsage
	}
	if (op == "install" || op == "remove") && supervisedCaller() {
		e.errf("router service %s refused inside a supervised session or BB thread; run from an ordinary terminal", op)
		return exitFailed
	}
	if (h.platform != "darwin" && h.platform != "linux") || h.uid < 0 || h.home == "" {
		e.errf("router service: user-service management currently supports macOS launchd and Linux systemd user services")
		return exitFailed
	}

	dir, err := resolveRouterDir(*dirFlag)
	if err != nil {
		e.errf("router service: cannot resolve state directory")
		return exitFailed
	}
	dir, err = canonicalFuturePath(dir)
	if err != nil {
		e.errf("router service: cannot resolve state directory")
		return exitFailed
	}
	for _, p := range []string{dir, h.definitionDir()} {
		if err := serviceOutsideCheckout(p); err != nil {
			e.errf("router service: %v", err)
			return exitFailed
		}
	}

	if op == "install" {
		if h.executable == "" {
			e.errf("router service: cannot locate the looptender executable")
			return exitFailed
		}
		if _, err := exec.LookPath(h.executable); err != nil {
			e.errf("router service: current executable is unavailable; install a stable looptender binary first")
			return exitFailed
		}
		if p := newServiceFolders().check(h.searchPath, h.executable); p.any() {
			e.errf("router service: install refused, nothing changed: %s", p.text(append([]string{"router", "service", "install"}, withoutJSONFlag(rest)...)...))
			return exitFailed
		}
		if *portFlag < 0 || *portFlag > 65535 {
			e.errf("router service: invalid port %d", *portFlag)
			return exitUsage
		}
		if err := validateUpstreamURL(*upstreamFlag); err != nil {
			e.errf("router service: %v", err)
			return exitUsage
		}
	}

	accountsDir := ""
	if *accountsFlag == "" && op == "install" {
		if def, derr := accountsDirectory(""); derr == nil {
			*accountsFlag = def
		}
	}
	if *accountsFlag != "" {
		accountsDir, err = canonicalFuturePath(*accountsFlag)
		if err != nil {
			e.errf("router service: cannot resolve accounts directory")
			return exitFailed
		}
	}

	rec, recorded, err := readRouterServiceRecord(dir)
	if err != nil {
		e.errf("router service: %v", err)
		return exitFailed
	}
	if !recorded || op == "install" {
		rec, err = newRouterServiceRecord(h, dir, accountsDir, *portFlag, *upstreamFlag, *tlsFlag)
		if err != nil {
			e.errf("router service: %v", err)
			return exitFailed
		}
	} else {
		if err := validateRouterServiceRecord(h, dir, rec); err != nil {
			e.errf("router service: %v", err)
			return exitFailed
		}
	}

	switch op {
	case "status":
		return routerServiceStatus(e, h, rec, recorded, *asJSON)
	case "install":
		return routerServiceInstall(e, h, rec, recorded, *dryRun, *asJSON)
	case "remove":
		return routerServiceRemove(e, h, rec, recorded, *dryRun, *asJSON)
	}
	return exitUsage
}

func routerServiceArgs(rec routerServiceRecord) (coreArgs, frontArgs []string) {
	coreArgs = []string{rec.Executable, "router", "run", "--dir", rec.Dir}
	if rec.AccountsDir != "" {
		coreArgs = append(coreArgs, "--accounts", rec.AccountsDir)
	}
	frontArgs = []string{rec.Executable, "router", "front", "--drain", "4s", "--dir", rec.Dir}
	if rec.Port > 0 {
		frontArgs = append(frontArgs, "--port", strconv.Itoa(rec.Port))
	}
	if rec.Upstream != "" {
		frontArgs = append(frontArgs, "--upstream", rec.Upstream)
	}
	if rec.TLS {
		frontArgs = append(frontArgs, "--tls")
	}
	if rec.HeldPort {
		frontArgs = append(frontArgs, "--held-port")
	}
	return coreArgs, frontArgs
}

func routerServiceDefinitions(h routerServiceHost, rec routerServiceRecord) (coreDef, frontDef []byte, err error) {
	coreArgs, frontArgs := routerServiceArgs(rec)
	if rec.Backend == "systemd" {
		render := func(desc string, args []string, after, held string) []byte {
			q := make([]string, len(args))
			for i, s := range args {
				q[i] = systemdQuote(s)
			}
			q[0] = systemdQuote(":" + args[0])
			var b strings.Builder
			b.WriteString("[Unit]\nDescription=" + desc + "\n")
			if after != "" {
				b.WriteString("After=" + after + "\nWants=" + after + "\n")
			}
			if held != "" {
				b.WriteString("After=" + held + "\nRequires=" + held + "\nStartLimitIntervalSec=0\n")
			}
			b.WriteString("\n[Service]\nType=exec\nExecStart=" + strings.Join(q, " ") +
				"\nEnvironment=" + systemdQuote("PATH="+h.searchPath) + " \"BB_THREAD_ID=\" \"" + control.SupervisedLoopVar + "=\"\n" +
				"Restart=always\nRestartSec=5s\nTimeoutStopSec=10s\nStandardOutput=null\nStandardError=null\n\n[Install]\nWantedBy=default.target\n")
			return []byte(b.String())
		}
		return render("looptender account router core", coreArgs, "", ""),
			render("looptender account router front", frontArgs, rec.CoreLabel, rec.socketLabel()), nil
	}

	renderPlist := func(label string, args []string, port int) ([]byte, error) {
		var b bytes.Buffer
		var xmlErr error
		str := func(s string) {
			b.WriteString("<string>")
			if err := xml.EscapeText(&b, []byte(s)); err != nil {
				xmlErr = err
			}
			b.WriteString("</string>\n")
		}
		b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n<plist version=\"1.0\"><dict>\n")
		b.WriteString("<key>Label</key>")
		str(label)
		b.WriteString("<key>ExitTimeOut</key><integer>5</integer>\n")
		b.WriteString("<key>ProgramArguments</key><array>\n")
		for _, a := range args {
			str(a)
		}
		b.WriteString("</array>\n<key>EnvironmentVariables</key><dict><key>PATH</key>")
		str(h.searchPath)
		b.WriteString("<key>BB_THREAD_ID</key><string></string><key>" + control.SupervisedLoopVar + "</key><string></string></dict>\n")
		b.WriteString("<key>RunAtLoad</key><true/>\n<key>KeepAlive</key><true/>\n<key>ThrottleInterval</key><integer>30</integer>\n")
		if port > 0 {
			b.WriteString("<key>Sockets</key><dict><key>" + heldport.Name + "</key><dict><key>SockType</key><string>stream</string><key>SockProtocol</key><string>TCP</string><key>SockFamily</key><string>IPv4</string><key>SockNodeName</key><string>127.0.0.1</string><key>SockServiceName</key><string>" + strconv.Itoa(port) + "</string></dict></dict>\n")
		}
		b.WriteString("<key>StandardOutPath</key><string>/dev/null</string><key>StandardErrorPath</key><string>/dev/null</string>\n</dict></plist>\n")
		return b.Bytes(), xmlErr
	}
	coreDef, err = renderPlist(rec.CoreLabel, coreArgs, 0)
	if err != nil {
		return nil, nil, err
	}
	held := 0
	if rec.HeldPort {
		held = rec.Port
	}
	frontDef, err = renderPlist(rec.FrontLabel, frontArgs, held)
	return coreDef, frontDef, err
}

func (h routerServiceHost) launchdPrint(ctx context.Context) func(string) (int, error) {
	return func(target string) (int, error) { return h.run(ctx, "print", target) }
}

func (rec routerServiceRecord) launchdTargets(label string) []string {
	return []string{launchdLoginDomain(rec.UID) + "/" + label, launchdBackgroundDomain(rec.UID) + "/" + label}
}

func routerServiceInstallCommand(rec routerServiceRecord) string {
	cmd := "looptender router service install"
	canonical := func(dir string, err error) string {
		if err == nil {
			dir, err = canonicalFuturePath(dir)
		}
		if err != nil {
			return ""
		}
		return dir
	}
	if rec.Dir != canonical(resolveRouterDir("")) {
		cmd += " --dir " + shellQuote(rec.Dir)
	}
	if rec.AccountsDir != "" && rec.AccountsDir != canonical(accountsDirectory("")) {
		cmd += " --accounts " + shellQuote(rec.AccountsDir)
	}
	if rec.Port != routerDefaultPort(rec.UID) {
		cmd += " --port " + strconv.Itoa(rec.Port)
	}
	if rec.Upstream != "" {
		cmd += " --upstream " + shellQuote(rec.Upstream)
	}
	return cmd
}

func routerServiceProblem(state string) string {
	switch state {
	case serviceAbsent:
		return "installed but not loaded, for example after a restart"
	case "partial":
		return "installed but only partly loaded"
	case serviceLoadedUntilRestart:
		return "loaded by an earlier version, and not expected to load again after a restart"
	}
	return ""
}

func routerServiceAdvice(dir, state string) (problem, command string) {
	problem = routerServiceProblem(state)
	if problem == "" {
		return "", ""
	}
	if canon, err := canonicalFuturePath(dir); err == nil {
		dir = canon
	}
	rec, recorded, err := readRouterServiceRecord(dir)
	if err != nil || !recorded {
		return "", ""
	}
	return problem, routerServiceInstallCommand(rec)
}

func routerServiceCombined(core, front string) string {
	loaded := func(s string) bool { return s == serviceLoaded || s == serviceLoadedUntilRestart }
	switch {
	case core == serviceLoaded && front == serviceLoaded:
		return serviceLoaded
	case loaded(core) && loaded(front):
		return serviceLoadedUntilRestart
	case core == serviceAbsent && front == serviceAbsent:
		return serviceAbsent
	case loaded(core) || loaded(front):
		return "partial"
	}
	return serviceUnknown
}

func routerServiceRegistration(ctx context.Context, h routerServiceHost, rec routerServiceRecord, label, defPath string) string {
	if rec.Backend == "systemd" {
		p := servicePlan{Backend: "systemd", Label: label, Definition: defPath}
		return inspectSystemd(ctx, serviceHost{platform: h.platform, query: h.query}, p).registration
	}
	return launchdServiceState(h.launchdPrint(ctx), rec.UID, label)
}

func routerServiceStatus(e env, h routerServiceHost, rec routerServiceRecord, recorded, asJSON bool) int {
	_, coreErr := os.Lstat(rec.CoreDefinition)
	_, frontErr := os.Lstat(rec.FrontDefinition)
	answering := false
	if _, err := channel.CheckDirectory(rec.Dir); err == nil {
		if c, err := net.DialTimeout("unix", filepath.Join(rec.Dir, channel.SocketName), 200*time.Millisecond); err == nil {
			_ = c.Close()
			answering = true
		}
	}
	rep := routerServiceReport{
		Backend:   rec.Backend,
		Operation: "status",
		Recorded:  recorded,
		Dir:       rec.Dir,
		Answering: answering,
		TLS:       rec.TLS,
		Core: routerServiceUnitStatus{
			Label:             rec.CoreLabel,
			Definition:        rec.CoreDefinition,
			DefinitionPresent: coreErr == nil,
			Registration:      routerServiceRegistration(e.ctx, h, rec, rec.CoreLabel, rec.CoreDefinition),
		},
		Front: routerServiceUnitStatus{
			Label:             rec.FrontLabel,
			Definition:        rec.FrontDefinition,
			DefinitionPresent: frontErr == nil,
			Registration:      routerServiceRegistration(e.ctx, h, rec, rec.FrontLabel, rec.FrontDefinition),
		},
	}
	if rec.Backend == "systemd" && h.linger != nil {
		v := h.linger()
		rep.Lingering = &v
	}
	state := routerServiceCombined(rep.Core.Registration, rep.Front.Registration)
	problem := routerServiceProblem(state)
	switch {
	case !rep.Core.DefinitionPresent && !rep.Front.DefinitionPresent && !recorded:
		rep.Message = "Router services are not installed."
		if left := routerSocketLeft(e.ctx, h, rec); left != "" {
			rep.Message += " But " + left + "."
		}
	case state == serviceLoaded:
		rep.Message = "Router core and front services are installed and loaded."
	case problem != "":
		rep.Message = "Router services: " + problem + ". Run this yourself, in Terminal: " + routerServiceInstallCommand(rec)
	default:
		rep.Message = fmt.Sprintf("Router services state: core %s, front %s.", rep.Core.Registration, rep.Front.Registration)
	}
	if target, ok := routerServiceFront(rec); recorded && ok {
		v, health := identifyFront(e.ctx, rec.Dir, target, ownFrontLimit)
		rep.FrontPort = frontPortWords[v]
		if !rec.HeldPort || rep.Front.Registration == serviceLoaded {
			rep.PortHeld = routerPortHolder(e.ctx, h, rec, v == frontAnswers, health.Held)
		}
		switch rep.PortHeld {
		case portHeldByNobody:
			rep.Message += " But " + h.backend() + " does not hold port " + target.port() + " for the front, which does not open it itself. Run this yourself, in Terminal: " + routerServiceInstallCommand(rec) + "."
		case portHeldByOther:
			rep.Message += " But " + h.backend() + " does not hold port " + target.port() + ": another program has it open. Stop that program, then run this yourself, in Terminal: " + routerServiceInstallCommand(rec) + "."
		}
		if advice, fix := foreignFrontAdvice(rec.Dir, target, v); advice != "" && v != frontPlain {
			rep.Message += " But " + advice + ". " + fix + "."
		} else if advice = frontProblem(target, v); advice != "" && state == serviceLoaded && rep.PortHeld != portHeldByNobody && rep.PortHeld != portHeldByOther {
			rep.Message += " But " + advice + "."
		}
		if rep.PortHeld == portHeldUnknown {
			rep.Message += " Whether " + h.backend() + " holds port " + target.port() + " is unknown"
			if rec.Backend == "launchd" && v != frontAnswers {
				rep.Message += ": only this router's own front can tell, when it answers with its certificate"
			}
			rep.Message += "."
		}
	}
	if recorded && !rec.TLS {
		advice, fix := plainFrontAdvice(rec.Dir)
		rep.Message += " But " + advice + ". " + fix + "."
	}
	return writeRouterServiceReport(e, rep, asJSON, exitOK)
}

func routerServiceRegistrationSummary(ctx context.Context, dir string, offline bool, h routerServiceHost) string {
	canonDir, err := canonicalFuturePath(dir)
	if err != nil {
		canonDir = dir
	}
	rec, recorded, err := readRouterServiceRecord(canonDir)
	if err != nil {
		return "unavailable"
	}
	if !recorded {
		return "not_installed"
	}
	if offline || (h.platform != "darwin" && h.platform != "linux") || h.uid < 0 || h.home == "" {
		return "unavailable"
	}
	if validateRouterServiceRecord(h, canonDir, rec) != nil {
		return "unavailable"
	}
	if ctx == nil {
		ctx = context.Background()
	}
	queryCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	coreReg := routerServiceRegistration(queryCtx, h, rec, rec.CoreLabel, rec.CoreDefinition)
	frontReg := routerServiceRegistration(queryCtx, h, rec, rec.FrontLabel, rec.FrontDefinition)
	return routerServiceCombined(coreReg, frontReg)
}

func routerServiceInstall(e env, h routerServiceHost, rec routerServiceRecord, recorded, dryRun, asJSON bool) int {
	coreDef, frontDef, err := routerServiceDefinitions(h, rec)
	if err != nil {
		e.errf("router service: cannot render service definitions")
		return exitFailed
	}
	rep := routerServiceReport{
		Backend:   rec.Backend,
		Operation: "install",
		DryRun:    dryRun,
		Recorded:  recorded,
		Dir:       rec.Dir,
		TLS:       rec.TLS,
		Core: routerServiceUnitStatus{
			Label:      rec.CoreLabel,
			Definition: rec.CoreDefinition,
		},
		Front: routerServiceUnitStatus{
			Label:      rec.FrontLabel,
			Definition: rec.FrontDefinition,
		},
	}
	if rec.TLS && plainPointers(rec.Dir) {
		e.errf("router service: not installed, nothing changed: sessions are pointed at the router's front without its certificate, and would lose it. Run `looptender router off` first, then this again, then `looptender router on`")
		return exitFailed
	}
	if dryRun {
		rep.Message = "Dry run: would write router core and front service definitions and register them."
		return writeRouterServiceReport(e, rep, asJSON, exitOK)
	}

	if rec.Backend == "launchd" && launchdTargetState(h.launchdPrint(e.ctx), launchdLoginDomain(rec.UID)) == serviceAbsent {
		e.errf("router service: not installed, nothing changed: this user is not logged in at the Mac's own screen, and the services run in that login session; log in there, then run it again")
		return exitFailed
	}

	if problem := routerInstallPortProblem(e.ctx, h, rec); problem != "" {
		e.errf("router service: not installed, nothing changed: %s", problem)
		return exitFailed
	}
	if err := ensurePrivateDir(rec.Dir); err != nil {
		e.errf("router service: %v", err)
		return exitFailed
	}
	if err := os.MkdirAll(h.definitionDir(), 0o755); err != nil {
		e.errf("router service: cannot create service directory: %v", err)
		return exitFailed
	}

	prevCore, hadCore, err := readOptionalServiceBytes(rec.CoreDefinition)
	if err != nil {
		e.errf("router service: %v", err)
		return exitFailed
	}
	prevFront, hadFront, err := readOptionalServiceBytes(rec.FrontDefinition)
	if err != nil {
		e.errf("router service: %v", err)
		return exitFailed
	}
	prevSocket, hadSocket, err := readOptionalServiceBytes(rec.socketDefinition())
	if err != nil {
		e.errf("router service: %v", err)
		return exitFailed
	}
	prevRecord, hadRecord, err := readOptionalServiceBytes(filepath.Join(rec.Dir, routerServiceRecordName))
	if err != nil {
		e.errf("router service: %v", err)
		return exitFailed
	}

	rollbackFiles := func() {
		restoreOrRemove := func(path string, prev []byte, had bool) {
			if had {
				_ = writeRegularServiceFile(path, prev, 0o600)
			} else {
				_ = removeRegularFile(path)
			}
		}
		restoreOrRemove(rec.FrontDefinition, prevFront, hadFront)
		if rec.Backend == "systemd" {
			restoreOrRemove(rec.socketDefinition(), prevSocket, hadSocket)
		}
		restoreOrRemove(rec.CoreDefinition, prevCore, hadCore)
		restoreOrRemove(filepath.Join(rec.Dir, routerServiceRecordName), prevRecord, hadRecord)
	}

	if err := writeRegularServiceFile(rec.CoreDefinition, coreDef, 0o600); err != nil {
		rollbackFiles()
		e.errf("router service: cannot write core definition: %v", err)
		return exitFailed
	}
	if err := writeRegularServiceFile(rec.FrontDefinition, frontDef, 0o600); err != nil {
		rollbackFiles()
		e.errf("router service: cannot write front definition: %v", err)
		return exitFailed
	}
	socketDef := routerSocketDefinition(rec)
	if socketDef != nil {
		if err := writeRegularServiceFile(rec.socketDefinition(), socketDef, 0o600); err != nil {
			rollbackFiles()
			e.errf("router service: cannot write socket definition: %v", err)
			return exitFailed
		}
	}
	if err := writePrivateJSON(filepath.Join(rec.Dir, routerServiceRecordName), rec); err != nil {
		rollbackFiles()
		e.errf("router service: cannot write service record: %v", err)
		return exitFailed
	}

	left, unconfirmed := "", []string(nil)
	if rec.Backend == "launchd" {
		routerServiceUnload(e.ctx, h, rec)
		if !routerBackgroundUnloaded(e.ctx, h, rec) {
			rollbackFiles()
			e.errf("router service: not started: a copy an earlier install loaded in %s is still loaded, and a second one must not start beside it; run the same command again in a minute", launchdBackgroundDomain(rec.UID))
			return exitFailed
		}
		if !routerPortComesFree(e.ctx, h, rec) {
			rollbackFiles()
			e.errf("router service: not started: port %d is still in use after the services were stopped, and launchd has to open it. If it stays so, another program listens on it, perhaps on every address; stop that program%s", rec.Port, routerServicesStopped)
			return exitFailed
		}
		if code, err := routerLaunchdBootstrap(e.ctx, h, rec, rec.CoreDefinition); err != nil || code != 0 {
			rollbackFiles()
			e.errf("router service: launchd bootstrap core failed (exit %d, err %v)%s", code, err, routerServicesStopped)
			return exitFailed
		}
		if code, err := routerLaunchdBootstrap(e.ctx, h, rec, rec.FrontDefinition); err != nil || code != 0 {
			_, _ = h.run(e.ctx, "bootout", launchdLoginDomain(rec.UID)+"/"+rec.CoreLabel)
			rollbackFiles()
			e.errf("router service: launchd bootstrap front failed (exit %d, err %v)%s", code, err, routerServicesStopped)
			return exitFailed
		}
	} else {
		if socketDef == nil && hadSocket {
			_, _ = h.run(e.ctx, "disable", "--now", routerSocketLabel(rec))
			if err := removeRegularFile(rec.socketDefinition()); err != nil {
				rollbackFiles()
				e.errf("router service: cannot remove socket definition: %v", err)
				return exitFailed
			}
		}
		if code, err := h.run(e.ctx, "daemon-reload"); err != nil || code != 0 {
			rollbackFiles()
			e.errf("router service: systemctl daemon-reload failed (exit %d, err %v)", code, err)
			return exitFailed
		}
		coreProgram, frontProgram := programNotRunning, programNotRunning
		if hadCore {
			coreProgram = routerRunningProgram(e.ctx, h, rec, rec.CoreLabel)
		}
		if hadFront {
			frontProgram = routerRunningProgram(e.ctx, h, rec, rec.FrontLabel)
		}
		if code, err := h.run(e.ctx, "enable", "--now", rec.CoreLabel); err != nil || code != 0 {
			rollbackFiles()
			e.errf("router service: systemctl enable core failed (exit %d, err %v)", code, err)
			return exitFailed
		}
		sameSocket, keyKept := hadSocket && bytes.Equal(prevSocket, socketDef), !rec.TLS || frontKeyKept(rec.Dir)
		if socketDef != nil && !sameSocket {
			_, _ = h.run(e.ctx, "stop", rec.socketLabel(), rec.FrontLabel)
			if !routerPortComesFree(e.ctx, h, rec) {
				routerServiceUnload(e.ctx, h, rec)
				rollbackFiles()
				e.errf("router service: not started: port %d is still in use after the front was stopped, and systemd has to open it. If it stays so, another program listens on it, perhaps on every address; stop that program%s", rec.Port, routerServicesStopped)
				return exitFailed
			}
		}
		if socketDef != nil {
			if code, err := h.run(e.ctx, "enable", "--now", rec.socketLabel()); err != nil || code != 0 {
				routerServiceUnload(e.ctx, h, rec)
				rollbackFiles()
				e.errf("router service: systemctl enable socket failed (exit %d, err %v): systemd could not open port %d%s", code, err, rec.Port, routerServicesStopped)
				return exitFailed
			}
		}
		if code, err := h.run(e.ctx, "enable", "--now", rec.FrontLabel); err != nil || code != 0 {
			routerServiceUnload(e.ctx, h, rec)
			rollbackFiles()
			e.errf("router service: systemctl enable front failed (exit %d, err %v)%s", code, err, routerServicesStopped)
			return exitFailed
		}
		restart := func(label, name string) bool {
			code, err := h.run(e.ctx, "restart", label)
			if err != nil {
				unconfirmed = append(unconfirmed, label)
				return true
			}
			if code != 0 {
				routerServiceUnload(e.ctx, h, rec)
				rollbackFiles()
				e.errf("router service: systemctl restart %s failed (exit %d)%s", name, code, routerServicesStopped)
			}
			return code == 0
		}
		stopped := socketDef != nil && !sameSocket
		replaced := hadFront && !stopped && (!bytes.Equal(prevFront, frontDef) || !keyKept)
		if replaced && !restart(rec.FrontLabel, "front") {
			return exitFailed
		}
		if coreProgram == programDifferent || coreProgram != programNotRunning && !bytes.Equal(prevCore, coreDef) {
			if !restart(rec.CoreLabel, "core") {
				return exitFailed
			}
		} else if coreProgram == programUnknown {
			left += routerProgramUnread(rec, rec.CoreLabel)
		}
		if !replaced && !stopped && len(unconfirmed) == 0 {
			switch frontProgram {
			case programDifferent:
				if idle, open := routerFrontIdle(e, rec); idle {
					if !restart(rec.FrontLabel, "front") {
						return exitFailed
					}
				} else if routerRunningProgram(e.ctx, h, rec, rec.FrontLabel) != programInstalled {
					left += routerFrontLeft(rec, open)
				}
			case programUnknown:
				left += routerProgramUnread(rec, rec.FrontLabel)
			}
		}
		if h.linger != nil {
			v := h.linger()
			rep.Lingering = &v
		}
	}

	holder := routerPortAfterInstall(e.ctx, h, rec)
	if holder == portHeldByNobody || holder == portHeldByOther {
		routerServiceUnload(e.ctx, h, rec)
		rollbackFiles()
		reason := "nobody has it open"
		if holder == portHeldByOther {
			reason = "another program has it open; stop that program"
		}
		e.errf("router service: not started: %s does not hold port %d for the front, which does not open it itself: %s%s", h.backend(), rec.Port, reason, routerServicesStopped)
		return exitFailed
	}

	if len(unconfirmed) != 0 {
		e.errf("router service: %s", routerRestartUnconfirmed(rec, unconfirmed))
		return exitFailed
	}

	rep.Recorded = true
	rep.Core.DefinitionPresent = true
	rep.Front.DefinitionPresent = true
	rep.Core.Registration = "loaded"
	rep.Front.Registration = "loaded"
	rep.Message = "Installed and started router core and front services."
	rep.Message += left
	if holder == portHeldUnknown {
		rep.PortHeld = holder
		rep.Message += " Whether " + h.backend() + " holds port " + strconv.Itoa(rec.Port) + " is unknown; check with `looptender router service status`."
	}
	return writeRouterServiceReport(e, rep, asJSON, exitOK)
}

func routerServiceRemove(e env, h routerServiceHost, rec routerServiceRecord, recorded, dryRun, asJSON bool) int {
	_, coreErr := os.Lstat(rec.CoreDefinition)
	_, frontErr := os.Lstat(rec.FrontDefinition)
	rep := routerServiceReport{
		Backend:   rec.Backend,
		Operation: "remove",
		DryRun:    dryRun,
		Recorded:  recorded,
		Dir:       rec.Dir,
		Core: routerServiceUnitStatus{
			Label:             rec.CoreLabel,
			Definition:        rec.CoreDefinition,
			DefinitionPresent: coreErr == nil,
		},
		Front: routerServiceUnitStatus{
			Label:             rec.FrontLabel,
			Definition:        rec.FrontDefinition,
			DefinitionPresent: frontErr == nil,
		},
	}
	if dryRun {
		rep.Message = "Dry run: would unload and remove router core and front service definitions."
		return writeRouterServiceReport(e, rep, asJSON, exitOK)
	}

	if rec.Backend == "launchd" {
		for _, unit := range [][2]string{{"front", rec.FrontLabel}, {"core", rec.CoreLabel}} {
			for _, target := range rec.launchdTargets(unit[1]) {
				switch launchdTargetState(h.launchdPrint(e.ctx), target) {
				case serviceLoaded:
					if code, err := h.run(e.ctx, "bootout", target); err != nil || code != 0 {
						e.errf("router service: launchd bootout %s failed (exit %d, err %v); files retained", unit[0], code, err)
						return exitFailed
					}
				case serviceUnknown:
					e.errf("router service: %s registration unknown; files retained", unit[0])
					return exitFailed
				}
			}
		}
		if routerServiceRegistration(e.ctx, h, rec, rec.FrontLabel, rec.FrontDefinition) != "absent" ||
			routerServiceRegistration(e.ctx, h, rec, rec.CoreLabel, rec.CoreDefinition) != "absent" {
			e.errf("router service: service absence not verified; files retained")
			return exitFailed
		}
		for _, path := range []string{rec.FrontDefinition, rec.CoreDefinition, filepath.Join(rec.Dir, routerServiceRecordName)} {
			if err := removeRegularFile(path); err != nil {
				e.errf("router service: could not remove %s: %v", path, err)
				return exitFailed
			}
		}
	} else {
		if socketReg := routerSocketRegistration(e.ctx, h, rec); socketReg == "loaded" {
			if code, err := h.run(e.ctx, "disable", "--now", routerSocketLabel(rec)); err != nil || code != 0 {
				e.errf("router service: systemctl disable socket failed (exit %d, err %v); files retained", code, err)
				return exitFailed
			}
		} else if socketReg == "unknown" {
			e.errf("router service: socket registration unknown; files retained. Run `systemctl --user daemon-reload` yourself, in Terminal, then the same command again; if it stays so, `systemctl --user status %s` shows the unit, and a change made to it with `systemctl edit` has to be undone first", routerSocketLabel(rec))
			return exitFailed
		}
		if frontReg := routerServiceRegistration(e.ctx, h, rec, rec.FrontLabel, rec.FrontDefinition); frontReg == "loaded" {
			if code, err := h.run(e.ctx, "disable", "--now", rec.FrontLabel); err != nil || code != 0 {
				e.errf("router service: systemctl disable front failed (exit %d, err %v); files retained", code, err)
				return exitFailed
			}
		} else if frontReg == "unknown" {
			e.errf("router service: front registration unknown; files retained")
			return exitFailed
		}
		if coreReg := routerServiceRegistration(e.ctx, h, rec, rec.CoreLabel, rec.CoreDefinition); coreReg == "loaded" {
			if code, err := h.run(e.ctx, "disable", "--now", rec.CoreLabel); err != nil || code != 0 {
				e.errf("router service: systemctl disable core failed (exit %d, err %v); files retained", code, err)
				return exitFailed
			}
		} else if coreReg == "unknown" {
			e.errf("router service: core registration unknown; files retained")
			return exitFailed
		}
		for _, path := range []string{rec.socketDefinition(), rec.FrontDefinition, rec.CoreDefinition} {
			if err := removeRegularFile(path); err != nil {
				e.errf("router service: could not remove %s: %v", path, err)
				return exitFailed
			}
		}
		if code, err := h.run(e.ctx, "daemon-reload"); err != nil || code != 0 {
			e.errf("router service: systemctl daemon-reload failed (exit %d, err %v); record retained", code, err)
			return exitFailed
		}
		if routerServiceRegistration(e.ctx, h, rec, rec.FrontLabel, rec.FrontDefinition) != "absent" ||
			routerServiceRegistration(e.ctx, h, rec, rec.CoreLabel, rec.CoreDefinition) != "absent" ||
			routerSocketRegistration(e.ctx, h, rec) != "absent" {
			e.errf("router service: service absence not verified; record retained")
			return exitFailed
		}
		if err := removeRegularFile(filepath.Join(rec.Dir, routerServiceRecordName)); err != nil {
			e.errf("router service: could not remove service record: %v", err)
			return exitFailed
		}
	}

	if ps, err := readPointerState(rec.Dir); err == nil && len(pointedTargets(ps)) == 0 {
		for _, name := range []string{routerFrontKeyName, routerFrontCertName} {
			if err := removeRegularFile(filepath.Join(rec.Dir, name)); err != nil {
				e.errf("router service: the services are removed, but %s could not be: %v", name, err)
				return exitFailed
			}
		}
	}

	rep.Recorded = false
	rep.Core.DefinitionPresent = false
	rep.Front.DefinitionPresent = false
	rep.Core.Registration = "absent"
	rep.Front.Registration = "absent"
	rep.Message = "Removed router core and front services."
	return writeRouterServiceReport(e, rep, asJSON, exitOK)
}

func readRouterServiceRecord(dir string) (routerServiceRecord, bool, error) {
	path := filepath.Join(dir, routerServiceRecordName)
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return routerServiceRecord{}, false, nil
		}
		return routerServiceRecord{}, false, err
	}
	if !st.Mode().IsRegular() {
		return routerServiceRecord{}, false, errors.New("router service record must be a regular file")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return routerServiceRecord{}, false, err
	}
	var rec routerServiceRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return routerServiceRecord{}, false, err
	}
	return rec, true, nil
}

func readOptionalServiceBytes(path string) ([]byte, bool, error) {
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, false, fmt.Errorf("%s is not a regular file", path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, false, err
	}
	return b, true, nil
}

func writeRegularServiceFile(path string, b []byte, mode os.FileMode) error {
	if st, err := os.Lstat(path); err == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("refusing to overwrite non-regular file %s", path)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".looptender-service-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(b)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, mode)
	}
	if err == nil {
		err = os.Rename(name, path)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

func removeRegularFile(path string) error {
	st, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("refusing to remove non-regular file %s", path)
	}
	return os.Remove(path)
}

func writeRouterServiceReport(e env, rep routerServiceReport, asJSON bool, code int) int {
	if asJSON {
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return code
	}
	fmt.Fprintln(e.stdout, rep.Message)
	fmt.Fprintf(e.stdout, "  core:  %s (%s)\n", rep.Core.Label, rep.Core.Definition)
	fmt.Fprintf(e.stdout, "  front: %s (%s)\n", rep.Front.Label, rep.Front.Definition)
	if rep.Lingering != nil && !*rep.Lingering {
		fmt.Fprintln(e.stdout, "  lingering: off (`loginctl enable-linger` keeps user services running after logout)")
	}
	return code
}

const (
	routerFixInstall = "install"
	routerFixRepair  = "repair"
)

var (
	routerSwitchingHost  = localRouterServiceHost
	routerApplyBudget    = 20 * time.Second
	routerFixRollback    = 6 * time.Second
	routerFixWait        = 12 * time.Second
	routerBootstrapTries = 4
	routerBootstrapPause = 500 * time.Millisecond
)

type routerServiceFix struct {
	need    string
	problem string
	record  routerServiceRecord
}

func (f routerServiceFix) key() string {
	r := f.record
	return strings.Join([]string{"service", f.need, r.Dir, r.Executable, strconv.Itoa(r.Port), r.AccountsDir, r.Upstream, strconv.FormatBool(r.TLS), strconv.FormatBool(r.HeldPort), r.ExecutableStamp}, "\x00")
}

func routerServiceFixFor(ctx context.Context, h routerServiceHost, routerDir, accountsDir string, probe bool) (routerServiceFix, bool) {
	if (h.platform != "darwin" && h.platform != "linux") || h.uid < 0 || h.home == "" || h.executable == "" {
		return routerServiceFix{}, false
	}
	dir, err := canonicalFuturePath(routerDir)
	if err != nil {
		return routerServiceFix{}, false
	}
	rec, recorded, err := readRouterServiceRecord(dir)
	if err != nil {
		return routerServiceFix{}, false
	}
	if recorded && rec.Upstream != "" {
		return routerServiceFix{record: rec, problem: "the router service was set up with its own upstream, which Studio does not set up or keep. Change it from a terminal with `looptender router service install`"}, true
	}
	port := rec.Port
	if port <= 0 {
		port = routerDefaultPort(h.uid)
	}
	accDir := ""
	if accountsDir != "" {
		if accDir, err = canonicalFuturePath(accountsDir); err != nil {
			return routerServiceFix{}, false
		}
	}
	want, err := newRouterServiceRecord(h, dir, accDir, port, "", true)
	if err != nil {
		return routerServiceFix{}, false
	}
	fix := routerServiceFix{record: want}
	switch {
	case !recorded:
		fix.need = routerFixInstall
	case !rec.TLS || !rec.HeldPort || rec.Port <= 0 || rec.Executable != h.executable || validateRouterServiceRecord(h, dir, rec) != nil:
		fix.need = routerFixRepair
	case rec.ExecutableStamp != "" && routerExecutableStamp(rec.Executable) != rec.ExecutableStamp:
		fix.need = routerFixRepair
	case probe && !routerServiceAnswers(ctx, h, rec):
		fix.need = routerFixRepair
	default:
		fix.record = rec
	}
	if fix.need != "" {
		if p := routerExecutableProblem(h.executable); p != "" {
			fix.problem = p
		} else if p := newServiceFolders().check(h.searchPath, h.executable); p.any() {
			fix.problem = "the router service would record the PATH this Studio runs with. " + p.found() + ". Stop Studio with `looptender studio stop`, then start it with this PATH: `" + p.command([]string{"studio"}) + "`"
		}
	}
	if probe && fix.problem == "" {
		fix.problem = routerPortProblem(ctx, dir, rec, recorded, fix.record)
	}
	return fix, true
}

func routerPortProblem(ctx context.Context, dir string, rec routerServiceRecord, recorded bool, want routerServiceRecord) string {
	target, ok := routerServiceFront(rec)
	if !recorded || !ok {
		if portTaken(ctx, want.Port) {
			next, _ := routerServiceFront(want)
			return "port " + next.port() + " is already in use, by another program or by the front of another router folder. Stop it, or give the router a free port with `looptender router service install --port`"
		}
		return ""
	}
	switch v := checkFront(ctx, dir, target, ownFrontLimit); v {
	case frontOtherFolder:
		advice, remedy := foreignFrontAdvice(dir, target, v)
		return advice + ". " + remedy
	case frontHeldByOther:
		return heldFrontAdvice(target)
	}
	return ""
}

func routerExecutableStamp(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return strconv.FormatInt(st.Size(), 10) + "/" + strconv.FormatInt(st.ModTime().UnixNano(), 10)
}

func routerExecutableProblem(exe string) string {
	inBuildCache := false
	for _, part := range strings.Split(filepath.ToSlash(exe), "/") {
		if strings.HasPrefix(part, "go-build") {
			inBuildCache = true
		}
	}
	if inBuildCache || serviceOutsideCheckout(filepath.Dir(exe)) != nil {
		return "Studio is running a looptender build that is not installed (" + exe + "), and a service must not run a file that can be cleaned away. Start Studio from the installed looptender"
	}
	return ""
}

func routerServiceAnswers(ctx context.Context, h routerServiceHost, rec routerServiceRecord) bool {
	qctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if routerServiceRegistration(qctx, h, rec, rec.CoreLabel, rec.CoreDefinition) != "loaded" ||
		routerServiceRegistration(qctx, h, rec, rec.FrontLabel, rec.FrontDefinition) != "loaded" {
		return false
	}
	if _, err := channel.CheckDirectory(rec.Dir); err != nil {
		return false
	}
	c, err := net.DialTimeout("unix", filepath.Join(rec.Dir, channel.SocketName), 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	target, ok := routerServiceFront(rec)
	return ok && checkFront(ctx, rec.Dir, target, ownFrontLimit) == frontAnswers
}

func routerServiceApplyFix(ctx context.Context, h routerServiceHost, fix routerServiceFix) string {
	rec := fix.record
	recordPath := filepath.Join(rec.Dir, routerServiceRecordName)
	type saved struct {
		path string
		b    []byte
		had  bool
	}
	var before []saved
	paths := []string{rec.CoreDefinition, rec.FrontDefinition, recordPath}
	if rec.Backend == "systemd" {
		paths = append(paths, rec.socketDefinition())
	}
	for _, p := range paths {
		b, had, err := readOptionalServiceBytes(p)
		if err != nil {
			return "its files cannot be read: " + err.Error()
		}
		before = append(before, saved{p, b, had})
	}
	was := routerServiceCombined(routerServiceRegistration(ctx, h, rec, rec.CoreLabel, rec.CoreDefinition),
		routerServiceRegistration(ctx, h, rec, rec.FrontLabel, rec.FrontDefinition))
	wasLoaded := before[0].had && before[1].had && (was == serviceLoaded || was == serviceLoadedUntilRestart)
	putBack := func(installed bool) string {
		rctx, cancel := context.WithTimeout(context.Background(), routerFixRollback)
		defer cancel()
		if installed {
			routerServiceUnload(rctx, h, rec)
		}
		for _, f := range before {
			if f.had {
				_ = writeRegularServiceFile(f.path, f.b, 0o600)
			} else {
				_ = removeRegularFile(f.path)
			}
		}
		if !wasLoaded {
			if installed && rec.Backend == "systemd" {
				_, _ = h.run(rctx, "daemon-reload")
			}
			return "nothing of it was left registered"
		}
		if routerServiceLoad(rctx, h, rec) {
			return "the previous service was registered again"
		}
		return "the previous service could not be registered again; run `looptender router service status`"
	}
	if was != serviceAbsent && rec.Backend == "systemd" {
		routerServiceUnload(ctx, h, rec)
	}
	args := []string{"install", "--dir", rec.Dir, "--port", strconv.Itoa(rec.Port)}
	if rec.AccountsDir != "" {
		args = append(args, "--accounts", rec.AccountsDir)
	}
	var out, errOut bytes.Buffer
	if routerServiceCommand(env{ctx: ctx, stdout: &out, stderr: &errOut}, args, h) != exitOK {
		msg := strings.TrimPrefix(strings.TrimSpace(errOut.String()), "router service: ")
		if msg == "" {
			msg = "the service manager refused it"
		}
		msg = strings.TrimSuffix(msg, routerServicesStopped)
		return msg + "; " + putBack(false)
	}
	wait := routerFixWait
	if dl, ok := ctx.Deadline(); ok && time.Until(dl)-routerFixRollback < wait {
		wait = time.Until(dl) - routerFixRollback
	}
	deadline := time.Now().Add(wait)
	for {
		if routerServiceAnswers(ctx, h, rec) {
			return ""
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Sprintf("it did not answer within %d seconds, so it was taken down again and %s", int(wait.Seconds()+0.5), putBack(true))
		}
		select {
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func routerLaunchdBootstrap(ctx context.Context, h routerServiceHost, rec routerServiceRecord, def string) (int, error) {
	domain := launchdLoginDomain(rec.UID)
	if body, _, err := readOptionalServiceBytes(def); err == nil && launchdBackgroundOnly(body) {
		domain = launchdBackgroundDomain(rec.UID)
	}
	var code int
	var err error
	for attempt := 0; attempt < routerBootstrapTries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return code, err
			case <-time.After(routerBootstrapPause):
			}
		}
		code, err = h.run(ctx, "bootstrap", domain, def)
		if err == nil && code == 0 {
			return 0, nil
		}
	}
	return code, err
}

func routerBackgroundUnloaded(ctx context.Context, h routerServiceHost, rec routerServiceRecord) bool {
	for attempt := 0; attempt < routerBootstrapTries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(routerBootstrapPause):
			}
		}
		left := false
		for _, label := range []string{rec.FrontLabel, rec.CoreLabel} {
			left = left || launchdTargetState(h.launchdPrint(ctx), launchdBackgroundDomain(rec.UID)+"/"+label) != serviceAbsent
		}
		if !left {
			return true
		}
	}
	return false
}

func routerServiceLoad(ctx context.Context, h routerServiceHost, rec routerServiceRecord) bool {
	if rec.Backend == "launchd" {
		for _, def := range []string{rec.CoreDefinition, rec.FrontDefinition} {
			if code, err := routerLaunchdBootstrap(ctx, h, rec, def); err != nil || code != 0 {
				return false
			}
		}
		return true
	}
	if code, err := h.run(ctx, "daemon-reload"); err != nil || code != 0 {
		return false
	}
	labels := []string{rec.CoreLabel, rec.FrontLabel}
	if _, had, err := readOptionalServiceBytes(rec.socketDefinition()); err == nil && had {
		labels = []string{rec.CoreLabel, routerSocketLabel(rec), rec.FrontLabel}
	}
	for _, label := range labels {
		if code, err := h.run(ctx, "enable", "--now", label); err != nil || code != 0 {
			return false
		}
	}
	return true
}

func routerServiceUnload(ctx context.Context, h routerServiceHost, rec routerServiceRecord) {
	if rec.Backend == "launchd" {
		for _, label := range []string{rec.FrontLabel, rec.CoreLabel} {
			for _, target := range rec.launchdTargets(label) {
				_, _ = h.run(ctx, "bootout", target)
			}
		}
		return
	}
	if _, had, err := readOptionalServiceBytes(rec.socketDefinition()); err == nil && had {
		_, _ = h.run(ctx, "disable", "--now", routerSocketLabel(rec))
	}
	_, _ = h.run(ctx, "disable", "--now", rec.FrontLabel)
	_, _ = h.run(ctx, "disable", "--now", rec.CoreLabel)
}

func (h routerServiceHost) reviewWords(need, executable, address string) string {
	units, holder := "two launchd jobs", "launchd"
	if h.backend() == "systemd" {
		units, holder = "two systemd user services, and a systemd socket unit for the port", "systemd"
	}
	first := "First installs the router service: " + units + ". They run " + executable + ", start at login and keep running when BB or Studio quits. "
	if need == routerFixRepair {
		first = "First repairs the router service: registers it again as " + units + ". They run " + executable + ". "
	}
	return first + holder + " opens " + address + " for the front and holds the port also while the front restarts, so no other program can open it. The front answers only there, with a certificate made on this computer, and forwards to the provider's own address."
}
