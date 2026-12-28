package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/testask"
	"github.com/looptender/looptender/internal/userdir"
)

const peerCheckRole = "__peer-check"

func init() {
	if len(os.Args) != 3 || os.Args[1] != peerCheckRole {
		return
	}
	if os.Args[2] == "report" {
		fmt.Print(studioTerminalCaller(os.LookupEnv, studioTerminalAncestors) != "")
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], peerCheckRole, "report")
	cmd.Env = withoutMarkers(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		os.Exit(3)
	}
	fmt.Print(string(out))
	os.Exit(0)
}

func withoutMarkers(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(pair string) bool {
		name, _, _ := strings.Cut(pair, "=")
		return slices.Contains(completionMarkers, name)
	})
}

func TestStudioTerminalWindowsSeesAnAgentThatHidItsMarker(t *testing.T) {
	for marker, want := range map[string]string{"": "false", "BB_THREAD_ID": "true", "LOOPTENDER_SUPERVISED_LOOP": "true"} {
		cmd := exec.Command(os.Args[0], peerCheckRole, "hop")
		cmd.Env = withoutMarkers(os.Environ())
		if marker != "" {
			cmd.Env = append(cmd.Env, marker+"=example")
		}
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != want {
			t.Errorf("started below %q: %s %v, want %s", marker, out, err, want)
		}
	}
}

func TestStudioTerminalWindowsFindsTheDefaultHandler(t *testing.T) {
	scheme := fmt.Sprintf("looptender-example-%d", os.Getpid())
	root := `Software\Classes\` + scheme
	register := func(program string) {
		for path, values := range map[string]map[string]string{
			root:                         {"": "URL:example", "URL Protocol": ""},
			root + `\shell`:              {},
			root + `\shell\open`:         {},
			root + `\shell\open\command`: {"": `"` + program + `" -- "%1"`},
		} {
			key, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.SET_VALUE)
			if err != nil {
				t.Fatal(err)
			}
			for name, value := range values {
				if err := key.SetStringValue(name, value); err != nil {
					t.Fatal(err)
				}
			}
			key.Close()
		}
	}
	t.Cleanup(func() {
		for _, path := range []string{`\shell\open\command`, `\shell\open`, `\shell`, ``} {
			_ = registry.DeleteKey(registry.CURRENT_USER, root+path)
		}
	})
	if got, err := panelWindowsHandler(scheme); err == nil {
		t.Fatalf("a scheme nothing opens gave %q", got)
	}
	browser := filepath.Join(t.TempDir(), "Example Browser.exe")
	if err := os.WriteFile(browser, []byte("example"), 0o700); err != nil {
		t.Fatal(err)
	}
	register(browser)
	if got, err := panelWindowsHandler(scheme); err != nil || !strings.EqualFold(got, browser) {
		t.Errorf("handler %q %v, want %q", got, err, browser)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	register(filepath.Join(system, "rundll32.exe"))
	if got, err := panelWindowsHandler(scheme); err == nil {
		t.Errorf("a Windows component was taken as the browser: %q", got)
	}
	if windows.GetCurrentProcessToken().IsElevated() {
		if got, err := panelWindowsBrowser(scheme); err == nil || !strings.Contains(err.Error(), "administrator") {
			t.Errorf("an administrator's terminal would start %q, %v", got, err)
		}
	}
}

func TestStudioAskWindowsProgramAndEnvironment(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	npm := filepath.Join(os.Getenv("APPDATA"), "npm")
	program := testask.Install(t, npm, testask.Answers)
	if err := os.WriteFile(filepath.Join(npm, "claude"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"Path=" + system, "SystemRoot=" + os.Getenv("SystemRoot"), "APPDATA=" + os.Getenv("APPDATA"), "USERPROFILE=" + os.Getenv("USERPROFILE"), "anthropic_api_key=example"}
	for _, selected := range []string{filepath.Join(npm, "gone.exe"), filepath.Join(npm, "claude"), program.Path} {
		acct := studioAskAccount(accounts.Entry{ID: "acct-example", Provider: "claude-code", Mode: "inherited", CLI: selected}, env)
		if acct.NoProgram || !strings.EqualFold(acct.Executable, program.Path) {
			t.Errorf("selected %q: %+v, want %q", selected, acct, program.Path)
		}
		path := studioAskEnv(acct.Env, "PATH")
		if dirs := filepath.SplitList(path); len(dirs) < 2 || !strings.EqualFold(dirs[0], npm) || !slices.ContainsFunc(dirs, func(d string) bool { return strings.EqualFold(d, system) }) {
			t.Errorf("PATH %q", path)
		}
		for _, pair := range acct.Env {
			if strings.HasPrefix(pair, "Path=") || strings.HasPrefix(strings.ToUpper(pair), "ANTHROPIC_API_KEY=") {
				t.Errorf("the turn would get %s", pair)
			}
		}
	}
	if out, err := exec.Command("icacls", npm, "/grant", "*S-1-1-0:(OI)(CI)M").CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if acct := studioAskAccount(accounts.Entry{ID: "acct-example", Provider: "claude-code", Mode: "inherited", CLI: program.Path}, env); !acct.NoProgram {
		t.Errorf("a program everyone can change was accepted: %+v", acct)
	}
}

type studioAskProgramRun struct {
	page, origin, form string
	cookie             *http.Cookie
}

func (r studioAskProgramRun) post(t *testing.T, rest, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, r.page+rest, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Origin": r.origin, "Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "same-origin", "Sec-Fetch-Dest": "empty", "Content-Type": "application/json", panelFormHeader: r.form} {
		req.Header.Set(name, value)
	}
	withCookie(r.cookie)(req)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	reply, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(reply)
}

func (r studioAskProgramRun) ask(t *testing.T) string {
	t.Helper()
	status, body := r.post(t, studioAskPath, `{"question":"what needs me?"}`)
	var started struct{ Conversation string }
	if status != http.StatusAccepted || json.Unmarshal([]byte(body), &started) != nil {
		t.Fatalf("question: %d %s", status, body)
	}
	return started.Conversation
}

func (r studioAskProgramRun) answer(t *testing.T, conversation string) ask.Exchange {
	t.Helper()
	for end := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		resp, body := dockRequest(t, http.MethodGet, r.page+studioAskPrefix+conversation, withCookie(r.cookie))
		var c ask.Conversation
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &c) != nil || len(c.Exchanges) != 1 {
			t.Fatalf("conversation: %d %s", resp.StatusCode, body)
		}
		if c.Exchanges[0].Outcome != "answering" {
			return c.Exchanges[0]
		}
		if time.Now().After(end) {
			t.Fatal("no answer")
		}
	}
}

func TestStudioProgramOpensAndAsksOnWindows(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	directory := dockScratch(t, t.TempDir(), time.Now().UTC())
	provider := testask.Install(t, filepath.Join(t.TempDir(), "Example Person, a & b"), testask.Answers)
	catalog, err := userdir.Config("accounts")
	if err != nil {
		t.Fatal(err)
	}
	var account accounts.Entry
	if err := accounts.Update(catalog, func(f *accounts.File) error {
		account = accounts.NewEntry(*f, accounts.Entry{Label: "Example A", Provider: "claude-code", Mode: "inherited", CLI: provider.Path, Workdir: filepath.Dir(provider.Path)}, "test", time.Now().UTC(), os.Environ())
		f.Entries = append(f.Entries, account)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	opener := studioTerminalOpener(t)
	program := filepath.Join(t.TempDir(), "looptender.exe")
	if out, err := exec.Command("go", "build", "-o", program, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	out, errs := &dockBuffer{}, &dockBuffer{}
	cmd := exec.Command(program, "studio", "--offline", "--directory", directory)
	cmd.Env = withoutMarkers(os.Environ())
	cmd.Stdout, cmd.Stderr = out, errs
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	launch, address := studioTerminalLaunched(t, opener)
	if address == "" || studioTerminalOpening.MatchString(out.String()) {
		t.Fatalf("address %q, printed:\n%s\n%s", address, out.String(), errs.String())
	}
	sd, err := windows.GetNamedSecurityInfo(launch, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if list := sd.String(); strings.Count(list, "(") != 3 || !strings.Contains(list, ";;;SY)") || !strings.Contains(list, ";;;BA)") {
		t.Errorf("the page that holds the address has the access list %s", list)
	}
	target, cookie := panelRedeem(t, address)
	origin := address[:strings.Index(address, "/open/")]
	run := studioAskProgramRun{page: origin + strings.TrimSuffix(target, studioPagePrefix), origin: origin, cookie: cookie}
	var info studioInfo
	if _, body := dockRequest(t, http.MethodGet, run.page+studioAPIPrefix, withCookie(cookie)); json.Unmarshal([]byte(body), &info) != nil || info.Ask == nil || info.Ask.State != "off" || info.Changes != "off" || info.Person {
		t.Fatalf("info: %s", body)
	}
	if status, _ := run.post(t, studioAskPath, `{"question":"what needs me?"}`); status != http.StatusForbidden {
		t.Fatalf("a question without the form value: %d", status)
	}
	run.form = info.Form
	if status, body := run.post(t, studioSettingsPath+"/confirm", "{}"); status != http.StatusForbidden || !strings.Contains(body, studioTerminalRefusal) {
		t.Fatalf("a change with Ask's form value: %d %s", status, body)
	}
	settings := `{"config":{"routes":[{"account":"` + account.ID + `","model":"claude-haiku-5-5","effort":"low"}],"caps":{"toolCalls":8,"seconds":120,"perDay":60},"retention":{"days":30,"conversations":500}}}`
	if status, body := run.post(t, studioAskPrefix+"settings", settings); status != http.StatusOK {
		t.Fatalf("choosing a route: %d %s", status, body)
	}

	exchange := run.answer(t, run.ask(t))
	if exchange.Outcome != ask.Answered || exchange.Answer == nil || len(exchange.Answer.Sources) != 1 || exchange.Answer.Sources[0].Label != "snapshot" || exchange.Answer.Parts[0].T != testask.AnswerText {
		failure, _ := os.ReadFile(filepath.Join(filepath.Dir(provider.Path), "failure"))
		t.Fatalf("answer: %+v %s", exchange, failure)
	}
	if !testask.Watch(t, provider.Call(t).Leftover)() {
		t.Error("a program the answered turn started is still running")
	}

	provider.Behave(t, testask.KeepsRunning)
	conversation := run.ask(t)
	ended := testask.Watch(t, provider.Call(t).Leftover)
	if status, body := run.post(t, studioAskPath, `{"question":"another?"}`); status != http.StatusTooManyRequests {
		t.Errorf("two questions at once: %d %s", status, body)
	}
	if err := windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, uint32(cmd.Process.Pid)); err != nil {
		t.Fatalf("console event: %v", err)
	}
	select {
	case err := <-exited:
		if err != nil || errs.String() != "" {
			t.Fatalf("the program did not stop cleanly: %v\n%s", err, errs.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the program did not stop")
	}
	if !ended() {
		t.Error("stopping Studio left the turn's programs running")
	}
	stored := ask.AskDir(filepath.Dir(panelClientsDir("")))
	c, err := ask.NewStore(stored).Load(conversation)
	if err != nil || c.Exchanges[0].Outcome != ask.Stopped {
		t.Errorf("the stopped question reads %+v, %v", c.Exchanges, err)
	}
	usage, err := ask.LoadUsage(stored)
	if err != nil || usage.QuestionsToday(time.Now()) != 2 {
		t.Errorf("counted %d questions, want 2: %v", usage.QuestionsToday(time.Now()), err)
	}
	if _, err := os.Stat(filepath.Dir(launch)); !os.IsNotExist(err) {
		t.Errorf("Studio left its folder: %v", err)
	}
}
