//go:build unix

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/router/pointer"
)

const routerCodexConfigName = "config.toml"

const routerBBCodexRecovery = "check and repair the front with `looptender router service status`, or run `looptender router off`, which needs no front; threads there then use that folder's own login from their next turn"

var routerConfirmInput = func() (io.Reader, bool) {
	return os.Stdin, isTerminal(os.Stdin)
}

type routerBBFolderCheck struct {
	Entries    []accounts.Entry
	ID         string
	CodexHome  string
	UserHome   string
	ShellHome  string
	RouteUses  []string
	Pointers   map[string]pointerEntry
	ProfileHas bool
}

func routerBBCodexFolderRefusal(c routerBBFolderCheck) string {
	every := " cannot be a folder used only by BB. Sign in to a new, empty folder for BB and add that one"
	for _, e := range c.Entries {
		if e.ID == c.ID && e.Mode == "inherited" {
			return "the Codex home " + c.CodexHome + " is an inherited entry, which every Codex launch uses, so it" + every
		}
	}
	want := canonicalDir(c.CodexHome)
	if c.UserHome != "" && want == canonicalDir(filepath.Join(c.UserHome, ".codex")) {
		return "the Codex home " + c.CodexHome + " is Codex's default folder, which every Codex launch uses, so it" + every
	}
	if c.ShellHome != "" && want == canonicalDir(c.ShellHome) {
		return "the Codex home " + c.CodexHome + " is the CODEX_HOME of this shell, so Codex launches from here use it, and it" + every
	}
	if len(c.RouteUses) > 0 {
		return "the Codex home " + c.CodexHome + " is used by " + strings.Join(c.RouteUses, ", ") + ", whose launches have no router certificate, so it" + every
	}
	if c.ProfileHas {
		return "the Codex home " + c.CodexHome + " already has the looptender profile (" + pointer.CodexProfileFile + "), which launches with -p looptender use, so it" + every
	}
	for _, pe := range c.Pointers {
		if canonicalDir(filepath.Dir(pe.Path)) == want {
			return "the Codex home " + c.CodexHome + " already points at the router (" + pe.Path + "), so it is not prepared again"
		}
	}
	path := filepath.Join(c.CodexHome, routerCodexConfigName)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil || !st.Mode().IsRegular() {
		return path + " cannot be read as a plain file, so the folder is not prepared"
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return path + " cannot be read, so the folder is not prepared"
	}
	if string(b) != pointer.CodexStoreLine {
		return path + " already holds settings. A folder used only by BB is prepared before anything but its sign-in writes there; sign in to a new, empty folder for BB"
	}
	return ""
}

func routerCodexRouteUses(codexHome, accountID string) []string {
	want := canonicalDir(codexHome)
	sameDir := func(d string) bool { return d != "" && canonicalDir(d) == want }
	uses := func(a config.Agent) bool {
		if a.Codex == nil && a.Provider != "codex" {
			return false
		}
		if accountID != "" && a.Account == accountID {
			return true
		}
		_, d := accounts.RouteSelection(a)
		return sameDir(d)
	}
	var out []string
	if regDir, err := registryDirectory(""); err == nil {
		if reg, err := registry.Load(regDir); err == nil {
			for _, entry := range reg.Entries {
				cfg, ok := clientConfig(entry)
				if !ok {
					continue
				}
				if uses(cfg.Loop.Agent) {
					out = append(out, "loop "+entry.Loop)
				}
				if cfg.FallbackSet != nil {
					for _, c := range cfg.FallbackSet.Candidates {
						if uses(c.Agent) || sameDir(c.Probe.Env["CODEX_HOME"]) {
							out = append(out, "route "+c.ID+" of loop "+entry.Loop)
						}
					}
				}
			}
		}
	}
	if path, err := config.StandardRoutesPath(); err == nil {
		if list, err := config.LoadRoutes(path); err == nil {
			for _, rt := range list.Routes {
				if rt.Provider != "codex" {
					continue
				}
				if (accountID != "" && rt.Account == accountID) || sameDir(rt.AccountDir) || sameDir(rt.Probe.AccountDir) {
					out = append(out, "standard route "+rt.ID)
				}
			}
		}
	}
	return out
}

func confirmBBCodexFolder(e env, p routerCodexPlan, trustFile string) (int, bool) {
	fmt.Fprintf(e.stdout, "This prepares %s as a Codex folder used only by BB's threads. It writes %s (mode 0600) with exactly these bytes, where <client secret> stands for a new secret issued only after you confirm:\n\n", p.CodexHome, p.Profile)
	fmt.Fprintf(e.stdout, "%s\n", pointer.CodexConfigFile(p.FrontURL, "<client secret>"))
	fmt.Fprintln(e.stdout, "Every Codex launch in that folder then goes through the router's front. looptender does not sign in, does not read or copy the folder's login, and does not set anything in BB.")
	fmt.Fprintln(e.stdout, routerBBCodexDownText(p.CodexHome)+".")
	fmt.Fprint(e.stdout, "Afterwards you give BB's threads the folder and the certificate yourself:\n"+routerBBCodexEnvLines(p.CodexHome, trustFile))
	fmt.Fprintln(e.stdout, "This question guards against mistakes, not against an agent that can answer it.")
	in, terminal := routerConfirmInput()
	if !terminal {
		e.errf("router: not turned on, nothing changed: --bb-only asks for your confirmation at a terminal.")
		return exitFailed, false
	}
	fmt.Fprintf(e.stdout, "\nType yes to prepare %s for BB's Codex threads [no]: ", p.CodexHome)
	line, _ := bufio.NewReader(in).ReadString('\n')
	if strings.TrimSpace(line) != "yes" {
		fmt.Fprintln(e.stdout, "Cancelled: nothing written.")
		return exitOK, false
	}
	return exitOK, true
}

func routerBBCodexEnvLines(codexHome, trustFile string) string {
	return fmt.Sprintf("  printf '%%s' %s | bb machine env set CODEX_HOME --project <project-id>\n  printf '%%s' %s | bb machine env set %s --project <project-id>\n", shellQuote(codexHome), shellQuote(trustFile), pointer.CodexTrustEnv)
}

func routerBBCodexEnvText(codexHome, trustFile string) string {
	return "Give BB's threads the folder and the certificate yourself, for one project (or without --project for every thread). looptender does not set them; they apply from each thread's next turn:\n" + routerBBCodexEnvLines(codexHome, trustFile)
}

func routerBBCodexDownText(codexHome string) string {
	return "BB's Codex threads in " + codexHome + " go only through the router's front: while the front is not running, or without " + pointer.CodexTrustEnv + ", their turns fail and do not fall back to that folder's own login"
}

func routerBBCodexStandingText(codexHome string) string {
	return routerBBCodexDownText(codexHome) + ". If that happens, " + routerBBCodexRecovery
}

func routerBBCodexFailingText(codexHome string) string {
	return "BB's Codex threads in " + codexHome + " are failing now: the router's front does not answer, and they do not fall back to that folder's own login. To recover, " + routerBBCodexRecovery
}

func routerChangedPointerText(path string, codex bool) string {
	what := "its pointer to the router"
	if codex {
		what = pointer.CodexPointerLines()
	}
	return path + " was changed since looptender wrote it and still points at the router. Remove " + what + " yourself, then run `looptender router off` again"
}

func routerLeftoverPointerText(path string) string {
	return path + " still holds the router's pointer, already rewritten to the provider's own address. Run `looptender router off` again to remove it"
}

func routerFrontAnswersForDir(dir string) bool {
	rec, recorded, err := readRouterServiceRecord(dir)
	if err != nil || !recorded || rec.Port <= 0 || !rec.TLS {
		return false
	}
	return routerFrontAnswers(context.Background(), fmt.Sprintf("https://127.0.0.1:%d", rec.Port), filepath.Join(dir, routerFrontCertName))
}

func routerBBCodexLines(out routerStatusOut) []string {
	var lines []string
	for _, folder := range out.BBCodexFolders {
		if out.BBCodexFailing {
			lines = append(lines, routerBBCodexFailingText(folder)+".")
		} else {
			lines = append(lines, routerBBCodexStandingText(folder)+".")
		}
	}
	for _, path := range out.ChangedPointers {
		lines = append(lines, routerChangedPointerText(path, true)+".")
	}
	for _, path := range out.LeftoverPointers {
		lines = append(lines, routerLeftoverPointerText(path)+".")
	}
	return lines
}

func routerBBCodexPointed(dir string) ([]string, error) {
	if dir == "" {
		return nil, nil
	}
	ps, err := readPointerState(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, pe := range ps.Entries {
		if pe.Record.Kind == pointer.KindCodexConfig && !pe.Record.Unpointed {
			out = append(out, filepath.Dir(pe.Path))
		}
	}
	sort.Strings(out)
	return out, nil
}
