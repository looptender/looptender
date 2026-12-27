//go:build darwin || linux

package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/loopcert"
)

func (r *studioSwitchingRig) replaceFront(t *testing.T, start func(port string)) {
	t.Helper()
	r.fake.mu.Lock()
	r.fake.loaded[r.fake.front].stop()
	r.fake.mu.Unlock()
	start(strconv.Itoa(routerDefaultPort(r.fake.host.uid)))
}

func (r *studioSwitchingRig) frontFrom(dir string) func(string) {
	return func(port string) {
		rc := r.h.start("router", "front", "--dir", dir, "--port", port, "--upstream", r.h.provider.URL, "--drain", "1s")
		r.h.waitFor(rc, `front: listening on (http://127\.0\.0\.1:\d+)`)
	}
}

func (r *studioSwitchingRig) reports(t *testing.T) map[string]string {
	t.Helper()
	prev := routerStatusHost
	routerStatusHost = func() routerServiceHost { return r.fake.host }
	defer func() { routerStatusHost = prev }()
	_, service, _ := runRouterServiceWithHost(r.fake.host, "status", "--dir", r.h.routerDir)
	_, status, _ := runRouterCLI(t, "status", "--dir", r.h.routerDir)
	var rep doctorReport
	doctorRouter(context.Background(), &rep, r.h.routerDir, false)
	sw := routerSwitchingSummary(t.Context(), r.h.routerDir, r.h.accountsDir)
	return map[string]string{
		"router service status": service,
		"router status":         status,
		"doctor":                fmt.Sprintf("%+v", rep.Checks),
		"Studio":                fmt.Sprintf("%+v", sw.Problems),
	}
}

func TestARouterOfAnotherFolderIsNotTakenForThisOne(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	const says = "another router folder"
	for name, text := range r.reports(t) {
		if strings.Contains(text, says) || strings.Contains(text, "it is unknown whether") {
			t.Fatalf("%s doubts this folder's own front: %s", name, text)
		}
	}
	settings := filepath.Join(r.main.dir, "settings.json")
	pointed, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	other := shortRouterTestDir(t, "rother-")
	r.replaceFront(t, r.frontFrom(other))
	for name, text := range r.reports(t) {
		if !strings.Contains(text, says) {
			t.Errorf("%s does not name a front of another folder: %s", name, text)
		}
		if strings.Contains(text, other) {
			t.Errorf("%s shows the other folder: %s", name, text)
		}
	}
	if out := newPointerChecker(false).check(t.Context(), r.h.routerDir); out.Direct != 0 || out.Waiting {
		t.Errorf("the pointer check acted on it: %+v", out)
	}
	if now, _ := os.ReadFile(settings); string(now) != string(pointed) {
		t.Error("the settings changed")
	}
	if res := r.turn(t, false); res.Outcome != "done" {
		t.Fatalf("off: %+v", res)
	}
	calls := r.fake.count("boot")
	if p := r.prepare(true); p.Result == nil || p.Result.Outcome != "refused" || !strings.Contains(p.Result.Text, says) {
		t.Errorf("Studio offers to turn on over a front of another folder: %+v", p)
	}
	if code, _, errs := runRouterCLI(t, "on", "--dir", r.h.routerDir); code != exitFailed || !strings.Contains(errs, says) {
		t.Errorf("router on over a front of another folder: %d %s", code, errs)
	}
	if r.fake.count("boot") != calls {
		t.Errorf("a service was changed: %v", r.fake.calls)
	}
}

func TestStudioDoesNotInstallOverARouterOfAnotherFolder(t *testing.T) {
	prev := routerFixWait
	routerFixWait = 300 * time.Millisecond
	t.Cleanup(func() { routerFixWait = prev })
	r := newStudioSwitchingRig(t)
	r.frontFrom(shortRouterTestDir(t, "rother-"))(strconv.Itoa(routerDefaultPort(r.fake.host.uid)))
	p := r.prepare(true)
	if p.Result == nil || p.Result.Outcome != "refused" || !strings.Contains(p.Result.Text, "another router folder") {
		t.Fatalf("prepare: %+v", p)
	}
	r.nothingLeft(t)
}

func (r *studioSwitchingRig) serveFront(t *testing.T, answer string) func(string) {
	return func(port string) {
		t.Helper()
		ln, err := net.Listen("tcp4", "127.0.0.1:"+port)
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, answer) })}
		go srv.Serve(ln)
		t.Cleanup(func() { srv.Close() })
	}
}

func TestAFrontThatDoesNotSayItsFolderIsUnknown(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	r.replaceFront(t, r.serveFront(t, `{"front":1,"open":0}`))
	for name, text := range r.reports(t) {
		if !strings.Contains(text, "it is unknown whether the front on port") || !strings.Contains(text, "looptender router service install") || strings.Contains(text, "not answering") || strings.Contains(text, "another router folder") {
			t.Errorf("%s: %s", name, text)
		}
	}
	_, out, _ := runRouterServiceWithHost(r.fake.host, "status", "--json", "--dir", r.h.routerDir)
	var rep routerServiceReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.FrontPort != "unknown" {
		t.Fatalf("%v %+v", err, rep)
	}
	if res := r.turn(t, false); res.Outcome != "done" {
		t.Fatalf("off: %+v", res)
	}
	if p := r.prepare(true); p.Preview == nil || !strings.Contains(strings.Join(dockLineTexts(p.Preview.Lines), " "), "First repairs the router service") {
		t.Fatalf("prepare: %+v", p.Result)
	}
	if code, _, errs := runRouterCLI(t, "on", "--dir", r.h.routerDir); code != exitFailed || !strings.Contains(errs, "it is unknown whether") {
		t.Fatalf("router on: %d %s", code, errs)
	}
}

func TestRouterServiceStatusSaysWhoAnswersOnThePort(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	want := func(state, says string) {
		t.Helper()
		_, out, _ := runRouterServiceWithHost(r.fake.host, "status", "--json", "--dir", r.h.routerDir)
		var rep routerServiceReport
		if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.FrontPort != state || !strings.Contains(rep.Message, says) {
			t.Fatalf("want %s: %v %+v", state, err, rep)
		}
	}
	want("own", "installed and loaded.")
	r.replaceFront(t, func(string) {})
	want("not_answering", "not answering on port")
	r.serveFront(t, "hello")(strconv.Itoa(routerDefaultPort(r.fake.host.uid)))
	want("other_program", "held by another program")
}

func TestTheFrontsAnswerNamesNoFolder(t *testing.T) {
	r := newStudioSwitchingRig(t)
	_, url := r.h.startFront("0")
	resp, err := http.Get(url + "/looptender/front")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var got map[string]any
	if err := json.Unmarshal(body, &got); err != nil || len(got) != 3 || got["front"] != 1.0 || got["open"] != 0.0 {
		t.Fatalf("%v %s", err, body)
	}
	id, err := channel.FolderIdentity(r.h.routerDir)
	if err != nil || len(id) != 16 || got["folder"] != id || strings.Contains(string(body), filepath.Base(r.h.routerDir)) {
		t.Fatalf("%v %s, want %s", err, body, id)
	}
	if err := os.Chmod(r.h.routerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if v := checkFront(t.Context(), r.h.routerDir, frontTarget{url: url}, ownFrontLimit); v != frontUnidentified {
		t.Fatalf("a folder that cannot be trusted: %v", v)
	}
}

func TestTheFoldersOwnCertificateIdentifiesItsFront(t *testing.T) {
	dir, other := shortRouterTestDir(t, "rtls-"), shortRouterTestDir(t, "rtls-")
	cert, pem, err := loopcert.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dir, other} {
		if err := os.WriteFile(filepath.Join(d, routerFrontCertName), pem, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(healthyFront), TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, ErrorLog: log.New(io.Discard, "", 0)}
	go srv.ServeTLS(ln, "", "")
	t.Cleanup(func() { srv.Close() })
	target := frontTarget{url: "https://" + ln.Addr().String(), trust: filepath.Join(dir, routerFrontCertName)}
	if v := checkFront(t.Context(), dir, target, ownFrontLimit); v != frontAnswers {
		t.Errorf("its own certificate: %v", v)
	}
	if v := checkFront(t.Context(), other, target, ownFrontLimit); v != frontUnidentified {
		t.Errorf("a certificate from elsewhere: %v", v)
	}
}

func TestASystemdRepairRestartsWhatIsRunning(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	prev := routerFixWait
	routerFixWait = time.Millisecond
	t.Cleanup(func() { routerFixWait = prev })
	h, dir, _, _, _ := makeFakeRouterServiceHost(t, "linux")
	port := strconv.Itoa(routerDefaultPort(reserveRouterUser(t)))
	if code, _, errs := runRouterServiceWithHost(h, "install", "--dir", dir, "--port", port); code != exitOK {
		t.Fatalf("install: %d %s", code, errs)
	}
	rec, _, err := readRouterServiceRecord(dir)
	if err != nil {
		t.Fatal(err)
	}
	h.query = func(_ context.Context, args ...string) ([]byte, int, error) {
		unit := args[len(args)-1]
		return []byte("Id=" + unit + "\nLoadState=loaded\nActiveState=active\nUnitFileState=enabled\nFragmentPath=" + filepath.Join(h.definitionDir(), unit) + "\nDropInPaths=\n"), 0, nil
	}
	var calls []string
	run := h.run
	h.run = func(ctx context.Context, args ...string) (int, error) {
		calls = append(calls, strings.Join(args, " "))
		return run(ctx, args...)
	}
	routerServiceApplyFix(t.Context(), h, routerServiceFix{need: routerFixRepair, record: rec})
	if len(calls) < 2 || calls[0] != "disable --now "+rec.FrontLabel || calls[1] != "disable --now "+rec.CoreLabel {
		t.Fatalf("a repair left the running units as they were: %v", calls)
	}
}
