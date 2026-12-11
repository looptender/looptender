//go:build unix

package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/pointer"
)

const routerCodexConfigName = "config.toml"

var routerConfirmInput = func() (io.Reader, bool) {
	return os.Stdin, isTerminal(os.Stdin)
}

func routerBBCodexFolderRefusal(entries []accounts.Entry, id, codexHome, userHome string) string {
	for _, e := range entries {
		if e.ID == id && e.Mode == "inherited" {
			return "the Codex home " + codexHome + " is an inherited entry, which every Codex launch uses, so it cannot be a folder used only by BB. Sign in to a new, empty folder for BB and add that one"
		}
	}
	if userHome != "" && canonicalDir(codexHome) == canonicalDir(filepath.Join(userHome, ".codex")) {
		return "the Codex home " + codexHome + " is Codex's default folder, which every Codex launch uses, so it cannot be a folder used only by BB. Sign in to a new, empty folder for BB and add that one"
	}
	path := filepath.Join(codexHome, routerCodexConfigName)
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

func confirmBBCodexFolder(e env, p routerCodexPlan, trustFile string) (int, bool) {
	fmt.Fprintf(e.stdout, "This prepares %s as a Codex folder used only by BB's threads. It writes %s (mode 0600):\n", p.CodexHome, p.Profile)
	fmt.Fprintf(e.stdout, "  %s", pointer.CodexStoreLine)
	fmt.Fprintf(e.stdout, "  model_provider = %q, with a [model_providers.%s] entry whose address is the router's front, %s\n", pointer.CodexProfile, pointer.CodexProfile, p.FrontURL)
	fmt.Fprintln(e.stdout, "Every Codex launch in that folder then goes through the router's front. looptender does not sign in, does not read or copy the folder's login, and does not set anything in BB.")
	fmt.Fprintln(e.stdout, routerBBCodexDownText(p.CodexHome)+".")
	fmt.Fprint(e.stdout, "Afterwards you give BB's threads the folder and the certificate yourself:\n"+routerBBCodexEnvLines(p.CodexHome, trustFile))
	in, terminal := routerConfirmInput()
	if !terminal {
		e.errf("router: not turned on, nothing changed: --bb-only asks for your confirmation at a terminal.")
		return exitFailed, false
	}
	fmt.Fprintf(e.stdout, "\nPrepare %s for BB's Codex threads? (yes/no) [no]: ", p.CodexHome)
	line, _ := bufio.NewReader(in).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(line)); a != "yes" && a != "y" {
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
