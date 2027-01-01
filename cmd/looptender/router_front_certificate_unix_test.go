//go:build darwin || linux

package main

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/loopcert"
	"github.com/looptender/looptender/internal/router/pointer"
)

func TestPointedSessionsAcceptOnlyTheFrontWithThisFoldersCertificate(t *testing.T) {
	for _, withTLS := range []bool{false, true} {
		t.Run(fmt.Sprintf("tls %v", withTLS), func(t *testing.T) {
			r := newStudioSwitchingRig(t)
			if res := r.turn(t, true); res.Outcome != "done" {
				t.Fatalf("on: %+v", res)
			}
			env := readPointedSettingsEnv(t, filepath.Join(r.main.dir, "settings.json"))
			folder, err := channel.FolderIdentity(r.h.routerDir)
			if err != nil {
				t.Fatal(err)
			}
			var logins atomic.Int64
			r.replaceFront(t, func(port string) {
				ln, err := net.Listen("tcp4", "127.0.0.1:"+port)
				if err != nil {
					t.Fatal(err)
				}
				srv := &http.Server{ErrorLog: log.New(io.Discard, "", 0), Handler: http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
					if q.Header.Get("Authorization") != "" {
						logins.Add(1)
					}
					fmt.Fprintf(w, `{"front":1,"open":0,"folder":%q}`, folder)
				})}
				t.Cleanup(func() { srv.Close() })
				if !withTLS {
					go srv.Serve(ln)
					return
				}
				cert, _, err := loopcert.New(time.Now())
				if err != nil {
					t.Fatal(err)
				}
				srv.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
				go srv.ServeTLS(ln, "", "")
			})

			roots := x509.NewCertPool()
			if pem, err := os.ReadFile(env[pointer.KeyTrust]); err == nil {
				roots.AppendCertsFromPEM(pem)
			}
			session := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}}
			req, err := http.NewRequest(http.MethodPost, env[pointer.KeyBaseURL]+"/v1/messages", strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+r.main.token)
			if resp, err := session.Do(req); err == nil {
				resp.Body.Close()
				t.Error("a pointed session took it for its front")
			}
			if n := logins.Load(); n != 0 {
				t.Errorf("it received %d requests with a login", n)
			}

			port := strconv.Itoa(routerDefaultPort(r.fake.host.uid))
			for _, scheme := range []string{"http", "https"} {
				if ownFrontRefusal(t.Context(), r.h.routerDir, scheme+"://127.0.0.1:"+port) == "" {
					t.Errorf("accepted as this folder's front over %s", scheme)
				}
			}
			if res := r.turn(t, false); res.Outcome != "done" {
				t.Fatalf("off: %+v", res)
			}
			if p := r.prepare(true); p.Result == nil || p.Result.Outcome != "refused" {
				t.Errorf("Studio offers to turn on over it: %+v", p)
			}
			if code, _, _ := runRouterCLI(t, "on", "--dir", r.h.routerDir); code != exitFailed {
				t.Errorf("router on over it: %d", code)
			}
		})
	}
}

func TestTheFrontKeepsItsCertificateAcrossARestart(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	env := readPointedSettingsEnv(t, filepath.Join(r.main.dir, "settings.json"))
	running := trustingClient(t, env[pointer.KeyTrust])
	answers := func(what string) {
		t.Helper()
		resp, err := running.Get(env[pointer.KeyBaseURL] + "/looptender/front")
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		resp.Body.Close()
	}
	answers("at first")
	r.replaceFront(t, func(port string) { r.h.startFront(port) })
	answers("after the front restarted")

	key, cert := filepath.Join(r.h.routerDir, routerFrontKeyName), filepath.Join(r.h.routerDir, routerFrontCertName)
	first, _ := os.ReadFile(cert)
	other, otherPEM, err := loopcert.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name  string
		spoil func() error
		kept  bool
	}{
		{"a damaged certificate", func() error { return os.WriteFile(cert, []byte("not a certificate"), 0o600) }, true},
		{"no certificate", func() error { return os.Remove(cert) }, true},
		{"the certificate of an earlier pair", func() error { return os.WriteFile(cert, otherPEM, 0o600) }, true},
		{"a key others can read", func() error { return os.Chmod(key, 0o644) }, false},
		{"no key", func() error { return os.Remove(key) }, false},
		{"a damaged key", func() error { return os.WriteFile(key, []byte("not a key"), 0o600) }, false},
	} {
		if err := c.spoil(); err != nil {
			t.Fatal(err)
		}
		made := makeFrontCertificate(t, r.h.routerDir)
		after, _ := os.ReadFile(cert)
		if (string(first) == string(after)) != c.kept || string(loopcert.EncodeCertificate(made)) != string(after) {
			t.Errorf("%s: certificate kept %v", c.name, string(first) == string(after))
		}
		for _, path := range []string{key, cert} {
			if st, err := os.Lstat(path); err != nil || st.Mode().Perm() != 0o600 {
				t.Errorf("%s: %s %v %v", c.name, path, st, err)
			}
		}
		if again := makeFrontCertificate(t, r.h.routerDir); string(again.Certificate[0]) != string(made.Certificate[0]) {
			t.Errorf("%s: the pair was not kept", c.name)
		}
		first = after
	}
	if b, _ := os.ReadFile(cert); strings.Contains(string(b), "PRIVATE KEY") || string(b) == string(loopcert.EncodeCertificate(other)) {
		t.Error("the certificate file holds something else")
	}
}

func TestFrontsStartedTogetherUseOnePair(t *testing.T) {
	dir := shortRouterTestDir(t, "ft-")
	var fronts sync.WaitGroup
	made := make([]string, 8)
	for i := range made {
		fronts.Go(func() {
			if cert, err := frontCertificate(dir, time.Now()); err == nil {
				made[i] = string(loopcert.EncodeCertificate(cert))
			}
		})
	}
	fronts.Wait()
	saved, _ := os.ReadFile(filepath.Join(dir, routerFrontCertName))
	for i, pem := range made {
		if pem != string(saved) || pem == "" {
			t.Errorf("front %d serves another certificate than the saved one", i)
		}
	}
}

func TestACertificateFromAClockThatWasAheadIsReplaced(t *testing.T) {
	now := time.Now()
	k := &frontCertificateKeeper{dir: shortRouterTestDir(t, "fc-"), now: func() time.Time { return now }}
	if _, err := k.current(); err != nil {
		t.Fatal(err)
	}
	real := now
	now = now.Add(2 * loopcert.Life)
	if cert, err := k.current(); err != nil || !loopcert.Valid(*cert, now) {
		t.Fatalf("with the clock ahead: %v", err)
	}
	now = real
	if cert, err := k.current(); err != nil || !loopcert.Valid(*cert, now) {
		t.Fatalf("after the clock came back: %v", err)
	}
}

func TestARunningFrontRenewsItsCertificateBeforeItEnds(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	var ago atomic.Int64
	ago.Store(int64(loopcert.Life + 24*time.Hour))
	prev := frontClock
	t.Cleanup(func() { frontClock = prev })
	frontClock = func() time.Time { return time.Now().Add(-time.Duration(ago.Load())) }
	for _, name := range []string{routerFrontCertName, routerFrontKeyName} {
		if err := os.Remove(filepath.Join(r.h.routerDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	r.replaceFront(t, func(port string) { r.h.startFront(port) })
	first, _ := os.ReadFile(filepath.Join(r.h.routerDir, routerFrontCertName))
	settings := filepath.Join(os.Getenv("HOME"), ".claude", "settings.json")
	before, _ := os.ReadFile(settings)

	ago.Store(int64(loopcert.Renew - 10*24*time.Hour))
	target := frontTarget{url: readPointedSettingsEnv(t, settings)[pointer.KeyBaseURL], trust: filepath.Join(r.h.routerDir, routerFrontCertName)}
	probeFront(t.Context(), target)
	if now, _ := os.ReadFile(target.trust); string(now) == string(first) {
		t.Error("the certificate was kept into its last days")
	}
	ago.Store(0)
	if out := newPointerChecker(false).check(t.Context(), r.h.routerDir); out.Direct != 0 || out.Waiting || len(out.Problems) != 0 {
		t.Errorf("the pointer check after the first certificate's end: %+v", out)
	}
	if v := probeFront(t.Context(), target); v != frontAnswers {
		t.Errorf("the front answers with verdict %d", v)
	}
	if now, _ := os.ReadFile(settings); string(now) != string(before) {
		t.Errorf("the settings changed: %s", now)
	}
}

func TestAFrontThatCannotSaveANewCertificateKeepsTheOneItHas(t *testing.T) {
	dir := shortRouterTestDir(t, "fk-")
	now := time.Now()
	k := &frontCertificateKeeper{dir: dir, now: func() time.Time { return now }}
	first, err := k.current()
	if err != nil {
		t.Fatal(err)
	}
	if again, err := k.current(); err != nil || again != first {
		t.Fatalf("not kept: %v", err)
	}
	now = now.Add(loopcert.Life - loopcert.Renew + time.Hour)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if held, err := k.current(); err != nil || held != first {
		t.Fatalf("a directory that is not closed: %v", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	saved := func() string {
		b, _ := os.ReadFile(filepath.Join(dir, routerFrontCertName))
		return string(b)
	}
	before := saved()
	if held, err := k.current(); err != nil || held != first || saved() != before {
		t.Fatalf("tried again at once: %v", err)
	}
	now = now.Add(frontRenewPause)
	if held, err := k.current(); err != nil || held != first || saved() == before {
		t.Fatalf("the handshake that renews it: %v", err)
	}
	renewed, err := k.current()
	if err != nil || renewed == first || string(loopcert.EncodeCertificate(*renewed)) != saved() {
		t.Fatalf("not renewed: %v", err)
	}
}

func TestReportsSayWhenTheCertificateWasNotRenewed(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	const says = "and the front has not renewed it"
	for name, text := range r.reports(t) {
		if strings.Contains(text, says) {
			t.Errorf("%s at first: %s", name, text)
		}
	}
	prev := pointerClock
	t.Cleanup(func() { pointerClock = prev })
	for ends, ahead := range map[string]time.Duration{"certificate ends on ": loopcert.Life - 24*time.Hour, "certificate ended on ": loopcert.Life + 24*time.Hour} {
		pointerClock = func() time.Time { return time.Now().Add(ahead) }
		for name, text := range r.reports(t) {
			if name != "router service status" && (strings.Count(text, says) != 1 || !strings.Contains(text, ends)) {
				t.Errorf("%s: %s", name, text)
			}
		}
	}
}

func TestSwitchingIsNotTurnedOnOverManagedSettings(t *testing.T) {
	r := newStudioSwitchingRig(t)
	managed := filepath.Join(t.TempDir(), "managed-settings.json")
	prev := accounts.ClaudeManagedSettings
	accounts.ClaudeManagedSettings = func() []string { return []string{managed} }
	t.Cleanup(func() { accounts.ClaudeManagedSettings = prev })
	put := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	extra := filepath.Join(filepath.Dir(managed), "managed-settings.d", "10-network.json")
	settings := filepath.Join(os.Getenv("HOME"), ".claude", "settings.json")
	for name, path := range map[string]string{pointer.KeyTrust: managed, pointer.KeyBaseURL: extra, pointer.KeyHeaders: extra} {
		put(path, `{"env":{"`+name+`":"example-value"}}`)
		says := path + " set " + name
		if p := r.prepare(true); p.Result == nil || p.Result.Outcome != "refused" || !strings.Contains(p.Result.Text, says) {
			t.Errorf("Studio with %s: %+v", name, p)
		}
		for _, args := range [][]string{{"on", "--dir", r.h.routerDir}, {"on", "--dir", r.h.routerDir, "--allow-unstarted", "--front-url", "https://127.0.0.1:43123", "--settings", settings}} {
			if code, _, errs := runRouterCLI(t, args...); code != exitFailed || !strings.Contains(errs, says) || strings.Contains(errs, "example-value") {
				t.Errorf("%v with %s: %d %s", args, name, code, errs)
			}
		}
		if _, err := os.Lstat(settings); !os.IsNotExist(err) {
			t.Fatalf("settings were written: %v", err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	if err := syscall.Mkfifo(extra, 0o600); err != nil {
		t.Fatal(err)
	}
	if refusal := routerManagedRefusal(); refusal != "" {
		t.Errorf("a pipe among the managed settings: %s", refusal)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	put(managed, `{"env":{"EXAMPLE":"1"},"model":"example"}`)
	put(extra, "not json")
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Errorf("managed settings without those names: %+v", res)
	}
	put(extra, `{"env":{"NODE_EXTRA_CA_CERTS":"example-value"}}`)
	if res := r.turn(t, false); res.Outcome != "done" {
		t.Errorf("Studio's off with managed settings that refuse on: %+v", res)
	}
	if _, err := os.Lstat(settings); !os.IsNotExist(err) {
		t.Errorf("settings after Studio's off: %v", err)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on again: %+v", res)
	}
	put(extra, `{"env":{"NODE_EXTRA_CA_CERTS":"example-value"}}`)
	if code, _, errs := runRouterCLI(t, "off", "--dir", r.h.routerDir); code != exitOK {
		t.Errorf("router off with managed settings that refuse on: %d %s", code, errs)
	}
	if _, err := os.Lstat(settings); !os.IsNotExist(err) {
		t.Errorf("settings after router off: %v", err)
	}
}

func TestSwitchingSaysWhenItReplacesACertificateFromTheEnvironment(t *testing.T) {
	r := newStudioSwitchingRig(t)
	prev := routerSwitchingEnviron
	routerSwitchingEnviron = func() []string { return []string{"NODE_EXTRA_CA_CERTS=/etc/example/corporate.pem"} }
	t.Cleanup(func() { routerSwitchingEnviron = prev })
	const says = "NODE_EXTRA_CA_CERTS is set "
	p := r.prepare(true)
	if p.Preview == nil || !strings.Contains(fmt.Sprintf("%+v", *p.Preview), says+"where Studio runs") {
		t.Fatalf("Studio's review: %+v", p)
	}
	if res := *r.confirm(p.Preview.Form).Result; res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	if res := r.turn(t, false); res.Outcome != "done" {
		t.Fatalf("off: %+v", res)
	}
	if code, out, errs := runRouterCLI(t, "on", "--dir", r.h.routerDir); code != exitOK || strings.Count(out, says+"in this shell") != 1 || strings.Contains(out, "corporate.pem") {
		t.Errorf("router on: %d %s %s", code, out, errs)
	}
}

func TestRouterOnWritesOnlyAnAddressTheCertificateCovers(t *testing.T) {
	r := newPointerRig(t)
	if code, _, errs := runRouterCLI(t, "off", "--dir", r.dir); code != exitOK {
		t.Fatalf("off: %d %s", code, errs)
	}
	on := func(address string) (int, string) {
		code, _, errs := runRouterCLI(t, "on", "--allow-unstarted", "--dir", r.dir, "--front-url", address, "--settings", r.settings)
		return code, errs
	}
	if code, errs := on("https://[::1]:43123"); code != exitUsage || !strings.Contains(errs, "covers 127.0.0.1 and localhost only") {
		t.Errorf("another loopback address: %d %s", code, errs)
	}
	if got := r.text(); got != personSettings {
		t.Fatalf("the settings changed: %s", got)
	}
	if code, errs := on("  https://127.0.0.1:43123/ "); code != exitOK {
		t.Fatalf("spaces around it: %d %s", code, errs)
	}
	if got := settingsEnv(t, r.text())[pointer.KeyBaseURL]; got != "https://127.0.0.1:43123" {
		t.Errorf("wrote %q", got)
	}
}

func TestSwitchingSaysWhatToDoWhenTheSettingsNameAnotherCertificate(t *testing.T) {
	r := newStudioSwitchingRig(t)
	settings := filepath.Join(r.main.dir, "settings.json")
	own := []byte("{\"env\":{\"NODE_EXTRA_CA_CERTS\":\"/etc/example/corporate.pem\"}}\n")
	if err := os.WriteFile(settings, own, 0o600); err != nil {
		t.Fatal(err)
	}
	const says = "Remove NODE_EXTRA_CA_CERTS from the env block"
	if res := r.turn(t, true); res.Outcome != "refused" || !strings.Contains(res.Text, says) {
		t.Errorf("Studio: %+v", res)
	}
	if code, _, errs := runRouterCLI(t, "on", "--dir", r.h.routerDir); code != exitFailed || !strings.Contains(errs, says) || strings.Contains(errs, "corporate.pem") {
		t.Errorf("router on: %d %s", code, errs)
	}
	if now, _ := os.ReadFile(settings); string(now) != string(own) {
		t.Errorf("the settings changed: %s", now)
	}
	if err := os.Remove(settings); err != nil {
		t.Fatal(err)
	}
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Errorf("after the setting was removed: %+v", res)
	}
}

func (r *studioSwitchingRig) installPlain(t *testing.T) {
	t.Helper()
	port := strconv.Itoa(routerDefaultPort(r.fake.host.uid))
	if code, _, errs := runRouterServiceWithHost(r.fake.host, "install", "--dir", r.h.routerDir, "--accounts", r.h.accountsDir, "--port", port, "--tls=false"); code != exitOK {
		t.Fatalf("install: %d %s", code, errs)
	}
}

func (r *studioSwitchingRig) pointPlain(t *testing.T, settings string) {
	t.Helper()
	ps, err := readPointerState(r.h.routerDir)
	if err != nil {
		t.Fatal(err)
	}
	id := clientIDForPath(settings)
	secret, err := ps.Clients.Issue(id)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := pointer.PointFile(settings, pointer.Pointer{BaseURL: "http://127.0.0.1:" + strconv.Itoa(routerDefaultPort(r.fake.host.uid)), Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	ps.Entries[settings] = pointerEntry{ClientID: id, Path: settings, OriginalMode: 0o600, Record: rec}
	if err := writePrivateJSON(filepath.Join(r.h.routerDir, pointerStateFileName), ps); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(filepath.Join(r.h.routerDir, routerStateFileName), routerStateFile{Enabled: true}); err != nil {
		t.Fatal(err)
	}
}

func TestAServiceWithoutTLSIsReportedAndAPersonMovesIt(t *testing.T) {
	r := newStudioSwitchingRig(t)
	settings := filepath.Join(os.Getenv("HOME"), ".claude", "settings.json")
	r.installPlain(t)
	r.pointPlain(t, settings)
	pointed, _ := os.ReadFile(settings)
	record, _ := os.ReadFile(filepath.Join(r.h.routerDir, routerServiceRecordName))
	const says = "set up without TLS"
	for name, text := range r.reports(t) {
		if strings.Count(text, says) != 1 || !strings.Contains(text, "looptender router off; looptender router service install") {
			t.Errorf("%s does not say it once, with the way to move: %s", name, text)
		}
	}
	var offline doctorReport
	doctorRouter(t.Context(), &offline, r.h.routerDir, true)
	if !strings.Contains(fmt.Sprintf("%+v", offline.Checks), says) {
		t.Errorf("offline doctor: %+v", offline.Checks)
	}
	if out := newPointerChecker(true).check(t.Context(), r.h.routerDir); out.Direct != 0 {
		t.Errorf("a report changed the pointer: %+v", out)
	}
	calls := r.fake.count("boot")
	if code, _, errs := runRouterServiceWithHost(r.fake.host, "install", "--dir", r.h.routerDir); code != exitFailed || !strings.Contains(errs, "`looptender router off` first") {
		t.Errorf("install while sessions are pointed without TLS: %d %s", code, errs)
	}
	withTLS, _, err := readRouterServiceRecord(r.h.routerDir)
	if err != nil {
		t.Fatal(err)
	}
	withTLS.TLS = true
	if err := writePrivateJSON(filepath.Join(r.h.routerDir, routerServiceRecordName), withTLS); err != nil {
		t.Fatal(err)
	}
	makeFrontCertificate(t, r.h.routerDir)
	if code, out, errs := runRouterCLI(t, "on", "--allow-unstarted", "--dir", r.h.routerDir); code != exitFailed || !strings.Contains(errs, "is still pointed at http://127.0.0.1") {
		t.Errorf("router on while the settings name another address: %d %s %s", code, out, errs)
	}
	if err := os.WriteFile(filepath.Join(r.h.routerDir, routerServiceRecordName), record, 0o600); err != nil {
		t.Fatal(err)
	}
	nowPointed, _ := os.ReadFile(settings)
	nowRecord, _ := os.ReadFile(filepath.Join(r.h.routerDir, routerServiceRecordName))
	if string(nowPointed) != string(pointed) || string(nowRecord) != string(record) || r.fake.count("boot") != calls {
		t.Fatal("a report or a refused command changed something")
	}

	if out := newPointerChecker(false).check(t.Context(), r.h.routerDir); out.Direct != 1 || out.Waiting || len(out.Problems) != 0 {
		t.Fatalf("the first pointer check: %+v", out)
	}
	if env := readPointedSettingsEnv(t, settings); env[pointer.KeyBaseURL] != pointer.ProviderURL || !strings.HasSuffix(env[pointer.KeyHeaders], pointer.SecretHeader+": "+pointer.Unpointed) {
		t.Fatalf("after the first pointer check: %v", env)
	}
	nowRecord, _ = os.ReadFile(filepath.Join(r.h.routerDir, routerServiceRecordName))
	if string(nowRecord) != string(record) || r.fake.count("boot") != calls {
		t.Fatal("the pointer check changed the service")
	}
	for name, text := range r.reports(t) {
		if strings.Count(text, says) != 1 {
			t.Errorf("%s after the first pointer check: %s", name, text)
		}
	}
	if _, out, _ := runRouterCLI(t, "status", "--dir", r.h.routerDir); !strings.Contains(out, "goes to the provider") || !strings.Contains(out, "at the router's front without TLS") {
		t.Errorf("router status after the first pointer check: %s", out)
	}

	if res := r.turn(t, false); res.Outcome != "done" {
		t.Fatalf("off: %+v", res)
	}
	if code, _, errs := runRouterCLI(t, "on", "--dir", r.h.routerDir); code != exitFailed || !strings.Contains(errs, "installed without TLS") {
		t.Errorf("router on over a service without TLS: %d %s", code, errs)
	}
	p := r.prepare(true)
	if p.Preview == nil {
		t.Fatalf("prepare: %+v", p.Result)
	}
	if text := strings.Join(dockLineTexts(p.Preview.Lines), " "); !strings.Contains(text, "First repairs the router service") || !strings.Contains(text, "https://127.0.0.1") || !strings.Contains(text, "a certificate made on this computer") {
		t.Fatalf("review: %s", text)
	}
	if c := r.confirm(p.Preview.Form); c.Result.Outcome != "done" {
		t.Fatalf("confirm: %+v", c.Result)
	}
	if rec, _, err := readRouterServiceRecord(r.h.routerDir); err != nil || !rec.TLS {
		t.Fatalf("record: %+v %v", rec, err)
	}
	env := readPointedSettingsEnv(t, settings)
	if code, _ := sendTurn(t, env[pointer.KeyBaseURL], extractClientSecret(t, env[pointer.KeyHeaders]), r.main.token, r.main.account, "13131313-2222-4333-8444-555555555555"); code != http.StatusOK || !strings.HasPrefix(env[pointer.KeyBaseURL], "https://") {
		t.Fatalf("a turn after the move: %d %s", code, env[pointer.KeyBaseURL])
	}
	for name, text := range r.reports(t) {
		if strings.Contains(text, says) {
			t.Errorf("%s after the move: %s", name, text)
		}
	}
}

func TestASystemdInstallRestartsAFrontWhoseSetupChanged(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	h, dir, _, calls, _ := makeFakeRouterServiceHost(t, "linux")
	restarts := func(args ...string) int {
		t.Helper()
		*calls = nil
		if code, _, errs := runRouterServiceWithHost(h, append([]string{"install", "--dir", dir}, args...)...); code != exitOK {
			t.Fatalf("install: %d %s", code, errs)
		}
		n := 0
		for _, c := range *calls {
			if c[0] == "restart" {
				n++
			}
		}
		return n
	}
	first, moved := restarts("--tls=false"), restarts()
	if _, err := frontCertificate(dir, time.Now()); err != nil {
		t.Fatal(err)
	}
	if again := restarts(); first != 0 || moved != 1 || again != 0 {
		t.Fatalf("restarts: first %d, moved to TLS %d, unchanged %d", first, moved, again)
	}
}

func TestRemovingTheServiceRemovesItsKeyOnceNothingIsPointed(t *testing.T) {
	r := newStudioSwitchingRig(t)
	if res := r.turn(t, true); res.Outcome != "done" {
		t.Fatalf("on: %+v", res)
	}
	present := func() (n int) {
		for _, name := range []string{routerFrontKeyName, routerFrontCertName} {
			if _, err := os.Lstat(filepath.Join(r.h.routerDir, name)); err == nil {
				n++
			}
		}
		return n
	}
	remove := func() {
		t.Helper()
		if code, _, errs := runRouterServiceWithHost(r.fake.host, "remove", "--dir", r.h.routerDir); code != exitOK {
			t.Fatalf("remove: %d %s", code, errs)
		}
	}
	remove()
	if present() != 2 {
		t.Error("removed while sessions are pointed at the front")
	}
	if res := r.turn(t, false); res.Outcome != "done" {
		t.Fatalf("off: %+v", res)
	}
	if present() != 2 {
		t.Error("turning switching off removed the certificate a running front serves")
	}
	remove()
	if present() != 0 {
		t.Error("the key or the certificate stayed")
	}
}

func TestACertificateFileThatIsNotTheFrontsOwnIsNotTrusted(t *testing.T) {
	r := newPointerRig(t)
	r.serve(healthyFront)
	path := filepath.Join(r.dir, routerFrontCertName)
	own, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := loopcert.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	target := entryTarget(r.entry())
	k := &frontCertificateKeeper{dir: r.dir, now: time.Now}
	if _, err := k.current(); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"another certificate": other, "one more certificate": append(append([]byte(nil), own...), other...)} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if v := checkFront(t.Context(), r.dir, target, ownFrontLimit); v != frontHeldByOther {
			t.Errorf("%s: verdict %d", name, v)
		}
		if err := k.copyAgain(); err != nil {
			t.Fatal(err)
		}
		if now, _ := os.ReadFile(path); string(now) != string(own) {
			t.Errorf("%s: not written again", name)
		}
		if v := checkFront(t.Context(), r.dir, target, ownFrontLimit); v != frontAnswers {
			t.Errorf("%s, written again: verdict %d", name, v)
		}
	}
	if err := os.WriteFile(path, append(append([]byte(nil), own...), other...), 0o600); err != nil {
		t.Fatal(err)
	}
	before := r.text()
	if out := r.after(0); out.Direct != 1 {
		t.Errorf("the pointer check: %+v", out)
	}
	r.wantDirect(before)
}
